package input_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fredrir/dot-agents/internal/tui/input"
	"github.com/fredrir/dot-agents/internal/tui/theme"
)

func newModel(t *testing.T) *input.Model {
	t.Helper()
	m := input.New(theme.New(true))
	m.SetWidth(60)
	return &m
}

func typeText(t *testing.T, m *input.Model, text string) {
	t.Helper()
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func press(m *input.Model, code rune, mod tea.KeyMod) {
	m.Update(tea.KeyPressMsg{Code: code, Mod: mod})
}

func paste(m *input.Model, text string) {
	m.Update(tea.PasteMsg{Content: text})
}

func lineCount(s string) int { return len(strings.Split(s, "\n")) }

func areaLineCol(m *input.Model) (int, int) { return m.Line(), m.Column() }

func TestMultilineGrowthAndEnterNeverInserts(t *testing.T) {
	m := newModel(t)
	if m.Value() != "" {
		t.Fatalf("new value = %q", m.Value())
	}
	if m.Height() < 1 {
		t.Fatalf("height = %d", m.Height())
	}
	if m.Cursor() == nil {
		t.Fatal("cursor should be visible")
	}

	typeText(t, m, "hello")
	if m.Value() != "hello" || m.Height() != 1 {
		t.Fatalf("value=%q height=%d", m.Value(), m.Height())
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	typeText(t, m, "world")
	if m.Value() != "hello\nworld" {
		t.Fatalf("shift+enter value = %q", m.Value())
	}
	if m.Height() != 2 {
		t.Fatalf("height = %d", m.Height())
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.Value() != "hello\nworld" {
		t.Fatalf("enter inserted a newline: %q", m.Value())
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
	typeText(t, m, "three")
	m.Update(tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	typeText(t, m, "four")
	if m.Value() != "hello\nworld\nthree\nfour" {
		t.Fatalf("newline keys value = %q", m.Value())
	}

	// Dynamic growth is capped at MaxHeight (10 rows).
	m.SetValue(strings.Repeat("x\n", 20) + "x")
	if m.Height() != 10 {
		t.Fatalf("max height = %d, want 10", m.Height())
	}
}

func TestPasteNormalizesAndIsSingleUndoStep(t *testing.T) {
	m := newModel(t)
	m.SetValue("ab")
	press(m, tea.KeyLeft, 0) // cursor between a and b
	if row, col := areaLineCol(m); row != 0 || col != 1 {
		row, col := areaLineCol(m)
		t.Fatalf("cursor = %d,%d", row, col)
	}

	paste(m, "X\r\nY\rZ")
	if m.Value() != "aX\nY\nZb" {
		t.Fatalf("pasted value = %q", m.Value())
	}
	if m.Height() != 3 {
		t.Fatalf("height = %d", m.Height())
	}
	if row, col := areaLineCol(m); row != 2 || col != 1 {
		t.Fatalf("cursor after paste = %d,%d", row, col)
	}

	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "ab" {
		t.Fatalf("undo paste value = %q", m.Value())
	}
	if row, col := areaLineCol(m); row != 0 || col != 1 {
		t.Fatalf("undo paste cursor = %d,%d", row, col)
	}

	// Bracketed paste markers survive in a paste message if the terminal
	// leaked them; strip them instead of inserting literal escapes.
	m.SetValue("")
	paste(m, "\x1b[200~one\ntwo\x1b[201~")
	if m.Value() != "one\ntwo" {
		t.Fatalf("bracketed paste value = %q", m.Value())
	}

	// Paste never submits: newlines simply stay in the value.
	if !strings.Contains(m.Value(), "\n") {
		t.Fatal("newline missing from paste")
	}
}

func TestLargePasteIsResponsive(t *testing.T) {
	m := newModel(t)
	content := strings.Repeat("a line of pasted text\n", 5000)
	start := time.Now()
	paste(m, content)
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("large paste took %v", elapsed)
	}
	if !strings.HasPrefix(m.Value(), "a line of pasted text\n") {
		t.Fatalf("large paste value prefix = %q", m.Value()[:min(40, len(m.Value()))])
	}
	if m.Height() != 10 {
		t.Fatalf("large paste height = %d", m.Height())
	}
}

func TestUndoRedoAndCursorRestore(t *testing.T) {
	m := newModel(t)
	typeText(t, m, "abc")
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "" {
		t.Fatalf("undo typing value = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl | tea.ModShift})
	if m.Value() != "abc" {
		t.Fatalf("redo typing value = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if m.Value() != "abc" {
		t.Fatalf("ctrl+y redo value = %q", m.Value())
	}
	if !m.CanUndo() || m.CanRedo() {
		t.Fatalf("undo/redo state = %v/%v", m.CanUndo(), m.CanRedo())
	}

	m.SetValue("abc\ndef")
	m.Update(tea.KeyPressMsg{Code: '!', Text: "!"})
	if row, col := areaLineCol(m); row != 1 || col != 4 {
		t.Fatalf("cursor before undo = %d,%d", row, col)
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "abc\ndef" {
		t.Fatalf("undo edit value = %q", m.Value())
	}
	if row, col := areaLineCol(m); row != 1 || col != 3 {
		t.Fatalf("undo cursor = %d,%d", row, col)
	}

	// Newline is one step; typing after it is another.
	m.SetValue("ab")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	typeText(t, m, "c")
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "ab\n" {
		t.Fatalf("undo typing after newline = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "ab" {
		t.Fatalf("undo newline = %q", m.Value())
	}
	if row, col := areaLineCol(m); row != 0 || col != 2 {
		t.Fatalf("undo newline cursor = %d,%d", row, col)
	}

	// Programmatic SetValue is not undoable.
	m.SetValue("replacement")
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "replacement" {
		t.Fatalf("SetValue should reset undo, got %q", m.Value())
	}
}

func TestHistoryNavigationSearchAndRecall(t *testing.T) {
	m := newModel(t)
	m.Remember("one")
	m.Remember("two")
	typeText(t, m, "draft")
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "two" {
		t.Fatalf("first up = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "one" {
		t.Fatalf("second up = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.Value() != "two" {
		t.Fatalf("first down = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.Value() != "draft" {
		t.Fatalf("draft restore = %q", m.Value())
	}

	// Up at the last line of a multiline buffer walks lines first.
	typeText(t, m, "!")
	m.SetValue("first\nsecond")
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "first\nsecond" {
		t.Fatalf("up should move inside buffer, got %q", m.Value())
	}
	if row, _ := areaLineCol(m); row != 0 {
		t.Fatalf("cursor row = %d", row)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "two" {
		t.Fatalf("up at first line should recall history, got %q", m.Value())
	}

	// History recalls are undoable.
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "first\nsecond" {
		t.Fatalf("undo history recall = %q", m.Value())
	}

	m.SetHistory([]string{"alpha", "beta", "alphabet"})
	if got := m.History(); len(got) != 3 || got[0] != "alpha" {
		t.Fatalf("history = %v", got)
	}
	if got := m.SearchHistory("alp"); len(got) != 2 || got[0] != "alphabet" || got[1] != "alpha" {
		t.Fatalf("search history = %v", got)
	}
	if got := m.HistoryMatches("alp"); len(got) != 2 || got[0] != 2 || got[1] != 0 {
		t.Fatalf("history matches = %v", got)
	}
	if !m.RecallHistory(1) || m.Value() != "beta" {
		t.Fatalf("recall history value = %q", m.Value())
	}
	if m.RecallHistory(99) {
		t.Fatal("out-of-range recall should fail")
	}
}

func TestDraftPersistencePerKey(t *testing.T) {
	dir := t.TempDir()
	m := newModel(t)
	m.SetDraftDir(dir)
	m.SetValue("hello\nworld")
	m.SetDraftKey("alice")
	if err := m.SaveDraft("alice"); err != nil {
		t.Fatalf("save draft: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("draft files = %v, %v", entries, err)
	}
	path := filepath.Join(dir, entries[0].Name())
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("draft file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("draft mode = %o", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("draft json: %v", err)
	}
	if stored["value"] != "hello\nworld" {
		t.Fatalf("stored value = %v", stored["value"])
	}

	m.Reset()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("Reset removed the draft file: %v", err)
	}
	if m.Value() != "" {
		t.Fatalf("Reset value = %q", m.Value())
	}
	if err := m.LoadDraft("alice"); err != nil {
		t.Fatalf("load draft: %v", err)
	}
	if m.Value() != "hello\nworld" {
		t.Fatalf("loaded value = %q", m.Value())
	}
	if row, col := areaLineCol(m); row != 1 || col != 5 {
		t.Fatalf("loaded cursor = %d,%d", row, col)
	}

	m.SetValue("bob text")
	if err := m.SaveDraft("bob"); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("bob draft files = %v, %v", entries, err)
	}
	m.Reset()
	if err := m.LoadDraft("bob"); err != nil || m.Value() != "bob text" {
		t.Fatalf("bob load value=%q err=%v", m.Value(), err)
	}
	if err := m.LoadDraft("alice"); err != nil || m.Value() != "hello\nworld" {
		t.Fatalf("alice load value=%q err=%v", m.Value(), err)
	}
	if m.DraftKey() != "alice" {
		t.Fatalf("draft key = %q", m.DraftKey())
	}

	if err := m.ClearDraft("alice"); err != nil {
		t.Fatalf("clear draft: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("files after clearing alice = %v, %v", entries, err)
	}
	m.Reset()
	if err := m.LoadDraft("alice"); err != nil {
		t.Fatalf("load cleared draft: %v", err)
	}
	if m.Value() != "" {
		t.Fatalf("cleared draft restored %q", m.Value())
	}
	if err := m.LoadDraft("bob"); err != nil || m.Value() != "bob text" {
		t.Fatalf("bob after clearing alice value=%q err=%v", m.Value(), err)
	}
	before := m.Value()
	if err := m.LoadDraft("missing"); err != nil {
		t.Fatalf("missing draft error = %v", err)
	}
	if m.Value() != before {
		t.Fatalf("missing draft changed value: %q", m.Value())
	}

	disabled := newModel(t)
	if err := disabled.SaveDraft("x"); err == nil {
		t.Fatal("SaveDraft without dir should fail")
	}
}

func TestEditorResolutionTempFileAndApply(t *testing.T) {
	// A temp PATH keeps the test independent of which editors the host has:
	// missing editors are a hard error (see TestEditorMissing), so the fallback
	// and SetEditor paths need real executables to resolve.
	bin := t.TempDir()
	for _, name := range []string{"hx", "nano"} {
		script := filepath.Join(bin, name)
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := newModel(t)
	t.Setenv("VISUAL", "vi")
	t.Setenv("EDITOR", "ed")
	if editor, err := m.Editor(); err != nil || editor != "vi" {
		t.Fatalf("Editor = %q, %v", editor, err)
	}
	t.Setenv("VISUAL", "")
	if editor, _ := m.Editor(); editor != "ed" {
		t.Fatalf("EDITOR fallback = %q", editor)
	}
	t.Setenv("EDITOR", "")
	if editor, err := m.Editor(); err != nil || editor != "nano" {
		t.Fatalf("nano fallback = %q, %v", editor, err)
	}
	m.SetEditor("hx")
	if editor, _ := m.Editor(); editor != "hx" {
		t.Fatalf("SetEditor = %q", editor)
	}

	m.SetValue("original text")
	argv, path, err := m.EditorCommand()
	if err != nil {
		t.Fatalf("EditorCommand: %v", err)
	}
	if len(argv) != 1 || argv[0] != filepath.Join(bin, "hx") {
		t.Fatalf("editor argv = %q", argv)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("temp file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("temp mode = %o", info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "original text" {
		t.Fatalf("temp contents = %q, %v", raw, err)
	}

	m.ApplyEditor("edited\r\ntext")
	if m.Value() != "edited\ntext" {
		t.Fatalf("ApplyEditor value = %q", m.Value())
	}
	if row, col := areaLineCol(m); row != 1 || col != 4 {
		t.Fatalf("editor cursor = %d,%d", row, col)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("temp file not removed: %v", err)
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "original text" {
		t.Fatalf("undo editor value = %q", m.Value())
	}
}

func TestPathCompletion(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Makefile", "main.go", "alpha.txt", "alpine.txt", ".env"} {
		writeFile(t, filepath.Join(dir, name), name)
	}
	for _, name := range []string{"app.go", "util.go"} {
		writeFile(t, filepath.Join(dir, "src", name), name)
	}
	for _, name := range []string{"one.js", "two.js"} {
		writeFile(t, filepath.Join(dir, "node_modules", name), name)
	}
	writeFile(t, filepath.Join(dir, ".git", "config"), "config")

	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./")
	press(m, tea.KeyRight, 0) // refresh state without changing text
	if !m.CompletionOpen() {
		t.Fatal("completion should open for ./")
	}
	completions := m.Completions()
	if len(completions) == 0 {
		t.Fatal("no completions for ./")
	}
	paths := completionPaths(completions)
	for _, path := range paths {
		if path == "./.env" || path == "./.git/" || path == "./node_modules/" {
			t.Fatalf("unexpected hidden/ignored completion %q", path)
		}
	}
	if !containsPath(paths, "./src/") || !containsPath(paths, "./main.go") {
		t.Fatalf("completions = %v", paths)
	}
	for _, completion := range completions {
		if completion.IsDir && !strings.HasSuffix(completion.Path, "/") {
			t.Fatalf("dir completion missing slash: %+v", completion)
		}
	}

	// Common prefix, then cycling.
	m.SetValue("./al")
	press(m, tea.KeyRight, 0)
	if !m.CompletionOpen() {
		t.Fatal("completion should open for ./al")
	}
	if !m.Complete() {
		t.Fatal("Complete returned false")
	}
	if m.Value() != "./alp" {
		t.Fatalf("common prefix value = %q", m.Value())
	}
	if !m.Complete() {
		t.Fatal("cycle Complete returned false")
	}
	if m.Value() != "./alpha.txt" {
		t.Fatalf("first cycle value = %q", m.Value())
	}
	if !m.Complete() {
		t.Fatal("second cycle Complete returned false")
	}
	if m.Value() != "./alpine.txt" {
		t.Fatalf("second cycle value = %q", m.Value())
	}

	// Directory accept keeps completion open at the next level.
	m.SetValue("./sr")
	press(m, tea.KeyRight, 0)
	completions = m.Completions()
	if len(completions) != 1 || !completions[0].IsDir || completions[0].Path != "./src/" {
		t.Fatalf("src completions = %+v", completions)
	}
	if !m.AcceptCompletion(0) || m.Value() != "./src/" {
		t.Fatalf("accept dir value = %q", m.Value())
	}
	if !m.CompletionOpen() {
		t.Fatal("directory completion should stay open")
	}
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./src/app.go") {
		t.Fatalf("nested completions = %v", paths)
	}
	if !m.AcceptCompletion(0) {
		t.Fatal("accept nested file returned false")
	}
	if m.Value() != "./src/app.go" {
		t.Fatalf("nested file value = %q", m.Value())
	}
	if m.CompletionOpen() {
		t.Fatal("file completion should close")
	}

	// Hidden files only for a dot prefix.
	m.SetValue("./.")
	press(m, tea.KeyRight, 0)
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./.env") {
		t.Fatalf("hidden completions = %v", paths)
	}

	// '@' prefixed paths preserve the prefix.
	m.SetValue("@ma")
	press(m, tea.KeyRight, 0)
	completions = m.Completions()
	if len(completions) != 1 || completions[0].Path != "@main.go" {
		t.Fatalf("@ completions = %+v", completions)
	}
	if !m.AcceptCompletion(0) || m.Value() != "@main.go" {
		t.Fatalf("@ accept value = %q", m.Value())
	}

	// Home expansion.
	t.Setenv("HOME", dir)
	m.SetValue("~/ma")
	press(m, tea.KeyRight, 0)
	if paths := completionPaths(m.Completions()); !containsPath(paths, "~/main.go") {
		t.Fatalf("home completions = %v", paths)
	}

	// Space closes; escape closes; plain words do not open.
	m.SetValue("./al")
	press(m, tea.KeyRight, 0)
	if !m.CompletionOpen() {
		t.Fatal("completion should be open")
	}
	m.Update(tea.KeyPressMsg{Code: ' ', Text: " "})
	if m.CompletionOpen() {
		t.Fatal("space should close completion")
	}
	m.SetValue("./al")
	press(m, tea.KeyRight, 0)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.CompletionOpen() {
		t.Fatal("escape should close completion")
	}
	m.SetValue("main")
	press(m, tea.KeyRight, 0)
	if m.CompletionOpen() || len(m.Completions()) != 0 {
		t.Fatal("plain word should not complete")
	}

	// At most eight candidates.
	m.SetCwd(dir) // force a fresh listing after creating more files
	for i := 0; i < 12; i++ {
		writeFile(t, filepath.Join(dir, "f"+strings.Repeat("x", i)+".txt"), "x")
	}
	m.SetValue("./f")
	press(m, tea.KeyRight, 0)
	if got := len(m.Completions()); got != 8 {
		t.Fatalf("completion limit = %d", got)
	}
}

func TestCompletionRefreshesOnSetCwd(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "alpha.txt"), "a")
	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./")
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./alpha.txt") {
		t.Fatalf("initial completions = %v", paths)
	}

	// A listing is served from cache until the TTL expires or the callers
	// forces a refresh by setting the cwd again.
	writeFile(t, filepath.Join(dir, "beta.txt"), "b")
	m.SetValue("./")
	if paths := completionPaths(m.Completions()); containsPath(paths, "./beta.txt") {
		t.Fatalf("new file visible before refresh: %v", paths)
	}

	m.SetCwd(dir)
	m.SetValue("./")
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./beta.txt") {
		t.Fatalf("new file missing after refresh: %v", paths)
	}
}

func TestCompletionListingRefreshesAfterTTL(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the completion cache TTL")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "alpha.txt"), "a")
	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./")
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./alpha.txt") {
		t.Fatalf("initial completions = %v", paths)
	}

	writeFile(t, filepath.Join(dir, "beta.txt"), "b")
	m.SetValue("./")
	if paths := completionPaths(m.Completions()); containsPath(paths, "./beta.txt") {
		t.Fatalf("new file visible before the TTL: %v", paths)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		m.SetValue("./")
		if paths := completionPaths(m.Completions()); containsPath(paths, "./beta.txt") {
			return
		}
	}
	t.Fatal("new file not visible after the completion cache TTL")
}

func TestCompletionCwdChange(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	writeFile(t, filepath.Join(first, "alpha.txt"), "a")
	writeFile(t, filepath.Join(second, "beta.txt"), "b")
	m := newModel(t)
	m.SetCwd(first)
	m.SetValue("./")
	press(m, tea.KeyRight, 0)
	paths := completionPaths(m.Completions())
	if !containsPath(paths, "./alpha.txt") || containsPath(paths, "./beta.txt") {
		t.Fatalf("first dir completions = %v", paths)
	}

	m.SetCwd(second)
	m.SetValue("./")
	press(m, tea.KeyRight, 0)
	paths = completionPaths(m.Completions())
	if !containsPath(paths, "./beta.txt") || containsPath(paths, "./alpha.txt") {
		t.Fatalf("second dir completions = %v", paths)
	}
}

func TestCompletionSymlinks(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "target", "nested.txt"), "n")
	writeFile(t, filepath.Join(dir, "real.txt"), "r")
	if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "linked")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "real.txt"), filepath.Join(dir, "filelink")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./li")
	press(m, tea.KeyRight, 0)
	completions := m.Completions()
	if len(completions) != 1 || completions[0].Path != "./linked/" || !completions[0].IsDir {
		t.Fatalf("symlink dir completions = %+v", completions)
	}

	m.SetValue("./filel")
	press(m, tea.KeyRight, 0)
	completions = m.Completions()
	if len(completions) != 1 || completions[0].Path != "./filelink" || completions[0].IsDir {
		t.Fatalf("symlink file completions = %+v", completions)
	}

	// The cached listing still reports the resolved kinds.
	m.SetValue("./li")
	press(m, tea.KeyRight, 0)
	if got := m.Completions(); len(got) != 1 || !got[0].IsDir || got[0].Path != "./linked/" {
		t.Fatalf("cached symlink completions = %+v", got)
	}
}

func TestCompletionPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	writeFile(t, filepath.Join(locked, "secret.txt"), "s")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./locked/")
	press(m, tea.KeyRight, 0)
	if got := m.Completions(); len(got) != 0 {
		t.Fatalf("unreadable dir completions = %+v", got)
	}
	// An unreadable or empty directory has no candidates, so there is no
	// completion state to show or to consume esc.
	if m.CompletionOpen() {
		t.Fatal("unreadable dir should not open completion")
	}
	for i := 0; i < 3; i++ {
		m.SetValue("./locked/")
		if got := m.Completions(); len(got) != 0 {
			t.Fatalf("cached failure completions = %+v", got)
		}
		if m.CompletionOpen() {
			t.Fatal("cached failure opened completion")
		}
	}

	if err := os.Chmod(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	m.SetCwd(dir) // explicit refresh
	m.SetValue("./locked/")
	press(m, tea.KeyRight, 0)
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./locked/secret.txt") {
		t.Fatalf("restored completions = %v", paths)
	}
}

func TestCompletionWarmAllocationsBounded(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 200; i++ {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("file%03d.txt", i)), "x")
	}
	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./file")
	if len(m.Completions()) == 0 {
		t.Fatal("no completions")
	}
	warm := testing.AllocsPerRun(100, func() { m.Completions() })
	if warm > 8 {
		t.Fatalf("warm Completions allocates %.1f objects, want <= 8", warm)
	}
	cold := testing.AllocsPerRun(20, func() {
		m.SetCwd(dir)
		m.Completions()
	})
	if cold < 10*warm {
		t.Fatalf("cold completions allocate %.1f objects, warm %.1f: cache does not avoid work", cold, warm)
	}
}

func TestAttachmentsChipsAndHeight(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(image, append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...), 0o600); err != nil {
		t.Fatal(err)
	}
	text := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(text, []byte("hello world\nsecond line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := newModel(t)
	baseHeight := m.Height()
	baseCursorY := m.Cursor().Y
	if err := m.AddAttachment(image); err != nil {
		t.Fatalf("add image: %v", err)
	}
	attachments := m.Attachments()
	if len(attachments) != 1 {
		t.Fatalf("attachments = %+v", attachments)
	}
	if attachments[0].Name != "pic.png" || attachments[0].MIME != "image/png" || attachments[0].Size == 0 {
		t.Fatalf("image attachment = %+v", attachments[0])
	}
	if !strings.Contains(m.View(), "[image]") || !strings.Contains(m.View(), "pic.png") {
		t.Fatalf("image chip missing from view:\n%s", m.View())
	}
	if m.Height() != baseHeight+1 {
		t.Fatalf("height with image chip = %d, base %d", m.Height(), baseHeight)
	}
	if m.Cursor().Y != baseCursorY+1 {
		t.Fatalf("cursor Y = %d, want %d", m.Cursor().Y, baseCursorY+1)
	}

	if err := m.AddAttachment(text); err != nil {
		t.Fatalf("add text: %v", err)
	}
	attachments = m.Attachments()
	if len(attachments) != 2 || attachments[1].MIME != "text/plain" {
		t.Fatalf("text attachment = %+v", attachments)
	}
	if !strings.Contains(attachments[1].Preview, "hello world") {
		t.Fatalf("preview = %q", attachments[1].Preview)
	}
	if !strings.Contains(m.View(), "[file]") || !strings.Contains(m.View(), "notes.txt") {
		t.Fatalf("text chip missing from view:\n%s", m.View())
	}
	if m.Height() < baseHeight+1 {
		t.Fatalf("height with chips = %d", m.Height())
	}
	if lineCount(m.View()) != m.Height() {
		t.Fatalf("view lines = %d, height = %d", lineCount(m.View()), m.Height())
	}

	// Duplicate paths are ignored.
	if err := m.AddAttachment(text); err != nil {
		t.Fatalf("duplicate add: %v", err)
	}
	if len(m.Attachments()) != 2 {
		t.Fatalf("duplicate attachment added: %+v", m.Attachments())
	}

	m.RemoveAttachment(0)
	if attachments := m.Attachments(); len(attachments) != 1 || attachments[0].Name != "notes.txt" {
		t.Fatalf("after remove = %+v", attachments)
	}
	m.RemoveAttachment(99)
	m.ClearAttachments()
	if len(m.Attachments()) != 0 || m.Height() != baseHeight {
		t.Fatalf("clear attachments height = %d", m.Height())
	}

	// Only a bounded prefix is read for huge previews.
	huge := filepath.Join(dir, "huge.txt")
	if err := os.WriteFile(huge, []byte(strings.Repeat("abcdef", 1<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := m.AddAttachment(huge); err != nil {
		t.Fatalf("add huge: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("huge attachment took %v", elapsed)
	}
	if preview := m.Attachments()[0].Preview; len([]rune(preview)) > 81 {
		t.Fatalf("huge preview length = %d", len([]rune(preview)))
	}

	if err := m.AddAttachment(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing attachment should fail")
	}
	if err := m.AddAttachment(dir); err == nil {
		t.Fatal("directory attachment should fail")
	}

	m.SetValue("text")
	if err := m.AddAttachment(text); err != nil {
		t.Fatal(err)
	}
	m.Reset()
	if len(m.Attachments()) != 0 {
		t.Fatal("Reset should clear attachments")
	}
}

func TestShellModeAndPrompt(t *testing.T) {
	m := newModel(t)
	m.SetValue("!ls -la")
	if m.Mode() != input.ModeShell {
		t.Fatalf("mode = %v", m.Mode())
	}
	if got := m.ShellCommand(); got != "ls -la" {
		t.Fatalf("shell command = %q", got)
	}
	view := m.View()
	if !strings.Contains(view, "$ ") {
		t.Fatalf("shell prompt missing:\n%s", view)
	}
	if !strings.Contains(view, "shell") {
		t.Fatalf("shell hint missing:\n%s", view)
	}
	if m.Height() != 2 {
		t.Fatalf("shell height = %d, want hint+textarea", m.Height())
	}

	m.SetValue("hello")
	if m.Mode() != input.ModePrompt || m.ShellCommand() != "" {
		t.Fatalf("prompt mode = %v, command = %q", m.Mode(), m.ShellCommand())
	}
	if strings.Contains(m.View(), "! shell") {
		t.Fatal("shell hint rendered in prompt mode")
	}

	// ctrl+a is line-start, not attach.
	m.SetValue("abc")
	press(m, 'a', tea.ModCtrl)
	if _, col := areaLineCol(m); col != 0 {
		t.Fatalf("ctrl+a cursor col = %d", col)
	}
	typeText(t, m, "X")
	if m.Value() != "Xabc" {
		t.Fatalf("ctrl+a home value = %q", m.Value())
	}
}

func TestQueuedMessageEditing(t *testing.T) {
	m := newModel(t)
	m.SetValue("composer draft")
	baseHeight := m.Height()
	m.StartEdit("queued message")
	if !m.Editing() {
		t.Fatal("should be editing")
	}
	if m.Value() != "queued message" {
		t.Fatalf("editing value = %q", m.Value())
	}
	if m.Height() != baseHeight+1 {
		t.Fatalf("editing header height = %d", m.Height())
	}
	if !strings.Contains(m.View(), "editing") {
		t.Fatalf("editing header missing:\n%s", m.View())
	}
	typeText(t, m, "!")
	edited := m.FinishEdit()
	if edited != "queued message!" {
		t.Fatalf("FinishEdit = %q", edited)
	}
	if m.Editing() {
		t.Fatal("editing should be finished")
	}
	if m.Value() != "composer draft" {
		t.Fatalf("composer after finish = %q", m.Value())
	}
	if m.Height() != baseHeight {
		t.Fatalf("height after finish = %d", m.Height())
	}
	if got := m.FinishEdit(); got != "composer draft" {
		t.Fatalf("FinishEdit without editing = %q", got)
	}
}

func TestNarrowWidthsDoNotPanicOrOverflow(t *testing.T) {
	dir := t.TempDir()
	text := filepath.Join(dir, "a-very-long-attachment-name-for-chips.txt")
	writeFile(t, text, "preview")

	for _, width := range []int{0, 1, 3, 5, 10} {
		m := newModel(t)
		m.SetWidth(width)
		if err := m.AddAttachment(text); err != nil {
			t.Fatal(err)
		}
		m.SetValue("!a long shell command that wraps over several lines\nwith a second line")
		view := m.View()
		if view == "" {
			t.Fatalf("width %d: empty view", width)
		}
		if got := lineCount(view); got != m.Height() {
			t.Fatalf("width %d: view lines=%d height=%d", width, got, m.Height())
		}
		if got := m.Height(); got < 1 {
			t.Fatalf("width %d: height=%d", width, got)
		}
		for _, line := range strings.Split(view, "\n") {
			if w := lipgloss.Width(line); w > max(width, 3) {
				t.Fatalf("width %d: line width %d: %q", width, w, line)
			}
		}
		if m.Cursor() == nil {
			t.Fatalf("width %d: nil cursor", width)
		}
	}
}

func TestNarrowTerminalHeaderAlignment(t *testing.T) {
	m := newModel(t)
	m.SetWidth(12)
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	writeFile(t, file, "x")
	if err := m.AddAttachment(file); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(m.View(), "\n")
	if len(lines) < 2 {
		t.Fatalf("short view: %q", m.View())
	}
	// Header line and textarea prompt line both fit the configured width.
	for i, line := range lines {
		if w := lipgloss.Width(line); w > 12 {
			t.Fatalf("line %d width %d: %q", i, w, line)
		}
	}
}

func TestLegacyAPIStaysUsable(t *testing.T) {
	m := input.New(theme.New(false))
	m.SetTheme(theme.New(true))
	m.SetWidth(40)
	if m.Height() < 1 {
		t.Fatal("height")
	}
	m.SetValue("value")
	if m.Value() != "value" {
		t.Fatal("value")
	}
	m.Remember("value")
	m.Reset()
	if m.Value() != "" {
		t.Fatal("reset")
	}
	cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	_ = cmd
	if m.Value() != "x" {
		t.Fatal("update")
	}
	if m.View() == "" || m.Cursor() == nil {
		t.Fatal("view/cursor")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func completionPaths(items []input.Completion) []string {
	paths := make([]string, len(items))
	for i, item := range items {
		paths[i] = item.Path
	}
	return paths
}

func containsPath(paths []string, want string) bool {
	for _, path := range paths {
		if path == want {
			return true
		}
	}
	return false
}

func TestHeaderRowsWrapAndStack(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first-attachment-with-a-long-name.txt")
	second := filepath.Join(dir, "second-attachment-with-a-long-name.txt")
	writeFile(t, first, "one")
	writeFile(t, second, "two")

	m := newModel(t)
	m.SetWidth(18)
	if err := m.AddAttachment(first); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAttachment(second); err != nil {
		t.Fatal(err)
	}
	if m.Height() < 3 {
		t.Fatalf("two narrow chips should wrap, height=%d\n%s", m.Height(), m.View())
	}
	chipsOnly := m.Height()

	m.StartEdit("queued")
	m.SetValue("!echo hi")
	// Editing row + shell hint + wrapped chips + textarea.
	if m.Height() <= chipsOnly {
		t.Fatalf("stacked headers height=%d chips=%d", m.Height(), chipsOnly)
	}
	if got := lineCount(m.View()); got != m.Height() {
		t.Fatalf("view lines=%d height=%d\n%s", got, m.Height(), m.View())
	}
	if m.Cursor().Y < 3 {
		t.Fatalf("cursor Y=%d, expected stacked header offset", m.Cursor().Y)
	}
	for _, line := range strings.Split(m.View(), "\n") {
		if w := lipgloss.Width(line); w > 18 {
			t.Fatalf("line width %d: %q", w, line)
		}
	}
}

func TestCompleteSingleFileCloses(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "solo.txt"), "x")
	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./sol")
	press(m, tea.KeyRight, 0)
	if !m.Complete() {
		t.Fatal("Complete returned false")
	}
	if m.Value() != "./solo.txt" {
		t.Fatalf("value = %q", m.Value())
	}
	if m.CompletionOpen() {
		t.Fatal("single file completion should close")
	}
}

func TestCompletionClosesOnNewline(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "alpha.txt"), "x")
	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./al")
	press(m, tea.KeyRight, 0)
	if !m.CompletionOpen() {
		t.Fatal("completion should be open")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	if m.CompletionOpen() {
		t.Fatal("newline should close completion")
	}
}

func TestDraftCurrentKeyAndUnsafeNames(t *testing.T) {
	dir := t.TempDir()
	m := newModel(t)
	m.SetDraftDir(dir)
	m.SetValue("slash key")
	m.SetDraftKey("agent/one")
	if err := m.SaveDraft(""); err != nil {
		t.Fatal(err)
	}
	m.Reset()
	if err := m.LoadDraft(""); err != nil {
		t.Fatal(err)
	}
	if m.Value() != "slash key" {
		t.Fatalf("current-key draft value = %q", m.Value())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("draft dir entries = %v, %v", entries, err)
	}
	if strings.Contains(entries[0].Name(), "/") {
		t.Fatalf("unsafe draft file name = %q", entries[0].Name())
	}
}

func TestControlChordsWithTextStillWork(t *testing.T) {
	m := newModel(t)
	typeText(t, m, "ab")
	m.Update(tea.KeyPressMsg{Code: 'z', Text: "z", Mod: tea.ModCtrl})
	if m.Value() != "" {
		t.Fatalf("ctrl+z with text value = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Text: "Z", Mod: tea.ModCtrl | tea.ModShift})
	if m.Value() != "ab" {
		t.Fatalf("ctrl+shift+z with text value = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: 'm', Text: "m", Mod: tea.ModCtrl})
	if m.Value() != "ab" {
		t.Fatalf("ctrl+m inserted a newline: %q", m.Value())
	}
}

func TestUndoRestoresShellModePrompt(t *testing.T) {
	m := newModel(t)
	typeText(t, m, "!")
	if m.Mode() != input.ModeShell {
		t.Fatalf("mode = %v", m.Mode())
	}
	if !strings.Contains(m.View(), "$ ") {
		t.Fatal("shell prompt missing")
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if m.Value() != "" || m.Mode() != input.ModePrompt {
		t.Fatalf("undo shell value=%q mode=%v", m.Value(), m.Mode())
	}
	if strings.Contains(m.View(), "$ ") {
		t.Fatal("shell prompt remained after undo")
	}
}

func TestSetValueNormalizesLineEndings(t *testing.T) {
	m := newModel(t)
	m.SetValue("one\r\ntwo\rthree")
	if m.Value() != "one\ntwo\nthree" {
		t.Fatalf("SetValue line endings = %q", m.Value())
	}
}
