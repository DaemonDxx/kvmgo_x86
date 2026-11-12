// Package mouse mirrors kvmd/mouse.py ranges and button mapping.
package mouse

import (
	"errors"

	"github.com/pikvm/pikvmgo/internal/tools"
)

const (
	RangeMin = -32768
	RangeMax = 32767

	DeltaMin = -127
	DeltaMax = 127
)

// Evdev button codes (linux/input-event-codes.h).
const (
	BtnLeft    = 0x110
	BtnRight   = 0x111
	BtnMiddle  = 0x112
	BtnBack    = 0x116
	BtnForward = 0x115
)

// MouseToEvdev maps web mouse button names to evdev codes.
var MouseToEvdev = map[string]int{
	"left":   BtnLeft,
	"right":  BtnRight,
	"middle": BtnMiddle,
	"up":     BtnBack,
	"down":   BtnForward,
}

// Remap maps a value within [RangeMin,RangeMax] to [outMin,outMax].
func Remap(value, outMin, outMax int) int {
	return tools.Remap(value, RangeMin, RangeMax, outMin, outMax)
}

// Normalize clamps a value into the absolute mouse range.
func Normalize(value int) int {
	if value < RangeMin {
		return RangeMin
	}
	if value > RangeMax {
		return RangeMax
	}
	return value
}

// NormalizeDelta clamps a value into the relative mouse delta range.
func NormalizeDelta(value int) int {
	if value < DeltaMin {
		return DeltaMin
	}
	if value > DeltaMax {
		return DeltaMax
	}
	return value
}

// ErrUnknownButton is returned for an unknown mouse button name.
var ErrUnknownButton = errors.New("unknown mouse button")
