package disabled

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/plugins/atx"
)

func TestPluginStateAndOperations(t *testing.T) {
	plugin := New(nil)

	want := map[string]any{
		"enabled": false,
		"busy":    false,
		"acts": map[string]any{
			"power": false,
			"reset": false,
		},
		"leds": map[string]any{
			"power": false,
			"hdd":   false,
		},
	}
	if got := plugin.GetState(); !reflect.DeepEqual(got, want) {
		t.Fatalf("GetState() = %#v, want %#v", got, want)
	}

	operations := map[string]func(bool) error{
		"PowerOn":        plugin.PowerOn,
		"PowerOff":       plugin.PowerOff,
		"PowerOffHard":   plugin.PowerOffHard,
		"PowerResetHard": plugin.PowerResetHard,
		"ClickPower":     plugin.ClickPower,
		"ClickPowerLong": plugin.ClickPowerLong,
		"ClickReset":     plugin.ClickReset,
	}
	for name, operation := range operations {
		err := operation(true)
		var disabled *atx.AtxDisabledError
		if !errors.As(err, &disabled) {
			t.Fatalf("%s() error = %v, want AtxDisabledError", name, err)
		}
		if got := err.Error(); got != "ATX is disabled" {
			t.Fatalf("%s() error message = %q", name, got)
		}
		if got := disabled.ErrorName(); got != "AtxDisabledError" {
			t.Fatalf("%s() error name = %q", name, got)
		}
		if got := disabled.StatusCode(); got != 400 {
			t.Fatalf("%s() status = %d", name, got)
		}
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
