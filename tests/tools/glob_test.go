package tools_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

func globTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files(t, dir, map[string]string{
		"a.go":              "",
		"notes.txt":         "",
		"sub/b.go":          "",
		"sub/deep/c.go":     "",
		".gitignore":        "ignored/\n*.log\n",
		"ignored/d.go":      "",
		"sub/x.log":         "",
		".github/ci.yml":    "",
		".git/config":       "",
		"sub/.gitignore":    "deep/c.go\n",
		"other/deep/c.go":   "",
		"other/deep/e.json": "",
	})
	return dir
}

func TestGlobRespectsGitignore(t *testing.T) {
	ws := tools.Workspace{Cwd: globTree(t)}
	cases := map[string]string{
		"**/*.go":        "a.go\nother/deep/c.go\nsub/b.go",
		"*.go":           "a.go",
		"**/*.{yml,log}": ".github/ci.yml",
		"**/config":      "no matches",
		"other/**":       "other/deep/c.go\nother/deep/e.json",
	}
	for pattern, want := range cases {
		result := run(t, ws, "glob", map[string]any{"pattern": pattern})
		require.False(t, result.IsError, pattern)
		require.Equal(t, want, result.Text, pattern)
	}
	require.Equal(t, "3 files", run(t, ws, "glob", map[string]any{"pattern": "**/*.go"}).Summary)
	require.Equal(t, "0 files", run(t, ws, "glob", map[string]any{"pattern": "*.rs"}).Summary)
}

func TestGlobWithinPath(t *testing.T) {
	dir := globTree(t)
	ws := tools.Workspace{Cwd: dir}
	require.Equal(t, "deep/c.go", run(t, ws, "glob", map[string]any{"pattern": "**/*.go", "path": "other"}).Text)
	absolute := filepath.Join(dir, "other", "**", "*.json")
	require.Equal(t, "deep/e.json", run(t, ws, "glob", map[string]any{"pattern": absolute}).Text)
}

func TestGlobCapsResults(t *testing.T) {
	dir := t.TempDir()
	contents := map[string]string{}
	for i := range 600 {
		contents[fmt.Sprintf("f%03d.txt", i)] = ""
	}
	files(t, dir, contents)
	result := run(t, tools.Workspace{Cwd: dir}, "glob", map[string]any{"pattern": "*.txt"})
	require.Equal(t, "600 files", result.Summary)
	lines := strings.Split(result.Text, "\n")
	require.Len(t, lines, 502)
	require.Equal(t, "f499.txt", lines[499])
	require.Equal(t, "[truncated: 500 of 600 files]", lines[501])
}

func TestGlobFailures(t *testing.T) {
	dir := globTree(t)
	ws := tools.Workspace{Cwd: dir}
	require.Equal(t, tools.Result{Text: "invalid glob: [", IsError: true}, run(t, ws, "glob", map[string]any{"pattern": "["}))
	require.Equal(t, tools.Result{Text: "directory not found: nope", IsError: true},
		run(t, ws, "glob", map[string]any{"pattern": "*", "path": "nope"}))
	require.Equal(t, tools.Result{Text: "not a directory: a.go", IsError: true},
		run(t, ws, "glob", map[string]any{"pattern": "*", "path": "a.go"}))
}
