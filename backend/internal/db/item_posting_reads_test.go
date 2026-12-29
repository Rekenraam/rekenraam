package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/Rekenraam/rekenraam/issues/385. A read that joins the
// postings of an imported dividend, a disposal or a split finds them through
// that item's own transaction version. The reads started from the cash account,
// the cost currency or a temporary index on the security, so every item read
// that account's or commodity's whole history.
func TestPerItemReadsUseOnlyTheirOwnPostings(t *testing.T) {
	t.Parallel()
	database := newRecurringTestDatabase(t)

	for _, test := range []struct {
		name, query string
		args        []any
	}{
		{"imported dividend cash", importedDividendCashQuery, []any{1}},
		{"disposal clearing", disposalClearingQuery, []any{1}},
		{"disposal clearing allocations", disposalClearingAllocationsQuery, []any{1}},
		{"split activity page", splitActivityQuery(context.Background()), []any{1, 0, 0, 0, 0, 50}},
	} {
		t.Run(test.name, func(t *testing.T) {
			details := explainQueryPlan(t, database, test.query, test.args...)
			// A step without an index is a MIN or MAX that walks its table in id
			// order until a row matches, here once per item.
			assert.NotRegexp(t, `(?m)^SEARCH \w+$`, strings.Join(details, "\n"))
			if test.name == "disposal clearing allocations" {
				// Its validity check reads the one posting the allocation names.
				details = slices.DeleteFunc(details, func(detail string) bool { return detail == "SEARCH pv USING INTEGER PRIMARY KEY (rowid=?)" })
			}
			assertPostingsReadByOwner(t, details, "pv")
		})
	}

	// A book with a long CSV history and no Trading 212 import reads no staged
	// rows at all, so the lookup must stay behind the identity's source filter.
	t.Run("imported dividend staged rows", func(t *testing.T) {
		details := explainQueryPlan(t, database, importedDividendCashQuery, 1)
		assert.Contains(t, details, "SEARCH original USING INDEX import_staged_rows_book_fingerprint_idx (book_id=? AND dedupe_fingerprint=?)")
		assertPlanStaysOnPageRows(t, slices.DeleteFunc(details, func(detail string) bool {
			return detail == "SEARCH i USING INDEX import_commit_identities_source_idx (book_id=?)"
		}))
	})

	// The split page also joins the book's operations: once for the page and
	// once per split for its settled flag. Each starts from the smaller side.
	t.Run("split activity operations", func(t *testing.T) {
		plan := strings.Join(explainQueryPlan(t, database, splitActivityQuery(context.Background()), 1, 0, 0, 0, 0, 50), "\n")
		for _, driver := range []string{"page", "cash"} {
			assert.Contains(t, plan, "SCAN "+driver+"\nSEARCH o USING INTEGER PRIMARY KEY (rowid=?)")
		}
	})
}

// The accounts and commodities of itemBook. Account 1 and commodity 1, EUR,
// come from newRecurringTestDatabase.
const (
	itemCash     = 1
	itemOther    = 2
	itemTrading  = 10 // the commodity_trading account
	itemHolding  = 11
	itemEUR      = 1
	itemUSD      = 2
	itemSecurity = 3
)

type itemPosting struct {
	account, commodity int64
	value              string
	scale              int
}

// itemBook writes transactions with the journals the per-item reads look up.
type itemBook struct {
	t        *testing.T
	database *sql.DB
}

func newItemBook(t *testing.T) itemBook {
	t.Helper()
	book := itemBook{t: t, database: newRecurringTestDatabase(t)}
	seedItemAccounts(t, book.database)
	return book
}

func seedItemAccounts(t *testing.T, database *sql.DB) {
	t.Helper()
	_, err := database.Exec(`
		INSERT INTO audit_events (id, book_id, actor_user_id, occurred_at, origin_type, operation)
		VALUES (1000, 1, 1, '2026-01-01T00:00:00Z', 'internal', 'test.seed');
		INSERT INTO commodities (id, book_id, code, kind, is_builtin, created_at, created_by_user_id)
		VALUES (2, 1, 'USD', 'currency', 1, '2026-01-01T00:00:00Z', 1), (3, 1, 'FUND', 'security', 0, '2026-01-01T00:00:00Z', 1);
		INSERT INTO commodity_versions (
			commodity_id, version_seq, effective_from, recorded_at, changed_by_user_id, change_reason,
			status, symbol, display_symbol, name, standard_scale, max_quantity_scale
		) VALUES
			(2, 1, '2026-01-01', '2026-01-01T00:00:00Z', 1, 'seed', 'active', '$', '$', 'US dollar', 2, 2),
			(3, 1, '2026-01-01', '2026-01-01T00:00:00Z', 1, 'seed', 'active', 'FUND', 'FUND', 'Fund', 2, 8);
		INSERT INTO accounts (id, book_id, system_role, created_at, created_by_user_id)
		VALUES (10, 1, 'commodity_trading', '2026-01-01T00:00:00Z', 1), (11, 1, NULL, '2026-01-01T00:00:00Z', 1);
		INSERT INTO account_versions (
			account_id, version_seq, effective_from, recorded_at, changed_by_user_id, change_reason,
			status, opened_on, name, account_class, account_kind, allows_postings
		) VALUES
			(10, 1, '2026-01-01', '2026-01-01T00:00:00Z', 1, 'seed', 'active', '2026-01-01', 'Trading', 'equity', 'equity', 1),
			(11, 1, '2026-01-01', '2026-01-01T00:00:00Z', 1, 'seed', 'active', '2026-01-01', 'Broker', 'asset', 'security_holding', 1);`)
	require.NoError(t, err)
}

func (b itemBook) insert(query string, args ...any) int64 {
	b.t.Helper()
	result, err := b.database.Exec(query, args...)
	require.NoError(b.t, err, query)
	id, err := result.LastInsertId()
	require.NoError(b.t, err)
	return id
}

func (b itemBook) transaction() int64 {
	b.t.Helper()
	return b.insert(`INSERT INTO transactions (book_id, created_at, created_by_user_id) VALUES (1, '2026-01-01T00:00:00Z', 1)`)
}

// version appends a version with one journal entry and returns its id with the
// ids of its postings, in order.
func (b itemBook) version(transactionID int64, kind, status string, postings ...itemPosting) (int64, []int64) {
	b.t.Helper()
	versionID := b.insert(`INSERT INTO transaction_versions (
			book_id, transaction_id, version_seq, supersedes_version_id, status, transaction_kind, transaction_date,
			recorded_at, changed_by_user_id, change_reason
		) SELECT 1, ?, COUNT(*) + 1, MAX(id), ?, ?, '2026-02-01', '2026-02-01T00:00:00Z', 1, 'seed'
		FROM transaction_versions WHERE transaction_id = ?`, transactionID, status, kind, transactionID)
	entryID := b.insert(`INSERT INTO journal_entries (book_id, transaction_version_id, entry_seq, entry_date, entry_kind)
		VALUES (1, ?, 1, '2026-02-01', 'ordinary')`, versionID)
	ids := make([]int64, 0, len(postings))
	for index, posting := range postings {
		lineID := b.insert(`INSERT INTO posting_lines (book_id, transaction_id, line_key, created_at, created_by_user_id)
			VALUES (1, ?, ?, '2026-01-01T00:00:00Z', 1)`, transactionID, fmt.Sprintf("%d-%d", versionID, index))
		ids = append(ids, b.insert(`INSERT INTO posting_versions (
				book_id, transaction_version_id, journal_entry_id, posting_line_id, line_seq,
				account_id, quantity_value, quantity_scale, commodity_id, reconciliation_status
			) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, 'uncleared')`,
			versionID, entryID, lineID, index+1, posting.account, posting.value, posting.scale, posting.commodity))
	}
	return versionID, ids
}

func (b itemBook) operation(kind string) int64 {
	b.t.Helper()
	return b.insert(`INSERT INTO investment_operations (book_id, operation_kind, event_date, created_at, created_audit_event_id)
		VALUES (1, ?, '2026-02-01', '2026-02-01T00:00:00Z', 1000)`, kind)
}

func (b itemBook) link(operationID, versionID int64, sequence int, role string) {
	b.t.Helper()
	b.insert(`INSERT INTO investment_operation_journal_links (book_id, operation_id, transaction_version_id, link_seq, role)
		VALUES (1, ?, ?, ?, ?)`, operationID, versionID, sequence, role)
}

// decision records a sale of one security unit for proceeds in EUR cents.
func (b itemBook) decision(operationID, transactionID, versionID int64, sequence int, proceeds string) int64 {
	b.t.Helper()
	return b.insert(`INSERT INTO investment_disposal_decisions (
			book_id, transaction_id, transaction_version_id, operation_id, decision_seq, account_id, commodity_id, cost_commodity_id,
			event_date, quantity_value, quantity_scale, disposed_basis_value, disposed_basis_scale, proceeds_value, proceeds_scale,
			cost_basis_method, resolution_tier, created_at, created_by_user_id, created_audit_event_id
		) VALUES (1, ?, ?, ?, ?, ?, ?, ?, '2026-02-01', '1', 0, '1', 0, ?, 2, 'fifo', 'fallback', '2026-02-01T00:00:00Z', 1, 1000)`,
		transactionID, versionID, operationID, sequence, itemHolding, itemSecurity, itemEUR, proceeds)
}

// Imported dividend cash is what the current posted version puts on the
// import's cash account, once per payment and currency. Whether it is a dividend
// is what its first committed staged row says.
func TestImportedDividendCashReadsTheCurrentPostings(t *testing.T) {
	t.Parallel()
	book := newItemBook(t)
	batchID := book.insert(`INSERT INTO import_batches (book_id, source_kind, status, created_at)
		VALUES (1, 'trading212', 'committed', '2026-02-01T00:00:00Z')`)
	income := itemPosting{itemOther, itemEUR, "-8500", 2}
	cash := func(value string, scale int) itemPosting { return itemPosting{itemCash, itemEUR, value, scale} }

	type version struct {
		status   string
		postings []itemPosting
	}
	type amount struct {
		commodity int64
		value     string
		scale     int
	}
	dividendRow, orderRow := `{"kind":"trading212_dividend"}`, `{"kind":"trading212_order"}`
	paid := []version{{"posted", []itemPosting{cash("8500", 2)}}}
	cases := []struct {
		name     string
		versions []version
		deleted  bool
		want     []amount
		rows     []string // the committed staged rows in order; one dividend row when nil
	}{
		{"one cash posting", []version{{"posted", []itemPosting{cash("8500", 2), income}}}, false, []amount{{itemEUR, "8500", 2}}, nil},
		{"several cash postings are summed", []version{{"posted", []itemPosting{cash("8000", 2), income, cash("55", 1), cash("-50", 2)}}}, false,
			[]amount{{itemEUR, "8500", 2}}, nil},
		{"one item per currency", []version{{"posted", []itemPosting{{itemCash, itemUSD, "700", 2}, cash("100", 2)}}}, false,
			[]amount{{itemEUR, "100", 2}, {itemUSD, "700", 2}}, nil},
		{"an edited amount", []version{{"posted", []itemPosting{cash("8500", 2)}}, {"posted", []itemPosting{cash("9000", 2)}}}, false,
			[]amount{{itemEUR, "9000", 2}}, nil},
		{"edited onto another account", []version{{"posted", []itemPosting{cash("8500", 2)}}, {"posted", []itemPosting{income}}}, false, nil, nil},
		{"voided", []version{{"posted", []itemPosting{cash("8500", 2)}}, {"voided", []itemPosting{cash("8500", 2)}}}, false, nil, nil},
		{"draft", []version{{"draft", []itemPosting{cash("8500", 2)}}}, false, nil, nil},
		{"deleted", paid, true, nil, nil},
		{"imported again as another kind", paid, false, []amount{{itemEUR, "8500", 2}}, []string{dividendRow, orderRow}},
		{"first imported as another kind", paid, false, nil, []string{orderRow, dividendRow}},
		{"no committed row", paid, false, nil, []string{}},
	}

	names, rowIndex := map[int64]string{}, 0
	want := map[string][]amount{}
	for _, test := range cases {
		transactionID := book.transaction()
		names[transactionID] = test.name
		if test.want != nil {
			want[test.name] = test.want
		}
		for _, version := range test.versions {
			book.version(transactionID, "ordinary", version.status, version.postings...)
		}
		if test.deleted {
			book.insert(`UPDATE transactions SET deleted_at = '2026-03-01T00:00:00Z' WHERE id = ?`, transactionID)
		}
		identityID := book.insert(`INSERT INTO import_commit_identities (
				book_id, dedupe_fingerprint, source_kind, account_id, created_at, source_fingerprint
			) VALUES (1, ?, 'trading212', ?, '2026-02-01T00:00:00Z', ?)`, test.name, itemCash, test.name)
		book.insert(`INSERT INTO import_commit_identity_effects (identity_id, effect_seq, transaction_id) VALUES (?, 1, ?)`, identityID, transactionID)
		insertRow := func(rawJSON, status string, identity, transaction any) {
			rowIndex++
			book.insert(`INSERT INTO import_staged_rows (
					batch_id, book_id, row_index, dedupe_fingerprint, raw_json, commit_status, committed_identity_id, committed_transaction_id
				) VALUES (?, 1, ?, ?, ?, ?, ?, ?)`, batchID, rowIndex, test.name, rawJSON, status, identity, transaction)
		}
		// The same source row, imported earlier into another account as another
		// kind, has its own identity and does not decide this one.
		elsewhereID := book.insert(`INSERT INTO import_commit_identities (
				book_id, dedupe_fingerprint, source_kind, account_id, created_at, source_fingerprint
			) VALUES (1, ?, 'trading212', ?, '2026-02-01T00:00:00Z', ?)`, "elsewhere "+test.name, itemOther, test.name)
		elsewhereTransactionID := book.transaction()
		book.insert(`INSERT INTO import_commit_identity_effects (identity_id, effect_seq, transaction_id) VALUES (?, 1, ?)`, elsewhereID, elsewhereTransactionID)
		insertRow(orderRow, "committed", elsewhereID, elsewhereTransactionID)
		// A skipped row that names the identity is not its original.
		insertRow(orderRow, "skipped", identityID, nil)
		rows := test.rows
		if rows == nil {
			rows = []string{dividendRow}
		}
		for _, rawJSON := range rows {
			insertRow(rawJSON, "committed", identityID, transactionID)
		}
	}

	records, err := NewInvestmentRepository(book.database).ImportedDividendCashFallbacks(context.Background(), 1)
	require.NoError(t, err)
	got := map[string][]amount{}
	for _, record := range records {
		value, err := record.Cash.Coefficient()
		require.NoError(t, err)
		name := names[record.TransactionID]
		got[name] = append(got[name], amount{record.CashCommodityID, value.String(), record.Cash.Scale()})
	}
	assert.Equal(t, want, got)
}

// Both self-check reads take a disposal's clearing postings from the journal
// version its decision names: only the commodity_trading account's postings in
// the cost currency, each once, whatever happened to the transaction later.
func TestDisposalClearingReadsTheDecisionsOwnPostings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	book := newItemBook(t)
	allocate := func(decisionID, postingID int64, proceeds string) {
		book.insert(`INSERT INTO investment_disposal_clearing_allocations (book_id, decision_id, posting_version_id, proceeds_value, proceeds_scale)
			VALUES (1, ?, ?, ?, 2)`, decisionID, postingID, proceeds)
	}
	// The security, a second currency and the cash side are not clearing.
	postings := func(clearing ...string) []itemPosting {
		result := []itemPosting{
			{itemHolding, itemSecurity, "-1", 0}, {itemTrading, itemSecurity, "1", 0},
			{itemTrading, itemUSD, "-77", 2}, {itemCash, itemEUR, "10000", 2},
		}
		for _, value := range clearing {
			result = append(result, itemPosting{itemTrading, itemEUR, value, 2})
		}
		return result
	}

	// Two decisions share the two clearing postings of one sale.
	shared, sharedTransaction := book.operation("sell"), book.transaction()
	sharedVersion, sharedPostings := book.version(sharedTransaction, "investment", "posted", postings("-9000", "-1000")...)
	book.link(shared, sharedVersion, 1, "primary")
	first := book.decision(shared, sharedTransaction, sharedVersion, 1, "4000")
	second := book.decision(shared, sharedTransaction, sharedVersion, 2, "6000")
	allocate(first, sharedPostings[4], "4000")
	allocate(second, sharedPostings[4], "5000")
	allocate(second, sharedPostings[5], "1000")

	// A later version does not replace the one the decision names.
	corrected, correctedTransaction := book.operation("write_off"), book.transaction()
	correctedVersion, correctedPostings := book.version(correctedTransaction, "investment", "posted", postings("-500")...)
	book.link(corrected, correctedVersion, 1, "primary")
	third := book.decision(corrected, correctedTransaction, correctedVersion, 1, "500")
	allocate(third, correctedPostings[4], "500")
	book.version(correctedTransaction, "investment", "voided", postings("-999")...)

	// A decision without allocations, and one that does not dispose for proceeds.
	bare, bareTransaction := book.operation("cash_in_lieu"), book.transaction()
	bareVersion, barePostings := book.version(bareTransaction, "investment", "posted", postings("-250")...)
	fourth := book.decision(bare, bareTransaction, bareVersion, 1, "250")
	moved, movedTransaction := book.operation("transfer_out"), book.transaction()
	movedVersion, _ := book.version(movedTransaction, "investment", "posted", postings("-333")...)
	book.decision(moved, movedTransaction, movedVersion, 1, "333")

	// Restored damage: the third decision's allocation names another sale's posting.
	book.insert(`DROP TRIGGER investment_disposal_clearing_allocations_valid`)
	allocate(third, sharedPostings[5], "1")

	transaction, err := book.database.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = transaction.Rollback() }()
	repository := new(SelfCheckRepository)

	var totals []string
	require.NoError(t, repository.StreamDisposalClearing(ctx, transaction, 1, func(record SelfCheckDisposalClearingRecord) error {
		totals = append(totals, fmt.Sprintf("operation %d version %d posting %t decision %d: %s", record.OperationID,
			record.TransactionVersionID, record.IsPosting, record.DecisionID, record.AmountValue.String()))
		return nil
	}))
	total := func(operationID, versionID int64, posting bool, decisionID int64, value string) string {
		return fmt.Sprintf("operation %d version %d posting %t decision %d: %s", operationID, versionID, posting, decisionID, value)
	}
	assert.ElementsMatch(t, []string{
		total(shared, sharedVersion, false, first, "4000"), total(shared, sharedVersion, false, second, "6000"),
		total(shared, sharedVersion, true, 0, "-9000"), total(shared, sharedVersion, true, 0, "-1000"),
		total(corrected, correctedVersion, false, third, "500"), total(corrected, correctedVersion, true, 0, "-500"),
		total(bare, bareVersion, false, fourth, "250"), total(bare, bareVersion, true, 0, "-250"),
	}, totals)

	var portions []string
	require.NoError(t, repository.StreamDisposalClearingAllocations(ctx, transaction, 1, func(record SelfCheckDisposalClearingAllocationRecord) error {
		portions = append(portions, fmt.Sprintf("posting %t %d allocation %t: %s valid %t", record.IsPosting, record.EntityID,
			record.IsAllocation, record.AmountValue.String(), record.ValidRelationship))
		return nil
	}))
	header := func(posting bool, id int64, value string) string {
		return fmt.Sprintf("posting %t %d allocation false: %s valid true", posting, id, value)
	}
	portion := func(posting bool, id int64, value string, valid bool) string {
		return fmt.Sprintf("posting %t %d allocation true: %s valid %t", posting, id, value, valid)
	}
	assert.ElementsMatch(t, []string{
		header(false, first, "4000"), portion(false, first, "4000", true),
		header(false, second, "6000"), portion(false, second, "5000", true), portion(false, second, "1000", true),
		header(false, third, "500"), portion(false, third, "500", true), portion(false, third, "1", false),
		header(false, fourth, "250"),
		header(true, sharedPostings[4], "-9000"), portion(true, sharedPostings[4], "4000", true), portion(true, sharedPostings[4], "5000", true),
		header(true, sharedPostings[5], "-1000"), portion(true, sharedPostings[5], "1000", true), portion(true, sharedPostings[5], "1", true),
		header(true, correctedPostings[4], "-500"), portion(true, correctedPostings[4], "500", true),
		header(true, barePostings[4], "-250"),
	}, portions)
}

// A split's delta sums what its own journals post to the split holding in the
// split security, and it is settled while an effective cash-in-lieu names it.
func TestSplitActivityReadsTheSplitsOwnPostings(t *testing.T) {
	t.Parallel()
	book := newItemBook(t)
	split := func() int64 {
		operationID := book.operation("split")
		book.insert(`INSERT INTO investment_split_facts (
				operation_id, book_id, account_id, commodity_id, effective_on, ratio_numerator, ratio_denominator, created_audit_event_id
			) VALUES (?, 1, ?, ?, '2026-02-01', 2, 1, 1000)`, operationID, itemHolding, itemSecurity)
		return operationID
	}
	journal := func(value string, scale int) int64 {
		versionID, _ := book.version(book.transaction(), "investment", "posted",
			itemPosting{itemHolding, itemSecurity, value, scale}, itemPosting{itemTrading, itemSecurity, "-999", 0},
			itemPosting{itemHolding, itemEUR, "888", 2})
		return versionID
	}
	adjusted := split()
	book.link(adjusted, journal("10", 0), 1, "primary")
	book.link(adjusted, journal("25", 1), 2, "split_adjustment")
	book.link(adjusted, journal("700", 0), 3, "other")
	unposted := split()
	journal("4", 0) // an unlinked journal on the same holding
	single := split()
	book.link(single, journal("3", 0), 1, "primary")

	payCash := func(splitID int64) int64 {
		operationID, transactionID := book.operation("cash_in_lieu"), book.transaction()
		versionID, _ := book.version(transactionID, "investment", "posted")
		book.decision(operationID, transactionID, versionID, 1, "100")
		book.insert(`INSERT INTO investment_cash_in_lieu_facts (operation_id, book_id, settled_operation_id, payment_on, created_audit_event_id)
			VALUES (?, 1, ?, '2026-02-01', 1000)`, operationID, splitID)
		return operationID
	}
	payCash(single)
	book.insert(`INSERT INTO investment_operations (
			book_id, operation_kind, event_date, created_at, created_audit_event_id, correction_of_operation_id, correction_mode, correction_reason
		) VALUES (1, 'reversal', '2026-02-01', '2026-02-01T00:00:00Z', 1000, ?, 'reverse', 'seed')`, payCash(unposted))

	records, err := NewInvestmentRepository(book.database).SplitActivity(context.Background(), 1, 0, 50, 0)
	require.NoError(t, err)
	got := map[int64]string{}
	for _, record := range records {
		got[record.OperationID] = fmt.Sprintf("%se-%d settled %t", record.JournalDeltaValue.String(), record.JournalDeltaScale, record.Settled)
	}
	assert.Equal(t, map[int64]string{
		adjusted: "125e-1 settled false", unposted: "0e-0 settled false", single: "3e-0 settled true",
	}, got)
}

// Reading 1,000 imported dividends, 1,000 disposals or a page of splits in a
// book of 10,000 transactions stays under a quarter of a second; the dividends
// took 6.6 s and the clearing allocations 4.7 s of processor time
// (https://github.com/Rekenraam/rekenraam/issues/385). It runs with the
// large-book measurement, as TestFewAccountBookFiltersStayBounded does.
func TestFewAccountBookItemReadsStayBounded(t *testing.T) {
	t.Parallel()
	if os.Getenv("REKENRAAM_LARGE_BOOK") != "1" {
		t.Skip("few-account measurement runs only with REKENRAAM_LARGE_BOOK=1 (scripts/measure-large-book.sh)")
	}
	const items = 1000
	ctx := context.Background()
	database := seedFewAccountBook(t, 10_000)
	seedItemAccounts(t, database)
	seedFewAccountItems(t, database, items)

	transaction, err := database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	measure := func(name string, want int, read func() (int, error)) {
		t.Helper()
		started := time.Now()
		rows, err := read()
		wall := time.Since(started)
		require.NoError(t, err, name)
		require.Equal(t, want, rows, name)
		t.Logf("%s: rows=%d wall=%s", name, rows, wall.Round(time.Millisecond))
		assert.Less(t, wall, 250*time.Millisecond, name)
	}
	selfCheck := new(SelfCheckRepository)
	measure("disposal clearing", 2*items, func() (int, error) {
		rows := 0
		err := selfCheck.StreamDisposalClearing(ctx, transaction, 1, func(SelfCheckDisposalClearingRecord) error { rows++; return nil })
		return rows, err
	})
	measure("disposal clearing allocations", 4*items, func() (int, error) {
		rows := 0
		err := selfCheck.StreamDisposalClearingAllocations(ctx, transaction, 1, func(SelfCheckDisposalClearingAllocationRecord) error { rows++; return nil })
		return rows, err
	})
	require.NoError(t, transaction.Rollback())
	investments := NewInvestmentRepository(database)
	measure("imported dividend cash", items, func() (int, error) {
		records, err := investments.ImportedDividendCashFallbacks(ctx, 1)
		return len(records), err
	})
	measure("split activity page", 50, func() (int, error) {
		records, err := investments.SplitActivity(ctx, 1, 0, 50, 0)
		return len(records), err
	})
}

// seedFewAccountItems makes the first posted, undeleted transactions of a
// few-account book that use its checking account imported dividends, and adds as
// many sales, each with one clearing posting in the book's currency, and as many
// splits.
func seedFewAccountItems(t *testing.T, database *sql.DB, items int) {
	t.Helper()
	// The added transactions, versions, entries, operations and decisions share
	// one id: sales from 100,001 and splits from 200,001.
	for _, statement := range []string{
		`INSERT INTO import_batches (id, book_id, source_kind, status, created_at) VALUES (1, 1, 'trading212', 'committed', '2026-01-01T00:00:00Z')`,
		`INSERT INTO import_commit_identities (id, book_id, dedupe_fingerprint, source_kind, account_id, created_at, source_fingerprint)
		 SELECT t.id, 1, 'f' || t.id, 'trading212', 100, '2026-01-01T00:00:00Z', 'f' || t.id FROM transactions t
		 JOIN transaction_versions tv ON tv.id = 2 * t.id AND tv.status = 'posted'
		 WHERE t.deleted_at IS NULL
			AND EXISTS (SELECT 1 FROM posting_versions pv WHERE pv.transaction_version_id = tv.id AND +pv.account_id = 100)
		 ORDER BY t.id LIMIT :items`,
		`INSERT INTO import_commit_identity_effects (identity_id, effect_seq, transaction_id) SELECT id, 1, id FROM import_commit_identities WHERE :items`,
		`INSERT INTO import_staged_rows (batch_id, book_id, row_index, dedupe_fingerprint, raw_json, commit_status, committed_identity_id, committed_transaction_id)
		 SELECT 1, 1, id, 'f' || id, '{"kind":"trading212_dividend"}', 'committed', id, id FROM import_commit_identities WHERE :items`,

		`INSERT INTO transactions (id, book_id, created_at, created_by_user_id)
		 SELECT id + kind.base, 1, '2026-01-01T00:00:00Z', 1 FROM transactions, (SELECT 100000 AS base UNION ALL SELECT 200000) kind WHERE id <= :items`,
		`INSERT INTO transaction_versions (id, book_id, transaction_id, version_seq, status, transaction_kind, transaction_date, recorded_at, changed_by_user_id, change_reason)
		 SELECT id, 1, id, 1, 'posted', 'investment', '2026-05-01', '2026-05-01T00:00:00Z', 1, 'seed' FROM transactions WHERE id > 100000 AND :items`,
		`INSERT INTO journal_entries (id, book_id, transaction_version_id, entry_seq, entry_date, entry_kind)
		 SELECT id, 1, id, 1, transaction_date, 'ordinary' FROM transaction_versions WHERE id > 100000 AND :items`,
		`INSERT INTO posting_lines (id, book_id, transaction_id, line_key, created_at, created_by_user_id)
		 SELECT 2 * id + side.n, 1, id, 'line-' || side.n, '2026-05-01T00:00:00Z', 1 FROM transactions, (SELECT 0 AS n UNION ALL SELECT 1) side WHERE id > 100000 AND :items`,
		`INSERT INTO posting_versions (book_id, transaction_version_id, journal_entry_id, posting_line_id, line_seq, account_id, quantity_value, quantity_scale, commodity_id, reconciliation_status)
		 SELECT 1, transaction_id, transaction_id, id, 1 + id % 2,
			CASE WHEN transaction_id > 200000 THEN 10 + id % 2 WHEN id % 2 = 0 THEN 10 ELSE 100 END,
			CASE WHEN id % 2 = 0 THEN '-100' ELSE '100' END, 2, CASE WHEN transaction_id > 200000 THEN 3 ELSE 1 END, 'uncleared'
		 FROM posting_lines WHERE transaction_id > 100000 AND :items`,
		`INSERT INTO investment_operations (id, book_id, operation_kind, event_date, created_at, created_audit_event_id)
		 SELECT id, 1, CASE WHEN id > 200000 THEN 'split' ELSE 'sell' END, '2026-05-01', '2026-05-01T00:00:00Z', 1000 FROM transactions WHERE id > 100000 AND :items`,
		`INSERT INTO investment_operation_journal_links (book_id, operation_id, transaction_version_id, link_seq, role)
		 SELECT 1, id, id, 1, 'primary' FROM investment_operations WHERE :items`,
		`INSERT INTO investment_disposal_decisions (
			id, book_id, transaction_id, transaction_version_id, operation_id, account_id, commodity_id, cost_commodity_id, event_date,
			quantity_value, quantity_scale, disposed_basis_value, disposed_basis_scale, proceeds_value, proceeds_scale,
			cost_basis_method, resolution_tier, created_at, created_by_user_id, created_audit_event_id
		 )
		 SELECT id, 1, id, id, id, 11, 3, 1, event_date, '1', 0, '1', 0, '100', 2, 'fifo', 'fallback', created_at, 1, 1000
		 FROM investment_operations WHERE operation_kind = 'sell' AND :items`,
		`INSERT INTO investment_disposal_clearing_allocations (book_id, decision_id, posting_version_id, proceeds_value, proceeds_scale)
		 SELECT 1, d.id, pv.id, '100', 2 FROM investment_disposal_decisions d
		 JOIN posting_versions pv ON pv.transaction_version_id = d.transaction_version_id AND +pv.account_id = 10 WHERE :items`,
		`INSERT INTO investment_split_facts (operation_id, book_id, account_id, commodity_id, effective_on, ratio_numerator, ratio_denominator, created_audit_event_id)
		 SELECT id, 1, 11, 3, event_date, 2, 1, 1000 FROM investment_operations WHERE operation_kind = 'split' AND :items`,
	} {
		_, err := database.Exec(statement, sql.Named("items", items))
		require.NoError(t, err, statement)
	}
}
