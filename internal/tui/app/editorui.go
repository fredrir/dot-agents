package app

import (
	"os"
	"os/exec"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/keymap"
)

type EditorFinishedMsg struct {
	Text string
	Err  error
}

func init() {
	registerAction(keymap.Editor, func(m *Model) tea.Cmd { return m.openEditor() })
	registerCommandHandler("editor", func(m *Model) tea.Cmd { return m.openEditor() })
	registerMessage(func(m *Model, msg EditorFinishedMsg) tea.Cmd { return m.onEditorFinished(msg) })
}

func (m *Model) OpenEditor() tea.Cmd { return m.openEditor() }

func (m *Model) EditorTempPath() string { return m.input.EditorPath() }

func (m *Model) openEditor() tea.Cmd {
	argv, path, err := m.input.EditorCommand()
	if err != nil {
		m.addIssue(IssueError, "external editor could not start: "+err.Error(), true, nil)
		return m.notify("external editor could not start", toastError)
	}
	args := append(append([]string(nil), argv[1:]...), path)
	command := exec.Command(argv[0], args...)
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

func (m *Model) onEditorFinished(msg EditorFinishedMsg) tea.Cmd {
	if msg.Err != nil {
		m.input.DiscardEditor()
		m.addIssue(IssueError, "external editor failed: "+msg.Err.Error(), true, nil)
		return m.notify("external editor failed", toastError)
	}
	m.input.ApplyEditor(msg.Text)
	m.saveDraft()
	return m.animate()
}
