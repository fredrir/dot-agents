package onboarding

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/tui/overlay"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const maxListRows = 14

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m *Model) Footer(overlay.Env) string { return "" }

func (m *Model) Render(env overlay.Env) []string {
	t := env.Theme
	if t == nil {
		t = theme.New(true)
	}
	width := max(env.Width, 1)
	height := env.Height
	if height <= 0 {
		height = maxListRows + 4
	}
	spin := spinnerFrames[env.Frame%len(spinnerFrames)]
	if env.Accessible {
		spin = "…"
	}
	m.cursorOn = false
	var lines []string
	add := func(line string) { lines = append(lines, clip(line, width)) }
	addError := func(text string) {
		for _, line := range wrap("✗ "+text, width) {
			add(t.Error.Render(line))
		}
	}

	if m.blocked != nil {
		addError(m.blocked.Error())
		return lines
	}

	switch m.step {
	case stepProviders, stepModels, stepDefault:
		list := m.list()
		m.setCursor(2+caret(&list.filter), 0)
		add(t.Accent.Render("/ ") + t.Text.Render(list.filter.text()))
		add("")
		rows := max(min(height-3, maxListRows, max(len(list.rows), 1)), 1)
		if m.step == stepProviders && m.loading {
			add(t.Accent.Render(spin))
			for range rows - 1 {
				add("")
			}
		} else {
			for _, line := range list.render(t, width, rows) {
				add(line)
			}
		}
		switch {
		case m.err != "":
			addError(m.err)
		case m.step == stepProviders && m.loadErr != nil:
			add(t.Faint.Render("models.dev unavailable"))
		}
	case stepChecking:
		for _, p := range m.selected {
			switch p.state {
			case probeRunning:
				add(t.Accent.Render(spin+" ") + t.Text.Render(p.name))
			case probeOK:
				add(t.Success.Render("✓ ") + t.Text.Render(p.name))
			case probeFailed:
				add(t.Error.Render("✗ ") + t.Text.Render(p.name) + t.Faint.Render("  "+shortError(p.probeErr)))
			default:
				add(t.Faint.Render("  " + p.name))
			}
		}
	case stepKey:
		p := m.keyProvider()
		if p == nil {
			break
		}
		if p.custom {
			m.fieldLine(t, width, "url ", &m.url, m.url.text(), m.focusURL, &lines)
		}
		m.fieldLine(t, width, "key ", &m.key, maskKey(m.key.text()), !m.focusURL, &lines)
		add("")
		switch {
		case m.checking:
			add(t.Accent.Render(spin))
		case m.keyErr != "":
			addError(m.keyErr)
		default:
			add("")
		}
	}
	return lines
}

func (m *Model) list() *checklist {
	switch m.step {
	case stepModels:
		return &m.modelList
	case stepDefault:
		return &m.defaultList
	default:
		return &m.providerList
	}
}

func (m *Model) fieldLine(t *theme.Theme, width int, label string, f *field, shown string, active bool, lines *[]string) {
	prefix := t.Muted.Render(label)
	room := max(width-lipgloss.Width(prefix)-1, 1)
	text := shown
	if lipgloss.Width(text) > room {
		text = "…" + string([]rune(text)[len([]rune(text))-room+1:])
	}
	if active {
		x := lipgloss.Width(prefix) + lipgloss.Width(text)
		if shown == f.text() && text == shown {
			x = lipgloss.Width(prefix) + caret(f)
		}
		m.setCursor(x, len(*lines))
	}
	*lines = append(*lines, clip(prefix+t.Text.Render(text), width))
}

func caret(f *field) int { return lipgloss.Width(string(f.runes[:f.cursor])) }

func (m *Model) setCursor(x, y int) {
	m.cursorX, m.cursorY, m.cursorOn = x, y, true
}

func (m *Model) Cursor(env overlay.Env) (overlay.Cursor, bool) {
	if !m.cursorOn || m.blocked != nil || m.checking || m.step == stepChecking {
		return overlay.Cursor{}, false
	}
	return overlay.Cursor{X: min(m.cursorX, max(env.Width-1, 0)), Y: m.cursorY, Shape: tea.CursorBar}, true
}

func wrap(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	var lines []string
	var current strings.Builder
	for _, word := range strings.Fields(text) {
		switch {
		case current.Len() == 0:
			current.WriteString(word)
		case lipgloss.Width(current.String())+1+lipgloss.Width(word) <= width:
			current.WriteString(" " + word)
		default:
			lines = append(lines, current.String())
			current.Reset()
			current.WriteString(word)
		}
	}
	if current.Len() > 0 {
		lines = append(lines, current.String())
	}
	return lines
}
