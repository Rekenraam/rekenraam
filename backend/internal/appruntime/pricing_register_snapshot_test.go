package appruntime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The Prices workspace (also Attention's price and rate counts) and the
// account register each read in one snapshot on the read-only WAL pool, so a
// save in another tab never waits for them
// (https://github.com/Rekenraam/rekenraam/issues/171).
func TestPricingAndRegisterSnapshotsAllowConcurrentWrites(t *testing.T) {
	// The workspace pauses at its pair query, after streaming the postings
	// whose balances need a rate; the register pauses at its statements,
	// after reading its postings.
	postingsRead := snapshotColumn{"posting_versions", "quantity_value"}
	routes := []struct {
		name    string
		path    string
		pauseAt snapshotColumn
		euro    bool
		// observe reduces the response to what the concurrent journal
		// changes: before it, and with it.
		observe       func(*testing.T, *httptest.ResponseRecorder) string
		before, after string
	}{
		{"pricing_workspace", "/api/v1/pricing/workspace", snapshotColumn{"price_series", "base_commodity_id"}, true,
			workspaceMissingRates, "", "EUR/USD missing"},
		{"attention", "/api/v1/attention", snapshotColumn{"price_series", "base_commodity_id"}, true,
			attentionRates, "0 missing", "1 missing EUR"},
		{"account_register", "/api/v1/accounts/{account_id}/register", snapshotColumn{"reconciliation_checkpoints", "statement_balance_value"}, false,
			registerRows, "100 -> 100", "50 -> 150, 100 -> 100"},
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
					checking := postings[0].AccountID
					if route.euro {
						// A euro balance in the dollar book needs a EUR/USD
						// rate, which nothing else asks for.
						saveBody, postings = euroJournal(t, ctx, client)
					}
					path := strings.ReplaceAll(route.path, "{account_id}", strconv.FormatInt(checking, 10))
					require.Equal(t, route.before, route.observe(t, client.request(ctx, http.MethodGet, path, "")))
					barrier := watchSnapshotReads(t, ctx, r.readOnly, 1, postingsRead, route.pauseAt)

					read := client.startRequest(ctx, http.MethodGet, path, "")
					release := barrier.await(t, ctx, read)
					require.Equal(t, 1, r.readOnly.Stats().InUse)
					if !mode.writerControl {
						require.Zero(t, r.database.Stats().InUse, "the snapshot should leave the writer available")
					}
					waits := r.database.Stats().WaitCount
					save := client.startRequest(ctx, http.MethodPost, "/api/v1/transactions", saveBody)
					if mode.writerControl {
						require.Eventually(t, func() bool {
							return r.database.Stats().WaitCount > waits
						}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
						require.Empty(t, save, "the save must wait for the snapshot to release the writer")
						close(release)
					}
					checkRuntimeSavedJournal(t, ctx, client, awaitRuntimeResponse(t, ctx, save), postings)
					if !mode.writerControl {
						require.Empty(t, read, "the save and read-back must finish while the snapshot is paused")
						close(release)
					}

					require.Equal(t, route.before, route.observe(t, awaitRuntimeResponse(t, ctx, read)),
						"the paused read keeps the snapshot from before the journal")
					require.Equal(t, route.after, route.observe(t, client.request(ctx, http.MethodGet, path, "")),
						"a fresh read sees the new journal")
				})
			}
		})
	}
}

// euroJournal adds EUR to the book and returns a balanced euro journal, with
// its expected postings, between two accounts that have no default currency
// (a receivable may omit one):
// an account defaulting to EUR would put the pair in Prices on its own.
func euroJournal(t *testing.T, ctx context.Context, client runtimeLedgerClient) (string, []runtimePosting) {
	t.Helper()
	euro := readRuntimeJSON[struct{ ID int64 }](t,
		client.request(ctx, http.MethodPost, "/api/v1/currencies", `{"code":"EUR","name":"Euro"}`), http.StatusCreated)
	account := func(name, class string) int64 {
		return readRuntimeJSON[struct{ ID int64 }](t, client.request(ctx, http.MethodPost, "/api/v1/accounts",
			fmt.Sprintf(`{"name":%q,"account_class":%q,"account_kind":%q,"allows_postings":true,"opened_on":%q,"effective_from":%q}`,
				name, class, map[string]string{"asset": "receivable", "income": "income"}[class], overlapJournalDay, overlapJournalDay)), http.StatusCreated).ID
	}
	postings := []runtimePosting{
		{AccountID: account("Travel deposit", "asset"), CommodityID: euro.ID, Value: "50"},
		{AccountID: account("Travel refunds", "income"), CommodityID: euro.ID, Value: "-50"},
	}
	return fmt.Sprintf(`{"transaction_date":%q,"journal_entries":[{"entry_date":%q,"postings":[
		{"account_id":%d,"commodity_id":%d,"quantity_value":"50","quantity_scale":0},
		{"account_id":%d,"commodity_id":%d,"quantity_value":"-50","quantity_scale":0}]}]}`,
		overlapJournalDay, overlapJournalDay, postings[0].AccountID, euro.ID, postings[1].AccountID, euro.ID), postings
}

// workspaceMissingRates lists the workspace's pairs with their coverage.
func workspaceMissingRates(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	workspace := readRuntimeJSON[struct {
		Commodities []struct {
			ID   int64
			Code string
		}
		Coverage []struct {
			BaseCommodityID  int64 `json:"base_commodity_id"`
			QuoteCommodityID int64 `json:"quote_commodity_id"`
			Status           string
		}
	}](t, res, http.StatusOK)
	codes := map[int64]string{}
	for _, commodity := range workspace.Commodities {
		codes[commodity.ID] = commodity.Code
	}
	missing := []string{}
	for _, coverage := range workspace.Coverage {
		missing = append(missing, fmt.Sprintf("%s/%s %s", codes[coverage.BaseCommodityID], codes[coverage.QuoteCommodityID], coverage.Status))
	}
	return strings.Join(missing, ", ")
}

// attentionRates is Attention's count of currency pairs that need a rate.
func attentionRates(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	attention := readRuntimeJSON[struct {
		Sources []struct {
			ID          string
			State       string
			Count       *int
			MissingCode string `json:"missing_code"`
		}
	}](t, res, http.StatusOK)
	for _, source := range attention.Sources {
		if source.ID == "rates" {
			require.Equal(t, "ready", source.State)
			require.NotNil(t, source.Count)
			return strings.TrimSpace(fmt.Sprintf("%d missing %s", *source.Count, source.MissingCode))
		}
	}
	require.FailNow(t, "attention should count rates")
	return ""
}

// registerRows lists the register's rows with their running balances.
func registerRows(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	register := readRuntimeJSON[struct {
		Entries []struct {
			Posting        runtimePosting
			RunningBalance runtimeBalance `json:"running_balance"`
		}
	}](t, res, http.StatusOK)
	rows := []string{}
	for _, entry := range register.Entries {
		rows = append(rows, fmt.Sprintf("%s -> %s", entry.Posting.Value, entry.RunningBalance.Value))
	}
	return strings.Join(rows, ", ")
}
