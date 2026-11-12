package info

import (
	"path/filepath"
	"testing"
)

func TestUptimeInfoSubmanager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "uptime")
	writeTestFile(t, path, "93784.55 123.45\n")

	state := NewUptime(path).GetState().(map[string]any)
	if state["total"] != 93784 {
		t.Fatalf("total = %v, want 93784", state["total"])
	}
	parts := state["parts"].(map[string]any)
	want := map[string]int{"days": 1, "hours": 2, "minutes": 3, "seconds": 4}
	for key, value := range want {
		if parts[key] != value {
			t.Fatalf("parts[%q] = %v, want %d", key, parts[key], value)
		}
	}
}

func TestUptimeInfoSubmanagerMissingFile(t *testing.T) {
	state := NewUptime(filepath.Join(t.TempDir(), "missing")).GetState().(map[string]any)
	if state["total"] != 0 {
		t.Fatalf("total = %v, want 0", state["total"])
	}
	parts := state["parts"].(map[string]any)
	for _, key := range []string{"days", "hours", "minutes", "seconds"} {
		if parts[key] != 0 {
			t.Fatalf("parts[%q] = %v, want 0", key, parts[key])
		}
	}
}
