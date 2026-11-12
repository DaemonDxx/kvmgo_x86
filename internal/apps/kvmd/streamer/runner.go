package streamer

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/aioproc"
	"github.com/pikvm/pikvmgo/internal/tools"
)

const runnerRestartDelay = time.Second

var templateRe = regexp.MustCompile(`\{([^{}]+)\}`)

// RunnerConfig describes the supervised ustreamer process.
type RunnerConfig struct {
	ResetDelay    time.Duration
	ShutdownDelay time.Duration
	PreStartCmd   []string
	Cmd           []string
	PostStopCmd   []string
	Logger        *slog.Logger
}

// Runner starts and supervises ustreamer, replacing streamer/runner.py.
type Runner struct {
	resetDelay    time.Duration
	shutdownDelay time.Duration
	preStartCmd   []string
	cmd           []string
	postStopCmd   []string
	logger        *slog.Logger

	// opMu serializes lifecycle operations. The process loop only uses
	// procMu, so stopping can wait for the loop without a lock inversion.
	opMu sync.Mutex

	procMu sync.Mutex
	proc   *exec.Cmd

	running    bool
	loopCancel context.CancelFunc
	loopDone   chan struct{}
	params     map[string]string

	stopTimer   *time.Timer
	stopPending bool
	stopDone    chan struct{}
}

// NewRunner creates a process supervisor.
func NewRunner(cfg RunnerConfig) *Runner {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Runner{
		resetDelay:    cfg.ResetDelay,
		shutdownDelay: cfg.ShutdownDelay,
		preStartCmd:   append([]string(nil), cfg.PreStartCmd...),
		cmd:           append([]string(nil), cfg.Cmd...),
		postStopCmd:   append([]string(nil), cfg.PostStopCmd...),
		logger:        cfg.Logger,
	}
}

// EnsureStart starts the process loop unless it is already running. A pending
// delayed stop is cancelled instead.
func (r *Runner) EnsureStart(params map[string]string) {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.ensureStartLocked(params)
}

func (r *Runner) ensureStartLocked(params map[string]string) {
	if r.running {
		if r.stopPending {
			r.cancelStopLocked()
			r.logger.Info("Streamer stop cancelled")
		}
		return
	}

	r.logger.Info("Starting streamer ...")
	r.params = copyStringMap(params)
	r.runHookLocked("PRE-START-CMD", r.preStartCmd)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.running = true
	r.loopCancel = cancel
	r.loopDone = done
	go r.processLoop(ctx, done, copyStringMap(params))
}

// EnsureRestart stops the process, applies the reset delay and starts it again
// if it was running. A pending delayed stop is converted to an immediate stop
// and is not restarted.
func (r *Runner) EnsureRestart(params map[string]string) {
	r.opMu.Lock()
	restart := r.running && !r.stopPending
	if r.running {
		r.cancelStopLocked()
		r.logger.Info("Stopping streamer immediately ...")
		r.stopProcessLocked()
	}
	delay := r.resetDelay
	r.opMu.Unlock()

	if delay > 0 {
		r.logger.Info(fmt.Sprintf("Waiting %.2f seconds for reset delay ...", delay.Seconds()))
		time.Sleep(delay)
	}

	if restart {
		r.opMu.Lock()
		r.ensureStartLocked(params)
		r.opMu.Unlock()
	}
}

// EnsureStop schedules a stop after shutdown_delay, or stops immediately.
func (r *Runner) EnsureStop(immediately bool) {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	if !r.running {
		r.cancelStopLocked()
		return
	}
	if immediately {
		r.cancelStopLocked()
		r.logger.Info("Stopping streamer immediately ...")
		r.stopProcessLocked()
		return
	}
	if r.stopPending {
		return
	}

	r.logger.Info(fmt.Sprintf("Planning to stop streamer in %.2f seconds ...", r.shutdownDelay.Seconds()))
	r.stopPending = true
	done := make(chan struct{})
	r.stopDone = done
	r.stopTimer = time.AfterFunc(r.shutdownDelay, func() {
		r.delayedStop(done)
	})
}

func (r *Runner) delayedStop(done chan struct{}) {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	if !r.running || !r.stopPending || r.stopDone != done {
		return
	}
	r.stopTimer = nil
	r.stopPending = false
	r.logger.Info("Stopping streamer after delay ...")
	r.stopProcessLocked()
	r.stopDone = nil
	close(done)
}

func (r *Runner) cancelStopLocked() {
	if !r.stopPending {
		return
	}
	r.stopPending = false
	if r.stopTimer != nil {
		r.stopTimer.Stop()
		r.stopTimer = nil
	}
	if r.stopDone != nil {
		close(r.stopDone)
		r.stopDone = nil
	}
}

// IsRunning reports whether the process loop is active (including a pending
// delayed stop).
func (r *Runner) IsRunning() bool {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	return r.running
}

// Cleanup stops the process immediately.
func (r *Runner) Cleanup() {
	r.EnsureStop(true)
}

func (r *Runner) stopProcessLocked() {
	if !r.running {
		return
	}
	cancel := r.loopCancel
	done := r.loopDone
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}

	r.procMu.Lock()
	r.proc = nil
	r.procMu.Unlock()

	r.runHookLocked("POST-STOP-CMD", r.postStopCmd)
	r.running = false
	r.loopCancel = nil
	r.loopDone = nil
	r.params = nil
}

func (r *Runner) processLoop(ctx context.Context, done chan struct{}, params map[string]string) {
	defer close(done)
	defer func() {
		r.procMu.Lock()
		r.proc = nil
		r.procMu.Unlock()
	}()

	for {
		if ctx.Err() != nil {
			return
		}
		cmd := formatCmd(r.cmd, params)
		if len(cmd) == 0 {
			r.logger.Error("Can't start streamer: empty command")
			if !sleepContext(ctx, runnerRestartDelay) {
				return
			}
			continue
		}

		proc, err := aioproc.StartProcess(ctx, cmd, r.logger, "")
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			r.logger.Error("Can't start streamer", "cmd", tools.Cmdfmt(cmd), "err", err)
			if !sleepContext(ctx, runnerRestartDelay) {
				return
			}
			continue
		}

		r.procMu.Lock()
		r.proc = proc
		r.procMu.Unlock()
		r.logger.Info("Started streamer", "pid", proc.Process.Pid, "cmd", tools.Cmdfmt(cmd))

		err = proc.Wait()

		r.procMu.Lock()
		if r.proc == proc {
			r.proc = nil
		}
		r.procMu.Unlock()

		if ctx.Err() != nil {
			return
		}
		if err != nil {
			r.logger.Error("Unexpected streamer error", "pid", proc.Process.Pid, "err", err)
		} else {
			r.logger.Error("Streamer unexpectedly died", "pid", proc.Process.Pid)
		}
		if !sleepContext(ctx, runnerRestartDelay) {
			return
		}
	}
}

func (r *Runner) runHookLocked(name string, cmd []string) {
	if len(cmd) == 0 {
		return
	}
	expanded := formatCmd(cmd, r.params)
	r.logger.Info(name, "cmd", tools.Cmdfmt(expanded))
	if err := aioproc.LogProcess(context.Background(), expanded, r.logger, name); err != nil {
		r.logger.Error("Can't execute "+name+" hook", "cmd", tools.Cmdfmt(expanded), "err", err)
	}
}

func formatCmd(cmd []string, params map[string]string) []string {
	if len(cmd) == 0 {
		return nil
	}
	out := make([]string, len(cmd))
	for i, part := range cmd {
		out[i] = formatPart(part, params)
	}
	return out
}

func formatPart(part string, params map[string]string) string {
	return templateRe.ReplaceAllStringFunc(part, func(match string) string {
		key := match[1 : len(match)-1]
		if value, ok := params[key]; ok {
			return value
		}
		return match
	})
}

func copyStringMap(src map[string]string) map[string]string {
	if src == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(src))
	for key, value := range src {
		out[key] = value
	}
	return out
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
