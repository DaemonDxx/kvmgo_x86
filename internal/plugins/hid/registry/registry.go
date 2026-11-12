// Package registry selects a HID plugin by its configured type.
package registry

import (
	"fmt"
	"log/slog"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
	"github.com/pikvm/pikvmgo/internal/plugins/hid/ch9329"
)

// Options returns the dynamic configuration options for a HID plugin type.
// Types that exist in the Python tree but are not implemented in this build
// still contribute the common HID options, so configuration dumps keep working.
func Options(section, name string) (config.Scheme, error) {
	if section != "hid" {
		return nil, fmt.Errorf("Unknown plugin '%s/%s'", section, name)
	}
	switch name {
	case "ch9329":
		return ch9329.PluginOptions(), nil
	case "serial", "otg", "bt", "spi", "_mcu":
		return hid.BaseOptions(), nil
	default:
		return nil, fmt.Errorf("Unknown plugin '%s/%s'", section, name)
	}
}

// New constructs the HID plugin for the given config section.
func New(c *config.Section, logger *slog.Logger) (hid.BaseHid, error) {
	name := ""
	if c != nil {
		name = c.String("type")
	}
	switch name {
	case "ch9329":
		return ch9329.NewWithLogger(c, logger), nil
	case "serial", "otg", "bt", "spi":
		return nil, fmt.Errorf("HID plugin 'hid/%s' is not implemented in this build", name)
	default:
		return nil, fmt.Errorf("Unknown plugin 'hid/%s'", name)
	}
}
