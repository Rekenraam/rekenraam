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

// lonelyTransactionVersions lists, by path in the document, each property that
// names a transaction version without the transaction beside it. An expected_
// property is the reverse: the version a client sends back to be compared.
func lonelyTransactionVersions(node any, path string) (named int, lonely []string) {
	switch node := node.(type) {
	case map[string]any:
		if properties, ok := node["properties"].(map[string]any); ok {
			for name := range properties {
				if !strings.HasSuffix(name, "transaction_version_id") || strings.HasPrefix(name, "expected_") {
					continue
				}
				named++
				if _, beside := properties[strings.TrimSuffix(name, "version_id")+"id"]; !beside {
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

	alone := map[string]any{"Price": map[string]any{"properties": map[string]any{"source_transaction_version_id": nil, "transaction_id": nil}}}
	_, lonely := lonelyTransactionVersions(alone, "spec")
	require.Equal(t, []string{"spec.Price.source_transaction_version_id"}, lonely, "another transaction's id does not count")
}
