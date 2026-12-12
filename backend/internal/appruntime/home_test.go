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
	"sync"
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

func testHomeLedgerFoldAndSave(t *testing.T, writerControl bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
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
	// Quiesce workers so the API save is the only change during the read.
	r.cancel()
	for _, worker := range r.workers {
		select {
		case <-worker:
		case <-ctx.Done():
			t.Fatal("runtime worker did not stop", ctx.Err())
		}
	}

	client, saveBody, wantPostings := seedHomeOverlapBook(t, ctx, r.Handler())

	barrier := &homeFoldBarrier{paused: make(chan struct{}), release: make(chan struct{})}
	unpause := sync.OnceFunc(func() { close(barrier.release) })
	defer unpause()
	folds := barrier.watch(t, ctx, r.readOnly)
	if r.readOnly != r.database {
		// Watch the writer as well so a regression to the old wiring fails at
		// the pool assertion instead of waiting for a barrier that never fires.
		barrier.watch(t, ctx, r.database)
	}

	home := make(chan *httptest.ResponseRecorder, 1)
	go func() { home <- client.request(ctx, http.MethodGet, "/api/v1/home", "") }()
	select {
	case <-barrier.paused:
	case <-ctx.Done():
		t.Fatal("Home did not reach the ledger barrier", ctx.Err())
	}
	require.Equal(t, 1, r.readOnly.Stats().InUse, "Home should hold the fold's snapshot on the read pool")
	if !writerControl {
		require.Zero(t, r.database.Stats().InUse, "Home should leave the writer available during the fold")
	}
	waits := r.database.Stats().WaitCount

	save := make(chan *httptest.ResponseRecorder, 1)
	go func() { save <- client.request(ctx, http.MethodPost, "/api/v1/transactions", saveBody) }()
	if writerControl {
		require.Eventually(t, func() bool {
			return r.database.Stats().WaitCount > waits
		}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
		require.Empty(t, save, "the save cannot respond while Home holds the writer")
		unpause()
		saved := awaitRuntimeResponse(t, ctx, save)
		require.Equal(t, http.StatusCreated, saved.Code, saved.Body.String())
		finishedHome := awaitRuntimeResponse(t, ctx, home)
		require.Equal(t, http.StatusOK, finishedHome.Code, finishedHome.Body.String())
		return
	}

	// Both responses must arrive before release. The GET reads persisted
	// postings by the ID returned by the normal create handler.
	created := readRuntimeJSON[runtimeSavedJournal](t, awaitRuntimeResponse(t, ctx, save), http.StatusCreated)
	require.Positive(t, created.ID)
	path := "/api/v1/transactions/" + strconv.FormatInt(created.ID, 10)
	readBack := readRuntimeJSON[runtimeSavedJournal](t, client.request(ctx, http.MethodGet, path, ""), http.StatusOK)
	require.Equal(t, created.ID, readBack.ID)
	require.Equal(t, "posted", readBack.Status)
	require.Len(t, readBack.JournalEntries, 1)
	require.Equal(t, created.JournalEntries, readBack.JournalEntries)
	require.Equal(t, wantPostings, readBack.JournalEntries[0].Postings)
	require.Empty(t, home, "the save and read-back must finish while Home is still paused")
	unpause()

	response := readRuntimeJSON[runtimeHomeResponse](t, awaitRuntimeResponse(t, ctx, home), http.StatusOK)
	require.True(t, response.Consistent)
	require.EqualValues(t, 2, folds.Load(), "Home should repeat the fold once after the lone commit")
	checkHomeFoldValues(t, ctx, client, response, wantPostings[0].AccountID, wantPostings[0].CommodityID)
}

type homeFoldBarrier struct {
	entered atomic.Bool
	paused  chan struct{}
	release chan struct{}
}

// Pause at preparation of the postings query after Home has consumed the
// account versions query in the same deferred transaction. The first SELECT
// has established a WAL snapshot by then. Count each matching transaction
// once, even though the fold also queries postings for unsettled trades.
func (b *homeFoldBarrier) watch(t *testing.T, ctx context.Context, pool *sql.DB) *atomic.Int32 {
	t.Helper()
	folds := new(atomic.Int32)
	conn, err := pool.Conn(ctx)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.Raw(func(raw any) error {
		var inTx, readAccounts, readPostings bool
		raw.(*sqlite.SQLiteConn).RegisterAuthorizer(func(op int, table, column, _ string) int {
			if op == sqlite.SQLITE_TRANSACTION {
				inTx, readAccounts, readPostings = table == "BEGIN", false, false
			}
			if op == sqlite.SQLITE_READ && inTx {
				if table == "account_versions" && column == "effective_from" {
					readAccounts = true
				}
				if readAccounts && !readPostings && table == "posting_versions" && column == "quantity_value" {
					readPostings = true
					folds.Add(1)
					if b.entered.CompareAndSwap(false, true) {
						close(b.paused)
						select {
						case <-b.release:
						case <-ctx.Done():
							return sqlite.SQLITE_DENY
						}
					}
				}
			}
			return sqlite.SQLITE_OK
		})
		return nil
	}))
	return folds
}

type runtimeHomeClient struct {
	handler http.Handler
	cookies []*http.Cookie
	csrf    string
}

func (c runtimeHomeClient) request(ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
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

const homeJournalDay = "2026-01-02"

func seedHomeOverlapBook(t *testing.T, ctx context.Context, handler http.Handler) (runtimeHomeClient, string, []runtimePosting) {
	t.Helper()
	c := runtimeHomeClient{handler: handler}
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
			"allows_postings":true,"opened_on":%q,"effective_from":%q}`, commodityID, homeJournalDay, homeJournalDay)), http.StatusCreated)
	income := readRuntimeJSON[struct{ ID int64 }](t, c.request(ctx, http.MethodPost, "/api/v1/accounts",
		fmt.Sprintf(`{"name":"Income","account_class":"income","account_kind":"income","default_commodity_id":%d,
			"allows_postings":true,"opened_on":%q,"effective_from":%q}`, commodityID, homeJournalDay, homeJournalDay)), http.StatusCreated)

	journal := func(amount int) string {
		return fmt.Sprintf(`{"transaction_date":%q,"journal_entries":[{"entry_date":%q,"postings":[
			{"account_id":%d,"commodity_id":%d,"quantity_value":"%d","quantity_scale":0},
			{"account_id":%d,"commodity_id":%d,"quantity_value":"%d","quantity_scale":0}]}]}`,
			homeJournalDay, homeJournalDay, checking.ID, commodityID, amount, income.ID, commodityID, -amount)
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

func checkHomeFoldValues(t *testing.T, ctx context.Context, client runtimeHomeClient, home runtimeHomeResponse, accountID, commodityID int64) {
	t.Helper()
	netWorth := readRuntimeJSON[struct{ Totals []runtimeBalance }](t,
		client.request(ctx, http.MethodGet, "/api/v1/ledger/net-worth?as_of="+home.AsOf, ""), http.StatusOK)
	want := runtimeBalance{CommodityID: commodityID, Value: "150"}
	require.Equal(t, []runtimeBalance{want}, netWorth.Totals)
	// Converted values use the reporting currency's display scale.
	converted := &runtimeBalance{CommodityID: commodityID, Value: "15000", Scale: 2}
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

	balances := readRuntimeJSON[struct {
		Accounts []struct {
			AccountID int64            `json:"account_id"`
			Direct    []runtimeBalance `json:"direct_balances"`
		}
	}](t, client.request(ctx, http.MethodGet, "/api/v1/ledger/account-balances?as_of="+home.AsOf, ""), http.StatusOK)
	require.Equal(t, "ok", home.Widgets.Accounts.Status)
	require.Contains(t, home.Widgets.Accounts.Summary.Accounts, struct {
		AccountID int64 `json:"account_id"`
		Balances  []runtimeBalance
	}{accountID, []runtimeBalance{want}})
	require.Contains(t, balances.Accounts, struct {
		AccountID int64            `json:"account_id"`
		Direct    []runtimeBalance `json:"direct_balances"`
	}{accountID, []runtimeBalance{want}})
}
