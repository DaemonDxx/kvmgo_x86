// Package otg contains the configuration surface of the OTG MSD backend.
//
// The real OTG implementation is not part of this build yet. The options are
// still declared so `kvmd -m` can resolve and dump `kvmd.msd.type: otg`
// configurations.
package otg

import (
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// PluginOptions returns the OTG plugin options. It is the Go equivalent of
// Plugin.get_plugin_options() from kvmd/plugins/msd/otg/__init__.py.
func PluginOptions() config.Scheme {
	return config.Scheme{
		"remount_cmd": config.O([]string{
			"/usr/bin/sudo", "--non-interactive",
			"/usr/bin/kvmd-helper-otgmsd-remount", "{mode}",
		}, validators.Command),
	}
}
