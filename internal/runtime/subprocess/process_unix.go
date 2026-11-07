//go:build unix

package subprocess

import (
	"os/exec"
	"syscall"
)

// configureCommand puts the child in its own process group so the whole tree
// it spawns can be signalled at once with a negative pid.
func configureCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// terminate sends SIGTERM to the child's process group, or SIGKILL when force
// is set. Errors are ignored: the child may have exited between the check and
// the signal, and Wait reports the real result.
func (p *Proc) terminate(force bool) {
	if p.cmd.Process == nil {
		return
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, sig)
}
