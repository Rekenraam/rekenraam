package db

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/269: a read that stops on an error must not pass for a complete one.
// database/sql closes the rows itself when Next fails, so only rows.Err still
// reports the failure.
func TestBudgetSnapshotReportsATargetReadThatFailsPartway(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, _, currencyID := migratedInvestmentTestDatabase(t)
	repository := NewBudgetRepository(database)
	for range 4 {
		categoryID := createInvestmentTestAccount(t, database, 0)
		_, err := database.ExecContext(ctx, `
			INSERT INTO budget_targets (book_id, category_account_id, commodity_id, period_start,
				quantity_value, quantity_scale, created_at, updated_at, updated_by_user_id, updated_audit_event_id)
			SELECT 1, ?, ?, '2026-01-01', '100', 2, '2026-01-01T09:00:00Z', '2026-01-01T09:00:00Z', 1, MIN(id)
			FROM audit_events`, categoryID, currencyID)
		require.NoError(t, err)
	}
	healthy, err := repository.Snapshot(ctx, 1, "2026-01-01", "2026-01-31")
	require.NoError(t, err)
	require.Len(t, healthy.Targets, 4)

	// A temporary view hides the table on the pool's one connection and raises
	// a SQLite error while the third row is read.
	_, err = database.ExecContext(ctx, `
		CREATE TEMP VIEW budget_targets AS
		SELECT book_id, category_account_id, commodity_id, period_start, quantity_value,
			CASE WHEN id = (SELECT MAX(id) - 1 FROM main.budget_targets)
				THEN abs(-9223372036854775807 - 1) ELSE quantity_scale END AS quantity_scale
		FROM main.budget_targets`)
	require.NoError(t, err)

	partial, err := repository.Snapshot(ctx, 1, "2026-01-01", "2026-01-31")
	require.ErrorContains(t, err, "read budget targets: integer overflow")
	// Two rows arrived first. Without them the error would come from the query
	// itself, and this test would not cover the loop.
	assert.Len(t, partial.Targets, 2)
}
