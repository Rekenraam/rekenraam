package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"rekenraam/backend/internal/app"
	"rekenraam/backend/internal/testdb"
)

func TestPayeeSuggestionsUseTheOwnersCurrentDay(t *testing.T) {
	t.Parallel()

	today := testdb.RealUTCToday()
	instance := fixedReferenceDateInstance(t, testdb.UTCDayInstant(today, 7, "23:01:00"))
	handler := instance.handler
	cookie, csrf, _ := setupAccountAPITest(t, handler)
	_, err := instance.services.Settings.SavePreferences(context.Background(), app.SaveUserPreferencesInput{UserID: 1, TimeZone: "Europe/Amsterdam"})
	require.NoError(t, err)

	payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Owner day vendor"}`)
	require.Equal(t, testdb.UTCDay(today, 8), payee.EffectiveFrom)

	res := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/payees/suggestions?q=Owner%20day%20vendor", nil, http.StatusOK)
	var result payeeSuggestionsResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
	assert.Equal(t, []payeeSuggestionResponse{{ID: payee.ID, Name: payee.Name, Exact: true}}, result.Payees)
}

func TestPayeeSuggestionsSearchPastTheLegacyListLimit(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	sessionCookie, csrfToken, _ := setupAccountAPITest(t, handler)
	target := seedPayeesPastLegacyListLimit(t, handler, database, sessionCookie, csrfToken)

	legacy := listPayeesForSession(t, handler, sessionCookie, "")
	require.Len(t, legacy.Payees, 2000)
	assert.Equal(t, "Vendor 1999", legacy.Payees[1999].Name)

	type suggestion struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Exact bool   `json:"exact"`
	}
	get := func(query string, wantStatus int) []suggestion {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/payees/suggestions?q="+url.QueryEscape(query), nil)
		req.AddCookie(sessionCookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, wantStatus, res.Code, res.Body.String())
		var result struct {
			Payees []suggestion `json:"payees"`
		}
		if wantStatus == http.StatusOK {
			require.NoError(t, json.NewDecoder(res.Body).Decode(&result))
			require.NotNil(t, result.Payees)
			require.LessOrEqual(t, len(result.Payees), 5)
		}
		return result.Payees
	}

	exact := get("  VENDOR   2000 ", http.StatusOK)
	require.NotEmpty(t, exact)
	assert.Equal(t, suggestion{target.ID, target.Name, true}, exact[0])
	for _, query := range []string{"Vendr 2000", "2000 Vendor", "Vendor 200"} {
		near := get(query, http.StatusOK)
		assert.Contains(t, near, suggestion{target.ID, target.Name, false}, query)
	}
	assert.Empty(t, get("ZZZZZZZZZZ", http.StatusOK))
	assert.Empty(t, get(" ", http.StatusOK), "a blank query lists used payees, and none is used")
	get(strings.Repeat("x", 201), http.StatusBadRequest)

	mutatePayee(t, handler, sessionCookie, csrfToken, http.MethodPost, "/api/v1/payees/"+strconvFormatInt(target.ID)+"/archive", `{}`, http.StatusOK)
	for _, candidate := range get(target.Name, http.StatusOK) {
		assert.NotEqual(t, target.ID, candidate.ID)
		assert.False(t, candidate.Exact)
	}
	assert.Equal(t, "archived", readPayeeForSession(t, handler, sessionCookie, target.ID, http.StatusOK).Status)
}

// seedPayeesPastLegacyListLimit stores Vendor 0000 to Vendor 1999 directly and
// then creates Vendor 2000, the first payee GET /api/v1/payees leaves out.
// A blank query lists the payees used recently, most used first, and a typed
// one orders equal matches by use; the batch lookup orders each name as the
// single lookup does (https://github.com/Rekenraam/rekenraam/issues/182).
func TestPayeeSuggestionsOrderByRecentUse(t *testing.T) {
	t.Parallel()

	today := testdb.RealUTCToday()
	instance := fixedReferenceDateInstance(t, testdb.UTCDayInstant(today, 0, "12:00:00"))
	handler := instance.handler
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	checking := createLedgerAccount(t, handler, cookie, csrf, "Checking", "asset", "checking", commodityID, 2)
	groceries := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Groceries","category_type":"expense"}`)
	payees := map[string]payeeResponse{}
	for _, name := range []string{"Alder Store", "Almond", "Alpha Shop"} {
		payees[name] = createPayeeForSession(t, handler, cookie, csrf, `{"name":"`+name+`"}`)
	}
	use := func(name string) {
		t.Helper()
		body := strings.Replace(balancedBody(testdb.UTCDay(today, 0),
			posting(checking.ID, -1000, 2, commodityID),
			posting(groceries.ID, 1000, 2, commodityID),
		), "{", `{"payee_id":`+strconvFormatInt(payees[name].ID)+",", 1)
		createTransactionForSession(t, handler, cookie, csrf, body, http.StatusCreated)
	}
	use("Alpha Shop")
	use("Alpha Shop")
	use("Alder Store")

	get := func(query string) []string {
		t.Helper()
		res := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/payees/suggestions"+query, nil, http.StatusOK)
		var result payeeSuggestionsResponse
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
		names := make([]string, 0, len(result.Payees))
		for _, payee := range result.Payees {
			assert.False(t, payee.Exact)
			names = append(names, payee.Name)
		}
		return names
	}
	assert.Equal(t, []string{"Alpha Shop", "Alder Store"}, get(""), "no q")
	assert.Equal(t, []string{"Alpha Shop", "Alder Store"}, get("?q="), "empty q")
	assert.Equal(t, []string{"Alpha Shop", "Alder Store"}, get("?q=%20%20"), "blank q")
	assert.Equal(t, []string{"Alpha Shop", "Alder Store", "Almond"}, get("?q=al"))

	res := doInvestmentRequest(t, handler, cookie, csrf, http.MethodPost, "/api/v1/payees/suggestions/batch", map[string][]string{"names": {"al", "Almond"}}, http.StatusOK)
	var batch payeeSuggestionBatchResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &batch))
	require.Len(t, batch.Results, 2)
	single := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/payees/suggestions?q=al", nil, http.StatusOK)
	var singleResult payeeSuggestionsResponse
	require.NoError(t, json.Unmarshal(single.Body.Bytes(), &singleResult))
	assert.Equal(t, singleResult.Payees, batch.Results[0].Payees)
	require.NotEmpty(t, batch.Results[1].Payees)
	assert.Equal(t, payeeSuggestionResponse{ID: payees["Almond"].ID, Name: "Almond", Exact: true}, batch.Results[1].Payees[0])
}

func seedPayeesPastLegacyListLimit(t *testing.T, handler http.Handler, database *sql.DB, sessionCookie *http.Cookie, csrfToken string) payeeResponse {
	t.Helper()
	_, err := database.Exec(`
		WITH RECURSIVE numbers(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM numbers WHERE n < 1999)
		INSERT INTO payees (id, book_id, created_at, created_by_user_id)
		SELECT n + 1, books.id, '2020-01-01T00:00:00Z', books.owner_user_id FROM numbers CROSS JOIN books;
		INSERT INTO payee_versions (
			payee_id, version_seq, effective_from, recorded_at, changed_by_user_id, change_reason, status, name, normalized_name
		)
		SELECT id, 1, '2020-01-01', created_at, created_by_user_id, 'seed', 'active',
			printf('Vendor %04d', id - 1), printf('vendor %04d', id - 1)
		FROM payees
	`)
	require.NoError(t, err)
	return createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"Vendor 2000"}`)
}

// Import review checks a statement's names in batches against every active
// payee (https://github.com/Rekenraam/rekenraam/issues/64).
func TestPayeeSuggestionBatchSearchesPastTheLegacyListLimit(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	sessionCookie, csrfToken, _ := setupAccountAPITest(t, handler)
	target := seedPayeesPastLegacyListLimit(t, handler, database, sessionCookie, csrfToken)
	require.Len(t, listPayeesForSession(t, handler, sessionCookie, "").Payees, 2000)

	post := func(body string, wantStatus int) payeeSuggestionBatchResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payees/suggestions/batch", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(csrfTokenHeader, csrfToken)
		setSameOrigin(req)
		req.AddCookie(sessionCookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, wantStatus, res.Code, res.Body.String())
		var result payeeSuggestionBatchResponse
		if wantStatus == http.StatusOK {
			require.NoError(t, json.NewDecoder(res.Body).Decode(&result))
		}
		return result
	}

	result := post(`{"names":["vendor 2000","Vendr 2000","ZZZZZZZZZZ"]}`, http.StatusOK)
	require.Len(t, result.Results, 3)
	exact := payeeSuggestionResponse{ID: target.ID, Name: target.Name, Exact: true}
	near := payeeSuggestionResponse{ID: target.ID, Name: target.Name, Exact: false}
	assert.Equal(t, "vendor 2000", result.Results[0].Name)
	require.NotEmpty(t, result.Results[0].Payees)
	assert.Equal(t, exact, result.Results[0].Payees[0])
	assert.Equal(t, "Vendr 2000", result.Results[1].Name)
	assert.Contains(t, result.Results[1].Payees, near)
	assert.Equal(t, "ZZZZZZZZZZ", result.Results[2].Name)
	assert.NotNil(t, result.Results[2].Payees)
	assert.Empty(t, result.Results[2].Payees)

	names := make([]string, app.PayeeSuggestionBatchLimit+1)
	for index := range names {
		names[index] = "Vendor 2000"
	}
	full, err := json.Marshal(map[string][]string{"names": names[:app.PayeeSuggestionBatchLimit]})
	require.NoError(t, err)
	assert.Len(t, post(string(full), http.StatusOK).Results, app.PayeeSuggestionBatchLimit)
	tooMany, err := json.Marshal(map[string][]string{"names": names})
	require.NoError(t, err)
	post(string(tooMany), http.StatusBadRequest)
	post(`{"names":[]}`, http.StatusBadRequest)
	post(`{"names":["Vendor 2000"," "]}`, http.StatusBadRequest)
	post(`{"names":["`+strings.Repeat("x", 601)+`"]}`, http.StatusBadRequest)
}

// A name differing from a stored payee only in case can be longer than any
// payee name: lowercasing turns two-byte "Ⱥ" into three-byte "ⱥ", and the
// three-byte Kelvin sign lowercases to "k". The batch lookup still finds the
// payee (PR 112 review).
func TestPayeeSuggestionBatchFindsCaseVariantsLongerThanAPayeeName(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	sessionCookie, csrfToken, _ := setupAccountAPITest(t, handler)
	growing := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"`+strings.Repeat("Ⱥ", 67)+`"}`)
	shrinking := createPayeeForSession(t, handler, sessionCookie, csrfToken, `{"name":"`+strings.Repeat("k", 200)+`"}`)

	body, err := json.Marshal(map[string][]string{"names": {strings.Repeat("Ⱥ", 67), strings.Repeat("\u212a", 200)}})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payees/suggestions/batch", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	setSameOrigin(req)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var result payeeSuggestionBatchResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&result))
	require.Len(t, result.Results, 2)
	require.NotEmpty(t, result.Results[0].Payees)
	assert.Equal(t, payeeSuggestionResponse{ID: growing.ID, Name: growing.Name, Exact: true}, result.Results[0].Payees[0])
	require.NotEmpty(t, result.Results[1].Payees)
	assert.Equal(t, payeeSuggestionResponse{ID: shrinking.ID, Name: shrinking.Name, Exact: true}, result.Results[1].Payees[0])
}

// The rule editor shows a rule's payee from the rule itself, so a payee
// past the payee list's limit still shows
// (https://github.com/Rekenraam/rekenraam/issues/64).
func TestImportRulesNamePayeesPastTheLegacyListLimit(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	sessionCookie, csrfToken, _ := setupAccountAPITest(t, handler)
	target := seedPayeesPastLegacyListLimit(t, handler, database, sessionCookie, csrfToken)

	created := createImportRuleForSession(t, handler, sessionCookie, csrfToken, `{"name":"Late vendor","match_field":"payee","contains_text":"vendor","payee_id":`+strconvFormatInt(target.ID)+`}`)
	require.NotNil(t, created.PayeeID)
	assert.Equal(t, target.ID, *created.PayeeID)
	require.NotNil(t, created.PayeeName)
	assert.Equal(t, "Vendor 2000", *created.PayeeName)

	mutatePayee(t, handler, sessionCookie, csrfToken, http.MethodPatch, "/api/v1/payees/"+strconvFormatInt(target.ID), `{"name":"Vendor 2000 renamed"}`, http.StatusOK)
	listRequest := httptest.NewRequest(http.MethodGet, "/api/v1/import-rules", nil)
	listRequest.AddCookie(sessionCookie)
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, listRequest)
	require.Equal(t, http.StatusOK, listResponse.Code, listResponse.Body.String())
	var listed listImportRulesResponse
	require.NoError(t, json.NewDecoder(listResponse.Body).Decode(&listed))
	require.Len(t, listed.Rules, 1)
	require.NotNil(t, listed.Rules[0].PayeeName)
	assert.Equal(t, "Vendor 2000 renamed", *listed.Rules[0].PayeeName)
}
