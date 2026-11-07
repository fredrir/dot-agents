package app

// Phase C: external editor.
//
// keymap.Editor writes the composer to a private temp file and suspends the
// TUI while the configured editor runs through tea.ExecProcess. The callback
// reads the file and returns EditorFinishedMsg; applying it replaces the
// composer as one undoable step and persists the draft.

import (
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
)

// EditorFinishedMsg reports an editor run. Text is the edited file contents and
// Err is a launch or read failure; tests can deliver it directly.
type EditorFinishedMsg struct {
	Text string
	Err  error
}

func init() {
	registerAction(keymap.Editor, func(m *Model) tea.Cmd { return m.openEditor() })
	registerCommandHandler("editor", func(m *Model) tea.Cmd { return m.openEditor() })
	registerMessage(func(m *Model, msg EditorFinishedMsg) tea.Cmd { return m.onEditorFinished(msg) })
}

// OpenEditor starts the external editor for the current composer. It is
// exported for tests; the alt+v action calls the same method.
func (m *Model) OpenEditor() tea.Cmd { return m.openEditor() }

// EditorTempPath is the temp file created by the last OpenEditor call.
func (m *Model) EditorTempPath() string { return m.input.EditorPath() }

func (m *Model) openEditor() tea.Cmd {
	editor, path, err := m.input.EditorCommand()
	if err != nil {
		m.addIssue(IssueError, "external editor could not start", err.Error(), true, nil)
		return m.notify("external editor could not start", toastError)
	}
	fields := editorFields(editor)
	args := append(append([]string(nil), fields[1:]...), path)
	command := exec.Command(fields[0], args...)
	return tea.ExecProcess(command, func(runErr error) tea.Msg {
		if runErr != nil {
			return EditorFinishedMsg{Err: runErr}
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return EditorFinishedMsg{Err: readErr}
		}
		return EditorFinishedMsg{Text: string(data)}
	})
}

// editorFields splits a configured editor command. Quoted arguments are not
// interpreted: a value containing quotes is treated as one binary path, which
// keeps odd paths from silently executing the wrong program.
func editorFields(editor string) []string {
	editor = strings.TrimSpace(editor)
	if editor == "" {
		return []string{"nano"}
	}
	if strings.ContainsAny(editor, `"'`) {
		return []string{editor}
	}
	fields := strings.Fields(editor)
	if len(fields) == 0 {
		return []string{"nano"}
	}
	return fields
}

func (m *Model) onEditorFinished(msg EditorFinishedMsg) tea.Cmd {
	if msg.Err != nil {
		m.input.DiscardEditor()
		m.addIssue(IssueError, "external editor failed", msg.Err.Error(), true, nil)
		return m.notify("external editor failed", toastError)
	}
	m.input.ApplyEditor(msg.Text)
	m.saveDraft()
	return m.animate()
}
