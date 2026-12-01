package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A voided entry is out of the ledger whether or not it is soft-deleted, so
// moving it in or out of the Deleted view changes no reconciled balance. The
// guard once listed it anyway: restore asked for an override and, given one,
// invalidated an active checkpoint while the entry stayed voided.
func TestDeletingOrRestoringAVoidedEntryLeavesReconciliationAlone(t *testing.T) {
	t.Parallel()
	f := newReentryFixture(t)
	subject := f.spend(t, "2025-06-10")
	require.Equal(t, http.StatusOK, f.lifecycle(t, "void", subject.ID, "").Code)

	kept := f.spend(t, "2025-06-12")
	changePostingReconciliationStatusForSession(t, f.handler, f.cookie, f.csrf, f.checking.ID, `{
		"posting_version_ids":[`+strconvFormatInt(kept.JournalEntries[0].Postings[0].ID)+`],"status":"cleared","cleared_on":"2025-06-12"
	}`, http.StatusOK)
	started := startReconciliationForSession(t, f.handler, f.cookie, f.csrf, f.checking.ID, `{
		"commodity_id":`+strconvFormatInt(f.usd)+`,"source_kind":"statement","statement_date":"2025-06-12",
		"statement_balance_value":"-1000","statement_balance_scale":2
	}`, http.StatusCreated)
	finishReconciliationForSession(t, f.handler, f.cookie, f.csrf, started.ID, `{"change_reason":"matched statement"}`, http.StatusOK)
	activeCheckpoint := func() string { return listCheckpointsForSession(t, f.handler, f.cookie, f.checking.ID)[0].Status }

	for _, action := range []string{"soft-delete", "restore"} {
		res := f.preview(t, action, subject.ID)
		require.Equalf(t, http.StatusOK, res.Code, res.Body.String())
		var impact reconciliationImpactResponse
		require.NoError(t, json.NewDecoder(res.Body).Decode(&impact))
		assert.Emptyf(t, impact.AffectedCheckpoints, "%s of a voided entry touches no checkpoint", action)
		written := f.lifecycle(t, action, subject.ID, "")
		require.Equalf(t, http.StatusOK, written.Code, "%s needs no override: %s", action, written.Body.String())
		assert.Equal(t, "active", activeCheckpoint())
	}
	assert.Equal(t, "voided", readTransactionForSession(t, f.handler, f.cookie, subject.ID, http.StatusOK).Status)
}
