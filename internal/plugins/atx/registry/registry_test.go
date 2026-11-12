package registry

import (
	"strings"
	"testing"
)

func TestOptions(t *testing.T) {
	options, err := Options("atx", "disabled")
	if err != nil {
		t.Fatalf("Options(disabled) error: %v", err)
	}
	if len(options) != 0 {
		t.Fatalf("disabled options = %#v, want empty", options)
	}

	options, err = Options("atx", "gpio")
	if err != nil {
		t.Fatalf("Options(gpio) error: %v", err)
	}
	for _, key := range []string{
		"device",
		"power_led_pin",
		"hdd_led_pin",
		"power_switch_pin",
		"reset_switch_pin",
		"click_delay",
		"long_click_delay",
	} {
		if _, ok := options[key]; !ok {
			t.Fatalf("gpio options have no %q: %#v", key, options)
		}
	}

	if _, err := Options("hid", "gpio"); err == nil || !strings.Contains(err.Error(), "Unknown plugin 'hid/gpio'") {
		t.Fatalf("Options(hid/gpio) error = %v", err)
	}
}

func TestNew(t *testing.T) {
	plugin, err := New(nil, nil)
	if err == nil || plugin != nil {
		t.Fatalf("New(nil) = %v, %v", plugin, err)
	}
	if !strings.Contains(err.Error(), "Unknown plugin 'atx/'") {
		t.Fatalf("New(nil) error = %v", err)
	}
}
