//go:build unix

package tools

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// unixShell is the POSIX shell the bash tool runs by default.
const unixShell = "/bin/bash"

// defaultShell prefers /bin/bash, then bash from PATH (Nix, Homebrew). It
// never falls back to /bin/sh: the tool documents bash syntax and dash would
// silently reject it.
func defaultShell() (string, error) {
	if info, err := os.Stat(unixShell); err == nil && !info.IsDir() {
		return unixShell, nil
	}
	if path, err := exec.LookPath("bash"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("bash tool requires a POSIX shell: %s is missing and bash is not on PATH; set DOT_AGENTS_BASH to the shell to use", unixShell)
}

// configureCommand puts the shell in its own process group so terminate can
// signal the whole tree it spawns.
func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// terminate stops the shell and its children: SIGTERM to the process group,
// then SIGKILL for everything still alive after the grace period.
func terminate(pid int, done <-chan error) error {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	grace := time.NewTimer(killGrace)
	defer grace.Stop()
	select {
	case err := <-done:
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return err
	case <-grace.C:
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return <-done
	}
}

// exitCode reports a shell that died from a signal as 128+signal, matching the
// shell convention, so a killed command is distinguishable from exit 137.
func exitCode(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}
