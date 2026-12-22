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
// https://github.com/Rekenraam/rekenraam/issues/66 through wire JSON. An edit
// that keeps the transaction's assignment keeps its link and recorded name
// after the payee is renamed; a fresh link records the current name. Explicit `payee_id: null`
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

	t.Run("a name-only edit repeating the recorded name keeps the renamed link", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Fish Market"}`)
		transaction := create(t, "2026-06-07", linked(payee), http.StatusCreated)
		rename(t, payee, "Fish Market BV")

		// No payee carries the recorded name: this used to store a null id.
		updated := edit(t, transaction.ID, `"payee_name":"  fish   MARKET ",`, "Different capitals", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Fish Market")

		// Another payee now carries the name: the edit used to switch the link
		// to it silently.
		other := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Fish Market"}`)
		require.NotEqual(t, payee.ID, other.ID)
		updated = edit(t, transaction.ID, `"payee_name":"Fish Market",`, "Same name, other payee", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Fish Market")

		// A different name is a change: it follows name matching.
		updated = edit(t, transaction.ID, `"payee_name":"Corner Bakery",`, "Other name", http.StatusOK)
		assertPayee(t, updated, nil, "Corner Bakery")
	})

	// A correction used to be refused once the original's payee was archived
	// (https://github.com/Rekenraam/rekenraam/issues/110).
	t.Run("a correction keeps the link and records the current name", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Flower Stall"}`)
		original := create(t, "2026-06-07", linked(payee), http.StatusCreated)
		rename(t, payee, "Flower Stall BV")

		correction := mutateTransaction(t, handler, cookie, csrf, http.MethodPost, "/api/v1/transactions/"+id(original.ID)+"/correct", `{
			"transaction_date":"2026-06-07",`+linked(payee)+`
			"description":"Corrected",
			"journal_entries":[{
				"entry_date":"2026-06-07",
				"postings":[
					{"account_id":`+id(checking.ID)+`,"quantity_value":-9000,"quantity_scale":2,"commodity_id":`+commodity+`},
					{"account_id":`+id(groceries.ID)+`,"quantity_value":9000,"quantity_scale":2,"commodity_id":`+commodity+`}
				]
			}]
		}`, http.StatusCreated)
		assertPayee(t, correction, &payee.ID, "Flower Stall BV")
		assertPayee(t, readTransactionForSession(t, handler, cookie, original.ID, http.StatusOK), &payee.ID, "Flower Stall")
	})

	t.Run("explicit null unlinks and keeps the supplied name as text", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Cheese Stall"}`)
		transaction := create(t, "2026-06-07", linked(payee), http.StatusCreated)

		// The payee still carries the name; explicit null wins over name
		// matching.
		updated := edit(t, transaction.ID, `"payee_id":null,"payee_name":"Cheese Stall",`, "Unlinked", http.StatusOK)
		assertPayee(t, updated, nil, "Cheese Stall")

		// With no existing link, a name-only edit links by name as before.
		updated = edit(t, transaction.ID, `"payee_name":"Cheese Stall",`, "Relinked by name", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Cheese Stall")

		updated = edit(t, transaction.ID, `"payee_id":null,`, "Cleared by null", http.StatusOK)
		assertPayee(t, updated, nil, "")

		updated = edit(t, transaction.ID, linked(payee), "Linked again", http.StatusOK)
		assertPayee(t, updated, &payee.ID, "Cheese Stall")
		updated = edit(t, transaction.ID, ``, "Neither field", http.StatusOK)
		assertPayee(t, updated, nil, "")
	})

	t.Run("a replacement may name any payee and records its current name", func(t *testing.T) {
		original := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Old Butcher"}`)
		replacement := createPayeeForSession(t, handler, cookie, csrf, `{"name":"New Butcher"}`)
		transaction := create(t, "2026-06-07", linked(original), http.StatusCreated)
		rename(t, original, "Old Butcher BV")

		updated := edit(t, transaction.ID, linked(replacement), "Replaced", http.StatusOK)
		assertPayee(t, updated, &replacement.ID, "New Butcher")
		edit(t, transaction.ID, `"payee_id":999999,`, "No such payee", http.StatusBadRequest)

		// The original is now a fresh link again.
		updated = edit(t, transaction.ID, linked(original), "Back to the first one", http.StatusOK)
		assertPayee(t, updated, &original.ID, "Old Butcher BV")
	})

	t.Run("preview and save agree on the reviewed version of a reconciled transaction", func(t *testing.T) {
		payee := createPayeeForSession(t, handler, cookie, csrf, `{"name":"Market Hall"}`)
		transaction := create(t, "2026-06-08", linked(payee), http.StatusCreated)
		reconciled := reconcilePostingForSession(t, handler, cookie, csrf, checking.ID, commodityID, postingByAccount(t, transaction, checking.ID), "2026-06-30")
		rename(t, payee, "Market Hall BV")
		version := reconciled.VersionID

		// A payee change is not financial: it touches no checkpoint.
		assert.Empty(t, preview(t, transaction.ID, version, linked(payee), http.StatusOK).AffectedCheckpoints, "restated id")
		assert.Empty(t, preview(t, transaction.ID, version, `"payee_name":"market hall",`, http.StatusOK).AffectedCheckpoints, "name-only retention")
		assert.Empty(t, preview(t, transaction.ID, version, `"payee_id":null,"payee_name":"Market Hall",`, http.StatusOK).AffectedCheckpoints, "explicit null")
		preview(t, transaction.ID, version, `"payee_id":999999,`, http.StatusBadRequest)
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
