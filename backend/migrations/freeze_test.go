package migrations

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// migrationsFrozen says whether the chain is append-only. Issue 197
// (https://github.com/Rekenraam/rekenraam/issues/197) lifted the freeze until a
// database worth keeping exists; none does yet.
//
// Set it to true, and never back, before whichever comes first:
//
//   - creating the household database for issue 10
//     (https://github.com/Rekenraam/rekenraam/issues/10), which must come from
//     a signed candidate built at or after the re-freeze commit; or
//   - cutting the v0.1.0 tag.
//
// Right before the re-freeze, migrations 0002 onward collapse into
// 0001_initial_schema.sql under a higher baseline generation (issue 197,
// decision 2).
//
// While lifted, a migration may be rewritten, but only together with a higher
// baseline generation (PRAGMA user_version in 0001 and db.BaselineIdentity),
// re-pinned checksums below and a BREAKING DEV DATABASE notice: Goose never
// reruns an applied migration, so a rewrite without a higher generation would
// leave every existing development database silently on the old schema.
// While frozen, nothing pinned changes and the generation stays fixed.
//
// This test compares files only with the pins in the same commit, so an edit
// that also re-pins passes it, and it cannot tell a higher generation from a
// reused one. scripts/check-migration-history.py, run in CI, compares the chain
// with the base commit and refuses both. It also refuses setting this switch
// on any chain but 0001_initial_schema.sql alone.
const migrationsFrozen = false

// pinnedBaselineGeneration is the baseline generation the checksums below were
// taken under.
const pinnedBaselineGeneration = 20261122

// Every migration's checksum is pinned, frozen or not, so re-freezing is a
// one-line change. Append a checksum for every new migration when it joins
// the chain.
var pinnedMigrationChecksums = map[string]string{
	"0001_initial_schema.sql":                      "52f023a20c0f2df9451417029601ebd7bf371f1a7307b6fd0b4397b11d535459",
	"0002_category_version_delete_guard.sql":       "fa8ce2730765611d5a24d1627b4541db4d8019a570d167234985f96f0ba5235d",
	"0003_journal_entry_transfer_sides.sql":        "48ef1b18c230aedd3ebe85c6a6d1c2689fc6cbd4af37ef3afaa6ae5505ffd680",
	"0004_import_posting_links.sql":                "2cd6eeec17ea571febbfd1e4a39ed5fccd6cd3edb9bc8959b4497bcec5435c03",
	"0005_import_posting_link_history.sql":         "7e029b2e4b80e600ca9f12e1a19d33b909490015197a45a232162e4857a48704",
	"0006_import_posting_link_evidence.sql":        "0e0a6f4a4464ea4d77d32edd1dadd2387b36fcd0202137b259b8e464d1488e8a",
	"0007_investment_allocation.sql":               "11afdb718b1ea00ad59d5858faaa836275a60cd0c3b95b232300cb1a3d2474b7",
	"0008_allocation_history_references.sql":       "f660f0611f1297d91873a6b47594b05d3e109a370070beeec95c9e6f2b87eda6",
	"0009_retire_pricing_policy_base.sql":          "bb0e912ff316d3faade2c623c533462b5f496fe309403a9676395cd83be9bfd3",
	"0010_fx_work_after_holding_posting.sql":       "26f75af25ae8b8bb630c4b521bfab549b80da113b787a2c60f823f85353f96c8",
	"0011_fx_work_after_holding_demand_source.sql": "c5df5c938b47d8a9e89cf53e968732d5bd2fdcd39dcf449d3f260c902ab9c368",
	"0012_investment_split_facts_lookup.sql":       "8d887f79634e3d5cd6d66ea396ac483796be31ecc0c394d7f7bce4fe2d8d4092",
	"0013_reconciliation_policy.sql":               "d6c7f6445199cc8159b5a5c8cea55d3077278b95a3a6a02befec054f6d00302f",
	"0014_massive_split_source.sql":                "bf05a55c87678064ff17a990f4160dc0756a16ccf7171222d0ebd4ab0d774248",
	"0015_request_keys.sql":                        "527c00cac33a3bd3fc5a187eb3ae48ce24efd98d73edc250d43d3fcae22ef8ea",
	"0016_category_disable_day.sql":                "443074aaa93675230123bad07f58bcb5f862f0a7d2dee7f335eb484345cc0e22",
	"0017_home_layout.sql":                         "f9ac4b87616ad567c4d57921dd555d55498fd90e66a94373405c1522b6e33818",
	"0018_pricing_refresh_last_success.sql":        "b5cf838a88c9b936643906354f4bd7c51523304ed9610a2a7d72681b1ef3b146",
	"0019_pricing_refresh_run_order.sql":           "e9aecfaf28de16d49afba877694414d94c186b7114210b367aaeca326f59abc3",
	"0020_recurring_block_reason.sql":              "8220b369705155cb2bd47fb6a0f65fdba42c5e1507a8da3f307a53f8f0eb1658",
	"0021_import_commit_runs.sql":                  "a00d848f147b5a2e991d0a635db7d13303c05e4e934247e51fed4a06ef6002db",
	"0022_payee_drop_status.sql":                   "f5106fffa4d8ba18ef16ad0a05a63d4bcdfcebe5481e8eca8850009428820f3d",
	"0023_recorded_fact_guards.sql":                "d25f6077ddab3b98e5a9f6b5124e371373d12476ac7993e4c9515ca90dba8e29",
	"0024_price_series_pair_key.sql":               "eaf8f5e44bccf78d35b7c35887b0c2c96b1a18d31d90b5d8a1ccdc6b338a50b5",
}

const baselineMigration = "0001_initial_schema.sql"

var baselineGenerationPattern = regexp.MustCompile(`(?m)^PRAGMA user_version = (\d+);`)

// pinnedChain is what the pins promise about the migration files.
type pinnedChain struct {
	frozen     bool
	generation int
	checksums  map[string]string
}

// problems lists every way files break the pinned chain's rule, sorted.
func (chain pinnedChain) problems(files map[string][]byte) []string {
	var problems []string
	for name := range files {
		if _, pinned := chain.checksums[name]; !pinned {
			problems = append(problems, fmt.Sprintf("pin the checksum for %s", name))
		}
	}

	var changed []string
	for name, want := range chain.checksums {
		contents, present := files[name]
		if !present {
			changed = append(changed, name+" (missing)")
			continue
		}
		sum := sha256.Sum256(contents)
		if hex.EncodeToString(sum[:]) != want {
			changed = append(changed, name)
		}
	}

	generation, err := baselineGeneration(files[baselineMigration])
	if err != nil {
		return append(problems, err.Error())
	}

	switch {
	case chain.frozen:
		for _, name := range changed {
			problems = append(problems, fmt.Sprintf("append-only migrations: restore %s at its original path and bytes, and put the change in the next migration", name))
		}
		if generation != chain.generation {
			problems = append(problems, fmt.Sprintf("append-only migrations: the baseline generation stays %d", chain.generation))
		}
	case generation == chain.generation:
		for _, name := range changed {
			problems = append(problems, fmt.Sprintf("rewriting %s needs a higher baseline generation: change PRAGMA user_version in %s and db.BaselineIdentity, re-pin every checksum, and mark the commit BREAKING DEV DATABASE", name, baselineMigration))
		}
	default:
		problems = append(problems, fmt.Sprintf("baseline generation is now %d: set pinnedBaselineGeneration to it and re-pin every changed checksum", generation))
	}
	sort.Strings(problems)
	return problems
}

func baselineGeneration(baseline []byte) (int, error) {
	match := baselineGenerationPattern.FindSubmatch(baseline)
	if match == nil {
		return 0, fmt.Errorf("%s must set PRAGMA user_version to the baseline generation", baselineMigration)
	}
	return strconv.Atoi(string(match[1]))
}

func TestPinnedMigrationChecksums(t *testing.T) {
	names, err := fs.Glob(FS, "*.sql")
	require.NoError(t, err)
	files := make(map[string][]byte, len(names))
	for _, name := range names {
		files[name], err = FS.ReadFile(name)
		require.NoError(t, err)
	}

	chain := pinnedChain{frozen: migrationsFrozen, generation: pinnedBaselineGeneration, checksums: pinnedMigrationChecksums}
	assert.Empty(t, chain.problems(files))
}

// TestPinnedChainRule proves the rule TestPinnedMigrationChecksums applies, on
// a synthetic chain, in both states of the freeze.
func TestPinnedChainRule(t *testing.T) {
	baseline := func(generation int) []byte {
		return []byte("-- +goose Up\nPRAGMA user_version = " + strconv.Itoa(generation) + ";\nCREATE TABLE t (id INTEGER);\n")
	}
	checksum := func(contents []byte) string {
		sum := sha256.Sum256(contents)
		return hex.EncodeToString(sum[:])
	}
	original := map[string][]byte{
		baselineMigration:  baseline(20261122),
		"0002_forward.sql": []byte("-- +goose Up\nALTER TABLE t ADD COLUMN v TEXT;\n"),
	}
	pins := func(files map[string][]byte) map[string]string {
		pinned := make(map[string]string, len(files))
		for name, contents := range files {
			pinned[name] = checksum(contents)
		}
		return pinned
	}
	with := func(changes map[string][]byte) map[string][]byte {
		files := make(map[string][]byte, len(original))
		maps.Copy(files, original)
		for name, contents := range changes {
			if contents == nil {
				delete(files, name)
				continue
			}
			files[name] = contents
		}
		return files
	}
	editedForward := []byte("-- +goose Up\nALTER TABLE t ADD COLUMN v TEXT NOT NULL DEFAULT '';\n")
	rewritten := with(map[string][]byte{baselineMigration: baseline(20261216), "0002_forward.sql": editedForward})
	added := with(map[string][]byte{"0003_next.sql": []byte("-- +goose Up\nCREATE INDEX i ON t (v);\n")})

	for _, frozen := range []bool{false, true} {
		t.Run(fmt.Sprintf("frozen=%t", frozen), func(t *testing.T) {
			chain := pinnedChain{frozen: frozen, generation: 20261122, checksums: pins(original)}
			assert.Empty(t, chain.problems(original), "the pinned chain itself")
			assert.Equal(t, []string{"pin the checksum for 0003_next.sql"}, chain.problems(added), "a new migration must be pinned")
			assert.Empty(t, pinnedChain{frozen: frozen, generation: 20261122, checksums: pins(added)}.problems(added), "a pinned new migration")
			assert.NotEmpty(t, chain.problems(with(map[string][]byte{"0002_forward.sql": editedForward})), "an edit with the old generation")
			assert.NotEmpty(t, chain.problems(with(map[string][]byte{"0002_forward.sql": nil})), "a deleted migration with the old generation")
			assert.NotEmpty(t, chain.problems(rewritten), "a new generation the pins were not taken under")
		})
	}

	// While lifted, a rewrite or a collapse passes once it carries a new
	// generation and its pins are re-taken under it. (While frozen, the pins
	// only ever gain entries; scripts/check-migration-history.py holds them to
	// that against the base commit.)
	assert.Empty(t, pinnedChain{generation: 20261216, checksums: pins(rewritten)}.problems(rewritten), "a re-pinned rewrite")
	collapsed := map[string][]byte{baselineMigration: append(baseline(20261216), "ALTER TABLE t ADD COLUMN v TEXT;\n"...)}
	assert.Empty(t, pinnedChain{generation: 20261216, checksums: pins(collapsed)}.problems(collapsed), "a re-pinned collapse")
	assert.Equal(t,
		[]string{"rewriting 0002_forward.sql (missing) needs a higher baseline generation: change PRAGMA user_version in 0001_initial_schema.sql and db.BaselineIdentity, re-pin every checksum, and mark the commit BREAKING DEV DATABASE"},
		pinnedChain{generation: 20261122, checksums: pins(original)}.problems(with(map[string][]byte{"0002_forward.sql": nil})),
		"a collapse under the old generation")
}
