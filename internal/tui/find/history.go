package find

import (
	"sort"
	"strings"

	"github.com/sahilm/fuzzy"
)

// FilterHistory filters submitted prompts for the history picker. Items are assumed to be
// oldest-first (the order the composer appends them in); the returned values are indices
// into items, best first, and newest first among equally good matches.
//
// An empty or whitespace-only query returns every index newest first. Otherwise matching is
// case-insensitive: exact matches rank above prefix matches, prefix matches above substring
// matches, and those above fuzzy subsequence matches. limit > 0 caps the result; limit <= 0
// means no cap.
func FilterHistory(items []string, query string, limit int) []int {
	query = strings.TrimSpace(query)
	if query == "" {
		out := make([]int, 0, len(items))
		for i := len(items) - 1; i >= 0; i-- {
			out = append(out, i)
		}
		return truncate(out, limit)
	}

	lowerQuery := strings.ToLower(query)
	type entry struct {
		index int
		tier  int // 0 exact, 1 prefix, 2 substring, 3 fuzzy
		pos   int // start of a substring match
		score int // fuzzy score, higher is better
	}
	entries := make([]entry, 0, len(items))
	ranked := make([]bool, len(items))
	for i, item := range items {
		lower := strings.ToLower(item)
		switch {
		case lower == lowerQuery:
			entries = append(entries, entry{index: i, tier: 0})
			ranked[i] = true
		case strings.HasPrefix(lower, lowerQuery):
			entries = append(entries, entry{index: i, tier: 1})
			ranked[i] = true
		case strings.Contains(lower, lowerQuery):
			entries = append(entries, entry{index: i, tier: 2, pos: strings.Index(lower, lowerQuery)})
			ranked[i] = true
		}
	}
	for _, match := range fuzzy.Find(query, items) {
		if ranked[match.Index] {
			continue
		}
		entries = append(entries, entry{index: match.Index, tier: 3, score: match.Score})
	}

	sort.SliceStable(entries, func(a, b int) bool {
		x, y := entries[a], entries[b]
		if x.tier != y.tier {
			return x.tier < y.tier
		}
		if x.pos != y.pos {
			return x.pos < y.pos
		}
		if x.score != y.score {
			return x.score > y.score
		}
		return x.index > y.index // newest first
	})

	out := make([]int, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.index)
	}
	return truncate(out, limit)
}

// truncate applies FilterHistory's limit convention.
func truncate(indices []int, limit int) []int {
	if limit > 0 && len(indices) > limit {
		return indices[:limit]
	}
	return indices
}
