package keyboard

// X11 modifier keysyms. They are sent by RFB clients in regular KeyEvent
// messages and differ from evdev codes.
const (
	X11ShiftLeft  = 0xFFE1
	X11ShiftRight = 0xFFE2
	X11AltGR      = 0xFE03 // XK_ISO_Level3_Shift
	X11CtrlLeft   = 0xFFE3
	X11CtrlRight  = 0xFFE4
)

// Evdev modifier key codes (linux/input-event-codes.h).
const (
	KeyLeftShift  = 42
	KeyRightShift = 54
	KeyLeftAlt    = 56
	KeyRightAlt   = 100
	KeyLeftCtrl   = 29
	KeyRightCtrl  = 97
	KeyLeftMeta   = 125
	KeyRightMeta  = 126
)

var (
	Shifts = set(KeyLeftShift, KeyRightShift)
	Alts   = set(KeyLeftAlt, KeyRightAlt)
	Ctrl   = set(KeyLeftCtrl, KeyRightCtrl)
	Meta   = set(KeyLeftMeta, KeyRightMeta)
	// AllModifiers is the union of all modifier keys.
	AllModifiers = set(
		KeyLeftShift, KeyRightShift,
		KeyLeftAlt, KeyRightAlt,
		KeyLeftCtrl, KeyRightCtrl,
		KeyLeftMeta, KeyRightMeta,
	)
)

func set(codes ...int) map[int]struct{} {
	m := make(map[int]struct{}, len(codes))
	for _, c := range codes {
		m[c] = struct{}{}
	}
	return m
}
