package info

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestHealthInfoSubmanager(t *testing.T) {
	dir := t.TempDir()
	thermalPath := filepath.Join(dir, "temp")
	statPath := filepath.Join(dir, "stat")
	meminfoPath := filepath.Join(dir, "meminfo")

	writeTestFile(t, thermalPath, "55500\n")
	writeTestFile(t, statPath, "cpu  10 0 20 70 0 0 0 0 0 0\ncpu0 10 0 20 70 0 0 0 0 0 0\n")
	writeTestFile(t, meminfoPath, "MemTotal:       1000000 kB\nMemFree:         100000 kB\nMemAvailable:    250000 kB\n")

	run := func(_ context.Context, cmd []string) (string, error) {
		if cmd[len(cmd)-1] != "get_throttled" {
			return "", fmt.Errorf("unexpected command: %v", cmd)
		}
		return "throttled=0x50005\n", nil
	}

	manager := NewHealth(HealthOptions{
		VcgencmdCmd:     []string{"/usr/bin/vcgencmd"},
		IgnorePast:      true,
		StatePoll:       time.Second,
		ThermalPath:     thermalPath,
		ProcStatPath:    statPath,
		ProcMeminfoPath: meminfoPath,
		RunCommand:      run,
	})

	state := manager.GetState().(map[string]any)
	if temp := state["temp"].(map[string]any)["cpu"]; temp != 55.5 {
		t.Fatalf("temp.cpu = %v, want 55.5", temp)
	}

	cpu := state["cpu"].(map[string]any)["percent"]
	if cpu != 30 {
		t.Fatalf("cpu.percent = %v, want 30", cpu)
	}

	mem := state["mem"].(map[string]any)
	if mem["percent"] != 75.0 {
		t.Fatalf("mem.percent = %v, want 75", mem["percent"])
	}
	if mem["total"] != int64(1000000*1024) {
		t.Fatalf("mem.total = %v", mem["total"])
	}
	if mem["available"] != int64(250000*1024) {
		t.Fatalf("mem.available = %v", mem["available"])
	}

	throttling := state["throttling"].(map[string]any)
	if throttling["raw_flags"] != int64(0x50005) {
		t.Fatalf("raw_flags = %v", throttling["raw_flags"])
	}
	if throttling["ignore_past"] != true {
		t.Fatalf("ignore_past = %v", throttling["ignore_past"])
	}
	flags := throttling["parsed_flags"].(map[string]any)
	undervoltage := flags["undervoltage"].(map[string]any)
	if undervoltage["now"] != true || undervoltage["past"] != true {
		t.Fatalf("undervoltage = %#v", undervoltage)
	}
	freqCapped := flags["freq_capped"].(map[string]any)
	if freqCapped["now"] != false || freqCapped["past"] != false {
		t.Fatalf("freq_capped = %#v", freqCapped)
	}
	throttled := flags["throttled"].(map[string]any)
	if throttled["now"] != true || throttled["past"] != true {
		t.Fatalf("throttled = %#v", throttled)
	}

	writeTestFile(t, statPath, "cpu  20 0 30 150 0 0 0 0 0 0\n")
	state = manager.GetState().(map[string]any)
	if cpu := state["cpu"].(map[string]any)["percent"]; cpu != 20 {
		t.Fatalf("cpu.percent delta = %v, want 20", cpu)
	}
}

func TestHealthInfoSubmanagerMissingData(t *testing.T) {
	dir := t.TempDir()
	manager := NewHealth(HealthOptions{
		VcgencmdCmd:     []string{"/usr/bin/vcgencmd"},
		ThermalPath:     filepath.Join(dir, "missing-temp"),
		ProcStatPath:    filepath.Join(dir, "missing-stat"),
		ProcMeminfoPath: filepath.Join(dir, "missing-meminfo"),
		RunCommand: func(context.Context, []string) (string, error) {
			return "", fmt.Errorf("not found")
		},
	})

	state := manager.GetState().(map[string]any)
	if temp := state["temp"].(map[string]any)["cpu"]; temp != nil {
		t.Fatalf("temp.cpu = %v, want nil", temp)
	}
	if cpu := state["cpu"].(map[string]any)["percent"]; cpu != nil {
		t.Fatalf("cpu.percent = %v, want nil", cpu)
	}
	mem := state["mem"].(map[string]any)
	for _, key := range []string{"percent", "total", "available"} {
		if mem[key] != nil {
			t.Fatalf("mem[%q] = %v, want nil", key, mem[key])
		}
	}
	if throttling := state["throttling"]; throttling != nil {
		t.Fatalf("throttling = %v, want nil", throttling)
	}
}
