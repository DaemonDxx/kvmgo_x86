// Package aioproc manages child processes, replacing kvmd/aioproc.py.
package aioproc

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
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
	setProcessGroup(c)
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
	setProcessGroup(c)
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		// Python terminates the streamer and later kills its process group.
		return signalProcessGroup(c.Process.Pid, syscall.SIGTERM)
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

// AttachLog wires stdout and stderr of c to logger. Like Python's
// log_stdout_infinite, stderr is merged into stdout.
func AttachLog(c *exec.Cmd, logger *slog.Logger, prefix string) error {
	stdout, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	c.Stderr = c.Stdout
	go scanAndLog(stdout, logger, prefix)
	return nil
}

func scanAndLog(r io.Reader, logger *slog.Logger, prefix string) {
	reader := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := reader.ReadString('\n')
		if line != "" {
			line = strings.TrimRight(line, "\r\n")
			if prefix != "" {
				line = prefix + ": " + line
			}
			logger.Info(line)
		}
		if err != nil {
			if err != io.EOF {
				logger.Debug("process log reader stopped", "err", err)
			}
			return
		}
	}
}

// LogProcess runs cmd to completion and logs its output.
func LogProcess(ctx context.Context, cmd []string, logger *slog.Logger, prefix string) error {
	if len(cmd) == 0 {
		return nil
	}
	c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	setProcessGroup(c)
	out, err := c.CombinedOutput()
	log := logger.Info
	if err != nil {
		log = logger.Error
	}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		if prefix != "" {
			line = prefix + ": " + line
		}
		log(line)
	}
	return err
}

// Kill terminates c: SIGTERM, then SIGKILL after timeout.
func Kill(c *exec.Cmd, timeout time.Duration, logger *slog.Logger) {
	if c == nil || c.Process == nil {
		return
	}
	_ = signalProcessGroup(c.Process.Pid, syscall.SIGTERM)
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
	_ = signalProcessGroup(c.Process.Pid, syscall.SIGKILL)
	select {
	case <-done:
	case <-time.After(timeout):
	}
}
