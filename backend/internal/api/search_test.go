package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchCatalogAuthenticationPaginationAndLocalizationKeys(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	unauth := httptest.NewRecorder()
	handler.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/v1/search/catalog", nil))
	require.Equal(t, http.StatusUnauthorized, unauth.Code)
	cookie, csrf, currencyID := setupAccountAPITest(t, handler)
	categories := mutateCategoriesSetup(t, handler, cookie, csrf, http.StatusCreated)
	account := createAccountForSession(t, handler, cookie, csrf, `{"name":"Café checking","account_class":"asset","account_kind":"checking","default_commodity_id":`+strconvFormatInt(currencyID)+`,"allows_postings":true}`)
	f := investmentAPITestFixture{sessionCookie: cookie, csrfToken: csrf}
	instrument := createInstrumentForSession(t, handler, f, "SEARCH")
	payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Search Payee"}`)
	archived := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Archived Search Payee"}`)
	mutatePayee(t, handler, cookie, csrf, http.MethodPost, "/api/v1/payees/"+strconvFormatInt(archived.ID)+"/archive", `{}`, http.StatusOK)
	seen := map[string]bool{}
	cursor := ""
	for {
		res := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/search/catalog?limit=7&cursor="+url.QueryEscape(cursor), nil, http.StatusOK)
		var result searchCatalogResponse
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
		require.LessOrEqual(t, len(result.Items), 7)
		for _, item := range result.Items {
			key := item.Kind + ":" + strconvFormatInt(item.ID)
			require.False(t, seen[key], "duplicate cursor item %s", key)
			seen[key] = true
			if item.Kind == "category" {
				require.NotEmpty(t, item.BuiltinKey)
			}
			if item.Kind == "account" {
				assert.Equal(t, account.ID, item.ID)
			}
			if item.Kind == "payee" && item.ID == archived.ID {
				assert.Equal(t, "archived", item.Status)
			}
		}
		if result.NextCursor == "" {
			break
		}
		require.NotEqual(t, cursor, result.NextCursor)
		cursor = result.NextCursor
	}
	assert.Len(t, seen, len(categories.Categories)+4)
	assert.True(t, seen["instrument:"+strconvFormatInt(instrument.CommodityID)])
	assert.True(t, seen["payee:"+strconvFormatInt(payee.ID)])
	assert.True(t, seen["payee:"+strconvFormatInt(archived.ID)])
	doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/search/catalog?cursor=payee:"+strconvFormatInt(payee.ID), nil, http.StatusOK)
	for _, query := range []string{"limit=0", "limit=501", "limit=x", "cursor=account:-1", "cursor=category:01", "cursor=oops:1", "cursor=instrument:1:2"} {
		doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/search/catalog?"+query, nil, http.StatusBadRequest)
	}
}

func TestSearchCatalogEmptyArrayAndSystemExclusionAreReadOnly(t *testing.T) {
	t.Parallel()
	handler, database := newSetupTestHandler(t)
	cookie, csrf, _ := setupAccountAPITest(t, handler)
	empty := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/search/catalog", nil, http.StatusOK)
	assert.JSONEq(t, `{"items":[]}`, empty.Body.String())
	doInvestmentRequest(t, handler, cookie, csrf, http.MethodPost, "/api/v1/setup/system-accounts", nil, http.StatusCreated)
	var before, after int
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&before))
	res := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/search/catalog", nil, http.StatusOK)
	var result searchCatalogResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
	require.Len(t, result.Items, 1) // Starter cash is visible; the eight system accounts are not.
	assert.Equal(t, "account", result.Items[0].Kind)
	require.NoError(t, database.QueryRow("SELECT count(*) FROM audit_events").Scan(&after))
	assert.Equal(t, before, after)
}

func TestSearchCatalogCarriesTheAccountInstitution(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, currencyID := setupAccountAPITest(t, handler)
	bank := createInstitutionForSession(t, handler, cookie, csrf, `{"name":"Switcher Bank","kind":"bank","country_code":"NL"}`)
	stateless := createInstitutionForSession(t, handler, cookie, csrf, `{"name":"Countryless Bank","kind":"bank"}`)
	account := func(name string, institution int64) int64 {
		body := `{"name":"` + name + `","account_class":"asset","account_kind":"checking","default_commodity_id":` + strconvFormatInt(currencyID) + `,"allows_postings":true`
		if institution > 0 {
			body += `,"institution_id":` + strconvFormatInt(institution)
		}
		return createAccountForSession(t, handler, cookie, csrf, body+`}`).ID
	}
	banked, countryless, unassigned := account("Banked", bank.ID), account("Countryless", stateless.ID), account("Unassigned", 0)
	payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Institution-free payee"}`)

	res := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/search/catalog", nil, http.StatusOK)
	var raw struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &raw))
	byKey := map[string]map[string]any{}
	for _, item := range raw.Items {
		byKey[item["kind"].(string)+":"+strconvFormatInt(int64(item["id"].(float64)))] = item
	}
	institution := func(key string) []any {
		item, ok := byKey[key]
		require.True(t, ok, "missing %s", key)
		// Always present, null when absent: the contract marks them required.
		for _, field := range []string{"institution_id", "institution_name", "institution_country_code"} {
			require.Contains(t, item, field, key)
		}
		return []any{item["institution_id"], item["institution_name"], item["institution_country_code"]}
	}
	assert.Equal(t, []any{float64(bank.ID), "Switcher Bank", "NL"}, institution("account:"+strconvFormatInt(banked)))
	assert.Equal(t, []any{float64(stateless.ID), "Countryless Bank", nil}, institution("account:"+strconvFormatInt(countryless)))
	assert.Equal(t, []any{nil, nil, nil}, institution("account:"+strconvFormatInt(unassigned)))
	assert.Equal(t, []any{nil, nil, nil}, institution("payee:"+strconvFormatInt(payee.ID)))
}

func TestSearchCatalogCarriesTheCategoryParent(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, currencyID := setupAccountAPITest(t, handler)
	housing := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Switcher housing","category_type":"expense","allows_postings":false}`)
	energy := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Switcher energy","category_type":"expense","parent_category_id":`+strconvFormatInt(housing.ID)+`}`)
	// An account's parent is not a category tree: only categories carry one.
	brokerage := createAccountForSession(t, handler, cookie, csrf, `{"name":"Switcher brokerage","account_class":"asset","account_kind":"brokerage","allows_postings":false}`)
	cash := createAccountForSession(t, handler, cookie, csrf, `{"name":"Switcher brokerage cash","account_class":"asset","account_kind":"brokerage_cash",
		"parent_account_id":`+strconvFormatInt(brokerage.ID)+`,"default_commodity_id":`+strconvFormatInt(currencyID)+`}`)
	payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Parentless payee"}`)

	res := doInvestmentRequest(t, handler, cookie, "", http.MethodGet, "/api/v1/search/catalog", nil, http.StatusOK)
	var raw struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &raw))
	parent := map[string]any{}
	for _, item := range raw.Items {
		key := item["kind"].(string) + ":" + strconvFormatInt(int64(item["id"].(float64)))
		// Always present, null when absent: the contract marks it required.
		require.Contains(t, item, "parent_category_id", key)
		parent[key] = item["parent_category_id"]
	}
	assert.Equal(t, float64(housing.ID), parent["category:"+strconvFormatInt(energy.ID)])
	assert.Nil(t, parent["category:"+strconvFormatInt(housing.ID)])
	assert.Nil(t, parent["account:"+strconvFormatInt(cash.ID)])
	assert.Nil(t, parent["payee:"+strconvFormatInt(payee.ID)])
}

// The instrument switcher lists held instruments first ([#19](https://github.com/Rekenraam/rekenraam/issues/19)): an instrument
// is held while any of its positions is open, and a position sold to zero, or
// never bought, is not.
func TestSearchCatalogMarksHeldInstruments(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	f := bootstrapInvestmentAPITest(t, handler)
	held := createInstrumentForSession(t, handler, f, "HELD")
	sold := createInstrumentForSession(t, handler, f, "SOLD")
	never := createInstrumentForSession(t, handler, f, "NEVER")
	heldHolding := createHoldingAccountForSession(t, handler, f, held.ID)
	soldHolding := createHoldingAccountForSession(t, handler, f, sold.ID)
	doInvestmentRequest(t, handler, f.sessionCookie, f.csrfToken, http.MethodPost,
		"/api/v1/investments/buy", tradeRequestBody(f, heldHolding.ID, held.CommodityID, "5", 50000), http.StatusCreated)
	doInvestmentRequest(t, handler, f.sessionCookie, f.csrfToken, http.MethodPost,
		"/api/v1/investments/buy", tradeRequestBody(f, soldHolding.ID, sold.CommodityID, "2", 20000), http.StatusCreated)
	sale := tradeRequestBody(f, soldHolding.ID, sold.CommodityID, "2", 21000)
	sale.TransactionDate = "2026-03-01"
	doInvestmentRequest(t, handler, f.sessionCookie, f.csrfToken, http.MethodPost, "/api/v1/investments/sell", sale, http.StatusCreated)

	res := doInvestmentRequest(t, handler, f.sessionCookie, "", http.MethodGet, "/api/v1/search/catalog", nil, http.StatusOK)
	var raw struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &raw))
	heldOf := map[string]any{}
	for _, item := range raw.Items {
		key := item["kind"].(string) + ":" + strconvFormatInt(int64(item["id"].(float64)))
		// Always present: the contract marks it required.
		require.Contains(t, item, "held", key)
		heldOf[key] = item["held"]
	}
	assert.Equal(t, true, heldOf["instrument:"+strconvFormatInt(held.CommodityID)])
	assert.Equal(t, false, heldOf["instrument:"+strconvFormatInt(sold.CommodityID)])
	assert.Equal(t, false, heldOf["instrument:"+strconvFormatInt(never.CommodityID)])
	// Only instruments are held; an account never is, even the cash account
	// that paid for the shares.
	assert.Equal(t, false, heldOf["account:"+strconvFormatInt(f.cashAccount.ID)])
}

// An instrument's code names its symbol and its commodity code once each: a
// symbol that is the commodity code is not repeated (*HELD*, not *HELD HELD*),
// and an instrument without a symbol has no leading space.
func TestSearchCatalogNamesAnInstrumentSymbolOnce(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	f := bootstrapInvestmentAPITest(t, handler)
	same := createInstrumentForSession(t, handler, f, "SAME")
	create := func(code, symbol string) investmentInstrumentResponse {
		res := doInvestmentRequest(t, handler, f.sessionCookie, f.csrfToken, http.MethodPost, "/api/v1/investments/instruments", investmentInstrumentRequest{
			CommodityCode: code, InstrumentType: "etf", DisplayName: "Code " + code, Symbol: symbol, QuantityScale: 6, PriceScale: 4,
			Identifiers: json.RawMessage(`{}`), Metadata: json.RawMessage(`{}`),
		}, http.StatusCreated)
		var response investmentInstrumentResponse
		require.NoError(t, json.NewDecoder(res.Body).Decode(&response))
		return response
	}
	listed := create("VWRL.AS", "VWRL")
	bare := create("NOSYMBOL", "")

	res := doInvestmentRequest(t, handler, f.sessionCookie, "", http.MethodGet, "/api/v1/search/catalog", nil, http.StatusOK)
	var result searchCatalogResponse
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
	code := map[int64]string{}
	for _, item := range result.Items {
		if item.Kind == "instrument" {
			code[item.ID] = item.Code
		}
	}
	assert.Equal(t, "SAME", code[same.CommodityID])
	assert.Equal(t, "VWRL VWRL.AS", code[listed.CommodityID])
	assert.Equal(t, "NOSYMBOL", code[bare.CommodityID])
}
