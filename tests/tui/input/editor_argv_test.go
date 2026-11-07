package input_test

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeEditor installs an executable with a deliberately odd name and returns
// its path; the test asserts that the parser resolves it without splitting.
func fakeEditor(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

func TestEditorArgvSplitsQuotedArguments(t *testing.T) {
	program := fakeEditor(t, "vim")
	m := newModel(t)
	m.SetEditor(`vim '+set ft=markdown'`)
	argv, path, err := m.EditorCommand()
	if err != nil {
		t.Fatal(err)
	}
	if len(argv) != 2 || argv[0] != program || argv[1] != "+set ft=markdown" {
		t.Fatalf("argv = %q", argv)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("temp file: %v", err)
	}
}

func TestEditorArgvKeepsPathsWithSpaces(t *testing.T) {
	bin := t.TempDir()
	name := filepath.Join(bin, "my editor")
	if err := os.WriteFile(name, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := newModel(t)
	m.SetEditor(`"` + name + `"`)
	argv, _, err := m.EditorCommand()
	if err != nil {
		t.Fatal(err)
	}
	if len(argv) != 1 || argv[0] != name {
		t.Fatalf("argv = %q", argv)
	}
}

func TestEditorArgvNoArguments(t *testing.T) {
	program := fakeEditor(t, "hx")
	m := newModel(t)
	m.SetEditor("hx")
	argv, _, err := m.EditorCommand()
	if err != nil {
		t.Fatal(err)
	}
	if len(argv) != 1 || argv[0] != program {
		t.Fatalf("argv = %q", argv)
	}
}

func TestEditorMissingIsAnError(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	t.Setenv("PATH", t.TempDir())
	m := newModel(t)
	m.SetEditor("no-such-editor-xyz")
	if _, _, err := m.EditorCommand(); err == nil {
		t.Fatal("missing editor must fail before the TUI suspends")
	}
	m.SetEditor("")
	if _, err := m.Editor(); err == nil {
		t.Fatal("no editor and no nano must fail")
	}
}

func TestEditorUnterminatedQuote(t *testing.T) {
	fakeEditor(t, "ed")
	m := newModel(t)
	m.SetEditor(`ed "unterminated`)
	if _, _, err := m.EditorCommand(); err == nil {
		t.Fatal("unterminated quote must be rejected")
	}
}
