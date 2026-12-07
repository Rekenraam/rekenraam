package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/86. Turning off Allows
// postings writes a version that governs every posting from its date on.
// Like a disable (#664) and an account write (#292), the edit is refused
// when it would strand a current posting the category accepts now; the
// refusal names the earliest such entry date.

func (f categoryDisableFixture) categoryPath() string {
	return "/api/v1/categories/" + strconvFormatInt(f.category.ID)
}

func (f categoryDisableFixture) updateAuditCount(t *testing.T) int {
	t.Helper()
	var count int
	require.NoError(t, f.database.QueryRow(`SELECT COUNT(1) FROM audit_events WHERE operation = 'category.update'`).Scan(&count))
	return count
}

func (f categoryDisableFixture) turnOffPostingsBody() string {
	return `{"allows_postings":false,"effective_from":"` + categoryDisableDay + `"}`
}

func (f categoryDisableFixture) requireTurnOffPostingsRefused(t *testing.T, wantDate string) {
	t.Helper()
	versions, audits := f.versionCount(t), f.updateAuditCount(t)
	res := referenceDataRequest(f.handler, f.cookie, f.csrf, http.MethodPatch, f.categoryPath(), f.turnOffPostingsBody())
	require.Equalf(t, http.StatusConflict, res.Code, res.Body.String())
	var body struct {
		Error struct {
			Code         string `json:"code"`
			ConflictRule string `json:"conflict_rule"`
			ConflictDate string `json:"conflict_date"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	assert.Equal(t, "REFERENCE_DATED_CONFLICT", body.Error.Code)
	assert.Equal(t, "category_posting_not_allowed", body.Error.ConflictRule)
	assert.Equal(t, wantDate, body.Error.ConflictDate, "the earliest blocked posting")
	assert.Equal(t, versions, f.versionCount(t), "a refused edit leaves no version")
	assert.Equal(t, audits, f.updateAuditCount(t), "a refused edit leaves no audit event")
	assert.True(t, readCategoryForSession(t, f.handler, f.cookie, f.category.ID, http.StatusOK).AllowsPostings)
}

func TestCategoryTurnOffPostingsRefusesAPostingOnItsDate(t *testing.T) {
	t.Parallel()
	f := newCategoryDisableFixture(t)
	f.spend(t, categoryDisableDayBefore, http.StatusCreated)
	onDay := f.spend(t, categoryDisableDay, http.StatusCreated)

	f.requireTurnOffPostingsRefused(t, categoryDisableDay)

	// The posting it would have stranded stays correctable.
	path := "/api/v1/transactions/" + strconvFormatInt(onDay.ID)
	mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost, path+"/void", `{"change_reason":"probe"}`, http.StatusOK)
	unvoided := mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost, path+"/unvoid", `{"change_reason":"probe"}`, http.StatusOK)
	assert.Equal(t, "posted", unvoided.Status)
}

func TestCategoryTurnOffPostingsRefusesLaterAndFuturePostings(t *testing.T) {
	t.Parallel()
	f := newCategoryDisableFixture(t)
	later := f.spend(t, categoryDisableDayAfter, http.StatusCreated)
	future := f.spend(t, categoryDisableFutureDay, http.StatusCreated)

	f.requireTurnOffPostingsRefused(t, categoryDisableDayAfter)

	// A voided transaction is not examined; the future-dated one still blocks.
	mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost, "/api/v1/transactions/"+strconvFormatInt(later.ID)+"/void", `{"change_reason":"wrong day"}`, http.StatusOK)
	f.requireTurnOffPostingsRefused(t, categoryDisableFutureDay)

	// A soft-deleted transaction is not examined either.
	mutateTransaction(t, f.handler, f.cookie, f.csrf, http.MethodPost, "/api/v1/transactions/"+strconvFormatInt(future.ID)+"/soft-delete", `{"change_reason":"not mine"}`, http.StatusOK)
	updated := mutateCategory(t, f.handler, f.cookie, f.csrf, http.MethodPatch, f.categoryPath(), f.turnOffPostingsBody(), http.StatusOK)
	assert.False(t, updated.AllowsPostings)
}

func TestCategoryTurnOffPostingsLeavesEarlierPostings(t *testing.T) {
	t.Parallel()
	f := newCategoryDisableFixture(t)
	f.spend(t, categoryDisableDayBefore, http.StatusCreated)

	updated := mutateCategory(t, f.handler, f.cookie, f.csrf, http.MethodPatch, f.categoryPath(), f.turnOffPostingsBody(), http.StatusOK)
	assert.False(t, updated.AllowsPostings)
	f.spend(t, categoryDisableDay, http.StatusBadRequest)
}

func TestCategoryDescriptiveEditKeepsLaterPostings(t *testing.T) {
	t.Parallel()
	f := newCategoryDisableFixture(t)
	f.spend(t, categoryDisableDay, http.StatusCreated)
	f.spend(t, categoryDisableFutureDay, http.StatusCreated)

	updated := mutateCategory(t, f.handler, f.cookie, f.csrf, http.MethodPatch, f.categoryPath(),
		`{"name":"Renamed groceries","effective_from":"`+categoryDisableDay+`"}`, http.StatusOK)
	assert.Equal(t, "Renamed groceries", updated.Name)
	assert.True(t, updated.AllowsPostings)
}
