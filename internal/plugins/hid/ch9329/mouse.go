package ch9329

import (
	"math"
	"sync"

	"github.com/pikvm/pikvmgo/internal/mouse"
)

// Mouse is the CH9329 mouse state (buttons, absolute position, relative
// deltas and wheel).
type Mouse struct {
	mu       sync.Mutex
	absolute bool
	buttons  int
	toX      uint16
	toY      uint16
	deltaX   byte
	deltaY   byte
	wheelY   byte
}

// NewMouse creates a mouse in absolute mode, matching the Python default.
func NewMouse() *Mouse {
	return &Mouse{absolute: true}
}

// SetAbsolute switches between absolute and relative output modes.
func (m *Mouse) SetAbsolute(absolute bool) {
	m.mu.Lock()
	m.absolute = absolute
	m.mu.Unlock()
}

// IsAbsolute reports the current output mode.
func (m *Mouse) IsAbsolute() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.absolute
}

// Reset clears buttons, position, deltas and wheel, keeping the output mode.
func (m *Mouse) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.buttons = 0
	m.toX = 0
	m.toY = 0
	m.deltaX = 0
	m.deltaY = 0
	m.wheelY = 0
}

// ProcessButton updates the button mask and returns a mouse report.
func (m *Mouse) ProcessButton(button int, state bool) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()

	code := 0x00
	switch button {
	case mouse.BtnLeft:
		code = 0x01
	case mouse.BtnRight:
		code = 0x02
	case mouse.BtnMiddle:
		code = 0x04
	case mouse.BtnBack:
		code = 0x08
	case mouse.BtnForward:
		code = 0x10
	}
	if code != 0 {
		if state {
			m.buttons |= code
		} else {
			m.buttons &^= code
		}
	}
	m.wheelY = 0
	if !m.absolute {
		return m.makeRelativeCmd()
	}
	return m.makeAbsoluteCmd()
}

// ProcessMove updates the absolute position and returns an absolute report.
func (m *Mouse) ProcessMove(toX, toY int) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.toX = fixAbsolute(toX)
	m.toY = fixAbsolute(toY)
	m.wheelY = 0
	return m.makeAbsoluteCmd()
}

// ProcessWheel updates the wheel delta and returns a mouse report.
func (m *Mouse) ProcessWheel(deltaX, deltaY int) []byte {
	_ = deltaX
	m.mu.Lock()
	defer m.mu.Unlock()
	deltaY = mouse.NormalizeDelta(deltaY)
	switch {
	case deltaY > 0:
		m.wheelY = 0x01
	case deltaY < 0:
		m.wheelY = 0xFF
	default:
		m.wheelY = 0x00
	}
	if !m.absolute {
		return m.makeRelativeCmd()
	}
	return m.makeAbsoluteCmd()
}

// ProcessRelative updates relative deltas and returns a relative report. The
// movement is sent only once: the next button/wheel report contains zeroes.
func (m *Mouse) ProcessRelative(deltaX, deltaY int) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deltaX = fixRelative(deltaX)
	m.deltaY = fixRelative(deltaY)
	m.wheelY = 0
	return m.makeRelativeCmd()
}

func (m *Mouse) makeAbsoluteCmd() []byte {
	return []byte{
		0x00, 0x04, 0x07, 0x02,
		byte(m.buttons),
		byte(m.toX & 0xFF), byte(m.toX >> 8),
		byte(m.toY & 0xFF), byte(m.toY >> 8),
		m.wheelY,
	}
}

func (m *Mouse) makeRelativeCmd() []byte {
	cmd := []byte{
		0x00, 0x05, 0x05, 0x01,
		byte(m.buttons),
		m.deltaX, m.deltaY,
		m.wheelY,
	}
	m.deltaX = 0
	m.deltaY = 0
	return cmd
}

func fixAbsolute(value int) uint16 {
	value = mouse.Normalize(value)
	fixed := int(math.Ceil(float64(mouse.Remap(value, 0, mouse.RangeMax)) / 8))
	return uint16(fixed)
}

func fixRelative(value int) byte {
	value = mouse.NormalizeDelta(value)
	if value >= 0 {
		value = int(math.Ceil(float64(value) / 3))
	} else {
		value = -int(math.Ceil(float64(-value) / 3))
	}
	return byte(value & 0xFF)
}
