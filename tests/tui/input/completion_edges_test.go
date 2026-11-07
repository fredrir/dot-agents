package input_test

// Completion edge cases: mid-token replacement, rejected non-path tokens,
// empty-match closing, matches late in huge directories, history-draft
// preservation and multibyte lines.

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/fredrir/dot-agents/internal/tui/input"
)

// moveLeft moves the cursor left n times (and lets completion refresh).
func moveLeft(t *testing.T, m *input.Model, n int) {
	t.Helper()
	for range n {
		m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
}

func moveLeftRunes(t *testing.T, m *input.Model, text string, target int) {
	t.Helper()
	moveLeft(t, m, utf8.RuneCountInString(text)-target)
}

func TestCompletionMidTokenReplacesWholeToken(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.go"), "")
	m := newModel(t)
	m.SetCwd(dir)

	const value = "run ./main.goin.go now"
	m.SetValue(value)
	moveLeftRunes(t, m, value, 10) // after "./main"
	if row, col := areaLineCol(m); row != 0 || col != 10 {
		t.Fatalf("cursor = %d,%d", row, col)
	}
	if !m.Complete() {
		t.Fatal("Complete returned false mid-token")
	}
	if m.Value() != "run ./main.go now" {
		t.Fatalf("mid-token Complete = %q", m.Value())
	}

	// Accepting a candidate from the hint list takes the same path.
	m.SetValue(value)
	moveLeftRunes(t, m, value, 10)
	if !m.AcceptCompletion(0) {
		t.Fatal("AcceptCompletion returned false mid-token")
	}
	if m.Value() != "run ./main.go now" {
		t.Fatalf("mid-token AcceptCompletion = %q", m.Value())
	}
	if m.CompletionOpen() {
		t.Fatal("file completion should close")
	}

	// A cursor inside a token that is already complete must not duplicate
	// the suffix (the historical "./main.goin.go" bug).
	m.SetValue("run ./main.goin.go now")
	moveLeftRunes(t, m, "run ./main.goin.go now", 13) // after "./main.go"
	if !m.Complete() {
		t.Fatal("Complete on a complete prefix returned false")
	}
	if m.Value() != "run ./main.go now" {
		t.Fatalf("complete prefix = %q", m.Value())
	}
}

func TestCompletionMidTokenDirectoryAndTrailingText(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "src", "app.go"), "")
	m := newModel(t)
	m.SetCwd(dir)

	const value = "see ./sr/app.go now"
	m.SetValue(value)
	moveLeftRunes(t, m, value, 8) // after "./sr"
	completions := m.Completions()
	if len(completions) != 1 || completions[0].Path != "./src/" {
		t.Fatalf("mid-token dir completions = %+v", completions)
	}
	if !m.AcceptCompletion(0) {
		t.Fatal("AcceptCompletion returned false")
	}
	// The whole non-space token is replaced: the leftover suffix is dropped
	// and the surrounding text is kept.
	if m.Value() != "see ./src/ now" {
		t.Fatalf("mid-token dir accept = %q", m.Value())
	}
	if !m.CompletionOpen() {
		t.Fatal("directory completion should stay open")
	}
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./src/app.go") {
		t.Fatalf("nested completions = %v", paths)
	}
}

func TestCompletionMidTokenAtAndHome(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.go"), "")
	m := newModel(t)
	m.SetCwd(dir)

	const atValue = "use @main.goin.go now"
	m.SetValue(atValue)
	moveLeftRunes(t, m, atValue, 9) // after "@main"
	if !m.Complete() {
		t.Fatal("Complete returned false for @ token")
	}
	if m.Value() != "use @main.go now" {
		t.Fatalf("@ mid-token = %q", m.Value())
	}

	t.Setenv("HOME", dir)
	home := newModel(t)
	home.SetCwd(t.TempDir())
	const homeValue = "use ~/main.goin.go now"
	home.SetValue(homeValue)
	moveLeftRunes(t, home, homeValue, 10) // after "~/main"
	if !home.Complete() {
		t.Fatal("Complete returned false for home token")
	}
	if home.Value() != "use ~/main.go now" {
		t.Fatalf("~ mid-token = %q", home.Value())
	}
}

func TestCompletionRejectsNonPathTokens(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "file@2x.png"), "")
	m := newModel(t)
	m.SetCwd(dir)

	for _, value := range []string{
		"https://example.com/fo",
		"see https://example.com/fo now",
		"me@host/x",
		"mail me@host.com",
		"sch://a/b",
		"file:///tmp/x",
	} {
		m.SetValue(value)
		press(m, tea.KeyRight, 0)
		if got := m.Completions(); len(got) != 0 {
			t.Fatalf("%q completions = %+v", value, got)
		}
		if m.CompletionOpen() {
			t.Fatalf("%q opened completion", value)
		}
		if m.Complete() {
			t.Fatalf("%q Complete returned true", value)
		}
		if m.Value() != value {
			t.Fatalf("%q value changed to %q", value, m.Value())
		}
	}

	// Typing a URL one key at a time never opens the state either.
	m.SetValue("")
	typeText(t, m, "https://example.com/fo")
	if m.CompletionOpen() {
		t.Fatal("typing a URL opened completion")
	}
	if got := m.Completions(); len(got) != 0 {
		t.Fatalf("typed URL completions = %+v", got)
	}

	// An '@' after a slash is part of a file name, not an address.
	m.SetValue("./file@2x")
	press(m, tea.KeyRight, 0)
	if !m.CompletionOpen() {
		t.Fatal("file@2x token should complete")
	}
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./file@2x.png") {
		t.Fatalf("file@2x completions = %v", paths)
	}

	// A plain word still does not complete; "@" and "~" alone do.
	m.SetValue("main")
	if got := m.Completions(); len(got) != 0 {
		t.Fatalf("bare word completions = %+v", got)
	}
}

func TestCompletionNoMatchClosesState(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "alpha.txt"), "")
	m := newModel(t)
	m.SetCwd(dir)

	m.SetValue("./missing")
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if m.CompletionOpen() {
		t.Fatal("completion with no candidates should be closed")
	}
	if got := m.Completions(); len(got) != 0 {
		t.Fatalf("completions = %+v", got)
	}
	if m.Complete() {
		t.Fatal("Complete with no candidates should return false")
	}
	if m.CompletionOpen() {
		t.Fatal("failed Complete reopened the state")
	}

	// Deleting back into a matching prefix reopens it.
	m.SetValue("./al")
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if !m.CompletionOpen() {
		t.Fatal("matching prefix should open completion")
	}
}

func TestCompletionFindsLateMatchesBeyondCacheCap(t *testing.T) {
	dir := t.TempDir()
	// More non-matching entries than the directory listing cache keeps, so
	// the late matches below are only reachable through the streaming tail.
	for i := 0; i < 600; i++ {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("aaa%04d.txt", i)), "")
	}
	writeFile(t, filepath.Join(dir, "zzz-late.txt"), "")
	writeFile(t, filepath.Join(dir, ".zzz-hidden"), "")

	m := newModel(t)
	m.SetCwd(dir)
	m.SetValue("./zzz")
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./zzz-late.txt") {
		t.Fatalf("late match missing: %v", paths)
	}
	for _, path := range completionPaths(m.Completions()) {
		if !strings.Contains(path, "zzz") {
			t.Fatalf("unrelated late candidate %q", path)
		}
	}

	m.SetValue("./.zzz")
	if paths := completionPaths(m.Completions()); !containsPath(paths, "./.zzz-hidden") {
		t.Fatalf("late hidden match missing: %v", paths)
	}
}

func TestCompletionKeepsHistoryDraft(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "alpha.txt"), "")
	m := newModel(t)
	m.SetCwd(dir)
	m.Remember("./al")
	typeText(t, m, "draft")

	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "./al" {
		t.Fatalf("up = %q", m.Value())
	}
	if !m.Complete() {
		t.Fatal("Complete returned false")
	}
	if m.Value() != "./alpha.txt" {
		t.Fatalf("complete recalled entry = %q", m.Value())
	}
	// Accepting a completion is an edit, not a new draft: Down must still
	// bring back the text that was in the composer before browsing history.
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.Value() != "draft" {
		t.Fatalf("draft after Complete = %q", m.Value())
	}

	// The hint-acceptance path follows the same rule.
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.Value() != "./al" {
		t.Fatalf("second up = %q", m.Value())
	}
	if !m.AcceptCompletion(0) {
		t.Fatal("AcceptCompletion returned false")
	}
	if m.Value() != "./alpha.txt" {
		t.Fatalf("accept recalled entry = %q", m.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.Value() != "draft" {
		t.Fatalf("draft after AcceptCompletion = %q", m.Value())
	}
}

func TestCompletionMultibyteLineToken(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.go"), "")
	m := newModel(t)
	m.SetCwd(dir)

	const value = "héllo 世界 ./main.goin.go next"
	m.SetValue(value)
	moveLeftRunes(t, m, value, 15) // after "./main" (rune column)
	if col := m.Column(); col != 15 {
		t.Fatalf("cursor col = %d", col)
	}
	if !m.Complete() {
		t.Fatal("Complete returned false")
	}
	if want := "héllo 世界 ./main.go next"; m.Value() != want {
		t.Fatalf("multibyte value = %q, want %q", m.Value(), want)
	}

	// Same on a line after the first, so the line start has to be located
	// past a newline and multibyte text.
	second := "héllo\n世界 ./main.goin.go tail"
	m.SetValue(second)
	moveLeftRunes(t, m, second, len([]rune("héllo\n"))+9)
	if row, col := areaLineCol(m); row != 1 || col != 9 {
		t.Fatalf("second line cursor = %d,%d", row, col)
	}
	if !m.Complete() {
		t.Fatal("Complete returned false on second line")
	}
	if want := "héllo\n世界 ./main.go tail"; m.Value() != want {
		t.Fatalf("second line value = %q, want %q", m.Value(), want)
	}
}
