package palette

import (
	"strings"

	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/sahilm/fuzzy"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	visibleItems = 10
	padding      = 1
)

type Item struct {
	Title string
	Hint  string
	Value string
}

type Model struct {
	Kind     string
	Title    string
	items    []Item
	query    string
	matches  []int
	selected int
	offset   int
	height   int
	open     bool
	Picker   bool
}

func (m *Model) SetHeight(height int) {
	m.height = max(height, 0)
	m.scroll()
}

func (m *Model) ItemRows() int {
	rows := m.height
	if rows <= 0 {
		rows = visibleItems
	}
	if m.Picker {
		rows--
	}
	return max(rows, 1)
}

func (m *Model) MatchCount() int { return len(m.matches) }

func (m *Model) Offset() int { return m.offset }

func (m *Model) SelectedIndex() int { return m.selected }

func (m *Model) Hidden() (above, below int) {
	above = min(max(m.offset, 0), len(m.matches))
	end := min(m.offset+m.ItemRows(), len(m.matches))
	return above, max(len(m.matches)-end, 0)
}

func (m *Model) Open(kind, title string, items []Item, picker bool, current string) {
	*m = Model{Kind: kind, Title: title, items: items, open: true, Picker: picker}
	m.Filter("")
	for i, index := range m.matches {
		if items[index].Value == current {
			m.selected = i
		}
	}
	m.scroll()
}

func (m *Model) Close() { *m = Model{} }

func (m *Model) IsOpen() bool { return m.open }

func (m *Model) Query() string { return m.query }

func (m *Model) Filter(query string) {
	m.query = query
	m.matches = m.matches[:0]
	if strings.TrimSpace(query) == "" {
		for i := range m.items {
			m.matches = append(m.matches, i)
		}
	} else {
		titles := make([]string, len(m.items))
		for i, item := range m.items {
			titles[i] = item.Title + " " + item.Hint
		}
		for _, match := range fuzzy.Find(query, titles) {
			m.matches = append(m.matches, match.Index)
		}
	}
	m.selected, m.offset = 0, 0
}

func (m *Model) Type(text string) { m.Filter(m.query + text) }

func (m *Model) Backspace() {
	if runes := []rune(m.query); len(runes) > 0 {
		m.Filter(string(runes[:len(runes)-1]))
	}
}

func (m *Model) Move(delta int) {
	if len(m.matches) == 0 {
		return
	}
	m.selected = (m.selected + delta + len(m.matches)) % len(m.matches)
	m.scroll()
}

func (m *Model) scroll() {
	rows := m.ItemRows()
	switch {
	case m.selected < m.offset:
		m.offset = m.selected
	case m.selected >= m.offset+rows:
		m.offset = m.selected - rows + 1
	}
	m.offset = min(max(m.offset, 0), max(len(m.matches)-rows, 0))
}

func (m *Model) Selected() (Item, bool) {
	if !m.open || len(m.matches) == 0 {
		return Item{}, false
	}
	return m.items[m.matches[m.selected]], true
}

func (m *Model) Render(t *theme.Theme, width int) []string {
	inner := width - 2*padding
	row := func(style lipgloss.Style, text string) string {
		return style.Width(width).Padding(0, padding).Render(xansi.Truncate(text, inner, "…"))
	}
	var lines []string
	if m.Picker {
		lines = append(lines, row(t.Surface, t.Faint.Inherit(t.Surface).Render(m.Title+"  ")+t.Surface.Render(m.query)))
	}
	if len(m.matches) == 0 {
		return append(lines, row(t.Faint.Inherit(t.Surface), "no matches"))
	}
	end := min(m.offset+m.ItemRows(), len(m.matches))
	for i := m.offset; i < end; i++ {
		item := m.items[m.matches[i]]
		base, title := t.Surface, t.Surface
		marker := "  "
		if i == m.selected {
			base = t.Selected.Bold(true)
			title = t.SelectedAccent.Inherit(base)
			marker = "› "
		}
		hint := t.Faint.Inherit(base).Render(item.Hint)
		name := title.Render(xansi.Truncate(item.Title, max(inner-lipgloss.Width(marker)-lipgloss.Width(hint)-2, 1), "…"))
		gap := max(inner-lipgloss.Width(marker)-lipgloss.Width(name)-lipgloss.Width(hint), 1)
		line := base.Render(marker) + name + base.Render(strings.Repeat(" ", gap)) + hint
		lines = append(lines, row(base, line))
	}
	return lines
}

func (m *Model) CursorColumn() int {
	return padding + lipgloss.Width(m.Title+"  ") + lipgloss.Width(m.query)
}
