package api

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Read-only POSTs (#113): an operation that only reads but takes its input as
// a POST body is marked `x-read-only: true` in the spec, and the app shell's
// write middleware refreshes nothing after it. The frontend keeps the same set
// as READ_ONLY_POSTS; these tests keep the two equal and keep writes out.

const readOnlyPostsFrontendFile = "../../../frontend/src/lib/api/write-requests.ts"

// POSTs whose name reads like a preview but which write; each must stay
// unmarked.
var previewNamedWrites = map[string]string{
	"/api/v1/reconciliations/{reconciliation_id}/preview": "saves the session's selection and records an audit event",
}

type specPostOperation struct {
	readOnly    bool
	summary     string
	description string
}

// specPostOperations reads every POST operation in the spec by path template,
// and fails when x-read-only appears on any other method.
func specPostOperations(t *testing.T) map[string]specPostOperation {
	t.Helper()
	root := "../../../api/openapi"
	spec := readBodyContractYAML(t, root+"/openapi.yaml")
	operations := map[string]specPostOperation{}
	for path, value := range spec["paths"].(map[string]any) {
		pathFile := filepath.Join(root, value.(map[string]any)["$ref"].(string))
		for method, value := range readBodyContractYAML(t, pathFile) {
			operation, ok := value.(map[string]any)
			if !ok {
				continue
			}
			marker, marked := operation["x-read-only"]
			if marked {
				assert.Equal(t, true, marker, "%s %s: x-read-only takes only the value true", method, path)
			}
			if method != "post" {
				assert.False(t, marked, "%s %s: only a POST can be marked x-read-only", method, path)
				continue
			}
			summary, _ := operation["summary"].(string)
			description, _ := operation["description"].(string)
			operations[path] = specPostOperation{readOnly: marked, summary: summary, description: description}
		}
	}
	return operations
}

// frontendReadOnlyPosts reads the READ_ONLY_POSTS literal from the frontend.
func frontendReadOnlyPosts(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(readOnlyPostsFrontendFile)
	require.NoError(t, err)
	block := regexp.MustCompile(`(?s)export const READ_ONLY_POSTS = \[(.*?)\] as const;`).FindSubmatch(raw)
	require.NotNil(t, block, "READ_ONLY_POSTS literal not found in %s", readOnlyPostsFrontendFile)
	body := string(block[1])
	entries := regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(body, -1)
	templates := make([]string, 0, len(entries))
	for _, entry := range entries {
		templates = append(templates, entry[1])
	}
	leftover := strings.TrimSpace(regexp.MustCompile(`'[^']*'|,|\s`).ReplaceAllString(body, ""))
	require.Empty(t, leftover, "READ_ONLY_POSTS holds only plain string literals")
	return templates
}

var readVerbs = map[string]bool{"Preview": true, "Analyze": true, "Suggest": true}

// persistenceVerbs say an operation stores something; actionVerbs add every
// other verb a write POST's summary starts with.
// TestWriteClaimRecognisesEveryWritePOST keeps actionVerbs complete.
var (
	persistenceVerbs = wordSet("record create post save commit write store persist insert update delete void archive add append queue enqueue generate")
	actionVerbs      = wordSet("accept activate begin change choose close complete correct disable discard finish ignore link mark move place refresh reopen replace request resolve restore retire retry reverse revoke run seed set skip start transfer turn unlink unvoid re-enqueue soft-delete")
	sentenceEnd      = regexp.MustCompile(`[.!?]\s+`)
	claimWord        = regexp.MustCompile(`[A-Za-z][A-Za-z_-]*`)
)

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for word := range strings.FieldsSeq(words) {
		set[word] = true
	}
	return set
}

// writeVerb returns the base form of a write verb and whether word is its
// third-person form ("creates"), or "" when word is not one.
func writeVerb(word string) (string, bool) {
	word = strings.ToLower(word)
	known := func(base string) bool { return persistenceVerbs[base] || actionVerbs[base] }
	if known(word) {
		return word, false
	}
	for _, suffix := range []string{"es", "s"} {
		if base, ok := strings.CutSuffix(word, suffix); ok && known(base) {
			return base, true
		}
	}
	return "", false
}

// writeClaim names what in an operation's text says it writes, or returns ""
// when nothing does (#113, PR 139 review). The summary must start with a read
// verb. In the summary and each sentence of the description:
//   - a write verb coordinated with another ("Preview and save", "Validate
//     and create", "then post") claims a write;
//   - a persistence verb opening a sentence ("Create the rule.") or in the
//     third person anywhere ("records an audit event") claims a write.
//
// A denial passes: "creates no template", "without writes", "writes
// nothing", "does not persist anything" (the "not", not the "anything"). So does a hypothetical ("the replacement would post"), and a noun
// such as "commit rechecks everything" mid-sentence.
func writeClaim(summary, description string) string {
	if first, _, _ := strings.Cut(strings.TrimSpace(summary), " "); !readVerbs[first] {
		return "summary starts with " + strconv.Quote(first) + ", not a read verb"
	}
	for _, text := range []string{summary, description} {
		for _, sentence := range sentenceEnd.Split(strings.TrimSpace(text), -1) {
			words := claimWord.FindAllString(sentence, -1)
			for i, word := range words {
				base, thirdPerson := writeVerb(word)
				if base == "" || deniedAt(words, i) {
					continue
				}
				previous := ""
				if i > 0 {
					previous = strings.ToLower(words[i-1])
				}
				if i > 1 && strings.HasSuffix(previous, "ly") {
					previous = strings.ToLower(words[i-2]) // "and atomically retire"
				}
				if !thirdPerson && (previous == "and" || previous == "then" || previous == "also") {
					return strconv.Quote(previous+" "+word) + " claims a write"
				}
				if persistenceVerbs[base] && (i == 0 || thirdPerson) {
					return strconv.Quote(word) + " claims a write"
				}
			}
		}
	}
	return ""
}

func deniedAt(words []string, i int) bool {
	if i > 0 {
		switch strings.ToLower(words[i-1]) {
		case "no", "not", "never", "without":
			return true
		}
	}
	if i+1 < len(words) {
		switch strings.ToLower(words[i+1]) {
		case "no", "nothing":
			return true
		}
	}
	return false
}

func TestWriteClaimRejectsWriteDescriptions(t *testing.T) {
	t.Parallel()
	for summary, description := range map[string]string{
		"Record an investment sell (disposes lots, computes realized gain)": "",
		"Create a preview-time import rule":                                 "",
		"Post a draft transaction":                                          "",
		"Replace a short cover — preview reconciliation and gain impact":    "",
		"Preview a short sale reversal":                                     "Posts an exact inverse of a named short sale.",
		"Preview reconciliation selection":                                  "Saves the posted selection and records an audit event.",
		"Suggest payees":                                                    "Creates a payee for each unknown name.",
		// PR 139 review: an imperative or coordinated write claim.
		"Preview and save a recurring template": "Validate and create a recurring template.",
		"Preview a recurring template":          "Validate and create a recurring template.",
		"Preview a template, then post it":      "",
		"Preview a template":                    "Checks the schedule. Create the template when it is valid.",
		"Preview and atomically retire a price": "",
		// PR 139 second review: "anything" is not a denial on its own.
		"Preview a caller-supplied template": "Saves anything supplied by the caller as a recurring template.",
	} {
		assert.NotEmpty(t, writeClaim(summary, description), "%q / %q", summary, description)
	}
	for summary, description := range map[string]string{
		"Preview an unsaved recurring schedule":                              "Read-only enumeration; creates no template, draft, audit or occurrence.",
		"Preview a write-off (lot selection and realized loss, no writes)":   "",
		"Preview which reconciliation checkpoints a sell would invalidate":   "Runs the writer in a rolled-back transaction and persists nothing.",
		"Suggest active payees for several names at once":                    "Creates no payee and writes nothing.",
		"Analyze a CSV file before configuring its column mapping":           "",
		"Preview import commit":                                              "Inconsistent amounts return 400 without writes.",
		"Preview a short cover replacement — reconciliation and gain impact": "The replacement would post an inverse and replay the position.",
		"Preview a split or reverse split":                                   "No idempotency token or write occurs; commit rechecks everything.",
		"Preview reconciliation impact of creating a new transaction":        "Does not persist anything.",
	} {
		assert.Empty(t, writeClaim(summary, description), "%q / %q", summary, description)
	}
}

// The verb lists must know every write in the spec: each write POST's summary,
// coordinated after a read verb, is a write claim. A new write whose summary
// starts with an unlisted verb fails here until the verb is added.
func TestWriteClaimRecognisesEveryWritePOST(t *testing.T) {
	t.Parallel()
	for path, operation := range specPostOperations(t) {
		if operation.readOnly {
			continue
		}
		if _, previewNamed := previewNamedWrites[path]; previewNamed {
			continue
		}
		summary := strings.TrimSpace(operation.summary)
		require.NotEmpty(t, summary, "POST %s has no summary", path)
		probe := "Preview and " + strings.ToLower(summary[:1]) + summary[1:]
		assert.NotEmpty(t, writeClaim(probe, ""), "POST %s: add the first verb of %q to actionVerbs", path, summary)
	}
}

func TestReadOnlyPostsMatchTheFrontendExemptions(t *testing.T) {
	t.Parallel()
	operations := specPostOperations(t)
	var marked []string
	for path, operation := range operations {
		if !operation.readOnly {
			continue
		}
		marked = append(marked, path)
		assert.Empty(t, writeClaim(operation.summary, operation.description), "POST %s is marked x-read-only", path)
		_, write := previewNamedWrites[path]
		assert.False(t, write, "POST %s writes: %s", path, previewNamedWrites[path])
	}
	frontend := frontendReadOnlyPosts(t)
	sort.Strings(marked)
	sort.Strings(frontend)
	require.Contains(t, marked, "/api/v1/recurring/preview")
	assert.Equal(t, marked, frontend, "the spec's x-read-only POSTs and READ_ONLY_POSTS in %s differ", readOnlyPostsFrontendFile)
}

// A POST named like a preview is either marked or listed as a known write, so
// a new preview cannot silently cost the shell a round of refetches.
func TestPreviewNamedPostsAreMarkedOrKnownWrites(t *testing.T) {
	t.Parallel()
	operations := specPostOperations(t)
	for path := range previewNamedWrites {
		operation, ok := operations[path]
		require.True(t, ok, "known write POST %s is not in the spec", path)
		assert.False(t, operation.readOnly, "POST %s writes: %s", path, previewNamedWrites[path])
	}
	previewName := regexp.MustCompile(`/(preview|preview-commit|reconciliation-impact)$`)
	for path, operation := range operations {
		if _, write := previewNamedWrites[path]; write || !previewName.MatchString(path) {
			continue
		}
		assert.True(t, operation.readOnly, "POST %s is named like a preview: mark it x-read-only or list it in previewNamedWrites", path)
	}
}

// The frontend matches a concrete path against each template, with a
// parameter standing for one segment. A marked template must not match a path
// that an unmarked POST also serves.
func TestReadOnlyPostTemplatesDoNotOverlapWrites(t *testing.T) {
	t.Parallel()
	operations := specPostOperations(t)
	for readPath, read := range operations {
		if !read.readOnly {
			continue
		}
		for writePath, write := range operations {
			if write.readOnly {
				continue
			}
			assert.False(t, pathTemplatesOverlap(readPath, writePath), "read-only POST %s also matches write POST %s", readPath, writePath)
		}
	}
}

func pathTemplatesOverlap(a, b string) bool {
	left, right := strings.Split(a, "/"), strings.Split(b, "/")
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] && !isTemplateParameter(left[i]) && !isTemplateParameter(right[i]) {
			return false
		}
	}
	return true
}

func isTemplateParameter(segment string) bool {
	return strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}")
}
