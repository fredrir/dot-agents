//go:build windows

package tools_test

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

// Windows has no /bin/bash. The tool must find bash.exe from Git Bash or WSL
// on PATH, honor DOT_AGENTS_BASH, and otherwise fail with an actionable error
// instead of running the command through cmd.exe with POSIX syntax.

func TestBashWithoutShellFailsActionably(t *testing.T) {
	// Hide every place resolveShell looks: PATH plus the well-known Git and WSL
	// install directories it probes when bash.exe is not on PATH.
	empty := t.TempDir()
	t.Setenv("DOT_AGENTS_BASH", "")
	t.Setenv("SHELL", "")
	t.Setenv("PATH", empty)
	t.Setenv("ProgramFiles", empty)
	t.Setenv("LOCALAPPDATA", empty)
	t.Setenv("SystemRoot", empty)

	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo hi"})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "POSIX shell")
	require.Contains(t, result.Text, "DOT_AGENTS_BASH")
}

func TestBashHonorsDOTAGENTSBASH(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-bash.exe")
	t.Setenv("DOT_AGENTS_BASH", missing)

	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo hi"})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "missing-bash.exe")
}

func TestBashRunsWithInstalledBash(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash.exe is not on PATH")
	}
	t.Setenv("DOT_AGENTS_BASH", "")

	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo hi"})
	require.False(t, result.IsError, result.Text)
	require.Equal(t, "hi", result.Text)
}

func TestBashExitCodeWithInstalledBash(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash.exe is not on PATH")
	}
	t.Setenv("DOT_AGENTS_BASH", "")

	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo failing; exit 3"})
	require.Equal(t, tools.Result{Text: "failing\n\nexit code 3", Summary: "exit 3", IsError: true}, result)
}
