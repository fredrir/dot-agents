package input

import (
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

	maxAreaLines = 10000

	defaultPrompt = "› "
	shellPrompt   = "$ "
	indent        = "  "
)

type Mode int

const (
	ModePrompt Mode = iota
	ModeShell

	Prompt = ModePrompt
	Shell  = ModeShell
)

type Model struct {
	area        textarea.Model
	theme       *theme.Theme
	promptState *promptState
	width       int
	history     []string
	recall      int
	draft       string

	undo      []snapshot
	redo      []snapshot
	undoBytes int
	lastKind  editKind
	lastEdit  time.Time

	comp      completionState
	cwd       string
	compCache *dirCache
	home      string
	homeSet   bool
	line      lineIndex

	attachments []Attachment

	draftDir string
	draftKey string

	editor     string
	editorPath string

	editing    bool
	editBackup string
}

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

type promptState struct{ shell bool }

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

func (m *Model) SetWidth(width int) {
	next := max(width, 1)
	areaWidth := max(next, promptWidth+1)
	if next == m.width && m.area.Width() == areaWidth {
		return
	}
	m.width = next
	m.area.SetWidth(areaWidth)
}

func (m *Model) Width() int { return m.width }

func (m *Model) SetHeight(height int) {
	rows := max(height-len(m.headerLines()), 1)
	if rows != m.area.Height() {
		m.area.SetHeight(rows)
	}
}

func (m *Model) Height() int { return len(m.headerLines()) + max(m.area.Height(), 1) }

func (m *Model) Value() string { return m.area.Value() }

func (m *Model) Line() int   { return m.area.Line() }
func (m *Model) Column() int { return m.area.Column() }

func (m *Model) SetValue(text string) {
	m.setAreaValue(text)
	m.area.MoveToEnd()
	m.resetUndo()
	m.resetBrowsing()
	m.comp = completionState{}
}

func (m *Model) Reset() {
	m.DiscardEditor()
	m.area.Reset()
	m.syncPromptValue("")
	m.resetBrowsing()
	m.attachments = nil
	m.editing, m.editBackup = false, ""
	m.resetUndo()
	m.comp = completionState{}
	m.invalidateLine()
}

func (m *Model) Remember(text string) {
	text = strings.TrimSpace(text)
	if text == "" || (len(m.history) > 0 && m.history[len(m.history)-1] == text) {
		return
	}
	m.history = append(m.history, text)
	m.resetBrowsing()
}

func (m *Model) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		m.paste(msg.Content)
		return nil
	case tea.KeyPressMsg:
		if m.key(msg) {
			return nil
		}
		return m.updateKey(msg)
	}
	var cmd tea.Cmd
	m.area, cmd = m.area.Update(msg)
	return cmd
}

func (m *Model) updateKey(press tea.KeyPressMsg) tea.Cmd {
	editable := keyMayEdit(press)
	before := snapshot{}
	if editable {
		before = m.snapshot()
	} else {
		before.row, before.col = m.area.Line(), m.area.Column()
	}
	hadSelection := editable && m.area.HasSelection()

	var cmd tea.Cmd
	m.area, cmd = m.area.Update(press)

	changed := false
	if editable {
		if value := m.area.Value(); value != before.value {
			m.recordEdit(before, editKindFor(press))
			m.syncPromptValue(value)
			m.noteEditValue(value, before.row, hadSelection)
			changed = true
		} else {
			m.lastKind = editNone
		}
	} else {
		m.lastKind = editNone
	}

	moved := m.area.Line() != before.row || m.area.Column() != before.col
	if changed || moved || (!m.comp.open && keyMayMoveCursor(press)) {
		m.refreshCompletion()
	}
	return cmd
}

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

func keyMayEdit(press tea.KeyPressMsg) bool {
	if press.Text != "" {
		return true
	}
	return editKindFor(press) != editNone
}

func (m *Model) key(press tea.KeyPressMsg) bool {
	switch press.Keystroke() {
	case "ctrl+z":
		m.Undo()
		return true
	case "ctrl+shift+z", "ctrl+shift+Z", "ctrl+y":
		m.Redo()
		return true
	case "enter", "ctrl+m":
		m.lastKind = editNone
		m.comp = completionState{}
		return true
	case "esc":
		if m.comp.open {
			m.comp = completionState{}
			return true
		}
		return false
	case "tab":
		if m.Complete() {
			return true
		}
		return false
	case "up":
		if m.area.Line() == 0 && m.area.LineInfo().RowOffset == 0 {
			if m.browse(1) {
				return true
			}
		}
	case "down":
		if m.atLastVisualLine() {
			if m.browse(-1) {
				return true
			}
		}
	}
	return false
}

func (m *Model) atLastVisualLine() bool {
	info := m.area.LineInfo()
	return m.area.Line() == m.area.LineCount()-1 && info.RowOffset+1 >= max(info.Height, 1)
}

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

func (m *Model) ShellCommand() string {
	command, _ := shellCommandValue(m.area.Value())
	return command
}

func shellCommandValue(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "!!") {
		return "", false
	}
	return strings.TrimPrefix(trimmed, "!"), true
}

func (m *Model) syncPrompt() { m.syncPromptValue(m.area.Value()) }

func (m *Model) syncPromptValue(value string) {
	if m.promptState == nil {
		m.promptState = &promptState{}
	}
	_, m.promptState.shell = shellCommandValue(value)
}

func (m *Model) View() string {
	header := m.headerLines()
	view := m.area.View()
	if len(header) == 0 {
		return view
	}
	return strings.Join(header, "\n") + "\n" + view
}

func (m *Model) Cursor() *tea.Cursor {
	cursor := m.area.Cursor()
	if cursor == nil {
		return nil
	}
	cursor.Y += len(m.headerLines())
	if limit := m.Height() - 1; cursor.Y > limit {
		cursor.Y = max(limit, 0)
	}
	return cursor
}

func (m *Model) headerLines() []string {
	width := max(m.width, 1)
	var lines []string
	if m.editing {
		lines = append(lines, fit(m.theme.Faint.Render("editing queued message"), width))
	}
	if m.Mode() == ModeShell {
		lines = append(lines, fit(m.theme.Faint.Render("! shell command"), width))
	}
	lines = append(lines, m.attachmentLines(width)...)
	return lines
}

func fit(line string, width int) string {
	if width <= 0 {
		return ""
	}
	return xansi.Truncate(line, width, "…")
}

func (m *Model) setAreaValue(text string) {
	text = normalizePaste(text)
	m.area.SetValue(text)
	m.syncPromptValue(text)
	m.invalidateLine()
}

func (m *Model) setAreaValueCursor(text string, row, col int) {
	text = normalizePaste(text)
	value := text
	if !m.buildValueAtCursor(text, row, col) {
		m.setAreaValue(text)
		m.area.MoveToEnd()
		value = m.area.Value()
		row = clamp(row, 0, m.area.LineCount()-1)
		if !m.buildValueAtCursor(value, row, col) {
			m.setCursor(row, col)
		}
	}
	m.syncPromptValue(value)
	m.invalidateLine()
	m.scrollCursorIntoView()
}

func (m *Model) buildValueAtCursor(text string, row, col int) bool {
	lines := strings.Count(text, "\n") + 1
	if lines > maxAreaLines || !verbatimValue(text) {
		return false
	}
	if row >= lines-1 {
		m.resetAreaValue(text)
		m.area.SetCursorColumn(col)
		return m.area.LineCount() == lines
	}
	offset, ok := cursorOffsetInValue(text, row, col)
	if !ok {
		return false
	}
	m.resetAreaValue(text[offset:])
	m.area.MoveToBegin()
	m.area.InsertString(text[:offset])
	return m.area.LineCount() == lines
}

func (m *Model) resetAreaValue(text string) {
	m.area.Reset()
	m.area.InsertString(text)
}

func (m *Model) scrollCursorIntoView() {
	cursor := m.area.Cursor()
	if cursor == nil || (cursor.Y >= 0 && cursor.Y < m.area.Height()) {
		return
	}
	_ = m.area.View()
	m.area.SetHeight(m.area.Height())
}

func verbatimValue(text string) bool {
	for _, r := range text {
		if r == '\n' {
			continue
		}
		if r == utf8.RuneError || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func cursorOffsetInValue(text string, row, col int) (int, bool) {
	if row < 0 || col < 0 {
		return 0, false
	}
	offset := 0
	for range row {
		next := strings.IndexByte(text[offset:], '\n')
		if next < 0 {
			return 0, false
		}
		offset += next + 1
	}
	rest := text[offset:]
	end := strings.IndexByte(rest, '\n')
	if end < 0 {
		end = len(rest)
	}
	line := rest[:end]
	for range col {
		if line == "" {
			break
		}
		_, size := utf8.DecodeRuneInString(line)
		line = line[size:]
	}
	return offset + end - len(line), true
}
