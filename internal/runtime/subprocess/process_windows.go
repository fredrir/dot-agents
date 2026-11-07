//go:build windows

package subprocess

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
)

const ctrlBreakEvent = 1

var generateConsoleCtrlEvent = syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")

func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}

func (p *Proc) terminate(force bool) {
	if p.cmd.Process == nil {
		return
	}
	pid := p.cmd.Process.Pid
	if !force {
		sendBreak(pid)
		return
	}
	killTree(pid)
	_ = p.cmd.Process.Kill()
}

func sendBreak(pid int) {
	if pid <= 0 {
		return
	}
	_, _, _ = generateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(pid))
}

func killTree(pid int) {
	if pid <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), killGrace)
	defer cancel()
	cmd := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
}
