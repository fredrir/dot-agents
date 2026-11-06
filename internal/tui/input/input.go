package input

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	maxRows     = 10
	promptWidth = 2
)

type Model struct {
	area    textarea.Model
	history []string
	recall  int
	draft   string
}

func New(t *theme.Theme) Model {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.CharLimit = 0
	area.MaxHeight = maxRows
	area.MinHeight = 1
	area.DynamicHeight = true
	area.Placeholder = ""
	area.SetVirtualCursor(false)
	area.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "alt+enter", "ctrl+j"))
	area.KeyMap.TransposeCharacterBackward.SetEnabled(false)
	area.KeyMap.SelectAll.SetEnabled(false)
	area.KeyMap.DeleteCharacterForward = key.NewBinding(key.WithKeys("delete"))
	area.KeyMap.LinePrevious = key.NewBinding(key.WithKeys("up"))
	area.KeyMap.LineNext = key.NewBinding(key.WithKeys("down"))
	m := Model{area: area, recall: -1}
	m.SetTheme(t)
	m.area.Focus()
	return m
}

func (m *Model) SetTheme(t *theme.Theme) {
	styles := textarea.Styles{}
	state := textarea.StyleState{
		Base: lipgloss.NewStyle(), Text: t.Text, CursorLine: t.Text, Placeholder: t.Faint, Prompt: t.Accent,
		EndOfBuffer: t.Faint, Selection: t.Selected,
	}
	styles.Focused, styles.Blurred = state, state
	styles.Cursor = textarea.CursorStyle{Color: t.Color(t.Palette.Accent), Shape: tea.CursorBar, Blink: true}
	m.area.SetStyles(styles)
	prompt, indent := t.Accent.Render("› "), "  "
	m.area.SetPromptFunc(promptWidth, func(info textarea.PromptInfo) string {
		if info.LineNumber == 0 {
			return prompt
		}
		return indent
	})
}

func (m *Model) SetWidth(width int) { m.area.SetWidth(max(width, promptWidth+1)) }

func (m *Model) Height() int { return max(m.area.Height(), 1) }

func (m *Model) Value() string { return m.area.Value() }

func (m *Model) SetValue(text string) {
	m.area.SetValue(text)
	m.area.MoveToEnd()
}

func (m *Model) Reset() {
	m.area.Reset()
	m.recall, m.draft = -1, ""
}

// Remember adds submitted text to history, newest last, skipping repeats.
func (m *Model) Remember(text string) {
	text = strings.TrimSpace(text)
	if text == "" || (len(m.history) > 0 && m.history[len(m.history)-1] == text) {
		return
	}
	m.history = append(m.history, text)
}

func (m *Model) Update(msg tea.Msg) tea.Cmd {
	if press, ok := msg.(tea.KeyPressMsg); ok {
		switch press.String() {
		case "up":
			if m.area.Line() == 0 && m.browse(1) {
				return nil
			}
		case "down":
			if m.area.Line() == m.area.LineCount()-1 && m.browse(-1) {
				return nil
			}
		}
	}
	var cmd tea.Cmd
	m.area, cmd = m.area.Update(msg)
	return cmd
}

// browse walks history; step 1 goes back in time.
func (m *Model) browse(step int) bool {
	next := m.recall + step
	if next < -1 || next >= len(m.history) || (m.recall == -1 && step < 0) {
		return false
	}
	if m.recall == -1 {
		m.draft = m.area.Value()
	}
	m.recall = next
	if next == -1 {
		m.SetValue(m.draft)
		return true
	}
	m.SetValue(m.history[len(m.history)-1-next])
	return true
}

func (m *Model) View() string { return m.area.View() }

func (m *Model) Cursor() *tea.Cursor { return m.area.Cursor() }
