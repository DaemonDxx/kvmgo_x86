package info

import (
	"context"
	"sync"
	"testing"
	"time"
)

type fakeSub struct {
	mu       sync.Mutex
	state    any
	triggers int
	ch       chan any
}

func newFakeSub(state any) *fakeSub {
	return &fakeSub{state: state, ch: make(chan any, 4)}
}

func (f *fakeSub) GetState() any { return f.state }

func (f *fakeSub) TriggerState() {
	f.mu.Lock()
	f.triggers++
	f.mu.Unlock()
}

func (f *fakeSub) PollState(ctx context.Context) <-chan any {
	out := make(chan any)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case value := <-f.ch:
				select {
				case out <- value:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

func (f *fakeSub) triggerCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.triggers
}

func testManager() *InfoManager {
	return &InfoManager{
		order: []string{"system", "auth", "meta", "extras", "health", "uptime", "node", "fan"},
		subs: map[string]Submanager{
			"system": newFakeSub(map[string]any{
				"kvmd":     map[string]any{"version": "1.2.3"},
				"platform": map[string]any{"type": "rpi"},
			}),
			"auth":   newFakeSub(map[string]any{"enabled": true}),
			"meta":   newFakeSub(nil),
			"extras": newFakeSub(nil),
			"health": newFakeSub(map[string]any{"temp": map[string]any{"cpu": 42.0}}),
			"uptime": newFakeSub(map[string]any{"total": 10}),
			"node":   newFakeSub(map[string]any{"host": "test-host"}),
			"fan":    newFakeSub(map[string]any{"monitored": false, "state": nil}),
		},
	}
}

func TestInfoManagerFieldsAndFiltering(t *testing.T) {
	manager := testManager()
	fields := manager.Fields()
	want := []string{"system", "auth", "meta", "extras", "health", "uptime", "node", "fan"}
	if len(fields) != len(want) {
		t.Fatalf("Fields() = %v, want %v", fields, want)
	}
	for i := range want {
		if fields[i] != want[i] {
			t.Fatalf("Fields()[%d] = %q, want %q", i, fields[i], want[i])
		}
	}

	state := manager.GetState([]string{"node", "auth", "node"})
	if len(state) != 2 {
		t.Fatalf("GetState() returned %d fields: %#v", len(state), state)
	}
	if _, ok := state["system"]; ok {
		t.Fatalf("GetState() returned an unrequested field: %#v", state)
	}
	if state["node"].(map[string]any)["host"] != "test-host" {
		t.Fatalf("unexpected node state: %#v", state["node"])
	}

	all := manager.GetState(nil)
	if len(all) != len(want) {
		t.Fatalf("GetState(nil) returned %d fields, want %d", len(all), len(want))
	}
}

func TestInfoManagerGetStateLegacy(t *testing.T) {
	manager := testManager()

	all := manager.GetStateLegacy(nil)
	if _, ok := all["hw"]; ok {
		t.Fatalf("legacy state without explicit hw must not contain hw: %#v", all)
	}
	if _, ok := all["health"]; !ok {
		t.Fatalf("legacy state without explicit hw must keep health: %#v", all)
	}

	state := manager.GetStateLegacy(append(manager.Fields(), "hw"))
	if _, ok := state["health"]; ok {
		t.Fatalf("legacy state must not contain top-level health: %#v", state)
	}
	system, ok := state["system"].(map[string]any)
	if !ok {
		t.Fatalf("legacy state has no system: %#v", state)
	}
	if _, ok := system["platform"]; ok {
		t.Fatalf("legacy system must not contain platform: %#v", system)
	}
	hw, ok := state["hw"].(map[string]any)
	if !ok {
		t.Fatalf("legacy state has no hw: %#v", state)
	}
	if _, ok := hw["health"]; !ok {
		t.Fatalf("legacy hw has no health: %#v", hw)
	}
	if hw["platform"] == nil {
		t.Fatalf("legacy hw has no platform: %#v", hw)
	}

	withoutSystem := manager.GetStateLegacy([]string{"hw"})
	if _, ok := withoutSystem["system"]; ok {
		t.Fatalf("legacy state must not contain implicit system: %#v", withoutSystem)
	}
	if _, ok := withoutSystem["hw"]; !ok {
		t.Fatalf("legacy state has no hw: %#v", withoutSystem)
	}

	filtered := manager.GetStateLegacy([]string{"system", "uptime"})
	if len(filtered) != 2 {
		t.Fatalf("legacy filtered state = %#v", filtered)
	}
	if _, ok := filtered["hw"]; ok {
		t.Fatalf("legacy filtered state must not contain hw: %#v", filtered)
	}
}

func TestInfoManagerTriggerState(t *testing.T) {
	manager := testManager()
	manager.TriggerState()
	for field, sub := range manager.subs {
		if got := sub.(*fakeSub).triggerCount(); got != 1 {
			t.Fatalf("trigger count for %q = %d, want 1", field, got)
		}
	}
}

func TestInfoManagerPollState(t *testing.T) {
	manager := testManager()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream := manager.PollState(ctx)
	manager.subs["system"].(*fakeSub).ch <- map[string]any{"kvmd": map[string]any{"version": "x"}}

	select {
	case update := <-stream:
		system, ok := update["system"].(map[string]any)
		if !ok {
			t.Fatalf("unexpected partial update: %#v", update)
		}
		if value := system["kvmd"].(map[string]any)["version"]; value != "x" {
			t.Fatalf("unexpected system state: %#v", system)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for a partial info update")
	}

	cancel()
	select {
	case _, ok := <-stream:
		if ok {
			// Drain any in-flight update and wait for the close.
			for range stream {
			}
		}
	case <-time.After(time.Second):
		t.Fatal("poll stream did not stop after cancellation")
	}
}
