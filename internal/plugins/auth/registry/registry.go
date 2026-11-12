// Package registry selects an auth plugin by its configured type.
package registry

import (
	"fmt"
	"log/slog"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/auth"
	"github.com/pikvm/pikvmgo/internal/plugins/auth/forbidden"
	"github.com/pikvm/pikvmgo/internal/plugins/auth/htpasswd"
)

// Options returns the dynamic configuration options for an auth plugin type.
func Options(section, name string) (config.Scheme, error) {
	if section != "auth" {
		return nil, fmt.Errorf("Unknown plugin '%s/%s'", section, name)
	}
	switch name {
	case "htpasswd":
		return htpasswd.PluginOptions(), nil
	case "forbidden":
		return forbidden.PluginOptions(), nil
	case "http", "ldap", "pam", "radius", "onetime":
		return nil, fmt.Errorf("Auth plugin 'auth/%s' is not implemented in this build", name)
	default:
		return nil, fmt.Errorf("Unknown plugin 'auth/%s'", name)
	}
}

// New constructs the auth service for the given config section.
func New(c *config.Section, logger *slog.Logger) (auth.BaseAuthService, error) {
	name := ""
	if c != nil {
		name = c.String("type")
	}
	switch name {
	case "", "htpasswd":
		return htpasswd.New(c, logger), nil
	case "forbidden":
		return forbidden.New(), nil
	case "http", "ldap", "pam", "radius", "onetime":
		return nil, fmt.Errorf("Auth plugin 'auth/%s' is not implemented in this build", name)
	default:
		return nil, fmt.Errorf("Unknown plugin 'auth/%s'", name)
	}
}
