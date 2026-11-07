package find

import (
	"sort"
	"strings"

	"github.com/sahilm/fuzzy"
)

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
		tier  int
		pos   int
		score int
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
		return x.index > y.index
	})

	out := make([]int, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.index)
	}
	return truncate(out, limit)
}

func truncate(indices []int, limit int) []int {
	if limit > 0 && len(indices) > limit {
		return indices[:limit]
	}
	return indices
}
