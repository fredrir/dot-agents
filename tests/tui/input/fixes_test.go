package input_test

// Regression tests for data-loss and safety defects in the prompt composer:
// draft-key collisions, queued-edit undo leaks, draft cursor/CRLF restore,
// editor temp-file leaks, no-op pastes, stranded history drafts, huge-paste
// undo, attachment validation/display names and shell-prefix consistency.

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"

	"github.com/fredrir/dot-agents/internal/tui/input"
)

func TestDraftKeysAreInjectiveAndFilesystemSafe(t *testing.T) {
	dir := t.TempDir()
	longKey := strings.Repeat("🙂long-", 40)
	keys := []string{
		"a/b", "a_b", "a b",
		"агент", ".", "..", "_",
		longKey, strings.Repeat("🙂", 200),
		"../../etc/passwd", `..\..\windows`, "CON", "a:b*c?d",
		"Alice", "alice",
	}

	m := newModel(t)
	m.SetDraftDir(dir)
	for i, key := range keys {
		m.Reset()
		m.SetValue(fmt.Sprintf("value-%d-%s", i, key))
		if err := m.SaveDraft(key); err != nil {
			t.Fatalf("save %q: %v", key, err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(keys) {
		t.Fatalf("draft files = %d, want %d distinct files: %v", len(entries), len(keys), names(entries))
	}
	reserved := map[string]bool{
		"con": true, "prn": true, "aux": true, "nul": true,
		"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
		"com6": true, "com7": true, "com8": true, "com9": true,
		"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
		"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if seen[name] {
			t.Fatalf("duplicate draft file %q", name)
		}
		seen[name] = true
		switch {
		case filepath.Base(name) != name:
			t.Fatalf("draft name contains a path: %q", name)
		case strings.ContainsAny(name, `/\`):
			t.Fatalf("draft name contains a separator: %q", name)
		case name == "." || name == "..":
			t.Fatalf("draft name is a dot entry: %q", name)
		case strings.HasPrefix(name, "."):
			t.Fatalf("draft name is hidden: %q", name)
		case strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "):
			t.Fatalf("draft name has a trailing dot or space: %q", name)
		case len(name) > 100:
			t.Fatalf("draft name is not bounded: %d bytes", len(name))
		case reserved[strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))]:
			t.Fatalf("draft name is reserved on Windows: %q", name)
		case strings.ContainsFunc(name, unicode.IsControl):
			t.Fatalf("draft name contains control characters: %q", name)
		}
	}

	for i, key := range keys {
		fresh := newModel(t)
		fresh.SetDraftDir(dir)
		if err := fresh.LoadDraft(key); err != nil {
			t.Fatalf("load %q: %v", key, err)
		}
		if want := fmt.Sprintf("value-%d-%s", i, key); fresh.Value() != want {
			t.Fatalf("load %q = %q, want %q", key, fresh.Value(), want)
		}
	}

	// Traversal keys must stay inside the draft directory, and reading one
	// back must not escape either.
	parent := t.TempDir()
	safe := filepath.Join(parent, "drafts")
	tm := newModel(t)
	tm.SetDraftDir(safe)
	tm.SetValue("traversal")
	if err := tm.SaveDraft("../../escape"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(parent, "escape.json")); !os.IsNotExist(err) {
		t.Fatalf("draft escaped the directory: %v", err)
	}
	tm.Reset()
	if err := tm.LoadDraft("../../escape"); err != nil || tm.Value() != "traversal" {
		t.Fatalf("traversal load value=%q err=%v", tm.Value(), err)
	}
}

func TestSaveDraftValueIsPureAndRestoresCursor(t *testing.T) {
	dir := t.TempDir()
	m := newModel(t)
	m.SetDraftDir(dir)
	m.SetDraftKey("current")
	m.SetValue("composer text")

	if err := m.SaveDraftValue("other", "x\ny\nz", 2, 1); err != nil {
		t.Fatalf("SaveDraftValue: %v", err)
	}
	if m.Value() != "composer text" {
		t.Fatalf("SaveDraftValue changed the value: %q", m.Value())
	}
	if m.DraftKey() != "current" {
		t.Fatalf("SaveDraftValue changed the draft key: %q", m.DraftKey())
	}

	fresh := newModel(t)
	fresh.SetDraftDir(dir)
	if err := fresh.LoadDraft("other"); err != nil {
		t.Fatal(err)
	}
	if fresh.Value() != "x\ny\nz" {
		t.Fatalf("loaded value = %q", fresh.Value())
	}
	if row, col := areaLineCol(fresh); row != 2 || col != 1 {
		t.Fatalf("loaded cursor = %d,%d", row, col)
	}
}

func TestLoadDraftAlwaysRestoresCursorAndNormalizesCRLF(t *testing.T) {
	dir := t.TempDir()
	m := newModel(t)
	m.SetDraftDir(dir)

	// A stored (0, 0) cursor must be honored even though the loader first
	// moves to the end; previously it was treated as "no cursor saved".
	if err := m.SaveDraftValue("zero", "hello", 0, 0); err != nil {
		t.Fatal(err)
	}
	m.SetValue("temporary")
	if err := m.LoadDraft("zero"); err != nil {
		t.Fatal(err)
	}
	if m.Value() != "hello" {
		t.Fatalf("zero draft value = %q", m.Value())
	}
	if row, col := areaLineCol(m); row != 0 || col != 0 {
		t.Fatalf("zero draft cursor = %d,%d, want 0,0", row, col)
	}

	// Legacy or hand-written drafts may contain CRLF; loading must normalize
	// it just like SetValue/paste so the textarea sees one row per line.
	if err := m.SaveDraftValue("crlf", "a\r\nb", 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := m.LoadDraft("crlf"); err != nil {
		t.Fatal(err)
	}
	if m.Value() != "a\nb" {
		t.Fatalf("CRLF draft value = %q", m.Value())
	}
	if row, col := areaLineCol(m); row != 1 || col != 1 {
		t.Fatalf("CRLF draft cursor = %d,%d", row, col)
	}
	if m.Height() != 2 {
		t.Fatalf("CRLF draft height = %d", m.Height())
	}
}

func TestFinishEditResetsUndoAndRedo(t *testing.T) {
	m := newModel(t)
	m.SetValue("composer draft")
	m.StartEdit("queued message")
	typeText(t, m, "!")
	if got := m.FinishEdit(); got != "queued message!" {
		t.Fatalf("FinishEdit = %q", got)
	}
	if m.Value() != "composer draft" {
		t.Fatalf("restored value = %q", m.Value())
	}
	if m.CanUndo() || m.CanRedo() {
		t.Fatalf("undo/redo survived FinishEdit: %v/%v", m.CanUndo(), m.CanRedo())
	}
	if m.Undo() {
		t.Fatal("Undo after FinishEdit should be a no-op")
	}
	if m.Value() != "composer draft" {
		t.Fatalf("Undo resurrected %q", m.Value())
	}
	if m.Redo() {
		t.Fatal("Redo after FinishEdit should be a no-op")
	}
	if m.Value() != "composer draft" {
		t.Fatalf("Redo resurrected %q", m.Value())
	}

	// New edits after finishing start a fresh history that can only restore
	// the composer draft, never the queued text.
	typeText(t, m, "x")
	if !m.Undo() || m.Value() != "composer draft" {
		t.Fatalf("undo new edit = %q", m.Value())
	}
	if strings.Contains(m.Value(), "queued") {
		t.Fatalf("queued text leaked into undo: %q", m.Value())
	}
}

func TestEditorResetRemovesTempFile(t *testing.T) {
	m := newModel(t)
	m.SetEditor("true")

	_, first, err := m.EditorCommand()
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := m.EditorCommand()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("first temp file still exists: %v", err)
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatalf("second temp file missing: %v", err)
	}
	if m.EditorPath() != second {
		t.Fatalf("EditorPath = %q", m.EditorPath())
	}

	m.Reset()
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatalf("Reset left editor temp file behind: %v", err)
	}
	if m.EditorPath() != "" {
		t.Fatalf("EditorPath after Reset = %q", m.EditorPath())
	}
}

func TestNoOpPasteKeepsRedoAndUndoStack(t *testing.T) {
	m := newModel(t)
	m.SetValue("text")
	typeText(t, m, "x")
	if m.Value() != "textx" {
		t.Fatalf("value = %q", m.Value())
	}
	if !m.Undo() || m.Value() != "text" {
		t.Fatalf("undo = %q", m.Value())
	}
	if !m.CanRedo() || m.CanUndo() {
		t.Fatalf("redo/undo state = %v/%v", m.CanRedo(), m.CanUndo())
	}

	for _, content := range []string{
		"",
		"\x1b[200~\x1b[201~",
		"\x01\x02",
		"\x1b",
		"\x00",
	} {
		paste(m, content)
		if m.Value() != "text" {
			t.Fatalf("paste %q changed value to %q", content, m.Value())
		}
		if !m.CanRedo() {
			t.Fatalf("paste %q cleared redo", content)
		}
		if m.CanUndo() {
			t.Fatalf("paste %q pushed an undo step", content)
		}
	}
	if !m.Redo() || m.Value() != "textx" {
		t.Fatalf("redo after no-op pastes = %q", m.Value())
	}
}

func TestHistoryEditKeepsSavedDraft(t *testing.T) {
	m := newModel(t)
	m.Remember("one")
	m.Remember("two")
	typeText(t, m, "draft")
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "two" {
		t.Fatalf("up = %q", m.Value())
	}
	typeText(t, m, "!")
	// Down after editing a recalled entry must restore the original draft,
	// not lose it because typing cleared the recall index.
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.Value() != "draft" {
		t.Fatalf("down after edit = %q, want saved draft", m.Value())
	}
	// Up after an edit must recall history again without overwriting the
	// saved draft with the edited text.
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "two" {
		t.Fatalf("up after draft restore = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.Value() != "draft" {
		t.Fatalf("second draft restore = %q", m.Value())
	}

	// Up at the oldest entry is a no-op and must not clobber the draft.
	single := newModel(t)
	single.Remember("only")
	typeText(t, single, "draft2")
	single.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	single.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if single.Value() != "only" {
		t.Fatalf("single-history edit = %q", single.Value())
	}
	single.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if single.Value() != "draft2" {
		t.Fatalf("single-history draft = %q", single.Value())
	}

	// The searchable RecallHistory API follows the same rules.
	picker := newModel(t)
	picker.Remember("alpha")
	typeText(t, picker, "picker draft")
	if !picker.RecallHistory(0) {
		t.Fatal("RecallHistory failed")
	}
	typeText(t, picker, "!")
	picker.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if picker.Value() != "picker draft" {
		t.Fatalf("RecallHistory draft = %q", picker.Value())
	}
}

func TestHugePasteUndoRecoversPastedText(t *testing.T) {
	m := newModel(t)
	m.SetValue("")
	content := strings.Repeat("x", 300<<10)
	paste(m, content)
	if m.Value() != content {
		t.Fatalf("paste value length = %d", len(m.Value()))
	}
	typeText(t, m, "y")
	if m.Value() != content+"y" {
		t.Fatalf("typed value length = %d", len(m.Value()))
	}
	if !m.Undo() {
		t.Fatal("first Undo failed")
	}
	if m.Value() != content {
		t.Fatalf("first Undo did not restore pasted text: len=%d", len(m.Value()))
	}
	if !m.Undo() {
		t.Fatal("second Undo failed")
	}
	if m.Value() != "" {
		t.Fatalf("second Undo = %q", m.Value())
	}
}

func TestAttachmentsRejectNonRegularFiles(t *testing.T) {
	m := newModel(t)
	dir := t.TempDir()

	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Logf("mkfifo unsupported: %v", err)
	} else {
		done := make(chan error, 1)
		go func() { done <- m.AddAttachment(fifo) }()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("FIFO attachment accepted")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("FIFO attachment blocked on open")
		}
	}

	if _, err := os.Stat("/dev/null"); err == nil {
		if err := m.AddAttachment("/dev/null"); err == nil {
			t.Fatal("/dev/null attachment accepted")
		}
	}
	if err := m.AddAttachment(dir); err == nil {
		t.Fatal("directory attachment accepted")
	}

	socket := filepath.Join(dir, "sock")
	listener, err := net.Listen("unix", socket)
	if err == nil {
		defer func() { _ = listener.Close() }()
		if err := m.AddAttachment(socket); err == nil {
			t.Fatal("socket attachment accepted")
		}
	}

	if len(m.Attachments()) != 0 {
		t.Fatalf("non-regular paths were staged: %+v", m.Attachments())
	}
}

func TestAttachmentNamesCannotBreakLayout(t *testing.T) {
	dir := t.TempDir()
	name := "evil\nname\x1b[31mred.txt"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("contents"), 0o600); err != nil {
		t.Skipf("filesystem rejects control characters in names: %v", err)
	}

	m := newModel(t)
	baseHeight := m.Height()
	baseCursorY := m.Cursor().Y
	if err := m.AddAttachment(path); err != nil {
		t.Fatalf("add attachment: %v", err)
	}
	attachment := m.Attachments()[0]
	for _, forbidden := range []string{"\n", "\r", "\t", "\x1b"} {
		if strings.Contains(attachment.Name, forbidden) {
			t.Fatalf("display name %q contains %q", attachment.Name, forbidden)
		}
	}
	if !strings.Contains(attachment.Name, "evil") || !strings.Contains(attachment.Name, "red.txt") {
		t.Fatalf("display name lost readable parts: %q", attachment.Name)
	}
	if got := lineCount(m.View()); got != m.Height() {
		t.Fatalf("view lines = %d, height = %d\n%s", got, m.Height(), m.View())
	}
	if m.Height() != baseHeight+1 {
		t.Fatalf("height = %d, base %d", m.Height(), baseHeight)
	}
	if m.Cursor().Y != baseCursorY+1 {
		t.Fatalf("cursor Y = %d, want %d", m.Cursor().Y, baseCursorY+1)
	}
	if strings.Contains(xansi.Strip(m.View()), "\x1b") {
		t.Fatalf("view leaked an escape sequence:\n%q", m.View())
	}

	long := filepath.Join(dir, strings.Repeat("a", 200)+".txt")
	if err := os.WriteFile(long, []byte("long"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAttachment(long); err != nil {
		t.Fatal(err)
	}
	names := m.Attachments()
	if got := len([]rune(names[len(names)-1].Name)); got > 65 {
		t.Fatalf("long display name = %d runes", got)
	}
	if got := lineCount(m.View()); got != m.Height() {
		t.Fatalf("long-name view lines = %d, height = %d", got, m.Height())
	}
}

func TestAttachmentsDedupeByFileIdentity(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "original.txt")
	if err := os.WriteFile(original, []byte("same"), 0o600); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(dir, "hard.txt")
	if err := os.Link(original, hard); err != nil {
		t.Logf("hard links unsupported: %v", err)
	} else {
		m := newModel(t)
		if err := m.AddAttachment(original); err != nil {
			t.Fatal(err)
		}
		if err := m.AddAttachment(hard); err != nil {
			t.Fatal(err)
		}
		if got := len(m.Attachments()); got != 1 {
			t.Fatalf("hard link staged twice: %d", got)
		}
	}

	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(original, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	m := newModel(t)
	if err := m.AddAttachment(original); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAttachment(link); err != nil {
		t.Fatal(err)
	}
	if got := len(m.Attachments()); got != 1 {
		t.Fatalf("symlink staged twice: %d", got)
	}
}

func TestShellPrefixMatchesSubmitRules(t *testing.T) {
	cases := []struct {
		value   string
		mode    input.Mode
		command string
	}{
		{"!ls -la", input.ModeShell, "ls -la"},
		{"  !echo hi", input.ModeShell, "echo hi"},
		{"\n!ls", input.ModeShell, "ls"},
		{"!!ls", input.ModePrompt, ""},
		{"  !!ls", input.ModePrompt, ""},
		{" ! !ls", input.ModeShell, " !ls"},
		{"!echo one\necho two", input.ModeShell, "echo one\necho two"},
		{"!echo one\n  echo two\n", input.ModeShell, "echo one\n  echo two"},
		{"   ", input.ModePrompt, ""},
		{"", input.ModePrompt, ""},
		{"!", input.ModeShell, ""},
	}
	m := newModel(t)
	for _, tc := range cases {
		m.SetValue(tc.value)
		if got := m.Mode(); got != tc.mode {
			t.Fatalf("%q mode = %v, want %v", tc.value, got, tc.mode)
		}
		if got := m.ShellCommand(); got != tc.command {
			t.Fatalf("%q command = %q, want %q", tc.value, got, tc.command)
		}
		view := m.View()
		if hasShellHint := strings.Contains(view, "$ ") && strings.Contains(view, "shell"); hasShellHint != (tc.mode == input.ModeShell) {
			t.Fatalf("%q shell hint = %v\n%s", tc.value, hasShellHint, view)
		}
	}

	// Typing leading spaces before '!' switches the prompt, and typing a
	// second bang switches it back.
	m.SetValue("   !echo hi")
	if !strings.Contains(m.View(), "$ ") {
		t.Fatalf("leading-space shell prompt missing:\n%s", m.View())
	}
	typeText(t, m, "")
	m.SetValue("!!echo hi")
	if strings.Contains(m.View(), "$ ") {
		t.Fatalf("!! rendered as shell:\n%s", m.View())
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Mode() != input.ModePrompt {
		t.Fatalf("undo shell mode = %v", m.Mode())
	}
}

func names(entries []os.DirEntry) []string {
	out := make([]string, len(entries))
	for i, entry := range entries {
		out[i] = entry.Name()
	}
	return out
}
