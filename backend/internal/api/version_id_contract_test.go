package api

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A version id says which row a fact was recorded on; a new version makes it
// name something no longer current. So a schema that hands one out also hands
// out the transaction's own id (bug class 111,
// https://github.com/Rekenraam/rekenraam/issues/380).

// ownVersion lists the schemas whose bare version_id is a version of the record
// itself, found by its own id. Every other bare version_id is taken for a
// transaction's, so a new schema is checked until it is listed here.
var ownVersion = map[string]bool{
	"accounts.yaml.AccountResponse":         true,
	"transactions.yaml.TransactionResponse": true,
}

// transactionBeside gives the property that must stand beside a property that
// names transaction versions, or "" for one that names none. An expected_
// property is the reverse: the version a client sends back to be compared.
func transactionBeside(schema, property string) string {
	switch {
	case strings.HasPrefix(property, "expected_"):
		return ""
	case property == "version_id" && ownVersion[schema]:
		return "id"
	case property == "version_id":
		return "transaction_id"
	case strings.HasSuffix(property, "transaction_version_id"):
		return strings.TrimSuffix(property, "version_id") + "id"
	case strings.HasSuffix(property, "transaction_version_ids"):
		return strings.TrimSuffix(property, "version_ids") + "ids"
	}
	return ""
}

// lonelyTransactionVersions lists, by path in the document, each property that
// names a transaction version without the transaction beside it.
func lonelyTransactionVersions(node any, path string) (named int, lonely []string) {
	switch node := node.(type) {
	case map[string]any:
		if properties, ok := node["properties"].(map[string]any); ok {
			for name := range properties {
				want := transactionBeside(path, name)
				if want == "" {
					continue
				}
				named++
				if _, beside := properties[want]; !beside {
					lonely = append(lonely, path+"."+name)
				}
			}
		}
		for key, child := range node {
			childNamed, childLonely := lonelyTransactionVersions(child, path+"."+key)
			named, lonely = named+childNamed, append(lonely, childLonely...)
		}
	case []any:
		for _, child := range node {
			childNamed, childLonely := lonelyTransactionVersions(child, path+"[]")
			named, lonely = named+childNamed, append(lonely, childLonely...)
		}
	}
	return named, lonely
}

func TestEverySchemaThatNamesATransactionVersionNamesTheTransaction(t *testing.T) {
	t.Parallel()
	total := 0
	for _, pattern := range []string{"openapi.yaml", "paths/*.yaml", "components/schemas/*.yaml"} {
		files, err := filepath.Glob(filepath.Join("../../../api/openapi", pattern))
		require.NoError(t, err)
		require.NotEmpty(t, files, pattern)
		for _, file := range files {
			named, lonely := lonelyTransactionVersions(readBodyContractYAML(t, file), filepath.Base(file))
			require.Emptyf(t, lonely, "add the transaction id beside the version id; a client cannot find the transaction by a version")
			total += named
		}
	}
	require.NotZero(t, total, "the guard reads no version id at all")

	for _, properties := range []map[string]any{
		{"source_transaction_version_id": nil, "transaction_id": nil},
		{"related_transaction_version_ids": nil, "related_transaction_id": nil},
		{"version_id": nil, "id": nil},
	} {
		named, lonely := lonelyTransactionVersions(map[string]any{"properties": properties}, "spec.New")
		require.Equal(t, 1, named)
		require.Lenf(t, lonely, 1, "%v names a version without its transaction", properties)
	}
}
