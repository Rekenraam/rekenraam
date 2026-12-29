package db

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The two accounts newRecurringTestDatabase creates.
const (
	reconciledBookChecking = 1
	reconciledBookSavings  = 2
)

// seedReconciledBook writes a book whose checking account has the given number
// of postings a covering checkpoint links, and of open ones.
//
// The checking account's checkpoints are: 1 voided, 2 active and chained from
// it, 3 invalidated and 4 voided, both chained from 2. So 1 and 2 cover their
// postings, 3 and 4 do not. Checkpoint 5 is the savings account's own, active.
func seedReconciledBook(t testing.TB, covered, open int) *sql.DB {
	t.Helper()
	database := newRecurringTestDatabase(t)
	tx, err := database.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < ?)
		 INSERT INTO transactions (id, book_id, created_at, created_by_user_id, deleted_at)
		 SELECT n, 1, '2026-01-01T00:00:00Z', 1, CASE WHEN n % 41 = 0 THEN '2026-01-02T00:00:00Z' END FROM seq`, []any{covered + open}},
		// Every seventh transaction was edited after it was reconciled. Version
		// 2n is current; version 2n - 1 is the one it replaced.
		{`INSERT INTO transaction_versions (
			id, book_id, transaction_id, version_seq, supersedes_version_id, status, transaction_kind, transaction_date,
			recorded_at, changed_by_user_id, change_reason
		 )
		 SELECT 2 * id - 1, 1, id, 1, NULL, 'posted', 'ordinary', date('2026-01-01', '+' || (id % 300) || ' days'),
			'2026-01-01T00:00:00Z', 1, 'seed'
		 FROM transactions WHERE id % 7 = 0
		 UNION ALL
		 SELECT 2 * id, 1, id, CASE WHEN id % 7 = 0 THEN 2 ELSE 1 END, CASE WHEN id % 7 = 0 THEN 2 * id - 1 END,
			'posted', 'ordinary', date('2026-01-01', '+' || (id % 300) || ' days'),
			'2026-01-01T00:00:00Z', 1, 'seed'
		 FROM transactions`, nil},
		{`INSERT INTO journal_entries (id, book_id, transaction_version_id, entry_seq, entry_date, entry_kind)
		 SELECT id, 1, id, 1, transaction_date, 'ordinary' FROM transaction_versions`, nil},
		{`WITH line(n) AS (VALUES (1), (2))
		 INSERT INTO posting_lines (id, book_id, transaction_id, line_key, created_at, created_by_user_id)
		 SELECT 2 * t.id + line.n, 1, t.id, 'line-' || line.n, '2026-01-01T00:00:00Z', 1 FROM transactions t, line`, nil},
		// Each entry moves money between the two accounts. Every twenty-first
		// transaction's edit swapped them, so a line the checking account's
		// checkpoint links is now a savings posting.
		{`WITH entry AS (
			SELECT id, transaction_id AS n, transaction_id % 21 = 0 AND id % 2 = 0 AS swapped FROM transaction_versions
		 )
		 INSERT INTO posting_versions (
			id, book_id, transaction_version_id, journal_entry_id, posting_line_id, line_seq,
			account_id, quantity_value, quantity_scale, commodity_id, reconciliation_status
		 )
		 SELECT 2 * id, 1, id, id, 2 * n + 1, 1, 1 + swapped, '-100', 2, 1, 'uncleared' FROM entry
		 UNION ALL
		 SELECT 2 * id + 1, 1, id, id, 2 * n + 2, 2, 2 - swapped, '100', 2, 1, 'uncleared' FROM entry`, nil},
		{`INSERT INTO reconciliation_checkpoints (
			id, book_id, account_id, commodity_id, previous_checkpoint_id, status, statement_date, created_at, created_by_user_id
		 ) VALUES
			(1, 1, 1, 1, NULL, 'voided', '2026-12-01', '2026-12-01T00:00:00Z', 1),
			(2, 1, 1, 1, 1, 'active', '2026-12-02', '2026-12-02T00:00:00Z', 1),
			(3, 1, 1, 1, 2, 'invalidated', '2026-12-03', '2026-12-03T00:00:00Z', 1),
			(4, 1, 1, 1, 2, 'voided', '2026-12-04', '2026-12-04T00:00:00Z', 1),
			(5, 1, 2, 1, NULL, 'active', '2026-12-05', '2026-12-05T00:00:00Z', 1)`, nil},
		// A checkpoint links the version it reconciled, the first one. Every
		// tenth covered posting sits on the voided checkpoint 1; of the open
		// ones a fifth is on 3, a fifth on 4 and the rest on none.
		{`WITH link AS (
			SELECT pv.id, pv.account_id, je.entry_date, pv.quantity_value,
				CASE
					WHEN pv.account_id = 2 THEN CASE WHEN tv.transaction_id % 3 = 0 THEN 5 END
					WHEN tv.transaction_id <= ? THEN CASE WHEN tv.transaction_id % 10 = 0 THEN 1 ELSE 2 END
					WHEN tv.transaction_id % 5 = 0 THEN 3
					WHEN tv.transaction_id % 5 = 1 THEN 4
				END AS checkpoint_id
			FROM transaction_versions tv
			JOIN journal_entries je ON je.transaction_version_id = tv.id
			JOIN posting_versions pv ON pv.journal_entry_id = je.id
			WHERE tv.version_seq = 1
		 )
		 INSERT INTO reconciliation_checkpoint_postings (
			checkpoint_id, posting_version_id, book_id, account_id, commodity_id, entry_date, quantity_value, quantity_scale
		 )
		 SELECT checkpoint_id, id, 1, account_id, 1, entry_date, quantity_value, 2 FROM link WHERE checkpoint_id IS NOT NULL`, []any{covered}},
	} {
		_, err := tx.Exec(statement.query, statement.args...)
		require.NoError(t, err, statement.query)
	}
	require.NoError(t, tx.Commit())
	return database
}

type reconciledBookPosting struct {
	id, lineID, accountID, versionSeq int64
	entryDate                         string
	covered                           bool
}

// currentReconciledBookPostings reads the raw rows and decides in Go which
// postings are current and which of them the account's checkpoints cover.
func currentReconciledBookPostings(t *testing.T, database *sql.DB, accountID int64) []reconciledBookPosting {
	t.Helper()
	coveringCheckpoints := map[int64][]int64{reconciledBookChecking: {1, 2}, reconciledBookSavings: {5}}[accountID]

	coveredLines := map[int64]bool{}
	links, err := database.Query(`
		SELECT rcp.checkpoint_id, pv.posting_line_id
		FROM reconciliation_checkpoint_postings rcp JOIN posting_versions pv ON pv.id = rcp.posting_version_id`)
	require.NoError(t, err)
	defer links.Close()
	for links.Next() {
		var checkpointID, lineID int64
		require.NoError(t, links.Scan(&checkpointID, &lineID))
		if slices.Contains(coveringCheckpoints, checkpointID) {
			coveredLines[lineID] = true
		}
	}
	require.NoError(t, links.Err())

	rows, err := database.Query(`
		SELECT pv.id, pv.posting_line_id, pv.account_id, tv.version_seq, je.entry_date
		FROM posting_versions pv
		JOIN journal_entries je ON je.id = pv.journal_entry_id
		JOIN transaction_versions tv ON tv.id = je.transaction_version_id
		JOIN transactions t ON t.id = tv.transaction_id
		WHERE t.deleted_at IS NULL`)
	require.NoError(t, err)
	defer rows.Close()
	byLine := map[int64]reconciledBookPosting{}
	for rows.Next() {
		var posting reconciledBookPosting
		require.NoError(t, rows.Scan(&posting.id, &posting.lineID, &posting.accountID, &posting.versionSeq, &posting.entryDate))
		if byLine[posting.lineID].versionSeq < posting.versionSeq {
			posting.covered = coveredLines[posting.lineID]
			byLine[posting.lineID] = posting
		}
	}
	require.NoError(t, rows.Err())

	var postings []reconciledBookPosting
	for _, posting := range byLine {
		if posting.accountID == accountID {
			postings = append(postings, posting)
		}
	}
	slices.SortFunc(postings, func(a, b reconciledBookPosting) int {
		return cmp.Or(cmp.Compare(a.entryDate, b.entryDate), cmp.Compare(a.id, b.id))
	})
	return postings
}

func reconciledBookSession(accountID int64) ReconciliationSessionRecord {
	return ReconciliationSessionRecord{BookID: 1, AccountID: accountID, CommodityID: 1, StatementDate: "2026-12-31"}
}

// The three reads that ask whether a checkpoint covers a posting agree with
// the raw rows: for active, invalidated and voided checkpoints, a voided one an
// active one is chained from, postings edited after they were reconciled, and
// lines that have since moved to another account.
func TestCoveredPostingsMatchTheRawCheckpointLinks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database := seedReconciledBook(t, 200, 100)

	for name, accountID := range map[string]int64{"checking": reconciledBookChecking, "savings": reconciledBookSavings} {
		t.Run(name, func(t *testing.T) {
			var open, covered []int64
			for _, posting := range currentReconciledBookPostings(t, database, accountID) {
				if posting.covered {
					covered = append(covered, posting.id)
				} else {
					open = append(open, posting.id)
				}
			}
			require.NotEmpty(t, open)
			require.NotEmpty(t, covered)
			session := reconciledBookSession(accountID)

			candidates, err := reconciliationCandidates(ctx, database, session)
			require.NoError(t, err)
			assert.Equal(t, open, postingIDs(candidates))

			selected, err := currentReconciliationPostingsByID(ctx, database, session, open)
			require.NoError(t, err)
			assert.Equal(t, open, postingIDs(selected))
			_, err = currentReconciliationPostingsByID(ctx, database, session, append([]int64{covered[0]}, open...))
			require.ErrorIs(t, err, ErrReconciliationPosting, "one covered posting refuses the selection")

			count, err := checkpointCoveredPostingCount(ctx, database, 1, accountID, append(open, covered...))
			require.NoError(t, err)
			assert.Equal(t, len(covered), count)
		})
	}
}

// statementRecorder keeps the statements a read sends, so a test can explain
// exactly those.
type statementRecorder struct {
	*sql.DB
	queries []string
	args    [][]any
}

func (r *statementRecorder) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.queries, r.args = append(r.queries, query), append(r.args, args)
	return r.DB.QueryContext(ctx, query, args...)
}

func (r *statementRecorder) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	r.queries, r.args = append(r.queries, query), append(r.args, args)
	return r.DB.QueryRowContext(ctx, query, args...)
}

// https://github.com/Rekenraam/rekenraam/issues/349. The covered posting lines
// are read once per statement. A correlated subquery read every one of them for
// each posting it checked, so opening a session cost open postings × reconciled
// postings, inside a write transaction.
func TestCoveredPostingsAreReadOncePerStatement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database := newRecurringTestDatabase(t)
	session := reconciledBookSession(reconciledBookChecking)

	for name, read := range map[string]func(*statementRecorder) error{
		"candidates": func(recorder *statementRecorder) error {
			_, err := reconciliationCandidates(ctx, recorder, session)
			return err
		},
		"selected postings": func(recorder *statementRecorder) error {
			_, err := currentReconciliationPostingsByID(ctx, recorder, session, []int64{1, 2})
			if errors.Is(err, ErrReconciliationPosting) { // the book is empty; only the statement matters
				return nil
			}
			return err
		},
		"covered count": func(recorder *statementRecorder) error {
			_, err := checkpointCoveredPostingCount(ctx, recorder, 1, reconciledBookChecking, []int64{1, 2})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := &statementRecorder{DB: database}
			require.NoError(t, read(recorder))
			require.Len(t, recorder.queries, 1)
			assertCheckpointLinksReadOnce(t, database, recorder.queries[0], recorder.args[0]...)
		})
	}
}

// assertCheckpointLinksReadOnce requires that no step reading the checkpoint
// links (rcp) sits inside a correlated subquery. The current-version view has a
// correlated subquery of its own, an index lookup per transaction, so the plan
// is followed as the tree it is.
func assertCheckpointLinksReadOnce(t *testing.T, database *sql.DB, query string, args ...any) {
	t.Helper()
	rows, err := database.Query("EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer rows.Close()
	type step struct {
		parent int
		detail string
	}
	steps := map[int]step{}
	var plan []string
	for rows.Next() {
		var id, unused int
		var current step
		require.NoError(t, rows.Scan(&id, &current.parent, &unused, &current.detail))
		steps[id] = current
		plan = append(plan, current.detail)
	}
	require.NoError(t, rows.Err())

	reads := 0
	for id, current := range steps {
		if fields := strings.Fields(current.detail); len(fields) < 2 || fields[1] != "rcp" {
			continue
		}
		reads++
		for ; id != 0; id = steps[id].parent {
			assert.NotContains(t, steps[id].detail, "CORRELATED",
				"the checkpoint links are read again for every posting:\n%s", strings.Join(plan, "\n"))
		}
	}
	assert.NotZero(t, reads, "the plan does not read the checkpoint links:\n%s", strings.Join(plan, "\n"))
}

// Reading the candidates of an account with 10,000 reconciled postings and
// over 800 open ones stays under a quarter of a second
// (https://github.com/Rekenraam/rekenraam/issues/349). It runs with the
// large-book measurement, because a wall-clock limit on a loaded runner proves
// nothing. The plan test above guards every push.
func TestReconciledBookCandidatesStayBounded(t *testing.T) {
	t.Parallel()
	if os.Getenv("REKENRAAM_LARGE_BOOK") != "1" {
		t.Skip("reconciled-book measurement runs only with REKENRAAM_LARGE_BOOK=1 (scripts/measure-large-book.sh)")
	}
	ctx := context.Background()
	database := seedReconciledBook(t, 10_000, 800)
	session := reconciledBookSession(reconciledBookChecking)

	started := time.Now()
	candidates, err := reconciliationCandidates(ctx, database, session)
	wall := time.Since(started)
	require.NoError(t, err)
	require.Greater(t, len(candidates), 800)
	t.Logf("reconciliation candidates: open=%d wall=%s", len(candidates), wall.Round(time.Millisecond))
	assert.Less(t, wall, 250*time.Millisecond)

	started = time.Now()
	_, err = currentReconciliationPostingsByID(ctx, database, session, postingIDs(candidates))
	wall = time.Since(started)
	require.NoError(t, err)
	t.Logf("selecting every candidate: wall=%s", wall.Round(time.Millisecond))
	assert.Less(t, wall, 250*time.Millisecond)
}
