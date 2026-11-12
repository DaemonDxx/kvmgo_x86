// Package registry selects an ATX plugin by its configured type.
package registry

import (
	"fmt"
	"log/slog"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/atx"
	"github.com/pikvm/pikvmgo/internal/plugins/atx/disabled"
	"github.com/pikvm/pikvmgo/internal/plugins/atx/gpio"
)

// Options returns the dynamic configuration options for an ATX plugin type.
// Types that exist in the Python tree but are not implemented in this build
// still contribute their options, so configuration dumps keep working.
func Options(section, name string) (config.Scheme, error) {
	if section != "atx" {
		return nil, fmt.Errorf("Unknown plugin '%s/%s'", section, name)
	}
	switch name {
	case "disabled":
		return disabled.PluginOptions(), nil
	case "gpio":
		return gpio.PluginOptions(), nil
	default:
		return nil, fmt.Errorf("Unknown plugin 'atx/%s'", name)
	}
}

// New constructs the ATX plugin for the given config section.
func New(c *config.Section, logger *slog.Logger) (atx.BaseAtx, error) {
	name := ""
	if c != nil {
		name = c.String("type")
	}
	switch name {
	case "disabled":
		return disabled.New(c), nil
	case "gpio":
		return nil, fmt.Errorf("ATX plugin 'atx/%s' is not implemented in this build", name)
	default:
		return nil, fmt.Errorf("Unknown plugin 'atx/%s'", name)
	}
}
