package app

import (
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/tui/transcript"
	"github.com/fredrir/dot-agents/internal/tui/ui"
)

const (
	columnWidth  = 108
	sidePadding  = 2
	contextAlarm = 0.8
)

func (m *Model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	view.WindowTitle = "dot-agents"
	view.Cursor = m.cursor
	return view
}

func (m *Model) renderContext(width int) transcript.Context {
	return transcript.Context{
		Width: width, Theme: m.theme, Markdown: m.md, Thinking: m.showThinking, Tools: m.showTools,
		Frame: m.tick, Now: time.Now(),
	}
}

// column is the centered reading column every row of the layout shares.
func (m *Model) column() ui.Rect {
	width := min(m.width-2*sidePadding, columnWidth)
	return ui.Area((m.width-width)/2, 0, width, m.height)
}

func (m *Model) render() string {
	m.cursor = nil
	if m.width < 20 || m.height < 8 {
		return ""
	}
	col := m.column()
	m.input.SetWidth(col.Dx())
	rows := ui.Split(col, -1, 1, 1, m.input.Height(), 1, 1)
	body, activity, ruleTop, input, ruleBottom, footer := rows[0], rows[1], rows[2], rows[3], rows[4], rows[5]
	m.transcriptArea = body
	rule := m.theme.Rule.Render(strings.Repeat("─", col.Dx()))
	layers := []ui.Layer{
		{Area: body, View: ui.DrawFunc(m.drawBody)},
		{Area: activity, View: ui.Text(m.activityLine(activity.Dx()))},
		{Area: ruleTop, View: ui.Text(rule)},
		{Area: input, View: ui.Text(m.input.View())},
		{Area: ruleBottom, View: ui.Text(rule)},
		{Area: footer, View: ui.Text(m.footer(footer.Dx()))},
	}
	if cursor := m.input.Cursor(); cursor != nil {
		cursor.X += input.Min.X
		cursor.Y += input.Min.Y
		m.cursor = cursor
	}
	if m.palette.IsOpen() {
		layers = append(layers, m.overlay(col, ruleTop.Min.Y))
	}
	return m.frame.Render(m.width, m.height, layers...)
}

func (m *Model) drawBody(scr ui.Screen, area ui.Rect) {
	if m.child == nil && m.feed.Empty() {
		m.drawEmpty(scr, area)
		return
	}
	m.viewport().Draw(scr, area, m.blocks(), m.renderContext(area.Dx()))
}

func (m *Model) drawEmpty(scr ui.Screen, area ui.Rect) {
	lines := []string{m.theme.Muted.Bold(true).Render("dot-agents"), m.theme.Faint.Render(home(m.deps.Cwd))}
	if m.opening {
		lines[1] = m.theme.Faint.Render(transcript.Spinner(m.tick) + " starting")
	}
	top := area.Min.Y + max(area.Dy()/2-len(lines), 0)
	for i, line := range lines {
		x := area.Min.X + max((area.Dx()-lipgloss.Width(line))/2, 0)
		ui.Line(scr, ui.Area(x, top+i, area.Max.X-x, 1), line)
	}
}

func home(path string) string {
	if dir, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, dir) {
		return "~" + strings.TrimPrefix(path, dir)
	}
	return path
}

func (m *Model) activityLine(width int) string {
	t := m.theme
	var left string
	switch view, ok := m.childAgent(); {
	case ok && view.Working():
		left = t.Agent.Render(transcript.Spinner(m.tick)) + " " + t.Muted.Render(firstNonEmpty(view.CurrentTool, view.Status))
	case m.child == nil && m.running:
		left = t.Accent.Render(transcript.Spinner(m.tick)) + " " + t.Muted.Render(m.activity) +
			t.Faint.Render("  "+elapsed(time.Since(m.since)))
	}
	right := ""
	if m.viewport().More() {
		right = t.Faint.Render("↓")
	}
	return spread(left, right, width)
}

func elapsed(d time.Duration) string { return d.Truncate(time.Second).String() }

func (m *Model) footer(width int) string {
	t := m.theme
	var left string
	switch {
	case time.Now().Before(m.toast.until):
		style := t.Muted
		switch m.toast.level {
		case toastWarn:
			style = t.Warning
		case toastError:
			style = t.Error
		case toastInfo:
		}
		left = style.Render(oneLine(m.toast.text))
	case m.child != nil:
		left = t.Agent.Render(m.child.name)
		if view, ok := m.childAgent(); ok {
			left += t.Faint.Render("  " + view.Status)
		}
	case m.session != nil:
		status := m.session.Agent.Status()
		left = t.Text.Render(status.Model.Name)
		if len(status.Model.Thinking) > 0 {
			left += t.Muted.Render("  " + status.Thinking)
		}
	}
	return spread(left, m.footerRight(), width)
}

func (m *Model) footerRight() string {
	t := m.theme
	var parts []string
	if children := m.agents.children(); len(children) > 0 {
		label := plural(len(children), "agent")
		if working := m.agents.working(); working > 0 {
			parts = append(parts, t.Agent.Render(transcript.Spinner(m.tick))+" "+t.Muted.Render(label))
		} else {
			parts = append(parts, t.Faint.Render(label))
		}
	}
	if m.session != nil && m.child == nil {
		status := m.session.Agent.Status()
		if used := status.Usage.Context(); used > 0 {
			text, style := compact(used), t.Faint
			if window := status.Model.ContextWindow; window > 0 {
				text += " / " + compact(window)
				if float64(used) > contextAlarm*float64(window) {
					style = t.Warning
				}
			}
			parts = append(parts, style.Render(text))
		}
	}
	return strings.Join(parts, "   ")
}

func (m *Model) overlay(col ui.Rect, bottom int) ui.Layer {
	width := col.Dx()
	lines := m.palette.Render(m.theme, width)
	top := max(bottom-len(lines), 0)
	area := ui.Area(col.Min.X, top, width, bottom-top)
	if m.palette.Picker {
		m.cursor = tea.NewCursor(area.Min.X+m.palette.CursorColumn(), area.Min.Y)
		m.cursor.Shape, m.cursor.Color = tea.CursorBar, m.theme.Color(m.theme.Palette.Accent)
	}
	return ui.Layer{Area: area, View: ui.Lines(lines)}
}

func spread(left, right string, width int) string {
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if right == "" || gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return compact(int64(n)) + " " + noun + "s"
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
