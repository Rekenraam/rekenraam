package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An import commit's outcome no longer depends on the request that started
// it (#154). These tests go through a real HTTP server and client, as the
// reproduction in the issue did.

type importCommitHTTPFixture struct {
	handler  http.Handler
	database *sql.DB
	server   *httptest.Server
	cookie   *http.Cookie
	csrf     string
	batchID  int64
	rows     int
}

// newImportCommitHTTPFixture stages rows resolved QIF bank rows behind a
// real server; configure adjusts the server before it starts.
func newImportCommitHTTPFixture(t *testing.T, rows int, configure func(*http.Server)) importCommitHTTPFixture {
	t.Helper()
	handler, database := newSetupTestHandler(t)
	cookie, csrf, eur, checking, groceries := bootstrapImportAPITest(t, handler)

	var qif strings.Builder
	for index := range rows {
		qif.WriteString(qifRow("06/01/26", fmt.Sprintf("-%d.%02d", 1+index/100, index%100), "Shop "+strconv.Itoa(index)))
	}
	started := startQIFImportForSession(t, handler, cookie, csrf, "many.qif", qif.String(), http.StatusCreated)
	var rowIDs []int64
	suffix := "?limit=200"
	for {
		page := getImportBatchForSession(t, handler, cookie, started.Batch.ID, suffix, http.StatusOK)
		for _, row := range page.Rows {
			rowIDs = append(rowIDs, row.ID)
		}
		if page.NextCursor == nil {
			break
		}
		suffix = "?limit=200&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	require.Len(t, rowIDs, rows)
	patchImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID,
		resolutionPatchBody(t, checking.ID, eur, groceries.ID, rowIDs...), http.StatusNoContent)

	server := httptest.NewUnstartedServer(handler)
	if configure != nil {
		configure(server.Config)
	}
	server.Start()
	t.Cleanup(server.Close)
	return importCommitHTTPFixture{handler: handler, database: database, server: server, cookie: cookie, csrf: csrf, batchID: started.Batch.ID, rows: rows}
}

func (f importCommitHTTPFixture) commitRequest(t *testing.T, ctx context.Context, idempotencyKey string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		f.server.URL+"/api/v1/imports/"+strconv.FormatInt(f.batchID, 10)+"/commit", strings.NewReader("{}"))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, f.csrf)
	if idempotencyKey != "" {
		req.Header.Set(idempotencyKeyHeader, idempotencyKey)
	}
	setSameOrigin(req)
	req.AddCookie(f.cookie)
	return req
}

func (f importCommitHTTPFixture) latestRun(t *testing.T) *importCommitRunResponse {
	t.Helper()
	return getImportBatchForSession(t, f.handler, f.cookie, f.batchID, "?limit=1", http.StatusOK).CommitRun
}

// assertEveryRowCommittedOnce checks the batch's rows, identities and
// ledger: each row committed once, with one identity and one transaction.
func (f importCommitHTTPFixture) assertEveryRowCommittedOnce(t *testing.T) {
	t.Helper()
	var committed, identities, transactions int
	require.NoError(t, f.database.QueryRow(`SELECT COUNT(*) FROM import_staged_rows WHERE batch_id = ? AND commit_status = 'committed'`, f.batchID).Scan(&committed))
	require.NoError(t, f.database.QueryRow(`SELECT COUNT(*) FROM import_commit_identities`).Scan(&identities))
	require.NoError(t, f.database.QueryRow(`SELECT COUNT(*) FROM import_commit_identity_effects`).Scan(&transactions))
	assert.Equal(t, f.rows, committed)
	assert.Equal(t, f.rows, identities)
	assert.Equal(t, f.rows, transactions, "one ledger effect per row")
}

func TestImportCommitHTTPClientThatDisconnectsAfterStartingStillCommitsEveryRow(t *testing.T) {
	t.Parallel()
	f := newImportCommitHTTPFixture(t, 1000, nil)

	// The client reads the status line and goes away: a closed tab, a phone
	// going to sleep, a proxy timeout.
	ctx, disconnect := context.WithCancel(context.Background())
	res, err := f.server.Client().Do(f.commitRequest(t, ctx, ""))
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, res.StatusCode)
	disconnect()
	_ = res.Body.Close()

	run := f.latestRun(t)
	require.NotNil(t, run, "the started commit is recorded before the response")
	finished := waitForImportCommitRun(t, f.handler, f.cookie, f.batchID, run.ID)
	require.Equal(t, "finished", finished.Status)
	require.NotNil(t, finished.Result)
	assert.Equal(t, 1000, finished.Result.CommittedCount)
	assert.Equal(t, "committed", finished.Result.Status)
	f.assertEveryRowCommittedOnce(t)
}

func TestImportCommitHTTPResponseDeadlineShorterThanTheCommitKeepsTheOutcome(t *testing.T) {
	t.Parallel()
	// The deadline bounds writing the response, not the commit: production's
	// is 30 s, the issue reproduced the loss with 2 s.
	const deadline = 2 * time.Second
	// 400 rows take longer than the deadline (about 6 ms each, #152).
	f := newImportCommitHTTPFixture(t, 400, func(server *http.Server) { server.WriteTimeout = deadline })

	began := time.Now()
	res, err := f.server.Client().Do(f.commitRequest(t, context.Background(), ""))
	require.NoError(t, err, "the response is not lost")
	defer res.Body.Close()
	require.Equal(t, http.StatusAccepted, res.StatusCode)
	var started startImportCommitResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&started))
	assert.Equal(t, "/api/v1/imports/"+strconv.FormatInt(f.batchID, 10), started.StatusURL)

	finished := waitForImportCommitRun(t, f.handler, f.cookie, f.batchID, started.CommitRun.ID)
	require.NotNil(t, finished.Result, "a later batch read reports the final counts")
	assert.Equal(t, 400, finished.Result.CommittedCount)
	assert.Equal(t, 0, finished.Result.FailedCount)
	assert.Equal(t, 400, finished.ProcessedRows)
	t.Logf("commit of 400 rows finished %s after the start (response deadline %s)", time.Since(began).Round(time.Millisecond), deadline)
	f.assertEveryRowCommittedOnce(t)
}

func TestImportCommitHTTPDuplicateStartsRunOneCommit(t *testing.T) {
	t.Parallel()
	f := newImportCommitHTTPFixture(t, 50, nil)

	// A double click and a second tab, sent together.
	statuses := make(chan int, 4)
	codes := make(chan string, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			res, err := f.server.Client().Do(f.commitRequest(t, context.Background(), ""))
			if !assert.NoError(t, err) {
				return
			}
			defer res.Body.Close()
			statuses <- res.StatusCode
			if res.StatusCode == http.StatusConflict {
				var body struct {
					Error struct {
						Code string `json:"code"`
					} `json:"error"`
				}
				assert.NoError(t, json.NewDecoder(res.Body).Decode(&body))
				codes <- body.Error.Code
			}
		})
	}
	wg.Wait()
	close(statuses)
	close(codes)
	accepted := 0
	for status := range statuses {
		if status == http.StatusAccepted {
			accepted++
			continue
		}
		assert.Equal(t, http.StatusConflict, status)
	}
	for code := range codes {
		assert.Equal(t, "IMPORT_COMMIT_IN_PROGRESS", code)
	}
	assert.Equal(t, 1, accepted, "one commit run")

	run := f.latestRun(t)
	require.NotNil(t, run)
	waitForImportCommitRun(t, f.handler, f.cookie, f.batchID, run.ID)
	var runs int
	require.NoError(t, f.database.QueryRow(`SELECT COUNT(*) FROM import_commit_runs WHERE batch_id = ?`, f.batchID).Scan(&runs))
	assert.Equal(t, 1, runs)
	f.assertEveryRowCommittedOnce(t)
}

func TestImportCommitHTTPRetryAfterALostStartRecoversTheSameRun(t *testing.T) {
	t.Parallel()
	f := newImportCommitHTTPFixture(t, 20, nil)

	first, err := f.server.Client().Do(f.commitRequest(t, context.Background(), "commit-key-1"))
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, first.StatusCode)
	var started startImportCommitResponse
	require.NoError(t, json.NewDecoder(first.Body).Decode(&started))
	require.NoError(t, first.Body.Close())
	waitForImportCommitRun(t, f.handler, f.cookie, f.batchID, started.CommitRun.ID)

	// The 202 was lost; the screen retries with the same key after the run
	// has already finished.
	retry, err := f.server.Client().Do(f.commitRequest(t, context.Background(), "commit-key-1"))
	require.NoError(t, err)
	defer retry.Body.Close()
	require.Equal(t, http.StatusAccepted, retry.StatusCode)
	assert.Equal(t, "true", retry.Header.Get(idempotentReplayedHeader))
	var replayed startImportCommitResponse
	body, err := io.ReadAll(retry.Body)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &replayed))
	assert.Equal(t, started.CommitRun.ID, replayed.CommitRun.ID, "the retry names the run it started")
	assert.Equal(t, replayed.StatusURL, retry.Header.Get("Location"), "a replay repeats the documented Location")

	var runs int
	require.NoError(t, f.database.QueryRow(`SELECT COUNT(*) FROM import_commit_runs WHERE batch_id = ?`, f.batchID).Scan(&runs))
	assert.Equal(t, 1, runs)
	f.assertEveryRowCommittedOnce(t)
}

// One key and body sent to another batch's commit is another request: the
// fingerprint is the concrete path, not the route pattern (#154 review).
func TestImportCommitHTTPKeyReusedOnAnotherBatchIsRefused(t *testing.T) {
	t.Parallel()
	f := newImportCommitHTTPFixture(t, 3, nil)
	other := startQIFImportForSession(t, f.handler, f.cookie, f.csrf, "other.qif",
		qifRow("06/02/26", "-9.99", "Other shop"), http.StatusCreated)

	first, err := f.server.Client().Do(f.commitRequest(t, context.Background(), "commit-key-1"))
	require.NoError(t, err)
	require.NoError(t, first.Body.Close())
	require.Equal(t, http.StatusAccepted, first.StatusCode)

	otherBatch := f
	otherBatch.batchID = other.Batch.ID
	res, err := f.server.Client().Do(otherBatch.commitRequest(t, context.Background(), "commit-key-1"))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusConflict, res.StatusCode)
	var refused errorResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&refused))
	assert.Equal(t, requestKeyReusedCode, refused.Error.Code)
	assert.Empty(t, res.Header.Get(idempotentReplayedHeader))
	assert.Nil(t, otherBatch.latestRun(t), "the other batch has no run")
}

// A start whose run committed but whose response was never stored (the
// process stopped, or storing it failed) is answered from that run, not
// refused as unavailable (#154 review).
func TestImportCommitHTTPRetryAfterAnUnstoredStartRecoversTheSameRun(t *testing.T) {
	t.Parallel()
	f := newImportCommitHTTPFixture(t, 5, nil)

	first, err := f.server.Client().Do(f.commitRequest(t, context.Background(), "commit-key-1"))
	require.NoError(t, err)
	var started startImportCommitResponse
	require.NoError(t, json.NewDecoder(first.Body).Decode(&started))
	require.NoError(t, first.Body.Close())
	require.Equal(t, http.StatusAccepted, first.StatusCode)
	_, err = f.database.Exec(`UPDATE request_keys SET response_status = NULL, response_body = NULL`)
	require.NoError(t, err)

	retry, err := f.server.Client().Do(f.commitRequest(t, context.Background(), "commit-key-1"))
	require.NoError(t, err)
	defer retry.Body.Close()
	require.Equal(t, http.StatusAccepted, retry.StatusCode)
	assert.Equal(t, "true", retry.Header.Get(idempotentReplayedHeader))
	var recovered startImportCommitResponse
	require.NoError(t, json.NewDecoder(retry.Body).Decode(&recovered))
	assert.Equal(t, started.CommitRun.ID, recovered.CommitRun.ID, "the retry names the run its start recorded")
	assert.Equal(t, started.StatusURL, recovered.StatusURL)
	assert.Equal(t, started.StatusURL, retry.Header.Get("Location"), "a rebuilt answer carries the documented Location")

	waitForImportCommitRun(t, f.handler, f.cookie, f.batchID, started.CommitRun.ID)
	var runs int
	require.NoError(t, f.database.QueryRow(`SELECT COUNT(*) FROM import_commit_runs WHERE batch_id = ?`, f.batchID).Scan(&runs))
	assert.Equal(t, 1, runs)
	f.assertEveryRowCommittedOnce(t)
}
