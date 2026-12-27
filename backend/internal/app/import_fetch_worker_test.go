package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/onlinesource/trading212"
)

// --- Test fixtures ---

type fakeT212Movement struct {
	ID       string
	Type     string
	DateTime string
	Amount   string
	Currency string
}

func writeFakeT212JSON(w http.ResponseWriter, movements []fakeT212Movement) {
	items := make([]map[string]any, len(movements))
	for i, m := range movements {
		items[i] = map[string]any{
			"id": i + 1, "type": m.Type, "dateTime": m.DateTime,
			"amount": m.Amount, "currency": m.Currency, "reference": m.ID,
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "nextPagePath": ""})
}

func testWorkerLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newImportFetchTestService(t *testing.T) (*ImportService, *ImportConnectionService, *db.ImportRepository, *sql.DB) {
	t.Helper()
	database := openConnectionTestDatabase(t)
	connService := NewImportConnectionService(db.NewImportConnectionRepository(database), nil, testKey(), NoOpProber{})
	importRepo := db.NewImportRepository(database)
	bgRepo := db.NewBackgroundWorkRepository(database)
	svc := NewImportService(importRepo, nil, nil, connService, bgRepo, nil)
	return svc, connService, importRepo, database
}

func createTestTrading212Connection(t *testing.T, svc *ImportService, connService *ImportConnectionService, baseURL string) ImportConnection {
	t.Helper()
	if svc != nil {
		// The provider's real base path. A next page path repeats it.
		svc.trading212BaseURL = baseURL + "/api/v0"
	}
	conn, err := connService.CreateImportConnection(context.Background(), CreateImportConnectionInput{
		OwnerUserID: 1,
		SourceKind:  "trading212",
		DisplayName: "Test T212",
		APIKey:      "test-api-key",
		ConfigJSON:  "{}",
	})
	require.NoError(t, err)
	return conn
}

func lastBackgroundWorkStatus(t *testing.T, database *sql.DB, kind string) (status string, attempts int) {
	t.Helper()
	err := database.QueryRow(`
		SELECT status, attempts FROM background_work_items WHERE kind = ? ORDER BY id DESC LIMIT 1
	`, kind).Scan(&status, &attempts)
	require.NoError(t, err)
	return status, attempts
}

func sourceMetaOf(t *testing.T, importRepo *db.ImportRepository, batchID int64) trading212BatchMeta {
	t.Helper()
	batch, err := importRepo.ImportBatchByID(context.Background(), BookID, batchID)
	require.NoError(t, err)
	var meta trading212BatchMeta
	require.NoError(t, json.Unmarshal([]byte(batch.SourceMetaJSON), &meta))
	return meta
}

// --- Tests ---

// TestStageParseResult_ReStagingSameBatchFlagsNeedsAttentionNotDuplicateNew
// guards a scenario the pagination-continuation work made real: if
// runTrading212Fetch is retried after stageParseResult already succeeded but
// a later step (updating source_meta or the connection cursor) failed, the
// retry re-fetches and re-stages the same movements into the same batch.
// Before stageParseResult seeded its within-batch dedupe set from rows
// already staged by an earlier call, this produced confusing duplicate
// "new"-looking rows in the preview UI (still ledger-safe at commit time via
// FindCommitIdentity's per-row check, but visually misleading). Confirms the
// second call correctly flags them "needs_attention" instead.
func TestStageParseResult_ReStagingSameBatchFlagsNeedsAttentionNotDuplicateNew(t *testing.T) {
	t.Parallel()
	svc, connService, importRepo, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, "http://example.invalid")
	ctx := context.Background()

	nowStr := "2026-06-30T00:00:00Z"
	batch, err := importRepo.CreateImportBatch(ctx, db.CreateImportBatchParams{
		BookID: BookID, SourceKind: "trading212",
		ConnectionID:   sql.NullInt64{Int64: conn.ID, Valid: true},
		SourceMetaJSON: `{"fetch_status":"fetching"}`, CreatedAt: nowStr, ActorUserID: 1,
	})
	require.NoError(t, err)

	// A fresh ParseResult per call, matching production: runTrading212Fetch
	// re-parses freshly-fetched JSON each attempt, so DedupeFingerprint is
	// always the raw pre-hash value going in. stageParseResult hashes it in
	// place, so reusing one ParseResult value across two calls (as opposed
	// to two separately-constructed ones) would double-hash the second call
	// and silently miss the very match this test exists to check for.
	newParseResult := func() ParseResult {
		return ParseResult{Rows: []StagedRow{
			{DedupeFingerprint: buildTrading212Fingerprint(conn.ID, "ref-retry", 0), Date: "2024-01-01", Amount: "10.00", CommodityHint: "EUR", ExternalRef: "ref-retry"},
		}}
	}

	// First call: the fetch worker's normal path.
	firstRows, firstBase, err := svc.stageParseResult(ctx, batch.ID, newParseResult())
	require.NoError(t, err)
	require.Len(t, firstRows, 1)
	assert.Equal(t, "new", firstRows[0].DedupeStatus)
	assert.Equal(t, 0, firstBase)

	// Second call on the SAME batch: simulates a retry that re-fetched and
	// re-parsed the same movement (e.g. cursor hadn't advanced yet when the
	// prior attempt failed after staging but before recording progress).
	secondRows, secondBase, err := svc.stageParseResult(ctx, batch.ID, newParseResult())
	require.NoError(t, err)
	require.Len(t, secondRows, 2, "both the original and re-staged row exist — this only affects labeling, not row count")
	assert.Equal(t, 1, secondBase, "row_index continues from where the first call left off, not reset to 0")

	statuses := make([]string, len(secondRows))
	for i, r := range secondRows {
		statuses[i] = r.DedupeStatus
	}
	assert.Contains(t, statuses, "needs_attention", "the re-staged duplicate must be flagged, not silently labeled new")
}

func TestStartOnlineImport_WorkerStagesRowsAndUpdatesCursor(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		writeFakeT212JSON(w, []fakeT212Movement{
			{ID: "ref-1", Type: "DEPOSIT", DateTime: "2024-01-01T00:00:00Z", Amount: "100.00", Currency: "EUR"},
			{ID: "ref-2", Type: "DIVIDEND", DateTime: "2024-01-02T00:00:00Z", Amount: "1.23", Currency: "EUR"},
		})
	}))
	defer server.Close()

	svc, connService, importRepo, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	assert.Equal(t, "previewing", result.Batch.Status)
	require.NotNil(t, result.Batch.ConnectionID)
	assert.Equal(t, conn.ID, *result.Batch.ConnectionID)

	meta := sourceMetaOf(t, importRepo, result.Batch.ID)
	assert.Equal(t, "fetching", meta.FetchStatus)

	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	meta = sourceMetaOf(t, importRepo, result.Batch.ID)
	assert.Equal(t, "ready", meta.FetchStatus)
	assert.Equal(t, []string{"EUR"}, meta.CurrencyHints)

	rows, err := importRepo.ListAllImportStagedRows(ctx, result.Batch.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, row := range rows {
		assert.Equal(t, "new", row.DedupeStatus)
	}

	updatedConn, err := connService.GetImportConnection(ctx, conn.ID)
	require.NoError(t, err)
	assert.Equal(t, "2024-01-02T00:00:00Z", updatedConn.TransactionsCursor)
	assert.Equal(t, "ready", updatedConn.LastFetchStatus)
}

func TestStartOnlineImportFullRefetchIgnoresSavedEndpointCursors(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		writeFakeT212JSON(w, []fakeT212Movement{
			{ID: "older", Type: "DEPOSIT", DateTime: "2024-01-01T00:00:00Z", Amount: "10.00", Currency: "EUR"},
			{ID: "boundary", Type: "DEPOSIT", DateTime: "2024-02-01T00:00:00Z", Amount: "20.00", Currency: "EUR"},
			{ID: "newer", Type: "DEPOSIT", DateTime: "2024-03-01T00:00:00Z", Amount: "30.00", Currency: "EUR"},
		})
	}))
	defer server.Close()
	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()
	boundary := "2024-02-01T00:00:00Z"
	require.NoError(t, connService.UpdateFetchCursor(ctx, conn.ID, boundary, boundary, boundary, "ready", "2024-02-02T00:00:00Z"))

	full, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	var rawPayload string
	require.NoError(t, database.QueryRowContext(ctx, `SELECT payload_json FROM background_work_items WHERE kind = ? ORDER BY id DESC LIMIT 1`, trading212FetchWorkKind).Scan(&rawPayload))
	var payload trading212FetchWorkPayload
	require.NoError(t, json.Unmarshal([]byte(rawPayload), &payload))
	assert.Empty(t, payload.TransactionsCursor)
	assert.Empty(t, payload.OrdersCursor)
	assert.Empty(t, payload.DividendsCursor)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "full-history")
	rows, err := importRepo.ListAllImportStagedRows(ctx, full.Batch.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3, "full history includes older, boundary and newer movements")
	require.Equal(t, "ready", sourceMetaOf(t, importRepo, full.Batch.ID).FetchStatus)
	updated, err := connService.GetImportConnection(ctx, conn.ID)
	require.NoError(t, err)
	assert.Equal(t, "2024-03-01T00:00:00Z", updated.TransactionsCursor)

	// The full re-fetch does not turn future Refresh calls into full scans.
	refresh, err := svc.RefreshImportConnection(ctx, RefreshImportConnectionInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "incremental")
	rows, err = importRepo.ListAllImportStagedRows(ctx, refresh.Batch.ID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Contains(t, rows[0].RawJSON, "newer", "only the exact saved cursor boundary is re-scanned")
}

// A started fetch wakes the worker rather than waiting up to a minute for its
// ticker (T-128): the e2e provider stub and the user both see a batch fill
// in seconds.
func TestStartOnlineImport_WakesRunningWorker(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFakeT212JSON(w, nil)
	}))
	defer server.Close()

	svc, connService, importRepo, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx, cancel := context.WithCancel(context.Background())
	done := svc.StartBackgroundWorker(ctx, testWorkerLogger())
	defer func() {
		cancel()
		<-done
	}()

	for range 2 {
		result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			return sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus == "ready"
		}, 10*time.Second, 10*time.Millisecond, "the wake, not the one-minute tick, runs the fetch")
	}
}

// One fetch is three work items, so a few scheduled refreshes queue more work
// than one wake used to claim. The owner's import then sat behind them until
// the next one-minute tick (https://github.com/Rekenraam/rekenraam/issues/309).
// The provider holds its first answer until everything is queued, so at most
// one more wake is waiting.
func TestStartOnlineImport_WakeReachesAnImportBehindScheduledRefreshes(t *testing.T) {
	t.Parallel()
	var holding atomic.Bool
	asked := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if holding.Load() {
			select {
			case asked <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		writeFakeT212JSON(w, nil)
	}))
	defer server.Close()

	svc, connService, importRepo, _ := newImportFetchTestService(t)
	svc.trading212BaseURL = server.URL + "/api/v0"
	ctx, cancel := context.WithCancel(context.Background())
	done := svc.StartBackgroundWorker(ctx, testWorkerLogger())
	defer func() {
		cancel()
		<-done
	}()
	connect := func(name string) ImportConnection {
		conn, err := connService.CreateImportConnection(ctx, CreateImportConnectionInput{
			OwnerUserID: 1, SourceKind: "trading212", DisplayName: name, APIKey: "test-api-key", ConfigJSON: "{}",
		})
		require.NoError(t, err)
		return conn
	}
	importIsReady := func(connectionID int64) func() bool {
		result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: connectionID})
		require.NoError(t, err)
		return func() bool { return sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus == "ready" }
	}

	// The worker is past its startup run once it has finished a first import.
	conn := connect("Owner started")
	require.Eventually(t, importIsReady(conn.ID), 10*time.Second, 10*time.Millisecond)

	holding.Store(true)
	for i := range 4 {
		enableAutoRefresh(t, connService, connect(fmt.Sprintf("Scheduled %d", i)))
	}
	svc.runDueTrading212AutoRefreshes(ctx, testWorkerLogger())
	select {
	case <-asked:
	case <-time.After(10 * time.Second):
		require.Fail(t, "the scheduled refreshes did not wake the worker")
	}
	ready := importIsReady(conn.ID)
	close(release)

	require.Eventually(t, ready, 10*time.Second, 10*time.Millisecond, "the owner's import must not wait for the one-minute tick")
}

// A provider whose pages repeat never reaches an end, and a run claims every
// continuation at once, so the download must fail instead of reading on
// (https://github.com/Rekenraam/rekenraam/issues/326).
// serial: mutates Trading 212's process-wide page-budget override.
func TestTrading212FetchFailsWhenProviderPagesRepeat(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cycle        int
		wantRequests int64
	}{
		{"page naming itself", 1, 2},
		{"cycle inside one chunk", 3, 4},
		{"cycle longer than a chunk", 7, 17},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restore := trading212.SetMaxPagesForTest(5)
			defer restore()
			var requests atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				page, _ := strconv.Atoi(r.URL.Query().Get("p"))
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{"id": page, "type": "DEPOSIT", "dateTime": "2024-01-01T00:00:00Z", "amount": "10.00", "currency": "EUR", "reference": fmt.Sprintf("ref-%d", page)},
					},
					"nextPagePath": fmt.Sprintf("/api/v0/equity/history/transactions?p=%d", page%tc.cycle+1),
				})
			}))
			defer server.Close()

			svc, connService, importRepo, _ := newImportFetchTestService(t)
			conn := createTestTrading212Connection(t, svc, connService, server.URL)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
			require.NoError(t, err)

			svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

			require.NoError(t, ctx.Err(), "the run must end by itself")
			assert.Equal(t, tc.wantRequests, requests.Load())
			assert.Equal(t, "failed", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)
			batch, err := importRepo.ImportBatchByID(ctx, BookID, result.Batch.ID)
			require.NoError(t, err)
			assert.Equal(t, "failed", batch.Status)
			_, err = svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
			require.NoError(t, err, "the connection must accept a new import")
		})
	}
}

// A chunk that was throttled throughout read nothing. Counted as progress, it
// queued itself again at once, with a fresh attempt count each time.
func TestTrading212FetchThrottledForAWholeChunkBacksOff(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	current := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	svc.SetNowForTest(func() time.Time { return current })
	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	for attempt := 1; attempt <= maxTrading212FetchAttempts; attempt++ {
		before := requests.Load()
		svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")
		require.NoError(t, ctx.Err(), "the run must end by itself")
		require.Greater(t, requests.Load(), before)
		_, attempts := lastBackgroundWorkStatus(t, database, trading212FetchWorkKind)
		require.Equal(t, attempt, attempts, "throttling uses up the attempts of one work item")
		current = current.Add(7 * time.Hour)
	}

	assert.Equal(t, 1, countBackgroundWork(t, database, trading212FetchWorkKind))
	assert.Equal(t, "failed", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)
}

// limitedTrading212 answers as the published API describes, read 2026-12-25:
// 20 requests a minute for each history endpoint, then 429 with the end of the
// minute in x-ratelimit-reset. It never sends Retry-After, and nextPagePath is
// a full path from the host, /api/v0 included. A page holds limit rows, 20
// when not asked and 50 at most. Any other path is not found. The clock is the
// test's own.
type limitedTrading212 struct {
	mu       sync.Mutex
	now      time.Time
	rows     int
	windows  map[string]time.Time
	used     map[string]int
	requests int
}

func (p *limitedTrading212) clock() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now
}

func (p *limitedTrading212) advance(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = p.now.Add(d)
}

func (p *limitedTrading212) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
}

func (p *limitedTrading212) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests++
	w.Header().Set("Date", p.now.Format(http.TimeFormat))
	key := r.Header.Get("Authorization") + r.URL.Path
	if !p.now.Before(p.windows[key]) {
		p.windows[key] = p.now.Add(time.Minute)
		p.used[key] = 0
	}
	if p.used[key] == 20 {
		w.Header().Set("x-ratelimit-reset", strconv.FormatInt(p.windows[key].Unix(), 10))
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	p.used[key]++
	switch r.URL.Path {
	case "/api/v0/equity/history/transactions":
	case "/api/v0/equity/history/orders", "/api/v0/equity/history/dividends":
		writeFakeT212JSON(w, nil)
		return
	default:
		http.NotFound(w, r)
		return
	}
	size := 20
	if limit := r.URL.Query().Get("limit"); limit != "" {
		size, _ = strconv.Atoi(limit)
	}
	if size < 1 || size > 50 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	first, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	items := []map[string]any{}
	for row := first; row < min(first+size, p.rows); row++ {
		items = append(items, map[string]any{
			"id": row, "type": "DEPOSIT", "amount": "10.00", "currency": "EUR", "reference": fmt.Sprintf("ref-%d", row),
			"dateTime": time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -row).Format(time.RFC3339),
		})
	}
	var next any
	if first+size < p.rows {
		next = fmt.Sprintf("/api/v0/equity/history/transactions?limit=%d&cursor=%d", size, first+size)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items, "nextPagePath": next})
}

func newLimitedTrading212(t *testing.T, rows int) (*limitedTrading212, string) {
	t.Helper()
	provider := &limitedTrading212{
		now: time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC), rows: rows,
		windows: map[string]time.Time{}, used: map[string]int{},
	}
	server := httptest.NewServer(provider)
	t.Cleanup(server.Close)
	return provider, server.URL
}

// Each attempt used to drop the 20 pages it had read and start again, so the
// import could only fail (https://github.com/Rekenraam/rekenraam/issues/333).
// A page holds 50 rows, not the provider's 20, so 2,000 rows need one pause and
// not four (https://github.com/Rekenraam/rekenraam/issues/335).
func TestTrading212FetchFinishesAHistoryLongerThanTheRateLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ rows, pages, pauses int }{
		{rows: 2000, pages: 40, pauses: 1},
		{rows: 2250, pages: 45, pauses: 2},
	} {
		t.Run(fmt.Sprintf("%d rows", tc.rows), func(t *testing.T) {
			t.Parallel()
			provider, url := newLimitedTrading212(t, tc.rows)
			svc, connService, importRepo, _ := newImportFetchTestService(t)
			conn := createTestTrading212Connection(t, svc, connService, url)
			svc.SetNowForTest(provider.clock)
			ctx := context.Background()
			result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
			require.NoError(t, err)

			for range tc.pauses {
				svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")
				require.Equal(t, "fetching", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)
				before := provider.requestCount()
				provider.advance(59 * time.Second)
				svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")
				require.Equal(t, before, provider.requestCount(), "nothing is asked before the provider's reset time")
				provider.advance(time.Second)
			}
			svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

			assert.Equal(t, "ready", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)
			assert.Equal(t, tc.pages+tc.pauses+2, provider.requestCount(), "each page once, one refusal a pause, one page each of orders and dividends")
			requireEveryLimitedRowOnce(t, importRepo, result.Batch.ID, tc.rows)
			updated, err := connService.GetImportConnection(ctx, conn.ID)
			require.NoError(t, err)
			assert.Equal(t, "2025-06-01T00:00:00Z", updated.TransactionsCursor)
		})
	}
}

func requireEveryLimitedRowOnce(t *testing.T, importRepo *db.ImportRepository, batchID int64, want int) {
	t.Helper()
	rows, err := importRepo.ListAllImportStagedRows(context.Background(), batchID)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.DedupeFingerprint] = true
		require.Equal(t, "new", row.DedupeStatus)
	}
	require.Len(t, rows, want)
	require.Len(t, seen, want)
}

// A download queued before the page size changed goes on from its saved page,
// with the size that page was asked for.
func TestTrading212FetchContinuesFromAPageSavedWithAnotherSize(t *testing.T) {
	t.Parallel()
	provider, url := newLimitedTrading212(t, 100)
	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, url)
	svc.SetNowForTest(provider.clock)
	ctx := context.Background()
	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	_, err = database.Exec(`UPDATE background_work_items SET payload_json = json_set(payload_json, '$.resume_path', '/api/v0/equity/history/transactions?limit=20&cursor=40')`)
	require.NoError(t, err)

	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	assert.Equal(t, "ready", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)
	assert.Equal(t, 5, provider.requestCount(), "three pages of 20 for the last 60 rows, one page each of orders and dividends")
	requireEveryLimitedRowOnce(t, importRepo, result.Batch.ID, 60)
}

// The worker runs one item at a time, so a download that waited for the
// provider inside its item held up the imports of every other connection.
func TestTrading212FetchThrottledDoesNotHoldUpAnotherImport(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "test-api-key" {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writeFakeT212JSON(w, nil)
	}))
	defer server.Close()

	svc, connService, importRepo, _ := newImportFetchTestService(t)
	ctx := context.Background()
	slow := createTestTrading212Connection(t, svc, connService, server.URL)
	slowResult, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: slow.ID})
	require.NoError(t, err)
	other, err := connService.CreateImportConnection(ctx, CreateImportConnectionInput{
		OwnerUserID: 1, SourceKind: "trading212", DisplayName: "Other T212", APIKey: "other-api-key", ConfigJSON: "{}",
	})
	require.NoError(t, err)
	otherResult, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: other.ID})
	require.NoError(t, err)

	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	svc.runDueTrading212Fetches(runCtx, testWorkerLogger(), "worker-1")

	assert.Less(t, time.Since(started), 2*time.Second)
	assert.Equal(t, "ready", sourceMetaOf(t, importRepo, otherResult.Batch.ID).FetchStatus)
	assert.Equal(t, "fetching", sourceMetaOf(t, importRepo, slowResult.Batch.ID).FetchStatus)
}

func TestTrading212FetchCancelledWhileThrottledStopsAsking(t *testing.T) {
	t.Parallel()
	provider, url := newLimitedTrading212(t, 2250)
	svc, connService, _, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, url)
	svc.SetNowForTest(provider.clock)
	ctx := context.Background()
	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")
	before := provider.requestCount()
	require.Equal(t, 21, before)

	require.NoError(t, svc.DiscardImportBatch(ctx, DiscardImportBatchInput{OwnerUserID: 1, BatchID: result.Batch.ID}))
	provider.advance(time.Hour)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	assert.Equal(t, before, provider.requestCount())
	status, _ := lastBackgroundWorkStatus(t, database, trading212FetchWorkKind)
	assert.Equal(t, "completed", status)
}

// The provider decides when it is asked again. A first-page 429 waits at least
// that long, even when the first backoff of about a minute is shorter, and a
// stored time, in whole seconds, is never earlier than asked.
func TestTrading212FetchIsNotDueBeforeTheProviderAllowsIt(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 6, 30, 12, 0, 0, 500_000_000, time.UTC)
	for name, tc := range map[string]struct {
		pagesBefore int64
		wait        time.Duration
	}{
		"on the first page": {pagesBefore: 0, wait: 10 * time.Minute},
		"after one page":    {pagesBefore: 1, wait: 30 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) > tc.pagesBefore {
					w.Header().Set("Retry-After", strconv.Itoa(int(tc.wait/time.Second)))
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "nextPagePath": "/api/v0/equity/history/transactions?p=1"})
			}))
			defer server.Close()
			svc, connService, _, database := newImportFetchTestService(t)
			conn := createTestTrading212Connection(t, svc, connService, server.URL)
			svc.SetNowForTest(func() time.Time { return started })
			ctx := context.Background()
			_, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
			require.NoError(t, err)

			svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

			require.Equal(t, tc.pagesBefore+1, requests.Load())
			var status, availableAt string
			require.NoError(t, database.QueryRow(`SELECT status, available_at FROM background_work_items WHERE kind = ? ORDER BY id DESC LIMIT 1`, trading212FetchWorkKind).Scan(&status, &availableAt))
			due, err := time.Parse(time.RFC3339, availableAt)
			require.NoError(t, err)
			assert.Equal(t, "pending", status)
			assert.False(t, due.Before(started.Add(tc.wait)), "due %s", availableAt)
			assert.True(t, due.Before(started.Add(tc.wait+2*time.Second)), "due %s", availableAt)
		})
	}
}

// The rest of a throttled download is due when the provider allows it, and a
// running worker takes it up then, not at the next one-minute tick.
func TestTrading212FetchResumesWhenTheProviderAllowsIt(t *testing.T) {
	t.Parallel()
	var refused atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("p") == "1" && refused.CompareAndSwap(false, true) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		next := ""
		if r.URL.Path == "/api/v0/equity/history/transactions" && r.URL.Query().Get("p") == "" {
			next = "/api/v0/equity/history/transactions?p=1"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "nextPagePath": next})
	}))
	defer server.Close()

	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx, cancel := context.WithCancel(context.Background())
	done := svc.StartBackgroundWorker(ctx, testWorkerLogger())
	defer func() {
		cancel()
		<-done
	}()
	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		return sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus == "ready"
	}, 15*time.Second, 20*time.Millisecond)
	assert.True(t, refused.Load())
	assert.Equal(t, 4, countBackgroundWork(t, database, trading212FetchWorkKind), "the refusal ended one item instead of waiting inside it")
}

// A provider that invents a new next page every time never repeats one, so
// only the length of the download can end it.
//
// serial: mutates Trading 212's process-wide page-budget override.
func TestTrading212FetchFailsWhenHistoryNeverEnds(t *testing.T) {
	restore := trading212.SetMaxPagesForTest(1)
	defer restore()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("p"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []any{}, "nextPagePath": fmt.Sprintf("/api/v0/equity/history/transactions?p=%d", page+1),
		})
	}))
	defer server.Close()

	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	_, err = database.Exec(`UPDATE background_work_items SET payload_json = json_set(payload_json, '$.chunk', ?)`, maxTrading212FetchChunks-3)
	require.NoError(t, err)

	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	require.NoError(t, ctx.Err(), "the run must end by itself")
	assert.Equal(t, 3, countBackgroundWork(t, database, trading212FetchWorkKind))
	assert.Equal(t, "failed", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)
}

// A chunk and the work that follows it are recorded together. Queued on its
// own, the follow-up ran while the unfinished chunk waited to run again, and
// the chunk then reopened a batch that was already ready
// (https://github.com/Rekenraam/rekenraam/issues/326).
func TestTrading212FetchChunkAndItsFollowUpAreRecordedTogether(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFakeT212JSON(w, nil)
	}))
	defer server.Close()

	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()
	current := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	svc.SetNowForTest(func() time.Time { return current })
	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	_, err = database.Exec(`CREATE TRIGGER refuse_completion BEFORE UPDATE OF status ON background_work_items
		WHEN NEW.status = 'completed' BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	require.NoError(t, err)

	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	assert.Equal(t, 1, countBackgroundWork(t, database, trading212FetchWorkKind), "no follow-up without its finished chunk")
	assert.Equal(t, "fetching", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)

	_, err = database.Exec(`DROP TRIGGER refuse_completion`)
	require.NoError(t, err)
	current = current.Add(20 * time.Minute)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-2")
	assert.Equal(t, "ready", sourceMetaOf(t, importRepo, result.Batch.ID).FetchStatus)
}

func TestStartOnlineImport_LeavesOneWakeWithoutBlocking(t *testing.T) {
	t.Parallel()
	svc, connService, _, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, "http://example.invalid")
	ctx := context.Background()

	_, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	require.Len(t, svc.fetchWake, 1)
	_, err = svc.RefreshImportConnection(ctx, RefreshImportConnectionInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.ErrorIs(t, err, ErrImportFetchInProgress)
	svc.wakeFetchWorker()
	require.Len(t, svc.fetchWake, 1, "a pending wake already covers later work; waking never blocks")
}

func TestRefreshImportConnection_IncrementalOnlyNewMovementsAndSkipsCommitted(t *testing.T) {
	t.Parallel()
	movements := []fakeT212Movement{
		{ID: "ref-1", Type: "DEPOSIT", DateTime: "2024-01-01T00:00:00Z", Amount: "100.00", Currency: "EUR"},
		{ID: "ref-2", Type: "DIVIDEND", DateTime: "2024-01-02T00:00:00Z", Amount: "1.23", Currency: "EUR"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		writeFakeT212JSON(w, movements)
	}))
	defer server.Close()

	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	// Seed the minimal account + transaction rows import_commit_identities'
	// FKs require, then simulate ref-1 already committed by a prior import.
	_, err := database.ExecContext(ctx, `
		INSERT INTO accounts (id, book_id, created_at, created_by_user_id) VALUES (1, 1, '2024-01-01T00:00:00Z', 1);
		INSERT INTO transactions (id, book_id, created_at, created_by_user_id) VALUES (999, 1, '2024-01-01T00:00:00Z', 1);
	`)
	require.NoError(t, err)

	fp := hashFingerprint(buildTrading212Fingerprint(conn.ID, "ref-1", 0))
	tx, err := database.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, importRepo.CreateCommitIdentity(ctx, tx, db.CreateImportCommitIdentityParams{
		BookID: BookID, DedupeFingerprint: fp, CommittedTransactionID: 999,
		SourceKind: "trading212", AccountID: 1, CreatedAt: "2024-01-01T00:00:00Z",
	}))
	require.NoError(t, tx.Commit())

	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	rows, err := importRepo.ListAllImportStagedRows(ctx, result.Batch.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	byFingerprint := map[string]string{}
	for _, row := range rows {
		byFingerprint[row.DedupeFingerprint] = row.DedupeStatus
	}
	assert.Equal(t, "duplicate", byFingerprint[fp], "already-committed movement should be flagged duplicate, not re-imported")

	// A third, later movement appears upstream; refresh should fetch it.
	movements = append(movements, fakeT212Movement{ID: "ref-3", Type: "FEE", DateTime: "2024-01-03T00:00:00Z", Amount: "-0.50", Currency: "EUR"})

	refreshResult, err := svc.RefreshImportConnection(ctx, RefreshImportConnectionInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-2")

	refreshRows, err := importRepo.ListAllImportStagedRows(ctx, refreshResult.Batch.ID)
	require.NoError(t, err)
	// The saved cursor is ref-2's exact timestamp (it was the newest
	// movement seen in the first fetch). The fetcher deliberately re-scans
	// movements at the cursor's exact timestamp rather than dropping them
	// (see trading212.Fetcher's "<" cursor comparison — a same-timestamp
	// movement split across two fetches must not be silently lost), so ref-2
	// legitimately reappears here alongside the genuinely new ref-3. Neither
	// is a duplicate transaction/dedupe_status "duplicate": ref-2 was never
	// committed (only ref-1 was, in the setup above), so re-seeing it in a
	// fresh batch is correct, not an over-import.
	require.Len(t, refreshRows, 2, "incremental refresh should pull movements at-or-after the saved cursor")
	rawByID := map[string]string{}
	for _, row := range refreshRows {
		rawByID[row.RawJSON] = row.DedupeStatus
	}
	var sawRef2, sawRef3 bool
	for raw, status := range rawByID {
		if strings.Contains(raw, "ref-2") {
			sawRef2 = true
			assert.Equal(t, "new", status, "ref-2 was never committed, so re-scanning it is not a duplicate")
		}
		if strings.Contains(raw, "ref-3") {
			sawRef3 = true
			assert.Equal(t, "new", status)
		}
	}
	assert.True(t, sawRef2, "expected the same-timestamp-as-cursor movement to be re-scanned")
	assert.True(t, sawRef3, "expected the genuinely new movement to be fetched")

	updatedConn, err := connService.GetImportConnection(ctx, conn.ID)
	require.NoError(t, err)
	assert.Equal(t, "2024-01-03T00:00:00Z", updatedConn.TransactionsCursor)
}

func TestStartOnlineImport_GuardsAgainstConcurrentFetch(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		writeFakeT212JSON(w, nil)
	}))
	defer server.Close()

	svc, connService, _, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	_, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	// The worker hasn't drained the first fetch yet, so the batch is still "fetching".
	_, err = svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.ErrorIs(t, err, ErrImportFetchInProgress)

	_, err = svc.RefreshImportConnection(ctx, RefreshImportConnectionInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.ErrorIs(t, err, ErrImportFetchInProgress)
}

// TestStartOnlineImport_ConcurrentStartsRaceSafely fires many concurrent
// StartOnlineImport calls for the same connection and asserts exactly one
// wins. Before StartOnlineImportBatch made the guard-check + batch-insert +
// enqueue atomic, the guard's read and the batch's write were separate
// statements, so two goroutines could both observe "no in-flight fetch"
// before either had inserted its batch — this test would have been flaky
// (occasionally >1 success) against that version.
func TestStartOnlineImport_ConcurrentStartsRaceSafely(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		writeFakeT212JSON(w, nil)
	}))
	defer server.Close()

	svc, connService, importRepo, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	const attempts = 12
	var wg sync.WaitGroup
	var successes int64
	var conflicts int64
	var unexpected int64
	for range attempts {
		wg.Go(func() {
			_, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
			switch {
			case err == nil:
				atomic.AddInt64(&successes, 1)
			case errors.Is(err, ErrImportFetchInProgress):
				atomic.AddInt64(&conflicts, 1)
			default:
				atomic.AddInt64(&unexpected, 1)
				t.Errorf("unexpected error from concurrent StartOnlineImport: %v", err)
			}
		})
	}
	wg.Wait()

	assert.Equal(t, int64(0), unexpected)
	assert.Equal(t, int64(1), successes, "exactly one concurrent start should win the in-flight guard")
	assert.Equal(t, int64(attempts-1), conflicts)

	// Only one previewing/fetching batch should exist for this connection —
	// confirms the race didn't leave a second, orphaned batch behind either.
	batches, err := importRepo.ListImportBatches(ctx, db.ListImportBatchesParams{BookID: BookID, Limit: 100})
	require.NoError(t, err)
	require.Len(t, batches, 1)
	assert.Equal(t, conn.ID, batches[0].ConnectionID.Int64)
}

// TestStartOnlineImportBatch_PayloadFailureLeavesNoStrandedBatch exercises
// the repository method directly: if building the work-item payload fails
// after the batch row would otherwise have been inserted, the whole
// transaction must roll back — no batch, no orphaned "fetching" state that
// would permanently trip the in-flight guard with nothing to ever process it.
func TestStartOnlineImportBatch_PayloadFailureLeavesNoStrandedBatch(t *testing.T) {
	t.Parallel()
	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, "http://example.invalid")
	ctx := context.Background()

	boom := errors.New("boom: payload build failed")
	_, err := importRepo.StartOnlineImportBatch(ctx, db.StartOnlineImportBatchParams{
		BookID:         BookID,
		ConnectionID:   conn.ID,
		SourceKind:     "trading212",
		SourceMetaJSON: `{"fetch_status":"fetching"}`,
		CreatedAt:      "2026-06-30T00:00:00Z",
		ActorUserID:    1,
		WorkKind:       trading212FetchWorkKind,
	}, func(batchID int64) (string, error) {
		return "", boom
	})
	require.ErrorIs(t, err, boom)

	var batchCount, workCount int
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM import_batches`).Scan(&batchCount))
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM background_work_items`).Scan(&workCount))
	assert.Equal(t, 0, batchCount, "the batch insert must roll back when the payload build fails")
	assert.Equal(t, 0, workCount)

	// The guard must not think a fetch is in progress after the rollback.
	_, startErr := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, startErr)
}

func TestProcessTrading212FetchWork_UnauthorizedIsTerminal(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	batch, err := importRepo.ImportBatchByID(ctx, BookID, result.Batch.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", batch.Status)

	// The frontend polls source_meta.fetch_status, not batch.status — both
	// must flip to "failed" or the UI spins forever on stale "fetching" meta.
	meta := sourceMetaOf(t, importRepo, result.Batch.ID)
	assert.Equal(t, "failed", meta.FetchStatus)
	assert.NotEmpty(t, meta.Error)

	updatedConn, err := connService.GetImportConnection(ctx, conn.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", updatedConn.LastFetchStatus)

	status, attempts := lastBackgroundWorkStatus(t, database, trading212FetchWorkKind)
	assert.Equal(t, "failed", status, "an unauthorized key should fail terminally, not retry")
	assert.Equal(t, 1, attempts)
}

func TestProcessTrading212FetchWork_TransientErrorRetriesWithoutFailingBatch(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	svc, connService, importRepo, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	batch, err := importRepo.ImportBatchByID(ctx, BookID, result.Batch.ID)
	require.NoError(t, err)
	assert.Equal(t, "previewing", batch.Status, "a transient provider error must not wedge or fail the batch")

	meta := sourceMetaOf(t, importRepo, result.Batch.ID)
	assert.Equal(t, "fetching", meta.FetchStatus)

	status, attempts := lastBackgroundWorkStatus(t, database, trading212FetchWorkKind)
	assert.Equal(t, "pending", status, "should be rescheduled for retry, not marked failed")
	assert.Equal(t, 1, attempts)
}

func TestImportFetchWork_RestartReclaimsExpiredLease(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		writeFakeT212JSON(w, []fakeT212Movement{
			{ID: "ref-1", Type: "DEPOSIT", DateTime: "2024-01-01T00:00:00Z", Amount: "10.00", Currency: "EUR"},
		})
	}))
	defer server.Close()

	svc, connService, importRepo, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	base := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	current := base
	svc.SetNowForTest(func() time.Time { return current })

	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	// Simulate a worker that claimed the work item and then crashed before
	// doing anything else (e.g. the process was killed mid-fetch).
	claimed, err := svc.backgroundWork.ClaimBackgroundWork(ctx, trading212FetchWorkKind, "crashed-worker",
		current.Format(time.RFC3339), current.Add(15*time.Minute).Format(time.RFC3339))
	require.NoError(t, err)
	assert.Equal(t, 1, claimed.Attempts)

	// The batch is still "fetching" — nothing has run yet.
	meta := sourceMetaOf(t, importRepo, result.Batch.ID)
	assert.Equal(t, "fetching", meta.FetchStatus)

	// Time passes beyond the lease; a restarted process (new worker id) reclaims it.
	current = current.Add(20 * time.Minute)
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "restarted-worker")

	meta = sourceMetaOf(t, importRepo, result.Batch.ID)
	assert.Equal(t, "ready", meta.FetchStatus)

	rows, err := importRepo.ListAllImportStagedRows(ctx, result.Batch.ID)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "the reclaimed fetch should complete with no duplicate staged rows")
}

// TestStartOnlineImport_ContinuesPastPageBudgetWithoutTruncatingOrDuplicating
// simulates a Trading 212 account with more history than a single Fetch call
// will page through (trading212.maxPages), verifying the worker's
// continuation mechanism recovers the full history across multiple chunks
// instead of silently truncating it (the gap fixed alongside this test).
// serial: mutates Trading 212's process-wide page-budget override.
func TestStartOnlineImport_ContinuesPastPageBudgetWithoutTruncatingOrDuplicating(t *testing.T) {
	restore := trading212.SetMaxPagesForTest(3)
	defer restore()

	// 16 movements, newest-first (page 0 = newest, matching the documented
	// provider ordering the incremental-stop logic assumes): dates
	// 2024-01-16 down to 2024-01-01.
	const totalMovements = 16
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			writeFakeT212JSON(w, nil)
			return
		}
		p := r.URL.Query().Get("p")
		page := 0
		if p != "" {
			page, _ = strconv.Atoi(p)
		}
		day := totalMovements - page
		next := ""
		if page+1 < totalMovements {
			next = fmt.Sprintf("/api/v0/equity/history/transactions?p=%d", page+1)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{"id": page, "type": "DEPOSIT", "dateTime": fmt.Sprintf("2024-01-%02dT00:00:00Z", day), "amount": "10.00", "currency": "EUR", "reference": fmt.Sprintf("ref-%d", page)},
			},
			"nextPagePath": next,
		})
	}))
	defer server.Close()

	svc, connService, importRepo, _ := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()

	result, err := svc.StartOnlineImport(ctx, StartOnlineImportInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	// Each chunk's completion immediately enqueues (and makes due) the next
	// continuation/stage. This chain needs 8 work items: 6 transactions chunks
	// (16 movements / maxPages=3 per chunk, so the page kept for the loop check
	// stays behind while the download moves on) plus one orders-stage and one
	// dividends-stage item (both empty against this fake server, but still
	// real hops in the stage machinery). One run drains them all.
	svc.runDueTrading212Fetches(ctx, testWorkerLogger(), "worker-1")

	meta := sourceMetaOf(t, importRepo, result.Batch.ID)
	assert.Equal(t, "ready", meta.FetchStatus, "the batch should reach ready once the last chunk naturally exhausts the provider")

	rows, err := importRepo.ListAllImportStagedRows(ctx, result.Batch.ID)
	require.NoError(t, err)
	assert.Len(t, rows, totalMovements, "every movement across all chunks should be staged exactly once, none lost to the page cap")

	seenFingerprints := map[string]bool{}
	for _, row := range rows {
		assert.False(t, seenFingerprints[row.DedupeFingerprint], "no duplicate fingerprint across chunks: %s", row.DedupeFingerprint)
		seenFingerprints[row.DedupeFingerprint] = true
		assert.Equal(t, "new", row.DedupeStatus)
	}

	// row_index must be unique and monotonic across chunks (each
	// stageParseResult call continues from where the previous one left off).
	rowIndexes := map[int]bool{}
	for _, row := range rows {
		assert.False(t, rowIndexes[row.RowIndex], "duplicate row_index %d across chunks", row.RowIndex)
		rowIndexes[row.RowIndex] = true
	}

	updatedConn, err := connService.GetImportConnection(ctx, conn.ID)
	require.NoError(t, err)
	assert.Equal(t, "2024-01-16T00:00:00Z", updatedConn.TransactionsCursor, "the persisted cursor must be the true overall newest timestamp, not just the last chunk's")
	assert.Equal(t, "ready", updatedConn.LastFetchStatus)
}

func TestBuildTransactionSpec_OnlineRowResolvesCurrencyAndIsNeedsReview(t *testing.T) {
	t.Parallel()
	row := db.ImportStagedRowRecord{
		NormalizedJSON: `{
			"date": "2024-01-02",
			"amount": "12.34",
			"commodity_hint": "EUR",
			"payee_hint": "Trading 212",
			"memo": "DIVIDEND",
			"external_ref": "ref-2"
		}`,
	}
	resolution := ImportRowResolution{
		AccountID:   3,
		CommodityID: 7,
		CategoryID:  new(int64(9)),
	}

	spec, err := buildTransactionSpec(row, resolution)
	require.NoError(t, err)

	assert.Equal(t, "posted", spec.Status)
	assert.True(t, spec.NeedsReview, "imported rows must land needs_review, never auto-approved")
	assert.Equal(t, "2024-01-02", spec.TransactionDate)
	require.Len(t, spec.JournalEntries, 1)
	postings := spec.JournalEntries[0].Postings
	require.Len(t, postings, 2, "a balanced import posting has exactly two legs")

	account := postings[0]
	assert.Equal(t, int64(3), account.AccountID)
	assert.Equal(t, int64(7), account.CommodityID)
	assert.Equal(t, "1234", string(account.QuantityValue))
	assert.Equal(t, 2, account.QuantityScale)

	offset := postings[1]
	assert.Equal(t, int64(9), offset.AccountID)
	assert.Equal(t, int64(7), offset.CommodityID)
	assert.Equal(t, "-1234", string(offset.QuantityValue))
	assert.Equal(t, 2, offset.QuantityScale)
}

// Rekenraam/rekenraam#22 review: the refresh command records its download on
// the batch and leaves the connection row alone, so both the shared count and
// Review's status must find it there.
func TestRealConnectionRefreshShowsRunningInAttention(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeFakeT212JSON(w, nil) }))
	defer server.Close()
	svc, connService, _, database := newImportFetchTestService(t)
	conn := createTestTrading212Connection(t, svc, connService, server.URL)
	ctx := context.Background()
	_, err := svc.RefreshImportConnection(ctx, RefreshImportConnectionInput{OwnerUserID: 1, ConnectionID: conn.ID})
	require.NoError(t, err)

	repository := db.NewAttentionRepository(database)
	record, err := repository.Read(ctx, BookID, "connections")
	require.NoError(t, err)
	assert.Equal(t, "running", record.Status)
	status, err := repository.Status(ctx, BookID, time.Now())
	require.NoError(t, err)
	require.Len(t, status.Connections, 1)
	assert.True(t, status.Connections[0].State.Running)
	assert.Zero(t, status.StagedFileBatches, "an online download is not a file import")
}
