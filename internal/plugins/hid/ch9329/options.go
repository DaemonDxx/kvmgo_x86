package ch9329

import (
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// PluginOptions returns the CH9329 plugin options, including the shared HID
// options. It is the Go equivalent of Plugin.get_plugin_options().
func PluginOptions() config.Scheme {
	options := hid.BaseOptions()
	options["device"] = config.O("/dev/kvmd-hid", validators.AbsPath)
	options["speed"] = config.O(9600, validators.TTYSpeed)
	options["read_timeout"] = config.O(0.3, validators.FloatF01)
	return options
}
