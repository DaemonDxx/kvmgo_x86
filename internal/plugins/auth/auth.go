// Package auth is the Go reimplementation of kvmd/plugins/auth.
//
// It defines the common auth service interface and the registry used by the
// daemon. Only the htpasswd and forbidden backends are implemented in this
// build; the external network backends are scheduled for a later phase.
package auth

// BaseAuthService is the common interface of authentication plugins.
// It mirrors BaseAuthService from kvmd/plugins/auth/__init__.py.
type BaseAuthService interface {
	// PluginName returns the short plugin name ("htpasswd", "forbidden", ...).
	PluginName() string

	// Authorize checks the user name and password. Backends should return
	// false (and log the reason) instead of leaking internal errors.
	Authorize(user, passwd string) bool

	// Sysprep is called once before the daemon starts serving requests.
	Sysprep() error

	// Cleanup is called when the daemon is shutting down.
	Cleanup() error
}
