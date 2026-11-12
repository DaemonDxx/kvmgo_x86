// Package aioproc manages child processes, replacing kvmd/aioproc.py.
package aioproc

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// RunProcess starts cmd and returns the running process.
func RunProcess(ctx context.Context, cmd []string) (*exec.Cmd, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	c.Stdin = nil
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("can't start %q: %w", cmd[0], err)
	}
	return c, nil
}

// StartProcess starts cmd with stdout and stderr wired to logger before the
// process is created. Unlike RunProcess, the caller is responsible for waiting
// on the returned command.
func StartProcess(ctx context.Context, cmd []string, logger *slog.Logger, prefix string) (*exec.Cmd, error) {
	if len(cmd) == 0 {
		return nil, fmt.Errorf("empty command")
	}
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	c.Stdin = nil
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		return c.Process.Signal(syscall.SIGTERM)
	}
	c.WaitDelay = time.Second
	if logger != nil {
		if err := AttachLog(c, logger, prefix); err != nil {
			return nil, err
		}
	}
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("can't start %q: %w", cmd[0], err)
	}
	return c, nil
}

// AttachLog wires stdout and stderr of c to logger.
func AttachLog(c *exec.Cmd, logger *slog.Logger, prefix string) error {
	stdout, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := c.StderrPipe()
	if err != nil {
		return err
	}
	go scanAndLog(stdout, logger, prefix, false)
	go scanAndLog(stderr, logger, prefix, true)
	return nil
}

func scanAndLog(r interface{ Read([]byte) (int, error) }, logger *slog.Logger, prefix string, isErr bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if prefix != "" {
			line = prefix + ": " + line
		}
		if isErr {
			logger.Warn(line)
		} else {
			logger.Info(line)
		}
	}
}

// LogProcess runs cmd to completion and logs its output.
func LogProcess(ctx context.Context, cmd []string, logger *slog.Logger, prefix string) error {
	if len(cmd) == 0 {
		return nil
	}
	out, err := exec.CommandContext(ctx, cmd[0], cmd[1:]...).CombinedOutput()
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		if prefix != "" {
			line = prefix + ": " + line
		}
		logger.Info(line)
	}
	return err
}

// Kill terminates c: SIGTERM, then SIGKILL after timeout.
func Kill(c *exec.Cmd, timeout time.Duration, logger *slog.Logger) {
	if c == nil || c.Process == nil {
		return
	}
	_ = c.Process.Signal(os.Interrupt)
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case <-done:
		return
	case <-time.After(timeout):
	}
	if logger != nil {
		logger.Warn("process did not stop in time, killing", "pid", c.Process.Pid)
	}
	_ = c.Process.Signal(syscall.SIGKILL)
	select {
	case <-done:
	case <-time.After(timeout):
	}
}
