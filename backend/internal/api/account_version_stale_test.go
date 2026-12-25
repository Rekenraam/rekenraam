package api

import (
	"database/sql"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/155. The account editor sends
// the whole account, so a form opened before another change put the old values
// back without a word. An update or lifecycle command may name the version it
// was prepared against, and is refused when the account has moved on.

func accountWriteCounts(t *testing.T, database *sql.DB, accountID int64) [2]int {
	t.Helper()
	var counts [2]int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM account_versions WHERE account_id = ?`, accountID).Scan(&counts[0]))
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM audit_events`).Scan(&counts[1]))
	return counts
}

const accountVersionStaleError = `{"error":{"code":"ACCOUNT_VERSION_STALE","message":"account changed after this request was prepared; reload it and try again"}}`

func TestAccountUpdateFromAnOlderVersionIsRefused(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	cookie, csrf, usd := setupAccountAPITest(t, handler)
	usdText := strconvFormatInt(usd)
	opened := createAccountForSession(t, handler, cookie, csrf, `{
		"name":"Everyday","account_class":"asset","account_kind":"checking","default_commodity_id":`+usdText+`
	}`)
	require.Positive(t, opened.VersionID)
	listed := listAccountsForSession(t, handler, cookie, "?q=Everyday")
	require.Len(t, listed.Accounts, 1)
	assert.Equal(t, opened.VersionID, listed.Accounts[0].VersionID)

	// Two tabs opened the same account. The first renames it.
	expected := `"expected_version_id":` + strconvFormatInt(opened.VersionID)
	renamed := patchAccount(t, handler, cookie, csrf, opened.ID, `{
		"name":"Joint","account_class":"asset","account_kind":"checking","default_commodity_id":`+usdText+`,`+expected+`
	}`, http.StatusOK)
	require.NotEqual(t, opened.VersionID, renamed.VersionID)

	// The second changes only the last four digits, but restates the old name.
	stale := `{
		"name":"Everyday","number_last4":"4321","account_class":"asset","account_kind":"checking",
		"default_commodity_id":` + usdText + `,` + expected + `
	}`
	path := "/api/v1/accounts/" + strconvFormatInt(opened.ID)
	before := accountWriteCounts(t, database, opened.ID)
	res := referenceDataRequest(handler, cookie, csrf, http.MethodPatch, path, stale)
	require.Equal(t, http.StatusConflict, res.Code, res.Body.String())
	assert.JSONEq(t, accountVersionStaleError, res.Body.String())
	assert.Equal(t, before, accountWriteCounts(t, database, opened.ID))
	assert.Equal(t, renamed, readAccountForSession(t, handler, cookie, opened.ID))

	// Prepared again from the current version, the same change is applied.
	patchAccount(t, handler, cookie, csrf, opened.ID, `{
		"name":"Joint","number_last4":"4321","account_class":"asset","account_kind":"checking",
		"default_commodity_id":`+usdText+`,"expected_version_id":`+strconvFormatInt(renamed.VersionID)+`
	}`, http.StatusOK)
	current := readAccountForSession(t, handler, cookie, opened.ID)
	assert.Equal(t, "Joint", current.Name)
	assert.Equal(t, "4321", current.NumberLast4)
}

// Being out of date is reported before any rule the older copy would break:
// the owner has to see the change before the rule makes sense.
func TestStaleAccountVersionIsReportedBeforeOtherRefusals(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	cookie, csrf, usd := setupAccountAPITest(t, handler)
	account := createAccountForSession(t, handler, cookie, csrf, `{
		"name":"Everyday","account_class":"asset","account_kind":"checking","default_commodity_id":`+strconvFormatInt(usd)+`
	}`)
	path := "/api/v1/accounts/" + strconvFormatInt(account.ID)
	expected := `{"expected_version_id":` + strconvFormatInt(account.VersionID) + `}`

	mutateAccountWithBody(t, handler, cookie, csrf, http.MethodPost, path+"/close", expected, http.StatusOK)
	before := accountWriteCounts(t, database, account.ID)
	res := referenceDataRequest(handler, cookie, csrf, http.MethodPost, path+"/close", expected)
	require.Equal(t, http.StatusConflict, res.Code, res.Body.String())
	assert.JSONEq(t, accountVersionStaleError, res.Body.String())
	assert.Equal(t, before, accountWriteCounts(t, database, account.ID))
}

func TestAccountLifecycleCommandsRefuseAnOvertakenVersion(t *testing.T) {
	t.Parallel()

	handler, database := newSetupTestHandler(t)
	cookie, csrf, usd := setupAccountAPITest(t, handler)
	usdText := strconvFormatInt(usd)
	account := createAccountForSession(t, handler, cookie, csrf, `{
		"name":"Everyday","account_class":"asset","account_kind":"checking","default_commodity_id":`+usdText+`
	}`)
	path := "/api/v1/accounts/" + strconvFormatInt(account.ID)

	for _, command := range []struct{ name, status string }{
		{"close", "closed"}, {"archive", "archived"}, {"restore", "closed"}, {"reopen", "active"},
	} {
		shown := readAccountForSession(t, handler, cookie, account.ID)
		renamed := patchAccount(t, handler, cookie, csrf, account.ID, `{
			"name":"Before `+command.name+`","account_class":"asset","account_kind":"checking","default_commodity_id":`+usdText+`
		}`, http.StatusOK)

		before := accountWriteCounts(t, database, account.ID)
		res := referenceDataRequest(handler, cookie, csrf, http.MethodPost, path+"/"+command.name, `{"expected_version_id":`+strconvFormatInt(shown.VersionID)+`}`)
		require.Equal(t, http.StatusConflict, res.Code, "%s: %s", command.name, res.Body.String())
		assert.JSONEq(t, accountVersionStaleError, res.Body.String(), command.name)
		assert.Equal(t, before, accountWriteCounts(t, database, account.ID), command.name)
		assert.Equal(t, renamed, readAccountForSession(t, handler, cookie, account.ID), command.name)

		changed := mutateAccountWithBody(t, handler, cookie, csrf, http.MethodPost, path+"/"+command.name, `{"expected_version_id":`+strconvFormatInt(renamed.VersionID)+`}`, http.StatusOK)
		assert.Equal(t, command.status, changed.Status, command.name)
		assert.Equal(t, "Before "+command.name, changed.Name, command.name)
	}
}

// A past correction does not change what the account is today, so a form
// loaded before it still restates today's account and stays valid. It is
// checked against the version it was loaded from, not the one its date names.
func TestExpectedAccountVersionIsTheOneInEffectToday(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	cookie, csrf, usd := setupAccountAPITest(t, handler)
	usdText := strconvFormatInt(usd)
	account := createAccountForSession(t, handler, cookie, csrf, `{
		"name":"First","account_class":"asset","account_kind":"savings",
		"default_commodity_id":`+usdText+`,"opened_on":"2026-01-01","effective_from":"2026-01-01"
	}`)
	shown := patchAccount(t, handler, cookie, csrf, account.ID, `{
		"name":"Second","account_class":"asset","account_kind":"savings",
		"default_commodity_id":`+usdText+`,"effective_from":"2026-06-01"
	}`, http.StatusOK)
	expected := `"expected_version_id":` + strconvFormatInt(shown.VersionID)

	corrected := patchAccount(t, handler, cookie, csrf, account.ID, `{
		"name":"March","account_class":"asset","account_kind":"savings",
		"default_commodity_id":`+usdText+`,"effective_from":"2026-03-01",`+expected+`
	}`, http.StatusOK)
	assert.Equal(t, shown.VersionID, corrected.VersionID, "the response names the version in effect today")

	patchAccount(t, handler, cookie, csrf, account.ID, `{
		"name":"Third","account_class":"asset","account_kind":"savings",
		"default_commodity_id":`+usdText+`,`+expected+`
	}`, http.StatusOK)
}

func TestExpectedAccountVersionIsValidatedAndRefusedOnCreate(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	cookie, csrf, usd := setupAccountAPITest(t, handler)
	usdText := strconvFormatInt(usd)
	account := createAccountForSession(t, handler, cookie, csrf, `{
		"name":"Everyday","account_class":"asset","account_kind":"checking","default_commodity_id":`+usdText+`
	}`)
	path := "/api/v1/accounts/" + strconvFormatInt(account.ID)
	body := func(version string) string {
		return `{"name":"Everyday","account_class":"asset","account_kind":"checking","default_commodity_id":` + usdText + `,"expected_version_id":` + version + `}`
	}
	for _, request := range []struct{ name, method, path, body string }{
		{"zero on update", http.MethodPatch, path, body("0")},
		{"negative on close", http.MethodPost, path + "/close", `{"expected_version_id":-1}`},
		{"any on create", http.MethodPost, "/api/v1/accounts", body(strconvFormatInt(account.VersionID))},
	} {
		res := referenceDataRequest(handler, cookie, csrf, request.method, request.path, request.body)
		require.Equal(t, http.StatusBadRequest, res.Code, "%s: %s", request.name, res.Body.String())
		assert.Contains(t, res.Body.String(), "VALIDATION_FAILED", request.name)
	}
	assert.Equal(t, account, readAccountForSession(t, handler, cookie, account.ID))
}
