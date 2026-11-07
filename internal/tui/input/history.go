package input

import "strings"

// History returns a copy of submitted entries, oldest first.
func (m *Model) History() []string {
	out := make([]string, len(m.history))
	copy(out, m.history)
	return out
}

// SetHistory replaces history (oldest first) and resets browsing state.
// Empty/whitespace-only entries are dropped.
func (m *Model) SetHistory(items []string) {
	m.history = m.history[:0]
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		m.history = append(m.history, item)
	}
	m.resetBrowsing()
}

// SearchHistory returns matching entries newest first. Matching is a
// case-insensitive substring test; an empty query returns all entries.
func (m *Model) SearchHistory(query string) []string {
	indices := m.HistoryMatches(query)
	out := make([]string, 0, len(indices))
	for _, index := range indices {
		out = append(out, m.history[index])
	}
	return out
}

// HistoryMatches returns indices into History() for entries matching query,
// newest first. The app can render a searchable picker and pass these indices
// to RecallHistory.
func (m *Model) HistoryMatches(query string) []int {
	query = strings.ToLower(query)
	matches := make([]int, 0, len(m.history))
	for i := len(m.history) - 1; i >= 0; i-- {
		if query == "" || strings.Contains(strings.ToLower(m.history[i]), query) {
			matches = append(matches, i)
		}
	}
	return matches
}

// RecallHistory puts History()[index] into the composer as one undoable step.
// It reports whether index was valid.
func (m *Model) RecallHistory(index int) bool {
	if index < 0 || index >= len(m.history) {
		return false
	}
	before := m.snapshot()
	if !m.historyBrowsing() {
		m.draft = m.area.Value()
	}
	m.recall = len(m.history) - 1 - index
	m.setAreaValue(m.history[index])
	m.area.MoveToEnd()
	m.recordEdit(before, kindRecall)
	m.comp = completionState{}
	return true
}

// historyBrowsing reports whether a history entry is displayed. A saved draft
// is meaningful only in this state; recall is deliberately not cleared by
// typing so edits to a recalled entry keep it.
func (m *Model) historyBrowsing() bool { return m.recall >= 0 }

// resetBrowsing leaves history navigation and forgets the saved pre-history
// draft. Callers use it when the composer is replaced or submitted.
func (m *Model) resetBrowsing() {
	m.recall, m.draft = -1, ""
}

// keepBrowsing clears recall state only when the composer is not browsing
// history. Edits made to a recalled entry keep the saved draft (and the
// history position) so Down can still restore the draft instead of losing it.
func (m *Model) keepBrowsing() {
	if m.historyBrowsing() {
		return
	}
	m.recall, m.draft = -1, ""
}
