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

// The reconciliation-age facts read runs in its own snapshot after the ledger
// fold. Ledger overview, the Reconcile form's account lookup and Attention
// share it (https://github.com/Rekenraam/rekenraam/issues/169).
func TestReconciliationAgeSnapshotAllowsConcurrentWrites(t *testing.T) {
	routes := []struct {
		name string
		path string
		age  func(*testing.T, *httptest.ResponseRecorder, int64) runtimeReconciliationAge
	}{
		{"ledger_overview", "/api/v1/ledger/overview?as_of=2026-06-30", overviewReconciliationAge},
		{"account_reconciliation", "/api/v1/accounts/{account_id}/reconciliation", accountReconciliationAge},
		{"attention", "/api/v1/attention", attentionReconciliationAge},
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
					finish := openMatchedReconciliation(t, ctx, client, deposit)
					// Pause once the facts transaction has enumerated the
					// reconcilable accounts and reads their checkpoints.
					barrier := watchSnapshotReads(t, ctx, r.readOnly, 1,
						snapshotColumn{"account_kinds", "base_kind"}, snapshotColumn{"reconciliation_checkpoints", "statement_date"})

					read := client.startRequest(ctx, http.MethodGet, path, "")
					release := barrier.await(t, ctx, read)
					require.Equal(t, 1, r.readOnly.Stats().InUse)
					if !mode.writerControl {
						require.Zero(t, r.database.Stats().InUse, "the reconciliation facts snapshot should leave the writer available")
					}
					waits := r.database.Stats().WaitCount
					save := client.startRequest(ctx, http.MethodPost, "/api/v1/transactions", saveBody)
					if mode.writerControl {
						require.Eventually(t, func() bool {
							return r.database.Stats().WaitCount > waits
						}, 5*time.Second, time.Millisecond, "the save should join the occupied writer pool's queue")
						require.Empty(t, save, "the save must wait for the facts snapshot to release the writer")
						close(release)
					}
					checkRuntimeSavedJournal(t, ctx, client, awaitRuntimeResponse(t, ctx, save), postings)
					// Finishing the reconciliation writes the checkpoint the
					// paused read is about to look for.
					finish()
					if !mode.writerControl {
						require.Empty(t, read, "the save, read-back and reconciliation must finish while the facts snapshot is paused")
						close(release)
					}

					require.Equal(t, runtimeReconciliationAge{State: "never_reconciled"},
						route.age(t, awaitRuntimeResponse(t, ctx, read), deposit.AccountID),
						"the paused read keeps the snapshot from before the checkpoint")
					// The statement is older than the default 60-day window.
					require.Equal(t, runtimeReconciliationAge{State: "out_of_date", LastStatementDate: overlapJournalDay},
						route.age(t, client.request(ctx, http.MethodGet, path, ""), deposit.AccountID),
						"a fresh read sees the new checkpoint")
				})
			}
		})
	}
}

// openMatchedReconciliation starts a statement reconciliation of the seeded
// deposit and selects it, so the returned finish only has to commit the
// checkpoint.
func openMatchedReconciliation(t *testing.T, ctx context.Context, client runtimeLedgerClient, deposit runtimePosting) (finish func()) {
	t.Helper()
	started := readRuntimeJSON[struct {
		ID         int64
		Candidates []struct {
			PostingID int64 `json:"posting_id"`
		}
	}](t, client.request(ctx, http.MethodPost, "/api/v1/accounts/"+strconv.FormatInt(deposit.AccountID, 10)+"/reconciliations/start",
		fmt.Sprintf(`{"commodity_id":%d,"source_kind":"statement","statement_date":%q,
			"statement_balance_value":"100","statement_balance_scale":0}`, deposit.CommodityID, overlapJournalDay)), http.StatusCreated)
	require.Len(t, started.Candidates, 1)
	session := "/api/v1/reconciliations/" + strconv.FormatInt(started.ID, 10)
	readRuntimeJSON[struct{ ID int64 }](t, client.request(ctx, http.MethodPatch, session,
		fmt.Sprintf(`{"posting_version_ids":[%d]}`, started.Candidates[0].PostingID)), http.StatusOK)
	return func() {
		t.Helper()
		finished := readRuntimeJSON[struct{ Status string }](t,
			client.request(ctx, http.MethodPost, session+"/finish", `{"change_reason":"matched statement"}`), http.StatusOK)
		require.Equal(t, "finished", finished.Status)
	}
}

type runtimeReconciliationAge struct {
	State             string
	LastStatementDate string
}

type runtimeReconciliationResponse struct {
	State             string  `json:"state"`
	LastStatementDate *string `json:"last_statement_date"`
}

func (r *runtimeReconciliationResponse) age(t *testing.T) runtimeReconciliationAge {
	t.Helper()
	require.NotNil(t, r, "the account should be judged")
	age := runtimeReconciliationAge{State: r.State}
	if r.LastStatementDate != nil {
		age.LastStatementDate = *r.LastStatementDate
	}
	return age
}

func overviewReconciliationAge(t *testing.T, res *httptest.ResponseRecorder, accountID int64) runtimeReconciliationAge {
	t.Helper()
	overview := readRuntimeJSON[struct {
		Accounts []struct {
			Account        struct{ ID int64 }
			Reconciliation *runtimeReconciliationResponse
		}
	}](t, res, http.StatusOK)
	for _, row := range overview.Accounts {
		if row.Account.ID == accountID {
			return row.Reconciliation.age(t)
		}
	}
	require.FailNow(t, "the overview should list the reconciled account")
	return runtimeReconciliationAge{}
}

func accountReconciliationAge(t *testing.T, res *httptest.ResponseRecorder, accountID int64) runtimeReconciliationAge {
	t.Helper()
	lookup := readRuntimeJSON[struct {
		AccountID      int64 `json:"account_id"`
		Reconciliation *runtimeReconciliationResponse
	}](t, res, http.StatusOK)
	require.Equal(t, accountID, lookup.AccountID)
	return lookup.Reconciliation.age(t)
}

// attentionReconciliationAge reads the book's one reconcilable account back
// from Attention's counts.
func attentionReconciliationAge(t *testing.T, res *httptest.ResponseRecorder, _ int64) runtimeReconciliationAge {
	t.Helper()
	attention := readRuntimeJSON[struct {
		Notes []struct {
			ID         string
			State      string
			Count      *int
			NeverCount *int    `json:"never_count"`
			OldestDate *string `json:"oldest_date"`
		}
	}](t, res, http.StatusOK)
	require.Len(t, attention.Notes, 1)
	note := attention.Notes[0]
	require.Equal(t, "reconciliation", note.ID)
	require.Equal(t, "ready", note.State)
	require.NotNil(t, note.Count)
	require.NotNil(t, note.NeverCount)
	switch {
	case *note.NeverCount == 1 && *note.Count == 0:
		return runtimeReconciliationAge{State: "never_reconciled"}
	case *note.NeverCount == 0 && *note.Count == 1:
		require.NotNil(t, note.OldestDate)
		return runtimeReconciliationAge{State: "out_of_date", LastStatementDate: *note.OldestDate}
	}
	require.FailNow(t, "unexpected reconciliation counts", "count %d, never %d", *note.Count, *note.NeverCount)
	return runtimeReconciliationAge{}
}
