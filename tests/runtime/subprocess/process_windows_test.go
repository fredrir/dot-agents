//go:build windows

package subprocess_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/runtime/subprocess"
)

// Windows process control: the child runs in its own console process group,
// Stop escalates CTRL_BREAK_EVENT to taskkill /T /F, and the JSONL protocol is
// identical to Unix.

func TestStartStopWithWindowsChild(t *testing.T) {
	lines := make(chan string, 4)
	cmd := exec.Command("cmd.exe", "/c", "echo ready & ping -n 30 127.0.0.1 >nul")
	proc, err := subprocess.Start(cmd, func(line []byte) { lines <- string(line) })
	require.NoError(t, err)

	select {
	case got := <-lines:
		require.Equal(t, "ready", got)
	case <-time.After(10 * time.Second):
		t.Fatal("child produced no output")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, proc.Stop(ctx))
	select {
	case <-proc.Exited():
	case <-time.After(10 * time.Second):
		t.Fatal("child did not exit after Stop")
	}
}

func TestResultReportsExit(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "echo oops 1>&2 & exit 4")
	proc, err := subprocess.Start(cmd, func([]byte) {})
	require.NoError(t, err)

	select {
	case <-proc.Exited():
	case <-time.After(10 * time.Second):
		t.Fatal("child did not exit")
	}
	stderr, waitErr := proc.Result()
	require.Contains(t, stderr, "oops")
	var exitErr *exec.ExitError
	require.ErrorAs(t, waitErr, &exitErr)
	require.Equal(t, 4, exitErr.ExitCode())
}
