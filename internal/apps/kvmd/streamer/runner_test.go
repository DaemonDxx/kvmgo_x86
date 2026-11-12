package streamer

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunnerLifecycle(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	pre := filepath.Join(dir, "pre")
	post := filepath.Join(dir, "post")

	runner := NewRunner(RunnerConfig{
		ResetDelay:    20 * time.Millisecond,
		ShutdownDelay: time.Hour,
		PreStartCmd: []string{
			"/bin/sh", "-c", `printf pre > "$1"`, "sh", pre,
		},
		Cmd: []string{
			"/bin/sh", "-c", `printf started > "$1"; exec sleep 30`, "sh", started,
		},
		PostStopCmd: []string{
			"/bin/sh", "-c", `printf post > "$1"`, "sh", post,
		},
		Logger: testLogger(),
	})
	t.Cleanup(runner.Cleanup)

	runner.EnsureStart(nil)
	if _, err := os.Stat(pre); err != nil {
		t.Fatalf("pre-start hook did not run: %v", err)
	}
	waitForCondition(t, 3*time.Second, func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	if !runner.IsRunning() {
		t.Fatal("runner must be running")
	}

	runner.EnsureStop(true)
	if runner.IsRunning() {
		t.Fatal("runner must be stopped")
	}
	if data, err := os.ReadFile(post); err != nil || string(data) != "post" {
		t.Fatalf("post-stop hook = %q, err=%v", data, err)
	}
}

func TestRunnerTemplateSubstitution(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "args")

	runner := NewRunner(RunnerConfig{
		ResetDelay:    20 * time.Millisecond,
		ShutdownDelay: time.Hour,
		Cmd: []string{
			"/bin/sh", "-c", `printf '%s' "$1" > "$2"; exec sleep 30`,
			"sh", "{unix}|{quality}|{process_name_prefix}|{custom}", out,
		},
		Logger: testLogger(),
	})
	t.Cleanup(runner.Cleanup)

	runner.EnsureStart(map[string]string{
		"unix":                "/run/kvmd/ustreamer.sock",
		"quality":             "80",
		"process_name_prefix": "kvmd/streamer",
		"custom":              "hello world",
	})
	waitForCondition(t, 3*time.Second, func() bool {
		_, err := os.Stat(out)
		return err == nil
	})
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := "/run/kvmd/ustreamer.sock|80|kvmd/streamer|hello world"
	if string(data) != want {
		t.Fatalf("formatted command arg = %q, want %q", data, want)
	}
	runner.EnsureStop(true)
}

func TestRunnerRestartsCrashedProcess(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")

	runner := NewRunner(RunnerConfig{
		ResetDelay:    20 * time.Millisecond,
		ShutdownDelay: time.Hour,
		Cmd: []string{
			"/bin/sh", "-c", `printf 'run\n' >> "$1"`, "sh", runs,
		},
		Logger: testLogger(),
	})
	t.Cleanup(runner.Cleanup)

	runner.EnsureStart(nil)
	waitForCondition(t, 4*time.Second, func() bool {
		data, err := os.ReadFile(runs)
		return err == nil && strings.Count(string(data), "run") >= 2
	})
	runner.EnsureStop(true)
}

func TestRunnerEnsureRestart(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")

	runner := NewRunner(RunnerConfig{
		ResetDelay:    20 * time.Millisecond,
		ShutdownDelay: time.Hour,
		Cmd: []string{
			"/bin/sh", "-c", `printf '%s' $$ > "$1"; exec sleep 30`, "sh", pidFile,
		},
		Logger: testLogger(),
	})
	t.Cleanup(runner.Cleanup)

	runner.EnsureStart(nil)
	waitForCondition(t, 3*time.Second, func() bool {
		data, err := os.ReadFile(pidFile)
		return err == nil && len(data) > 0
	})
	firstPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}

	runner.EnsureRestart(nil)
	waitForCondition(t, 3*time.Second, func() bool {
		data, err := os.ReadFile(pidFile)
		return err == nil && len(data) > 0 && string(data) != string(firstPID)
	})
	if !runner.IsRunning() {
		t.Fatal("runner must be running after restart")
	}
	runner.EnsureStop(true)
}

func TestRunnerDelayedStopAndCancel(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")

	newRunner := func() *Runner {
		return NewRunner(RunnerConfig{
			ResetDelay:    20 * time.Millisecond,
			ShutdownDelay: 100 * time.Millisecond,
			Cmd: []string{
				"/bin/sh", "-c", `printf started > "$1"; exec sleep 30`, "sh", started,
			},
			Logger: testLogger(),
		})
	}

	runner := newRunner()
	t.Cleanup(runner.Cleanup)
	runner.EnsureStart(nil)
	waitForCondition(t, 3*time.Second, func() bool {
		_, err := os.Stat(started)
		return err == nil
	})

	runner.EnsureStop(false)
	if !runner.IsRunning() {
		t.Fatal("runner must stay running while a stop is scheduled")
	}
	runner.EnsureStart(nil) // cancels the pending stop
	time.Sleep(200 * time.Millisecond)
	if !runner.IsRunning() {
		t.Fatal("EnsureStart() must cancel the delayed stop")
	}

	runner.EnsureStop(false)
	waitForCondition(t, 3*time.Second, func() bool {
		return !runner.IsRunning()
	})
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func waitForCondition(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition was not met in %s", timeout)
}
