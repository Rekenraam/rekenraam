package trading212

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFetchHitsRealHistoryPath locks in the corrected endpoint path — the
// original Slice 2 path (`/history/transactions`, missing `/equity`) 404s
// against the real Trading 212 API; this guards against that regressing.
func TestFetchHitsRealHistoryPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/transactions" {
			t.Fatalf("expected /api/v0/equity/history/transactions, got %s", r.URL.Path)
		}
		writeJSON(w, map[string]any{"items": []map[string]any{}, "nextPagePath": ""})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	if _, err := fetcher.Fetch(context.Background(), "test-key", "", ""); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
}

func TestFetchSinglePage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "test-key" {
			t.Fatalf("expected Authorization header test-key, got %q", got)
		}
		writeJSON(w, map[string]any{
			"items": []map[string]any{
				{"id": 1, "type": "DEPOSIT", "dateTime": "2024-01-01T00:00:00Z", "amount": "100.00", "currency": "EUR", "reference": "ref-1"},
				{"id": 2, "type": "DIVIDEND", "dateTime": "2024-01-02T00:00:00Z", "amount": "1.23", "currency": "EUR", "reference": "ref-2"},
			},
			"nextPagePath": "",
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.Fetch(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(result.Movements) != 2 {
		t.Fatalf("expected 2 movements, got %d", len(result.Movements))
	}
	if result.Cursor != "2024-01-02T00:00:00Z" {
		t.Fatalf("expected cursor to be max timestamp, got %q", result.Cursor)
	}
	if result.Movements[0].ID != "ref-1" || result.Movements[0].Amount != "100.00" {
		t.Fatalf("unexpected first movement: %+v", result.Movements[0])
	}
}

func TestFetchPaginatesAcrossPages(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.RawQuery == "cursor=page2" {
			writeJSON(w, map[string]any{
				"items": []map[string]any{
					{"id": 2, "type": "DIVIDEND", "dateTime": "2024-01-02T00:00:00Z", "amount": "1.23", "currency": "EUR", "reference": "ref-2"},
				},
				"nextPagePath": "",
			})
			return
		}
		if r.URL.Path == "/api/v0/equity/history/transactions" {
			writeJSON(w, map[string]any{
				"items": []map[string]any{
					{"id": 1, "type": "DEPOSIT", "dateTime": "2024-01-01T00:00:00Z", "amount": "100.00", "currency": "EUR", "reference": "ref-1"},
				},
				"nextPagePath": "/api/v0/equity/history/transactions?cursor=page2",
			})
			return
		}
		t.Fatalf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.Fetch(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 HTTP calls, got %d", calls)
	}
	if len(result.Movements) != 2 {
		t.Fatalf("expected 2 movements across pages, got %d", len(result.Movements))
	}
}

func TestFetchReportsHasMoreWhenPageBudgetExhausted(t *testing.T) {
	old := maxPages
	maxPages = 3
	t.Cleanup(func() { maxPages = old })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("p")
		if page == "" {
			page = "0"
		}
		n, _ := strconv.Atoi(page)
		writeJSON(w, map[string]any{
			"items": []map[string]any{
				{"id": n, "type": "DEPOSIT", "dateTime": fmt.Sprintf("2024-01-%02dT00:00:00Z", n+1), "amount": "1.00", "currency": "EUR", "reference": fmt.Sprintf("ref-%d", n)},
			},
			// Always another page: this provider never naturally exhausts,
			// so hitting maxPages is the only thing that can stop Fetch.
			"nextPagePath": fmt.Sprintf("/api/v0/equity/history/transactions?p=%d", n+1),
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.Fetch(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !result.HasMore {
		t.Fatal("expected HasMore=true when the provider still has pages beyond the budget")
	}
	if len(result.Movements) != maxPages {
		t.Fatalf("expected exactly %d movements (the page budget), got %d", maxPages, len(result.Movements))
	}
}

func TestFetchHasMoreFalseWhenProviderExhaustsNaturally(t *testing.T) {
	old := maxPages
	maxPages = 3
	t.Cleanup(func() { maxPages = old })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items":        []map[string]any{{"id": 1, "type": "DEPOSIT", "dateTime": "2024-01-01T00:00:00Z", "amount": "1.00", "currency": "EUR", "reference": "ref-1"}},
			"nextPagePath": "",
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.Fetch(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if result.HasMore {
		t.Fatal("expected HasMore=false when the provider naturally exhausts before the page budget")
	}
}

func TestFetchHasMoreFalseWhenIncrementalCursorStops(t *testing.T) {
	old := maxPages
	maxPages = 3
	t.Cleanup(func() { maxPages = old })

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			// Strictly before the cursor below, so the incremental stop
			// fires (not the same-timestamp re-scan from the "<" fix).
			"items": []map[string]any{
				{"id": 1, "type": "DEPOSIT", "dateTime": "2024-01-01T00:00:00Z", "amount": "1.00", "currency": "EUR", "reference": "ref-1"},
			},
			// Would keep paging forever if not for the incremental stop.
			"nextPagePath": "/api/v0/equity/history/transactions?p=1",
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.Fetch(context.Background(), "test-key", "2024-01-01T00:00:01Z", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if result.HasMore {
		t.Fatal("expected HasMore=false when the incremental cursor stopped pagination, not the page budget")
	}
}

// The published guide gives nextPagePath as a path from the host, so it repeats
// the /api/v0 of the base URL (docs.trading212.com, read 2026-12-27). Added to
// the base URL unchanged, page 2 was asked for at /api/v0/api/v0/... and every
// history longer than one page failed with 404.
func TestFetchFollowsTheDocumentedNextPagePath(t *testing.T) {
	for endpoint, fetch := range map[string]func(*Fetcher) (hasMore bool, err error){
		"transactions": func(f *Fetcher) (bool, error) {
			result, err := f.Fetch(context.Background(), "test-key", "", "")
			return result.HasMore, err
		},
		"orders": func(f *Fetcher) (bool, error) {
			result, err := f.FetchOrders(context.Background(), "test-key", "", "")
			return result.HasMore, err
		},
		"dividends": func(f *Fetcher) (bool, error) {
			result, err := f.FetchDividends(context.Background(), "test-key", "", "")
			return result.HasMore, err
		},
	} {
		t.Run(endpoint, func(t *testing.T) {
			path := "/api/v0/equity/history/" + endpoint
			first := path + "?limit=50"
			// Its parameters are the provider's to choose, limit included.
			second := path + "?limit=20&cursor=1760346100000&time=2026-01-01T00%3A00%3A00Z"
			var asked []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.URL.String())
				switch r.URL.String() {
				case first:
					writeJSON(w, map[string]any{"items": []any{}, "nextPagePath": second})
				case second:
					writeJSON(w, map[string]any{"items": []any{}, "nextPagePath": nil})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			hasMore, err := fetch(NewFetcher(server.Client(), server.URL+"/api/v0"))
			require.NoError(t, err)
			assert.False(t, hasMore)
			assert.Equal(t, []string{first, second}, asked)
		})
	}
}

func TestPageURLStaysOnTheConfiguredHost(t *testing.T) {
	const base = "https://live.example/api/v0"
	for path, want := range map[string]string{
		"/equity/history/orders":                  base + "/equity/history/orders",
		"/api/v0/equity/history/orders?cursor=1":  base + "/equity/history/orders?cursor=1",
		"/api/v01/equity/history/orders?cursor=1": base + "/api/v01/equity/history/orders?cursor=1",
		"//evil.example/steal":                    base + "//evil.example/steal",
	} {
		got, err := NewFetcher(nil, base).pageURL(path)
		require.NoError(t, err, path)
		assert.Equal(t, want, got)
	}
	for _, configured := range []string{base, "https://live.example"} {
		for _, path := range []string{"https://evil.example/", "HTTPS://evil.example/", "@evil.example/", ".evil.example/", ":1/", "?cursor=1", "limit=20&cursor=1"} {
			_, err := NewFetcher(nil, configured).pageURL(path)
			assert.Error(t, err, "%s with %s", path, configured)
		}
	}
}

func TestFetchRefusesAbsoluteNextPagePath(t *testing.T) {
	trapCalled := false
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trapCalled = true
		if got := r.Header.Get("Authorization"); got == "test-key" {
			t.Fatal("API key was sent to the untrusted absolute nextPagePath host")
		}
	}))
	defer trap.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []map[string]any{
				{"id": 1, "type": "DEPOSIT", "dateTime": "2024-01-01T00:00:00Z", "amount": "100.00", "currency": "EUR", "reference": "ref-1"},
			},
			// A malicious/compromised/misconfigured provider response
			// pointing pagination at an attacker-controlled absolute URL.
			"nextPagePath": trap.URL + "/steal",
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	_, err := fetcher.Fetch(context.Background(), "test-key", "", "")
	if err == nil {
		t.Fatal("expected Fetch to reject the absolute nextPagePath, got nil error")
	}
	if trapCalled {
		t.Fatal("the untrusted absolute nextPagePath host was contacted")
	}
}

func TestFetchIncrementalStopsAtCursor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []map[string]any{
				{"id": 1, "type": "DEPOSIT", "dateTime": "2024-01-01T00:00:00Z", "amount": "100.00", "currency": "EUR", "reference": "ref-1"},
				{"id": 2, "type": "DIVIDEND", "dateTime": "2024-01-02T00:00:00Z", "amount": "1.23", "currency": "EUR", "reference": "ref-2"},
				{"id": 3, "type": "FEE", "dateTime": "2024-01-03T00:00:00Z", "amount": "-0.50", "currency": "EUR", "reference": "ref-3"},
			},
			"nextPagePath": "",
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.Fetch(context.Background(), "test-key", "2024-01-02T00:00:00Z", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	// ref-2 shares the cursor's exact timestamp and is re-scanned (not
	// dropped) — see TestFetchIncludesMovementsAtExactCursorTimestamp for why
	// "<=" would silently lose same-timestamp movements. ref-1 (strictly
	// before the cursor) is still excluded.
	if len(result.Movements) != 2 || result.Movements[0].ID != "ref-2" || result.Movements[1].ID != "ref-3" {
		t.Fatalf("expected movements at or after cursor, got %+v", result.Movements)
	}
	if result.Cursor != "2024-01-03T00:00:00Z" {
		t.Fatalf("expected new cursor to advance, got %q", result.Cursor)
	}
}

// TestFetchIncludesMovementsAtExactCursorTimestamp guards against a real
// regression: an incremental fetch whose cursor is set to the timestamp
// shared by two distinct movements (e.g. a prior fetch's page boundary split
// them, or the provider timestamp resolution is coarser than actual event
// order) must not silently drop the one that wasn't recorded when the cursor
// was first advanced to that instant.
func TestFetchIncludesMovementsAtExactCursorTimestamp(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []map[string]any{
				{"id": 1, "type": "DEPOSIT", "dateTime": "2024-01-02T00:00:00Z", "amount": "50.00", "currency": "EUR", "reference": "ref-same-timestamp"},
			},
			"nextPagePath": "",
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.Fetch(context.Background(), "test-key", "2024-01-02T00:00:00Z", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(result.Movements) != 1 || result.Movements[0].ID != "ref-same-timestamp" {
		t.Fatalf("expected the same-timestamp movement to be re-scanned, not dropped, got %+v", result.Movements)
	}
}

// A 429 after at least one page keeps what was read. Dropping it made every
// attempt start again, so a history longer than the provider's 20 requests a
// minute never finished (https://github.com/Rekenraam/rekenraam/issues/333).
func TestFetchRateLimitedPartwayKeepsThePagesRead(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 3 {
			w.Header().Set("Retry-After", "40")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writeJSON(w, map[string]any{
			"items":        []map[string]any{{"id": calls, "type": "DEPOSIT", "dateTime": fmt.Sprintf("2024-01-%02dT00:00:00Z", 10-calls), "amount": "1.00", "currency": "EUR", "reference": fmt.Sprintf("ref-%d", calls)}},
			"nextPagePath": fmt.Sprintf("/api/v0/equity/history/transactions?p=%d", calls),
		})
	}))
	defer server.Close()

	started := time.Now()
	result, err := NewFetcher(server.Client(), server.URL+"/api/v0").Fetch(context.Background(), "test-key", "", "")
	require.NoError(t, err)
	assert.Less(t, time.Since(started), 20*time.Second, "the fetcher must not wait itself")
	assert.Equal(t, 3, calls)
	assert.Len(t, result.Movements, 2)
	assert.Equal(t, "2024-01-09T00:00:00Z", result.Cursor)
	assert.True(t, result.HasMore)
	assert.Equal(t, "/api/v0/equity/history/transactions?p=2", result.NextPageToken, "the refused page is asked for again")
	assert.Equal(t, 40*time.Second, result.RetryAfter)
}

func TestFetchRateLimitedOnTheFirstPageIsAFailedAttempt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "40")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	_, err := NewFetcher(server.Client(), server.URL+"/api/v0").Fetch(context.Background(), "test-key", "", "")
	require.ErrorIs(t, err, ErrRateLimited)
	var limited RateLimitError
	require.ErrorAs(t, err, &limited)
	assert.Equal(t, 40*time.Second, limited.RetryAfter)
}

func TestRetryDelay(t *testing.T) {
	// The provider's clock is an hour ahead of this machine's.
	now := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	provider := now.Add(time.Hour)
	reset := func(at time.Time) string { return strconv.FormatInt(at.Unix(), 10) }
	for name, tc := range map[string]struct {
		header map[string]string
		want   time.Duration
	}{
		"nothing sent":               {nil, defaultRetryAfter},
		"retry-after":                {map[string]string{"Retry-After": "7"}, 7 * time.Second},
		"retry-after zero":           {map[string]string{"Retry-After": "0"}, 0},
		"retry-after too long":       {map[string]string{"Retry-After": "86400"}, maxRetryAfter},
		"retry-after overflows":      {map[string]string{"Retry-After": "9223372036854775807"}, maxRetryAfter},
		"retry-after unreadable":     {map[string]string{"Retry-After": "soon"}, defaultRetryAfter},
		"retry-after negative":       {map[string]string{"Retry-After": "-5"}, defaultRetryAfter},
		"reset by provider's clock":  {map[string]string{"x-ratelimit-reset": reset(provider.Add(42 * time.Second)), "Date": provider.Format(http.TimeFormat)}, 42 * time.Second},
		"reset without a date":       {map[string]string{"x-ratelimit-reset": reset(now.Add(42 * time.Second))}, 42 * time.Second},
		"reset already passed":       {map[string]string{"x-ratelimit-reset": reset(now.Add(-time.Minute))}, 0},
		"reset too far away":         {map[string]string{"x-ratelimit-reset": reset(now.Add(48 * time.Hour))}, maxRetryAfter},
		"reset in milliseconds":      {map[string]string{"x-ratelimit-reset": "1782820842000"}, maxRetryAfter},
		"retry-after goes before it": {map[string]string{"Retry-After": "7", "x-ratelimit-reset": reset(now.Add(42 * time.Second))}, 7 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			header := http.Header{}
			for key, value := range tc.header {
				header.Set(key, value)
			}
			assert.Equal(t, tc.want, retryDelay(header, now))
		})
	}
}

func TestFetchUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	_, err := fetcher.Fetch(context.Background(), "bad-key", "", "")
	if err != ErrUnauthorized {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}
}

func TestProbeUsesAccountSummaryEndpointAndSucceeds(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/account/summary" {
			t.Fatalf("expected probe to hit the account summary endpoint, got %s", r.URL.Path)
		}
		writeJSON(w, map[string]any{})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	if err := fetcher.Probe(context.Background(), "test-key"); err != nil {
		t.Fatalf("Probe: %v", err)
	}
}

func TestProbeUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	if err := fetcher.Probe(context.Background(), "bad-key"); err != ErrUnauthorized {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}
}

func TestProbeRateLimitedDoesNotAcceptTheKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	if err := fetcher.Probe(context.Background(), "unchecked-key"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
}

func TestFetchRespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()

	_, err := NewFetcher(server.Client(), server.URL+"/api/v0").Fetch(ctx, "test-key", "", "")
	require.ErrorIs(t, err, context.Canceled)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// --- FetchOrders / FetchDividends (B-T212-INVST / Slice 4b) ---

func TestFetchOrdersHitsRealPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/orders" {
			t.Fatalf("expected /api/v0/equity/history/orders, got %s", r.URL.Path)
		}
		writeJSON(w, map[string]any{"items": []map[string]any{}, "nextPagePath": ""})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	if _, err := fetcher.FetchOrders(context.Background(), "test-key", "", ""); err != nil {
		t.Fatalf("FetchOrders: %v", err)
	}
}

func TestFetchOrdersPreservesUnsupportedFillType(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": []map[string]any{{
			"order": map[string]any{"id": 1, "side": "BUY", "status": "CANCELLED"},
			"fill":  map[string]any{"id": 2, "type": "FOP_CORRECTION", "filledAt": "2026-06-01T10:00:00Z", "quantity": "2"},
		}}})
	}))
	defer server.Close()
	result, err := NewFetcher(server.Client(), server.URL+"/api/v0").FetchOrders(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Fills) != 1 || result.Fills[0].FillType != "FOP_CORRECTION" || result.Fills[0].OrderStatus != "CANCELLED" {
		t.Fatalf("provider facts lost: %+v", result.Fills)
	}
}

func TestFetchDividendsHitsRealPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v0/equity/history/dividends" {
			t.Fatalf("expected /api/v0/equity/history/dividends, got %s", r.URL.Path)
		}
		writeJSON(w, map[string]any{"items": []map[string]any{}, "nextPagePath": ""})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	if _, err := fetcher.FetchDividends(context.Background(), "test-key", "", ""); err != nil {
		t.Fatalf("FetchDividends: %v", err)
	}
}

// writeGoldenOrderJSON mirrors the real /equity/history/orders response
// shape verified 2026-07-03 against the published OpenAPI spec: a
// {order, fill} pair per item, not a flat object.
func writeGoldenOrderJSON(w http.ResponseWriter, nextPagePath string) {
	writeJSON(w, map[string]any{
		"items": []map[string]any{
			{
				"order": map[string]any{
					"status": "CANCELLED", "id": 111, "ticker": "AAPL_US_EQ", "side": "BUY", "currency": "USD",
					"instrument": map[string]any{"ticker": "AAPL_US_EQ", "isin": "US0378331005", "name": "Apple Inc.", "currency": "USD"},
				},
				// walletImpact.currency deliberately differs from order.currency:
				// a multi-currency account can trade a USD-priced instrument while
				// its wallet settles net_value in EUR (the provider converts
				// internally) — this golden fixture guards against conflating
				// the two (see OrderFill.NetValueCurrency's doc comment).
				"fill": map[string]any{"type": "TRADE",
					"id": 222, "filledAt": "2024-02-01T10:00:00Z", "price": "150.25", "quantity": "2",
					"walletImpact": map[string]any{"currency": "EUR", "netValue": "-278.50"},
				},
			},
		},
		"nextPagePath": nextPagePath,
	})
}

func TestFetchOrdersParsesRealShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGoldenOrderJSON(w, "")
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.FetchOrders(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatalf("FetchOrders: %v", err)
	}
	if len(result.Fills) != 1 {
		t.Fatalf("expected 1 fill, got %d", len(result.Fills))
	}
	fill := result.Fills[0]
	if fill.FillType != "TRADE" || fill.OrderStatus != "CANCELLED" {
		t.Fatalf("lost fill taxonomy: %+v", fill)
	}
	if fill.FillID != "222" || fill.OrderID != "111" {
		t.Fatalf("unexpected ids: %+v", fill)
	}
	if fill.Ticker != "AAPL_US_EQ" || fill.ISIN != "US0378331005" {
		t.Fatalf("unexpected instrument fields: %+v", fill)
	}
	if fill.Side != "BUY" || fill.Quantity != "2" || fill.Price != "150.25" || fill.Currency != "USD" {
		t.Fatalf("unexpected order/fill fields: %+v", fill)
	}
	if fill.NetValue != "-278.50" {
		t.Fatalf("expected wallet impact net value passed through raw, got %q", fill.NetValue)
	}
	if fill.NetValueCurrency != "EUR" {
		t.Fatalf("expected NetValueCurrency from walletImpact.currency (distinct from the order's own Currency=USD), got %q", fill.NetValueCurrency)
	}
	if fill.FilledAt != "2024-02-01T10:00:00Z" {
		t.Fatalf("unexpected filledAt: %q", fill.FilledAt)
	}
	if result.Cursor != "2024-02-01T10:00:00Z" {
		t.Fatalf("expected cursor to track filledAt, got %q", result.Cursor)
	}
}

func TestFetchOrdersIncrementalCursorStopsOnFilledAt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []map[string]any{
				{
					"order": map[string]any{"id": 1, "ticker": "AAPL_US_EQ", "side": "BUY", "currency": "USD", "instrument": map[string]any{"ticker": "AAPL_US_EQ", "isin": "US0378331005"}},
					"fill":  map[string]any{"type": "TRADE", "id": 1, "filledAt": "2024-01-01T00:00:00Z", "price": "1", "quantity": "1", "walletImpact": map[string]any{"netValue": "-1"}},
				},
			},
			"nextPagePath": "/api/v0/equity/history/orders?p=1",
		})
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.FetchOrders(context.Background(), "test-key", "2024-01-01T00:00:01Z", "")
	if err != nil {
		t.Fatalf("FetchOrders: %v", err)
	}
	if len(result.Fills) != 0 {
		t.Fatalf("expected the fill strictly before the cursor to stop pagination without being included, got %d", len(result.Fills))
	}
	if result.HasMore {
		t.Fatal("expected HasMore=false when the incremental cursor stopped pagination")
	}
}

// writeGoldenDividendJSON mirrors the real /equity/history/dividends response shape.
func writeGoldenDividendJSON(w http.ResponseWriter, nextPagePath string) {
	writeJSON(w, map[string]any{
		"items": []map[string]any{
			{
				"ticker": "AAPL_US_EQ", "quantity": "10", "amount": "4.32", "currency": "EUR",
				"paidOn": "2024-03-01T00:00:00Z", "reference": "div-ref-1", "type": "DIVIDEND",
				"instrument": map[string]any{"ticker": "AAPL_US_EQ", "isin": "US0378331005", "name": "Apple Inc.", "currency": "USD"},
			},
		},
		"nextPagePath": nextPagePath,
	})
}

func TestFetchDividendsParsesRealShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeGoldenDividendJSON(w, "")
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.FetchDividends(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatalf("FetchDividends: %v", err)
	}
	if len(result.Dividends) != 1 {
		t.Fatalf("expected 1 dividend, got %d", len(result.Dividends))
	}
	div := result.Dividends[0]
	if div.Reference != "div-ref-1" || div.Ticker != "AAPL_US_EQ" || div.ISIN != "US0378331005" {
		t.Fatalf("unexpected identity fields: %+v", div)
	}
	if div.Quantity != "10" || div.Amount != "4.32" || div.Currency != "EUR" {
		t.Fatalf("unexpected amount fields: %+v", div)
	}
	if div.Type != "DIVIDEND" || div.PaidOn != "2024-03-01T00:00:00Z" {
		t.Fatalf("unexpected type/paidOn: %+v", div)
	}
	if result.Cursor != "2024-03-01T00:00:00Z" {
		t.Fatalf("expected cursor to track paidOn, got %q", result.Cursor)
	}
}

func TestFetchDividendsPaginatesAcrossPages(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.RawQuery == "cursor=page2" {
			writeJSON(w, map[string]any{
				"items": []map[string]any{
					{"ticker": "MSFT_US_EQ", "quantity": "1", "amount": "1.00", "currency": "EUR", "paidOn": "2024-03-02T00:00:00Z", "reference": "div-ref-2", "type": "DIVIDEND"},
				},
				"nextPagePath": "",
			})
			return
		}
		writeGoldenDividendJSON(w, "/api/v0/equity/history/dividends?cursor=page2")
	}))
	defer server.Close()

	fetcher := NewFetcher(server.Client(), server.URL+"/api/v0")
	result, err := fetcher.FetchDividends(context.Background(), "test-key", "", "")
	if err != nil {
		t.Fatalf("FetchDividends: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 HTTP calls, got %d", calls)
	}
	if len(result.Dividends) != 2 {
		t.Fatalf("expected 2 dividends across pages, got %d", len(result.Dividends))
	}
}

// The breakdown is evidence: every entry, unknown names and extra fields
// included, survives with its exact number text, and "not sent" stays
// different from "sent empty".
func TestFetchOrdersKeepsFillTaxesExactlyAsSent(t *testing.T) {
	const twoEntries = `[{"name":"STAMP_DUTY_RESERVE_TAX","quantity":0.10,"currency":"GBP","chargedAt":"2026-06-01T10:00:00Z"},` +
		`{"name":"SOME_NEW_LEVY","quantity":-12345678901234567.890,"currency":"USD","chargedAt":"2026-06-02T10:00:00Z","extra":true}]`
	for name, test := range map[string]struct{ impact, fxRate, taxes string }{
		"two entries":  {`"fxRate": 1.17250, "taxes": ` + strings.ReplaceAll(twoEntries, ",", " ,\n "), "1.17250", twoEntries},
		"empty list":   {`"fxRate": 1, "taxes": [ ]`, "1", "[]"},
		"not sent":     {`"realisedProfitLoss": 1`, "", ""},
		"null":         {`"fxRate": null, "taxes": null`, "", ""},
		"unknown kind": {`"fxRate": {"rate": 1.10}, "taxes": {"later": "shape"}`, `{"rate":1.10}`, `{"later":"shape"}`},
		"other text":   {`"fxRate": "", "taxes": "n/a"`, `""`, `"n/a"`},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"items":[{"order":{"id":1,"side":"BUY"},"fill":{"type":"TRADE","id":2,"filledAt":"2026-06-01T10:00:00Z",` +
					`"walletImpact":{"currency":"GBP","netValue":-100.10,` + test.impact + `}}}],"nextPagePath":null}`))
			}))
			defer server.Close()
			result, err := NewFetcher(server.Client(), server.URL+"/api/v0").FetchOrders(context.Background(), "test-key", "", "")
			if err != nil {
				t.Fatalf("FetchOrders: %v", err)
			}
			if len(result.Fills) != 1 {
				t.Fatalf("expected 1 fill, got %d", len(result.Fills))
			}
			if fill := result.Fills[0]; fill.Taxes != test.taxes || fill.FXRate != test.fxRate || fill.NetValue != "-100.10" {
				t.Fatalf("breakdown changed: taxes=%q fxRate=%q net=%q", fill.Taxes, fill.FXRate, fill.NetValue)
			}
		})
	}
}
