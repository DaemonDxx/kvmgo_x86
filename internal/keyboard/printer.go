package keyboard

import "unicode"

// KeyEvent is an evdev key press or release.
type KeyEvent struct {
	Key   int
	State bool
}

// TextToKeyEvents converts printable text into evdev key events using a
// keymap symmap. It is a port of kvmd/keyboard/printer.py.
func TextToKeyEvents(text string, symmap *Symmap) []KeyEvent {
	events := make([]KeyEvent, 0, len(text)*4)
	shift := false
	altgr := false

	setShift := func(want bool) {
		if want == shift {
			return
		}
		events = append(events, KeyEvent{Key: KeyLeftShift, State: want})
		shift = want
	}
	setAltGR := func(want bool) {
		if want == altgr {
			return
		}
		events = append(events, KeyEvent{Key: KeyRightAlt, State: want})
		altgr = want
	}

	for _, r := range text {
		var entries []SymmapEntry
		switch r {
		case '\n':
			entries = []SymmapEntry{{Key: 28}} // KEY_ENTER
		case '\t':
			entries = []SymmapEntry{{Key: 15}} // KEY_TAB
		case ' ':
			entries = []SymmapEntry{{Key: 57}} // KEY_SPACE
		default:
			r = normalizePrintable(r)
			if r == 0 || !unicode.IsPrint(r) {
				continue
			}
			entries = symmap.LookupRune(r)
		}

		for _, entry := range entries {
			if entry.Mods&SymmapCtrl != 0 {
				// Ctrl combinations are not supported for text printing.
				continue
			}
			setShift(entry.Mods&SymmapShift != 0)
			setAltGR(entry.Mods&SymmapAltGR != 0)
			events = append(events,
				KeyEvent{Key: entry.Key, State: true},
				KeyEvent{Key: entry.Key, State: false},
			)
			break
		}
	}

	setShift(false)
	setAltGR(false)
	return events
}

func normalizePrintable(r rune) rune {
	switch r {
	case '\u201a', '\u2018', '\u2019': // ‚ ‘ ’
		return '\''
	case '\u201e', '\u201c', '\u201d': // „ “ ”
		return '"'
	case '\u2013': // short dash
		return '-'
	case '\u2014': // long dash: Python turns it into "--" and then fails
		return 0
	}
	return r
}
