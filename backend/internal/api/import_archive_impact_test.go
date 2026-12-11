package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readImportArchiveImpactForTest(t *testing.T, handler http.Handler, cookie *http.Cookie, kind string, id int64, date string) importArchiveImpactResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/reference-archive-impact?kind=%s&id=%d&effective_from=%s", kind, id, date), nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var impact referenceArchiveImpactResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &impact))
	return impact.PendingImports
}

func TestImportArchiveCategoryImpactFollowsCommitDateAndTransferOffset(t *testing.T) {
	t.Parallel()
	for _, archive := range []bool{false, true} {
		t.Run(fmt.Sprintf("archive_%t", archive), func(t *testing.T) {
			handler := fixedReferenceDateInstance(t, "2026-06-15T12:00:00Z").handler
			cookie, csrf, commodity, checking, category := bootstrapImportAPITest(t, handler)
			savings := createLedgerAccount(t, handler, cookie, csrf, "Savings", "asset", "savings", commodity, 2)
			started := startQIFImportForSession(t, handler, cookie, csrf, "dated.qif",
				qifRow("06/01/26", "-12.34", "Boundary")+
					qifRow("06/02/26", "-23.45", "After boundary")+
					qifRow("06/03/26", "-34.56", "Transfer"),
				http.StatusCreated)
			require.Len(t, started.Rows, 3)
			patchImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID,
				resolutionPatchBody(t, checking.ID, commodity, category.ID, started.Rows[0].ID, started.Rows[1].ID),
				http.StatusNoContent)
			transfer, err := json.Marshal(patchImportBatchRequest{RowResolutions: []rowResolutionPatchRequest{{
				RowID: started.Rows[2].ID,
				ResolutionJSON: fmt.Sprintf(`{"account_id":%d,"commodity_id":%d,"category_id":%d,"transfer_account_id":%d}`,
					checking.ID, commodity, category.ID, savings.ID),
			}}})
			require.NoError(t, err)
			patchImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID, string(transfer), http.StatusNoContent)

			assert.Equal(t, importArchiveImpactResponse{NewlyIneligibleRows: 1, AffectedBatches: 1},
				readImportArchiveImpactForTest(t, handler, cookie, "category", category.ID, "2026-06-01"))
			assert.Equal(t, importArchiveImpactResponse{},
				readImportArchiveImpactForTest(t, handler, cookie, "category", category.ID, "2026-06-02"))
			if archive {
				mutateCategory(t, handler, cookie, csrf, http.MethodPost, fmt.Sprintf("/api/v1/categories/%d/disable", category.ID),
					`{"effective_from":"2026-06-01"}`, http.StatusOK)
			}
			commit := commitImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID, "", http.StatusOK)
			if archive {
				assert.Equal(t, 2, commit.CommittedCount)
				assert.Equal(t, 1, commit.FailedCount)
				got := getImportBatchForSession(t, handler, cookie, started.Batch.ID, "", http.StatusOK)
				require.Len(t, got.Rows, 3)
				assert.Equal(t, "failed", got.Rows[1].CommitStatus)
				assert.Equal(t, "posting account is not active for postings", got.Rows[1].CommitError)
				assert.Equal(t, "partially_committed", got.Batch.Status)
			} else {
				assert.Equal(t, 3, commit.CommittedCount)
			}
			assert.Equal(t, importArchiveImpactResponse{},
				readImportArchiveImpactForTest(t, handler, cookie, "category", category.ID, "2026-06-02"))
		})
	}
}

func TestImportArchiveTagAndPayeeImpactExcludesLinksNamesAndDiscardedBatches(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, commodity, checking, category := bootstrapImportAPITest(t, handler)
	tag := createTagForSession(t, handler, cookie, csrf, `{"name":"Pending project","kind":"project"}`)
	payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Pending shop"}`)
	started := startQIFImportForSession(t, handler, cookie, csrf, "references.qif",
		qifRow("06/01/26", "-12.34", "Explicit IDs")+
			qifRow("06/02/26", "-23.45", "Name only")+
			qifRow("06/03/26", "-34.56", "Chosen link")+
			qifRow("06/04/26", "-45.67", "Excluded"), http.StatusCreated)
	require.Len(t, started.Rows, 4)
	base := fmt.Sprintf(`"account_id":%d,"commodity_id":%d,"category_id":%d`, checking.ID, commodity, category.ID)
	references := fmt.Sprintf(`,"tag_ids":[%d,%d],"payee_id":%d`, tag.ID, tag.ID, payee.ID)
	patch, err := json.Marshal(patchImportBatchRequest{RowResolutions: []rowResolutionPatchRequest{
		{RowID: started.Rows[0].ID, ResolutionJSON: "{" + base + references + "}"},
		{RowID: started.Rows[1].ID, ResolutionJSON: "{" + base + `,"payee_name":"Pending shop"}`},
		{RowID: started.Rows[2].ID, ResolutionJSON: "{" + base + references +
			`,"match":{"decision":"link","transaction_id":1,"line_key":"p1","posted_on":"2026-06-03"}}`},
		{RowID: started.Rows[3].ID, DedupeStatus: "excluded", ResolutionJSON: "{" + base + references + `,"exclude":true}`},
	}})
	require.NoError(t, err)
	patchImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID, string(patch), http.StatusNoContent)

	want := importArchiveImpactResponse{NewlyIneligibleRows: 1, AffectedBatches: 1}
	assert.Equal(t, want, readImportArchiveImpactForTest(t, handler, cookie, "tag", tag.ID, ""))
	assert.Equal(t, want, readImportArchiveImpactForTest(t, handler, cookie, "payee", payee.ID, ""))
	discard := categoryRequest(t, handler, cookie, csrf, http.MethodPost, fmt.Sprintf("/api/v1/imports/%d/discard", started.Batch.ID), "")
	require.Equal(t, http.StatusNoContent, discard.Code, discard.Body.String())
	assert.Equal(t, importArchiveImpactResponse{}, readImportArchiveImpactForTest(t, handler, cookie, "tag", tag.ID, ""))
}

func TestImportArchiveImpactReportsStoredInvestmentReferencesAndOmittedDefaults(t *testing.T) {
	t.Parallel()
	handler, database := newSetupTestHandler(t)
	cookie, csrf, _, _, category := bootstrapImportAPITest(t, handler)
	income := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Dividends","category_type":"income"}`)
	tag := createTagForSession(t, handler, cookie, csrf, `{"name":"Investment evidence","kind":"project"}`)
	const recordedAt = "2026-06-01T00:00:00Z"
	_, err := database.ExecContext(t.Context(), `
		INSERT INTO dividend_defaults (book_id, income_account_id, withholding_account_id, status,
			effective_from, created_at, created_by_user_id, updated_at, updated_by_user_id)
		VALUES (1, ?, ?, 'active', '2026-06-01', ?, 1, ?, 1)
	`, income.ID, category.ID, recordedAt, recordedAt)
	require.NoError(t, err)
	assert.Equal(t, importArchiveImpactResponse{DividendDefaultsOmitted: true},
		readImportArchiveImpactForTest(t, handler, cookie, "category", category.ID, ""))

	for _, source := range []struct{ kind, normalized, resolution string }{
		{"csv", `{"investment":{}}`, fmt.Sprintf(`{"withholding_account_id":%d,"tag_ids":[%d]}`, category.ID, tag.ID)},
		{"crypto_csv", `{}`, fmt.Sprintf(`{"category_id":%d,"tag_ids":[%d]}`, category.ID, tag.ID)},
		{"trading212", `{}`, fmt.Sprintf(`{"category_id":%d,"tag_ids":[%d]}`, category.ID, tag.ID)},
	} {
		result, err := database.ExecContext(t.Context(), `
			INSERT INTO import_batches (book_id, source_kind, created_at) VALUES (1, ?, ?)
		`, source.kind, recordedAt)
		require.NoError(t, err)
		batchID, err := result.LastInsertId()
		require.NoError(t, err)
		_, err = database.ExecContext(t.Context(), `
			INSERT INTO import_staged_rows (batch_id, book_id, row_index, dedupe_fingerprint, normalized_json, resolution_json)
			VALUES (?, 1, 0, ?, ?, ?)
		`, batchID, source.kind, source.normalized, source.resolution)
		require.NoError(t, err)
	}

	assert.Equal(t, importArchiveImpactResponse{MayNeedReviewRows: 3, AffectedBatches: 3, DividendDefaultsOmitted: true},
		readImportArchiveImpactForTest(t, handler, cookie, "category", category.ID, ""))
	assert.Equal(t, importArchiveImpactResponse{MayNeedReviewRows: 3, AffectedBatches: 3},
		readImportArchiveImpactForTest(t, handler, cookie, "tag", tag.ID, ""))
	_, err = database.ExecContext(t.Context(), `UPDATE dividend_defaults SET status = 'archived' WHERE withholding_account_id = ?`, category.ID)
	require.NoError(t, err)
	assert.Equal(t, importArchiveImpactResponse{MayNeedReviewRows: 3, AffectedBatches: 3},
		readImportArchiveImpactForTest(t, handler, cookie, "category", category.ID, ""))
}

func TestImportArchivePayeeImpactCountsUndecidedMatchAndSkipsTerminalRows(t *testing.T) {
	t.Parallel()
	for _, archive := range []bool{false, true} {
		t.Run(fmt.Sprintf("archive_%t", archive), func(t *testing.T) {
			handler, database := newSetupTestHandler(t)
			cookie, csrf, commodity, checking, category := bootstrapImportAPITest(t, handler)
			payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Pending shop"}`)
			createTransactionForSession(t, handler, cookie, csrf, balancedBody("2026-06-03",
				posting(checking.ID, -3456, 2, commodity), posting(category.ID, 3456, 2, commodity)), http.StatusCreated)

			started := startQIFImportForSession(t, handler, cookie, csrf, "pending-payees.qif",
				qifRow("06/01/26", "-12.34", "Explicit payee")+
					qifRow("06/02/26", "-23.45", "Name only")+
					qifRow("06/03/26", "-34.56", "Existing ledger posting")+
					qifRow("06/04/26", "-45.67", "Duplicate")+
					qifRow("06/05/26", "-56.78", "Skipped"), http.StatusCreated)
			require.Len(t, started.Rows, 5)
			base := fmt.Sprintf(`"account_id":%d,"commodity_id":%d,"category_id":%d`, checking.ID, commodity, category.ID)
			byID := fmt.Sprintf("{%s,\"payee_id\":%d}", base, payee.ID)
			patch, err := json.Marshal(patchImportBatchRequest{RowResolutions: []rowResolutionPatchRequest{
				{RowID: started.Rows[0].ID, ResolutionJSON: byID},
				{RowID: started.Rows[1].ID, ResolutionJSON: "{" + base + `,"payee_name":"Pending shop"}`},
				{RowID: started.Rows[2].ID, ResolutionJSON: byID},
				{RowID: started.Rows[3].ID, ResolutionJSON: byID},
				{RowID: started.Rows[4].ID, ResolutionJSON: byID},
			}})
			require.NoError(t, err)
			patchImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID, string(patch), http.StatusNoContent)
			_, err = database.ExecContext(t.Context(), `UPDATE import_staged_rows SET dedupe_status = 'duplicate' WHERE id = ?`, started.Rows[3].ID)
			require.NoError(t, err)
			_, err = database.ExecContext(t.Context(), `UPDATE import_staged_rows SET commit_status = 'skipped' WHERE id = ?`, started.Rows[4].ID)
			require.NoError(t, err)

			assert.Equal(t, importArchiveImpactResponse{NewlyIneligibleRows: 2, AffectedBatches: 1},
				readImportArchiveImpactForTest(t, handler, cookie, "payee", payee.ID, ""))
			if archive {
				mutatePayee(t, handler, cookie, csrf, http.MethodPost, fmt.Sprintf("/api/v1/payees/%d/archive", payee.ID), `{}`, http.StatusOK)
			}
			commit := commitImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID, "", http.StatusOK)
			assert.Equal(t, []int64{started.Rows[2].ID}, commit.MatchReviewRowIDs)
			assert.Equal(t, 2, commit.SkippedCount)
			got := getImportBatchForSession(t, handler, cookie, started.Batch.ID, "", http.StatusOK)
			assert.Equal(t, "partially_committed", got.Batch.Status)
			require.Len(t, got.Rows, 5)
			assert.Equal(t, "committed", got.Rows[1].CommitStatus)
			if archive {
				assert.Equal(t, "failed", got.Rows[0].CommitStatus)
				assert.Equal(t, "payee is archived", got.Rows[0].CommitError)
			} else {
				assert.Equal(t, "committed", got.Rows[0].CommitStatus)
				assert.Equal(t, importArchiveImpactResponse{NewlyIneligibleRows: 1, AffectedBatches: 1},
					readImportArchiveImpactForTest(t, handler, cookie, "payee", payee.ID, ""))
			}
		})
	}
}

func TestImportArchiveCategoryImpactExcludesNonPostingCategoryAndUnusedBankField(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, commodity, checking, category := bootstrapImportAPITest(t, handler)
	heading := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Heading","category_type":"expense","allows_postings":false}`)
	other := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Offset","category_type":"expense"}`)
	started := startQIFImportForSession(t, handler, cookie, csrf, "non-posting.qif",
		qifRow("06/03/26", "-34.56", "Heading only")+qifRow("06/04/26", "-45.67", "Unused withholding field"), http.StatusCreated)
	require.Len(t, started.Rows, 2)
	patch, err := json.Marshal(patchImportBatchRequest{RowResolutions: []rowResolutionPatchRequest{
		{RowID: started.Rows[0].ID, ResolutionJSON: fmt.Sprintf(`{"account_id":%d,"commodity_id":%d,"category_id":%d}`, checking.ID, commodity, heading.ID)},
		{RowID: started.Rows[1].ID, ResolutionJSON: fmt.Sprintf(`{"account_id":%d,"commodity_id":%d,"category_id":%d,"withholding_account_id":%d}`, checking.ID, commodity, other.ID, category.ID)},
	}})
	require.NoError(t, err)
	patchImportBatchForSession(t, handler, cookie, csrf, started.Batch.ID, string(patch), http.StatusNoContent)
	assert.Equal(t, importArchiveImpactResponse{}, readImportArchiveImpactForTest(t, handler, cookie, "category", heading.ID, "2026-06-01"))
	assert.Equal(t, importArchiveImpactResponse{}, readImportArchiveImpactForTest(t, handler, cookie, "category", category.ID, "2026-06-01"))
	assert.Equal(t, importArchiveImpactResponse{NewlyIneligibleRows: 1, AffectedBatches: 1},
		readImportArchiveImpactForTest(t, handler, cookie, "category", other.ID, "2026-06-01"))
}

func TestImportArchiveImpactUnknownTagReturnsNotFound(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, _, _ := setupAccountAPITest(t, handler)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/reference-archive-impact?kind=tag&id=1000000", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"code":"NOT_FOUND"`)
}
