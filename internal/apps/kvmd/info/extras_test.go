package info

import (
	"path/filepath"
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
)

func extrasConfig(t *testing.T) *config.Section {
	t.Helper()
	cfg, err := config.Make(map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
		},
		"vnc": map[string]any{
			"server": map[string]any{"port": 5901},
		},
	}, nil, config.MakeScheme())
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestExtrasInfoSubmanager(t *testing.T) {
	dir := t.TempDir()
	extrasPath := filepath.Join(dir, "extras")

	writeTestFile(t, filepath.Join(extrasPath, "vnc", "manifest.yaml"),
		"name: VNC\ndescription: Show VNC information\ndaemon: kvmd-vnc\nport: vnc/server/port\nplace: 20\n")
	writeTestFile(t, filepath.Join(extrasPath, "ipmi", "manifest.yaml"),
		"name: IPMI\ndaemon: kvmd-ipmi\nport: ipmi/server/port\n")
	writeTestFile(t, filepath.Join(extrasPath, "broken", "manifest.yaml"), "name: [\n")
	writeTestFile(t, filepath.Join(extrasPath, ".hidden", "manifest.yaml"), "name: Hidden\n")
	writeTestFile(t, filepath.Join(extrasPath, "plain-file"), "not a directory")

	state := NewExtras(extrasConfig(t), extrasPath).GetState().(map[string]any)
	if len(state) != 2 {
		t.Fatalf("extras = %#v, want 2 entries", state)
	}
	vnc := state["vnc"].(map[string]any)
	if vnc["name"] != "VNC" {
		t.Fatalf("vnc manifest = %#v", vnc)
	}
	if vnc["enabled"] != false || vnc["started"] != false {
		t.Fatalf("daemon status = %v/%v, want false/false", vnc["enabled"], vnc["started"])
	}
	if vnc["port"] != 5901 {
		t.Fatalf("vnc port = %v, want 5901", vnc["port"])
	}
	ipmi := state["ipmi"].(map[string]any)
	if ipmi["port"] != 623 {
		t.Fatalf("ipmi port = %v, want 623", ipmi["port"])
	}
}

func TestExtrasInfoSubmanagerWithoutDaemon(t *testing.T) {
	dir := t.TempDir()
	extrasPath := filepath.Join(dir, "extras")
	writeTestFile(t, filepath.Join(extrasPath, "custom-manifest", "manifest.yaml"),
		"name: Custom\nport: vnc/server/port\n")

	state := NewExtras(extrasConfig(t), extrasPath).GetState().(map[string]any)
	custom := state["custom_manifest"].(map[string]any)
	if _, ok := custom["enabled"]; ok {
		t.Fatalf("manifest without daemon must not get enabled: %#v", custom)
	}
	if custom["port"] != 5901 {
		t.Fatalf("custom port = %v, want 5901", custom["port"])
	}
}

func TestExtrasInfoSubmanagerMissingDirectory(t *testing.T) {
	state := NewExtras(extrasConfig(t), filepath.Join(t.TempDir(), "missing")).GetState()
	if state != nil {
		t.Fatalf("missing extras directory must return nil, got %#v", state)
	}
}
