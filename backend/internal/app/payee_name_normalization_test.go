package app

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPayeeNameNormalizationVectors pins the server's payee name comparison
// to the vectors the transaction editor's normalizePayeeName and
// trimPayeeName are tested against (payee-matching.test.ts). The editor decides from the same
// comparison whether a typed name repeats the recorded one; when the two
// disagreed, on İ for one, the editor linked an active namesake the server
// would have kept the archived payee over (PR #111 review).
func TestPayeeNameNormalizationVectors(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/payee_name_normalization.json")
	require.NoError(t, err)
	var vectors []struct{ Name, Input, Normalized, Trimmed string }
	require.NoError(t, json.Unmarshal(raw, &vectors))
	require.NotEmpty(t, vectors)
	for _, vector := range vectors {
		assert.Equal(t, vector.Normalized, normalizePayeeNameForMatch(vector.Input), vector.Name)
		// The write path trims a supplied payee name with strings.TrimSpace
		// (cleanPayeeAssignment) before it compares or stores it.
		assert.Equal(t, vector.Trimmed, strings.TrimSpace(vector.Input), vector.Name)
	}
}

// Import review decides from the same vectors whether commit keeps a row's
// spelling as payee text (cleanOptionalText checks it as written) and whether
// the payee API would create a payee under it (cleanPayeeName collapses
// whitespace first). A browser copy that disagrees hides the only way to
// resolve a row (PR 112 review).
func TestPayeeTextCheckVectors(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/payee_text_checks.json")
	require.NoError(t, err)
	var vectors []struct {
		Name        string `json:"name"`
		Input       string `json:"input"`
		KeepsAsText bool   `json:"keeps_as_text"`
		Creatable   bool   `json:"creatable"`
	}
	require.NoError(t, json.Unmarshal(raw, &vectors))
	require.NotEmpty(t, vectors)
	for _, vector := range vectors {
		_, textErr := cleanOptionalText(vector.Input, "payee name", payeeNameMaxBytes)
		assert.Equal(t, vector.KeepsAsText, textErr == nil, vector.Name)
		_, _, createErr := cleanPayeeName(vector.Input)
		assert.Equal(t, vector.Creatable, createErr == nil, vector.Name)
	}
}
