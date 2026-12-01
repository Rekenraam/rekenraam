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

// TestTransactionEditKeepsItsPayeeSnapshot walks the payee request table of
// https://github.com/Rekenraam/rekenraam/issues/66 through wire JSON. Archiving or
// renaming a payee stops new use; an edit that keeps the transaction's
// assignment keeps its link and recorded name. Explicit `payee_id: null`
// unlinks while keeping a name; omitting both fields clears the payee.
func TestTransactionEditKeepsItsPayeeSnapshot(t *testing.T) {
	t.Parallel()

	handler, _ := newSetupTestHandler(t)
	cookie, csrf, commodityID := setupAccountAPITest(t, handler)
	checking := createLedgerAccount(t, handler, cookie, csrf, "Payee Checking", "asset", "checking", commodityID, 2)
	groceries := createCategoryForSession(t, handler, cookie, csrf, `{"name":"Payee Groceries","category_type":"expense"}`)
	commodity := strconvFormatInt(commodityID)
	id := strconvFormatInt

	create := func(t *testing.T, date, payeeFields string, wantStatus int) transactionResponse {
		return createTransactionForSession(t, handler, cookie, csrf, `{
			"transaction_date":"`+date+`",`+payeeFields+`
			"description":"Weekly groceries",
			"journal_entries":[{
				"entry_date":"`+date+`",
				"postings":[
					{"account_id":`+id(checking.ID)+`,"quantity_value":-10000,"quantity_scale":2,"commodity_id":`+commodity+`},
					{"account_id":`+id(groceries.ID)+`,"quantity_value":10000,"quantity_scale":2,"commodity_id":`+commodity+`}
				]
			}]
		}`, wantStatus)
	}
	// edit is the browser's description change on a kept journal: it restates
	// whatever payee fields it is given and nothing else.
	edit := func(t *testing.T, transactionID int64, payeeFields, description string, wantStatus int) transactionResponse {
		return mutateTransaction(t, handler, cookie, csrf, http.MethodPatch, "/api/v1/transactions/"+id(transactionID), `{
			"transaction_date":"2026-06-07",`+payeeFields+`
			"description":"`+description+`",
			"keep_journal":true
		}`, wantStatus)
	}
	preview := func(t *testing.T, transactionID, versionID int64, payeeFields string, wantStatus int) reconciliationImpactResponse {
		t.Helper()
		body := `{
			"expected_version_id":` + id(versionID) + `,
			"transaction_date":"2026-06-07",` + payeeFields + `
			"description":"Previewed",
			"keep_journal":true
		}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/transactions/"+id(transactionID)+"/reconciliation-impact", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equalf(t, wantStatus, res.Code, "preview body: %s", res.Body.String())
		var impact reconciliationImpactResponse
		if wantStatus == http.StatusOK {
			require.NoError(t, json.NewDecoder(res.Body).Decode(&impact))
		}
		return impact
	}
	assertPayee := func(t *testing.T, transaction transactionResponse, payeeID *int64, name string) {
		t.Helper()
		if payeeID == nil {
			assert.Nil(t, transaction.PayeeID)
		} else if assert.NotNil(t, transaction.PayeeID) {
			assert.Equal(t, *payeeID, *transaction.PayeeID)
		}
		assert.Equal(t, name, transaction.PayeeName)
		read := readTransactionForSession(t, handler, cookie, transaction.ID, http.StatusOK)
		assert.Equal(t, transaction.PayeeID, read.PayeeID, "the response and a reload agree")
		assert.Equal(t, transaction.PayeeName, read.PayeeName, "the response and a reload agree")
	}
	archive := func(t *testing.T, payee payeeResponse) {
		mutatePayee(t, handler, cookie, csrf, http.MethodPost, "/api/v1/payees/"+id(payee.ID)+"/archive", `{"change_reason":"closed"}`, http.StatusOK)
	}
	rename := func(t *testing.T, payee payeeResponse, name string) {
		mutatePayee(t, handler, cookie, csrf, http.MethodPatch, "/api/v1/payees/"+id(payee.ID), `{"name":"`+name+`"}`, http.StatusOK)
	}
	linked := func(payee payeeResponse) string { return `"payee_id":` + id(payee.ID) + `,` }

	t.Run("restating the linked id after a rename keeps the pre-rename name", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Corner Shop"}`)
		transaction := create(t, "2026-06-07", linked(payee), http.StatusCreated)
		rename(t, payee, "Corner Shop BV")

		updated := edit(t, transaction.ID, linked(payee), "After rename", http.StatusOK)
		assert.Equal(t, "After rename", updated.Description)
		assertPayee(t, updated, &payee.ID, "Corner Shop")
	})

	t.Run("restating the linked id after archive keeps both fields", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Albert Heijn"}`)
		transaction := create(t, "2026-06-07", linked(payee), http.StatusCreated)
		archive(t, payee)

		updated := edit(t, transaction.ID, linked(payee), "After archive", http.StatusOK)
		assert.Equal(t, "After archive", updated.Description)
		assertPayee(t, updated, &payee.ID, "Albert Heijn")
	})

	t.Run("a name-only edit repeating the recorded name keeps the archived link", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Fish Market"}`)
		transaction := create(t, "2026-06-07", linked(payee), http.StatusCreated)
		archive(t, payee)

		// No active payee carries the name: this used to store a null id.
		updated := edit(t, transaction.ID, `"payee_name":"  fish   MARKET ",`, "Different capitals", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Fish Market")

		// An active payee now carries the name: the edit used to switch the
		// link to it silently.
		other := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Fish Market"}`)
		require.NotEqual(t, payee.ID, other.ID)
		updated = edit(t, transaction.ID, `"payee_name":"Fish Market",`, "Same name, other payee", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Fish Market")

		// A different name is a change: it follows active-name matching.
		updated = edit(t, transaction.ID, `"payee_name":"Corner Bakery",`, "Other name", http.StatusOK)
		assertPayee(t, updated, nil, "Corner Bakery")
	})

	t.Run("explicit null unlinks and keeps the supplied name as text", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Cheese Stall"}`)
		transaction := create(t, "2026-06-07", linked(payee), http.StatusCreated)

		// The active payee still carries the name; explicit null wins over
		// active-name matching.
		updated := edit(t, transaction.ID, `"payee_id":null,"payee_name":"Cheese Stall",`, "Unlinked", http.StatusOK)
		assertPayee(t, updated, nil, "Cheese Stall")

		// With no existing link, a name-only edit links by active name as before.
		updated = edit(t, transaction.ID, `"payee_name":"Cheese Stall",`, "Relinked by name", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Cheese Stall")

		updated = edit(t, transaction.ID, `"payee_id":null,`, "Cleared by null", http.StatusOK)
		assertPayee(t, updated, nil, "")

		updated = edit(t, transaction.ID, linked(payee), "Linked again", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Cheese Stall")
		updated = edit(t, transaction.ID, ``, "Neither field", http.StatusOK)
		assertPayee(t, updated, nil, "")
	})

	t.Run("a replacement must name an active payee and records its name", func(t *testing.T) {
		original := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Old Butcher"}`)
		replacement := createPayeeForSession(t, handler, cookie, csrf, `{"name":"New Butcher"}`)
		retired := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Retired Butcher"}`)
		transaction := create(t, "2026-06-07", linked(original), http.StatusCreated)
		archive(t, original)
		archive(t, retired)

		updated := edit(t, transaction.ID, linked(replacement), "Replaced", http.StatusOK)
		assertPayee(t, updated, &replacement.ID, "New Butcher")

		// The archived original is now a fresh link again, and so is any other
		// archived payee, whatever the transaction's date.
		edit(t, transaction.ID, linked(original), "Back to the archived one", http.StatusBadRequest)
		edit(t, transaction.ID, linked(retired), "Another archived one", http.StatusBadRequest)
		create(t, "2020-01-01", linked(retired), http.StatusBadRequest)
		create(t, "2026-06-07", linked(retired), http.StatusBadRequest)
		assertPayee(t, readTransactionForSession(t, handler, cookie, transaction.ID, http.StatusOK), &replacement.ID, "New Butcher")
	})

	t.Run("preview and save agree on the reviewed version of a reconciled transaction", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Market Hall"}`)
		other := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Station Kiosk"}`)
		transaction := create(t, "2026-06-08", linked(payee), http.StatusCreated)
		reconciled := reconcilePostingForSession(t, handler, cookie, csrf, checking.ID, commodityID, postingByAccount(t, transaction, checking.ID), "2026-06-30")
		archive(t, payee)
		archive(t, other)
		version := reconciled.VersionID

		// A payee change is not financial: it touches no checkpoint.
		assert.Empty(t, preview(t, transaction.ID, version, linked(payee), http.StatusOK).AffectedCheckpoints, "restated archived id")
		assert.Empty(t, preview(t, transaction.ID, version, `"payee_name":"market hall",`, http.StatusOK).AffectedCheckpoints, "name-only retention")
		assert.Empty(t, preview(t, transaction.ID, version, `"payee_id":null,"payee_name":"Market Hall",`, http.StatusOK).AffectedCheckpoints, "explicit null")
		preview(t, transaction.ID, version, linked(other), http.StatusBadRequest)
		preview(t, transaction.ID, version-1, linked(payee), http.StatusConflict)

		updated := mutateTransaction(t, handler, cookie, csrf, http.MethodPatch, "/api/v1/transactions/"+id(transaction.ID), `{
			"expected_version_id":`+id(version)+`,
			"transaction_date":"2026-06-08",
			"payee_id":`+id(payee.ID)+`,
			"description":"Saved as reviewed",
			"keep_journal":true
		}`, http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Market Hall")
		assert.Equal(t, "reconciled", postingByAccount(t, updated, checking.ID).ReconciliationStatus)

		// The reviewed version is gone; the same body is refused as stale.
		mutateTransaction(t, handler, cookie, csrf, http.MethodPatch, "/api/v1/transactions/"+id(transaction.ID), `{
			"expected_version_id":`+id(version)+`,
			"transaction_date":"2026-06-08",
			"payee_id":null,
			"description":"Stale",
			"keep_journal":true
		}`, http.StatusConflict)
		assertPayee(t, readTransactionForSession(t, handler, cookie, transaction.ID, http.StatusOK), &payee.ID, "Market Hall")
	})
}
