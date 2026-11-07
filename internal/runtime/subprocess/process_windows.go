//go:build windows

package subprocess

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
)

// ctrlBreakEvent is CTRL_BREAK_EVENT, the console control event Go delivers as
// os.Interrupt. CREATE_NEW_PROCESS_GROUP makes GenerateConsoleCtrlEvent reach the
// child's group instead of the console the kernel itself belongs to.
const ctrlBreakEvent = 1

var generateConsoleCtrlEvent = syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")

// configureCommand starts the child in its own console process group and hides
// the console window a GUI parent would otherwise flash. Windows has no
// Setpgid; CREATE_NEW_PROCESS_GROUP gives CTRL_BREAK_EVENT a group to target,
// which is the closest equivalent to SIGTERM.
func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
		HideWindow:    true,
	}
}

// terminate sends CTRL_BREAK_EVENT to the child's group, or kills the tree when
// force is set. Killing is best effort: errors are ignored because the child
// may already be gone and Wait reports the real result.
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
	// taskkill needs the parent chain to still exist; TerminateProcess on the
	// direct child is the fallback when it is missing or the tree is empty.
	_ = p.cmd.Process.Kill()
}

// sendBreak interrupts every process in the group. It fails when the child has
// no console (a service or fully detached process); the caller escalates to
// killTree after the grace period.
func sendBreak(pid int) {
	if pid <= 0 {
		return
	}
	_, _, _ = generateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(pid))
}

// killTree terminates the child and the descendants it spawned. taskkill /T
// walks the parent chain, which TerminateProcess cannot do.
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
