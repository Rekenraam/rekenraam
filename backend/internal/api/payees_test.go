package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPayeeDirectoryUsageMatchesTransactionDrillDown(t *testing.T) {
	t.Parallel()
	handler, database := newSetupTestHandler(t)
	cookie, csrf, commodity := setupAccountAPITest(t, handler)
	cash := createLedgerAccount(t, handler, cookie, csrf, "Checking", "asset", "checking", commodity, 2)
	expense := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Groceries","category_type":"expense"}`)
	payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Кофе 100%"}`)
	unused := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Unused"}`)
	payeeBody := func(day string) string {
		body := balancedBody(day, posting(cash.ID, -100, 2, commodity), posting(expense.ID, 100, 2, commodity))
		return strings.Replace(body, "{", fmt.Sprintf(`{"payee_id":%d,`, payee.ID), 1)
	}
	txPath := func(day string) string {
		tx := createTransactionForSession(t, handler, cookie, csrf, payeeBody(day), http.StatusCreated)
		return fmt.Sprintf("/api/v1/transactions/%d", tx.ID)
	}
	txPath("2026-06-07")
	mutateTransaction(t, handler, cookie, csrf, http.MethodPost, txPath("2026-06-08")+"/void", `{"change_reason":"duplicate"}`, http.StatusOK)
	mutateTransaction(t, handler, cookie, csrf, http.MethodPost, txPath("2026-06-09")+"/soft-delete", `{"change_reason":"duplicate"}`, http.StatusOK)
	draftDay := "2026-06-10"
	draft := generateRecurringDraft(t, handler, database, cookie, draftDay, cash.ID, expense.ID, commodity, 100)
	draft = mutateTransaction(t, handler, cookie, csrf, http.MethodPatch, fmt.Sprintf("/api/v1/transactions/%d", draft.ID), payeeBody(draftDay), http.StatusOK)
	require.Equal(t, "draft", draft.Status)
	require.Equal(t, &payee.ID, draft.PayeeID)

	all := readPayeeDirectory(t, handler, cookie, "")
	require.Len(t, all.Payees, 2)
	assert.Equal(t, payeeDirectoryRow{ID: unused.ID, Name: unused.Name}, all.Payees[0])
	found := readPayeeDirectory(t, handler, cookie, "?q="+url.QueryEscape("КОФЕ 100%"))
	require.Len(t, found.Payees, 1)
	lastUsed := "2026-06-08"
	assert.Equal(t, payeeDirectoryRow{ID: payee.ID, Name: payee.Name, TransactionCount: 2, LastUsedOn: &lastUsed}, found.Payees[0])
	linked := listTransactionsForSession(t, handler, cookie, fmt.Sprintf("?payee_id=%d", payee.ID))
	assert.Len(t, linked.Transactions, 2)
	drafts := listTransactionsForSession(t, handler, cookie, fmt.Sprintf("?status=draft&payee_id=%d", payee.ID))
	require.Len(t, drafts.Transactions, 1)
	assert.Equal(t, draft.ID, drafts.Transactions[0].ID)
	assert.Empty(t, readPayeeDirectory(t, handler, cookie, "?q=_").Payees)
}

func TestPayeeDirectoryPagesPastTwoThousand(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, _ := setupAccountAPITest(t, handler)
	for i := range 2001 {
		createPayeeForSession(t, handler, cookie, csrf, fmt.Sprintf(`{"name":"Vendor %04d"}`, i))
	}

	index := 0
	cursor := ""
	for {
		page := readPayeeDirectory(t, handler, cookie, "?cursor="+url.QueryEscape(cursor))
		require.NotEmpty(t, page.Payees)
		require.LessOrEqual(t, len(page.Payees), 50)
		for _, row := range page.Payees {
			require.Equal(t, fmt.Sprintf("Vendor %04d", index), row.Name)
			index++
		}
		if page.NextCursor == "" {
			break
		}
		require.NotEqual(t, cursor, page.NextCursor)
		cursor = page.NextCursor
	}
	require.Equal(t, 2001, index)
	matches := readPayeeDirectory(t, handler, cookie, "?q=vendor+2000")
	require.Len(t, matches.Payees, 1)
	assert.Equal(t, "Vendor 2000", matches.Payees[0].Name)
	doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/payees/directory?cursor=invalid", nil, http.StatusBadRequest)
}

func readPayeeDirectory(t *testing.T, handler http.Handler, cookie *http.Cookie, query string) payeeDirectoryResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/payees/directory"+query, nil)
	req.AddCookie(cookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var result payeeDirectoryResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
	require.NotNil(t, result.Payees)
	return result
}

func TestPayeeCreateUpdateAndRead(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _ := setupAccountAPITest(t, handler)

	payee := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Albert Heijn"}`)
	assert.Equal(t, "Albert Heijn", payee.Name)

	read := readPayeeForSession(t, handler, sessionCookie, payee.ID, http.StatusOK)
	assert.Equal(t, payee.ID, read.ID)

	updated := mutatePayee(t, handler, sessionCookie, csrfToken, http.MethodPatch, "/api/v1/payees/"+strconvFormatInt(payee.ID), `{"name":"AH"}`, http.StatusOK)
	assert.Equal(t, "AH", updated.Name)

	list := listPayeesForSession(t, handler, sessionCookie, "")
	require.Len(t, list.Payees, 1)
	assert.Equal(t, "AH", list.Payees[0].Name)
}

// A payee has no archive (https://github.com/Rekenraam/rekenraam/issues/185):
// the lifecycle routes are gone and no payee response carries a status.
func TestPayeeHasNoArchive(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	cookie, csrf, _ := setupAccountAPITest(t, handler)
	payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Albert Heijn"}`)
	path := fmt.Sprintf("/api/v1/payees/%d", payee.ID)
	for _, action := range []string{"archive", "restore"} {
		res := referenceDataRequest(handler, cookie, csrf, http.MethodPost, path+"/"+action, `{}`)
		assert.Equal(t, http.StatusNotFound, res.Code, res.Body.String())
	}
	for _, url := range []string{path, "/api/v1/payees", "/api/v1/payees/directory"} {
		res := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, url, nil, http.StatusOK)
		assert.Contains(t, res.Body.String(), "Albert Heijn")
		assert.NotContains(t, res.Body.String(), `"status"`, url)
	}
	doInvestmentRequest(t, handler, cookie, "", http.MethodGet, fmt.Sprintf("/api/v1/reference-archive-impact?kind=payee&id=%d", payee.ID), nil, http.StatusBadRequest)
}

// Every payee holds its name, used or not: a create checks today, a rename
// every date its version governs.
func TestPayeeNameHeldByAnyPayeeIsRefused(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	cookie, csrf, _ := setupAccountAPITest(t, handler)
	createPayeeForSession(t, handler, cookie, csrf, `{"name":"Held today"}`)
	other := createPayeeForSession(t, handler, cookie, csrf, `{"name":"First name","effective_from":"2024-01-01"}`)
	otherPath := fmt.Sprintf("/api/v1/payees/%d", other.ID)
	mutatePayee(t, handler, cookie, csrf, http.MethodPatch, otherPath, `{"name":"Held in March","effective_from":"2024-03-01"}`, http.StatusOK)
	mutatePayee(t, handler, cookie, csrf, http.MethodPatch, otherPath, `{"name":"Last name","effective_from":"2024-04-01"}`, http.StatusOK)
	mine := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Mine","effective_from":"2024-01-01"}`)
	minePath := fmt.Sprintf("/api/v1/payees/%d", mine.ID)

	res := referenceDataRequest(handler, cookie, csrf, http.MethodPost, "/api/v1/payees", `{"name":"held  TODAY"}`)
	require.Equal(t, http.StatusConflict, res.Code, res.Body.String())
	assert.Contains(t, res.Body.String(), "payee already exists")
	res = referenceDataRequest(handler, cookie, csrf, http.MethodPatch, minePath, `{"name":"Held today"}`)
	require.Equal(t, http.StatusConflict, res.Code, res.Body.String())
	assert.Contains(t, res.Body.String(), `"conflict_rule":"payee_name_taken"`)

	// Dated February, the version would still govern in March, when the other
	// payee held the name, although no payee holds it today.
	res = referenceDataRequest(handler, cookie, csrf, http.MethodPatch, minePath, `{"name":"Held in March","effective_from":"2024-02-01"}`)
	require.Equal(t, http.StatusConflict, res.Code, res.Body.String())
	assert.Contains(t, res.Body.String(), `"conflict_rule":"payee_name_taken"`)
	assert.Contains(t, res.Body.String(), `"conflict_date":"2024-03-01"`)
	assert.Equal(t, "Mine", readPayeeForSession(t, handler, cookie, mine.ID, http.StatusOK).Name)

	// From April the name is free again.
	mutatePayee(t, handler, cookie, csrf, http.MethodPatch, minePath, `{"name":"Held in March","effective_from":"2024-04-01"}`, http.StatusOK)
}

func readPayeeForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, payeeID int64, wantStatus int) payeeResponse {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/payees/"+strconvFormatInt(payeeID), nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)

	require.Equal(t, wantStatus, res.Code)

	var response payeeResponse
	if wantStatus >= 200 && wantStatus < 300 {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
	}
	return response
}

func listPayeesForSession(t *testing.T, handler http.Handler, sessionCookie *http.Cookie, suffix string) payeesResponse {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/payees"+suffix, nil)
	req.AddCookie(sessionCookie)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var response payeesResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
	return response
}
