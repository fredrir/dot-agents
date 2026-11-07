//go:build windows

package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const ctrlBreakEvent = 1

var generateConsoleCtrlEvent = syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")

func defaultShell() (string, error) {
	if path, err := exec.LookPath("bash"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("bash tool requires a POSIX shell: install Git Bash or WSL and add bash.exe to PATH, or set DOT_AGENTS_BASH to the shell executable")
}

func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}

func terminate(pid int, done <-chan error) error {
	if pid <= 0 {
		return <-done
	}
	sendBreak(pid)
	grace := time.NewTimer(killGrace)
	defer grace.Stop()
	select {
	case err := <-done:
		killTree(pid)
		return err
	case <-grace.C:
		killTree(pid)
		return <-done
	}
}

func sendBreak(pid int) {
	_, _, _ = generateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(pid))
}

func killTree(pid int) {
	ctx, cancel := context.WithTimeout(context.Background(), killGrace)
	defer cancel()
	cmd := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		if proc, findErr := os.FindProcess(pid); findErr == nil {
			_ = proc.Kill()
		}
	}
}

func exitCode(state *os.ProcessState) int {
	return state.ExitCode()
}
