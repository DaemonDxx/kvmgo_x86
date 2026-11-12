package ch9329

import (
	"fmt"
	"sync"

	"github.com/pikvm/pikvmgo/internal/keyboard"
)

// Keyboard keeps the CH9329 keyboard report state: modifier mask, up to six
// pressed USB key codes and LED state.
type Keyboard struct {
	mu         sync.Mutex
	mods       int
	activeKeys []int
	leds       map[string]bool
}

// NewKeyboard builds an empty keyboard state.
func NewKeyboard() *Keyboard {
	return &Keyboard{
		leds: map[string]bool{
			"num":    false,
			"caps":   false,
			"scroll": false,
		},
	}
}

// SetLeds updates LED flags from the CH9329 status byte:
// bit0 = NumLock, bit1 = CapsLock, bit2 = ScrollLock.
func (k *Keyboard) SetLeds(ledByte byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.leds["num"] = ledByte&1 != 0
	k.leds["caps"] = (ledByte>>1)&1 != 0
	k.leds["scroll"] = (ledByte>>2)&1 != 0
}

// Leds returns a copy of the current LED state.
func (k *Keyboard) Leds() map[string]bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := make(map[string]bool, len(k.leds))
	for name, value := range k.leds {
		out[name] = value
	}
	return out
}

// Reset clears modifier and pressed-key state.
func (k *Keyboard) Reset() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.mods = 0
	k.activeKeys = nil
}

// ProcessKey updates the keyboard state and returns a CH9329 keyboard report:
// [0x00, 0x02, 0x08, mods, 0x00, k1..k6].
func (k *Keyboard) ProcessKey(key int, state bool) ([]byte, error) {
	desc, ok := keyboard.KEYMAP[key]
	if !ok {
		return nil, fmt.Errorf("unknown evdev key code %d", key)
	}
	code := desc.USB.Code
	isMod := desc.USB.IsMod

	k.mu.Lock()
	defer k.mu.Unlock()

	if state {
		if isMod {
			k.mods |= code
		} else if len(k.activeKeys) < 6 && !containsInt(k.activeKeys, code) {
			k.activeKeys = append(k.activeKeys, code)
		}
	} else {
		if isMod {
			k.mods &^= code
		} else if idx := indexInt(k.activeKeys, code); idx >= 0 {
			k.activeKeys = append(k.activeKeys[:idx], k.activeKeys[idx+1:]...)
		}
	}

	cmd := []byte{0x00, 0x02, 0x08, byte(k.mods), 0x00, 0, 0, 0, 0, 0, 0}
	for i, code := range k.activeKeys {
		cmd[i+5] = byte(code)
	}
	return cmd, nil
}

func containsInt(values []int, value int) bool { return indexInt(values, value) >= 0 }

func indexInt(values []int, value int) int {
	for i, v := range values {
		if v == value {
			return i
		}
	}
	return -1
}
