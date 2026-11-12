package disabled

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/plugins/msd"
)

func TestPluginStateAndOperations(t *testing.T) {
	plugin := New(nil)

	want := map[string]any{
		"enabled": false,
		"online":  false,
		"busy":    false,
		"storage": nil,
		"drive":   nil,
	}
	if got := plugin.GetState(); !reflect.DeepEqual(got, want) {
		t.Fatalf("GetState() = %#v, want %#v", got, want)
	}

	operations := map[string]func() error{
		"Reset":        plugin.Reset,
		"SetParams":    func() error { return plugin.SetParams(msd.SetParams{}) },
		"SetConnected": func() error { return plugin.SetConnected(true) },
		"Remove":       func() error { return plugin.Remove("test.img") },
	}
	for name, operation := range operations {
		err := operation()
		var disabled *msd.MsdDisabledError
		if !errors.As(err, &disabled) {
			t.Fatalf("%s() error = %v, want MsdDisabledError", name, err)
		}
		if got := err.Error(); got != "MSD is disabled" {
			t.Fatalf("%s() error message = %q", name, got)
		}
		if got := disabled.ErrorName(); got != "MsdDisabledError" {
			t.Fatalf("%s() error name = %q", name, got)
		}
		if got := disabled.StatusCode(); got != 400 {
			t.Fatalf("%s() status = %d", name, got)
		}
	}

	if _, err := plugin.ReadImage("test.img"); !errors.As(err, new(*msd.MsdDisabledError)) {
		t.Fatalf("ReadImage() error = %v", err)
	}
	if _, err := plugin.WriteImage("test.img", 10, false, false); !errors.As(err, new(*msd.MsdDisabledError)) {
		t.Fatalf("WriteImage() error = %v", err)
	}
}

func TestPluginPollState(t *testing.T) {
	plugin := New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	states := plugin.PollState(ctx)
	select {
	case state := <-states:
		t.Fatalf("unexpected state before trigger: %#v", state)
	case <-time.After(20 * time.Millisecond):
	}

	plugin.TriggerState()
	select {
	case state := <-states:
		if got := state["enabled"]; got != false {
			t.Fatalf("enabled = %v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no state after trigger")
	}

	cancel()
	select {
	case _, ok := <-states:
		if ok {
			t.Fatal("state channel must be closed after cancel")
		}
	case <-time.After(time.Second):
		t.Fatal("state channel was not closed")
	}
}
