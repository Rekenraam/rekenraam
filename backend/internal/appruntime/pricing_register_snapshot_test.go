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
	// whose balances need a rate; the register pauses at its statements and
	// again at its correction chains, after reading its postings.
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
			workspaceCoverage, "", "EUR/USD missing"},
		{"attention", "/api/v1/attention", snapshotColumn{"price_series", "base_commodity_id"}, true,
			attentionRates, "0 missing", "1 missing EUR"},
		{"account_register", "/api/v1/accounts/{account_id}/register", snapshotColumn{"reconciliation_checkpoints", "statement_balance_value"}, false,
			registerRows, "100 -> 100", "50 -> 150, 100 -> 100"},
		{"account_register_correction_chains", "/api/v1/accounts/{account_id}/register", snapshotColumn{"investment_operations", "correction_reason"}, false,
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

// A void that commits while a Prices read is paused must not reach the paused
// read. The workspace judges coverage in the same snapshot as its quotes, so
// it keeps "usable" beside the quote it shows and a fresh read says "missing"
// without one; the impact preview, bounded in depth but not width, reads on
// the snapshot reader too
// (https://github.com/Rekenraam/rekenraam/issues/171 review).
func TestPricingReadsKeepTheirSnapshotAcrossAVoid(t *testing.T) {
	routes := []struct {
		name           string
		path           string
		after, pauseAt snapshotColumn
		observe        func(*testing.T, *httptest.ResponseRecorder) string
		before, fresh  string
	}{
		{"pricing_workspace", "/api/v1/pricing/workspace?as_of=2026-06-30",
			snapshotColumn{"posting_versions", "quantity_value"}, snapshotColumn{"price_series", "base_commodity_id"},
			workspaceCoverage, "EUR/USD usable with quote", "EUR/USD missing"},
		{"price_impact", "/api/v1/pricing/prices/{price_id}/impact",
			snapshotColumn{"price_observations", "price_value"}, snapshotColumn{"price_observation_dependencies", "source_observation_id"},
			priceImpact, "1 price", "HTTP 409"},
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
					client, _, dollars := seedLedgerOverlapBook(t, ctx, r.Handler())
					euroBody, euros := euroJournal(t, ctx, client)
					readRuntimeJSON[struct{ ID int64 }](t, client.request(ctx, http.MethodPost, "/api/v1/transactions", euroBody), http.StatusCreated)
					quote := readRuntimeJSON[struct{ ID int64 }](t, client.request(ctx, http.MethodPost, "/api/v1/pricing/prices",
						fmt.Sprintf(`{"base_commodity_id":%d,"quote_commodity_id":%d,"quote_type":"manual","adjustment_basis":"raw",
							"valuation_date":"2026-06-30","price_value":110,"price_scale":2,"base_quantity_value":1,"base_quantity_scale":0,
							"derivation":{},"series_metadata":{},"metadata":{}}`, euros[0].CommodityID, dollars[0].CommodityID)), http.StatusCreated)
					path := strings.ReplaceAll(route.path, "{price_id}", strconv.FormatInt(quote.ID, 10))
					require.Equal(t, route.before, route.observe(t, client.request(ctx, http.MethodGet, path, "")))
					barrier := watchSnapshotReads(t, ctx, r.readOnly, 1, route.after, route.pauseAt)

					read := client.startRequest(ctx, http.MethodGet, path, "")
					release := barrier.await(t, ctx, read)
					if !mode.writerControl {
						require.Zero(t, r.database.Stats().InUse, "the snapshot should leave the writer available")
					}
					waits := r.database.Stats().WaitCount
					void := client.startRequest(ctx, http.MethodPost, "/api/v1/pricing/prices/"+strconv.FormatInt(quote.ID, 10)+"/void",
						`{"void_reason":"wrong rate","change_reason":"wrong rate"}`)
					if mode.writerControl {
						require.Eventually(t, func() bool {
							return r.database.Stats().WaitCount > waits
						}, 5*time.Second, time.Millisecond, "the void should join the occupied writer pool's queue")
						require.Empty(t, void, "the void must wait for the snapshot to release the writer")
						close(release)
					}
					readRuntimeJSON[struct{ Prices []struct{ ID int64 } }](t, awaitRuntimeResponse(t, ctx, void), http.StatusOK)
					if !mode.writerControl {
						require.Empty(t, read, "the void must finish while the snapshot is paused")
						close(release)
					}

					require.Equal(t, route.before, route.observe(t, awaitRuntimeResponse(t, ctx, read)),
						"the paused read keeps the snapshot from before the void")
					require.Equal(t, route.fresh, route.observe(t, client.request(ctx, http.MethodGet, path, "")),
						"a fresh read sees the void")
				})
			}
		})
	}
}

// priceImpact counts the prices a void would retire, or names the refusal.
func priceImpact(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	if res.Code != http.StatusOK {
		return fmt.Sprintf("HTTP %d", res.Code)
	}
	impact := readRuntimeJSON[struct{ Prices []struct{ ID int64 } }](t, res, http.StatusOK)
	return fmt.Sprintf("%d price", len(impact.Prices))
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

// workspaceCoverage lists the workspace's pairs with their coverage, and
// whether each shows a quote.
func workspaceCoverage(t *testing.T, res *httptest.ResponseRecorder) string {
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
			Observation      *struct{ ID int64 }
		}
	}](t, res, http.StatusOK)
	codes := map[int64]string{}
	for _, commodity := range workspace.Commodities {
		codes[commodity.ID] = commodity.Code
	}
	pairs := []string{}
	for _, coverage := range workspace.Coverage {
		pair := fmt.Sprintf("%s/%s %s", codes[coverage.BaseCommodityID], codes[coverage.QuoteCommodityID], coverage.Status)
		if coverage.Observation != nil {
			pair += " with quote"
		}
		pairs = append(pairs, pair)
	}
	return strings.Join(pairs, ", ")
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
