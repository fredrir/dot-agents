package input

import (
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/theme"
)

const (
	maxRows     = 10
	promptWidth = 2

	defaultPrompt = "› "
	shellPrompt   = "$ "
	indent        = "  "
)

// Mode is the composer mode derived from the current value.
type Mode int

const (
	// ModePrompt is normal prompt composition.
	ModePrompt Mode = iota
	// ModeShell is direct shell composition, selected with a leading '!'.
	ModeShell

	// Prompt and Shell are aliases for ModePrompt and ModeShell.
	Prompt = ModePrompt
	Shell  = ModeShell
)

// Model is the prompt composer. It wraps a bubbles textarea and adds history,
// undo/redo, drafts, path completion, attachments, shell mode and queued
// message editing on top of it.
type Model struct {
	area        textarea.Model
	theme       *theme.Theme
	promptState *promptState
	width       int
	history     []string
	recall      int
	// draft holds the composer contents saved while browsing history.
	draft string

	// Undo/redo.
	undo      []snapshot
	redo      []snapshot
	undoBytes int
	lastKind  editKind
	lastEdit  time.Time

	// Completion.
	comp completionState
	cwd  string

	// Attachments.
	attachments []Attachment

	// Drafts.
	draftDir string
	draftKey string

	// External editor.
	editor     string
	editorPath string

	// Queued-message editing.
	editing    bool
	editBackup string
}

// New creates an empty composer using t for styling.
func New(t *theme.Theme) Model {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.CharLimit = 0
	area.MaxHeight = maxRows
	area.MinHeight = 1
	area.DynamicHeight = true
	area.MaxWidth = 0
	area.Placeholder = ""
	area.SetVirtualCursor(false)
	area.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "alt+enter", "ctrl+j"))
	area.KeyMap.TransposeCharacterBackward.SetEnabled(false)
	area.KeyMap.SelectAll.SetEnabled(false)
	area.KeyMap.DeleteCharacterForward = key.NewBinding(key.WithKeys("delete"))
	area.KeyMap.LinePrevious = key.NewBinding(key.WithKeys("up"))
	area.KeyMap.LineNext = key.NewBinding(key.WithKeys("down"))
	state := &promptState{}
	m := Model{area: area, promptState: state, recall: -1, width: 40}
	m.cwd, _ = os.Getwd()
	m.SetTheme(t)
	m.area.Focus()
	return m
}

// promptState is shared by copies of Model so the textarea's prompt callback
// (installed once by SetTheme) can see the current mode.
type promptState struct{ shell bool }

// SetTheme restyles the composer and its decorations.
func (m *Model) SetTheme(t *theme.Theme) {
	m.theme = t
	styles := textarea.Styles{}
	state := textarea.StyleState{
		Base: lipgloss.NewStyle(), Text: t.Text, CursorLine: t.Text, Placeholder: t.Faint, Prompt: t.Accent,
		EndOfBuffer: t.Faint, Selection: t.Selected,
	}
	styles.Focused, styles.Blurred = state, state
	styles.Cursor = textarea.CursorStyle{Color: t.Color(t.Palette.Accent), Shape: tea.CursorBar, Blink: true}
	m.area.SetStyles(styles)
	ps := m.promptState
	if ps == nil {
		ps = &promptState{}
		m.promptState = ps
	}
	m.area.SetPromptFunc(promptWidth, func(info textarea.PromptInfo) string {
		if info.LineNumber == 0 {
			if ps.shell {
				return t.Warning.Render(shellPrompt)
			}
			return t.Accent.Render(defaultPrompt)
		}
		return indent
	})
	m.syncPrompt()
}

// SetWidth sets the total composer width, including the prompt gutter.
func (m *Model) SetWidth(width int) {
	m.width = max(width, 1)
	m.area.SetWidth(max(m.width, promptWidth+1))
}

// Width reports the configured composer width.
func (m *Model) Width() int { return m.width }

// Height reports the number of terminal rows the composer occupies: an
// optional header (queued edit/shell hint/attachment chips) plus the textarea.
func (m *Model) Height() int { return len(m.headerLines()) + max(m.area.Height(), 1) }

// Value is the current text, including a shell '!' prefix.
func (m *Model) Value() string { return m.area.Value() }

// Line and Column report the logical cursor position.
func (m *Model) Line() int   { return m.area.Line() }
func (m *Model) Column() int { return m.area.Column() }

// SetValue replaces the text and moves the cursor to its end. Programmatic
// replacement clears undo/redo state.
func (m *Model) SetValue(text string) {
	m.setAreaValue(text)
	m.area.MoveToEnd()
	m.resetUndo()
	m.recall = -1
	m.draft = ""
	m.comp = completionState{}
}

// Reset clears the composer. It deliberately leaves any draft file on disk:
// only ClearDraft removes persisted drafts.
func (m *Model) Reset() {
	m.area.Reset()
	m.syncPrompt()
	m.recall, m.draft = -1, ""
	m.attachments = nil
	m.editing, m.editBackup = false, ""
	m.resetUndo()
	m.comp = completionState{}
}

// Remember adds submitted text to history, newest last, skipping consecutive
// repeats.
func (m *Model) Remember(text string) {
	text = strings.TrimSpace(text)
	if text == "" || (len(m.history) > 0 && m.history[len(m.history)-1] == text) {
		return
	}
	m.history = append(m.history, text)
	m.recall, m.draft = -1, ""
}

// Update handles keys and paste. Enter is never inserted by the composer: the
// app owns submit. Textarea keybindings remain active for everything else.
func (m *Model) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		m.paste(msg.Content)
		return nil
	case tea.KeyPressMsg:
		if cmd, handled := m.key(msg); handled {
			return cmd
		}
	}

	before := m.snapshot()
	beforeValue := m.area.Value()
	var cmd tea.Cmd
	m.area, cmd = m.area.Update(msg)
	m.syncPrompt()
	if m.area.Value() != beforeValue {
		m.recordEdit(before, editKindFor(msg))
	} else if _, ok := msg.(tea.KeyPressMsg); ok {
		m.lastKind = editNone
	}
	if press, ok := msg.(tea.KeyPressMsg); ok {
		m.afterKey(press)
	}
	return cmd
}

// key handles composer-level keys. It returns handled=false when the textarea
// should process the key.
func (m *Model) key(press tea.KeyPressMsg) (tea.Cmd, bool) {
	// Keystroke is used instead of String so control chords still match when a
	// test or terminal fills Key.Text.
	switch press.Keystroke() {
	case "ctrl+z":
		m.Undo()
		return nil, true
	case "ctrl+shift+z", "ctrl+shift+Z", "ctrl+y":
		m.Redo()
		return nil, true
	case "enter", "ctrl+m":
		// Enter is app-owned. Never let it insert a newline.
		m.lastKind = editNone
		m.comp = completionState{}
		return nil, true
	case "esc":
		if m.comp.open {
			m.comp = completionState{}
			return nil, true
		}
		return nil, false
	case "tab":
		if m.Complete() {
			return nil, true
		}
		return nil, false
	case "up":
		if m.area.Line() == 0 && m.area.LineInfo().RowOffset == 0 {
			if m.browse(1) {
				return nil, true
			}
		}
	case "down":
		if m.atLastVisualLine() {
			if m.browse(-1) {
				return nil, true
			}
		}
	}
	return nil, false
}

// afterKey refreshes transient state once a key has reached the textarea.
func (m *Model) afterKey(press tea.KeyPressMsg) {
	if press.Text != "" {
		m.recall = -1
	}
	m.refreshCompletion()
}

// atLastVisualLine reports whether the cursor sits on the final visual row of
// the final logical line.
func (m *Model) atLastVisualLine() bool {
	info := m.area.LineInfo()
	return m.area.Line() == m.area.LineCount()-1 && info.RowOffset+1 >= max(info.Height, 1)
}

// browse walks history; step 1 goes back in time.
func (m *Model) browse(step int) bool {
	next := m.recall + step
	if next < -1 || next >= len(m.history) || (m.recall == -1 && step < 0) {
		return false
	}
	before := m.snapshot()
	if m.recall == -1 {
		m.draft = m.area.Value()
	}
	m.recall = next
	if next == -1 {
		m.setAreaValue(m.draft)
	} else {
		m.setAreaValue(m.history[len(m.history)-1-next])
	}
	m.area.MoveToEnd()
	m.recordEdit(before, kindRecall)
	m.comp = completionState{}
	return true
}

// Mode reports whether the value is a direct shell command.
func (m *Model) Mode() Mode {
	if m.promptState != nil {
		if m.promptState.shell {
			return ModeShell
		}
		return ModePrompt
	}
	if strings.HasPrefix(m.area.Value(), "!") {
		return ModeShell
	}
	return ModePrompt
}

// ShellCommand returns the value with the leading '!' stripped.
func (m *Model) ShellCommand() string {
	value := m.area.Value()
	if !strings.HasPrefix(value, "!") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "!"))
}

// syncPrompt keeps the shared prompt callback in step with the current value.
func (m *Model) syncPrompt() {
	if m.promptState == nil {
		m.promptState = &promptState{}
	}
	m.promptState.shell = strings.HasPrefix(m.area.Value(), "!")
}

// View renders the header (if any) above the textarea.
func (m *Model) View() string {
	header := m.headerLines()
	view := m.area.View()
	if len(header) == 0 {
		return view
	}
	return strings.Join(header, "\n") + "\n" + view
}

// Cursor returns the terminal cursor, offset past the header rows.
func (m *Model) Cursor() *tea.Cursor {
	cursor := m.area.Cursor()
	if cursor == nil {
		return nil
	}
	cursor.Y += len(m.headerLines())
	return cursor
}

// headerLines lays out every row drawn above the textarea.
func (m *Model) headerLines() []string {
	width := max(m.width, 1)
	var lines []string
	if m.editing {
		lines = append(lines, fit(m.theme.Faint.Render("editing queued message"), width))
	}
	if m.Mode() == ModeShell {
		lines = append(lines, fit(m.theme.Faint.Render("! shell · enter runs"), width))
	}
	lines = append(lines, m.attachmentLines(width)...)
	return lines
}

// fit truncates a styled line to width cells.
func fit(line string, width int) string {
	if width <= 0 {
		return ""
	}
	return xansi.Truncate(line, width, "…")
}

// setAreaValue replaces the textarea contents without touching undo/history
// state. Callers decide whether the change is undoable.
func (m *Model) setAreaValue(text string) {
	m.area.SetValue(normalizePaste(text))
	m.syncPrompt()
}
