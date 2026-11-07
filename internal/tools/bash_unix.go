//go:build unix

package tools

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const unixShell = "/bin/bash"

func defaultShell() (string, error) {
	if info, err := os.Stat(unixShell); err == nil && !info.IsDir() {
		return unixShell, nil
	}
	if path, err := exec.LookPath("bash"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("bash tool requires a POSIX shell: %s is missing and bash is not on PATH; set DOT_AGENTS_BASH to the shell to use", unixShell)
}

func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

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

func exitCode(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}
