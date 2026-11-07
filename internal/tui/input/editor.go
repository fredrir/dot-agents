package input

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"unicode"
)

func (m *Model) SetEditor(editor string) { m.editor = strings.TrimSpace(editor) }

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
	if _, err := exec.LookPath("nano"); err == nil {
		return "nano", nil
	}
	return "", errors.New("no external editor: set $VISUAL or $EDITOR (nano is not installed)")
}

func (m *Model) EditorArgv() ([]string, error) {
	editor, err := m.Editor()
	if err != nil {
		return nil, err
	}
	argv, err := splitEditorCommand(editor)
	if err != nil {
		return nil, fmt.Errorf("editor command %q: %w", editor, err)
	}
	program, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, fmt.Errorf("editor %q not found: %w", argv[0], err)
	}
	argv[0] = program
	return argv, nil
}

func (m *Model) EditorCommand() ([]string, string, error) {
	if m.editorPath != "" {
		_ = os.Remove(m.editorPath)
		m.editorPath = ""
	}
	argv, err := m.EditorArgv()
	if err != nil {
		return nil, "", err
	}
	file, err := os.CreateTemp("", "dot-agents-*.md")
	if err != nil {
		return nil, "", err
	}
	path := file.Name()
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, "", err
	}
	if _, err := file.WriteString(m.area.Value()); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return nil, "", err
	}
	m.editorPath = path
	return argv, path, nil
}

func (m *Model) ExternalEditor(editor string) ([]string, string, error) {
	m.SetEditor(editor)
	return m.EditorCommand()
}

func (m *Model) ApplyEditor(text string) {
	text = normalizePaste(text)
	before := m.snapshot()
	m.setAreaValue(text)
	m.area.MoveToEnd()
	m.pushUndo(before)
	m.redo = nil
	m.lastKind = editNone
	m.keepBrowsing()
	m.comp = completionState{}
	m.DiscardEditor()
}

func (m *Model) EditorPath() string { return m.editorPath }

func (m *Model) DiscardEditor() {
	if m.editorPath == "" {
		return
	}
	_ = os.Remove(m.editorPath)
	m.editorPath = ""
}

func splitEditorCommand(command string) ([]string, error) {
	runes := []rune(command)
	var (
		argv  []string
		word  strings.Builder
		quote rune
	)
	flush := func() {
		if word.Len() > 0 {
			argv = append(argv, word.String())
			word.Reset()
		}
	}
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
				continue
			}
			word.WriteRune(r)
		case quote == '"':
			switch {
			case r == '"':
				quote = 0
			case r == '\\' && i+1 < len(runes) && strings.ContainsRune("\"\\$`\n", runes[i+1]):
				i++
				word.WriteRune(runes[i])
			default:
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case r == '\\':
			if i+1 < len(runes) {
				i++
				word.WriteRune(runes[i])
			} else {
				word.WriteRune(r)
			}
		case unicode.IsSpace(r):
			flush()
		default:
			word.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote")
	}
	flush()
	if len(argv) == 0 {
		return nil, errors.New("empty command")
	}
	return argv, nil
}
