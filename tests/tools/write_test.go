package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

func TestWriteCreatesParentDirectories(t *testing.T) {
	dir := t.TempDir()
	result := run(t, tools.Workspace{Cwd: dir}, "write", map[string]any{"path": "a/b/c.txt", "content": "one\ntwo\n"})
	require.Equal(t, tools.Result{Text: "wrote a/b/c.txt (2 lines)", Summary: "2 lines"}, result)
	saved, err := os.ReadFile(filepath.Join(dir, "a", "b", "c.txt"))
	require.NoError(t, err)
	require.Equal(t, "one\ntwo\n", string(saved))
}

func TestWriteOverwritesAndKeepsMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "run.sh")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o755))
	result := run(t, tools.Workspace{Cwd: dir}, "write", map[string]any{"path": path, "content": "new"})
	require.False(t, result.IsError)
	require.Equal(t, "1 line", result.Summary)
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "new", string(saved))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o755), info.Mode().Perm())
}

func TestWriteLargeContentIsComplete(t *testing.T) {
	dir := t.TempDir()
	content := strings.Repeat("0123456789abcdef\n", 1<<16)
	result := run(t, tools.Workspace{Cwd: dir}, "write", map[string]any{"path": "large.txt", "content": content})
	require.False(t, result.IsError)
	saved, err := os.ReadFile(filepath.Join(dir, "large.txt"))
	require.NoError(t, err)
	require.Equal(t, content, string(saved))
	info, err := os.Stat(filepath.Join(dir, "large.txt"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "new agent-written files are private")
	temps, err := filepath.Glob(filepath.Join(dir, ".*.tmp"))
	require.NoError(t, err)
	require.Empty(t, temps)
}

func TestWriteEmptyContent(t *testing.T) {
	dir := t.TempDir()
	result := run(t, tools.Workspace{Cwd: dir}, "write", map[string]any{"path": "empty.txt", "content": ""})
	require.False(t, result.IsError)
	require.Equal(t, "0 lines", result.Summary)
	require.FileExists(t, filepath.Join(dir, "empty.txt"))
}

func TestWriteFailures(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"sub/x.txt": "x", "file": "x"})
	ws := tools.Workspace{Cwd: dir}
	require.Equal(t, "is a directory: sub", run(t, ws, "write", map[string]any{"path": "sub", "content": "x"}).Text)
	require.Equal(t, "not a directory: file", run(t, ws, "write", map[string]any{"path": "file/y.txt", "content": "x"}).Text)
	require.Equal(t, "path required", run(t, ws, "write", map[string]any{"content": "x"}).Text)
}
