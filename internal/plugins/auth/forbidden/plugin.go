// Package forbidden implements an auth backend that rejects every login.
package forbidden

import (
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/auth"
)

// PluginOptions returns the forbidden plugin options (none).
func PluginOptions() config.Scheme { return config.Scheme{} }

// Plugin always denies authorization.
type Plugin struct{}

// New builds the forbidden backend.
func New() *Plugin { return &Plugin{} }

// PluginName implements auth.BaseAuthService.
func (p *Plugin) PluginName() string { return "forbidden" }

// Authorize implements auth.BaseAuthService.
func (p *Plugin) Authorize(string, string) bool { return false }

// Sysprep implements auth.BaseAuthService.
func (p *Plugin) Sysprep() error { return nil }

// Cleanup implements auth.BaseAuthService.
func (p *Plugin) Cleanup() error { return nil }

var _ auth.BaseAuthService = (*Plugin)(nil)
