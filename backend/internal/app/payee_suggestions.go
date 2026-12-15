package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"rekenraam/backend/internal/db"
)

const payeeSuggestionLimit = 5

// PayeeSuggestionBatchLimit bounds one batch lookup; a client splits a longer
// list of names into batches of this size.
const PayeeSuggestionBatchLimit = 100

// payeeLookupNameMaxBytes bounds one name in a batch lookup. A stored payee
// name is at most payeeNameMaxBytes, and a name equal to it except in case is
// at most three times as long: the three-byte Kelvin sign lowercases to the
// one-byte "k". Import review sends names in their own case, since
// lowercasing can lengthen one ("Ⱥ" is two bytes, "ⱥ" three), so a longer
// limit than a payee name's keeps every possible exact match in reach.
const payeeLookupNameMaxBytes = 3 * payeeNameMaxBytes

type PayeeSuggestion struct {
	ID    int64
	Name  string
	Exact bool
}

// PayeeSuggestions ranks the active payees against one query. A blank query
// lists the most used payees instead: those used in the last 365 days, by
// usage weight (https://github.com/Rekenraam/rekenraam/issues/182).
func (s *PayeeService) PayeeSuggestions(ctx context.Context, query string) ([]PayeeSuggestion, error) {
	trimmed := strings.TrimSpace(query)
	if len(trimmed) > payeeNameMaxBytes {
		return nil, ValidationError{Message: "payee suggestion query must contain at most 200 bytes"}
	}
	if trimmed != "" {
		results, err := s.PayeeSuggestionsFor(ctx, []string{query})
		if err != nil {
			return nil, err
		}
		return results[0], nil
	}
	names, err := s.suggestionCandidates(ctx)
	if err != nil {
		return nil, err
	}
	return recentPayees(names), nil
}

// PayeeSuggestionsFor ranks every query against one read of the active
// payees, so import review checks a statement's names in one request
// (https://github.com/Rekenraam/rekenraam/issues/64). Results follow the
// order of the queries.
func (s *PayeeService) PayeeSuggestionsFor(ctx context.Context, queries []string) ([][]PayeeSuggestion, error) {
	if len(queries) == 0 || len(queries) > PayeeSuggestionBatchLimit {
		return nil, ValidationError{Message: fmt.Sprintf("payee suggestion batch must contain 1 to %d names", PayeeSuggestionBatchLimit)}
	}
	trimmed := make([]string, len(queries))
	for index, query := range queries {
		trimmed[index] = strings.TrimSpace(query)
		if trimmed[index] == "" || len(trimmed[index]) > payeeLookupNameMaxBytes {
			return nil, ValidationError{Message: fmt.Sprintf("payee lookup names must contain 1 to %d bytes", payeeLookupNameMaxBytes)}
		}
	}
	names, err := s.suggestionCandidates(ctx)
	if err != nil {
		return nil, err
	}

	results := make([][]PayeeSuggestion, len(trimmed))
	for index, query := range trimmed {
		ranked, err := rankPayeeSuggestions(ctx, names, query)
		if err != nil {
			return nil, err
		}
		results[index] = ranked
	}
	return results, nil
}

// suggestionCandidates reads every active payee with its usage as of the
// owner's day, which the read pins once for both the names and the usage.
func (s *PayeeService) suggestionCandidates(ctx context.Context) ([]db.PayeeName, error) {
	ctx, err := s.settings.referenceContext(ctx, s.now())
	if err != nil {
		return nil, err
	}
	today, err := pinnedOwnerDay(ctx)
	if err != nil {
		return nil, err
	}
	return s.suggestions.ListAllActivePayeeNames(ctx, BookID, today)
}

// recentPayees lists the payees used in the last 365 days, most used first.
func recentPayees(names []db.PayeeName) []PayeeSuggestion {
	used := make([]rankedPayee, 0, len(names))
	for _, name := range names {
		if name.UsageWeight > 0 {
			used = append(used, rankedPayee{name: name})
		}
	}
	slices.SortFunc(used, compareRankedPayees)
	result := make([]PayeeSuggestion, 0, payeeSuggestionLimit)
	for _, match := range used[:min(len(used), payeeSuggestionLimit)] {
		result = append(result, PayeeSuggestion{ID: match.name.ID, Name: match.name.Name})
	}
	return result
}

func rankPayeeSuggestions(ctx context.Context, names []db.PayeeName, query string) ([]PayeeSuggestion, error) {
	normalized := normalizePayeeNameForMatch(query)
	terms := payeeNameTerms(normalized)
	best := make([]rankedPayee, 0, payeeSuggestionLimit+1)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		match := rankedPayee{name: name, exact: name.NormalizedName == normalized}
		if !match.exact {
			match.score, match.prefix = payeeSuggestionScore(terms, payeeNameTerms(name.NormalizedName))
			if match.score == 0 {
				continue
			}
		}
		best = append(best, match)
		slices.SortFunc(best, compareRankedPayees)
		if len(best) > payeeSuggestionLimit {
			best = best[:payeeSuggestionLimit]
		}
	}

	result := make([]PayeeSuggestion, 0, len(best))
	for _, match := range best {
		result = append(result, PayeeSuggestion{ID: match.name.ID, Name: match.name.Name, Exact: match.exact})
	}
	return result, nil
}

type rankedPayee struct {
	name  db.PayeeName
	exact bool
	// prefix is true when every query term is a word of the name or the
	// start of one; a match that needs typo tolerance for any term is not.
	prefix bool
	score  int
}

// compareRankedPayees orders matches by tier (exact, prefix, near), then
// term score, then usage weight, then last use, then name and ID. Text
// strength comes before usage, so a whole-word match is never outranked by
// a busier payee that only starts with the query; usage decides where the
// text cannot (https://github.com/Rekenraam/rekenraam/issues/182).
func compareRankedPayees(a, b rankedPayee) int {
	return cmp.Or(
		compareTrue(a.exact, b.exact),
		compareTrue(a.prefix, b.prefix),
		cmp.Compare(b.score, a.score),
		cmp.Compare(b.name.UsageWeight, a.name.UsageWeight),
		cmp.Compare(b.name.LastUsedOn, a.name.LastUsedOn),
		cmp.Compare(a.name.NormalizedName, b.name.NormalizedName),
		cmp.Compare(a.name.ID, b.name.ID),
	)
}

// compareTrue orders true before false.
func compareTrue(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}

func payeeNameTerms(name string) []string {
	return strings.FieldsFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
}

// payeeSuggestionScore sums each query term's best match against the name's
// words: 3 for an equal word, 2 for a word it starts, 1 for a near word.
// prefix reports whether every term scored 2 or more.
func payeeSuggestionScore(query, name []string) (score int, prefix bool) {
	prefix = len(query) > 0
	for _, term := range query {
		best := 0
		for _, word := range name {
			switch {
			case word == term:
				best = 3
			case strings.HasPrefix(word, term):
				best = max(best, 2)
			case best == 0 && payeeTermsNear(term, word):
				best = 1
			}
		}
		score += best
		prefix = prefix && best >= 2
	}
	return score, prefix
}

func payeeTermsNear(term, word string) bool {
	// Retain the editor's tolerance of about 30% edits per typed term.
	length := utf8.RuneCountInString(term)
	limit := (3*length + 5) / 10
	wordLength := utf8.RuneCountInString(word)
	if limit == 0 || wordLength < length-limit || wordLength > length+limit {
		return false
	}

	// Levenshtein distance with one row, bounded by the request's term length.
	typed := []rune(term)
	row := make([]int, len(typed)+1)
	for i := range row {
		row[i] = i
	}
	for _, letter := range word {
		diagonal := row[0]
		row[0]++
		for i, target := range typed {
			above := row[i+1]
			cost := 0
			if letter != target {
				cost = 1
			}
			row[i+1] = min(row[i]+1, above+1, diagonal+cost)
			diagonal = above
		}
	}
	return row[len(typed)] <= limit
}
