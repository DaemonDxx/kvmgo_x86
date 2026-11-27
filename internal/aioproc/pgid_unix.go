//go:build unix

package aioproc

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts the child in its own process group, like Python's
// preexec_fn=os.setpgrp in kvmd/aioproc.py.
func setProcessGroup(c *exec.Cmd) {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.Setpgid = true
}

// signalProcessGroup sends sig to the whole process group of pid.
func signalProcessGroup(pid int, sig syscall.Signal) error {
	return syscall.Kill(-pid, sig)
}
