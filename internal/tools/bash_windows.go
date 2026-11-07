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

// ctrlBreakEvent is CTRL_BREAK_EVENT, the console control event Go delivers as
// os.Interrupt. It reaches the shell only because configureCommand starts it
// with CREATE_NEW_PROCESS_GROUP.
const ctrlBreakEvent = 1

var generateConsoleCtrlEvent = syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")

// defaultShell finds bash from Git Bash, WSL or another POSIX shell on PATH.
// Windows has no /bin/bash, and cmd.exe or PowerShell are not substitutes: the
// tool's commands use POSIX syntax, so an actionable error is better than
// silently misinterpreting them.
func defaultShell() (string, error) {
	if path, err := exec.LookPath("bash"); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("bash tool requires a POSIX shell: install Git Bash or WSL and add bash.exe to PATH, or set DOT_AGENTS_BASH to the shell executable")
}

// configureCommand starts the shell in its own console process group and hides
// the console window a GUI parent would otherwise flash.
func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}

// terminate stops the shell and the tree it spawned. CTRL_BREAK_EVENT is the
// graceful signal; bash and its MSYS children may ignore it when they have no
// console, so the tree is killed with taskkill /T after the grace period and
// the direct child is terminated as a fallback.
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

// killTree terminates the shell and its descendants. taskkill /T walks the
// parent chain, which TerminateProcess cannot do.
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

// exitCode is the process' exit status. Windows has no signal exit, so a
// terminated shell reports the code TerminateProcess/taskkill produced.
func exitCode(state *os.ProcessState) int {
	return state.ExitCode()
}
