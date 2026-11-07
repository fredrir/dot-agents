package tools_test

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

func grepModes(t *testing.T) map[string]func(*testing.T) {
	t.Helper()
	modes := map[string]func(*testing.T){
		"go": func(t *testing.T) { t.Setenv("PATH", t.TempDir()) },
	}
	if _, err := exec.LookPath("rg"); err == nil {
		modes["rg"] = func(*testing.T) {}
	}
	return modes
}

func grepTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files(t, dir, map[string]string{
		"a.go":          "package a\nfunc Hello() {}\n",
		"notes.txt":     "Hello there\nbye\n",
		"sub/b.go":      "func hello() {}\n",
		".gitignore":    "ignored/\n",
		"ignored/c.go":  "func Hello() {}\n",
		"blob.bin":      "Hello\x00binary",
		".git/HEAD":     "Hello\n",
		".config/x.yml": "greeting: Hello\n",
	})
	return dir
}

func TestGrep(t *testing.T) {
	for name, setup := range grepModes(t) {
		t.Run(name, func(t *testing.T) {
			setup(t)
			ws := tools.Workspace{Cwd: grepTree(t)}
			grep := func(args map[string]any) tools.Result {
				t.Helper()
				result := run(t, ws, "grep", args)
				require.False(t, result.IsError, result.Text)
				return result
			}

			result := grep(map[string]any{"pattern": "Hello"})
			require.Equal(t, ".config/x.yml:1:greeting: Hello\na.go:2:func Hello() {}\nnotes.txt:1:Hello there", result.Text)
			require.Equal(t, "3 matches", result.Summary)

			result = grep(map[string]any{"pattern": "hello", "ignore_case": true, "glob": "*.go"})
			require.Equal(t, "a.go:2:func Hello() {}\nsub/b.go:1:func hello() {}", result.Text)

			result = grep(map[string]any{"pattern": "func \\w+", "path": "sub"})
			require.Equal(t, tools.Result{Text: "b.go:1:func hello() {}", Summary: "1 match"}, result)

			result = grep(map[string]any{"pattern": "bye", "path": "notes.txt"})
			require.Equal(t, "notes.txt:2:bye", result.Text)

			result = grep(map[string]any{"pattern": "absent"})
			require.Equal(t, tools.Result{Text: "no matches", Summary: "0 matches"}, result)
		})
	}
}

func TestGrepCapsMatches(t *testing.T) {
	for name, setup := range grepModes(t) {
		t.Run(name, func(t *testing.T) {
			setup(t)
			dir := t.TempDir()
			var content strings.Builder
			for i := range 300 {
				fmt.Fprintf(&content, "match %d\n", i)
			}
			files(t, dir, map[string]string{"big.txt": content.String()})
			result := run(t, tools.Workspace{Cwd: dir}, "grep", map[string]any{"pattern": "match"})
			require.False(t, result.IsError)
			require.Equal(t, "200+ matches", result.Summary)
			lines := strings.Split(result.Text, "\n")
			require.Len(t, lines, 202)
			require.Equal(t, "big.txt:200:match 199", lines[199])
			require.Equal(t, "[truncated at 200 matches]", lines[201])
		})
	}
}

// TestGrepTruncatesLongMatchLines keeps a hit a pointer: one absurd line must
// not spend hundreds of tokens on its tail.
func TestGrepTruncatesLongMatchLines(t *testing.T) {
	for name, setup := range grepModes(t) {
		t.Run(name, func(t *testing.T) {
			setup(t)
			dir := t.TempDir()
			files(t, dir, map[string]string{"long.txt": "needle " + strings.Repeat("x", 1000) + "\n"})
			result := run(t, tools.Workspace{Cwd: dir}, "grep", map[string]any{"pattern": "needle"})
			require.False(t, result.IsError, result.Text)
			require.True(t, strings.HasPrefix(result.Text, "long.txt:1:needle "))
			require.True(t, strings.HasSuffix(result.Text, "..."), result.Text[max(0, len(result.Text)-20):])
			require.LessOrEqual(t, len([]rune(result.Text)), 403, "400 runes plus the ellipsis")
			require.NotContains(t, result.Text, strings.Repeat("x", 500))
		})
	}
}

// TestGrepSpillsLargeResult routes grep through the workspace output cap, so a
// broad match writes the full result to the spill file.
func TestGrepSpillsLargeResult(t *testing.T) {
	for name, setup := range grepModes(t) {
		t.Run(name, func(t *testing.T) {
			setup(t)
			dir := t.TempDir()
			spillDir := t.TempDir()
			var content strings.Builder
			for i := range 200 {
				fmt.Fprintf(&content, "needle %03d %s\n", i, strings.Repeat("y", 250))
			}
			files(t, dir, map[string]string{"many.txt": content.String()})

			result := run(t, tools.Workspace{Cwd: dir, Spill: spillDir}, "grep", map[string]any{"pattern": "needle"})
			require.False(t, result.IsError, result.Text)
			require.Equal(t, "200 matches", result.Summary)
			require.Contains(t, result.Text, "[truncated:")
			require.Contains(t, result.Text, "full output:")
			entries, err := os.ReadDir(spillDir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
		})
	}
}

func TestGrepFailures(t *testing.T) {
	for name, setup := range grepModes(t) {
		t.Run(name, func(t *testing.T) {
			setup(t)
			ws := tools.Workspace{Cwd: grepTree(t)}
			require.True(t, run(t, ws, "grep", map[string]any{"pattern": "("}).IsError)
			require.Equal(t, tools.Result{Text: "path not found: nope", IsError: true},
				run(t, ws, "grep", map[string]any{"pattern": "x", "path": "nope"}))
			require.Equal(t, tools.Result{Text: "pattern required", IsError: true},
				run(t, ws, "grep", map[string]any{"pattern": ""}))
			require.Equal(t, tools.Result{Text: "invalid glob: [", IsError: true},
				run(t, ws, "grep", map[string]any{"pattern": "x", "glob": "["}))
		})
	}
}
