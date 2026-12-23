package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/testdb"
	"rekenraam/backend/migrations"
)

func TestRecurringReviewAPIReadsSkipAndSecurity(t *testing.T) {
	handler, database := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	input := recurringAPIInput(t, handler, cookie, csrf, commodityID)
	template := recurringResponse(t, recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, "/api/v1/recurring/templates", recurringJSON(t, input), http.StatusCreated))
	require.NotNil(t, template.NextDueOn)
	date := *template.NextDueOn
	path := "/api/v1/recurring/templates/" + strconvFormatInt(template.ID)
	body := `{"occurrence_date":"` + date + `","reason":"Skip this month"}`
	var before, after int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&before))
	recurringAPIRequest(t, handler, nil, "", http.MethodGet, "/api/v1/recurring/due", "", http.StatusUnauthorized)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due?limit=201", "", http.StatusBadRequest)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due?cursor=bad", "", http.StatusBadRequest)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path+"/occurrences?from=0000-01-01&to="+date, "", http.StatusBadRequest)
	recurringAPIRequest(t, handler, cookie, "", http.MethodPost, path+"/skip", body, http.StatusForbidden)
	recurringAPIRequest(t, handler, cookie, "", http.MethodPost, path+"/retry", `{"occurrence_date":"`+date+`"}`, http.StatusForbidden)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/skip", `{"occurrence_date":"`+date+`","reason":""}`, http.StatusBadRequest)
	res := recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path+"/occurrences?from="+date+"&to="+date, "", http.StatusOK)
	var planned recurringOccurrencesResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &planned))
	require.Len(t, planned.Occurrences, 1)
	assert.Nil(t, planned.Occurrences[0].ID)
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&after))
	assert.Equal(t, before, after)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/skip", body, http.StatusNoContent)
	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path+"/occurrences?from="+date+"&to="+date, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &planned))
	require.Len(t, planned.Occurrences, 1)
	assert.Equal(t, "skipped", planned.Occurrences[0].Status)
	assert.Equal(t, "Skip this month", planned.Occurrences[0].SkipReason)
	updated := recurringResponse(t, recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path, "", http.StatusOK))
	require.NotNil(t, updated.NextDueOn)
	assert.Greater(t, *updated.NextDueOn, date)
	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/retry", `{"occurrence_date":"`+date+`"}`, http.StatusConflict)
	assert.Contains(t, res.Body.String(), "RECURRING_OCCURRENCE_ALREADY_MATERIALIZED")
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/run-now", `{}`, http.StatusOK)
}

func TestRecurringDueAPIReflectsDraftEditsAndPosting(t *testing.T) {
	handler, database := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	account := createLedgerAccount(t, handler, cookie, csrf, "Due checking", "asset", "checking", commodityID, 2)
	category := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Due expense","category_type":"expense"}`)
	draft := generateRecurringDraft(t, handler, database, cookie, "2026-06-07", account.ID, category.ID, commodityID, 10000)
	// An incomplete edit remains visible and must not be misrepresented as balanced.
	mutateTransaction(t, handler, cookie, csrf, http.MethodPatch, "/api/v1/transactions/"+strconvFormatInt(draft.ID), balancedBody("2026-06-07", posting(account.ID, -9007199254740993, 2, commodityID), posting(category.ID, 10000, 2, commodityID)), http.StatusOK)
	res := recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
	var due recurringDueResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &due))
	require.Len(t, due.Items, 1)
	require.Len(t, due.Items[0].Amounts, 1)
	assert.Equal(t, draft.ID, *due.Items[0].TransactionID)
	assert.Equal(t, "-9007199254740993", due.Items[0].Amounts[0].CreditValue.String())
	assert.Equal(t, "10000", due.Items[0].Amounts[0].DebitValue.String())
	require.NotNil(t, due.Items[0].TransactionVersionID)
	reviewedVersion := *due.Items[0].TransactionVersionID
	path := "/api/v1/transactions/" + strconvFormatInt(draft.ID)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path+"/post/reconciliation-impact", "", http.StatusBadRequest)
	edited := mutateTransaction(t, handler, cookie, csrf, http.MethodPatch, path, balancedBody("2026-06-07", posting(account.ID, -10000, 2, commodityID), posting(category.ID, 10000, 2, commodityID)), http.StatusOK)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path+"/post/reconciliation-impact", "", http.StatusOK)
	// A post confirmed from the due row read before that edit must not post
	// the newer draft the owner never reviewed (#296).
	stale := recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/post", `{"expected_version_id":`+strconvFormatInt(reviewedVersion)+`}`, http.StatusConflict)
	assert.Contains(t, stale.Body.String(), "TRANSACTION_VERSION_STALE")
	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &due))
	require.Len(t, due.Items, 1)
	require.NotNil(t, due.Items[0].TransactionVersionID)
	assert.Equal(t, edited.VersionID, *due.Items[0].TransactionVersionID)
	mutateTransaction(t, handler, cookie, csrf, http.MethodPost, path+"/post", `{"expected_version_id":`+strconvFormatInt(edited.VersionID)+`}`, http.StatusOK)
	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &due))
	assert.Empty(t, due.Items)
}

func TestRecurringPostPreviewUsesStoredSameDayPositionsAndNamesCheckpoints(t *testing.T) {
	handler, database := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	account := createLedgerAccount(t, handler, cookie, csrf, "Same day checking", "asset", "checking", commodityID, 2)
	category := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Same day expense","category_type":"expense"}`)
	draft := generateRecurringDraft(t, handler, database, cookie, "2026-06-08", account.ID, category.ID, commodityID, 5000)
	posted := createTransactionForSession(t, handler, cookie, csrf, balancedBody("2026-06-08", posting(account.ID, -10000, 2, commodityID), posting(category.ID, 10000, 2, commodityID)), http.StatusCreated)
	reconcilePostingForSession(t, handler, cookie, csrf, account.ID, commodityID, posted.JournalEntries[0].Postings[0], "2026-06-08")
	before := listReconciliationCheckpointsForSession(t, handler, cookie, account.ID, "")
	path := "/api/v1/transactions/" + strconvFormatInt(draft.ID)
	var beforeAudit, afterAudit int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&beforeAudit))
	// The edit preview stays empty: promotion must use its own stored-position check.
	res := recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/reconciliation-impact", balancedBody("2026-06-08", posting(account.ID, -5000, 2, commodityID), posting(category.ID, 5000, 2, commodityID)), http.StatusOK)
	var impact reconciliationImpactResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &impact))
	assert.Empty(t, impact.AffectedCheckpoints)
	recurringAPIRequest(t, handler, nil, "", http.MethodGet, path+"/post/reconciliation-impact", "", http.StatusUnauthorized)
	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path+"/post/reconciliation-impact", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &impact))
	require.NotEmpty(t, impact.AffectedCheckpoints)
	require.NotNil(t, impact.AffectedCheckpoints[0].AccountName)
	assert.Equal(t, "Same day checking", *impact.AffectedCheckpoints[0].AccountName)
	assert.NotEmpty(t, impact.AffectedCheckpoints[0].CommodityCode)
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&afterAudit))
	assert.Equal(t, beforeAudit, afterAudit)
	assert.Equal(t, before, listReconciliationCheckpointsForSession(t, handler, cookie, account.ID, ""))
	mutateTransaction(t, handler, cookie, csrf, http.MethodPost, path+"/post", `{}`, http.StatusConflict)
	promoted := mutateTransaction(t, handler, cookie, csrf, http.MethodPost, path+"/post", `{"reconciliation_override":true}`, http.StatusOK)
	ids := make([]int64, 0)
	for _, cp := range impact.AffectedCheckpoints {
		ids = append(ids, cp.CheckpointID)
	}
	assert.ElementsMatch(t, ids, promoted.InvalidatedCheckpointIDs)
	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, path+"/post/reconciliation-impact", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &impact))
	assert.Empty(t, impact.AffectedCheckpoints)
}

func TestDiscardEditedGeneratedDraftPreservesAuditAndSkippedIdentity(t *testing.T) {
	handler, database := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	account := createLedgerAccount(t, handler, cookie, csrf, "Edited draft checking", "asset", "checking", commodityID, 2)
	category := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Edited draft expense","category_type":"expense"}`)
	draft := generateRecurringDraft(t, handler, database, cookie, "2026-06-07", account.ID, category.ID, commodityID, 5000)
	path := "/api/v1/transactions/" + strconvFormatInt(draft.ID)
	for _, amount := range []int64{6000, 7000} {
		mutateTransaction(t, handler, cookie, csrf, http.MethodPatch, path, balancedBody("2026-06-07", posting(account.ID, -amount, 2, commodityID), posting(category.ID, amount, 2, commodityID)), http.StatusOK)
	}
	var before, after int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&before))
	mutateTransactionNoBody(t, handler, cookie, csrf, http.MethodDelete, path, http.StatusNoContent)
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&after))
	assert.Equal(t, before+1, after)
	for _, table := range []string{"transactions", "transaction_versions", "journal_entries", "posting_versions"} {
		var count int
		require.NoError(t, database.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&count))
		assert.Zero(t, count, table)
	}
	var status string
	require.NoError(t, database.QueryRow(`SELECT status FROM recurring_occurrences`).Scan(&status))
	assert.Equal(t, "skipped", status)
	res := recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
	var page recurringDueResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &page))
	assert.Empty(t, page.Items)
	rows, err := database.Query(`PRAGMA foreign_key_check`)
	require.NoError(t, err)
	defer rows.Close()
	assert.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestRecurringPreviewSummaryAndRunNowAPI(t *testing.T) {
	handler, database := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	input := recurringAPIInput(t, handler, cookie, csrf, commodityID)
	input["frequency"] = "daily"
	input["lead_days"] = 0
	delete(input, "day_of_month")
	template := recurringResponse(t, recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, "/api/v1/recurring/templates", recurringJSON(t, input), http.StatusCreated))
	path := "/api/v1/recurring/templates/" + strconvFormatInt(template.ID) + "/run-now"
	var before, after int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&before))
	recurringAPIRequest(t, handler, nil, "", http.MethodPost, "/api/v1/recurring/preview", `{}`, http.StatusUnauthorized)
	recurringAPIRequest(t, handler, nil, "", http.MethodGet, "/api/v1/recurring/summary", "", http.StatusUnauthorized)
	preview := `{"frequency":"monthly","interval_count":1,"starts_on":"2026-01-31","day_of_month":31}`
	res := recurringAPIRequest(t, handler, cookie, "", http.MethodPost, "/api/v1/recurring/preview", preview, http.StatusOK)
	var dates recurringPreviewResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &dates))
	assert.Len(t, dates.Dates, 5)
	recurringAPIRequest(t, handler, cookie, "", http.MethodPost, path, `{}`, http.StatusForbidden)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path, `{"unexpected":true}`, http.StatusBadRequest)
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&after))
	assert.Equal(t, before, after)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path, `{}`, http.StatusOK)
	res = recurringAPIRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/recurring/summary", "", http.StatusOK)
	var summary recurringSummaryResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &summary))
	require.NotEmpty(t, summary.Today)
	var count int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM transactions t JOIN current_transaction_versions v ON v.transaction_id=t.id WHERE v.status='draft'`).Scan(&count))
	assert.Equal(t, 1, count)
	assert.Equal(t, count, summary.DraftCount)
}

// TestRecurringDueAPINamesArchivedTagBlocks pins #76: a blocked row carries a
// stable reason and the archived tags it refused, and a repaired template's
// retry turns the same row into one draft without either.
func TestRecurringDueAPINamesArchivedTagBlocks(t *testing.T) {
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	tag := createTagForSession(t, handler, cookie, csrf, `{"name":"Holiday","kind":"flag"}`)
	input := recurringAPIInput(t, handler, cookie, csrf, commodityID)
	input["tag_ids"] = []int64{tag.ID}
	input["frequency"], input["lead_days"] = "daily", 0
	delete(input, "day_of_month")
	template := recurringResponse(t, recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, "/api/v1/recurring/templates", recurringJSON(t, input), http.StatusCreated))
	path := "/api/v1/recurring/templates/" + strconvFormatInt(template.ID)
	mutateTag(t, handler, cookie, csrf, http.MethodPost, "/api/v1/tags/"+strconvFormatInt(tag.ID)+"/archive", http.StatusOK)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/run-now", `{}`, http.StatusOK)

	readDue := func() recurringDueResponse {
		t.Helper()
		var due recurringDueResponse
		res := recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &due))
		return due
	}
	due := readDue()
	require.Len(t, due.Items, 1)
	blocked := due.Items[0]
	assert.Equal(t, "blocked", blocked.Status)
	require.NotNil(t, blocked.BlockReason)
	assert.Equal(t, "archived_tag", *blocked.BlockReason)
	assert.Equal(t, []recurringBlockedTagResponse{{ID: tag.ID, Name: "Holiday"}}, blocked.BlockedTags)

	mutateTag(t, handler, cookie, csrf, http.MethodPost, "/api/v1/tags/"+strconvFormatInt(tag.ID)+"/restore", http.StatusOK)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/retry", `{"occurrence_date":"`+blocked.OccurrenceDate+`"}`, http.StatusOK)
	due = readDue()
	require.Len(t, due.Items, 1)
	assert.Equal(t, blocked.ID, due.Items[0].ID, "the retry generates the same occurrence")
	assert.Equal(t, "generated", due.Items[0].Status)
	assert.Nil(t, due.Items[0].BlockReason)
	assert.NotNil(t, due.Items[0].BlockedTags, "the list is an empty array, never null")
	assert.Empty(t, due.Items[0].BlockedTags)
}

// TestRecurringRetryAPIBlocksOnATagArchivedBeforeTheWrite pins the race in
// https://github.com/Rekenraam/rekenraam/issues/120: a tag
// archived after the retry was validated keeps the occurrence blocked with its
// named reason instead of answering an unexpected server error.
func TestRecurringRetryAPIBlocksOnATagArchivedBeforeTheWrite(t *testing.T) {
	database, databaseURL := testdb.Open(t)
	instance := newTestInstanceOnDatabase(t, database, databaseURL, HandlerOptions{})
	handler := instance.handler
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	tag := createTagForSession(t, handler, cookie, csrf, `{"name":"Holiday","kind":"flag"}`)
	tagPath := "/api/v1/tags/" + strconvFormatInt(tag.ID)
	input := recurringAPIInput(t, handler, cookie, csrf, commodityID)
	input["tag_ids"] = []int64{tag.ID}
	input["frequency"], input["lead_days"] = "daily", 0
	delete(input, "day_of_month")
	template := recurringResponse(t, recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, "/api/v1/recurring/templates", recurringJSON(t, input), http.StatusCreated))
	path := "/api/v1/recurring/templates/" + strconvFormatInt(template.ID)
	mutateTag(t, handler, cookie, csrf, http.MethodPost, tagPath+"/archive", http.StatusOK)
	recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/run-now", `{}`, http.StatusOK)
	mutateTag(t, handler, cookie, csrf, http.MethodPost, tagPath+"/restore", http.StatusOK)

	var due recurringDueResponse
	res := recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &due))
	require.Len(t, due.Items, 1)
	attempts := 0
	instance.services.Recurring.SetOccurrencePreparedForTest(func() {
		if attempts++; attempts == 1 {
			mutateTag(t, handler, cookie, csrf, http.MethodPost, tagPath+"/archive", http.StatusOK)
		}
	})
	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, path+"/retry", `{"occurrence_date":"`+due.Items[0].OccurrenceDate+`"}`, http.StatusOK)
	assert.JSONEq(t, `{"generated":0,"blocked":1}`, res.Body.String())

	res = recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &due))
	require.Len(t, due.Items, 1)
	require.NotNil(t, due.Items[0].BlockReason)
	assert.Equal(t, "archived_tag", *due.Items[0].BlockReason)
	assert.Equal(t, []recurringBlockedTagResponse{{ID: tag.ID, Name: "Holiday"}}, due.Items[0].BlockedTags)
}

// TestRecurringBlockReasonMigrationKeepsLegacyTagBlocksUnnamed pins #76's
// upgrade: a row blocked by an archived tag before the reason was stored takes
// the reason without naming a tag nobody recorded, and other blocks keep none.
func TestRecurringBlockReasonMigrationKeepsLegacyTagBlocksUnnamed(t *testing.T) {
	ctx := context.Background()
	handler, database := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	input := recurringAPIInput(t, handler, cookie, csrf, commodityID)
	template := recurringResponse(t, recurringAPIRequest(t, handler, cookie, csrf, http.MethodPost, "/api/v1/recurring/templates", recurringJSON(t, input), http.StatusCreated))

	provider, err := goose.NewProvider(goose.DialectSQLite3, database, migrations.FS)
	require.NoError(t, err)
	_, err = provider.DownTo(ctx, 19)
	require.NoError(t, err)
	for date, summary := range map[string]string{"2026-02-01": "transaction tag is invalid", "2026-03-01": "recurring template is unbalanced"} {
		_, err = database.ExecContext(ctx, `INSERT INTO recurring_occurrences
			(book_id, template_id, occurrence_date, status, error_summary, materialized_at, created_at, updated_at)
			VALUES (1, ?, ?, 'blocked', ?, '2026-03-01T00:00:00Z', '2026-03-01T00:00:00Z', '2026-03-01T00:00:00Z')`, template.ID, date, summary)
		require.NoError(t, err)
	}
	require.NoError(t, db.Migrate(ctx, database))

	res := recurringAPIRequest(t, handler, cookie, csrf, http.MethodGet, "/api/v1/recurring/due", "", http.StatusOK)
	var due recurringDueResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &due))
	require.Len(t, due.Items, 2)
	require.NotNil(t, due.Items[0].BlockReason)
	assert.Equal(t, "archived_tag", *due.Items[0].BlockReason)
	assert.Empty(t, due.Items[0].BlockedTags, "the legacy row names no tag")
	assert.Nil(t, due.Items[1].BlockReason, "another block keeps no reason")

	_, err = database.ExecContext(ctx, `UPDATE recurring_occurrences SET block_reason = 'archived_tag' WHERE occurrence_date = '2026-03-01' AND status = 'blocked'`)
	require.NoError(t, err, "the reason is a column on any blocked row")
	_, err = database.ExecContext(ctx, `UPDATE recurring_occurrences SET status = 'skipped', error_summary = '', skip_reason = 'x' WHERE occurrence_date = '2026-02-01'`)
	require.ErrorContains(t, err, "CHECK constraint failed", "only a blocked row carries a reason")
}
