package db

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// staleFacts is what a checkpoint snapshots of a posting, with its position in
// the account's day.
type staleFacts struct {
	account, commodity int64
	date, value        string
	scale              int
	daySequence        int64
}

// stalePostingCase is one reconciled posting and what happened to it later.
type stalePostingCase struct {
	name       string
	reconciled staleFacts
	edited     *staleFacts // the current version's posting, when it was edited
	status     string      // the current version's status
	replaced   bool        // the current version has the same posting on a new line
	deleted    bool
	stale      bool
}

// stalePostingCases has one case per reason a posting is stale, each differing
// from a current one in that reason alone. Every checkpoint's boundary is
// 2026-02-10, day sequence 5.
func stalePostingCases() []stalePostingCase {
	onBoundary := staleFacts{account: 1, commodity: 1, date: "2026-02-10", value: "-100", scale: 2, daySequence: 5}
	change := func(apply func(*staleFacts)) *staleFacts {
		facts := onBoundary
		apply(&facts)
		return &facts
	}
	dayBefore := *change(func(f *staleFacts) { f.date, f.daySequence = "2026-02-09", 9 })
	dayAfter := *change(func(f *staleFacts) { f.date, f.daySequence = "2026-02-11", 1 })

	return []stalePostingCase{
		{name: "unchanged on the boundary", reconciled: onBoundary, status: "posted"},
		{name: "unchanged before the statement date", reconciled: dayBefore, status: "posted"},
		{name: "new version with the same facts", reconciled: onBoundary, edited: &onBoundary, status: "posted"},
		{name: "voided", reconciled: onBoundary, edited: &onBoundary, status: "voided", stale: true},
		{name: "deleted", reconciled: onBoundary, status: "posted", deleted: true, stale: true},
		{name: "line replaced by an identical one", reconciled: onBoundary, edited: &onBoundary, status: "posted", replaced: true, stale: true},
		{name: "moved past the boundary", reconciled: onBoundary, edited: change(func(f *staleFacts) { f.daySequence = 6 }), status: "posted", stale: true},
		{name: "dated after the statement", reconciled: dayAfter, status: "posted", stale: true},
		{name: "changed account", reconciled: onBoundary, edited: change(func(f *staleFacts) { f.account = 2 }), status: "posted", stale: true},
		{name: "changed commodity", reconciled: onBoundary, edited: change(func(f *staleFacts) { f.commodity = 2 }), status: "posted", stale: true},
		{name: "changed date", reconciled: onBoundary, edited: change(func(f *staleFacts) { f.date = "2026-02-09" }), status: "posted", stale: true},
		{name: "changed quantity", reconciled: onBoundary, edited: change(func(f *staleFacts) { f.value = "-200" }), status: "posted", stale: true},
		{name: "changed quantity scale", reconciled: onBoundary, edited: change(func(f *staleFacts) { f.scale = 1 }), status: "posted", stale: true},
	}
}

// seedStalePostingBook gives case i its own transaction, posting line and
// active checkpoint, all with id i+1. Version 2i+1 was reconciled; version 2i+2
// replaced it where the case was edited.
func seedStalePostingBook(t *testing.T, cases []stalePostingCase) *sql.DB {
	t.Helper()
	database := newRecurringTestDatabase(t)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := database.Exec(query, args...)
		require.NoError(t, err, query)
	}
	exec(`INSERT INTO commodities (id, book_id, code, kind, is_builtin, created_at, created_by_user_id)
		VALUES (2, 1, 'USD', 'currency', 1, '2026-01-01T00:00:00Z', 1)`)
	exec(`INSERT INTO commodity_versions (
			commodity_id, version_seq, effective_from, recorded_at, changed_by_user_id, change_reason,
			status, symbol, display_symbol, name, standard_scale, max_quantity_scale
		) VALUES (2, 1, '2026-01-01', '2026-01-01T00:00:00Z', 1, 'seed', 'active', '$', '$', 'US dollar', 2, 2)`)

	for index, test := range cases {
		id := int64(index + 1)
		insertVersion := func(versionID, seq int64, supersedes any, status string, facts staleFacts, lineID int64) {
			t.Helper()
			exec(`INSERT INTO transaction_versions (
					id, book_id, transaction_id, version_seq, supersedes_version_id, status, transaction_kind, transaction_date,
					recorded_at, changed_by_user_id, change_reason
				) VALUES (?, 1, ?, ?, ?, ?, 'ordinary', ?, '2026-03-01T00:00:00Z', 1, 'seed')`,
				versionID, id, seq, supersedes, status, facts.date)
			exec(`INSERT INTO journal_entries (id, book_id, transaction_version_id, entry_seq, entry_date, entry_kind)
				VALUES (?, 1, ?, 1, ?, 'ordinary')`, versionID, versionID, facts.date)
			exec(`INSERT INTO posting_versions (
					id, book_id, transaction_version_id, journal_entry_id, posting_line_id, line_seq, account_id,
					quantity_value, quantity_scale, commodity_id, reconciliation_status, account_day_sequence
				) VALUES (?, 1, ?, ?, ?, 1, ?, ?, ?, ?, 'reconciled', ?)`,
				versionID, versionID, versionID, lineID, facts.account, facts.value, facts.scale, facts.commodity, facts.daySequence)
		}

		exec(`INSERT INTO transactions (id, book_id, created_at, created_by_user_id) VALUES (?, 1, '2026-01-01T00:00:00Z', 1)`, id)
		replacementLineID := id + 1000
		exec(`INSERT INTO posting_lines (id, book_id, transaction_id, line_key, created_at, created_by_user_id)
			VALUES (?, 1, ?, 'line-1', '2026-01-01T00:00:00Z', 1), (?, 1, ?, 'line-2', '2026-01-01T00:00:00Z', 1)`,
			id, id, replacementLineID, id)
		reconciledID := 2*id - 1
		insertVersion(reconciledID, 1, nil, "posted", test.reconciled, id)
		if test.edited != nil {
			lineID := id
			if test.replaced {
				lineID = replacementLineID
			}
			insertVersion(2*id, 2, reconciledID, test.status, *test.edited, lineID)
		}
		if test.deleted {
			exec(`UPDATE transactions SET deleted_at = '2026-03-01T00:00:00Z' WHERE id = ?`, id)
		}

		exec(`INSERT INTO reconciliation_checkpoints (
				id, book_id, account_id, commodity_id, status, statement_date, statement_account_sequence, created_at, created_by_user_id
			) VALUES (?, 1, 1, 1, 'active', '2026-02-10', 5, '2026-02-10T00:00:00Z', 1)`, id)
		exec(`INSERT INTO reconciliation_checkpoint_postings (
				checkpoint_id, posting_version_id, book_id, account_id, commodity_id, entry_date, quantity_value, quantity_scale
			) VALUES (?, ?, 1, ?, ?, ?, ?, ?)`,
			id, reconciledID, test.reconciled.account, test.reconciled.commodity, test.reconciled.date,
			test.reconciled.value, test.reconciled.scale)
	}
	return database
}

// The self-check reports a reconciled posting that is no longer what its
// checkpoint recorded, for each way that can happen, and leaves an unchanged
// one alone. Each condition of checkpointPostingsQuery has a case that only it
// decides, so dropping one fails here.
func TestSelfCheckFindsEveryKindOfStaleCheckpointPosting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := stalePostingCases()
	database := seedStalePostingBook(t, cases)

	transaction, err := database.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = transaction.Rollback() }()
	checkpoints, err := new(SelfCheckRepository).SelfCheckActiveCheckpoints(ctx, transaction, 1)
	require.NoError(t, err)
	require.Len(t, checkpoints, len(cases))

	for index, test := range cases {
		checkpoint := checkpoints[index]
		require.Equal(t, int64(index+1), checkpoint.CheckpointID)
		assert.Equal(t, int64(1), checkpoint.PostingCount, test.name)
		assert.Equal(t, test.stale, checkpoint.StalePostingCount == 1, test.name)
	}
}
