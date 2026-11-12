// Package registry selects an MSD plugin by its configured type.
package registry

import (
	"fmt"
	"log/slog"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/msd"
	"github.com/pikvm/pikvmgo/internal/plugins/msd/disabled"
	"github.com/pikvm/pikvmgo/internal/plugins/msd/otg"
)

// Options returns the dynamic configuration options for an MSD plugin type.
// Types that exist in the Python tree but are not implemented in this build
// still contribute their options, so configuration dumps keep working.
func Options(section, name string) (config.Scheme, error) {
	if section != "msd" {
		return nil, fmt.Errorf("Unknown plugin '%s/%s'", section, name)
	}
	switch name {
	case "disabled":
		return disabled.PluginOptions(), nil
	case "otg":
		return otg.PluginOptions(), nil
	default:
		return nil, fmt.Errorf("Unknown plugin 'msd/%s'", name)
	}
}

// New constructs the MSD plugin for the given config section.
func New(c *config.Section, logger *slog.Logger) (msd.BaseMsd, error) {
	name := ""
	if c != nil {
		name = c.String("type")
	}
	switch name {
	case "disabled":
		return disabled.New(c), nil
	case "otg":
		return nil, fmt.Errorf("MSD plugin 'msd/%s' is not implemented in this build", name)
	default:
		return nil, fmt.Errorf("Unknown plugin 'msd/%s'", name)
	}
}
