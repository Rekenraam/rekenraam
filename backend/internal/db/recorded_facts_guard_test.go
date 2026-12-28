package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rekenraam/backend/migrations"
)

// recordedFactTable names what may still change on a row that records what
// happened (https://github.com/Rekenraam/rekenraam/issues/339). Every column
// that is not named here must be refused, so a column added later fails the
// tests below until migration 0023's guard covers it or it is listed.
type recordedFactTable struct {
	name string
	// row selects one stored row that is still open to its allowed change.
	row string
	// changes are the allowed ones, each of which ends the row's open state.
	// Empty means the row never changes.
	changes []recordedFactChange
	// reopen undoes the change again. Only a soft-delete has one.
	reopen *recordedFactChange
	// endsAlone is the column that is itself an allowed change: a price with a
	// void time is voided. Setting it ends the row.
	endsAlone string
	// updateRefusal and deleteRefusal are the guards' messages.
	updateRefusal string
	deleteRefusal string
}

type recordedFactChange struct {
	name    string
	set     string
	columns []string
}

func recordedFactTables() []recordedFactTable {
	appendOnly := func(name string, row string) recordedFactTable {
		message := name + " rows are append-only"
		return recordedFactTable{name: name, row: row, updateRefusal: message, deleteRefusal: message}
	}
	return []recordedFactTable{
		appendOnly("audit_events", "id = (SELECT MIN(id) FROM audit_events)"),
		appendOnly("reconciliation_checkpoint_postings", "rowid = (SELECT MIN(rowid) FROM reconciliation_checkpoint_postings)"),
		appendOnly("account_budget_treatment_versions", "id = (SELECT MIN(id) FROM account_budget_treatment_versions)"),
		appendOnly("import_commit_identities", "id = (SELECT MIN(id) FROM import_commit_identities)"),
		{
			name: "reconciliation_checkpoints",
			row:  "id = (SELECT MIN(id) FROM reconciliation_checkpoints)",
			changes: []recordedFactChange{
				{
					name:    "void",
					set:     "status = 'voided', voided_at = '2026-12-01T00:00:00Z', voided_by_user_id = 1, void_reason = 'wrong statement', voided_audit_event_id = 1",
					columns: []string{"status", "voided_at", "voided_by_user_id", "void_reason", "voided_audit_event_id"},
				},
				{
					name:    "invalidate",
					set:     "status = 'invalidated', invalidated_at = '2026-12-01T00:00:00Z', invalidated_by_user_id = 1, invalidation_reason = 'edited', invalidated_audit_event_id = 1",
					columns: []string{"status", "invalidated_at", "invalidated_by_user_id", "invalidation_reason", "invalidated_audit_event_id"},
				},
			},
			updateRefusal: "reconciliation_checkpoints rows change only once, when an active checkpoint is voided or invalidated",
			deleteRefusal: "reconciliation_checkpoints rows are append-only",
		},
		{
			name: "price_observations",
			row:  "id = (SELECT MIN(id) FROM price_observations WHERE voided_at IS NULL)",
			changes: []recordedFactChange{{
				name:    "void",
				set:     "voided_at = '2026-12-01T00:00:00Z', voided_by_user_id = 1, void_reason = 'wrong price', voided_audit_event_id = 1",
				columns: []string{"voided_at", "voided_by_user_id", "void_reason", "voided_audit_event_id"},
			}},
			endsAlone:     "voided_at",
			updateRefusal: "price_observations rows change only once, when a live price is voided",
			deleteRefusal: "price_observations rows are append-only",
		},
		{
			name:          "posting_lines",
			row:           "id = (SELECT MIN(id) FROM posting_lines)",
			updateRefusal: "posting_lines rows never change",
			deleteRefusal: "posting_lines rows leave only with a draft",
		},
		{
			name: "transactions",
			row:  "id = (SELECT MIN(transaction_id) FROM transaction_versions WHERE status = 'posted')",
			changes: []recordedFactChange{{
				name:    "soft-delete",
				set:     "deleted_at = '2026-12-01T00:00:00Z', deleted_by_user_id = 1, deleted_audit_event_id = 1, delete_reason = 'duplicate'",
				columns: []string{"deleted_at", "deleted_by_user_id", "deleted_audit_event_id", "delete_reason"},
			}},
			reopen:        &recordedFactChange{name: "restore", set: "deleted_at = NULL", columns: []string{"deleted_at"}},
			endsAlone:     "deleted_at",
			updateRefusal: "transactions rows change only when they are soft-deleted or restored",
			deleteRefusal: "transactions rows leave only with a draft",
		},
	}
}

// recordedFactsDatabase holds one row of every guarded table, written before
// the guards existed and then upgraded to the latest schema.
func recordedFactsDatabase(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	database := openTestDatabase(t)
	provider, err := goose.NewProvider(goose.DialectSQLite3, database, migrations.FS)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 16)
	require.NoError(t, err)
	seed, err := os.ReadFile(filepath.Join("testdata", "household_0016_seed.sql"))
	require.NoError(t, err)
	loadReleaseSeed(t, database, seed)
	_, err = provider.UpTo(ctx, 22)
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, `
		INSERT INTO account_budget_treatment_versions (
			account_id, version_seq, effective_from, treatment, recorded_at, changed_by_user_id, change_reason, change_audit_event_id
		) VALUES ((SELECT MIN(id) FROM accounts), 1, '2026-06-01', 'on_budget', '2026-06-01T00:00:00Z', 1, 'opened', 1)`)
	require.NoError(t, err)

	// Compare the columns that existed before the upgrade: a later migration
	// may add one, and that loses nothing.
	before, columns := map[string][]string{}, map[string][]string{}
	for _, table := range recordedFactTables() {
		columns[table.name] = recordedFactColumns(t, database, table.name)
		before[table.name] = recordedFactRows(t, database, table.name, columns[table.name])
		require.NotEmpty(t, before[table.name], "the seed must hold a %s row", table.name)
	}
	require.NoError(t, Migrate(ctx, database))
	for _, table := range recordedFactTables() {
		require.Equal(t, before[table.name], recordedFactRows(t, database, table.name, columns[table.name]), "the upgrade must keep %s as written", table.name)
	}
	return database
}

func recordedFactRows(t *testing.T, database rowsQueryer, table string, columns []string) []string {
	t.Helper()
	quoted := make([]string, len(columns))
	for index, column := range columns {
		quoted[index] = "quote(" + column + ")"
	}
	rows, err := database.QueryContext(context.Background(), "SELECT "+strings.Join(quoted, " || ',' || ")+" FROM "+table+" ORDER BY rowid")
	require.NoError(t, err)
	defer rows.Close()
	var result []string
	for rows.Next() {
		var row string
		require.NoError(t, rows.Scan(&row))
		result = append(result, row)
	}
	require.NoError(t, rows.Err())
	return result
}

func recordedFactColumns(t *testing.T, database rowsQueryer, table string) []string {
	t.Helper()
	rows, err := database.QueryContext(context.Background(), "SELECT name FROM pragma_table_info(?) ORDER BY cid", table)
	require.NoError(t, err)
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var column string
		require.NoError(t, rows.Scan(&column))
		columns = append(columns, column)
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, columns)
	return columns
}

// The column's own type decides which of the two makes a different value.
func differentValue(column string) string {
	return fmt.Sprintf("CASE typeof(%[1]s) WHEN 'integer' THEN %[1]s + 1000 WHEN 'null' THEN 1000 ELSE %[1]s || 'x' END", column)
}

func TestRecordedFactsRefuseEveryChangeButTheNamedOnes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database := recordedFactsDatabase(t)
	// The guards must hold on their own: foreign keys are a setting of each
	// connection, and a manual command may run with them off.
	database.SetMaxOpenConns(1)
	_, err := database.ExecContext(ctx, "PRAGMA foreign_keys = OFF")
	require.NoError(t, err)
	foreignKeysOff := func() {
		var enabled int
		require.NoError(t, database.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enabled))
		require.Zero(t, enabled, "a new connection would turn foreign keys on again")
	}
	foreignKeysOff()

	for _, table := range recordedFactTables() {
		columns := recordedFactColumns(t, database, table.name)
		// Each attempt runs in its own transaction that is always rolled back.
		// The guard's own message is asserted: a CHECK or a foreign key that
		// happens to refuse the probe is not the guard.
		attempt := func(t *testing.T, refusal string, prepare []string, statement string) {
			t.Helper()
			tx, err := database.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback()) }()
			for _, change := range prepare {
				_, err := tx.ExecContext(ctx, change)
				require.NoError(t, err, change)
			}
			before := recordedFactRows(t, tx, table.name, columns)
			result, err := tx.ExecContext(ctx, statement)
			if refusal != "" {
				assert.ErrorContains(t, err, refusal, statement)
				assert.Equal(t, before, recordedFactRows(t, tx, table.name, columns), statement)
				return
			}
			require.NoError(t, err, statement)
			changed, err := result.RowsAffected()
			require.NoError(t, err)
			assert.EqualValues(t, 1, changed, statement)
		}
		update := func(set string) string {
			return "UPDATE " + table.name + " SET " + set + " WHERE " + table.row
		}

		t.Run(table.name, func(t *testing.T) {
			// rowid is the id under another name, which UPDATE OF id misses.
			for _, column := range append(slices.Clone(columns), "rowid") {
				// Alone, no column may change.
				if column != table.endsAlone {
					attempt(t, table.updateRefusal, nil, update(column+" = "+differentValue(column)))
				}
				// Nor may it change together with an allowed change.
				for _, change := range table.changes {
					if !slices.Contains(change.columns, column) {
						attempt(t, table.updateRefusal, nil, update(change.set+", "+column+" = "+differentValue(column)))
					}
				}
			}
			for _, change := range table.changes {
				attempt(t, "", nil, update(change.set))
				// An ended row is closed: no second ending, and who ended it,
				// when and why stay as recorded.
				ended := []string{update(change.set)}
				row := strings.ReplaceAll(table.row, " WHERE voided_at IS NULL", "")
				updateEnded := func(set string) string {
					return "UPDATE " + table.name + " SET " + set + " WHERE " + row
				}
				for _, column := range columns {
					attempt(t, table.updateRefusal, ended, updateEnded(column+" = "+differentValue(column)))
				}
				for _, second := range table.changes {
					attempt(t, table.updateRefusal, ended, updateEnded(second.set))
				}
				if table.reopen == nil {
					continue
				}
				attempt(t, "", ended, updateEnded(table.reopen.set))
				reopened := append(slices.Clone(ended), updateEnded(table.reopen.set))
				for _, column := range columns {
					if !slices.Contains(table.reopen.columns, column) {
						attempt(t, table.updateRefusal, ended, updateEnded(table.reopen.set+", "+column+" = "+differentValue(column)))
						attempt(t, table.updateRefusal, reopened, updateEnded(column+" = "+differentValue(column)))
					}
				}
				attempt(t, "", reopened, updateEnded(change.set))
			}
			attempt(t, table.deleteRefusal, nil, "DELETE FROM "+table.name+" WHERE "+table.row)
		})
	}
	foreignKeysOff()

	// Reopening is the change that would restore trust nobody gave.
	for _, reopen := range []struct{ name, end, statement, refusal string }{
		{
			name: "voided checkpoint", refusal: "reconciliation_checkpoints rows change only once",
			end:       "UPDATE reconciliation_checkpoints SET status = 'voided', voided_at = '2026-12-01T00:00:00Z'",
			statement: "UPDATE reconciliation_checkpoints SET status = 'active'",
		},
		{
			name: "invalidated checkpoint", refusal: "reconciliation_checkpoints rows change only once",
			end:       "UPDATE reconciliation_checkpoints SET status = 'invalidated', invalidated_at = '2026-12-01T00:00:00Z'",
			statement: "UPDATE reconciliation_checkpoints SET status = 'active', invalidated_at = NULL",
		},
		{
			name: "voided price", refusal: "price_observations rows change only once",
			end:       "UPDATE price_observations SET voided_at = '2026-12-01T00:00:00Z' WHERE voided_at IS NULL",
			statement: "UPDATE price_observations SET voided_at = NULL",
		},
	} {
		t.Run("reopen a "+reopen.name, func(t *testing.T) {
			tx, err := database.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback()) }()
			_, err = tx.ExecContext(ctx, reopen.end)
			require.NoError(t, err)
			_, err = tx.ExecContext(ctx, reopen.statement)
			require.ErrorContains(t, err, reopen.refusal)
		})
	}
}
