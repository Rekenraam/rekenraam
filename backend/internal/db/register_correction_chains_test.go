package db

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/174. Each step down a
// correction chain looks up the corrections of one member by
// transactions_correction_idx, and the final join reaches each member's
// current version by its transaction ID. Searching transactions by book_id
// alone scanned the whole book for every member of the page, which made a
// register page take over a second on the large book.
func TestRegisterCorrectionChainsDescendByCorrectionIndex(t *testing.T) {
	t.Parallel()
	database := newRecurringTestDatabase(t)

	rows, err := database.Query("EXPLAIN QUERY PLAN "+registerCorrectionChainsQuery, 1, "[1, 2]", 1)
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
	plan := strings.Join(details, "\n")

	assert.Contains(t, plan, "SEARCH t USING INDEX transactions_correction_idx (correction_of_transaction_id=?)", plan)
	assert.NotContains(t, plan, "USING INDEX transactions_book_idx (book_id=?)", plan)
	// Only the page's own rows may be scanned: the requested IDs and the two
	// recursive queues. Any other SCAN reads the whole book.
	for _, detail := range details {
		if !strings.HasPrefix(detail, "SCAN ") {
			continue
		}
		assert.Contains(t, []string{"SCAN up", "SCAN down", "SCAN json_each VIRTUAL TABLE INDEX 1:"}, detail, plan)
	}
}
