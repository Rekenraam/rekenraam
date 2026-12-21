package appruntime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/app"
	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/exact"
)

// The Reports and Planning overviews read their cards from one book snapshot
// on the WAL reader
// (https://github.com/Rekenraam/rekenraam/issues/180). Each read pauses
// between two of its cards while a transaction saves: the save commits during
// the pause, and the paused response keeps the state the read started on. The writer-pool control runs
// the same read on the single writer connection and shows the save queuing.
func TestSectionOverviewsAllowConcurrentTransactionSave(t *testing.T) {
	for _, overview := range []struct {
		name string
		test func(*testing.T, bool)
	}{
		{"reports", testReportsOverviewSnapshotAndSave},
		{"planning", testPlanningOverviewSnapshotAndSave},
	} {
		t.Run(overview.name, func(t *testing.T) {
			for _, mode := range []struct {
				name          string
				writerControl bool
			}{{"runtime", false}, {"writer_pool_control", true}} {
				t.Run(mode.name, func(t *testing.T) { overview.test(t, mode.writerControl) })
			}
		})
	}
}

// overlapRead pauses read at barrier, saves body meanwhile and returns the
// paused read's response with the save's.
func overlapRead(t *testing.T, ctx context.Context, r *Runtime, client runtimeLedgerClient, barrier *snapshotBarrier, path, body string, writerControl bool) (paused, saved *httptest.ResponseRecorder) {
	t.Helper()
	read := client.startRequest(ctx, http.MethodGet, path, "")
	release := barrier.await(t, ctx, read)
	require.Equal(t, 1, r.readOnly.Stats().InUse, "the overview should hold its snapshot on the read pool")
	if !writerControl {
		require.Zero(t, r.database.Stats().InUse, "the overview should leave the writer available")
	}
	waits := r.database.Stats().WaitCount
	save := client.startRequest(ctx, http.MethodPost, "/api/v1/transactions", body)
	if writerControl {
		require.Eventually(t, func() bool {
			return r.database.Stats().WaitCount > waits
		}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
		require.Empty(t, save, "the save cannot respond while the overview holds the writer")
		close(release)
		saved = awaitRuntimeResponse(t, ctx, save)
	} else {
		saved = awaitRuntimeResponse(t, ctx, save)
		require.Empty(t, read, "the save must finish while the overview is still paused")
		close(release)
	}
	require.Equal(t, http.StatusCreated, saved.Code, saved.Body.String())
	paused = awaitRuntimeResponse(t, ctx, read)
	require.EqualValues(t, 1, barrier.matches.Load(), "the overview should read one snapshot")
	return paused, saved
}

func testReportsOverviewSnapshotAndSave(t *testing.T, writerControl bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	r := openLedgerSnapshotTestRuntime(t, ctx, writerControl)
	client, _, postings := seedLedgerOverlapBook(t, ctx, r.Handler())
	checking, usd := postings[0].AccountID, postings[0].CommodityID
	groceries := readRuntimeJSON[struct{ ID int64 }](t, client.request(ctx, http.MethodPost, "/api/v1/categories",
		`{"name":"Groceries","category_type":"expense"}`), http.StatusCreated).ID
	// Pin the owner day on every request that follows, as the app pins it
	// once per request, so setup and both reads share one month-to-date
	// whenever the test runs.
	const asOf = "2026-06-15"
	ctx = db.WithOwnerToday(ctx, asOf)
	expense := func(amount int) string {
		return fmt.Sprintf(`{"transaction_date":%q,"journal_entries":[{"entry_date":%q,"postings":[
			{"account_id":%d,"commodity_id":%d,"quantity_value":"%d","quantity_scale":0},
			{"account_id":%d,"commodity_id":%d,"quantity_value":"%d","quantity_scale":0}]}]}`,
			asOf, asOf, groceries, usd, amount, checking, usd, -amount)
	}
	spent := client.request(ctx, http.MethodPost, "/api/v1/transactions", expense(20))
	require.Equal(t, http.StatusCreated, spent.Code, spent.Body.String())

	// Pause once Spending's postings query has run (it alone reads the
	// payee), when Cashflow prepares its account read.
	barrier := watchSnapshotReads(t, ctx, r.readOnly, 1,
		snapshotColumn{"transaction_versions", "payee_id"}, snapshotColumn{"account_versions", "allows_postings"})
	paused, _ := overlapRead(t, ctx, r, client, barrier, "/api/v1/reports/overview", expense(5), writerControl)

	// Spending and the Cashflow outflow agree on the paused state, and a
	// fresh read includes the expense in both.
	checkReportsOverviewMonth(t, decodeReportsOverview(t, paused), asOf, 2000)
	checkReportsOverviewMonth(t, readReportsOverview(t, ctx, client), asOf, 2500)
}

type runtimeReportsOverview struct {
	AsOf     string `json:"as_of"`
	Spending struct {
		Status  string
		Summary *app.ReportHeadline
	}
	Cashflow struct {
		Status  string
		Summary *app.ReportHeadline
	}
}

func readReportsOverview(t *testing.T, ctx context.Context, client runtimeLedgerClient) runtimeReportsOverview {
	t.Helper()
	return decodeReportsOverview(t, client.request(ctx, http.MethodGet, "/api/v1/reports/overview", ""))
}

func decodeReportsOverview(t *testing.T, res *httptest.ResponseRecorder) runtimeReportsOverview {
	t.Helper()
	return readRuntimeJSON[runtimeReportsOverview](t, res, http.StatusOK)
}

// checkReportsOverviewMonth expects the read on asOf, cents of USD spent in
// its month, and the same cents leaving cash.
func checkReportsOverviewMonth(t *testing.T, overview runtimeReportsOverview, asOf string, cents int64) {
	t.Helper()
	require.Equal(t, asOf, overview.AsOf, "the read uses the pinned owner day")
	for _, card := range []struct {
		name    string
		status  string
		summary *app.ReportHeadline
		cents   int64
	}{
		{"spending", overview.Spending.Status, overview.Spending.Summary, cents},
		{"cashflow", overview.Cashflow.Status, overview.Cashflow.Summary, -cents},
	} {
		require.Equal(t, "ok", card.status, card.name)
		require.NotNil(t, card.summary, card.name)
		require.Equal(t, "ready", card.summary.State, card.name)
		require.Equal(t, []app.OverviewAmount{{Code: "USD", Value: exact.New(card.cents), Scale: 2}}, card.summary.Amounts, card.name)
	}
}

func testPlanningOverviewSnapshotAndSave(t *testing.T, writerControl bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	r := openLedgerSnapshotTestRuntime(t, ctx, writerControl)
	client, saveBody, _ := seedLedgerOverlapBook(t, ctx, r.Handler())

	// Pause after the budget read, when the recurring card prepares its count.
	barrier := watchSnapshotReads(t, ctx, r.readOnly, 1,
		snapshotColumn{"budget_targets", "quantity_value"}, snapshotColumn{"recurring_occurrences", "status"})
	paused, _ := overlapRead(t, ctx, r, client, barrier, "/api/v1/planning/overview", saveBody, writerControl)

	overview := readRuntimeJSON[struct {
		Budget, Recurring, Forecast struct{ Status string }
	}](t, paused, http.StatusOK)
	require.Equal(t, "ok", overview.Budget.Status)
	require.Equal(t, "ok", overview.Recurring.Status)
	require.Equal(t, "ok", overview.Forecast.Status)
}
