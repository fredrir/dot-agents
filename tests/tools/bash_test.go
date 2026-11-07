package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

func TestBashCombinesOutputInCwd(t *testing.T) {
	dir := t.TempDir()
	result := run(t, tools.Workspace{Cwd: dir}, "bash", map[string]any{
		"command": "echo out; echo err >&2; echo $NO_COLOR; touch made.txt",
	})
	require.Equal(t, tools.Result{Text: "out\nerr\n1", Summary: "ok"}, result)
	require.FileExists(t, filepath.Join(dir, "made.txt"))
}

func TestBashReportsExitCode(t *testing.T) {
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo failing; exit 3"})
	require.Equal(t, tools.Result{Text: "failing\n\nexit code 3", Summary: "exit 3", IsError: true}, result)
}

func TestBashNoOutput(t *testing.T) {
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "true"})
	require.Equal(t, tools.Result{Text: "no output", Summary: "ok"}, result)
}

func TestBashStdinIsEmpty(t *testing.T) {
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "cat; echo done"})
	require.Equal(t, "done", result.Text)
}

func TestBashTimesOut(t *testing.T) {
	start := time.Now()
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo started; sleep 30", "timeout": 1})
	require.Less(t, time.Since(start), 10*time.Second)
	require.True(t, result.IsError)
	require.Equal(t, "timed out", result.Summary)
	require.Equal(t, "started\n\ntimed out after 1s", result.Text)
}

func TestBashStripsKernelCredentialsFromEnvironment(t *testing.T) {
	t.Setenv("DOT_AGENTS_SOCKET", "/tmp/secret.sock")
	t.Setenv("DOT_AGENTS_AGENT_ID", "agent-secret")
	t.Setenv("DOT_AGENTS_LEASE_EPOCH", "42")
	t.Setenv("DOT_AGENTS_DIALOG_ID", "7")
	t.Setenv("DOT_AGENTS_ROOT_TOKEN", "root-secret")
	t.Setenv("DOT_AGENTS_OTHER", "also-secret")
	t.Setenv("KEEP_ME", "visible")

	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{
		"command": "env | grep '^DOT_AGENTS_' || true; printf 'keep=%s\\n' \"$KEEP_ME\"; test -n \"$PATH\" && echo path-ok",
	})
	require.False(t, result.IsError, result.Text)
	require.NotContains(t, result.Text, "DOT_AGENTS_")
	require.NotContains(t, result.Text, "root-secret")
	require.Contains(t, result.Text, "keep=visible")
	require.Contains(t, result.Text, "path-ok")
}

func TestBashSpillsLongOutput(t *testing.T) {
	spillDir := t.TempDir()
	result := run(t, tools.Workspace{Cwd: t.TempDir(), Spill: spillDir}, "bash", map[string]any{"command": "seq 1 5000"})
	require.False(t, result.IsError)
	require.True(t, strings.HasPrefix(result.Text, "1\n2\n3\n"))
	require.Contains(t, result.Text, "[truncated: 1000 of 5000 lines")
	entries, err := os.ReadDir(spillDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Contains(t, result.Text, filepath.Join(spillDir, entries[0].Name()))
}

func TestBashTruncatesWithoutSpillDir(t *testing.T) {
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "seq 1 5000"})
	require.False(t, result.IsError)
	require.True(t, strings.HasSuffix(result.Text, "999\n1000\n\n[truncated: 1000 of 5000 lines, 3892 of 23892 bytes]"))
}

func TestBashRequiresCommand(t *testing.T) {
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "  "})
	require.Equal(t, tools.Result{Text: "command required", IsError: true}, result)
}
