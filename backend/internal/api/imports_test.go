package api

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/internal/app"
	"rekenraam/backend/internal/db"
	"rekenraam/backend/internal/testdb"
	"rekenraam/backend/migrations"
)

// --- Bootstrap ---

// bootstrapImportAPITest wires an owner/book/currency/account/category the
// same way the ledger tests do, so QIF rows can resolve to a real postable
// account and category.
func bootstrapImportAPITest(t *testing.T, handler http.Handler) (sessionCookie *http.Cookie, csrfToken string, commodityID int64, checking accountResponse, groceries categoryResponse) {
	t.Helper()
	sessionCookie, csrfToken, commodityID = setupAccountAPITest(t, handler)
	checking, groceries = createImportTargets(t, handler, sessionCookie, csrfToken, commodityID)
	return sessionCookie, csrfToken, commodityID, checking, groceries
}

func createImportTargets(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, commodityID int64) (checking accountResponse, groceries categoryResponse) {
	t.Helper()
	checking = createLedgerAccount(t, handler, sessionCookie, csrfToken, "Checking", "asset", "checking", commodityID, 2)
	groceries = createCategoryForSession(t, handler, sessionCookie, csrfToken, `{"name":"Groceries","category_type":"expense"}`)
	return checking, groceries
}

// --- Request helpers ---

func startQIFImportForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, filename string, qifContent string, wantStatus int) startImportResponse {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write([]byte(qifContent))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	require.Equal(t, wantStatus, res.Code, res.Body.String())

	var response startImportResponse
	if wantStatus == http.StatusCreated {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
	}
	return response
}

func startMultipartImportForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, includeFileField bool, filename string, contents []byte, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if includeFileField {
		part, err := writer.CreateFormFile("file", filename)
		require.NoError(t, err)
		_, err = part.Write(contents)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	require.Equal(t, wantStatus, res.Code, res.Body.String())
	return res
}

func getImportBatchForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, batchID int64, suffix string, wantStatus int) getImportBatchResponse {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/imports/"+strconv.FormatInt(batchID, 10)+suffix, nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	require.Equal(t, wantStatus, res.Code, res.Body.String())

	var response getImportBatchResponse
	if wantStatus == http.StatusOK {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
	}
	return response
}

func patchImportBatchForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, batchID int64, body string, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/imports/"+strconv.FormatInt(batchID, 10), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	require.Equal(t, wantStatus, res.Code, res.Body.String())
	return res
}

func previewCommitImportBatchForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, batchID int64, wantStatus int) previewCommitResponse {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports/"+strconv.FormatInt(batchID, 10)+"/preview-commit", nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	require.Equal(t, wantStatus, res.Code, res.Body.String())

	var response previewCommitResponse
	if wantStatus == http.StatusOK {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
	}
	return response
}

// commitImportBatchForSession starts a commit. With wantStatus 200 it expects
// the 202 start, waits for the worker to finish the run and returns its
// outcome, as the import screen reads it (#154); any other status is the
// start request's own refusal.
func commitImportBatchForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, batchID int64, body string, wantStatus int) importCommitResultResponse {
	t.Helper()

	started := startImportCommitForSession(t, handler, sessionCookie, csrfToken, batchID, body, wantStatus)
	if wantStatus != http.StatusOK {
		return importCommitResultResponse{}
	}
	run := waitForImportCommitRun(t, handler, sessionCookie, batchID, started.CommitRun.ID)
	require.Equal(t, "finished", run.Status, "commit run failed: %v", run.ErrorCode)
	require.NotNil(t, run.Result)
	return *run.Result
}

// startImportCommitForSession sends the commit start. wantStatus 200 stands
// for a started run (202).
func startImportCommitForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, batchID int64, body string, wantStatus int) startImportCommitResponse {
	t.Helper()

	if body == "" {
		body = "{}"
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports/"+strconv.FormatInt(batchID, 10)+"/commit", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	if wantStatus == http.StatusOK {
		wantStatus = http.StatusAccepted
	}
	require.Equal(t, wantStatus, res.Code, res.Body.String())

	var response startImportCommitResponse
	if wantStatus == http.StatusAccepted {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
		require.Equal(t, response.StatusURL, res.Header().Get("Location"))
	}
	return response
}

// waitForImportCommitRun reads the batch until the run settles. The reads back
// off from 5 ms to 250 ms: a short run settles at once, and a long one is not
// slowed by reads competing with its worker for the one connection. The bound
// only has to stay inside the package deadline: a 1,000-row run takes about
// 25 s alone under -race and over two minutes beside the package's other
// parallel tests in the full gate.
func waitForImportCommitRun(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, batchID, runID int64) importCommitRunResponse {
	t.Helper()
	deadline := time.Now().Add(4 * time.Minute)
	for delay := 5 * time.Millisecond; ; delay = min(2*delay, 250*time.Millisecond) {
		batch := getImportBatchForSession(t, handler, sessionCookie, batchID, "?limit=1", http.StatusOK)
		require.NotNil(t, batch.CommitRun)
		require.Equal(t, runID, batch.CommitRun.ID)
		run := *batch.CommitRun
		if run.Status == "finished" || run.Status == "failed" {
			return run
		}
		require.True(t, time.Now().Before(deadline), "commit run %d still %s with %d of %d rows", runID, run.Status, run.ProcessedRows, run.TotalRows)
		time.Sleep(delay)
	}
}

// reviewedImportOverrideBody previews the batch and returns a commit body
// whose override names the checkpoints that preview listed (#305).
func reviewedImportOverrideBody(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, batchID int64) string {
	t.Helper()
	preview := previewCommitImportBatchForSession(t, handler, sessionCookie, batchID, http.StatusOK)
	ids := make([]int64, 0, len(preview.ReconciliationCheckpoints))
	for _, checkpoint := range preview.ReconciliationCheckpoints {
		ids = append(ids, checkpoint.CheckpointID)
	}
	body, err := json.Marshal(map[string]any{"reconciliation_override": true, "reconciliation_override_checkpoint_ids": ids})
	require.NoError(t, err)
	return string(body)
}

func discardImportBatchForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, batchID int64, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports/"+strconv.FormatInt(batchID, 10)+"/discard", nil)
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	require.Equal(t, wantStatus, res.Code, res.Body.String())
	return res
}

func listImportBatchesForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, suffix string, wantStatus int) listImportBatchesResponse {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/imports"+suffix, nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	require.Equal(t, wantStatus, res.Code, res.Body.String())

	var response listImportBatchesResponse
	if wantStatus == http.StatusOK {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
	}
	return response
}

func qifRow(date, amount, payee string) string {
	return "!Type:Bank\nD" + date + "\nT" + amount + "\nP" + payee + "\n^\n"
}

// resolutionPatchBody builds a PATCH /imports/{id} request body resolving
// the given rows against one account/commodity/category. The resolution
// field is itself a JSON-encoded string (see rowResolutionPatchRequest), so
// this marshals in two passes rather than string-concatenating JSON into a
// JSON string, which is easy to get subtly wrong.
func resolutionPatchBody(t *testing.T, accountID, commodityID, categoryID int64, rowIDs ...int64) string {
	t.Helper()

	resolution := map[string]any{
		"account_id":   accountID,
		"commodity_id": commodityID,
		"category_id":  categoryID,
	}
	resolutionJSON, err := json.Marshal(resolution)
	require.NoError(t, err)

	patches := make([]rowResolutionPatchRequest, 0, len(rowIDs))
	for _, rowID := range rowIDs {
		patches = append(patches, rowResolutionPatchRequest{
			RowID:          rowID,
			ResolutionJSON: string(resolutionJSON),
		})
	}
	body, err := json.Marshal(patchImportBatchRequest{RowResolutions: patches})
	require.NoError(t, err)
	return string(body)
}

func createImportRuleForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken, body string) importRuleResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/import-rules", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())
	var response importRuleResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
	return response
}

func resolutionPatchPreservingRules(t *testing.T, row importStagedRowResponse, accountID, commodityID int64) string {
	t.Helper()
	var resolution map[string]any
	require.NoError(t, json.Unmarshal([]byte(row.ResolutionJSON), &resolution))
	resolution["account_id"] = accountID
	resolution["commodity_id"] = commodityID
	resolutionJSON, err := json.Marshal(resolution)
	require.NoError(t, err)
	body, err := json.Marshal(patchImportBatchRequest{RowResolutions: []rowResolutionPatchRequest{{
		RowID: row.ID, ResolutionJSON: string(resolutionJSON),
	}}})
	require.NoError(t, err)
	return string(body)
}

// --- Lifecycle ---

func TestImportQIFLifecycle_StartPatchPreviewCommitCreatesLedgerTransaction(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)

	qif := qifRow("06/01/26", "-42.50", "Grocery Store") + qifRow("06/05/26", "1500.00", "Salary")
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qif, http.StatusCreated)

	assert.Equal(t, "previewing", started.Batch.Status)
	assert.Equal(t, "qif", started.Batch.SourceKind)
	require.Len(t, started.Rows, 2)
	assert.Equal(t, "new", started.Rows[0].DedupeStatus)
	assert.Equal(t, "pending", started.Rows[0].CommitStatus)

	patchBody := resolutionPatchBody(t, checking.ID, commodityID, groceries.ID, started.Rows[0].ID, started.Rows[1].ID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusNoContent)

	preview := previewCommitImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, http.StatusOK)
	assert.Equal(t, 2, preview.IncludableCount)
	assert.Equal(t, 0, preview.DuplicateCount)
	assert.Empty(t, preview.ReconciliationIssues)

	commit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "committed", commit.Status)
	assert.Equal(t, 2, commit.TotalRows)
	assert.Equal(t, 2, commit.CommittedCount)
	assert.Equal(t, 0, commit.SkippedCount)
	assert.Equal(t, 0, commit.FailedCount)

	got := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "committed", got.Batch.Status)
	require.Len(t, got.Rows, 2)
	for _, row := range got.Rows {
		assert.Equal(t, "committed", row.CommitStatus)
		require.NotNil(t, row.CommittedTransactionID)
		require.NotNil(t, row.CommittedIdentityID)
		require.Len(t, row.CommitEffects, 1)
		assert.Equal(t, int64(1), row.CommitEffects[0].EffectSeq)
		assert.Equal(t, row.CommittedTransactionID, row.CommitEffects[0].TransactionID)
		assert.Nil(t, row.CommitEffects[0].OperationID)
	}
	bundle := downloadBundle(t, handler, sessionCookie, "")
	identities := bundle.table(t, "import-identities.csv")
	effects := bundle.table(t, "import-identity-effects.csv")
	require.Len(t, identities.rows, 2)
	require.Len(t, effects.rows, 2)
	assert.Equal(t, identities.column(identities.rows[0], "identity_id"), effects.column(effects.rows[0], "identity_id"))
	assert.Equal(t, "1", effects.column(effects.rows[0], "effect_seq"))

	list := listTransactionsForSession(t, handler, sessionCookie, "?q=Grocery")
	require.Len(t, list.Transactions, 1)
	assert.Equal(t, "posted", list.Transactions[0].Status)

	batches := listImportBatchesForSession(t, handler, sessionCookie, "", http.StatusOK)
	require.Len(t, batches.Batches, 1)
	assert.Equal(t, "committed", batches.Batches[0].Status)
}

func TestImportRules_FirstContainsMatchIsVisibleAndCommitsThroughLedger(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)
	travel := createCategoryForSession(t, handler, sessionCookie, csrfToken, `{"name":"Travel","category_type":"expense"}`)
	merchant := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Market Hall"}`)
	project := createTagForSession(t, handler, sessionCookie, csrfToken, `{"name":"City break","kind":"project"}`)

	// The lower numeric priority wins even though the broader rule was created first.
	_ = createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{
		"name":"Any market","priority":200,"match_field":"payee","contains_text":"market","category_id":`+strconvFormatInt(groceries.ID)+`
	}`)
	winner := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{
		"name":"Market Hall travel","priority":10,"match_field":"payee","contains_text":"MARKET HALL",
		"category_id":`+strconvFormatInt(travel.ID)+`,"payee_id":`+strconvFormatInt(merchant.ID)+`,"tag_ids":[`+strconvFormatInt(project.ID)+`]
	}`)

	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("08/28/26", "-24.75", "Market Hall Amsterdam"), http.StatusCreated)
	require.Len(t, started.Rows, 1)
	var resolution app.ImportRowResolution
	require.NoError(t, json.Unmarshal([]byte(started.Rows[0].ResolutionJSON), &resolution))
	require.NotNil(t, resolution.AppliedRuleID)
	assert.Equal(t, winner.ID, *resolution.AppliedRuleID)
	assert.Equal(t, "Market Hall travel", resolution.AppliedRuleName)
	require.NotNil(t, resolution.CategoryID)
	assert.Equal(t, travel.ID, *resolution.CategoryID)
	require.NotNil(t, resolution.PayeeID)
	assert.Equal(t, merchant.ID, *resolution.PayeeID)
	assert.Equal(t, []int64{project.ID}, resolution.TagIDs)

	patchBody := resolutionPatchPreservingRules(t, started.Rows[0], checking.ID, commodityID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusNoContent)
	commit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)
	require.Equal(t, 1, commit.CommittedCount)

	transactions := listTransactionsForSession(t, handler, sessionCookie, "?payee_id="+strconvFormatInt(merchant.ID))
	require.Len(t, transactions.Transactions, 1)
	assert.ElementsMatch(t, []int64{project.ID}, transactions.Transactions[0].TagIDs)
	require.Len(t, transactions.Transactions[0].JournalEntries, 1)
	assert.Equal(t, travel.ID, transactions.Transactions[0].JournalEntries[0].Postings[1].AccountID)
}

func TestImportRules_CRUDIsOrderedAndAudited(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, groceries := bootstrapImportAPITest(t, handler)
	late := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Late","priority":200,"match_field":"payee","contains_text":"shop","category_id":`+strconvFormatInt(groceries.ID)+`}`)
	early := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Early","priority":10,"match_field":"description","contains_text":"coffee","category_id":`+strconvFormatInt(groceries.ID)+`}`)

	listRequest := httptest.NewRequest(http.MethodGet, "/api/v1/import-rules", nil)
	listRequest.AddCookie(sessionCookie)
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, listRequest)
	require.Equal(t, http.StatusOK, listResponse.Code, listResponse.Body.String())
	var listed listImportRulesResponse
	require.NoError(t, json.NewDecoder(listResponse.Body).Decode(&listed))
	require.Len(t, listed.Rules, 2)
	assert.Equal(t, []int64{early.ID, late.ID}, []int64{listed.Rules[0].ID, listed.Rules[1].ID})

	patchRequest := httptest.NewRequest(http.MethodPatch, "/api/v1/import-rules/"+strconvFormatInt(late.ID), strings.NewReader(`{"name":"Late disabled","enabled":false}`))
	patchRequest.Header.Set("Content-Type", "application/json")
	patchRequest.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(patchRequest)
	patchRequest.AddCookie(sessionCookie)
	patchResponse := httptest.NewRecorder()
	handler.ServeHTTP(patchResponse, patchRequest)
	require.Equal(t, http.StatusOK, patchResponse.Code, patchResponse.Body.String())
	var updated importRuleResponse
	require.NoError(t, json.NewDecoder(patchResponse.Body).Decode(&updated))
	assert.Equal(t, "Late disabled", updated.Name)
	assert.False(t, updated.Enabled)

	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/v1/import-rules/"+strconvFormatInt(early.ID), nil)
	deleteRequest.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(deleteRequest)
	deleteRequest.AddCookie(sessionCookie)
	deleteResponse := httptest.NewRecorder()
	handler.ServeHTTP(deleteResponse, deleteRequest)
	require.Equal(t, http.StatusNoContent, deleteResponse.Code, deleteResponse.Body.String())

	var auditCount int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE operation IN ('import.rule.create', 'import.rule.update', 'import.rule.delete')`).Scan(&auditCount))
	assert.Equal(t, 4, auditCount)
}

// TestImportRules_ArchivedTagSurvivesRuleEdits is the #650 bug class on import
// rules: a rule keeps the tags it already names after one is archived, so it
// can still be renamed or disabled, while adding an archived tag is refused.
// Import application already skips a rule with an archived target.
func TestImportRules_ArchivedTagSurvivesRuleEdits(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	retired := createTagForSession(t, handler, sessionCookie, csrfToken, `{"name":"Retired","kind":"project"}`)
	active := createTagForSession(t, handler, sessionCookie, csrfToken, `{"name":"Active","kind":"flag"}`)
	tagged := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Tagged","priority":10,"match_field":"payee","contains_text":"shop","tag_ids":[`+strconvFormatInt(retired.ID)+`]}`)
	untagged := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Untagged","priority":20,"match_field":"payee","contains_text":"cafe","tag_ids":[`+strconvFormatInt(active.ID)+`]}`)
	mutateTag(t, handler, sessionCookie, csrfToken, http.MethodPost, "/api/v1/tags/"+strconvFormatInt(retired.ID)+"/archive", http.StatusOK)

	patch := func(ruleID int64, body string, wantStatus int) importRuleResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/import-rules/"+strconvFormatInt(ruleID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(csrfTokenHeader, csrfToken)
		setSameOrigin(req)
		req.AddCookie(sessionCookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, wantStatus, res.Code, res.Body.String())
		var rule importRuleResponse
		if wantStatus == http.StatusOK {
			require.NoError(t, json.NewDecoder(res.Body).Decode(&rule))
		}
		return rule
	}

	renamed := patch(tagged.ID, `{"name":"Tagged disabled","enabled":false}`, http.StatusOK)
	assert.Equal(t, []int64{retired.ID}, renamed.TagIDs)
	assert.False(t, renamed.Enabled)

	widened := patch(tagged.ID, `{"tag_ids":[`+strconvFormatInt(retired.ID)+`,`+strconvFormatInt(active.ID)+`]}`, http.StatusOK)
	assert.ElementsMatch(t, []int64{retired.ID, active.ID}, widened.TagIDs)

	removed := patch(tagged.ID, `{"tag_ids":[`+strconvFormatInt(active.ID)+`]}`, http.StatusOK)
	assert.Equal(t, []int64{active.ID}, removed.TagIDs)

	patch(tagged.ID, `{"tag_ids":[`+strconvFormatInt(retired.ID)+`]}`, http.StatusBadRequest)
	patch(untagged.ID, `{"tag_ids":[`+strconvFormatInt(active.ID)+`,`+strconvFormatInt(retired.ID)+`]}`, http.StatusBadRequest)
}

// TestImportRules_ArchivedCategorySurvivesRuleEdits is the category half of
// the #650 bug class (#72, validate-and-ship item 87): a rule keeps the
// category it already names after it is archived, so it can be renamed,
// disabled or repaired, while a fresh assignment of an archived category is
// still refused and the rule is not applied until the category is gone.
func TestImportRules_ArchivedCategorySurvivesRuleEdits(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, groceries := bootstrapImportAPITest(t, handler)
	retiredCategory := createCategoryForSession(t, handler, sessionCookie, csrfToken, `{"name":"Retired category","category_type":"expense"}`)
	payee := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Rule payee"}`)
	id := strconvFormatInt
	rule := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Retired","priority":10,"match_field":"payee","contains_text":"shop","category_id":`+id(retiredCategory.ID)+`,"payee_id":`+id(payee.ID)+`}`)
	other := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Other","priority":20,"match_field":"payee","contains_text":"cafe","category_id":`+id(groceries.ID)+`}`)
	mutateCategory(t, handler, sessionCookie, csrfToken, http.MethodPost, "/api/v1/categories/"+id(retiredCategory.ID)+"/disable", `{}`, http.StatusOK)

	patch := func(ruleID int64, body string, wantStatus int) importRuleResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/import-rules/"+id(ruleID), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(csrfTokenHeader, csrfToken)
		setSameOrigin(req)
		req.AddCookie(sessionCookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, wantStatus, res.Code, res.Body.String())
		var patched importRuleResponse
		if wantStatus == http.StatusOK {
			require.NoError(t, json.NewDecoder(res.Body).Decode(&patched))
		}
		return patched
	}
	appliedRule := func(payee string) *int64 {
		t.Helper()
		started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("08/28/26", "-4.00", payee), http.StatusCreated)
		require.Len(t, started.Rows, 1)
		var resolution app.ImportRowResolution
		require.NoError(t, json.Unmarshal([]byte(started.Rows[0].ResolutionJSON), &resolution))
		return resolution.AppliedRuleID
	}

	// Renaming, disabling and reprioritising keep both targets.
	edited := patch(rule.ID, `{"name":"Retired, renamed","enabled":false,"priority":5}`, http.StatusOK)
	require.NotNil(t, edited.CategoryID)
	require.NotNil(t, edited.PayeeID)
	assert.Equal(t, retiredCategory.ID, *edited.CategoryID)
	assert.Equal(t, payee.ID, *edited.PayeeID)
	assert.False(t, edited.Enabled)
	edited = patch(rule.ID, `{"enabled":true}`, http.StatusOK)
	assert.True(t, edited.Enabled)
	assert.Nil(t, appliedRule("Shop one"), "an enabled rule with a retired category is skipped")

	// Restating the kept targets is a keep, not a fresh assignment.
	patch(rule.ID, `{"category_id":`+id(retiredCategory.ID)+`,"payee_id":`+id(payee.ID)+`}`, http.StatusOK)

	// A fresh assignment of the archived category is refused with the existing error; so is a payee the book does not have.
	assert.Contains(t, string(patchBody(t, handler, sessionCookie, csrfToken, other.ID, `{"category_id":`+id(retiredCategory.ID)+`}`)), "import rule category is invalid")
	assert.Contains(t, string(patchBody(t, handler, sessionCookie, csrfToken, other.ID, `{"payee_id":999999}`)), "import rule payee is invalid")

	// Clearing the category keeps the payee, and the rule applies again.
	cleared := patch(rule.ID, `{"clear_category":true}`, http.StatusOK)
	assert.Nil(t, cleared.CategoryID)
	assert.Equal(t, &payee.ID, cleared.PayeeID)
	applied := appliedRule("Shop two")
	require.NotNil(t, applied)
	assert.Equal(t, rule.ID, *applied)

	// Once cleared, the archived category is fresh again and refused.
	patch(rule.ID, `{"category_id":`+id(retiredCategory.ID)+`}`, http.StatusBadRequest)
}

// TestImportRules_FormerlyArchivedPayeeAppliesAfterUpgrade: a rule on an
// archived payee used to be skipped, and the next matching rule applied
// silently. After 0022 drops the archive
// (https://github.com/Rekenraam/rekenraam/issues/185) the first rule wins and
// its row commits with that payee.
func TestImportRules_FormerlyArchivedPayeeAppliesAfterUpgrade(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	handler, database := newSetupTestHandler(t)
	f := newPayeeRuleFixture(t, handler)

	provider, err := goose.NewProvider(goose.DialectSQLite3, database, migrations.FS)
	require.NoError(t, err)
	_, err = provider.DownTo(ctx, 21)
	require.NoError(t, err)
	archived, err := database.ExecContext(ctx, `
		INSERT INTO payee_versions (payee_id, version_seq, effective_from, recorded_at, changed_by_user_id, change_reason, name, normalized_name, metadata_json, status)
		SELECT payee_id, version_seq + 1, effective_from, recorded_at, changed_by_user_id, 'archive', name, normalized_name, metadata_json, 'archived'
		FROM payee_versions WHERE payee_id = ?`, f.payee.ID)
	require.NoError(t, err)
	changed, err := archived.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1, changed)
	require.NoError(t, db.Migrate(ctx, database))

	f.assertRuleWinsAndCommits(t, f.first, f.payee.ID)
}

// TestImportRules_SkipPayeeNotYetInEffect: Kiritimati's day is always one
// ahead of Honolulu's, so after the move the payee's first version starts
// tomorrow and commit would refuse it. The rule must be skipped, and refused as
// a fresh assignment, on the same day commit uses. The clock is frozen just
// before both zones change day, so no step can see the next one (PR 215 review).
func TestImportRules_SkipPayeeNotYetInEffect(t *testing.T) {
	t.Parallel()

	instance := fixedReferenceDateInstance(t, testdb.UTCDayInstant(testdb.RealUTCToday(), 0, "09:59:59.999"))
	handler, database := instance.handler, instance.database
	setZone := func(zone string) {
		_, err := database.ExecContext(context.Background(), `UPDATE user_preferences SET time_zone = ? WHERE user_id = 1`, zone)
		require.NoError(t, err)
	}
	f := payeeRuleFixture{handler: handler}
	f.cookie, f.csrf, f.commodityID = setupAccountAPITest(t, handler)
	// Everything the commit needs starts on Honolulu's day; only the first
	// payee starts on Kiritimati's.
	setZone("Pacific/Honolulu")
	f.checking, f.groceries = createImportTargets(t, handler, f.cookie, f.csrf, f.commodityID)
	f.addSecond(t)
	setZone("Pacific/Kiritimati")
	f.addFirst(t)
	assert.True(t, listImportRulesByID(t, handler, f.cookie)[f.first.ID].Applicable, "in effect today")

	setZone("Pacific/Honolulu")
	rule := listImportRulesByID(t, handler, f.cookie)[f.first.ID]
	assert.False(t, rule.Applicable)
	assert.Empty(t, rule.PayeeName)
	patchImportRuleStatus(t, handler, f.cookie, f.csrf, f.first.ID, `{"name":"Renamed"}`, http.StatusOK)
	patchImportRuleStatus(t, handler, f.cookie, f.csrf, f.second.ID, `{"payee_id":`+strconvFormatInt(f.payee.ID)+`}`, http.StatusBadRequest)
	f.assertRuleWinsAndCommits(t, f.second, f.other.ID)
}

// payeeRuleFixture is two rules matching the same text, the first on payee and
// the second on other.
type payeeRuleFixture struct {
	handler       http.Handler
	cookie        *http.Cookie
	csrf          string
	commodityID   int64
	checking      accountResponse
	groceries     categoryResponse
	payee, other  payeeResponse
	first, second importRuleResponse
}

func newPayeeRuleFixture(t *testing.T, handler http.Handler) payeeRuleFixture {
	t.Helper()
	f := payeeRuleFixture{handler: handler}
	f.cookie, f.csrf, f.commodityID, f.checking, f.groceries = bootstrapImportAPITest(t, handler)
	f.addFirst(t)
	f.addSecond(t)
	return f
}

// addFirst and addSecond each create a payee, in effect from the owner's
// today, and its rule.
func (f *payeeRuleFixture) addFirst(t *testing.T) {
	t.Helper()
	f.payee = createPayeeForSession(t, f.handler, f.cookie, f.csrf, `{"name":"Corner shop"}`)
	f.first = createImportRuleForSession(t, f.handler, f.cookie, f.csrf, `{"name":"First","priority":10,"match_field":"payee","contains_text":"shop","payee_id":`+strconvFormatInt(f.payee.ID)+`}`)
}

func (f *payeeRuleFixture) addSecond(t *testing.T) {
	t.Helper()
	f.other = createPayeeForSession(t, f.handler, f.cookie, f.csrf, `{"name":"Other shop"}`)
	f.second = createImportRuleForSession(t, f.handler, f.cookie, f.csrf, `{"name":"Second","priority":20,"match_field":"payee","contains_text":"shop","payee_id":`+strconvFormatInt(f.other.ID)+`}`)
}

func (f payeeRuleFixture) assertRuleWinsAndCommits(t *testing.T, rule importRuleResponse, payeeID int64) {
	t.Helper()
	started := startQIFImportForSession(t, f.handler, f.cookie, f.csrf, "bank.qif", qifRow("08/28/26", "-4.00", "THE SHOP 123"), http.StatusCreated)
	require.Len(t, started.Rows, 1)
	var resolution app.ImportRowResolution
	require.NoError(t, json.Unmarshal([]byte(started.Rows[0].ResolutionJSON), &resolution))
	require.NotNil(t, resolution.AppliedRuleID)
	assert.Equal(t, rule.ID, *resolution.AppliedRuleID)
	assert.Equal(t, &payeeID, resolution.PayeeID)

	resolution.AccountID, resolution.CommodityID, resolution.CategoryID = f.checking.ID, f.commodityID, &f.groceries.ID
	resolved, err := json.Marshal(resolution)
	require.NoError(t, err)
	patch, err := json.Marshal(patchImportBatchRequest{RowResolutions: []rowResolutionPatchRequest{{RowID: started.Rows[0].ID, ResolutionJSON: string(resolved)}}})
	require.NoError(t, err)
	patchImportBatchForSession(t, f.handler, f.cookie, f.csrf, started.Batch.ID, string(patch), http.StatusNoContent)
	commit := commitImportBatchForSession(t, f.handler, f.cookie, f.csrf, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, 1, commit.CommittedCount)
	assert.Len(t, listTransactionsForSession(t, f.handler, f.cookie, "?payee_id="+strconvFormatInt(payeeID)).Transactions, 1)
}

// TestImportRules_ConcurrentEditCannotReattachAClearedTarget pauses a rename
// after it has validated the rule it read, clears the rule's payee
// meanwhile, then lets the rename finish. The rename must not write back the
// payee it read: the stored-rule read, the target check and the write are one
// transaction (PR 116 review).
func TestImportRules_ConcurrentEditCannotReattachAClearedTarget(t *testing.T) {
	t.Parallel()

	database, databaseURL := testdb.Open(t)
	instance := newTestInstanceOnDatabase(t, database, databaseURL, HandlerOptions{})
	handler := instance.handler
	sessionCookie, csrfToken, _, _, groceries := bootstrapImportAPITest(t, handler)
	payee := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Closed shop"}`)
	rule := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Shop","match_field":"payee","contains_text":"shop","category_id":`+strconvFormatInt(groceries.ID)+`,"payee_id":`+strconvFormatInt(payee.ID)+`}`)

	paused := make(chan struct{})
	release := make(chan struct{})
	// Only the first update to reach the stage is held.
	var held atomic.Bool
	instance.services.Import.SetRuleUpdateStageForTest(func(stage string) {
		if stage != "validated" || !held.CompareAndSwap(false, true) {
			return
		}
		close(paused)
		<-release
	})
	renamed := make(chan struct{})
	go func() {
		defer close(renamed)
		patchImportRuleStatus(t, handler, sessionCookie, csrfToken, rule.ID, `{"name":"Shop renamed"}`, http.StatusOK)
	}()
	<-paused
	cleared := make(chan struct{})
	go func() {
		defer close(cleared)
		patchImportRuleStatus(t, handler, sessionCookie, csrfToken, rule.ID, `{"clear_payee":true}`, http.StatusOK)
	}()
	// A clear that is not held back by the paused rename finishes first.
	select {
	case <-cleared:
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-renamed
	<-cleared

	req := httptest.NewRequest(http.MethodGet, "/api/v1/import-rules", nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var list listImportRulesResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&list))
	require.Len(t, list.Rules, 1)
	assert.Equal(t, "Shop renamed", list.Rules[0].Name)
	assert.Nil(t, list.Rules[0].PayeeID, "the rename wrote back the archived payee another update had cleared")
	require.NotNil(t, list.Rules[0].CategoryID)
	assert.Equal(t, groceries.ID, *list.Rules[0].CategoryID)
}

// TestImportRules_StaleEditIsRefusedAndWritesNothing starts two edits from the
// same read of a rule
// (https://github.com/Rekenraam/rekenraam/issues/117). The second restated
// every field of its older copy and silently put the first one's back.
func TestImportRules_StaleEditIsRefusedAndWritesNothing(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, groceries := bootstrapImportAPITest(t, handler)
	payee := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Corner shop"}`)
	read := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Shop","match_field":"payee","contains_text":"shop","category_id":`+strconvFormatInt(groceries.ID)+`}`)
	audits := func() (count int) {
		require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE operation = 'import.rule.update'`).Scan(&count))
		return count
	}
	edit := func(expected, fields string) string {
		return `{"expected_updated_at":"` + expected + `",` + fields + `}`
	}

	first := patchImportRuleForSession(t, handler, sessionCookie, csrfToken, read.ID, edit(read.UpdatedAt, `"payee_id":`+strconvFormatInt(payee.ID)))
	assert.NotEqual(t, read.UpdatedAt, first.UpdatedAt, "an update within the same second must change the version")
	require.Equal(t, 1, audits())

	body := patchImportRuleStatus(t, handler, sessionCookie, csrfToken, read.ID, edit(read.UpdatedAt, `"name":"Renamed","clear_payee":true`), http.StatusConflict)
	assert.Contains(t, body, `"code":"CONFLICT"`)
	assert.Equal(t, first, listImportRulesByID(t, handler, sessionCookie)[read.ID], "the refused edit changed the rule")
	assert.Equal(t, 1, audits(), "the refused edit was audited")

	// From the current read the same edit is accepted, and an update that
	// names no version is not checked.
	second := patchImportRuleForSession(t, handler, sessionCookie, csrfToken, read.ID, edit(first.UpdatedAt, `"name":"Renamed"`))
	assert.Equal(t, first.PayeeID, second.PayeeID)
	third := patchImportRuleForSession(t, handler, sessionCookie, csrfToken, read.ID, `{"enabled":false}`)
	assert.Equal(t, "Renamed", third.Name)
	assert.NotEqual(t, second.UpdatedAt, third.UpdatedAt)
}

// TestImportRules_StaleEditCannotReachARuleThatReusedTheID deletes the newest
// rule and creates another, which SQLite gives the same ID. An editor still
// open on the deleted rule must not overwrite it.
func TestImportRules_StaleEditCannotReachARuleThatReusedTheID(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, groceries := bootstrapImportAPITest(t, handler)
	create := func(name string) importRuleResponse {
		return createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"`+name+`","match_field":"payee","contains_text":"shop","category_id":`+strconvFormatInt(groceries.ID)+`}`)
	}
	deleted := create("Deleted")
	request := httptest.NewRequest(http.MethodDelete, "/api/v1/import-rules/"+strconvFormatInt(deleted.ID), nil)
	request.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(request)
	request.AddCookie(sessionCookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	reused := create("Another rule")
	require.Equal(t, deleted.ID, reused.ID)
	assert.NotEqual(t, deleted.CreatedAt, reused.CreatedAt, "the editor tells the two rules apart by created_at")

	patchImportRuleStatus(t, handler, sessionCookie, csrfToken, reused.ID, `{"expected_updated_at":"`+deleted.UpdatedAt+`","name":"Deleted, renamed"}`, http.StatusConflict)
	assert.Equal(t, "Another rule", listImportRulesByID(t, handler, sessionCookie)[reused.ID].Name)
}

func patchImportRuleStatus(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, ruleID int64, body string, wantStatus int) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/import-rules/"+strconvFormatInt(ruleID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	assert.Equal(t, wantStatus, res.Code, res.Body.String())
	return res.Body.String()
}

func patchBody(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, ruleID int64, body string) []byte {
	t.Helper()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/import-rules/"+strconvFormatInt(ruleID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
	return res.Body.Bytes()
}

// --- Malformed / missing input ---

func TestStartImport_UnrecognizedFormatRejectedNoBatchPersisted(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)

	res := startMultipartImportForSession(t, handler, sessionCookie, csrfToken, true, "notes.txt", []byte("this is not a QIF file at all"), http.StatusBadRequest)
	var body errorResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	assert.Equal(t, "VALIDATION_FAILED", body.Error.Code)

	batches := listImportBatchesForSession(t, handler, sessionCookie, "", http.StatusOK)
	assert.Empty(t, batches.Batches)
}

func TestStartImport_MissingFileFieldRejected(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)

	startMultipartImportForSession(t, handler, sessionCookie, csrfToken, false, "", nil, http.StatusBadRequest)
}

func TestStartImport_QIFExplicitTextEncodingIsAppliedAndReported(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("text_encoding", "windows-1251"))
	part, err := writer.CreateFormFile("file", "money.qif")
	require.NoError(t, err)
	_, err = part.Write([]byte("!Type:CCard\nD24 4'21\nT-42.49\nP\xca\xe0\xf4\xe5\n^\n"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusCreated, res.Code, res.Body.String())

	var started startImportResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&started))
	require.Len(t, started.Rows, 1)
	assert.Contains(t, started.Rows[0].NormalizedJSON, `"payee_hint":"Кафе"`)
	assert.Equal(t, "windows-1251", started.Meta.TextEncoding)
	assert.Equal(t, "selected", started.Meta.EncodingSource)
	assert.Equal(t, 100, started.Meta.EncodingConfidence)
}

func TestAnalyzeCSVImport_ReturnsDecodedCanonicalHeaders(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("text_encoding", "windows-1251"))
	part, err := writer.CreateFormFile("file", "statement.csv")
	require.NoError(t, err)
	_, err = part.Write([]byte("\xc4\xe0\xf2\xe0;\xce\xef\xe8\xf1\xe0\xed\xe8\xe5;\xd1\xf3\xec\xec\xe0\n24.04.2021;\xca\xe0\xf4\xe5;-42,49\n"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports/analyze", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())

	var analyzed struct {
		Headers            []string `json:"headers"`
		Delimiter          string   `json:"delimiter"`
		TextEncoding       string   `json:"text_encoding"`
		EncodingSource     string   `json:"encoding_source"`
		EncodingConfidence int      `json:"encoding_confidence"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&analyzed))
	assert.Equal(t, []string{"Дата", "Описание", "Сумма"}, analyzed.Headers)
	assert.Equal(t, "semicolon", analyzed.Delimiter)
	assert.Equal(t, "windows-1251", analyzed.TextEncoding)
	assert.Equal(t, "selected", analyzed.EncodingSource)
	assert.Equal(t, 100, analyzed.EncodingConfidence)
}

func TestCSVProfileCreateListAndUploadAcceptance(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)

	createBody := `{"name":"EU bank","adapter_kind":"csv","config":"{\"delimiter\":\"semicolon\",\"date_column\":\"Datum\",\"payee_column\":\"Omschrijving\",\"amount_column\":\"Bedrag\",\"date_layout\":\"DMY\",\"decimal_separator\":\",\"}"}`
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/import-profiles", strings.NewReader(createBody))
	createReq.Header.Set("Content-Type", "application/json")
	createReq.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(createReq)
	createReq.AddCookie(sessionCookie)
	createRes := httptest.NewRecorder()
	handler.ServeHTTP(createRes, createReq)
	require.Equal(t, http.StatusCreated, createRes.Code, createRes.Body.String())
	var profile importProfileResponse
	require.NoError(t, json.NewDecoder(createRes.Body).Decode(&profile))
	assert.Equal(t, "EU bank", profile.Name)

	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/import-profiles", nil)
	listReq.AddCookie(sessionCookie)
	listRes := httptest.NewRecorder()
	handler.ServeHTTP(listRes, listReq)
	require.Equal(t, http.StatusOK, listRes.Code, listRes.Body.String())
	var listed listImportProfilesResponse
	require.NoError(t, json.NewDecoder(listRes.Body).Decode(&listed))
	require.Len(t, listed.Profiles, 1)

	updateBody := `{"name":"EU bank updated"}`
	updateReq := httptest.NewRequest(http.MethodPatch, "/api/v1/import-profiles/"+strconv.FormatInt(profile.ID, 10), strings.NewReader(updateBody))
	updateReq.Header.Set("Content-Type", "application/json")
	updateReq.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(updateReq)
	updateReq.AddCookie(sessionCookie)
	updateRes := httptest.NewRecorder()
	handler.ServeHTTP(updateRes, updateReq)
	require.Equal(t, http.StatusOK, updateRes.Code, updateRes.Body.String())
	var updated importProfileResponse
	require.NoError(t, json.NewDecoder(updateRes.Body).Decode(&updated))
	assert.Equal(t, "EU bank updated", updated.Name)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("profile_id", strconv.FormatInt(profile.ID, 10)))
	part, err := writer.CreateFormFile("file", "statement.csv")
	require.NoError(t, err)
	_, err = part.Write([]byte("Datum;Omschrijving;Bedrag\n28/08/2026;Bakker;-12,34\n"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/imports", &body)
	uploadReq.Header.Set("Content-Type", writer.FormDataContentType())
	uploadReq.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(uploadReq)
	uploadReq.AddCookie(sessionCookie)
	uploadRes := httptest.NewRecorder()
	handler.ServeHTTP(uploadRes, uploadReq)
	require.Equal(t, http.StatusCreated, uploadRes.Code, uploadRes.Body.String())
	var started startImportResponse
	require.NoError(t, json.NewDecoder(uploadRes.Body).Decode(&started))
	assert.Equal(t, "csv", started.Batch.SourceKind)
	assert.Equal(t, profile.ID, *started.Batch.ProfileID)
	require.Len(t, started.Rows, 1)
	assert.Contains(t, started.Rows[0].NormalizedJSON, `"amount":"-12.34"`)

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/v1/import-profiles/"+strconv.FormatInt(profile.ID, 10), nil)
	deleteReq.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(deleteReq)
	deleteReq.AddCookie(sessionCookie)
	deleteRes := httptest.NewRecorder()
	handler.ServeHTTP(deleteRes, deleteReq)
	require.Equal(t, http.StatusNoContent, deleteRes.Code, deleteRes.Body.String())

	batchReq := httptest.NewRequest(http.MethodGet, "/api/v1/imports/"+strconv.FormatInt(started.Batch.ID, 10), nil)
	batchReq.AddCookie(sessionCookie)
	batchRes := httptest.NewRecorder()
	handler.ServeHTTP(batchRes, batchReq)
	require.Equal(t, http.StatusOK, batchRes.Code, batchRes.Body.String())
	var historical getImportBatchResponse
	require.NoError(t, json.NewDecoder(batchRes.Body).Decode(&historical))
	assert.Nil(t, historical.Batch.ProfileID)
	require.Len(t, historical.Rows, 1)
}

// --- Not found ---

func TestImportBatchEndpoints_UnknownBatchReturnsNotFound(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	const missingBatchID = 999999

	getImportBatchForSession(t, handler, sessionCookie, missingBatchID, "", http.StatusNotFound)
	previewCommitImportBatchForSession(t, handler, sessionCookie, missingBatchID, http.StatusNotFound)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, missingBatchID, `{"row_resolutions":[]}`, http.StatusNotFound)
	commitImportBatchForSession(t, handler, sessionCookie, csrfToken, missingBatchID, "", http.StatusNotFound)
	discardImportBatchForSession(t, handler, sessionCookie, csrfToken, missingBatchID, http.StatusNotFound)
}

// --- Authentication / CSRF ---

func TestImportBatchEndpoints_RequireAuthentication(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{"list", http.MethodGet, "/api/v1/imports"},
		{"analyze", http.MethodPost, "/api/v1/imports/analyze"},
		{"get", http.MethodGet, "/api/v1/imports/1"},
		{"patch", http.MethodPatch, "/api/v1/imports/1"},
		{"preview-commit", http.MethodPost, "/api/v1/imports/1/preview-commit"},
		{"commit", http.MethodPost, "/api/v1/imports/1/commit"},
		{"correct-buy", http.MethodPost, "/api/v1/imports/1/rows/1/correct-buy"},
		{"correct-buy-impact", http.MethodPost, "/api/v1/imports/1/rows/1/correct-buy/reconciliation-impact"},
		{"split-candidates", http.MethodGet, "/api/v1/imports/1/rows/1/split-candidates"},
		{"link-split", http.MethodPost, "/api/v1/imports/1/rows/1/link-split"},
		{"short-candidates", http.MethodGet, "/api/v1/imports/1/rows/1/short-candidates"},
		{"link-short", http.MethodPost, "/api/v1/imports/1/rows/1/link-short"},
		{"discard", http.MethodPost, "/api/v1/imports/1/discard"},
		{"statement-links", http.MethodGet, "/api/v1/transactions/1/statement-links"},
		{"link-candidates", http.MethodGet, "/api/v1/import-identities/1/link-candidates"},
		{"unlink", http.MethodPost, "/api/v1/import-identities/1/unlink"},
		{"reassign", http.MethodPost, "/api/v1/import-identities/1/reassign"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			assert.Equal(t, http.StatusUnauthorized, res.Code, tc.name)
		})
	}
}

func TestImportBatchMutations_RequireCSRFToken(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"patch", http.MethodPatch, "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10), resolutionPatchBody(t, checking.ID, commodityID, groceries.ID, started.Rows[0].ID)},
		{"commit", http.MethodPost, "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/commit", "{}"},
		{"correct-buy", http.MethodPost, "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10) + "/correct-buy", `{"reason":"provider correction"}`},
		{"link-split", http.MethodPost, "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10) + "/link-split", `{"operation_id":1}`},
		{"link-short", http.MethodPost, "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10) + "/link-short", `{"operation_id":1}`},
		{"discard", http.MethodPost, "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/discard", ""},
		{"analyze", http.MethodPost, "/api/v1/imports/analyze", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var reqBody *strings.Reader
			if tc.body != "" {
				reqBody = strings.NewReader(tc.body)
			} else {
				reqBody = strings.NewReader("")
			}
			req := httptest.NewRequest(tc.method, tc.path, reqBody)
			req.Header.Set("Content-Type", "application/json")
			setSameOrigin(req)
			req.AddCookie(sessionCookie)
			// Deliberately omit the CSRF token header.
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			assert.Equal(t, http.StatusForbidden, res.Code, tc.name)

			var body errorResponse
			require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
			assert.Equal(t, "CSRF_INVALID", body.Error.Code, tc.name)
		})
	}
}

func TestStartImport_RequiresCSRFToken(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, _, _, _, _ := bootstrapImportAPITest(t, handler)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "bank.qif")
	require.NoError(t, err)
	_, err = part.Write([]byte(qifRow("06/01/26", "-10.00", "Coffee")))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)
	assert.Equal(t, http.StatusForbidden, res.Code)
}

// --- State-transition guards ---

func TestCommitImportBatch_AlreadyCommittedReturnsConflict(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	patchBody := resolutionPatchBody(t, checking.ID, commodityID, groceries.ID, started.Rows[0].ID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusNoContent)
	commit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)
	require.Equal(t, "committed", commit.Status)

	res := &httptest.ResponseRecorder{}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/imports/"+strconv.FormatInt(started.Batch.ID, 10)+"/commit", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusConflict, res.Code)

	var body errorResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	assert.Equal(t, "CONFLICT", body.Error.Code)
}

func TestDiscardImportBatch_AfterCommitRejected(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	patchBody := resolutionPatchBody(t, checking.ID, commodityID, groceries.ID, started.Rows[0].ID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusNoContent)
	commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)

	discardImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, http.StatusConflict)
}

func TestDiscardImportBatch_MidReviewLeavesLedgerUntouchedAndBlocksFurtherMutation(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)

	discardImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, http.StatusNoContent)

	got := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "discarded", got.Batch.Status)
	require.Len(t, got.Rows, 1)
	assert.Equal(t, "pending", got.Rows[0].CommitStatus)

	commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusConflict)
	discardImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, http.StatusConflict)

	list := listTransactionsForSession(t, handler, sessionCookie, "?q=Coffee")
	assert.Empty(t, list.Transactions)
}

func TestPatchImportBatch_OnCommittedBatchRejected(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	patchBody := resolutionPatchBody(t, checking.ID, commodityID, groceries.ID, started.Rows[0].ID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusNoContent)
	commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)

	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusConflict)
}

// --- Commit-time resolution failures ---

func TestCommitImportBatch_UnresolvedRowFailsWithMissingAccountResolution(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)

	commit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "failed", commit.Status)
	assert.Equal(t, 0, commit.CommittedCount)
	assert.Equal(t, 1, commit.FailedCount)

	got := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	require.Len(t, got.Rows, 1)
	assert.Equal(t, "failed", got.Rows[0].CommitStatus)
	assert.Contains(t, got.Rows[0].CommitError, "missing account resolution")
}

func TestPatchImportBatch_InvalidResolutionJSONRejectedAsValidationError(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)

	patchBody := `{"row_resolutions":[{"row_id":` + strconv.FormatInt(started.Rows[0].ID, 10) + `,"resolution":"{not-valid-json"}]}`
	res := patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusBadRequest)

	var body errorResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	assert.Equal(t, "VALIDATION_FAILED", body.Error.Code)

	// The rejected patch must not have partially written the row.
	got := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	require.Len(t, got.Rows, 1)
	assert.Equal(t, "{}", got.Rows[0].ResolutionJSON)
}

func TestPatchImportBatch_InvalidDedupeStatusRejectedAsValidationError(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)

	patchBody := `{"row_resolutions":[{"row_id":` + strconv.FormatInt(started.Rows[0].ID, 10) + `,"dedupe_status":"bogus"}]}`
	res := patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusBadRequest)

	var body errorResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	assert.Equal(t, "VALIDATION_FAILED", body.Error.Code)
}

// #243: omitted fields keep their HTTP defaults now that the service owns
// them, and a row outside the batch is a 400 that applies nothing.
func TestPatchImportBatch_OmittedFieldsDefaultAndUnknownRowAppliesNothing(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	rowID := strconv.FormatInt(started.Rows[0].ID, 10)

	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID,
		`{"row_resolutions":[{"row_id":`+rowID+`,"resolution":"{\"account_id\":1}"}]}`, http.StatusNoContent)
	got := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	require.Len(t, got.Rows, 1)
	assert.Equal(t, "new", got.Rows[0].DedupeStatus)
	assert.JSONEq(t, `{"account_id":1}`, got.Rows[0].ResolutionJSON)

	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID,
		`{"row_resolutions":[{"row_id":`+rowID+`,"dedupe_status":"excluded"}]}`, http.StatusNoContent)
	got = getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "excluded", got.Rows[0].DedupeStatus)
	assert.Equal(t, "{}", got.Rows[0].ResolutionJSON)

	res := patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID,
		`{"row_resolutions":[{"row_id":`+rowID+`},{"row_id":999999}]}`, http.StatusBadRequest)
	var body errorResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	assert.Equal(t, "VALIDATION_FAILED", body.Error.Code)
	got = getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "excluded", got.Rows[0].DedupeStatus, "the rejected patch must not apply its first row")
}

func TestCommitImportBatch_UnknownAccountResolutionFailsRow(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, _, groceries := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)

	const unknownAccountID = 999999
	patchBody := resolutionPatchBody(t, unknownAccountID, commodityID, groceries.ID, started.Rows[0].ID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusNoContent)

	commit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "failed", commit.Status)
	assert.Equal(t, 1, commit.FailedCount)

	got := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "", http.StatusOK)
	require.Len(t, got.Rows, 1)
	assert.Equal(t, "failed", got.Rows[0].CommitStatus)
	assert.Contains(t, got.Rows[0].CommitError, "posting account is invalid")
}

// --- Dedupe across batches ---

func TestStartImport_ReimportingSameFileFlagsDuplicatesAndSkipsOnCommit(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)
	qif := qifRow("06/01/26", "-10.00", "Coffee")

	first := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qif, http.StatusCreated)
	patchBody := resolutionPatchBody(t, checking.ID, commodityID, groceries.ID, first.Rows[0].ID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, first.Batch.ID, patchBody, http.StatusNoContent)
	firstCommit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, first.Batch.ID, "", http.StatusOK)
	require.Equal(t, 1, firstCommit.CommittedCount)

	second := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qif, http.StatusCreated)
	require.Len(t, second.Rows, 1)
	assert.Equal(t, "duplicate", second.Rows[0].DedupeStatus)

	secondCommit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, second.Batch.ID, "", http.StatusOK)
	assert.Equal(t, "committed", secondCommit.Status)
	assert.Equal(t, 0, secondCommit.CommittedCount)
	assert.Equal(t, 1, secondCommit.SkippedCount)

	list := listTransactionsForSession(t, handler, sessionCookie, "?q=Coffee")
	assert.Len(t, list.Transactions, 1, "duplicate import must not create a second ledger transaction")
}

// --- Pagination ---

func TestGetImportBatchRows_PaginatesWithCursor(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	qif := qifRow("06/01/26", "-1.00", "Row One") + qifRow("06/02/26", "-2.00", "Row Two") + qifRow("06/03/26", "-3.00", "Row Three")
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qif, http.StatusCreated)

	page1 := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "?limit=2", http.StatusOK)
	require.Len(t, page1.Rows, 2)
	require.NotNil(t, page1.NextCursor)

	page2 := getImportBatchForSession(t, handler, sessionCookie, started.Batch.ID, "?limit=2&cursor="+*page1.NextCursor, http.StatusOK)
	require.Len(t, page2.Rows, 1)
	assert.Nil(t, page2.NextCursor)

	seen := map[int64]bool{}
	for _, row := range append(page1.Rows, page2.Rows...) {
		seen[row.ID] = true
	}
	assert.Len(t, seen, 3, "pagination must not repeat or drop rows")
}

// TestCommitImportBatch_LinksRowsToExistingPayeesByName drives a real commit
// rather than asserting on a builder's output: the import path shares
// cleanTransactionSpec, so the T-50 name match applies to it, and this proves
// it survives all the way through CommitImportBatch.
//
// A bulk import cannot ask the user to confirm each unknown name, so an
// unrecognized payee stays unlinked and is left for review — the report shows
// it as unattributed rather than the importer inventing records in bulk.
func TestCommitImportBatch_LinksRowsToExistingPayeesByName(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, commodityID, checking, groceries := bootstrapImportAPITest(t, handler)

	// Deliberately different capitalisation from the imported rows.
	groceryStore := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Grocery Store"}`)

	qif := qifRow("06/01/26", "-42.50", "GROCERY STORE") + qifRow("06/05/26", "1500.00", "Employer Nobody Recorded")
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qif, http.StatusCreated)
	require.Len(t, started.Rows, 2)

	patchBody := resolutionPatchBody(t, checking.ID, commodityID, groceries.ID, started.Rows[0].ID, started.Rows[1].ID)
	patchImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, patchBody, http.StatusNoContent)

	commit := commitImportBatchForSession(t, handler, sessionCookie, csrfToken, started.Batch.ID, "", http.StatusOK)
	require.Equal(t, 2, commit.CommittedCount)

	linked := listTransactionsForSession(t, handler, sessionCookie, "?payee_id="+strconvFormatInt(groceryStore.ID))
	require.Len(t, linked.Transactions, 1)
	require.NotNil(t, linked.Transactions[0].PayeeID)
	assert.Equal(t, groceryStore.ID, *linked.Transactions[0].PayeeID)
	assert.Equal(t, "Grocery Store", linked.Transactions[0].PayeeName)

	unknown := listTransactionsForSession(t, handler, sessionCookie, "?q=Employer")
	require.Len(t, unknown.Transactions, 1)
	assert.Nil(t, unknown.Transactions[0].PayeeID)

	// No payee record was invented for the unrecognized name.
	payees := listPayeesForSession(t, handler, sessionCookie, "")
	for _, payee := range payees.Payees {
		assert.NotEqual(t, "Employer Nobody Recorded", payee.Name)
	}
}

func TestImportBuySourceCorrectionImpactIsReadOnlyAndRequiresEligibleSource(t *testing.T) {
	t.Parallel()
	handler, database := newImportConnectionsTestHandler(t, app.NoOpProber{})
	cookie, csrf, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, cookie, csrf, "source.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	var before int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&before))
	for _, test := range []struct {
		path   string
		body   string
		status int
	}{
		{"/api/v1/imports/999999/rows/1/correct-buy/reconciliation-impact", `{"reason":"provider revision"}`, http.StatusNotFound},
		{"/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10) + "/correct-buy/reconciliation-impact", `{"reason":"provider revision"}`, http.StatusConflict},
		{"/api/v1/imports/1/rows/1/correct-buy/reconciliation-impact", `{`, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		// Read-only POST previews follow the investment preview contract: no
		// CSRF token is needed, while the correction command still requires it.
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, test.status, res.Code, res.Body.String())
	}
	var after int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&after))
	require.Equal(t, before, after)
}

func TestImportSaleSourceCorrectionImpactIsReadOnlyAndRequiresEligibleSource(t *testing.T) {
	t.Parallel()
	handler, database := newImportConnectionsTestHandler(t, app.NoOpProber{})
	cookie, csrf, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, cookie, csrf, "source.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	var before int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&before))
	for _, test := range []struct {
		path   string
		body   string
		status int
	}{
		{"/api/v1/imports/999999/rows/1/correct-sale/reconciliation-impact", `{"reason":"provider revision"}`, http.StatusNotFound},
		{"/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10) + "/correct-sale/reconciliation-impact", `{"reason":"provider revision"}`, http.StatusConflict},
		{"/api/v1/imports/1/rows/1/correct-sale/reconciliation-impact", `{`, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		// Read-only POST previews follow the investment preview contract: no
		// CSRF token is needed, while the correction command still requires it.
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, test.status, res.Code, res.Body.String())
	}
	commandPath := "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10) + "/correct-sale"
	for _, token := range []string{"", csrf} {
		req := httptest.NewRequest(http.MethodPost, commandPath, strings.NewReader(`{"reason":"provider revision"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(csrfTokenHeader, token)
		setSameOrigin(req)
		req.AddCookie(cookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		want := http.StatusForbidden
		if token != "" {
			want = http.StatusConflict
		}
		require.Equal(t, want, res.Code, res.Body.String())
	}
	var after int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&after))
	require.Equal(t, before, after)
}

// A QIF bank row is not a Trading 212 split fill: candidates and linking
// refuse it with the stable code, and nothing is written.
func TestImportSplitLinkRefusesNonSplitRows(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	base := "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10)

	req := httptest.NewRequest(http.MethodGet, base+"/split-candidates", nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	assert.Equal(t, http.StatusConflict, res.Code)
	assert.Contains(t, res.Body.String(), "IMPORT_SPLIT_LINK_UNAVAILABLE")

	req = httptest.NewRequest(http.MethodPost, base+"/link-split", strings.NewReader(`{"operation_id":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	assert.Equal(t, http.StatusConflict, res.Code)
	assert.Contains(t, res.Body.String(), "IMPORT_SPLIT_LINK_UNAVAILABLE")
}

// #245: a QIF bank row is not a pending unsupported provider fill, so it can
// neither list nor link short operations; nothing is written.
func TestImportShortLinkRefusesNonProviderRows(t *testing.T) {
	t.Parallel()
	handler, database := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("06/01/26", "-10.00", "Coffee"), http.StatusCreated)
	base := "/api/v1/imports/" + strconv.FormatInt(started.Batch.ID, 10) + "/rows/" + strconv.FormatInt(started.Rows[0].ID, 10)
	var before int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&before))

	req := httptest.NewRequest(http.MethodGet, base+"/short-candidates", nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	assert.Equal(t, http.StatusConflict, res.Code)
	assert.Contains(t, res.Body.String(), "IMPORT_SHORT_LINK_UNAVAILABLE")

	req = httptest.NewRequest(http.MethodPost, base+"/link-short", strings.NewReader(`{"operation_id":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	assert.Equal(t, http.StatusConflict, res.Code)
	assert.Contains(t, res.Body.String(), "IMPORT_SHORT_LINK_UNAVAILABLE")
	var after int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&after))
	assert.Equal(t, before, after)
}

func TestImportShortLinkErrorsUseStableCodes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		code string
	}{
		{app.ErrImportShortLinkUnavailable, "IMPORT_SHORT_LINK_UNAVAILABLE"},
		{app.ErrImportShortLinkChanged, "IMPORT_SHORT_LINK_CHANGED"},
		{app.ImportShortLinkMismatchError{Fields: []string{"quantity", "date"}}, "IMPORT_SHORT_LINK_MISMATCH"},
	} {
		res := httptest.NewRecorder()
		writeImportShortLinkError(res, httptest.NewRequest(http.MethodPost, "/", nil), nil, "link import short", tc.err)
		assert.Equal(t, http.StatusConflict, res.Code, tc.code)
		var body errorResponse
		require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
		assert.Equal(t, tc.code, body.Error.Code)
	}
}

// #485 review: a statement row never linked has no link to inspect or
// correct; a transaction no row was linked to lists none.
func TestStatementLinkEndpoints_UnknownRowReturnsNotFound(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, _ := bootstrapImportAPITest(t, handler)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(sessionCookie)
		if method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", csrfToken)
			req.Header.Set("Origin", "http://example.com")
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	listed := request(http.MethodGet, "/api/v1/transactions/999999/statement-links", "")
	assert.Equal(t, http.StatusOK, listed.Code)
	assert.JSONEq(t, `{"links":[]}`, listed.Body.String())
	assert.Equal(t, http.StatusNotFound, request(http.MethodGet, "/api/v1/import-identities/999999/link-candidates", "").Code)
	unlink := request(http.MethodPost, "/api/v1/import-identities/999999/unlink", `{"expected_link_id":1,"expected_link_active":true,"reason":"wrong"}`)
	assert.Equal(t, http.StatusNotFound, unlink.Code, unlink.Body.String())
	missingReason := request(http.MethodPost, "/api/v1/import-identities/999999/reassign", `{"expected_link_id":1,"reason":""}`)
	assert.Equal(t, http.StatusBadRequest, missingReason.Code, missingReason.Body.String())
}

// --- Import rule repair (https://github.com/Rekenraam/rekenraam/issues/74) ---

func patchImportRuleForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken string, ruleID int64, body string) importRuleResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/import-rules/"+strconvFormatInt(ruleID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrfToken)
	setSameOrigin(req)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var rule importRuleResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&rule))
	return rule
}

func listImportRulesByID(t *testing.T, handler http.Handler, sessionCookie *http.Cookie) map[int64]importRuleResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/import-rules", nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var list listImportRulesResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&list))
	rules := make(map[int64]importRuleResponse, len(list.Rules))
	for _, rule := range list.Rules {
		assertRuleApplicabilityMatchesTargets(t, rule)
		rules[rule.ID] = rule
	}
	return rules
}

// assertRuleApplicabilityMatchesTargets: one response never reports an
// applicable rule beside a retired target, or the reverse (PR 118 review).
func assertRuleApplicabilityMatchesTargets(t *testing.T, rule importRuleResponse) {
	t.Helper()
	allActive := rule.CategoryState != "archived" && rule.CategoryState != "unavailable" && (rule.PayeeID == nil || rule.PayeeName != nil)
	for _, tag := range rule.Tags {
		allActive = allActive && tag.State == "active"
	}
	assert.Equalf(t, rule.Enabled && allActive, rule.Applicable, "rule %q: applicable disagrees with its targets", rule.Name)
	tagIDs := make([]int64, 0, len(rule.Tags))
	for _, tag := range rule.Tags {
		tagIDs = append(tagIDs, tag.ID)
	}
	assert.Equal(t, rule.TagIDs, tagIDs)
}

// stagedRuleID stages one QIF row with the given payee and returns the rule
// the import applied to it, or nil.
func stagedRuleID(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, csrfToken, payee string) *int64 {
	t.Helper()
	started := startQIFImportForSession(t, handler, sessionCookie, csrfToken, "bank.qif", qifRow("08/28/26", "-4.00", payee), http.StatusCreated)
	require.Len(t, started.Rows, 1)
	var resolution app.ImportRowResolution
	require.NoError(t, json.Unmarshal([]byte(started.Rows[0].ResolutionJSON), &resolution))
	return resolution.AppliedRuleID
}

// TestImportRules_ListNamesRetiredTargetsAndRepairMakesTheRuleApply covers
// the rules list for a rule with an archived category and tag: each target
// is named and stated by ID, the payee, which has no archive, is only named, the rule reports that imports skip it,
// and a staged row matches only once the last retired target is removed,
// replaced or restored.
func TestImportRules_ListNamesRetiredTargetsAndRepairMakesTheRuleApply(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _, _, groceries := bootstrapImportAPITest(t, handler)
	id := strconvFormatInt
	category := createCategoryForSession(t, handler, sessionCookie, csrfToken, `{"name":"Old hobby","category_type":"expense"}`)
	payee := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Closed shop"}`)
	tag := createTagForSession(t, handler, sessionCookie, csrfToken, `{"name":"Old project","kind":"project"}`)
	keptTag := createTagForSession(t, handler, sessionCookie, csrfToken, `{"name":"Kept","kind":"flag"}`)
	everything := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Everything","priority":10,"match_field":"payee","contains_text":"shop",
		"category_id":`+id(category.ID)+`,"payee_id":`+id(payee.ID)+`,"tag_ids":[`+id(tag.ID)+`,`+id(keptTag.ID)+`]}`)
	tagOnly := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Tag only","priority":20,"match_field":"payee","contains_text":"cafe","tag_ids":[`+id(tag.ID)+`]}`)
	disabled := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Disabled","priority":30,"enabled":false,"match_field":"payee","contains_text":"bar","category_id":`+id(groceries.ID)+`}`)

	listed := listImportRulesByID(t, handler, sessionCookie)
	assert.True(t, listed[everything.ID].Applicable)
	assert.Equal(t, "active", listed[everything.ID].CategoryState)
	assert.False(t, listed[disabled.ID].Applicable, "a disabled rule is never applied")
	assert.Equal(t, "active", listed[disabled.ID].CategoryState)
	require.NotNil(t, stagedRuleID(t, handler, sessionCookie, csrfToken, "Corner shop"))

	mutateCategory(t, handler, sessionCookie, csrfToken, http.MethodPost, "/api/v1/categories/"+id(category.ID)+"/disable", `{}`, http.StatusOK)
	mutateTag(t, handler, sessionCookie, csrfToken, http.MethodPost, "/api/v1/tags/"+id(tag.ID)+"/archive", http.StatusOK)

	listed = listImportRulesByID(t, handler, sessionCookie)
	rule := listed[everything.ID]
	assert.True(t, rule.Enabled)
	assert.False(t, rule.Applicable)
	require.NotNil(t, rule.CategoryName)
	assert.Equal(t, "Old hobby", *rule.CategoryName)
	assert.Equal(t, "archived", rule.CategoryState)
	require.NotNil(t, rule.PayeeName)
	assert.Equal(t, "Closed shop", *rule.PayeeName)
	assert.Equal(t, []importRuleTagResponse{
		{ID: tag.ID, Name: "Old project", State: "archived"},
		{ID: keptTag.ID, Name: "Kept", State: "active"},
	}, rule.Tags)
	assert.False(t, listed[tagOnly.ID].Applicable)
	assert.False(t, listed[disabled.ID].Applicable)
	assert.Nil(t, stagedRuleID(t, handler, sessionCookie, csrfToken, "Corner shop"), "a rule with retired targets is skipped")

	// Removing the tag leaves the archived category: still skipped, and the
	// active tag survives the edit.
	rule = patchImportRuleForSession(t, handler, sessionCookie, csrfToken, everything.ID, `{"tag_ids":[`+id(keptTag.ID)+`]}`)
	assert.Equal(t, []importRuleTagResponse{{ID: keptTag.ID, Name: "Kept", State: "active"}}, rule.Tags)
	assert.Equal(t, "archived", rule.CategoryState)
	assert.False(t, rule.Applicable)
	assert.Nil(t, stagedRuleID(t, handler, sessionCookie, csrfToken, "Corner shop"))

	// Replacing the last retired target makes the rule apply again.
	rule = patchImportRuleForSession(t, handler, sessionCookie, csrfToken, everything.ID, `{"category_id":`+id(groceries.ID)+`}`)
	assert.Equal(t, "active", rule.CategoryState)
	assert.Equal(t, []int64{keptTag.ID}, rule.TagIDs)
	assert.Equal(t, &payee.ID, rule.PayeeID)
	assert.True(t, rule.Applicable)
	applied := stagedRuleID(t, handler, sessionCookie, csrfToken, "Corner shop")
	require.NotNil(t, applied)
	assert.Equal(t, everything.ID, *applied)

	// Restoring the only retired target repairs a rule as well.
	assert.Nil(t, stagedRuleID(t, handler, sessionCookie, csrfToken, "Corner cafe"))
	mutateTag(t, handler, sessionCookie, csrfToken, http.MethodPost, "/api/v1/tags/"+id(tag.ID)+"/restore", http.StatusOK)
	assert.True(t, listImportRulesByID(t, handler, sessionCookie)[tagOnly.ID].Applicable)
	applied = stagedRuleID(t, handler, sessionCookie, csrfToken, "Corner cafe")
	require.NotNil(t, applied)
	assert.Equal(t, tagOnly.ID, *applied)
}

// TestImportRules_NameABuiltinCategoryByItsKey: a built-in category has no
// name of its own, so the rule carries its key for the screen to translate.
func TestImportRules_NameABuiltinCategoryByItsKey(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _ := setupAccountAPITest(t, handler)
	setup := mutateCategoriesSetup(t, handler, sessionCookie, csrfToken, http.StatusCreated)
	other := categoryByCode(t, setup.Categories, "expense_other")
	rule := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Other","match_field":"payee","contains_text":"misc","category_id":`+strconvFormatInt(other.ID)+`}`)
	assert.Nil(t, rule.CategoryName)
	require.NotNil(t, rule.CategoryBuiltinKey)
	assert.Equal(t, "expense.other", *rule.CategoryBuiltinKey)
	require.NotNil(t, rule.CategoryCode)
	assert.Equal(t, "expense_other", *rule.CategoryCode)
	assert.Equal(t, "active", rule.CategoryState)
	assert.True(t, rule.Applicable)
	assert.Empty(t, rule.Tags)
}
