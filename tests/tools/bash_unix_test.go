//go:build unix

package tools_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/tools"
)

// Unix-only bash tool behavior: the tool runs the command in its own process
// group and kills the whole group on cancel/timeout, so background children do
// not survive and do not keep the output pipes open.

func TestBashCancelKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan tools.Result, 1)
	go func() {
		done <- runContext(ctx, t, tools.Workspace{Cwd: dir}, "bash", map[string]any{
			"command": "trap '' TERM; sleep 60 & echo $! > child.pid; wait",
		})
	}()

	var pid int
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(pidFile)
		if err != nil || !strings.HasSuffix(string(data), "\n") {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)
	cancel()

	select {
	case result := <-done:
		require.True(t, result.IsError)
		require.Equal(t, "cancelled", result.Summary)
		require.Equal(t, "cancelled", result.Text)
	case <-time.After(10 * time.Second):
		t.Fatal("bash did not stop after cancel")
	}
	require.Eventually(t, func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}, 5*time.Second, 20*time.Millisecond)
}

func TestBashBackgroundProcessDoesNotBlock(t *testing.T) {
	start := time.Now()
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "sleep 30 & echo $!"})
	require.Less(t, time.Since(start), 5*time.Second)
	require.Equal(t, "ok", result.Summary)
	pid, err := strconv.Atoi(result.Text)
	require.NoError(t, err)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func TestBashDefaultShellIsBash(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	t.Setenv("DOT_AGENTS_BASH", "")
	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo ${BASH_VERSION:+is-bash}"})
	require.False(t, result.IsError, result.Text)
	require.Equal(t, "is-bash", result.Text)
}

func TestBashHonorsDOTAGENTSBASH(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "fakebash")
	script := "#!/bin/sh\nprintf 'fake-shell\\n'\nexec /bin/sh \"$@\"\n"
	require.NoError(t, os.WriteFile(shell, []byte(script), 0o755))
	t.Setenv("DOT_AGENTS_BASH", shell)

	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo from-command"})
	require.False(t, result.IsError, result.Text)
	require.Equal(t, "fake-shell\nfrom-command", result.Text)
}

func TestBashReportsUnusableOverride(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-shell")
	t.Setenv("DOT_AGENTS_BASH", missing)

	result := run(t, tools.Workspace{Cwd: t.TempDir()}, "bash", map[string]any{"command": "echo hi"})
	require.True(t, result.IsError)
	require.Contains(t, result.Text, "missing-shell")
	require.NotContains(t, result.Text, "hi")
}
