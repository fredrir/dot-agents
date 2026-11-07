package input

import (
	"os"
	"strings"
)

// SetEditor overrides the external editor command. An empty value falls back
// to $VISUAL, $EDITOR, then nano.
func (m *Model) SetEditor(editor string) { m.editor = strings.TrimSpace(editor) }

// Editor resolves the external editor command. The package never launches it;
// the app should run it with tea.ExecProcess.
func (m *Model) Editor() (string, error) {
	if m.editor != "" {
		return m.editor, nil
	}
	if visual := strings.TrimSpace(os.Getenv("VISUAL")); visual != "" {
		return visual, nil
	}
	if editor := strings.TrimSpace(os.Getenv("EDITOR")); editor != "" {
		return editor, nil
	}
	return "nano", nil
}

// EditorCommand writes the current text to a private temp file and returns
// (editor, path, error). The app runs:
//
//	editor, path, err := m.EditorCommand()
//	cmd := exec.Command(editor, path)
//
// ApplyEditor(text) replaces the composer contents and removes the temp file.
func (m *Model) EditorCommand() (string, string, error) {
	if m.editorPath != "" {
		os.Remove(m.editorPath)
		m.editorPath = ""
	}
	editor, err := m.Editor()
	if err != nil {
		return "", "", err
	}
	file, err := os.CreateTemp("", "dot-agents-*.md")
	if err != nil {
		return "", "", err
	}
	path := file.Name()
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		os.Remove(path)
		return "", "", err
	}
	if _, err := file.WriteString(m.area.Value()); err != nil {
		file.Close()
		os.Remove(path)
		return "", "", err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", "", err
	}
	m.editorPath = path
	return editor, path, nil
}

// ExternalEditor sets the editor command and prepares a temp file, matching
// the plan-level convenience API.
func (m *Model) ExternalEditor(editor string) (string, string, error) {
	m.SetEditor(editor)
	return m.EditorCommand()
}

// ApplyEditor replaces the composer text with edited text as one undoable
// step and leaves the cursor at the end.
func (m *Model) ApplyEditor(text string) {
	text = normalizePaste(text)
	before := m.snapshot()
	m.setAreaValue(text)
	m.area.MoveToEnd()
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	m.recall, m.draft = -1, ""
	m.comp = completionState{}
	m.DiscardEditor()
}

// EditorPath reports the temp file created by the last EditorCommand, if any.
func (m *Model) EditorPath() string { return m.editorPath }

// DiscardEditor removes the temp file created by EditorCommand, if any.
func (m *Model) DiscardEditor() {
	if m.editorPath == "" {
		return
	}
	os.Remove(m.editorPath)
	m.editorPath = ""
}
