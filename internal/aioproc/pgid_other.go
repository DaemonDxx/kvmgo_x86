//go:build !unix

package aioproc

import (
	"os/exec"
	"syscall"
)

// setProcessGroup is a no-op on platforms without Unix process groups.
func setProcessGroup(*exec.Cmd) {}

// signalProcessGroup is unavailable without Unix process groups.
func signalProcessGroup(int, syscall.Signal) error { return nil }
