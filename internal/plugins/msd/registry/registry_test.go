package registry

import (
	"strings"
	"testing"
)

func TestOptions(t *testing.T) {
	options, err := Options("msd", "disabled")
	if err != nil {
		t.Fatalf("Options(disabled) error: %v", err)
	}
	if len(options) != 0 {
		t.Fatalf("disabled options = %#v, want empty", options)
	}

	options, err = Options("msd", "otg")
	if err != nil {
		t.Fatalf("Options(otg) error: %v", err)
	}
	if _, ok := options["remount_cmd"]; !ok {
		t.Fatalf("otg options have no remount_cmd: %#v", options)
	}

	if _, err := Options("atx", "otg"); err == nil || !strings.Contains(err.Error(), "Unknown plugin 'atx/otg'") {
		t.Fatalf("Options(atx/otg) error = %v", err)
	}
}

func TestNew(t *testing.T) {
	plugin, err := New(nil, nil)
	if err == nil || plugin != nil {
		t.Fatalf("New(nil) = %v, %v", plugin, err)
	}
	if !strings.Contains(err.Error(), "Unknown plugin 'msd/'") {
		t.Fatalf("New(nil) error = %v", err)
	}
}
