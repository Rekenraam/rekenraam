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

var (
	operationLinkAlias = regexp.MustCompile(`\binvestment_operation_journal_links\s+(?:AS\s+)?(\w+)`)
	plainVersionAlias  = regexp.MustCompile(`(?:^|[^_\w])transaction_versions\s+(?:AS\s+)?(\w+)`)
	versionIDEquality  = regexp.MustCompile(`\b(\w+)\.(id|transaction_version_id)\s*=\s*(\w+)\.(id|transaction_version_id)\b`)
)

// operationLinkVersionJoins returns the comparisons in a query that match an
// operation link's recorded version with anything but a plain
// transaction_versions row, which reads the version whatever came after it.
func operationLinkVersionJoins(query string) []string {
	links, recorded := map[string]bool{"investment_operation_journal_links": true}, map[string]bool{"transaction_versions": true}
	for _, match := range operationLinkAlias.FindAllStringSubmatch(query, -1) {
		links[match[1]] = true
	}
	for _, match := range plainVersionAlias.FindAllStringSubmatch(query, -1) {
		recorded[match[1]] = true
	}
	var joins []string
	for _, match := range versionIDEquality.FindAllStringSubmatch(query, -1) {
		link, linkColumn, version, versionColumn := match[1], match[2], match[3], match[4]
		if linkColumn == "id" {
			link, linkColumn, version, versionColumn = version, versionColumn, link, linkColumn
		}
		if linkColumn == "transaction_version_id" && versionColumn == "id" && links[link] && !recorded[version] {
			joins = append(joins, match[0])
		}
	}
	return joins
}

// Issue 337: a reader that looks for an operation link on a transaction's
// current version loses the operation once the transaction is reconciled,
// cleared or reordered. Such a reader joins operationJournals instead.
func TestOperationLinksAreNeverJoinedToACurrentVersion(t *testing.T) {
	t.Parallel()
	// The forms that shipped, and the one that reads the recorded version.
	for query, want := range map[string]int{
		`FROM investment_operation_journal_links l JOIN current_transaction_versions tv ON tv.id = l.transaction_version_id`: 1,
		`EXISTS (SELECT 1 FROM investment_operation_journal_links l WHERE l.transaction_version_id = tv.id)`:                 1,
		`FROM investment_operation_journal_links l JOIN transaction_versions tv ON tv.id = l.transaction_version_id`:         0,
	} {
		require.Len(t, operationLinkVersionJoins(query), want, query)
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
					t.Errorf("%s: %q reads an operation link on one version only; join operationJournals on transaction_id", file, join)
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
