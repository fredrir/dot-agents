package input

import "strings"

func (m *Model) History() []string {
	out := make([]string, len(m.history))
	copy(out, m.history)
	return out
}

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

func (m *Model) SearchHistory(query string) []string {
	indices := m.HistoryMatches(query)
	out := make([]string, 0, len(indices))
	for _, index := range indices {
		out = append(out, m.history[index])
	}
	return out
}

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

func (m *Model) historyBrowsing() bool { return m.recall >= 0 }

func (m *Model) resetBrowsing() {
	m.recall, m.draft = -1, ""
}

func (m *Model) keepBrowsing() {
	if m.historyBrowsing() {
		return
	}
	m.recall, m.draft = -1, ""
}
