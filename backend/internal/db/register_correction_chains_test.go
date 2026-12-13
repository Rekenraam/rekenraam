package db

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/174. A register page's
// correction-chain reads cost what the page's chains cost, not what the book
// or the account costs. Each step down a chain looks up the corrections of one
// member by transactions_correction_idx, the final join reaches each member's
// current version by its transaction ID, and the member postings start from
// the member IDs. Searching transactions by book_id alone scanned the whole
// book for every member, which made a register page take over a second on the
// large book. Starting the member postings from posting_versions_account_idx
// walked the account's whole posting history (review of #176).
func TestRegisterCorrectionChainsDescendByCorrectionIndex(t *testing.T) {
	t.Parallel()
	database := newRecurringTestDatabase(t)

	t.Run("chains", func(t *testing.T) {
		details := explainQueryPlan(t, database, registerCorrectionChainsQuery, 1, "[1, 2]", 1)
		plan := strings.Join(details, "\n")
		assert.Contains(t, plan, "SEARCH t USING INDEX transactions_correction_idx (correction_of_transaction_id=?)", plan)
		assert.Contains(t, plan, "SEARCH tv USING INDEX sqlite_autoindex_transaction_versions_1 (transaction_id=?)", plan)
		// Only the page's own rows may be scanned: the requested IDs and the
		// two recursive queues. Any other SCAN reads the whole book.
		assertPlanStaysOnPageRows(t, details, "SCAN up", "SCAN down", "SCAN json_each VIRTUAL TABLE INDEX 1:")
	})

	t.Run("member postings", func(t *testing.T) {
		details := explainQueryPlan(t, database, registerCorrectionMemberPostingsQuery, "[1, 2]", 1, 1)
		plan := strings.Join(details, "\n")
		// The member IDs drive the read: each member's current version is
		// found by its transaction ID, never among the book's versions.
		require.NotEmpty(t, details)
		assert.Equal(t, "SCAN member VIRTUAL TABLE INDEX 1:", details[0], plan)
		assert.Contains(t, plan, "SEARCH tv USING INDEX sqlite_autoindex_transaction_versions_1 (transaction_id=?)", plan)
		assert.Contains(t, plan, "SEARCH pv USING INDEX posting_versions_line_once_per_version_idx (transaction_version_id=?)", plan)
		assert.NotContains(t, plan, "posting_versions_account_idx", plan)
		// Only the member IDs may be scanned; a scan of postings, versions or
		// journal entries reads the account's or the book's whole history.
		assertPlanStaysOnPageRows(t, details, "SCAN member VIRTUAL TABLE INDEX 1:")
	})
}

// explainQueryPlan returns the detail column of EXPLAIN QUERY PLAN for query.
func explainQueryPlan(t *testing.T, database *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := database.Query("EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	var details []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	return details
}

// assertPlanStaysOnPageRows fails on any SCAN step of a plan that is not
// allowed, and on any search by book_id alone, which reads the whole book
// through an index (review of #176).
func assertPlanStaysOnPageRows(t *testing.T, details []string, allowed ...string) {
	t.Helper()
	for _, detail := range details {
		if strings.HasPrefix(detail, "SCAN ") {
			assert.Contains(t, allowed, detail, strings.Join(details, "\n"))
		}
		if strings.HasPrefix(detail, "SEARCH ") {
			assert.NotContains(t, detail, "(book_id=?)", strings.Join(details, "\n"))
		}
	}
}
