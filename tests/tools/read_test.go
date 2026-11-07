package tools_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

func numberedLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestReadNumbersLines(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"a.txt": "alpha\r\nbeta\ngamma"})
	result := run(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "a.txt"})
	require.False(t, result.IsError)
	require.Equal(t, "     1\talpha\n     2\tbeta\n     3\tgamma", result.Text)
	require.Equal(t, "3 lines", result.Summary)
}

func TestReadOffsetAndLimit(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"a.txt": numberedLines(10)})
	result := run(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "a.txt", "offset": 3, "limit": 2})
	require.False(t, result.IsError)
	require.Equal(t, "     3\tline 3\n     4\tline 4\n\n[lines 3-4 of 10]", result.Text)
	require.Equal(t, "2 lines", result.Summary)
}

func TestReadDefaultLimit(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"a.txt": numberedLines(2500)})
	result := run(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "a.txt"})
	require.Equal(t, "2000 lines", result.Summary)
	require.Contains(t, result.Text, "[lines 1-2000 of 2500]")
	require.Contains(t, result.Text, "[truncated:", "the default model-facing byte cap applies")
	require.Less(t, len(result.Text), 40<<10)
	require.NotContains(t, result.Text, "line 2001")
}

func TestReadTruncatesLongLines(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"a.txt": strings.Repeat("é", 2500)})
	result := run(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "a.txt"})
	require.Equal(t, "     1\t"+strings.Repeat("é", 2000)+"...", result.Text)
}

func TestReadOffsetPastEnd(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"a.txt": numberedLines(3)})
	result := run(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "a.txt", "offset": 9})
	require.True(t, result.IsError)
	require.Equal(t, "offset 9 past end of file (3 lines)", result.Text)
}

func TestReadEmptyFile(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"a.txt": ""})
	result := run(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "a.txt"})
	require.False(t, result.IsError)
	require.Equal(t, "empty file", result.Text)
}

func TestReadRejectsDirectoriesBinaryAndMissing(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"bin.dat": "abc\x00def", "sub/x.txt": "x"})
	ws := tools.Workspace{Cwd: dir}
	cases := map[string]string{
		"sub":         "is a directory: sub",
		"bin.dat":     "binary file: bin.dat",
		"missing.txt": "file not found: missing.txt",
	}
	for path, want := range cases {
		result := run(t, ws, "read", map[string]any{"path": path})
		require.True(t, result.IsError, path)
		require.Equal(t, want, result.Text)
	}
	require.True(t, run(t, ws, "read", map[string]any{"path": "sub/x.txt", "offset": -1}).IsError)
	require.True(t, run(t, ws, "read", map[string]any{}).IsError)
}

func TestReadResolvesAbsoluteAndHomePaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	files(t, home, map[string]string{"notes.txt": "hi"})
	ws := tools.Workspace{Cwd: t.TempDir()}
	require.Equal(t, "     1\thi", run(t, ws, "read", map[string]any{"path": "~/notes.txt"}).Text)
	require.Equal(t, "     1\thi", run(t, ws, "read", map[string]any{"path": filepath.Join(home, "notes.txt")}).Text)
}

func TestReadDeniedFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	dir := t.TempDir()
	files(t, dir, map[string]string{"secret.txt": "x"})
	require.NoError(t, os.Chmod(filepath.Join(dir, "secret.txt"), 0o000))
	result := run(t, tools.Workspace{Cwd: dir}, "read", map[string]any{"path": "secret.txt"})
	require.Equal(t, tools.Result{Text: "permission denied: secret.txt", IsError: true}, result)
}

func TestReadCapsWideFilesAndSpillsTheRest(t *testing.T) {
	dir, spill := t.TempDir(), t.TempDir()
	wide := strings.Repeat(strings.Repeat("x", 1900)+"\n", 100)
	files(t, dir, map[string]string{"wide.txt": wide})
	result := run(t, tools.Workspace{Cwd: dir, Spill: spill}, "read", map[string]any{"path": "wide.txt"})
	require.False(t, result.IsError)
	require.Less(t, len(result.Text), 60*1024)
	require.Contains(t, result.Text, "full output: "+spill)
	require.Equal(t, "100 lines", result.Summary)
}
