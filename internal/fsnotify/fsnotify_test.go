package fsnotify

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatcherWriteAndRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}

	watcher, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()

	if err := watcher.WatchAllChanges(path); err != nil {
		t.Fatalf("WatchAllChanges() error: %v", err)
	}

	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("b"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	writeEvent := waitForOp(t, watcher, Write)
	if writeEvent.Restart {
		t.Fatalf("write must not require a restart: %#v", writeEvent)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	removeEvent := waitForOp(t, watcher, Remove)
	if !removeEvent.Restart {
		t.Fatalf("removing the watched path must require a restart: %#v", removeEvent)
	}
}

func TestConsumeUntilRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}

	watcher, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()

	if err := watcher.Watch(path); err != nil {
		t.Fatalf("Watch() error: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	restart, found, err := watcher.ConsumeUntilRestart(500 * time.Millisecond)
	if err != nil {
		t.Fatalf("ConsumeUntilRestart() error: %v", err)
	}
	if !found {
		t.Fatal("no events were found")
	}
	if !restart {
		t.Fatal("restart event was not detected")
	}
}

func TestConsumeUntilRestartTimeout(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}

	watcher, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()

	if err := watcher.Watch(path); err != nil {
		t.Fatalf("Watch() error: %v", err)
	}

	restart, found, err := watcher.ConsumeUntilRestart(50 * time.Millisecond)
	if err != nil {
		t.Fatalf("ConsumeUntilRestart() error: %v", err)
	}
	if found || restart {
		t.Fatalf("unexpected events: restart=%v found=%v", restart, found)
	}
}

func TestWatchDuplicateAndClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}

	watcher, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := watcher.WatchAllChanges(path, path); err != nil {
		t.Fatalf("duplicate watch error: %v", err)
	}
	if err := watcher.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if err := watcher.Close(); err != nil {
		t.Fatalf("second Close() error: %v", err)
	}
	if err := watcher.Watch(path); err == nil {
		t.Fatal("watch after close must fail")
	}
}

func waitForOp(t *testing.T, watcher *Watcher, want Op) *Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("no %v event within the deadline", want)
		}
		event, err := watcher.GetEvent(remaining)
		if err != nil {
			t.Fatalf("GetEvent() error: %v", err)
		}
		if event == nil {
			t.Fatalf("no %v event within the deadline", want)
		}
		if event.Op&want != 0 {
			return event
		}
	}
}
