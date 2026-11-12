package kvmd

import (
	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
)

// textToKeyEvents converts printable text to evdev key events using a minimal
// built-in US layout. It is intentionally small: the full X11 keymap parser is
// outside the scope of the HID step.
func textToKeyEvents(text string) []hid.KeyEvent {
	events := make([]hid.KeyEvent, 0, len(text)*4)
	shift := false
	setShift := func(want bool) {
		if want == shift {
			return
		}
		state := want
		events = append(events, hid.KeyEvent{Key: keyboard.KeyLeftShift, State: state})
		shift = want
	}

	for _, r := range text {
		name, needShift, ok := printKeyForRune(r)
		if !ok {
			continue
		}
		code, ok := keyboard.WEB_TO_EVDEV[name]
		if !ok {
			continue
		}
		setShift(needShift)
		events = append(events,
			hid.KeyEvent{Key: code, State: true},
			hid.KeyEvent{Key: code, State: false},
		)
	}
	setShift(false)
	return events
}

func printKeyForRune(r rune) (string, bool, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return "Key" + string(r-'a'+'A'), false, true
	case r >= 'A' && r <= 'Z':
		return "Key" + string(r), true, true
	case r >= '0' && r <= '9':
		return "Digit" + string(r), false, true
	case r == ' ':
		return "Space", false, true
	case r == '\n':
		return "Enter", false, true
	case r == '\t':
		return "Tab", false, true
	}

	if index := indexRune("!@#$%^&*()", r); index >= 0 {
		return "Digit" + string(rune('1'+index)), true, true
	}
	if name, ok := printPlainKeys[r]; ok {
		return name, false, true
	}
	if name, ok := printShiftedKeys[r]; ok {
		return name, true, true
	}
	return "", false, false
}

var printPlainKeys = map[rune]string{
	'`':  "Backquote",
	'-':  "Minus",
	'=':  "Equal",
	'[':  "BracketLeft",
	']':  "BracketRight",
	'\\': "Backslash",
	';':  "Semicolon",
	'\'': "Quote",
	',':  "Comma",
	'.':  "Period",
	'/':  "Slash",
}

var printShiftedKeys = map[rune]string{
	'~': "Backquote",
	'_': "Minus",
	'+': "Equal",
	'{': "BracketLeft",
	'}': "BracketRight",
	'|': "Backslash",
	':': "Semicolon",
	'"': "Quote",
	'<': "Comma",
	'>': "Period",
	'?': "Slash",
}

func indexRune(s string, r rune) int {
	for i, value := range s {
		if value == r {
			return i
		}
	}
	return -1
}
