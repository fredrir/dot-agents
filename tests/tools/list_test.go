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

func TestListSortsAndMarksDirectories(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"b.txt": "", "a/x.txt": "", ".hidden": "", ".git/HEAD": ""})
	require.NoError(t, os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "link")))
	result := run(t, tools.Workspace{Cwd: dir}, "ls", map[string]any{})
	require.Equal(t, tools.Result{Text: ".hidden\na/\nb.txt\nlink/", Summary: "4 entries"}, result)
	require.Equal(t, tools.Result{Text: "x.txt", Summary: "1 entry"}, run(t, tools.Workspace{Cwd: dir}, "ls", map[string]any{"path": "a"}))
}

func TestListEmptyAndFailures(t *testing.T) {
	dir := t.TempDir()
	files(t, dir, map[string]string{"f.txt": ""})
	require.NoError(t, os.Mkdir(filepath.Join(dir, "empty"), 0o755))
	ws := tools.Workspace{Cwd: dir}
	require.Equal(t, tools.Result{Text: "empty directory", Summary: "0 entries"}, run(t, ws, "ls", map[string]any{"path": "empty"}))
	require.Equal(t, tools.Result{Text: "directory not found: nope", IsError: true}, run(t, ws, "ls", map[string]any{"path": "nope"}))
	require.Equal(t, tools.Result{Text: "not a directory: f.txt", IsError: true}, run(t, ws, "ls", map[string]any{"path": "f.txt"}))
}

func TestListCapsEntries(t *testing.T) {
	dir := t.TempDir()
	contents := map[string]string{}
	for i := range 501 {
		contents[fmt.Sprintf("f%03d", i)] = ""
	}
	files(t, dir, contents)
	result := run(t, tools.Workspace{Cwd: dir}, "ls", nil)
	require.Equal(t, "501 entries", result.Summary)
	require.True(t, strings.HasSuffix(result.Text, "f499\n\n[truncated: 500 of 501 entries]"))
}
