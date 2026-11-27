package info

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestFanStateAndPolling(t *testing.T) {
	dir, err := os.MkdirTemp("", "fan")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "f.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var rpm atomic.Int32
	rpm.Store(1000)
	var calls atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/state" {
			t.Errorf("path %s", r.URL.Path)
		}
		fmt.Fprintf(w, `{"ok":true,"result":{"service":{"now_ts":%d},"rpm":%d}}`, calls.Add(1), rpm.Load())
	})}
	go server.Serve(listener)
	defer server.Close()
	f := NewFan(FanOptions{UnixPath: path, Timeout: time.Second, StatePoll: 10 * time.Millisecond})
	f.unitStatus = func(context.Context, string) (bool, error) { return true, nil }
	state := f.GetState().(map[string]any)
	if state["monitored"] != true || state["state"].(map[string]any)["rpm"] != float64(1000) {
		t.Fatal(state)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	updates := f.PollState(ctx)
	receive := func() {
		t.Helper()
		select {
		case <-updates:
		case <-time.After(time.Second):
			t.Fatal("missing fan update")
		}
	}
	receive()
	select {
	case state := <-updates:
		t.Fatalf("timestamp-only update: %v", state)
	case <-time.After(50 * time.Millisecond):
	}
	f.TriggerState()
	receive()
	rpm.Store(2000)
	receive()
	server.Close()
	state = f.GetState().(map[string]any)
	if state["monitored"] != true || state["state"] != nil {
		t.Fatal(state)
	}
	f.unitStatus = func(context.Context, string) (bool, error) { return false, nil }
	if state = f.GetState().(map[string]any); state["monitored"] != false || state["state"] != nil {
		t.Fatal(state)
	}
}

func TestFanUnitStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, test := range []struct {
		unit   string
		active string
		want   bool
	}{{"enabled", "inactive", true}, {"enabled-runtime", "inactive", true}, {"static", "inactive", true}, {"indirect", "inactive", true}, {"generated", "inactive", true}, {"disabled", "active", true}, {"disabled", "inactive", false}, {"masked", "failed", false}} {
		script := fmt.Sprintf("#!/bin/sh\nprintf 'UnitFileState=%s\\nActiveState=%s\\n'\n", test.unit, test.active)
		if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		got, err := fanUnitMonitored(t.Context(), "kvmd-fan")
		if err != nil || got != test.want {
			t.Fatalf("%+v: got %v %v", test, got, err)
		}
	}
}
