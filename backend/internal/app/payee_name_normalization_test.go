package app

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPayeeNameNormalizationVectors pins the server's payee name comparison
// to the vectors the transaction editor's normalizePayeeName is tested
// against (payee-matching.test.ts). The editor decides from the same
// comparison whether a typed name repeats the recorded one; when the two
// disagreed, on İ for one, the editor linked an active namesake the server
// would have kept the archived payee over (PR #111 review).
func TestPayeeNameNormalizationVectors(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/payee_name_normalization.json")
	require.NoError(t, err)
	var vectors []struct{ Name, Input, Normalized string }
	require.NoError(t, json.Unmarshal(raw, &vectors))
	require.NotEmpty(t, vectors)
	for _, vector := range vectors {
		assert.Equal(t, vector.Normalized, normalizePayeeNameForMatch(vector.Input), vector.Name)
	}
}
