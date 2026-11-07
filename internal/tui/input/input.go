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
	// recall is the index into history currently displayed, or -1 when the
	// composer holds the draft. Typing no longer resets it, so recall >= 0 is
	// also the "browsing history" state that lets Down restore draft.
	recall int
	// draft holds the composer contents saved while browsing history.
	draft string

	// Undo/redo.
	undo      []snapshot
	redo      []snapshot
	undoBytes int
	lastKind  editKind
	lastEdit  time.Time

	// Completion.
	comp      completionState
	cwd       string
	compCache *dirCache
	home      string
	homeSet   bool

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
	m := Model{area: area, promptState: state, recall: -1, width: 40, compCache: newDirCache()}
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
// Setting the same width again is a no-op: the textarea reflows its whole
// buffer on every SetWidth call, which is expensive for large multiline
// drafts.
func (m *Model) SetWidth(width int) {
	next := max(width, 1)
	areaWidth := max(next, promptWidth+1)
	if next == m.width && m.area.Width() == areaWidth {
		return
	}
	m.width = next
	m.area.SetWidth(areaWidth)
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
	m.resetBrowsing()
	m.comp = completionState{}
}

// Reset clears the composer. It deliberately leaves any draft file on disk:
// only ClearDraft removes persisted drafts.
func (m *Model) Reset() {
	m.DiscardEditor()
	m.area.Reset()
	m.syncPromptValue("")
	m.resetBrowsing()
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
	m.resetBrowsing()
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
		return m.updateKey(msg)
	}
	// Non-key messages cannot change the text; forward them without copying
	// the (potentially megabyte-sized) value for an undo snapshot.
	var cmd tea.Cmd
	m.area, cmd = m.area.Update(msg)
	return cmd
}

// updateKey forwards a key to the textarea. Snapshotting the full value is
// only necessary for keys that can insert or delete text; cursor-only keys
// skip that O(value) work entirely.
func (m *Model) updateKey(press tea.KeyPressMsg) tea.Cmd {
	editable := keyMayEdit(press)
	before := snapshot{}
	if editable {
		before = m.snapshot()
	} else {
		before.row, before.col = m.area.Line(), m.area.Column()
	}

	var cmd tea.Cmd
	m.area, cmd = m.area.Update(press)

	changed := false
	if editable {
		if value := m.area.Value(); value != before.value {
			m.recordEdit(before, editKindFor(press))
			m.syncPromptValue(value)
			changed = true
		} else {
			m.lastKind = editNone
		}
	} else {
		m.lastKind = editNone
	}

	// Skip completion work when the key neither changed the value nor moved
	// the cursor: the token cannot have changed. A cursor key that did not
	// move (right at end of line) can still open completion for a path token,
	// so those keys refresh while completion is closed.
	moved := m.area.Line() != before.row || m.area.Column() != before.col
	if changed || moved || (!m.comp.open && keyMayMoveCursor(press)) {
		m.refreshCompletion()
	}
	return cmd
}

// keyMayMoveCursor reports whether press is bound to a cursor movement. Such
// keys are matched before the textarea applies them, so a boundary no-op can
// still leave a path token that completion should open on.
func keyMayMoveCursor(press tea.KeyPressMsg) bool {
	switch press.Keystroke() {
	case "left", "right", "up", "down", "home", "end", "pgup", "pgdown",
		"ctrl+a", "ctrl+b", "ctrl+e", "ctrl+f", "ctrl+n", "ctrl+p",
		"alt+left", "alt+right", "alt+b", "alt+f", "alt+<", "alt+>",
		"ctrl+left", "ctrl+right", "ctrl+home", "ctrl+end",
		"shift+left", "shift+right", "shift+up", "shift+down":
		return true
	}
	return false
}

// keyMayEdit reports whether the textarea may change its value for press.
// It over-approximates rather than risk missing an undo step.
func keyMayEdit(press tea.KeyPressMsg) bool {
	if press.Text != "" {
		return true
	}
	return editKindFor(press) != editNone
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

// atLastVisualLine reports whether the cursor sits on the final visual row of
// the final logical line.
func (m *Model) atLastVisualLine() bool {
	info := m.area.LineInfo()
	return m.area.Line() == m.area.LineCount()-1 && info.RowOffset+1 >= max(info.Height, 1)
}

// browse walks history; step 1 goes back in time, -1 returns towards the
// draft. The pre-history draft is saved once when browsing starts and survives
// edits to recalled entries, so Down can always bring it back.
func (m *Model) browse(step int) bool {
	if !m.historyBrowsing() {
		if step < 0 || len(m.history) == 0 {
			return false
		}
		m.draft = m.area.Value()
		m.recall = -1
	}
	next := m.recall + step
	if next < -1 || next >= len(m.history) {
		return false
	}
	before := m.snapshot()
	m.recall = next
	if next == -1 {
		m.setAreaValue(m.draft)
		m.resetBrowsing()
	} else {
		m.setAreaValue(m.history[len(m.history)-1-next])
	}
	m.area.MoveToEnd()
	m.recordEdit(before, kindRecall)
	m.comp = completionState{}
	return true
}

// Mode reports whether the value is a direct shell command. It agrees with
// the app's submit path: leading whitespace before '!' is allowed and "!!" is
// ordinary prompt text (history expansion stays with the model).
func (m *Model) Mode() Mode {
	if m.promptState != nil {
		if m.promptState.shell {
			return ModeShell
		}
		return ModePrompt
	}
	if _, ok := shellCommandValue(m.area.Value()); ok {
		return ModeShell
	}
	return ModePrompt
}

// ShellCommand returns the command part of a shell-mode value, or "" when the
// value is not direct shell input. Detection and trimming mirror the app's
// shellCommand: surrounding whitespace is trimmed, the single leading '!' is
// removed and inner newlines are preserved.
func (m *Model) ShellCommand() string {
	command, _ := shellCommandValue(m.area.Value())
	return command
}

// shellCommandValue implements the shared shell-prefix rule. It must stay in
// step with app.shellCommand.
func shellCommandValue(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "!!") {
		return "", false
	}
	return strings.TrimPrefix(trimmed, "!"), true
}

// syncPrompt keeps the shared prompt callback in step with the current value.
func (m *Model) syncPrompt() { m.syncPromptValue(m.area.Value()) }

// syncPromptValue is syncPrompt for callers that already have the value.
func (m *Model) syncPromptValue(value string) {
	if m.promptState == nil {
		m.promptState = &promptState{}
	}
	_, m.promptState.shell = shellCommandValue(value)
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
	text = normalizePaste(text)
	m.area.SetValue(text)
	m.syncPromptValue(text)
}
