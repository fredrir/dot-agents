package sessions

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/textsafe"
	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

// geometry is the layout of the content area for one frame.
type geometry struct {
	width, height int
	header        int // search, project, status lines
	body          int
	listWidth     int
	previewWidth  int
	preview       bool
}

func (m *Model) geometry(env overlay.Env) geometry {
	g := geometry{width: max(env.Width, 0), height: max(env.Height, 0)}
	g.header = min(3, g.height)
	g.body = g.height - g.header
	if g.width >= 68 && g.body >= 5 {
		g.listWidth = min(42, max(g.width*45/100, 24))
		g.previewWidth = g.width - g.listWidth - 1
		g.preview = g.previewWidth >= 22
	}
	if !g.preview {
		g.previewWidth = 0
		g.listWidth = g.width
	}
	return g
}

// Render draws the browser into the modal content area. Every returned line fits Env.Width and
// the slice never exceeds Env.Height. Short and narrow environments degrade to the list only.
func (m *Model) Render(env overlay.Env) []string {
	g := m.geometry(env)
	if g.width <= 0 || g.height <= 0 {
		return nil
	}
	t := envTheme(env)
	m.lastHeader = g.header

	lines := make([]string, 0, g.height)
	lines = append(lines, m.searchLine(t, g.width))
	if g.header >= 2 {
		lines = append(lines, m.projectLine(t, g.width))
	}
	if g.header >= 3 {
		lines = append(lines, m.statusLine(t, g.width))
	}
	lines = append(lines, m.bodyLines(t, env, g)...)
	if len(lines) > g.height {
		lines = lines[:g.height]
	}
	return lines
}

func (m *Model) searchLine(t *theme.Theme, width int) string {
	label := m.search
	if m.searching {
		label = m.searchDraft
	}
	// Query, draft and rename text are user input; a paste can carry escape
	// sequences, so only the sanitized single-line form reaches the terminal.
	label = textsafe.OneLine(label)
	prefix := "Search: "
	if label == "" {
		return t.Faint.Render(fit(prefix+"press / to search", width))
	}
	style := t.Text
	if m.searching {
		style = t.Text.Bold(true)
	}
	return style.Render(fit(prefix+label, width))
}

func (m *Model) projectLine(t *theme.Theme, width int) string {
	label := "All projects"
	count := m.totalCount()
	if m.projectFilter != "" {
		label = projectName(m.projectFilter)
		for _, project := range m.projects {
			if project.Cwd == m.projectFilter {
				count = project.Conversations
				break
			}
		}
	}
	plain := fmt.Sprintf("Project: %s (%d)", label, count)
	if len(m.projectChoices()) > 0 {
		plain += "  ‹ ›"
	}
	return t.Muted.Render(fit(plain, width))
}

func (m *Model) statusLine(t *theme.Theme, width int) string {
	shown := len(m.pageItems())
	total := m.totalCount()
	plain := fmt.Sprintf("%d %s", shown, plural(shown, "conversation", "conversations"))
	if total > shown {
		plain = fmt.Sprintf("%d of %d conversations", shown, total)
	}
	plain += fmt.Sprintf(", page %d/%d", m.page+1, m.pageCount())
	if m.loading {
		plain += ", loading"
	}
	return t.Faint.Render(fit(plain, width))
}

func (m *Model) bodyLines(t *theme.Theme, env overlay.Env, g geometry) []string {
	items := m.pageItems()
	lines := make([]string, 0, g.body)

	if m.err != nil {
		errorLines := wrap("Error: "+textsafe.Display(m.err.Error()), g.width)
		// Keep retry discoverable next to the failure: same line when it fits, otherwise
		// immediately below. ctrl+r is handled whether or not a loader is configured.
		if len(errorLines) == 0 {
			errorLines = []string{"Error"}
		}
		retry := "ctrl+r retry"
		last := len(errorLines) - 1
		if lipgloss.Width(errorLines[last])+3+lipgloss.Width(retry) <= g.width {
			errorLines[last] += ", " + retry
		} else {
			errorLines = append(errorLines, retry)
		}
		for _, line := range errorLines {
			if len(lines) >= g.body {
				break
			}
			lines = append(lines, t.Error.Render(fit(line, g.width)))
		}
	}
	if m.loading && len(items) == 0 {
		lines = append(lines, t.Muted.Render(fit("Loading conversations…", g.width)))
	}
	if len(items) == 0 && m.err == nil && !m.loading {
		message := "No saved conversations yet."
		if m.activeSearch() != "" || m.projectFilter != "" {
			message = "No conversations match the current search and project."
		}
		lines = append(lines, t.Muted.Render(fit(message, g.width)))
	}

	messageLines := len(lines)
	if messageLines >= g.body {
		return lines[:g.body]
	}
	listHeight := g.body - messageLines
	offset := m.visibleOffset(len(items), listHeight)
	m.offset = offset
	m.listTop = messageLines
	m.lastListHeight = listHeight

	var previewLines []string
	if g.preview {
		if item, ok := m.Selected(); ok {
			previewLines = m.preview(t, env, item, g.previewWidth)
		}
	}

	for row := 0; row < listHeight; row++ {
		index := offset + row
		var left string
		if index >= 0 && index < len(items) {
			left = m.itemLine(t, env, items[index], index == m.selected, g.listWidth)
		} else {
			left = strings.Repeat(" ", g.listWidth)
		}
		if !g.preview {
			lines = append(lines, left)
			continue
		}
		right := strings.Repeat(" ", g.previewWidth)
		if row < len(previewLines) {
			right = previewLines[row]
		}
		lines = append(lines, left+t.Faint.Render("│")+right)
	}
	return lines
}

// visibleOffset scrolls the list the minimum amount needed to keep the selected row visible.
func (m *Model) visibleOffset(items, height int) int {
	if items <= 0 || height <= 0 {
		return 0
	}
	offset := min(max(m.offset, 0), items-1)
	if m.selected < offset {
		offset = m.selected
	}
	if m.selected >= offset+height {
		offset = m.selected - height + 1
	}
	return min(max(offset, 0), max(items-height, 0))
}

func (m *Model) itemLine(t *theme.Theme, env overlay.Env, item Item, selected bool, width int) string {
	if width <= 0 {
		return ""
	}
	if width < 6 {
		name := displayName(item)
		if m.renaming && item.ID == m.renameID {
			name = textsafe.OneLine(string(m.renameText))
		}
		return t.Text.Render(fit(name, width))
	}
	ageText, ageWidth := "", 0
	if width >= 30 {
		ageText = age(env.Now, item.UpdatedAt)
		ageWidth = lipgloss.Width(ageText) + 1
	}
	nameWidth := width - 2 - ageWidth
	if nameWidth < 3 {
		ageText, ageWidth = "", 0
		nameWidth = width - 2
	}

	marker := "  "
	markerStyle := t.Faint
	if item.ID == m.current {
		marker = "• "
		markerStyle = t.Accent
	}
	if selected {
		marker = "› "
	}

	name := displayName(item)
	if m.renaming && item.ID == m.renameID {
		name = textsafe.OneLine(string(m.renameText))
	}
	nameArea := fit(name, nameWidth)
	if selected {
		plain := fit(marker+nameArea+ageSuffix(ageText, ageWidth), width)
		return t.Selected.Bold(true).Render(plain)
	}
	line := markerStyle.Render(marker) + t.Text.Render(nameArea)
	if ageWidth > 0 {
		line += t.Faint.Render(ageSuffix(ageText, ageWidth))
	}
	return line
}

func ageSuffix(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return " " + fit(text, width-1)
}

func (m *Model) preview(t *theme.Theme, env overlay.Env, item Item, width int) []string {
	if width <= 0 {
		return nil
	}
	lines := make([]string, 0, 16)
	add := func(style lipgloss.Style, text string) {
		for _, line := range wrap(text, width) {
			lines = append(lines, style.Render(fit(line, width)))
		}
	}
	name := displayName(item)
	if m.renaming && item.ID == m.renameID {
		name = textsafe.OneLine(string(m.renameText))
	}
	add(t.Accent.Bold(true), name)
	if item.ID == m.current {
		add(t.Faint, "(current session)")
	}
	lines = append(lines, fit("", width))
	add(t.Muted, "Project")
	add(t.Text, projectPath(item.Project))
	lines = append(lines, fit("", width))
	add(t.Muted, "Updated  "+stamp(env.Now, item.UpdatedAt))
	add(t.Muted, fmt.Sprintf("Messages %d", item.Messages))
	add(t.Muted, "ID       "+shortID(item.ID))
	lines = append(lines, fit("", width))
	add(t.Muted, "Preview")
	add(t.Text, displayPreview(item))
	return lines
}

// Footer returns the key hints and page indicator.
func (m *Model) Footer(env overlay.Env) string {
	if env.Width <= 0 {
		return ""
	}
	t := envTheme(env)
	page := fmt.Sprintf("page %d/%d", m.page+1, m.pageCount())
	var hints string
	switch {
	case m.renaming:
		hints = "type a name, enter save, esc cancel"
	case m.searching:
		hints = "type to filter, enter search, esc cancel"
	case env.Width >= 76:
		hints = "enter open, r rename, / search, ←/→ project, [ ] page, esc close"
	case env.Width >= 44:
		hints = "enter, r, /, ←/→, [ ], esc"
	case env.Width >= 20:
		hints = "enter, /, esc"
	default:
		hints = "esc"
	}
	return t.Faint.Render(fit(page+", "+hints, env.Width))
}

// Cursor reports the caret while the search field or an inline rename is active.
func (m *Model) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	g := m.geometry(env)
	switch {
	case m.renaming:
		row := m.selected - m.offset
		height := m.lastListHeight
		if height <= 0 {
			height = max(g.body-m.listTop, 0)
		}
		if row < 0 || row >= height {
			return overlay.Cursor{}, false
		}
		x := 2 + lipgloss.Width(textsafe.OneLine(string(m.renameText[:min(max(m.renameCursor, 0), len(m.renameText))])))
		limit := max(g.width-1, 0)
		if g.preview {
			limit = max(g.listWidth-1, 0)
		}
		return overlay.Cursor{
			X:     min(max(x, 0), limit),
			Y:     g.header + m.listTop + row,
			Shape: tea.CursorBar,
		}, true
	case m.searching:
		return overlay.Cursor{
			X:     min(len("Search: ")+lipgloss.Width(textsafe.OneLine(m.searchDraft)), max(g.width-1, 0)),
			Y:     0,
			Shape: tea.CursorBar,
		}, true
	}
	return overlay.Cursor{}, false
}
