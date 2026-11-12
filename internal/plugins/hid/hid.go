// Package hid is the Go reimplementation of kvmd/plugins/hid.
//
// It defines the common HID plugin interface and the shared Base
// implementation (jiggler, mouse deltas, event coalescing) used by concrete
// backends. The only backend implemented in this build is CH9329.
package hid

import (
	"context"
	"time"
)

// KeyEvent is a single key press or release in evdev terms.
type KeyEvent struct {
	Key   int
	State bool
}

// BaseHid is the common interface of HID plugins. It mirrors BaseHid from
// kvmd/plugins/hid/__init__.py.
type BaseHid interface {
	Start(ctx context.Context) error
	GetState() map[string]any
	TriggerState()
	PollState(ctx context.Context) <-chan map[string]any
	Reset() error
	Cleanup() error

	SetParams(keyboardOutput, mouseOutput *string, jiggler *bool) error
	SetConnected(connected bool)

	SendKeyEvent(key int, state, finish bool)
	SendKeyEvents(keys []KeyEvent, noIgnoreKeys bool, delay time.Duration)
	SendMouseButtonEvent(button int, state bool)
	SendMouseMoveEvent(toX, toY int)
	SendMouseRelativeEvent(deltaX, deltaY int)
	SendMouseRelativeEvents(deltas [][2]int, squash bool)
	SendMouseWheelEvent(deltaX, deltaY int)
	SendMouseWheelEvents(deltas [][2]int, squash bool)
	ClearEvents()

	SetJigglerActive(active bool)
	SetJigglerAbsolute(absolute bool)
	JigglerState() map[string]any
	GetInactivitySeconds() int
}
