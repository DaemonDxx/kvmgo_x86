package info

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMetaInfoSubmanager(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meta.yaml")
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, path, "server:\n  host: \"@auto\"\ntips:\n  left: hi\n")
	state := NewMeta(path).GetState().(map[string]any)
	server := state["server"].(map[string]any)
	if server["host"] != hostname {
		t.Fatalf("@auto host = %v, want %q", server["host"], hostname)
	}
	if state["tips"].(map[string]any)["left"] != "hi" {
		t.Fatalf("unexpected meta state: %#v", state)
	}

	writeTestFile(t, path, "server:\n  host: my-host\n")
	manager := NewMeta(path)
	if manager.ServerHost() != "my-host" {
		t.Fatalf("ServerHost() = %q", manager.ServerHost())
	}

	writeTestFile(t, path, "server: [\n")
	if state := NewMeta(path).GetState(); state != nil {
		t.Fatalf("broken YAML must return nil, got %#v", state)
	}

	writeTestFile(t, path, "foo: bar\n")
	if state := NewMeta(path).GetState(); state != nil {
		t.Fatalf("meta without server.host must return nil, got %#v", state)
	}

	if state := NewMeta(filepath.Join(dir, "missing.yaml")).GetState(); state != nil {
		t.Fatalf("missing meta must return nil, got %#v", state)
	}
}
