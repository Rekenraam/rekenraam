package appruntime

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sqlite "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/db"
)

func TestHomeLedgerFoldAllowsConcurrentTransactionSave(t *testing.T) {
	for _, writerControl := range []bool{false, true} {
		name := "runtime"
		if writerControl {
			name = "writer_pool_control"
		}
		t.Run(name, func(t *testing.T) {
			testHomeLedgerFoldAndSave(t, writerControl)
		})
	}
}

func openLedgerSnapshotTestRuntime(t *testing.T, ctx context.Context, writerControl bool) *Runtime {
	t.Helper()
	cfg, _ := runtimeTestConfig(t)
	var r *Runtime
	var err error
	if writerControl {
		var writer *sql.DB
		r, err = openWith(ctx, cfg, quietLogger(), openDependencies{
			openDatabase: func(ctx context.Context, url string) (_ *sql.DB, err error) {
				writer, err = db.Open(ctx, url)
				return writer, err
			},
			migrate:        db.Migrate,
			secureDatabase: db.EnforceSQLiteFilePermissions,
			openReadOnly:   func(context.Context, string) (*sql.DB, error) { return writer, nil },
		})
	} else {
		r, err = Open(ctx, cfg, quietLogger())
	}
	require.NoError(t, err)
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, r.Close(closeCtx))
	})
	// Quiesce workers so the test controls every write during the read.
	r.cancel()
	for _, worker := range r.workers {
		select {
		case <-worker:
		case <-ctx.Done():
			t.Fatal("runtime worker did not stop", ctx.Err())
		}
	}
	return r
}

func testHomeLedgerFoldAndSave(t *testing.T, writerControl bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	r := openLedgerSnapshotTestRuntime(t, ctx, writerControl)
	client, saveBody, wantPostings := seedLedgerOverlapBook(t, ctx, r.Handler())

	barrier := watchLedgerFolds(t, ctx, r.readOnly, 1)
	home := client.startRequest(ctx, http.MethodGet, "/api/v1/home", "")
	release := barrier.await(t, ctx, home)
	require.Equal(t, 1, r.readOnly.Stats().InUse, "Home should hold the fold's snapshot on the read pool")
	if !writerControl {
		require.Zero(t, r.database.Stats().InUse, "Home should leave the writer available during the fold")
	}
	waits := r.database.Stats().WaitCount

	save := client.startRequest(ctx, http.MethodPost, "/api/v1/transactions", saveBody)
	if writerControl {
		require.Eventually(t, func() bool {
			return r.database.Stats().WaitCount > waits
		}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
		require.Empty(t, save, "the save cannot respond while Home holds the writer")
		close(release)
		saved := awaitRuntimeResponse(t, ctx, save)
		require.Equal(t, http.StatusCreated, saved.Code, saved.Body.String())
		finishedHome := awaitRuntimeResponse(t, ctx, home)
		require.Equal(t, http.StatusOK, finishedHome.Code, finishedHome.Body.String())
		return
	}

	checkRuntimeSavedJournal(t, ctx, client, awaitRuntimeResponse(t, ctx, save), wantPostings)
	require.Empty(t, home, "the save and read-back must finish while Home is still paused")
	close(release)

	// Home composed once, from the snapshot it held before the save (#162).
	response := readRuntimeJSON[runtimeHomeResponse](t, awaitRuntimeResponse(t, ctx, home), http.StatusOK)
	require.True(t, response.Consistent)
	require.EqualValues(t, 1, barrier.matches.Load(), "Home should fold once")
	posting := wantPostings[0]
	checkHomeFoldValues(t, response, posting.AccountID, runtimeBalance{CommodityID: posting.CommodityID, Value: "100"}, "10000")

	// The next read sees the save, and agrees with the canonical ledger read.
	want := runtimeBalance{CommodityID: posting.CommodityID, Value: "150"}
	fresh := readRuntimeJSON[runtimeHomeResponse](t, client.request(ctx, http.MethodGet, "/api/v1/home", ""), http.StatusOK)
	require.True(t, fresh.Consistent)
	checkHomeFoldValues(t, fresh, posting.AccountID, want, "15000")
	checkCanonicalLedgerValues(t, ctx, client, fresh.AsOf, posting.AccountID, want)
}

func TestHomeKeepsItsSnapshotThroughSeveralSaves(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	r := openLedgerSnapshotTestRuntime(t, ctx, false)
	client, saveBody, postings := seedLedgerOverlapBook(t, ctx, r.Handler())

	// Three saves commit while Home is paused inside its snapshot.
	barrier := watchLedgerFolds(t, ctx, r.readOnly, 1)
	home := client.startRequest(ctx, http.MethodGet, "/api/v1/home", "")
	release := barrier.await(t, ctx, home)
	const saves = 3
	for range saves {
		saved := client.request(ctx, http.MethodPost, "/api/v1/transactions", saveBody)
		require.Equal(t, http.StatusCreated, saved.Code, saved.Body.String())
	}
	require.Empty(t, home, "the saves must finish while Home is still paused")
	close(release)

	response := readRuntimeJSON[runtimeHomeResponse](t, awaitRuntimeResponse(t, ctx, home), http.StatusOK)
	require.True(t, response.Consistent, "one snapshot is consistent however many saves commit meanwhile")
	require.EqualValues(t, 1, barrier.matches.Load())
	posting := postings[0]
	// Home keeps the opening USD 100; a fresh ledger read sees all three
	// USD 50 deposits.
	checkHomeFoldValues(t, response, posting.AccountID,
		runtimeBalance{CommodityID: posting.CommodityID, Value: "100"}, "10000")
	checkCanonicalLedgerValues(t, ctx, client, response.AsOf, posting.AccountID,
		runtimeBalance{CommodityID: posting.CommodityID, Value: "250"})
}

type snapshotBarrier struct {
	matches atomic.Int32
	paused  chan chan struct{}
}

func (b *snapshotBarrier) await(t *testing.T, ctx context.Context, read <-chan *httptest.ResponseRecorder) chan struct{} {
	t.Helper()
	select {
	case release := <-b.paused:
		return release
	case res := <-read:
		t.Fatalf("read returned HTTP %d before reaching the snapshot barrier on the expected pool: %s", res.Code, res.Body.String())
	case <-ctx.Done():
		t.Fatal("read did not reach the snapshot barrier", ctx.Err())
	}
	return nil
}

// Pause at preparation of the postings query, after the account query has
// established the WAL snapshot in the same deferred transaction. Count each
// matching transaction once, even though the fold also queries unsettled trades.
func watchLedgerFolds(t *testing.T, ctx context.Context, pool *sql.DB, pauseCount int32) *snapshotBarrier {
	t.Helper()
	return watchSnapshotReads(t, ctx, pool, pauseCount,
		snapshotColumn{"account_versions", "effective_from"}, snapshotColumn{"posting_versions", "quantity_value"})
}

// snapshotColumn is a column a statement reads, as the SQLite authorizer
// reports it while the statement is prepared.
type snapshotColumn struct{ table, column string }

// watchSnapshotReads pauses a deferred transaction while SQLite prepares the
// first read of pauseAt that follows a read of after in the same transaction.
// Choose after from an earlier statement: that statement has run by then, so
// the transaction already holds its WAL snapshot. Each matching transaction
// counts once, and only the first pauseCount matches pause.
func watchSnapshotReads(t *testing.T, ctx context.Context, pool *sql.DB, pauseCount int32, after, pauseAt snapshotColumn) *snapshotBarrier {
	t.Helper()
	b := &snapshotBarrier{paused: make(chan chan struct{})}
	conn, err := pool.Conn(ctx)
	require.NoError(t, err)
	err = conn.Raw(func(raw any) error {
		var inTx, readAfter, matched bool
		raw.(*sqlite.SQLiteConn).RegisterAuthorizer(func(op int, table, column, _ string) int {
			if op == sqlite.SQLITE_TRANSACTION {
				inTx, readAfter, matched = table == "BEGIN", false, false
			}
			if op == sqlite.SQLITE_READ && inTx {
				if (snapshotColumn{table, column}) == after {
					readAfter = true
				}
				if readAfter && !matched && (snapshotColumn{table, column}) == pauseAt {
					matched = true
					if b.matches.Add(1) <= pauseCount {
						release := make(chan struct{})
						select {
						case b.paused <- release:
						case <-ctx.Done():
							return sqlite.SQLITE_DENY
						}
						select {
						case <-release:
						case <-ctx.Done():
							return sqlite.SQLITE_DENY
						}
					}
				}
			}
			return sqlite.SQLITE_OK
		})
		return nil
	})
	require.NoError(t, conn.Close())
	require.NoError(t, err)
	// The sole idle connection carries the authorizer. With workers stopped,
	// the test controls checkouts, so each paused read reuses it.
	require.Equal(t, 1, pool.Stats().Idle)
	require.Equal(t, 1, pool.Stats().OpenConnections)
	return b
}

type runtimeLedgerClient struct {
	handler http.Handler
	cookies []*http.Cookie
	csrf    string
}

func (c runtimeLedgerClient) startRequest(ctx context.Context, method, path, body string) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- c.request(ctx, method, path, body) }()
	return done
}

func (c runtimeLedgerClient) request(ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+req.Host)
	req.Header.Set("X-CSRF-Token", c.csrf)
	for _, cookie := range c.cookies {
		req.AddCookie(cookie)
	}
	res := httptest.NewRecorder()
	c.handler.ServeHTTP(res, req)
	return res
}

func awaitRuntimeResponse(t *testing.T, ctx context.Context, done <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case res := <-done:
		return res
	case <-ctx.Done():
		t.Fatal("HTTP request did not finish", ctx.Err())
		return nil
	}
}

func readRuntimeJSON[T any](t *testing.T, res *httptest.ResponseRecorder, status int) T {
	t.Helper()
	require.Equal(t, status, res.Code, res.Body.String())
	var value T
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &value))
	return value
}

const overlapJournalDay = "2026-01-02"

func seedLedgerOverlapBook(t *testing.T, ctx context.Context, handler http.Handler) (runtimeLedgerClient, string, []runtimePosting) {
	t.Helper()
	c := runtimeLedgerClient{handler: handler}
	owner := c.request(ctx, http.MethodPost, "/api/v1/setup/owner", `{"username":"owner","password":"test-password"}`)
	require.Equal(t, http.StatusCreated, owner.Code, owner.Body.String())
	c.cookies = owner.Result().Cookies()
	c.csrf = readRuntimeJSON[struct {
		CSRF string `json:"csrf_token"`
	}](t, c.request(ctx, http.MethodGet, "/api/v1/auth/session", ""), http.StatusOK).CSRF
	book := c.request(ctx, http.MethodPost, "/api/v1/setup/book", `{"name":"Personal"}`)
	require.Equal(t, http.StatusCreated, book.Code, book.Body.String())
	currency := readRuntimeJSON[struct {
		DefaultCurrency struct{ ID int64 } `json:"default_currency"`
	}](t, c.request(ctx, http.MethodPost, "/api/v1/setup/currencies",
		`{"default_currency_code":"USD","currencies":[{"code":"USD"}]}`), http.StatusCreated)
	commodityID := currency.DefaultCurrency.ID
	checking := readRuntimeJSON[struct{ ID int64 }](t, c.request(ctx, http.MethodPost, "/api/v1/accounts",
		fmt.Sprintf(`{"name":"Checking","account_class":"asset","account_kind":"checking","default_commodity_id":%d,
			"allows_postings":true,"opened_on":%q,"effective_from":%q}`, commodityID, overlapJournalDay, overlapJournalDay)), http.StatusCreated)
	income := readRuntimeJSON[struct{ ID int64 }](t, c.request(ctx, http.MethodPost, "/api/v1/accounts",
		fmt.Sprintf(`{"name":"Income","account_class":"income","account_kind":"income","default_commodity_id":%d,
			"allows_postings":true,"opened_on":%q,"effective_from":%q}`, commodityID, overlapJournalDay, overlapJournalDay)), http.StatusCreated)

	journal := func(amount int) string {
		return fmt.Sprintf(`{"transaction_date":%q,"journal_entries":[{"entry_date":%q,"postings":[
			{"account_id":%d,"commodity_id":%d,"quantity_value":"%d","quantity_scale":0},
			{"account_id":%d,"commodity_id":%d,"quantity_value":"%d","quantity_scale":0}]}]}`,
			overlapJournalDay, overlapJournalDay, checking.ID, commodityID, amount, income.ID, commodityID, -amount)
	}
	seed := c.request(ctx, http.MethodPost, "/api/v1/transactions", journal(100))
	require.Equal(t, http.StatusCreated, seed.Code, seed.Body.String())
	return c, journal(50), []runtimePosting{
		{AccountID: checking.ID, CommodityID: commodityID, Value: "50"},
		{AccountID: income.ID, CommodityID: commodityID, Value: "-50"},
	}
}

type runtimePosting struct {
	AccountID   int64  `json:"account_id"`
	CommodityID int64  `json:"commodity_id"`
	Value       string `json:"quantity_value"`
	Scale       int    `json:"quantity_scale"`
}

type runtimeSavedJournal struct {
	ID             int64
	Status         string
	JournalEntries []struct{ Postings []runtimePosting } `json:"journal_entries"`
}

func checkRuntimeSavedJournal(t *testing.T, ctx context.Context, client runtimeLedgerClient, saved *httptest.ResponseRecorder, wantPostings []runtimePosting) {
	t.Helper()
	created := readRuntimeJSON[runtimeSavedJournal](t, saved, http.StatusCreated)
	require.Positive(t, created.ID)
	path := "/api/v1/transactions/" + strconv.FormatInt(created.ID, 10)
	readBack := readRuntimeJSON[runtimeSavedJournal](t, client.request(ctx, http.MethodGet, path, ""), http.StatusOK)
	require.Equal(t, created.ID, readBack.ID)
	require.Equal(t, "posted", readBack.Status)
	require.Len(t, readBack.JournalEntries, 1)
	require.Equal(t, created.JournalEntries, readBack.JournalEntries)
	require.Equal(t, wantPostings, readBack.JournalEntries[0].Postings)
}

type runtimeBalance struct {
	CommodityID int64  `json:"commodity_id"`
	Value       string `json:"quantity_value"`
	Scale       int    `json:"quantity_scale"`
}

type runtimeHomeResponse struct {
	Consistent bool
	AsOf       string `json:"as_of"`
	Headlines  []struct {
		ID    string
		Value *runtimeBalance
	}
	Widgets struct {
		NetWorthTrend struct {
			Status  string
			Summary struct {
				Points []struct {
					Date  string
					Value *runtimeBalance
				}
			}
		} `json:"net_worth_trend"`
		Accounts struct {
			Status  string
			Summary struct {
				Accounts []struct {
					AccountID int64 `json:"account_id"`
					Balances  []runtimeBalance
				}
			}
		}
	}
}

func checkHomeFoldValues(t *testing.T, home runtimeHomeResponse, accountID int64, want runtimeBalance, wantConverted string) {
	t.Helper()
	// Converted values use the reporting currency's display scale.
	converted := &runtimeBalance{CommodityID: want.CommodityID, Value: wantConverted, Scale: 2}
	require.Len(t, home.Headlines, 2)
	require.Equal(t, "net_worth", home.Headlines[0].ID)
	require.Equal(t, converted, home.Headlines[0].Value)
	require.Equal(t, "cash", home.Headlines[1].ID)
	require.Equal(t, converted, home.Headlines[1].Value)

	trend := home.Widgets.NetWorthTrend
	require.Equal(t, "ok", trend.Status)
	require.NotEmpty(t, trend.Summary.Points)
	last := trend.Summary.Points[len(trend.Summary.Points)-1]
	require.Equal(t, home.AsOf, last.Date)
	require.Equal(t, home.Headlines[0].Value, last.Value)

	require.Equal(t, "ok", home.Widgets.Accounts.Status)
	require.Contains(t, home.Widgets.Accounts.Summary.Accounts, struct {
		AccountID int64 `json:"account_id"`
		Balances  []runtimeBalance
	}{accountID, []runtimeBalance{want}})
}

func checkCanonicalLedgerValues(t *testing.T, ctx context.Context, client runtimeLedgerClient, asOf string, accountID int64, want runtimeBalance) {
	t.Helper()
	netWorth := readRuntimeJSON[struct{ Totals []runtimeBalance }](t,
		client.request(ctx, http.MethodGet, "/api/v1/ledger/net-worth?as_of="+asOf, ""), http.StatusOK)
	require.Equal(t, []runtimeBalance{want}, netWorth.Totals)
	balances := readRuntimeJSON[struct {
		Accounts []struct {
			AccountID int64            `json:"account_id"`
			Direct    []runtimeBalance `json:"direct_balances"`
		}
	}](t, client.request(ctx, http.MethodGet, "/api/v1/ledger/account-balances?as_of="+asOf, ""), http.StatusOK)
	require.Contains(t, balances.Accounts, struct {
		AccountID int64            `json:"account_id"`
		Direct    []runtimeBalance `json:"direct_balances"`
	}{accountID, []runtimeBalance{want}})
}
