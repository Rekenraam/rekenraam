package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Rekenraam/rekenraam#78. Voided and soft-deleted entries do not hold back a close, archive or
// disable, so an unvoid or restore can find that an account or category no
// longer accepts the entry's postings on their own dates. Both are refused
// with POSTING_REENTRY_INELIGIBLE, naming the account, the posting date and,
// when one exists, the date a reopen or restore must carry. The preview and
// the write give the same refusal, and the entry keeps its state.

type reentryFixture struct {
	handler  http.Handler
	database *sql.DB
	cookie   *http.Cookie
	csrf     string
	usd      int64
	checking accountResponse
	food     categoryResponse
	fuel     categoryResponse
}

func newReentryFixture(t *testing.T) reentryFixture {
	t.Helper()
	handler, database := newSetupTestHandler(t)
	cookie, csrf, usd := setupAccountAPITest(t, handler)
	return reentryFixture{
		handler: handler, database: database, cookie: cookie, csrf: csrf, usd: usd,
		checking: createLedgerAccountOpenedOn(t, handler, cookie, csrf, "Reentry checking", "asset", "checking", usd, 2, "2025-01-01"),
		food:     createCategoryForSession(t, handler, cookie, csrf, `{"name":"Reentry food","category_type":"expense"}`),
		fuel:     createCategoryForSession(t, handler, cookie, csrf, `{"name":"Reentry fuel","category_type":"expense"}`),
	}
}

func (f reentryFixture) spend(t *testing.T, date string) transactionResponse {
	t.Helper()
	return createTransactionForSession(t, f.handler, f.cookie, f.csrf, balancedBody(date,
		posting(f.checking.ID, -1000, 2, f.usd), posting(f.food.ID, 1000, 2, f.usd)), http.StatusCreated)
}

// splitSpend has one checking posting and two category postings, so a
// refusal must name the one posting whose category refuses it.
func (f reentryFixture) splitSpend(t *testing.T, date string) transactionResponse {
	t.Helper()
	return createTransactionForSession(t, f.handler, f.cookie, f.csrf, balancedBody(date,
		posting(f.checking.ID, -3000, 2, f.usd), posting(f.food.ID, 1000, 2, f.usd), posting(f.fuel.ID, 2000, 2, f.usd)), http.StatusCreated)
}

func (f reentryFixture) lifecycle(t *testing.T, action string, id int64, body string) *httptest.ResponseRecorder {
	t.Helper()
	if body == "" {
		body = `{"change_reason":"reentry probe"}`
	}
	return referenceDataRequest(f.handler, f.cookie, f.csrf, http.MethodPost, "/api/v1/transactions/"+strconvFormatInt(id)+"/"+action, body)
}

func (f reentryFixture) preview(t *testing.T, action string, id int64) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/transactions/"+strconvFormatInt(id)+"/"+action+"/reconciliation-impact", nil)
	req.AddCookie(f.cookie)
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	return res
}

func (f reentryFixture) changeAccount(t *testing.T, action string, body string) {
	t.Helper()
	mutateAccountWithBody(t, f.handler, f.cookie, f.csrf, http.MethodPost, "/api/v1/accounts/"+strconvFormatInt(f.checking.ID)+"/"+action, body, http.StatusOK)
}

func (f reentryFixture) changeCategory(t *testing.T, category categoryResponse, action string, effectiveFrom string) {
	t.Helper()
	mutateCategory(t, f.handler, f.cookie, f.csrf, http.MethodPost, "/api/v1/categories/"+strconvFormatInt(category.ID)+"/"+action,
		`{"effective_from":"`+effectiveFrom+`"}`, http.StatusOK)
}

func (f reentryFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var count int
	require.NoError(t, f.database.QueryRow(query, args...).Scan(&count))
	return count
}

// reentryRefusal decodes a POSTING_REENTRY_INELIGIBLE response.
func reentryRefusal(t *testing.T, res *httptest.ResponseRecorder) postingReentryBody {
	t.Helper()
	require.Equalf(t, http.StatusConflict, res.Code, res.Body.String())
	var body errorResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	require.Equal(t, "POSTING_REENTRY_INELIGIBLE", body.Error.Code)
	require.NotNil(t, body.Error.PostingReentry)
	return *body.Error.PostingReentry
}

func TestUnvoidAfterTheAccountClosedIsRefusedUntilARepairOnThePostingDate(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	const postingDate = "2025-03-10"
	subject := f.spend(t, postingDate)
	require.Equal(t, http.StatusOK, f.lifecycle(t, "void", subject.ID, "").Code)

	// The voided entry does not hold the close or the archive back.
	f.changeAccount(t, "close", `{"closed_on":"2025-03-05"}`)
	f.changeAccount(t, "archive", `{"effective_from":"2025-03-05"}`)

	previewed := reentryRefusal(t, f.preview(t, "unvoid", subject.ID))
	assert.Equal(t, "account_archived_after_close", previewed.Rule, "closed before the posting: a restore and then a reopen")
	assert.Equal(t, postingDate, previewed.EntryDate)
	assert.Equal(t, "2025-03-05", previewed.LatestChangeDate)
	assert.Equal(t, postingDate, previewed.RepairDate, "a reopen dated on the posting day repairs it")
	assert.Equal(t, f.checking.ID, previewed.Account.ID)
	if assert.NotNil(t, previewed.Account.Name) {
		assert.Equal(t, "Reentry checking", *previewed.Account.Name)
	}

	written := reentryRefusal(t, f.lifecycle(t, "unvoid", subject.ID, ""))
	assert.Equal(t, previewed, written, "preview and write refuse alike")
	after := readTransactionForSession(t, f.handler, f.cookie, subject.ID, http.StatusOK)
	assert.Equal(t, "voided", after.Status)
	assert.Equal(t, 0, f.count(t, `SELECT COUNT(1) FROM audit_events WHERE operation = 'transaction.unvoid'`), "a refusal audits nothing")

	// Restoring the archive on the posting date still leaves it closed then.
	f.changeAccount(t, "restore", `{"effective_from":"`+postingDate+`"}`)
	stillClosed := reentryRefusal(t, f.preview(t, "unvoid", subject.ID))
	assert.Equal(t, "account_closed", stillClosed.Rule)
	assert.Equal(t, postingDate, stillClosed.LatestChangeDate)
	assert.Equal(t, postingDate, stillClosed.RepairDate)

	f.changeAccount(t, "reopen", `{"effective_from":"`+postingDate+`"}`)
	require.Equal(t, http.StatusOK, f.preview(t, "unvoid", subject.ID).Code)
	unvoided := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost, "/api/v1/transactions/"+strconvFormatInt(subject.ID)+"/unvoid",
		`{"change_reason":"account reopened"}`, http.StatusOK)
	assert.Equal(t, "posted", unvoided.Status)
}

func TestRestoreNamesTheSplitPostingADisabledCategoryRefuses(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	const postingDate = "2025-06-10"
	subject := f.splitSpend(t, postingDate)
	require.Equal(t, http.StatusOK, f.lifecycle(t, "soft-delete", subject.ID, "").Code)

	// The deleted entry does not hold the disable back.
	f.changeCategory(t, f.fuel, "disable", "2025-06-01")

	previewed := reentryRefusal(t, f.preview(t, "restore", subject.ID))
	assert.Equal(t, "category_inactive", previewed.Rule)
	assert.Equal(t, f.fuel.ID, previewed.Account.ID, "only the fuel posting is refused")
	assert.Equal(t, postingDate, previewed.EntryDate)
	assert.Equal(t, postingDate, previewed.RepairDate)
	written := reentryRefusal(t, f.lifecycle(t, "restore", subject.ID, ""))
	assert.Equal(t, previewed, written)
	readTransactionForSession(t, f.handler, f.cookie, subject.ID, http.StatusNotFound)
	assert.Equal(t, 1, f.count(t, `SELECT COUNT(1) FROM transaction_deletion_events WHERE transaction_id = ?`, subject.ID),
		"a refused restore records no deletion event")

	// Restoring the category after the posting date makes it usable today,
	// but nothing can be dated back before that change any more.
	f.changeCategory(t, f.fuel, "restore", "2025-07-01")
	late := reentryRefusal(t, f.lifecycle(t, "restore", subject.ID, ""))
	assert.Equal(t, "category_inactive", late.Rule)
	assert.Equal(t, "2025-07-01", late.LatestChangeDate)
	assert.Empty(t, late.RepairDate, "no dated repair reaches the posting once a later change exists")
}

func TestReentryRetriedAfterARepairGoesThroughTheReconciliationReview(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	const postingDate = "2025-06-10"
	subject := f.splitSpend(t, postingDate)
	require.Equal(t, http.StatusOK, f.lifecycle(t, "void", subject.ID, "").Code)

	// A statement covering the posting date is reconciled while the entry is
	// voided, so putting it back changes a reconciled balance.
	kept := f.spend(t, "2025-06-12")
	changePostingReconciliationStatusForSession(t, f.handler, f.cookie, f.csrf, f.checking.ID, `{
		"posting_version_ids":[`+strconvFormatInt(kept.JournalEntries[0].Postings[0].ID)+`],"status":"cleared","cleared_on":"2025-06-12"
	}`, http.StatusOK)
	started := startReconciliationForSession(t, f.handler, f.cookie, f.csrf, f.checking.ID, `{
		"commodity_id":`+strconvFormatInt(f.usd)+`,"source_kind":"statement","statement_date":"2025-06-12",
		"statement_balance_value":"-1000","statement_balance_scale":2
	}`, http.StatusCreated)
	finishReconciliationForSession(t, f.handler, f.cookie, f.csrf, started.ID, `{"change_reason":"matched statement"}`, http.StatusOK)
	checkpoints := listCheckpointsForSession(t, f.handler, f.cookie, f.checking.ID)
	require.Len(t, checkpoints, 1)
	checkpointID := checkpoints[0].ID
	override := `{"change_reason":"category restored","reconciliation_override":true,"reconciliation_override_checkpoint_ids":[` + strconvFormatInt(checkpointID) + `]}`

	f.changeCategory(t, f.fuel, "disable", "2025-06-01")
	// Ineligibility comes first: no override could make the entry valid.
	reentryRefusal(t, f.preview(t, "unvoid", subject.ID))
	reentryRefusal(t, f.lifecycle(t, "unvoid", subject.ID, override))
	assert.Equal(t, "active", listCheckpointsForSession(t, f.handler, f.cookie, f.checking.ID)[0].Status,
		"a refused re-entry leaves the checkpoint active")

	f.changeCategory(t, f.fuel, "restore", postingDate)
	res := f.preview(t, "unvoid", subject.ID)
	require.Equalf(t, http.StatusOK, res.Code, res.Body.String())
	var impact reconciliationImpactResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&impact))
	require.Len(t, impact.AffectedCheckpoints, 1)
	assert.Equal(t, checkpointID, impact.AffectedCheckpoints[0].CheckpointID)

	refused := f.lifecycle(t, "unvoid", subject.ID, "")
	require.Equalf(t, http.StatusConflict, refused.Code, refused.Body.String())
	assert.Equal(t, "CONFLICT", apiErrorCode(t, refused), "the reconciliation review is still required")
	unvoided := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost, "/api/v1/transactions/"+strconvFormatInt(subject.ID)+"/unvoid",
		override, http.StatusOK)
	assert.Equal(t, "posted", unvoided.Status)
	assert.Equal(t, []int64{checkpointID}, unvoided.InvalidatedCheckpointIDs)
}

func TestReentryAcceptsPostingsStillEligibleOnTheirOwnDates(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	earlier := f.spend(t, "2025-04-01")
	lastDay := f.spend(t, "2025-05-15")
	require.Equal(t, http.StatusOK, f.lifecycle(t, "void", earlier.ID, "").Code)
	require.Equal(t, http.StatusOK, f.lifecycle(t, "soft-delete", lastDay.ID, "").Code)

	// Today the category is disabled and the account archived, but both
	// accepted these postings on their own dates.
	f.changeCategory(t, f.food, "disable", "2025-05-15")
	f.changeAccount(t, "close", `{"closed_on":"2025-05-20"}`)
	f.changeAccount(t, "archive", `{"effective_from":"2025-05-20"}`)

	require.Equal(t, http.StatusOK, f.preview(t, "unvoid", earlier.ID).Code)
	assert.Equal(t, "posted", mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost,
		"/api/v1/transactions/"+strconvFormatInt(earlier.ID)+"/unvoid", `{"change_reason":"valid"}`, http.StatusOK).Status)
	require.Equal(t, http.StatusOK, f.preview(t, "restore", lastDay.ID).Code)
	restored := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost,
		"/api/v1/transactions/"+strconvFormatInt(lastDay.ID)+"/restore", `{"change_reason":"valid"}`, http.StatusOK)
	assert.Empty(t, restored.DeletedAt, "a disabled category keeps its last day (#664)")
}

func TestRestoringADeletedVoidedEntryOnlyMakesItVisible(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	subject := f.spend(t, "2025-03-10")
	require.Equal(t, http.StatusOK, f.lifecycle(t, "void", subject.ID, "").Code)
	f.changeAccount(t, "close", `{"closed_on":"2025-03-05"}`)
	f.changeAccount(t, "archive", `{"effective_from":"2025-03-05"}`)

	// Soft delete stays available for an entry its account no longer accepts.
	require.Equal(t, http.StatusOK, f.lifecycle(t, "soft-delete", subject.ID, "").Code)
	require.Equal(t, http.StatusOK, f.preview(t, "restore", subject.ID).Code)
	restored := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost,
		"/api/v1/transactions/"+strconvFormatInt(subject.ID)+"/restore", `{"change_reason":"keep the record"}`, http.StatusOK)
	assert.Equal(t, "voided", restored.Status)
	assert.Empty(t, restored.DeletedAt)
	assert.Empty(t, accountRegisterForSession(t, f.handler, f.cookie, f.checking.ID, "").Entries, "a voided entry stays out of the ledger")

	// A repeated restore changes nothing, as before.
	again := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost,
		"/api/v1/transactions/"+strconvFormatInt(subject.ID)+"/restore", `{"change_reason":"again"}`, http.StatusOK)
	assert.Equal(t, restored.VersionID, again.VersionID)
}

// Rekenraam/rekenraam#86 keeps turning off Allows postings possible while only voided or
// deleted entries use a category. That is its own refusal, repaired by
// turning it back on from the posting date, not a currency or precision one.
func TestRestoreAfterAllowsPostingsWasTurnedOffNamesThatRule(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	const postingDate = "2025-06-10"
	subject := f.spend(t, postingDate)
	require.Equal(t, http.StatusOK, f.lifecycle(t, "soft-delete", subject.ID, "").Code)
	categoryPath := "/api/v1/categories/" + strconvFormatInt(f.food.ID)
	mutateCategory(t, f.handler, f.cookie, f.csrf, http.MethodPatch, categoryPath, `{"allows_postings":false,"effective_from":"2025-06-01"}`, http.StatusOK)

	refusal := reentryRefusal(t, f.lifecycle(t, "restore", subject.ID, ""))
	assert.Equal(t, "postings_disabled", refusal.Rule)
	assert.Equal(t, f.food.ID, refusal.Account.ID)
	assert.Equal(t, postingDate, refusal.RepairDate)

	mutateCategory(t, f.handler, f.cookie, f.csrf, http.MethodPatch, categoryPath, `{"allows_postings":true,"effective_from":"`+postingDate+`"}`, http.StatusOK)
	restored := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost,
		"/api/v1/transactions/"+strconvFormatInt(subject.ID)+"/restore", `{"change_reason":"postings allowed again"}`, http.StatusOK)
	assert.Empty(t, restored.DeletedAt)
}

// An archived account whose close date still covers the posting needs only a
// restore: restoring returns it to closed, which accepts entries up to its
// close date. Reopening it as well would make it active for no reason.
func TestUnvoidOnAnArchivedAccountsCloseDayNeedsOnlyARestore(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	const day = "2025-03-10"
	subject := f.spend(t, day)
	require.Equal(t, http.StatusOK, f.lifecycle(t, "void", subject.ID, "").Code)
	f.changeAccount(t, "close", `{"closed_on":"`+day+`"}`)
	f.changeAccount(t, "archive", `{"effective_from":"`+day+`"}`)

	refusal := reentryRefusal(t, f.lifecycle(t, "unvoid", subject.ID, ""))
	assert.Equal(t, "account_archived", refusal.Rule)
	assert.Equal(t, day, refusal.RepairDate)

	f.changeAccount(t, "restore", `{"effective_from":"`+day+`"}`)
	unvoided := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost,
		"/api/v1/transactions/"+strconvFormatInt(subject.ID)+"/unvoid", `{"change_reason":"restored"}`, http.StatusOK)
	assert.Equal(t, "posted", unvoided.Status)
	assert.Equal(t, "closed", readAccountStatus(t, f), "the account stays closed")
}

func readAccountStatus(t *testing.T, f reentryFixture) string {
	t.Helper()
	var status string
	require.NoError(t, f.database.QueryRow(`
		SELECT status FROM account_versions WHERE account_id = ?
		ORDER BY effective_from DESC, version_seq DESC LIMIT 1`, f.checking.ID).Scan(&status))
	return status
}
