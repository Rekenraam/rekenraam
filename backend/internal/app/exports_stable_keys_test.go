package app

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Issue 347 (https://github.com/Rekenraam/rekenraam/issues/347): ledger.csv
// lists each transaction's current version, while the investment files name the
// version a fact was recorded on. Reconciling, clearing or reordering appends a
// version, so a version id is evidence and never a join key. Each file that
// names a version carries a key beside it that a new version keeps.

// bundleVersionKey is the stable key beside a version id column.
type bundleVersionKey struct {
	version     string
	transaction string
	line        string // the posting's line key, when the row names a posting
}

var bundleVersionKeys = map[string]bundleVersionKey{
	"ledger.csv":                             {"posting_version_id", "transaction_id", "posting_line_key"},
	"investment-operation-journal-links.csv": {version: "transaction_version_id", transaction: "transaction_id"},
	"investment-operation-components.csv":    {"posting_version_id", "transaction_id", "posting_line_key"},
	"investment-split-revisions.csv":         {version: "adjustment_transaction_version_id", transaction: "adjustment_transaction_id"},
	"import-posting-links.csv":               {"linked_transaction_version_id", "transaction_id", "posting_line_key"},
	"disposal-decisions.csv":                 {version: "transaction_version_id", transaction: "transaction_id"},
	"disposal-clearing-allocations.csv":      {"posting_version_id", "transaction_id", "posting_line_key"},
	"prices.csv":                             {version: "source_transaction_version_id", transaction: "source_transaction_id"},
}

func namesAVersion(column string) bool {
	return strings.HasSuffix(column, "transaction_version_id") || strings.HasSuffix(column, "posting_version_id")
}

func TestEveryBundleFileThatNamesAVersionHasAStableKey(t *testing.T) {
	t.Parallel()
	tables := exportedBundleTables(t, newInvestmentsTestFixture(t).database)
	for name, rows := range tables {
		header := rows[0]
		key, known := bundleVersionKeys[name]
		if !slices.ContainsFunc(header, namesAVersion) {
			require.Falsef(t, known, "%s names no version any more", name)
			continue
		}
		require.Truef(t, known, "%s names a version: put a stable key beside it and list it here", name)
		require.Contains(t, header, key.version, name)
		require.Contains(t, header, key.transaction, name)
		if key.line != "" {
			require.Contains(t, header, key.line, name)
		}
		for _, column := range header {
			if namesAVersion(column) && name != "ledger.csv" {
				require.Equalf(t, key.version, column, "%s names a second version", name)
			}
		}
	}
	var readme strings.Builder
	require.NoError(t, writeBundleReadme(&readme, ResolvedExportFilter{}))
	for name, key := range bundleVersionKeys {
		require.Contains(t, tables, name)
		if name == "ledger.csv" {
			continue
		}
		keys := key.transaction
		if key.line != "" {
			keys += ", " + key.line
		}
		require.Regexpf(t, `(?m)^  `+regexp.QuoteMeta(name)+` +`+keys+`$`, readme.String(), "the README must name the join key of %s", name)
	}
}

// ledgerFact is what a joined ledger row must still say.
type ledgerFact struct{ account, commodity, quantity string }

// ledgerJoin is one investment row's stable key and the ledger rows it finds.
type ledgerJoin struct {
	key   string
	facts []ledgerFact
}

func TestBundleRowsJoinTheLedgerAfterAVersionThatChangesNoFact(t *testing.T) {
	t.Parallel()
	for name, appendVersions := range map[string]func(t *testing.T, f *returnsFixture, transactionIDs []int64){
		"finished reconciliation": func(t *testing.T, f *returnsFixture, _ []int64) {
			f.reconcileAll(t, f.brokerCashID, "2026-04-30", -76800)
			// A split and its adjustment move units and no cash.
			f.reconcileCommodity(t, f.holdingAccountID, f.stockCommodityID, "2026-04-30", 38, 0)
		},
		"reordered within the day": func(t *testing.T, f *returnsFixture, transactionIDs []int64) {
			for _, id := range transactionIDs {
				transaction, err := f.transactionService.Transaction(context.Background(), id)
				require.NoError(t, err)
				f.post(t, transaction.TransactionDate, f.cashAccountID, f.equityID, 100)
				var neighbour int64
				require.NoError(t, f.database.QueryRow(`SELECT MAX(id) FROM transactions`).Scan(&neighbour))
				f.placeAfter(t, id, neighbour)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReturnsFixture(t)
			f.buyWithFee(t, "2026-02-03", "2026-02-05", nil, "")
			f.trade(t, false, f.holdingAccountID, "2026-02-10", "2026-02-12", 2, 22000)
			f.dividendOf(t, "2026-02-20", "", &f.stockCommodityID, 2000, 300, false)
			_, err := f.investmentService.Split(context.Background(), splitInput(f.investmentsTestFixture, "2026-03-01", 2, 1))
			require.NoError(t, err)
			// Bought before the split, so the split posts an adjustment journal.
			f.settledBuy(t, "2026-02-25", "2026-02-25", f.brokerCashID)

			before := joinBundleToLedger(t, f, func(file string, resolves bool) {
				require.Truef(t, resolves, "%s: nothing has a second version yet", file)
			})
			recorded := f.linkedTransactions(t)
			require.Len(t, recorded, 7)

			ids := make([]int64, 0, len(recorded))
			for id := range recorded {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			appendVersions(t, f, ids)

			for id, versionID := range f.linkedTransactions(t) {
				require.NotEqualf(t, recorded[id], versionID, "transaction %d must have a new version, or the case proves nothing", id)
			}
			after := joinBundleToLedger(t, f, func(file string, resolves bool) {
				require.Falsef(t, resolves, "%s: the version id is evidence of the first version", file)
			})
			require.Equal(t, before, after)
		})
	}
}

// linkedTransactions maps each investment transaction to its current version.
func (f *returnsFixture) linkedTransactions(t *testing.T) map[int64]int64 {
	t.Helper()
	rows, err := f.database.Query(`SELECT current.transaction_id, current.id FROM investment_operation_journal_links link
		JOIN transaction_versions recorded ON recorded.id = link.transaction_version_id
		JOIN current_transaction_versions current ON current.transaction_id = recorded.transaction_id`)
	require.NoError(t, err)
	defer rows.Close()
	versions := map[int64]int64{}
	for rows.Next() {
		var transactionID, versionID int64
		require.NoError(t, rows.Scan(&transactionID, &versionID))
		versions[transactionID] = versionID
	}
	require.NoError(t, rows.Err())
	return versions
}

// joinBundleToLedger joins every investment row that names a version to
// ledger.csv by its stable key, and returns the key and what it found: the
// posting's facts, or those of every posting of the transaction. While a row's
// version id is in ledger.csv too, both must name the same ledger row; a key
// that only finds some row could be another posting's. onVersion is told
// whether the version id is there.
func joinBundleToLedger(t *testing.T, f *returnsFixture, onVersion func(file string, resolves bool)) map[string][]ledgerJoin {
	t.Helper()
	files := exportedBundle(t, f.investmentsTestFixture)
	keyOfVersion := map[string]string{}
	byLine := map[string][]ledgerFact{}
	byTransaction := map[string][]ledgerFact{}
	for _, row := range files["ledger.csv"] {
		fact := ledgerFact{row["account_id"], row["commodity_id"], row["quantity"]}
		line := row["transaction_id"] + " " + row["posting_line_key"]
		keyOfVersion["transaction "+row["transaction_version_id"]] = row["transaction_id"]
		keyOfVersion["posting "+row["posting_version_id"]] = line
		byLine[line] = append(byLine[line], fact)
		byTransaction[row["transaction_id"]] = append(byTransaction[row["transaction_id"]], fact)
	}
	joined := map[string][]ledgerJoin{}
	for name, key := range bundleVersionKeys {
		if name == "ledger.csv" || name == "import-posting-links.csv" {
			continue
		}
		require.NotEmptyf(t, files[name], "%s has no row, so the case proves nothing for it", name)
		for _, row := range files[name] {
			if row[key.version] == "" {
				require.Emptyf(t, row[key.transaction]+row[key.line], "%s: a row without a version names no transaction", name)
				continue
			}
			kind, exported := "transaction ", row[key.transaction]
			facts := byTransaction[exported]
			if key.line != "" {
				kind, exported = "posting ", exported+" "+row[key.line]
				facts = byLine[exported]
				require.Lenf(t, facts, 1, "%s: %v", name, row)
			}
			require.NotEmptyf(t, facts, "%s does not join to ledger.csv: %v", name, row)
			recorded, resolves := keyOfVersion[kind+row[key.version]]
			onVersion(name, resolves)
			if resolves {
				require.Equalf(t, recorded, exported, "%s: the key names another ledger row than the version: %v", name, row)
			}
			joined[name] = append(joined[name], ledgerJoin{exported, facts})
		}
	}
	return joined
}
