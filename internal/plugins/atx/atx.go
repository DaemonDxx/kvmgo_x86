// Package atx is the Go reimplementation of kvmd/plugins/atx.
//
// It defines the common ATX plugin interface and the errors shared by all
// backends. The only backend implemented in this build is "disabled"; the
// "gpio" backend contributes its configuration options so config dumps keep
// working, but it cannot be started yet.
package atx

import "context"

// BaseAtx is the common interface of ATX plugins. It mirrors BaseAtx from
// kvmd/plugins/atx/__init__.py.
type BaseAtx interface {
	Start(ctx context.Context) error
	GetState() map[string]any
	TriggerState()
	PollState(ctx context.Context) <-chan map[string]any
	Cleanup() error

	PowerOn(wait bool) error
	PowerOff(wait bool) error
	PowerOffHard(wait bool) error
	PowerResetHard(wait bool) error

	ClickPower(wait bool) error
	ClickPowerLong(wait bool) error
	ClickReset(wait bool) error
}

// AtxDisabledError is returned when an operation is requested from the
// disabled backend. It maps to HTTP 400.
type AtxDisabledError struct{}

func (e *AtxDisabledError) Error() string { return "ATX is disabled" }

// ErrorName matches the Python exception class name.
func (e *AtxDisabledError) ErrorName() string { return "AtxDisabledError" }

// StatusCode maps the error to the Python HTTP status.
func (e *AtxDisabledError) StatusCode() int { return 400 }

// AtxIsBusyError is returned when another operation is already running on the
// same ATX channel. It maps to HTTP 409.
type AtxIsBusyError struct{}

func (e *AtxIsBusyError) Error() string {
	return "Performing another ATX operation, please try again later"
}

// ErrorName matches the Python exception class name.
func (e *AtxIsBusyError) ErrorName() string { return "AtxIsBusyError" }

// StatusCode maps the error to the Python HTTP status.
func (e *AtxIsBusyError) StatusCode() int { return 409 }
