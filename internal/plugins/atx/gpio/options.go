// Package gpio contains the configuration surface of the GPIO ATX backend.
//
// The real libgpiod implementation is not part of this build yet. The options
// are still declared so `kvmd -m` can resolve and dump `kvmd.atx.type: gpio`
// configurations.
package gpio

import (
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// PluginOptions returns the GPIO plugin options. It is the Go equivalent of
// Plugin.get_plugin_options() from kvmd/plugins/atx/gpio.py.
func PluginOptions() config.Scheme {
	return config.Scheme{
		"device": config.O("/dev/kvmd-gpio", validators.AbsPath),

		"power_led_pin":      config.O(24, validators.GPIOPin),
		"power_led_inverted": config.O(false, validators.Bool),
		"power_led_debounce": config.O(0.1, validators.FloatF0),

		"hdd_led_pin":      config.O(22, validators.GPIOPin),
		"hdd_led_inverted": config.O(false, validators.Bool),
		"hdd_led_debounce": config.O(0.1, validators.FloatF0),

		"power_switch_pin": config.O(23, validators.GPIOPin),
		"reset_switch_pin": config.O(27, validators.GPIOPin),
		"click_delay":      config.O(0.1, validators.FloatF01),
		"long_click_delay": config.O(5.5, validators.FloatF01),
	}
}
