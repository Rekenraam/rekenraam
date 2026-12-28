package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/314: four account fields are
// on no screen, and ordinary changes erased them.

// A number a JavaScript client would round.
const keptAccountMetadata = `{"note":"kept","ref":9007199254740993}`

func keptAccountBody(currencyID int64, extra string) string {
	return `{"name":"Broker","account_class":"asset","account_kind":"brokerage","default_commodity_id":` + strconvFormatInt(currencyID) + extra + `}`
}

func createAccountWithKeptFields(t *testing.T, handler http.Handler, cookie *http.Cookie, csrf string, currencyID int64) accountResponse {
	t.Helper()
	return createAccountForSession(t, handler, cookie, csrf, keptAccountBody(currencyID, `,"opened_on":"2020-01-01","effective_from":"2020-01-01",
		"quantity_scale_override":2,"external_ref_hint":"broker-7","metadata":`+keptAccountMetadata+`,"cost_basis_method":"average_cost"`))
}

func changeAccount(t *testing.T, handler http.Handler, cookie *http.Cookie, csrf, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/accounts/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfTokenHeader, csrf)
	setSameOrigin(req)
	req.AddCookie(cookie)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func requireChangedAccount(t *testing.T, res *httptest.ResponseRecorder) accountResponse {
	t.Helper()
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var account accountResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&account))
	return account
}

func assertKeptFields(t *testing.T, account accountResponse, step string) {
	t.Helper()
	if assert.NotNil(t, account.QuantityScaleOverride, step) {
		assert.Equal(t, 2, *account.QuantityScaleOverride, step)
	}
	assert.Equal(t, "broker-7", account.ExternalRefHint, step)
	assert.Equal(t, keptAccountMetadata, string(account.Metadata), step)
	assert.Equal(t, "average_cost", account.CostBasisMethod, step)
}

func TestAccountLifecycleKeepsFieldsNoScreenShows(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, currencyID := setupAccountAPITest(t, handler)
	account := createAccountWithKeptFields(t, handler, cookie, csrf, currencyID)
	assertKeptFields(t, account, "create")
	for _, command := range []string{"close", "archive", "restore", "reopen"} {
		changed := requireChangedAccount(t, changeAccount(t, handler, cookie, csrf, http.MethodPost, strconvFormatInt(account.ID)+"/"+command, `{}`))
		assertKeptFields(t, changed, command)
	}
}

func TestCreateAccountReadsNullAsNotSet(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, currencyID := setupAccountAPITest(t, handler)
	account := createAccountForSession(t, handler, cookie, csrf, keptAccountBody(currencyID,
		`,"quantity_scale_override":null,"external_ref_hint":null,"metadata":null,"cost_basis_method":null`))
	assert.Nil(t, account.QuantityScaleOverride)
	assert.Empty(t, account.ExternalRefHint)
	assert.Equal(t, "{}", string(account.Metadata))
	assert.Empty(t, account.CostBasisMethod)
}

func TestUpdateAccountKeepsOmittedFieldsNoScreenShows(t *testing.T) {
	t.Parallel()
	handler, _ := newSetupTestHandler(t)
	cookie, csrf, currencyID := setupAccountAPITest(t, handler)
	account := createAccountWithKeptFields(t, handler, cookie, csrf, currencyID)
	path := strconvFormatInt(account.ID)

	renamed := requireChangedAccount(t, changeAccount(t, handler, cookie, csrf, http.MethodPatch, path,
		strings.Replace(keptAccountBody(currencyID, ""), "Broker", "Renamed", 1)))
	assert.Equal(t, "Renamed", renamed.Name)
	assertKeptFields(t, renamed, "rename")

	// Each field is cleared on its own by null, and the others stay.
	for _, field := range []string{"quantity_scale_override", "external_ref_hint", "metadata", "cost_basis_method"} {
		var before, after map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(changeAccount(t, handler, cookie, csrf, http.MethodPatch, path, keptAccountBody(currencyID, "")).Body.Bytes(), &before))
		require.Contains(t, before, field)
		cleared := changeAccount(t, handler, cookie, csrf, http.MethodPatch, path, keptAccountBody(currencyID, `,"`+field+`":null`))
		require.Equal(t, http.StatusOK, cleared.Code, "%s: %s", field, cleared.Body.String())
		require.NoError(t, json.Unmarshal(cleared.Body.Bytes(), &after))
		for _, other := range []string{"quantity_scale_override", "external_ref_hint", "metadata", "cost_basis_method"} {
			switch {
			case other != field:
				assert.Equal(t, string(before[other]), string(after[other]), "clearing %s changed %s", field, other)
			case other == "metadata":
				assert.Equal(t, "{}", string(after[other]))
			default:
				assert.NotContains(t, after, other)
			}
		}
	}
}
