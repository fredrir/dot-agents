package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

// fakeShell writes a script that reports the arguments it was given instead of
// running the command, so the test sees which interpreter the tool picked.
func fakeShell(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nprintf 'fake=%s' \"$1\"\n"), 0o755))
	return path
}

func TestBashUsesDotAgentsBashOverride(t *testing.T) {
	shell := fakeShell(t, "fake-bash")
	t.Setenv("DOT_AGENTS_BASH", shell)
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo ignored"})
	require.False(t, result.IsError, result.Text)
	require.Equal(t, "fake=-c", result.Text)
}

func TestBashShellOverrideMustExist(t *testing.T) {
	t.Setenv("DOT_AGENTS_BASH", filepath.Join(t.TempDir(), "missing-bash"))
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "true"})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "DOT_AGENTS_BASH")
}

func TestBashShellResolutionIsCachedPerWorkspace(t *testing.T) {
	first := fakeShell(t, "first-bash")
	t.Setenv("DOT_AGENTS_BASH", first)
	core := tools.Core(tools.Workspace{Cwd: t.TempDir()})
	var tool tools.Tool
	for _, candidate := range core {
		if candidate.Spec().Name == "bash" {
			tool = candidate
		}
	}
	require.NotNil(t, tool)
	require.False(t, tool.Run(t.Context(), []byte(`{"command":"true"}`)).IsError)

	// The first call resolved and cached the shell; a broken env afterwards must
	// not change the interpreter for this Workspace.
	t.Setenv("DOT_AGENTS_BASH", filepath.Join(t.TempDir(), "gone"))
	result := tool.Run(t.Context(), []byte(`{"command":"true"}`))
	require.False(t, result.IsError, "the Workspace cache must survive an env change: %s", result.Text)
	require.Equal(t, "fake=-c", result.Text)
}

func TestBashShellIsUsedForEveryCall(t *testing.T) {
	shell := fakeShell(t, "cached-bash")
	t.Setenv("DOT_AGENTS_BASH", shell)
	for range 2 {
		result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "true"})
		require.Equal(t, "fake=-c", result.Text)
	}
	require.True(t, strings.Contains(shell, "cached-bash"))
}
