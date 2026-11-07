//go:build unix

package subprocess_test

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/runtime/subprocess"
)

// Unix process control: children run in their own process group and Stop
// terminates the whole group, so a child that spawns grandchildren leaves no
// survivors behind.

func TestStartUsesOwnProcessGroup(t *testing.T) {
	pids := make(chan int, 1)
	cmd := exec.Command("/bin/sh", "-c", "echo $$; sleep 30")
	proc, err := subprocess.Start(cmd, func(line []byte) {
		if pid, convErr := strconv.Atoi(string(line)); convErr == nil {
			pids <- pid
		}
	})
	require.NoError(t, err)

	var pid int
	select {
	case pid = <-pids:
	case <-time.After(5 * time.Second):
		t.Fatal("child did not report its pid")
	}
	pgid, err := syscall.Getpgid(pid)
	require.NoError(t, err)
	require.Equal(t, pid, pgid, "child must lead its own process group")

	stop(t, proc)
}

func TestStopKillsProcessTree(t *testing.T) {
	pids := make(chan int, 1)
	cmd := exec.Command("/bin/sh", "-c", "sleep 60 & echo $!; wait")
	proc, err := subprocess.Start(cmd, func(line []byte) {
		if pid, convErr := strconv.Atoi(string(line)); convErr == nil {
			pids <- pid
		}
	})
	require.NoError(t, err)

	var grandchild int
	select {
	case grandchild = <-pids:
	case <-time.After(5 * time.Second):
		t.Fatal("grandchild did not report its pid")
	}

	stop(t, proc)
	require.Eventually(t, func() bool {
		return errors.Is(syscall.Kill(grandchild, 0), syscall.ESRCH)
	}, 5*time.Second, 20*time.Millisecond, "grandchild survived the process-group kill")
}

func TestStopClosesStdinAndReturnsOnEOF(t *testing.T) {
	cmd := exec.Command("/bin/cat")
	proc, err := subprocess.Start(cmd, func([]byte) {})
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, proc.Stop(ctx))
	select {
	case <-proc.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit after stdin closed")
	}
}

func TestSendWritesJSONLine(t *testing.T) {
	lines := make(chan string, 1)
	cmd := exec.Command("/bin/cat")
	proc, err := subprocess.Start(cmd, func(line []byte) { lines <- string(line) })
	require.NoError(t, err)

	require.NoError(t, proc.Send(struct {
		Type string `json:"type"`
	}{Type: "prompt"}))

	select {
	case got := <-lines:
		require.JSONEq(t, `{"type":"prompt"}`, got)
	case <-time.After(5 * time.Second):
		t.Fatal("record was not echoed back")
	}
	stop(t, proc)
}

func TestResultReportsStderrAndExit(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "echo oops >&2; exit 4")
	proc, err := subprocess.Start(cmd, func([]byte) {})
	require.NoError(t, err)

	select {
	case <-proc.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit")
	}
	stderr, waitErr := proc.Result()
	require.Equal(t, "oops", stderr)
	var exitErr *exec.ExitError
	require.ErrorAs(t, waitErr, &exitErr)
	require.Equal(t, 4, exitErr.ExitCode())
}

// stop terminates proc with a short escalation window so a child that ignores
// stdin EOF cannot hang the test.
func stop(t *testing.T, proc *subprocess.Proc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, proc.Stop(ctx))
	select {
	case <-proc.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit after Stop")
	}
}
