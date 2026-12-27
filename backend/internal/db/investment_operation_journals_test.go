package db

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	operationLinkTable  = "investment_operation_journal_links"
	currentVersionTable = "current_transaction_versions"
	versionIDColumn     = `\b(?:(\w+)\.)?(id|\w*transaction_version_id)\b`
)

var (
	sqlComment          = regexp.MustCompile(`--[^\n]*`)
	fromTable           = regexp.MustCompile(`(?i)\bFROM\s+(\w+)`)
	operationLinkAlias  = regexp.MustCompile(`\b` + operationLinkTable + `\s+(?:AS\s+)?(\w+)`)
	currentVersionAlias = regexp.MustCompile(`\b` + currentVersionTable + `\s+(?:AS\s+)?(\w+)`)
	plainVersionAlias   = regexp.MustCompile(`\btransaction_versions\s+(?:AS\s+)?(\w+)`)
	versionIDMatch      = regexp.MustCompile(`(?i)` + versionIDColumn + `\s*(?:=|\bIS\b|(?:\bNOT\s+)?\bIN\b)\s*(\(\s*SELECT\s+(?:DISTINCT\s+)?)?` + versionIDColumn)
)

// operationLinkVersionJoins returns the version ids a query makes equal to an
// operation link's recorded version, directly or through other tables, other
// than those of plain transaction_versions rows, which are the recorded version
// whatever came after it. An alias the query does not declare counts as current.
func operationLinkVersionJoins(query string) []string {
	query = sqlComment.ReplaceAllString(query, "")
	names := func(table string, alias *regexp.Regexp) map[string]bool {
		found := map[string]bool{table: true}
		for _, match := range alias.FindAllStringSubmatch(query, -1) {
			found[match[1]] = true
		}
		return found
	}
	links := names(operationLinkTable, operationLinkAlias)
	current := names(currentVersionTable, currentVersionAlias)
	recorded := names("transaction_versions", plainVersionAlias)

	// A column without an alias belongs to the nearest FROM: the one before it,
	// or the one after it when it is what a subquery selects.
	type column struct{ table, name string }
	columnAt := func(match []int, group int, selected bool) column {
		name := query[match[group+2]:match[group+3]]
		if match[group] >= 0 {
			return column{query[match[group]:match[group+1]], name}
		}
		if selected {
			if from := fromTable.FindStringSubmatch(query[match[1]:]); from != nil {
				return column{from[1], name}
			}
		} else if before := fromTable.FindAllStringSubmatch(query[:match[0]], -1); len(before) > 0 {
			return column{before[len(before)-1][1], name}
		}
		return column{"", name}
	}
	equal := map[column][]column{}
	for _, match := range versionIDMatch.FindAllStringSubmatchIndex(query, -1) {
		left, right := columnAt(match, 2, false), columnAt(match, 8, match[6] >= 0)
		equal[left] = append(equal[left], right)
		equal[right] = append(equal[right], left)
	}

	var joins []string
	reached := map[column]bool{}
	var follow func(column)
	follow = func(from column) {
		if reached[from] {
			return
		}
		reached[from] = true
		if from.name == "id" && (current[from.table] || !recorded[from.table]) {
			joins = append(joins, from.table+".id")
		}
		for _, next := range equal[from] {
			follow(next)
		}
	}
	for start := range equal {
		if links[start.table] && start.name == "transaction_version_id" {
			follow(start)
		}
	}
	return joins
}

// Issue 337: a reader that looks for an operation link on a transaction's
// current version loses the operation once the transaction is reconciled,
// cleared or reordered. Such a reader joins operationJournals instead.
func TestOperationLinksAreNeverJoinedToACurrentVersion(t *testing.T) {
	t.Parallel()
	for name, form := range map[string]struct {
		query string
		want  int
	}{
		"joined to the current version (shipped)": {`FROM investment_operation_journal_links l
			JOIN current_transaction_versions tv ON tv.id = l.transaction_version_id`, 1},
		"compared with an outer alias (shipped)": {`EXISTS (SELECT 1 FROM investment_operation_journal_links l WHERE l.transaction_version_id = tv.id)`, 1},
		"no alias on the column":                 {`EXISTS (SELECT 1 FROM investment_operation_journal_links WHERE transaction_version_id = tv.id)`, 1},
		"no alias, sides swapped":                {`EXISTS (SELECT 1 FROM investment_operation_journal_links WHERE tv.id = transaction_version_id)`, 1},
		"IN": {`FROM current_transaction_versions tv
			WHERE tv.id IN (SELECT l.transaction_version_id FROM investment_operation_journal_links l)`, 1},
		"NOT IN": {`FROM current_transaction_versions tv
			WHERE tv.id NOT IN (SELECT l.transaction_version_id FROM investment_operation_journal_links l)`, 1},
		"IN, no alias anywhere": {`FROM current_transaction_versions
			WHERE id IN (SELECT DISTINCT transaction_version_id FROM investment_operation_journal_links)`, 1},
		"IN, from the link": {`FROM investment_operation_journal_links
			WHERE transaction_version_id IN (SELECT id FROM current_transaction_versions)`, 1},
		"through postings": {`FROM investment_operation_journal_links l
			JOIN posting_versions pv ON pv.transaction_version_id = l.transaction_version_id
			JOIN current_transaction_versions tv ON tv.id = pv.transaction_version_id`, 1},
		"through the recorded version": {`FROM investment_operation_journal_links l
			JOIN transaction_versions v ON v.id = l.transaction_version_id
			JOIN current_transaction_versions tv ON tv.id = v.id`, 1},
		"alias also names a recorded version": {`FROM current_transaction_versions v
			JOIN investment_operation_journal_links l ON l.transaction_version_id = v.id
			WHERE EXISTS (SELECT 1 FROM transaction_versions v WHERE v.version_seq = 1)`, 1},
		"the recorded version": {`FROM investment_operation_journal_links l
			JOIN transaction_versions tv ON tv.id = l.transaction_version_id`, 0},
		"the recorded version, IN": {`FROM transaction_versions
			WHERE id IN (SELECT transaction_version_id FROM investment_operation_journal_links)`, 0},
		"through the transaction to the current postings": {`FROM investment_operation_journal_links l
			JOIN transaction_versions v ON v.id = l.transaction_version_id
			JOIN current_transaction_versions tv ON tv.transaction_id = v.transaction_id
			JOIN posting_versions pv ON pv.transaction_version_id = tv.id`, 0},
	} {
		assert.Len(t, operationLinkVersionJoins(form.query), form.want, name)
	}

	linkReaders := 0
	for _, dir := range []string{".", "../app"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		require.NoError(t, err)
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			require.NoError(t, err)
			ast.Inspect(parsed, func(node ast.Node) bool {
				literal, ok := node.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true
				}
				query, err := strconv.Unquote(literal.Value)
				require.NoError(t, err)
				if operationLinkAlias.MatchString(query) {
					linkReaders++
				}
				for _, join := range operationLinkVersionJoins(query) {
					t.Errorf("%s: %s is matched with an operation link's recorded version; join operationJournals on transaction_id", file, join)
				}
				return true
			})
		}
	}
	require.Greater(t, linkReaders, 30, "the scan must reach the link's readers")
}

// One link lookup per listed row, so it starts from the row's transaction.
func TestSystemLabelReadsOnlyTheRowsOwnTransaction(t *testing.T) {
	t.Parallel()
	database := newRecurringTestDatabase(t)
	details := explainQueryPlan(t, database, `SELECT `+systemLabelColumn+` FROM transactions t WHERE t.id = ?`, 1)
	assertPlanStaysOnPageRows(t, details)
	plan := strings.Join(details, "\n")
	assert.Contains(t, plan, "SEARCH recorded USING COVERING INDEX sqlite_autoindex_transaction_versions_1 (transaction_id=?)", plan)
}

// The whole-book reads cost what the operations cost: only the links are
// scanned, and each reaches its transaction's current version directly.
func TestOperationLedgerReadsStartFromTheLinks(t *testing.T) {
	t.Parallel()
	database := newRecurringTestDatabase(t)
	for name, query := range map[string]string{
		"net worth": investmentOperationLinksQuery,
		"returns":   returnsOperationLinksQuery,
	} {
		assert.Containsf(t, query, operationJournals, name)
		assertPlanStaysOnPageRows(t, explainQueryPlan(t, database, query, 1), "SCAN recorded_link")
	}
}
