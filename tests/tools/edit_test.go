package tools_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

func editFile(t *testing.T, content string, args map[string]any) (tools.Result, string) {
	t.Helper()
	dir := t.TempDir()
	files(t, dir, map[string]string{"main.go": content})
	args["path"] = "main.go"
	result := run(t, tools.Workspace{Cwd: dir}, "edit", args)
	saved, err := os.ReadFile(filepath.Join(dir, "main.go"))
	require.NoError(t, err)
	return result, string(saved)
}

func TestEditReplacesUniqueStringWithDiff(t *testing.T) {
	content := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n"
	result, saved := editFile(t, content, map[string]any{
		"old_string": "fmt.Println(\"hi\")",
		"new_string": "fmt.Println(\"hello\")\n\tfmt.Println(\"world\")",
	})
	require.False(t, result.IsError)
	require.Equal(t, "+2 -1", result.Summary)
	require.Equal(t, "edited main.go\n\n"+
		"@@ -3,5 +3,6 @@\n"+
		" import \"fmt\"\n"+
		" \n"+
		" func main() {\n"+
		"-\tfmt.Println(\"hi\")\n"+
		"+\tfmt.Println(\"hello\")\n"+
		"+\tfmt.Println(\"world\")\n"+
		" }", result.Text)
	require.Equal(t, "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n\tfmt.Println(\"world\")\n}\n", saved)
}

func TestEditReplaceAll(t *testing.T) {
	result, saved := editFile(t, "a\nx\na\n", map[string]any{"old_string": "a", "new_string": "b", "replace_all": true})
	require.False(t, result.IsError)
	require.Equal(t, "+2 -2", result.Summary)
	require.Contains(t, result.Text, "edited main.go (2 replacements)")
	require.Equal(t, "b\nx\nb\n", saved)
}

func TestEditRejectsAmbiguousMissingAndNoop(t *testing.T) {
	content := "a\na\n"
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"old_string": "a", "new_string": "b"}, "old_string matches 2 times in main.go"},
		{map[string]any{"old_string": "z", "new_string": "b"}, "old_string not found in main.go"},
		{map[string]any{"old_string": "a", "new_string": "a"}, "old_string and new_string are identical"},
		{map[string]any{"old_string": "", "new_string": "a"}, "old_string required"},
	}
	for _, c := range cases {
		result, saved := editFile(t, content, c.args)
		require.Equal(t, tools.Result{Text: c.want, IsError: true}, result)
		require.Equal(t, content, saved)
	}
}

func TestEditPreservesFileMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.txt")
	require.NoError(t, os.WriteFile(path, []byte("token = old\n"), 0o600))
	result := run(t, tools.Workspace{Cwd: dir}, "edit", map[string]any{
		"path": path, "old_string": "old", "new_string": "new",
	})
	require.False(t, result.IsError)
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "token = new\n", string(saved))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	temps, err := filepath.Glob(filepath.Join(dir, ".*.tmp"))
	require.NoError(t, err)
	require.Empty(t, temps)
}

func TestEditReadOnlyFileFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "locked.txt")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o400))
	result := run(t, tools.Workspace{Cwd: dir}, "edit", map[string]any{
		"path": path, "old_string": "old", "new_string": "new",
	})
	require.Equal(t, tools.Result{Text: "permission denied: " + path, IsError: true}, result)
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "old", string(saved))
}

func TestEditMissingFile(t *testing.T) {
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "edit", map[string]any{"path": "nope.go", "old_string": "a", "new_string": "b"})
	require.Equal(t, tools.Result{Text: "file not found: nope.go", IsError: true}, result)
}
