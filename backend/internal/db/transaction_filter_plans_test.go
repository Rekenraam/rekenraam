package db

import (
	"cmp"
	"context"
	"database/sql"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The accounts of the few-account book. A category is an account whose kind is
// its class, so the filters read both through the same postings.
const (
	fewAccountChecking     = 100
	fewAccountSavings      = 101 // one transaction in twenty
	fewAccountFirstExpense = 102 // eighteen expense categories
	fewAccountSalary       = 120
	fewAccountReclassified = 121 // an expense until 2027, income from then on
	fewAccountFiltered     = 105 // the expense category the tests filter by
)

// seedFewAccountBook writes a book whose postings sit on two asset accounts and
// twenty categories, as one person's book does. The large book of package app
// spreads them over 3,020 accounts, so a clause that walks one account's whole
// posting history costs little there
// (https://github.com/Rekenraam/rekenraam/issues/338).
//
// The rows cover what a filter has to tell apart: superseded versions, drafts,
// voided and deleted transactions, second entries dated weeks after the first,
// and a category that changes class.
func seedFewAccountBook(t testing.TB, transactions int) *sql.DB {
	t.Helper()
	database := newRecurringTestDatabase(t)
	tx, err := database.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`WITH RECURSIVE seq(n) AS (SELECT 100 UNION ALL SELECT n + 1 FROM seq WHERE n < 121)
		 INSERT INTO accounts (id, book_id, created_at, created_by_user_id)
		 SELECT n, 1, '2026-01-01T00:00:00Z', 1 FROM seq`, nil},
		{`INSERT INTO account_versions (
			account_id, version_seq, effective_from, recorded_at, changed_by_user_id, change_reason,
			status, opened_on, name, account_class, account_kind, allows_postings
		 )
		 SELECT id, 1, '2026-01-01', '2026-01-01T00:00:00Z', 1, 'seed', 'active', '2026-01-01', 'Account ' || id,
			CASE WHEN id <= 101 THEN 'asset' WHEN id = 120 THEN 'income' ELSE 'expense' END,
			CASE WHEN id <= 101 THEN 'checking' WHEN id = 120 THEN 'income' ELSE 'expense' END, 1
		 FROM accounts WHERE id >= 100
		 UNION ALL
		 SELECT 121, 2, '2027-01-01', '2027-01-01T00:00:00Z', 1, 'seed', 'active', '2026-01-01', 'Account 121', 'income', 'income', 1`, nil},
		{`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < ?)
		 INSERT INTO transactions (id, book_id, created_at, created_by_user_id, deleted_at)
		 SELECT n, 1, '2026-01-01T00:00:00Z', 1, CASE WHEN n % 19 = 0 THEN '2026-01-02T00:00:00Z' END FROM seq`, []any{transactions}},
		// Every eleventh transaction was edited once. Version 2n is current;
		// version 2n - 1 is the one it replaced.
		{`INSERT INTO transaction_versions (
			id, book_id, transaction_id, version_seq, supersedes_version_id, status, transaction_kind, transaction_date,
			recorded_at, changed_by_user_id, change_reason
		 )
		 SELECT 2 * id - 1, 1, id, 1, NULL, 'posted', 'ordinary', date('2026-01-01', '+' || (id * 7 % 900) || ' days'),
			'2026-01-01T00:00:00Z', 1, 'seed'
		 FROM transactions WHERE id % 11 = 0
		 UNION ALL
		 SELECT 2 * id, 1, id, CASE WHEN id % 11 = 0 THEN 2 ELSE 1 END, CASE WHEN id % 11 = 0 THEN 2 * id - 1 END,
			CASE WHEN id % 13 = 0 THEN 'draft' WHEN id % 17 = 0 THEN 'voided' ELSE 'posted' END,
			'ordinary', date('2026-01-01', '+' || (id * 7 % 900) || ' days'),
			'2026-01-01T00:00:00Z', 1, 'seed'
		 FROM transactions`, nil},
		// Every fifth transaction has a second entry forty days later.
		{`INSERT INTO journal_entries (id, book_id, transaction_version_id, entry_seq, entry_date, entry_kind)
		 SELECT 2 * id - 1, 1, id, 1, transaction_date, 'ordinary' FROM transaction_versions
		 UNION ALL
		 SELECT 2 * id, 1, id, 2, date(transaction_date, '+40 days'), 'ordinary'
		 FROM transaction_versions WHERE transaction_id % 5 = 0`, nil},
		{`WITH line(n) AS (VALUES (1), (2), (3), (4))
		 INSERT INTO posting_lines (id, book_id, transaction_id, line_key, created_at, created_by_user_id)
		 SELECT 4 * t.id + line.n, 1, t.id, 'line-' || line.n, '2026-01-01T00:00:00Z', 1 FROM transactions t, line`, nil},
		// A superseded version posts to the next category, so it matches a
		// filter its replacement does not. The second entry uses another
		// account and category than the first.
		{`WITH entry AS (
			SELECT je.id, je.entry_seq, tv.id AS version_id, tv.transaction_id AS n,
				102 + (tv.transaction_id + 7 * je.entry_seq + tv.id % 2) % 20 AS category_id,
				CASE WHEN tv.transaction_id % 20 = 10 * (je.entry_seq - 1) THEN 101 ELSE 100 END AS asset_id
			FROM journal_entries je JOIN transaction_versions tv ON tv.id = je.transaction_version_id
		 )
		 INSERT INTO posting_versions (
			book_id, transaction_version_id, journal_entry_id, posting_line_id, line_seq,
			account_id, quantity_value, quantity_scale, commodity_id, reconciliation_status
		 )
		 SELECT 1, version_id, id, 4 * n + 2 * entry_seq - 1, 1, asset_id, '-100', 2, 1, 'uncleared' FROM entry
		 UNION ALL
		 SELECT 1, version_id, id, 4 * n + 2 * entry_seq, 2, category_id, '100', 2, 1, 'uncleared' FROM entry`, nil},
	} {
		_, err := tx.Exec(statement.query, statement.args...)
		require.NoError(t, err, statement.query)
	}
	require.NoError(t, tx.Commit())
	return database
}

type transactionFilterCase struct {
	name    string
	params  ListTransactionsParams
	aliases []string // the posting_versions aliases its clauses read
}

// transactionFilterCases is every posting-shaped filter of the transaction
// list, on both date bases.
func transactionFilterCases() []transactionFilterCase {
	year := func(params ListTransactionsParams) ListTransactionsParams {
		params.EntryDateBasis, params.AfterDate, params.BeforeDate = true, "2027-01-01", "2027-12-31"
		return params
	}
	return []transactionFilterCase{
		{"account", ListTransactionsParams{AccountID: fewAccountSavings}, []string{"account_pv"}},
		{"category", ListTransactionsParams{CategoryID: fewAccountFiltered}, []string{"account_pv"}},
		{"category type", ListTransactionsParams{CategoryType: "income"}, []string{"type_pv"}},
		{"commodity", ListTransactionsParams{CommodityID: 1}, []string{"commodity_pv"}},
		{"entry-date category", year(ListTransactionsParams{CategoryID: fewAccountFiltered}), []string{"range_pv"}},
		{"entry-date category type", year(ListTransactionsParams{CategoryType: "income"}), []string{"range_pv"}},
		{"entry-date account", year(ListTransactionsParams{AccountID: fewAccountSavings}), []string{"range_pv", "account_pv"}},
		{"entry-date commodity", year(ListTransactionsParams{CommodityID: 1}), []string{"range_pv", "commodity_pv"}},
		{"entry-date category and account", year(ListTransactionsParams{CategoryID: fewAccountFiltered, AccountID: fewAccountChecking}), []string{"range_pv", "account_pv"}},
	}
}

// https://github.com/Rekenraam/rekenraam/issues/338. A clause that runs once
// per transaction or entry finds its postings through that entry or version.
// Starting from posting_versions_account_idx read the account's whole posting
// history each time, so a page cost the square of the book.
func TestPerTransactionClausesReadOnlyTheirOwnPostings(t *testing.T) {
	t.Parallel()
	database := newRecurringTestDatabase(t)

	for _, test := range transactionFilterCases() {
		t.Run("transaction list by "+test.name, func(t *testing.T) {
			test.params.BookID, test.params.Limit = 1, 51
			query, args := listTransactionsQuery(test.params)
			assertPostingsReadByOwner(t, explainQueryPlan(t, database, query, args...), test.aliases...)
		})
	}

	// One account is an equality to SQLite and several are not, so the two
	// lists can get different plans.
	for name, accountIDs := range map[string][]int64{
		"one account":  {fewAccountSavings},
		"two accounts": {fewAccountChecking, fewAccountSavings},
	} {
		t.Run("spending report from "+name, func(t *testing.T) {
			query, args := reportCategoryPostingsQuery(ReportCategoryPostingsParams{
				BookID: 1, StartDate: "2027-01-01", EndDate: "2027-12-31", CategoryType: "expense", AccountIDs: accountIDs,
			})
			assertPostingsReadByOwner(t, explainQueryPlan(t, database, query, args...), "counterpart_pv")
		})
		t.Run("export scoped to "+name, func(t *testing.T) {
			selection := LedgerExportSelection{AccountIDs: accountIDs}
			complete, args := transactionCompleteExpression(selection)
			clause, clauseArgs := entrySelectionClause("je", selection)
			args = append(append(args, 1), clauseArgs...)
			details := explainQueryPlan(t, database, "SELECT "+complete+exportPostingSelection(context.Background())+" AND "+clause, args...)
			assertPostingsReadByOwner(t, details, "scope_account_pv")
		})
	}

	t.Run("self-check checkpoint postings", func(t *testing.T) {
		assertPostingsReadByOwner(t, explainQueryPlan(t, database, checkpointPostingsQuery, 1), "current_pv")
	})
}

// assertPostingsReadByOwner requires every step of a plan that reads one of the
// posting_versions aliases to look it up by its journal entry or version.
func assertPostingsReadByOwner(t *testing.T, details []string, aliases ...string) {
	t.Helper()
	plan := strings.Join(details, "\n")
	for _, alias := range aliases {
		reads := 0
		for _, detail := range details {
			fields := strings.Fields(detail)
			if len(fields) < 2 || fields[1] != alias {
				continue
			}
			reads++
			assert.True(t, fields[0] == "SEARCH" &&
				(strings.Contains(detail, "(journal_entry_id=?") || strings.Contains(detail, "(transaction_version_id=?")),
				"%s does not start from its own entry: %s\n%s", alias, detail, plan)
		}
		assert.NotZero(t, reads, "the plan does not name %s:\n%s", alias, plan)
	}
}

// The filters keep their meaning whatever plan runs them: the expected
// transactions come from the raw rows, matched in Go
// (https://github.com/Rekenraam/rekenraam/issues/338).
func TestTransactionListFiltersMatchTheRawPostings(t *testing.T) {
	t.Parallel()
	const transactions = 600
	database := seedFewAccountBook(t, transactions)
	repository := NewTransactionRepository(database)
	book := readFewAccountBook(t, database)
	require.Len(t, book, transactions)

	for _, test := range transactionFilterCases() {
		t.Run(test.name, func(t *testing.T) {
			var want []int64
			for _, transaction := range book {
				if transaction.matches(test.params) {
					want = append(want, transaction.id)
				}
			}
			require.NotEmpty(t, want)
			require.Less(t, len(want), transactions)

			test.params.BookID, test.params.Limit = 1, transactions
			records, err := repository.ListTransactions(context.Background(), test.params)
			require.NoError(t, err)
			got := make([]int64, 0, len(records))
			for _, record := range records {
				got = append(got, record.ID)
			}
			assert.Equal(t, want, got)
		})
	}
}

type fewAccountTransaction struct {
	id, versionID, versionSeq int64
	date                      string
	deleted                   bool
	entries                   map[string][]int64 // entry date → accounts posted to; dates are distinct
}

// matches restates the documented filters for the few-account book, where every
// posting is in commodity 1.
func (transaction fewAccountTransaction) matches(params ListTransactionsParams) bool {
	if transaction.deleted {
		return false
	}
	var account, category, categoryType bool
	for date, accounts := range transaction.entries {
		if params.EntryDateBasis && (date < params.AfterDate || date > params.BeforeDate) {
			continue
		}
		entryAccount := params.AccountID == 0 || slices.Contains(accounts, params.AccountID)
		entryCategory := params.CategoryID == 0 || slices.Contains(accounts, params.CategoryID)
		entryType := params.CategoryType == "" || slices.ContainsFunc(accounts, func(id int64) bool {
			return fewAccountCategoryType(id, date) == params.CategoryType
		})
		if params.EntryDateBasis {
			// One entry has to satisfy every filter at once.
			if entryAccount && entryCategory && entryType {
				return true
			}
			continue
		}
		account, category, categoryType = account || entryAccount, category || entryCategory, categoryType || entryType
	}
	return account && category && categoryType
}

func fewAccountCategoryType(accountID int64, date string) string {
	switch {
	case accountID < fewAccountFirstExpense:
		return ""
	case accountID == fewAccountSalary, accountID == fewAccountReclassified && date >= "2027-01-01":
		return "income"
	default:
		return "expense"
	}
}

// readFewAccountBook reads every transaction's current version in list order,
// choosing the current version in Go.
func readFewAccountBook(t *testing.T, database *sql.DB) []fewAccountTransaction {
	t.Helper()
	rows, err := database.Query(`
		SELECT t.id, t.deleted_at IS NOT NULL, tv.id, tv.version_seq, tv.transaction_date, je.entry_date, pv.account_id
		FROM posting_versions pv
		JOIN journal_entries je ON je.id = pv.journal_entry_id
		JOIN transaction_versions tv ON tv.id = je.transaction_version_id
		JOIN transactions t ON t.id = tv.transaction_id`)
	require.NoError(t, err)
	defer rows.Close()
	byID := map[int64]fewAccountTransaction{}
	for rows.Next() {
		var row fewAccountTransaction
		var entryDate string
		var accountID int64
		require.NoError(t, rows.Scan(&row.id, &row.deleted, &row.versionID, &row.versionSeq, &row.date, &entryDate, &accountID))
		current, known := byID[row.id]
		if known && current.versionSeq > row.versionSeq {
			continue
		}
		if !known || current.versionSeq < row.versionSeq {
			row.entries = map[string][]int64{}
			current = row
		}
		current.entries[entryDate] = append(current.entries[entryDate], accountID)
		byID[row.id] = current
	}
	require.NoError(t, rows.Err())

	book := make([]fewAccountTransaction, 0, len(byID))
	for _, transaction := range byID {
		book = append(book, transaction)
	}
	slices.SortFunc(book, func(a, b fewAccountTransaction) int {
		return cmp.Or(cmp.Compare(b.date, a.date), cmp.Compare(b.id, a.id))
	})
	return book
}

// A page of each filter on 10,000 transactions stays under a quarter of a
// second; the account filter took 2.2 s and the category type 45 s
// (https://github.com/Rekenraam/rekenraam/issues/338). It runs with the
// large-book measurement, because a wall-clock limit on a loaded runner proves
// nothing. The plan test above guards every push.
func TestFewAccountBookFiltersStayBounded(t *testing.T) {
	t.Parallel()
	if os.Getenv("REKENRAAM_LARGE_BOOK") != "1" {
		t.Skip("few-account measurement runs only with REKENRAAM_LARGE_BOOK=1 (scripts/measure-large-book.sh)")
	}
	repository := NewTransactionRepository(seedFewAccountBook(t, 10_000))
	for _, test := range transactionFilterCases() {
		test.params.BookID, test.params.Limit = 1, 51
		started := time.Now()
		records, err := repository.ListTransactions(context.Background(), test.params)
		wall := time.Since(started)
		require.NoError(t, err, test.name)
		require.NotEmpty(t, records, test.name)
		t.Logf("transaction list by %s: wall=%s", test.name, wall.Round(time.Millisecond))
		assert.Less(t, wall, 250*time.Millisecond, test.name)
	}
}
