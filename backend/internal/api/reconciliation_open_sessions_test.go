package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openSessionsForAccount(t *testing.T, f reentryFixture, accountID int64) []openReconciliationSessionResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts/"+strconvFormatInt(accountID)+"/reconciliation", nil)
	req.AddCookie(f.cookie)
	res := httptest.NewRecorder()
	f.handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var lookup accountReconciliationLookupResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&lookup))
	require.NotNil(t, lookup.OpenSessions, "an account without open sessions lists none, not null")
	return lookup.OpenSessions
}

// The Reconcile start form offers an account's unfinished sessions from the
// lookup it already reads (https://github.com/Rekenraam/rekenraam/issues/71): open ones only, newest statement first, with
// the saved selection's size and difference in the account's normal sign.
func TestAccountReconciliationListsOpenSessions(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	card := createLedgerAccountOpenedOn(t, f.handler, f.cookie, f.csrf, "Open sessions card", "liability", "credit_card", f.usd, 2, "2025-01-01")
	assert.Empty(t, openSessionsForAccount(t, f, card.ID))

	purchase := createTransactionForSession(t, f.handler, f.cookie, f.csrf, balancedBody("2025-06-10",
		posting(card.ID, -2500, 2, f.usd), posting(f.food.ID, 2500, 2, f.usd)), http.StatusCreated)
	start := func(accountID int64, date string, value string) reconciliationSessionResponse {
		return startReconciliationForSession(t, f.handler, f.cookie, f.csrf, accountID, `{
			"commodity_id":`+strconvFormatInt(f.usd)+`,"source_kind":"statement","statement_date":"`+date+`",
			"statement_balance_value":"`+value+`","statement_balance_scale":2
		}`, http.StatusCreated)
	}
	older := start(card.ID, "2025-06-30", "-4000")
	newer := start(card.ID, "2025-07-31", "0")
	sameDay := start(card.ID, "2025-07-31", "0")
	discarded := start(card.ID, "2025-08-31", "0")
	finished := start(card.ID, "2025-06-01", "0")
	otherAccount := start(f.checking.ID, "2025-07-31", "0")

	previewReconciliationForSession(t, f.handler, f.cookie, f.csrf, older.ID, `{
		"posting_version_ids":[`+strconvFormatInt(purchase.JournalEntries[0].Postings[0].ID)+`]
	}`, http.StatusOK)
	voidReconciliationForSession(t, f.handler, f.cookie, f.csrf, discarded.ID, `{"change_reason":"discarded"}`, http.StatusOK)
	finishReconciliationForSession(t, f.handler, f.cookie, f.csrf, finished.ID, `{"change_reason":"matched statement"}`, http.StatusOK)

	listed := openSessionsForAccount(t, f, card.ID)
	ids := make([]int64, 0, len(listed))
	for _, session := range listed {
		ids = append(ids, session.ID)
	}
	require.Equal(t, []int64{sameDay.ID, newer.ID, older.ID}, ids, "newest statement first, then newest session")

	resumable := listed[2]
	assert.Equal(t, "2025-06-30", resumable.StatementDate)
	assert.Equal(t, f.usd, resumable.CommodityID)
	assert.Equal(t, "USD", resumable.CommodityCode)
	assert.Equal(t, 1, resumable.SelectedPostingCount)
	assert.Equal(t, "4000", resumable.StatementBalance.NormalQuantityValue.String(), "an amount owed reads positive")
	assert.Equal(t, "1500", resumable.Difference.NormalQuantityValue.String())
	assert.NotEmpty(t, resumable.CreatedAt)
	assert.Zero(t, listed[0].SelectedPostingCount)

	checking := openSessionsForAccount(t, f, f.checking.ID)
	require.Len(t, checking, 1)
	assert.Equal(t, otherAccount.ID, checking[0].ID)
}

// The list says which sessions Finish would refuse because the account no
// longer stands on their starting balance. Each case is checked against Finish
// itself, so the two rules cannot drift apart.
func TestAccountReconciliationOpenSessionsMatchFinishOnStaleStarts(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	start := func(date string) int64 {
		return startReconciliationForSession(t, f.handler, f.cookie, f.csrf, f.checking.ID, `{
			"commodity_id":`+strconvFormatInt(f.usd)+`,"source_kind":"statement","statement_date":"`+date+`",
			"statement_balance_value":"0","statement_balance_scale":2
		}`, http.StatusCreated).ID
	}
	current := func() map[int64]bool {
		byID := map[int64]bool{}
		for _, session := range openSessionsForAccount(t, f, f.checking.ID) {
			byID[session.ID] = session.StartIsCurrent
		}
		return byID
	}
	finish := func(id int64, status int) {
		finishReconciliationForSession(t, f.handler, f.cookie, f.csrf, id, `{"change_reason":"matched statement"}`, status)
	}

	june, july := start("2025-06-30"), start("2025-07-31")
	assert.Equal(t, map[int64]bool{june: true, july: true}, current(), "no checkpoint yet, and none expected")
	assert.Nil(t, openSessionsForAccount(t, f, f.checking.ID)[0].ReconciledThrough)

	finish(june, http.StatusOK)
	assert.Equal(t, map[int64]bool{july: false}, current(), "started without a checkpoint, and one is active now")
	finish(july, http.StatusConflict)

	august, september := start("2025-08-31"), start("2025-09-30")
	finish(august, http.StatusOK)
	assert.Equal(t, map[int64]bool{july: false, september: false}, current(), "started from June, and August is active now")
	finish(september, http.StatusConflict)

	for _, session := range openSessionsForAccount(t, f, f.checking.ID) {
		require.NotNil(t, session.ReconciledThrough)
		assert.Equal(t, "2025-08-31", *session.ReconciledThrough)
	}
	startReconciliationForSession(t, f.handler, f.cookie, f.csrf, f.checking.ID, `{
		"commodity_id":`+strconvFormatInt(f.usd)+`,"source_kind":"statement","statement_date":"2025-07-31",
		"statement_balance_value":"0","statement_balance_scale":2
	}`, http.StatusBadRequest)

	latest := listCheckpointsForSession(t, f.handler, f.cookie, f.checking.ID)[0]
	require.Equal(t, "2025-08-31", latest.StatementDate)
	voidReconciliationCheckpointForSession(t, f.handler, f.cookie, f.csrf, latest.ID, `{"change_reason":"wrong statement"}`, http.StatusOK)
	assert.Equal(t, map[int64]bool{july: false, september: true}, current(), "voiding August puts the account back on June")
	finish(september, http.StatusOK)
}
