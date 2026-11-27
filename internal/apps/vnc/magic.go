package vnc

import (
	"time"

	"github.com/pikvm/pikvmgo/internal/keyboard"
)

const (
	magicTimeout = 2 * time.Second
	magicTrigger = 2
)

// magicHandler implements the Alt+Alt+<key> shortcut used by the Python VNC
// daemon. Only clipboard printing is supported in this stage; the multi-port
// switch shortcuts are intentionally out of scope.
type magicHandler struct {
	onKey            func(key int, state bool)
	onClipboardPrint func()

	taps int
	ts   time.Time
}

func newMagicHandler(onKey func(int, bool), onClipboardPrint func()) *magicHandler {
	return &magicHandler{onKey: onKey, onClipboardPrint: onClipboardPrint}
}

func (m *magicHandler) reset() {
	m.taps = 0
	m.ts = time.Time{}
}

func (m *magicHandler) handleKey(key int, state bool) {
	if !m.ts.IsZero() && time.Since(m.ts) > magicTimeout {
		m.reset()
	}

	if key == keyboard.KeyLeftAlt {
		if !state {
			m.taps++
			m.ts = time.Now()
		}
		m.onKey(key, state)
		return
	}

	if state {
		// Any non-Alt key press resets the sequence (Python's MagicHandler
		// clears taps/ts on every non-Alt keydown, triggering or not).
		taps := m.taps
		m.reset()
		if taps >= magicTrigger && key == keyboard.EvdevNames["KEY_P"] && m.onClipboardPrint != nil {
			m.onClipboardPrint()
			return
		}
	}

	m.onKey(key, state)
}
