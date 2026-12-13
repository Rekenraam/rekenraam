package appruntime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

// The four live investment reports copy their input image from the read-only
// WAL pool, so a save in another tab commits while the copy is still reading
// pages (https://github.com/Rekenraam/rekenraam/issues/161). A sale follows
// the save, so every report's figures change and the report must match one
// committed state. The writer pool control sources the copy from the single
// writer, as before the fix, and the save must wait for the copy instead.
func TestInvestmentReportCaptureAllowsConcurrentTransactionSave(t *testing.T) {
	for _, route := range investmentReportRoutes {
		t.Run(route.name, func(t *testing.T) {
			for _, mode := range []struct {
				name          string
				writerControl bool
			}{{"runtime", false}, {"writer_pool_control", true}} {
				t.Run(mode.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
					defer cancel()
					copies := privateCopyDir(t)
					r := openLedgerSnapshotTestRuntime(t, ctx, mode.writerControl)
					book := seedInvestmentOverlapBook(t, ctx, r.Handler())
					path := route.path(book)
					before := route.observe(t, book.client.request(ctx, http.MethodGet, path, ""))
					commits := watchCommits(t, ctx, r.readOnly)
					barrier := pauseSnapshotCopy(t, ctx, r.investments)

					read := book.client.startRequest(ctx, http.MethodGet, path, "")
					release := barrier.await(t, ctx, read)
					require.Len(t, privateCopies(t, copies), 1, "the paused copy is writing its private image")
					source := r.readOnly
					if mode.writerControl {
						source = r.database
					} else {
						require.Zero(t, r.database.Stats().InUse, "the copy should leave the writer available")
					}
					require.Equal(t, 1, source.Stats().InUse, "the copy holds its source connection between steps")
					waits := r.database.Stats().WaitCount
					save := book.client.startRequest(ctx, http.MethodPost, "/api/v1/transactions", book.saveBody)
					if mode.writerControl {
						require.Eventually(t, func() bool {
							return r.database.Stats().WaitCount > waits
						}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
						require.Empty(t, save, "the save must wait for the copy to release the writer")
						close(release)
					}
					checkRuntimeSavedJournal(t, ctx, book.client, awaitRuntimeResponse(t, ctx, save), book.postings)
					// The states the report may come from, in commit order.
					states := []string{before}
					if !mode.writerControl {
						states = append(states, route.observe(t, book.client.request(ctx, http.MethodGet, path, "")))
					}
					// A cash journal cannot move a gains figure (T-96), so a
					// sale follows it: every report's figures change.
					book.trade(t, ctx, "sell", "2026-04-01", "1", 28)
					if !mode.writerControl {
						require.Empty(t, read, "the save, read-back and sale must finish while the copy is paused")
					}
					// The baseline is taken before release, so any commit the
					// report makes after its copy resumes is counted.
					commits.mark(t, ctx)
					if !mode.writerControl {
						close(release)
					}

					got := route.observe(t, awaitRuntimeResponse(t, ctx, read))
					commits.requireNone(t, ctx, "the report wrote to the live database")
					after := route.observe(t, book.client.request(ctx, http.MethodGet, path, ""))
					require.NotEqual(t, before, after, "the journal and sale should change this report")
					states = append(states, after)
					// Which committed state the copy captures while the writes
					// overlap is SQLite's choice; mixing them is not.
					require.Contains(t, states, got, "the report should come from one committed state")
					if mode.writerControl {
						require.Equal(t, before, got, "the writer-sourced copy finished before the save")
					}
					require.Empty(t, privateCopies(t, copies), "the private image should be removed")
					requireNoSavedRuns(t, ctx, book.client)
				})
			}
		})
	}
}

// Cancelling a report while its copy is paused removes the private image and
// writes nothing to the live database.
func TestInvestmentReportCaptureCancellationRemovesPrivateCopy(t *testing.T) {
	for _, route := range investmentReportRoutes {
		t.Run(route.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			copies := privateCopyDir(t)
			r := openLedgerSnapshotTestRuntime(t, ctx, false)
			book := seedInvestmentOverlapBook(t, ctx, r.Handler())
			commits := watchCommits(t, ctx, r.readOnly)
			barrier := pauseSnapshotCopy(t, ctx, r.investments)

			readCtx, cancelRead := context.WithCancel(ctx)
			read := book.client.startRequest(readCtx, http.MethodGet, route.path(book), "")
			release := barrier.await(t, ctx, read)
			require.Len(t, privateCopies(t, copies), 1)
			commits.mark(t, ctx)
			cancelRead()
			close(release)
			res := awaitRuntimeResponse(t, ctx, read)
			require.NotEqual(t, http.StatusOK, res.Code, res.Body.String())

			commits.requireNone(t, ctx, "a cancelled report wrote to the live database")
			require.Empty(t, privateCopies(t, copies), "the private image should be removed")
			requireNoSavedRuns(t, ctx, book.client)
		})
	}
}

// Saved gains and returns runs capture their input image on the reader too,
// then write their document and audit through the writer. Each reopens with
// the output it was saved with, which loading checks against its fingerprints.
func TestInvestmentSavedRunsCaptureOnTheReader(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	copies := privateCopyDir(t)
	r := openLedgerSnapshotTestRuntime(t, ctx, false)
	book := seedInvestmentOverlapBook(t, ctx, r.Handler())
	for _, run := range []struct {
		name, path, body, operation string
	}{
		{"gains", "/api/v1/investments/gains/runs",
			`{"report_type":"gains","from":"2026-01-01","to":"2026-06-30","valuation_as_of":"2026-06-30"}`,
			"investment.gains_run.create"},
		{"statement", "/api/v1/investments/gains/runs",
			`{"report_type":"statement","from":"2026-01-01","to":"2026-06-30"}`,
			"investment.gains_run.create"},
		{"returns", "/api/v1/investments/returns/runs",
			fmt.Sprintf(`{"from":"2026-01-01","to":"2026-06-30","reporting_currency_id":%d,"account_ids":[%d,%d]}`,
				book.usd, book.checking, book.holding),
			"investment.returns_run.create"},
	} {
		t.Run(run.name, func(t *testing.T) {
			barrier := pauseSnapshotCopy(t, ctx, r.investments)
			created := book.client.startRequest(ctx, http.MethodPost, run.path, run.body)
			release := barrier.await(t, ctx, created)
			require.Zero(t, r.database.Stats().InUse, "the saved run's copy should leave the writer available")
			require.Equal(t, 1, r.readOnly.Stats().InUse)
			close(release)

			type savedRun struct {
				ID             int64
				AuditEventID   int64           `json:"audit_event_id"`
				SnapshotSHA256 string          `json:"snapshot_sha256"`
				Output         json.RawMessage `json:"output"`
			}
			saved := readRuntimeJSON[savedRun](t, awaitRuntimeResponse(t, ctx, created), http.StatusCreated)
			require.Len(t, saved.SnapshotSHA256, 64)
			require.NotEmpty(t, saved.Output)
			require.Empty(t, privateCopies(t, copies), "the private image should be removed")
			reopened := readRuntimeJSON[savedRun](t, book.client.request(ctx, http.MethodGet,
				fmt.Sprintf("%s/%d", run.path, saved.ID), ""), http.StatusOK)
			require.Equal(t, saved.ID, reopened.ID)
			require.Equal(t, saved.SnapshotSHA256, reopened.SnapshotSHA256)
			require.JSONEq(t, string(saved.Output), string(reopened.Output))

			var operation string
			require.NoError(t, r.readOnly.QueryRowContext(ctx,
				`SELECT operation FROM audit_events WHERE id = ?`, saved.AuditEventID).Scan(&operation))
			require.Equal(t, run.operation, operation)
		})
	}
}

type investmentReportRoute struct {
	name string
	path func(investmentOverlapBook) string
	// observe reduces the response to figures that must agree with one
	// committed state.
	observe func(*testing.T, *httptest.ResponseRecorder) string
}

var investmentReportRoutes = []investmentReportRoute{
	{"live_gains", func(investmentOverlapBook) string {
		return "/api/v1/investments/gains?from=2026-01-01&to=2026-06-30&valuation_as_of=2026-06-30"
	}, liveGainsFigures},
	{"gains_statement", func(investmentOverlapBook) string {
		return "/api/v1/investments/gains/statement?from=2026-01-01&to=2026-06-30"
	}, gainsStatementFigures},
	{"returns", func(b investmentOverlapBook) string {
		return fmt.Sprintf("/api/v1/investments/returns?from=2026-01-01&to=2026-06-30&reporting_currency_id=%d&account_id=%d&account_id=%d",
			b.usd, b.checking, b.holding)
	}, returnsFigures},
	{"allocation", func(b investmentOverlapBook) string {
		return fmt.Sprintf("/api/v1/investments/allocation?from=2026-06-30&to=2026-06-30&reporting_currency_id=%d", b.usd)
	}, allocationFigures},
}

func liveGainsFigures(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	gains := readRuntimeJSON[struct {
		Realized []struct {
			Gain  string `json:"realized_gain_value"`
			Scale int    `json:"realized_gain_scale"`
		}
		Unrealized []struct {
			Quantity string `json:"quantity_value"`
			Value    string `json:"market_value_value"`
			Gain     string `json:"unrealized_gain_value"`
			Scale    int    `json:"unrealized_gain_scale"`
		}
	}](t, res, http.StatusOK)
	figures := []string{}
	for _, row := range gains.Realized {
		figures = append(figures, fmt.Sprintf("realized %s/%d", row.Gain, row.Scale))
	}
	for _, row := range gains.Unrealized {
		figures = append(figures, fmt.Sprintf("%s units worth %s, gain %s/%d", row.Quantity, row.Value, row.Gain, row.Scale))
	}
	require.NotEmpty(t, figures)
	return strings.Join(figures, "; ")
}

func gainsStatementFigures(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	statement := readRuntimeJSON[struct {
		Rows []struct {
			Realized string `json:"realized_gain_value"`
			Closing  struct {
				Gain      string `json:"unrealized_gain_value"`
				Positions int    `json:"position_count"`
			}
			Total string `json:"total_value"`
		}
	}](t, res, http.StatusOK)
	require.Len(t, statement.Rows, 1)
	row := statement.Rows[0]
	return fmt.Sprintf("realized %s + closing %s (%d positions) = %s", row.Realized, row.Closing.Gain, row.Closing.Positions, row.Total)
}

// returnsFigures ties the closing value to the opening value, flows and
// gain, so a response mixing two states cannot match either.
func returnsFigures(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	type amount struct {
		Amount *struct {
			Value string `json:"quantity_value"`
		}
	}
	returns := readRuntimeJSON[struct {
		Opening       amount `json:"opening_value"`
		Contributions amount
		Withdrawals   amount
		Gain          amount
		Closing       amount `json:"closing_value"`
	}](t, res, http.StatusOK)
	value := func(a amount) string {
		require.NotNil(t, a.Amount)
		return a.Amount.Value
	}
	return fmt.Sprintf("%s + %s - %s + %s = %s", value(returns.Opening), value(returns.Contributions),
		value(returns.Withdrawals), value(returns.Gain), value(returns.Closing))
}

func allocationFigures(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	type money struct{ Value string }
	allocation := readRuntimeJSON[struct {
		Points []struct {
			Total *money
			Rows  []struct {
				CommodityID int64 `json:"commodity_id"`
				Amount      money
				Weight      string
			}
		}
	}](t, res, http.StatusOK)
	require.Len(t, allocation.Points, 1)
	point := allocation.Points[0]
	require.NotNil(t, point.Total)
	rows := []string{}
	for _, row := range point.Rows {
		rows = append(rows, fmt.Sprintf("%d: %s (%s)", row.CommodityID, row.Amount.Value, row.Weight))
	}
	return fmt.Sprintf("%s = %s", strings.Join(rows, " + "), point.Total.Value)
}

// investmentOverlapBook is seedLedgerOverlapBook with one instrument bought
// and partly sold from Checking, and a closing price, so every investment
// report has figures to show.
type investmentOverlapBook struct {
	client    runtimeLedgerClient
	saveBody  string
	postings  []runtimePosting
	checking  int64
	holding   int64
	usd       int64
	commodity int64
}

func seedInvestmentOverlapBook(t *testing.T, ctx context.Context, handler http.Handler) investmentOverlapBook {
	t.Helper()
	client, saveBody, postings := seedLedgerOverlapBook(t, ctx, handler)
	book := investmentOverlapBook{client: client, saveBody: saveBody, postings: postings,
		checking: postings[0].AccountID, usd: postings[0].CommodityID}
	created := client.request(ctx, http.MethodPost, "/api/v1/setup/system-accounts", "")
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	instrument := readRuntimeJSON[struct {
		ID          int64
		CommodityID int64 `json:"commodity_id"`
	}](t, client.request(ctx, http.MethodPost, "/api/v1/investments/instruments",
		`{"commodity_code":"SNAP","instrument_type":"etf","display_name":"Snapshot ETF","symbol":"SNAP",
			"quantity_scale":6,"price_scale":4,"identifiers":{},"metadata":{}}`), http.StatusCreated)
	book.commodity = instrument.CommodityID
	book.holding = readRuntimeJSON[struct{ ID int64 }](t, client.request(ctx, http.MethodPost, "/api/v1/investments/holding-accounts",
		fmt.Sprintf(`{"instrument_id":%d,"name":"Snapshot holding","opened_on":%q,"effective_from":%q}`,
			instrument.ID, overlapJournalDay, overlapJournalDay)), http.StatusCreated).ID
	book.trade(t, ctx, "buy", "2026-02-02", "4", 80)
	book.trade(t, ctx, "sell", "2026-03-02", "1", 25)
	price := client.request(ctx, http.MethodPost, "/api/v1/pricing/prices", fmt.Sprintf(
		`{"base_commodity_id":%d,"quote_commodity_id":%d,"quote_type":"manual","adjustment_basis":"raw",
			"valuation_date":"2026-06-30","price_value":30,"price_scale":0,"base_quantity_value":1,"base_quantity_scale":0,
			"derivation":{},"series_metadata":{},"metadata":{}}`, book.commodity, book.usd))
	require.Equal(t, http.StatusCreated, price.Code, price.Body.String())
	return book
}

// trade buys or sells the instrument for whole dollars from Checking.
func (b investmentOverlapBook) trade(t *testing.T, ctx context.Context, side, date, quantity string, cash int) {
	t.Helper()
	res := b.client.request(ctx, http.MethodPost, "/api/v1/investments/"+side, fmt.Sprintf(
		`{"transaction_date":%q,"commodity_id":%d,"holding_account_id":%d,"cash_account_id":%d,
			"quantity_value":%q,"quantity_scale":0,"cash_amount_value":"%d","cash_amount_scale":0,"cash_commodity_id":%d}`,
		date, b.commodity, b.holding, b.checking, quantity, cash, b.usd))
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
}

// pauseSnapshotCopy pauses the next report image copy once, after a native
// step that leaves pages to copy. The step size keeps a small test book to
// many steps.
func pauseSnapshotCopy(t *testing.T, ctx context.Context, investments *db.InvestmentRepository) *snapshotBarrier {
	t.Helper()
	b := &snapshotBarrier{paused: make(chan chan struct{})}
	// A failed assertion before release must not leave the copy paused.
	stop := make(chan struct{})
	investments.SetSnapshotCopyStepForTest(8, func(remaining int) {
		if remaining <= 0 || b.matches.Add(1) != 1 {
			return
		}
		release := make(chan struct{})
		select {
		case b.paused <- release:
		case <-stop:
			return
		case <-ctx.Done():
			return
		}
		select {
		case <-release:
		case <-stop:
		case <-ctx.Done():
		}
	})
	t.Cleanup(func() {
		close(stop)
		investments.SetSnapshotCopyStepForTest(0, nil)
	})
	return b
}

// privateCopyDir points the process temporary directory, where report images
// are copied, at a directory the test can inspect.
func privateCopyDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func privateCopies(t *testing.T, dir string) []string {
	t.Helper()
	copies, err := filepath.Glob(filepath.Join(dir, "rekenraam-gains-*"))
	require.NoError(t, err)
	return copies
}

// commitWatch reads PRAGMA data_version on a connection of its own, whose
// value changes when any other connection commits.
type commitWatch struct {
	conn    *sql.Conn
	version int64
}

func watchCommits(t *testing.T, ctx context.Context, readOnly *sql.DB) *commitWatch {
	t.Helper()
	var path string
	require.NoError(t, readOnly.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path))
	pool, err := db.OpenReadOnly(ctx, db.SQLiteFileURL(path))
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	conn, err := pool.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return &commitWatch{conn: conn}
}

func (w *commitWatch) mark(t *testing.T, ctx context.Context) {
	t.Helper()
	require.NoError(t, w.conn.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&w.version))
}

func (w *commitWatch) requireNone(t *testing.T, ctx context.Context, msg string) {
	t.Helper()
	before := w.version
	w.mark(t, ctx)
	require.Equal(t, before, w.version, msg)
}

func requireNoSavedRuns(t *testing.T, ctx context.Context, client runtimeLedgerClient) {
	t.Helper()
	for _, path := range []string{"/api/v1/investments/gains/runs", "/api/v1/investments/returns/runs"} {
		runs := readRuntimeJSON[struct{ Runs []json.RawMessage }](t, client.request(ctx, http.MethodGet, path, ""), http.StatusOK)
		require.Empty(t, runs.Runs, path)
	}
}
