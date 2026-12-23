package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A rule's updated_at is its version, so every write must move it on.
func TestNextImportRuleUpdatedAtAlwaysMovesOn(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 20, 0, 0, 500, time.UTC)
	for name, test := range map[string]struct{ stored, want string }{
		"later clock":                   {"2026-12-22T19:59:59Z", "2026-12-22T20:00:00.0000005Z"},
		"same instant":                  {"2026-12-22T20:00:00.0000005Z", "2026-12-22T20:00:00.000000501Z"},
		"clock set back":                {"2026-12-22T21:00:00Z", "2026-12-22T21:00:00.000000001Z"},
		"written before fractions were": {"2026-12-22T20:00:00Z", "2026-12-22T20:00:00.0000005Z"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := nextImportRuleUpdatedAt(test.stored, now)
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
	_, err := nextImportRuleUpdatedAt("not a time", now)
	require.Error(t, err)
}
