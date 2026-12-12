package appruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/app"
	"rekenraam/backend/internal/exact"
)

func TestLedgerSnapshotsAllowConcurrentTransactionSave(t *testing.T) {
	routes := []struct {
		name          string
		path          string
		checkBalances func(*testing.T, *httptest.ResponseRecorder, int64, runtimeBalance)
	}{
		{"ledger_overview", "/api/v1/ledger/overview?as_of=2026-06-30", checkOverviewSnapshotBalance},
		{"ledger_account_detail", "/api/v1/ledger/accounts/{account_id}?as_of=2026-06-30", checkOverviewSnapshotBalance},
		{"net_worth_point", "/api/v1/ledger/net-worth?as_of=2026-06-30", checkNetWorthSnapshotBalance},
		{"net_worth_series", "/api/v1/reports/net-worth?start_date=2026-01-01&end_date=2026-06-30&bucket=month", checkNetWorthSeriesSnapshotBalances},
		{"reports_overview", "/api/v1/reports/overview", checkReportsOverviewNetWorth},
	}
	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			for _, mode := range []struct {
				name          string
				writerControl bool
			}{{"runtime", false}, {"writer_pool_control", true}} {
				t.Run(mode.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
					defer cancel()
					r := openLedgerSnapshotTestRuntime(t, ctx, mode.writerControl)
					client, saveBody, postings := seedLedgerOverlapBook(t, ctx, r.Handler())
					deposit := postings[0]
					path := strings.ReplaceAll(route.path, "{account_id}", strconv.FormatInt(deposit.AccountID, 10))
					barrier := watchLedgerFolds(t, ctx, r.readOnly, 1)

					read := client.startRequest(ctx, http.MethodGet, path, "")
					release := barrier.await(t, ctx, read)
					require.Equal(t, 1, r.readOnly.Stats().InUse)
					if !mode.writerControl {
						require.Zero(t, r.database.Stats().InUse, "the ledger snapshot should leave the writer available")
					}
					waits := r.database.Stats().WaitCount
					save := client.startRequest(ctx, http.MethodPost, "/api/v1/transactions", saveBody)
					if mode.writerControl {
						require.Eventually(t, func() bool {
							return r.database.Stats().WaitCount > waits
						}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
						require.Empty(t, save, "the save must wait for the ledger snapshot to release the writer")
						close(release)
					}
					checkRuntimeSavedJournal(t, ctx, client, awaitRuntimeResponse(t, ctx, save), postings)
					if !mode.writerControl {
						require.Empty(t, read, "the save and read-back must finish while the ledger snapshot is paused")
						close(release)
					}

					route.checkBalances(t, awaitRuntimeResponse(t, ctx, read), deposit.AccountID,
						runtimeBalance{CommodityID: deposit.CommodityID, Value: "100"})
					route.checkBalances(t, client.request(ctx, http.MethodGet, path, ""), deposit.AccountID,
						runtimeBalance{CommodityID: deposit.CommodityID, Value: "150"})
				})
			}
		})
	}
}

func checkOverviewSnapshotBalance(t *testing.T, res *httptest.ResponseRecorder, accountID int64, want runtimeBalance) {
	t.Helper()
	type accountRow struct {
		Account  struct{ ID int64 }
		Balances []runtimeBalance
	}
	overview := readRuntimeJSON[struct{ Accounts []accountRow }](t, res, http.StatusOK)
	require.Contains(t, overview.Accounts, accountRow{Account: struct{ ID int64 }{ID: accountID}, Balances: []runtimeBalance{want}})
}

func checkNetWorthSnapshotBalance(t *testing.T, res *httptest.ResponseRecorder, _ int64, want runtimeBalance) {
	t.Helper()
	point := readRuntimeJSON[struct{ Totals []runtimeBalance }](t, res, http.StatusOK)
	require.Equal(t, []runtimeBalance{want}, point.Totals)
}

func checkNetWorthSeriesSnapshotBalances(t *testing.T, res *httptest.ResponseRecorder, _ int64, want runtimeBalance) {
	t.Helper()
	series := readRuntimeJSON[struct {
		Buckets []struct{ Totals []runtimeBalance }
	}](t, res, http.StatusOK)
	require.Len(t, series.Buckets, 6)
	for i, bucket := range series.Buckets {
		require.Equal(t, []runtimeBalance{want}, bucket.Totals, "bucket %d", i+1)
	}
}

func checkReportsOverviewNetWorth(t *testing.T, res *httptest.ResponseRecorder, _ int64, want runtimeBalance) {
	t.Helper()
	overview := readRuntimeJSON[struct {
		NetWorth struct {
			Status  string
			Summary *app.ReportHeadline
		} `json:"net_worth"`
	}](t, res, http.StatusOK)
	require.Equal(t, "ok", overview.NetWorth.Status)
	headline := overview.NetWorth.Summary
	require.NotNil(t, headline)
	require.Equal(t, "ready", headline.State)
	wantAmount := exact.ScaledIntFromCoefficient(exact.MustParse(want.Value), want.Scale)
	wantAmount.Align(2) // USD reporting scale.
	coefficient, err := wantAmount.Coefficient()
	require.NoError(t, err)
	require.Equal(t, []app.OverviewAmount{{Code: "USD", Value: coefficient, Scale: 2}}, headline.Amounts)
}
