package info

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemInfoSubmanager(t *testing.T) {
	dir := t.TempDir()
	deviceTree := filepath.Join(dir, "device-tree")
	writeTestFile(t, filepath.Join(deviceTree, "model"), "Raspberry Pi 4 Model B\x00")
	writeTestFile(t, filepath.Join(deviceTree, "serial-number"), "abc123\x00")
	platformPath := filepath.Join(dir, "platform")
	writeTestFile(t, platformPath, "\nPIKVM_MODEL=PiKVM V4 Plus\nPIKVM_VIDEO=HDMI\nPIKVM_BOARD=RPi4\n")

	run := func(_ context.Context, cmd []string) (string, error) {
		switch cmd[len(cmd)-1] {
		case "--version":
			return "ustreamer 6.0\n", nil
		case "--features":
			return "+ WITH_JPEG\n- WITH_H264\n", nil
		}
		return "", fmt.Errorf("unexpected command: %v", cmd)
	}

	manager := NewSystem(SystemOptions{
		PlatformPath:   platformPath,
		StreamerCmd:    []string{"/usr/bin/ustreamer", "--device=/dev/video0"},
		DeviceTreePath: deviceTree,
		Uname: func() map[string]any {
			return map[string]any{
				"system":  "Linux",
				"release": "6.1.0",
				"version": "#1 SMP",
				"machine": "aarch64",
			}
		},
		RunCommand: run,
	})

	state := manager.GetState().(map[string]any)
	if state["kvmd"].(map[string]any)["version"] == "" {
		t.Fatal("kvmd.version must not be empty")
	}
	kernel := state["kernel"].(map[string]any)
	if kernel["system"] != "Linux" || kernel["machine"] != "aarch64" {
		t.Fatalf("unexpected kernel state: %#v", kernel)
	}
	platform := state["platform"].(map[string]any)
	if platform["type"] != "rpi" {
		t.Fatalf("platform type = %v", platform["type"])
	}
	if platform["base"] != "Raspberry Pi 4 Model B" {
		t.Fatalf("platform base = %v", platform["base"])
	}
	if platform["serial"] != "ABC123" {
		t.Fatalf("platform serial = %v", platform["serial"])
	}
	if platform["model"] != "PiKVM V4 Plus" || platform["video"] != "HDMI" || platform["board"] != "RPi4" {
		t.Fatalf("unexpected platform: %#v", platform)
	}
	streamer := state["streamer"].(map[string]any)
	if streamer["app"] != "ustreamer" {
		t.Fatalf("streamer app = %v", streamer["app"])
	}
	if streamer["version"] != "ustreamer 6.0" {
		t.Fatalf("streamer version = %v", streamer["version"])
	}
	features := streamer["features"].(map[string]bool)
	if !features["WITH_JPEG"] || features["WITH_H264"] {
		t.Fatalf("unexpected features: %#v", features)
	}
}

func TestSystemInfoSubmanagerMissingFiles(t *testing.T) {
	dir := t.TempDir()
	manager := NewSystem(SystemOptions{
		PlatformPath:   filepath.Join(dir, "missing-platform"),
		DeviceTreePath: filepath.Join(dir, "missing-dt"),
		StreamerCmd:    []string{"/usr/bin/ustreamer"},
		Uname:          func() map[string]any { return map[string]any{} },
		RunCommand: func(context.Context, []string) (string, error) {
			return "", fmt.Errorf("not found")
		},
	})

	state := manager.GetState().(map[string]any)
	platform := state["platform"].(map[string]any)
	for _, key := range []string{"base", "serial", "model", "video", "board"} {
		if platform[key] != nil {
			t.Fatalf("platform[%q] = %v, want nil", key, platform[key])
		}
	}
	streamer := state["streamer"].(map[string]any)
	if streamer["app"] != "ustreamer" {
		t.Fatalf("streamer app = %v", streamer["app"])
	}
	if streamer["version"] != "" {
		t.Fatalf("streamer version = %v, want empty", streamer["version"])
	}
	if features := streamer["features"].(map[string]bool); len(features) != 0 {
		t.Fatalf("streamer features = %#v, want empty", features)
	}
}

func TestSystemInfoSubmanagerDeviceTreeCache(t *testing.T) {
	dir := t.TempDir()
	deviceTree := filepath.Join(dir, "device-tree")
	writeTestFile(t, filepath.Join(deviceTree, "model"), "first")
	manager := NewSystem(SystemOptions{
		DeviceTreePath: deviceTree,
		Uname:          func() map[string]any { return map[string]any{} },
		RunCommand:     func(context.Context, []string) (string, error) { return "", nil },
	})

	first := manager.GetState().(map[string]any)["platform"].(map[string]any)["base"]
	writeTestFile(t, filepath.Join(deviceTree, "model"), "second")
	second := manager.GetState().(map[string]any)["platform"].(map[string]any)["base"]
	if first != "first" || second != "first" {
		t.Fatalf("cached values = %v/%v", first, second)
	}

	platform := manager.GetState().(map[string]any)["platform"].(map[string]any)
	if strings.TrimSpace(fmt.Sprint(platform["base"])) != "first" {
		t.Fatalf("unexpected platform base: %#v", platform["base"])
	}
}
