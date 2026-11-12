package validators

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/mouse"
)

// --- HID ---

// HIDKeyboardOutput is valid_hid_keyboard_output.
func HIDKeyboardOutput(arg any) (any, error) {
	return checkStringInList(arg, "Keyboard output", []string{"usb", "ps2", "disabled"}, true)
}

// HIDMouseOutput is valid_hid_mouse_output.
func HIDMouseOutput(arg any) (any, error) {
	return checkStringInList(arg, "Mouse output", []string{"usb", "usb_win98", "usb_rel", "ps2", "disabled"}, true)
}

// HIDKey is valid_hid_key: exact match against web key names.
func HIDKey(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "Keyboard key")
	}
	if _, ok := keyboard.WEB_TO_EVDEV[s.(string)]; !ok {
		return nil, RaiseError(arg, "Keyboard key")
	}
	return s, nil
}

// HIDMouseMove is valid_hid_mouse_move.
func HIDMouseMove(arg any) (any, error) {
	n, err := number(arg, nil, nil, true, "Mouse move")
	if err != nil {
		return nil, err
	}
	return mouse.Normalize(n.(int)), nil
}

// HIDMouseButton is valid_hid_mouse_button.
func HIDMouseButton(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "Mouse button")
	}
	if _, ok := mouse.MouseToEvdev[s.(string)]; !ok {
		return nil, RaiseError(arg, "Mouse button")
	}
	return s, nil
}

// HIDMouseDelta is valid_hid_mouse_delta.
func HIDMouseDelta(arg any) (any, error) {
	n, err := number(arg, nil, nil, true, "Mouse delta")
	if err != nil {
		return nil, err
	}
	return mouse.NormalizeDelta(n.(int)), nil
}

// --- user GPIO ---

var (
	ugpioDriverRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)
	ugpioChannelRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]*$`)
)

// UGPIOViewTitle is valid_ugpio_view_title.
func UGPIOViewTitle(arg any) (any, error) {
	switch v := arg.(type) {
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = fmt.Sprintf("%v", item)
		}
		return out, nil
	case []string:
		return v, nil
	default:
		if arg == nil {
			return "", nil
		}
		return fmt.Sprintf("%v", arg), nil
	}
}

// UGPIOViewTable is valid_ugpio_view_table.
func UGPIOViewTable(arg any) (any, error) {
	rows, ok := arg.([]any)
	if !ok {
		return nil, RaiseError("<skipped>", "GPIO view table")
	}
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		items, ok := row.([]any)
		if !ok {
			return nil, RaiseError("<skipped>", "GPIO view table")
		}
		cells := make([]any, len(items))
		for i, c := range items {
			cells[i] = fmt.Sprintf("%v", c)
		}
		out = append(out, cells)
	}
	return out, nil
}

// UGPIOChannel is valid_ugpio_channel.
func UGPIOChannel(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "GPIO channel")
	}
	v := s.(string)
	if !ugpioChannelRe.MatchString(v) || len(v) > 255 {
		return nil, RaiseError(arg, "GPIO channel")
	}
	return v, nil
}

// UGPIOViewChannel validates a channel name.
func UGPIOViewChannel(arg any) (any, error) { return UGPIOChannel(arg) }

// UGPIOViewDriver validates a driver name.
func UGPIOViewDriver(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, RaiseError(arg, "GPIO driver")
	}
	v := s.(string)
	if !ugpioDriverRe.MatchString(v) || len(v) > 255 {
		return nil, RaiseError(arg, "GPIO driver")
	}
	return v, nil
}

// UGPIOViewMode validates a pin mode against the given variants.
func UGPIOViewMode(variants []string) Coercer {
	return func(arg any) (any, error) {
		return checkStringInList(arg, "GPIO driver's pin mode", variants, true)
	}
}

// --- switch ---

var (
	edidIDRe    = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	edidDataRe  = regexp.MustCompile(`(?i)^([0-9a-f]{256}|[0-9a-f]{512})$`)
	switchColor = regexp.MustCompile(`(?i)^[0-9a-f]{6}:[0-9a-f]{2}:[0-9a-f]{4}$`)
)

// SwitchPortName is valid_switch_port_name.
func SwitchPortName(arg any) (any, error) {
	s, err := StrippedString(arg)
	if err != nil {
		return nil, err
	}
	v := filterPrintable(s.(string), " ", 255)
	v = strings.Join(strings.Fields(v), " ")
	return strings.TrimSpace(v), nil
}

// SwitchEdidID is valid_switch_edid_id.
func SwitchEdidID(allowDefault bool) Coercer {
	return func(arg any) (any, error) {
		s, err := StrippedString(arg)
		if err != nil {
			return nil, err
		}
		v := strings.ToLower(s.(string))
		if allowDefault && v == "default" {
			return v, nil
		}
		if !edidIDRe.MatchString(v) {
			return nil, RaiseError(arg, "switch EDID ID")
		}
		return v, nil
	}
}

// SwitchEdidData is valid_switch_edid_data.
func SwitchEdidData(arg any) (any, error) {
	s, err := StrippedString(arg)
	if err != nil {
		return nil, err
	}
	v := strings.ReplaceAll(s.(string), " ", "")
	if !edidDataRe.MatchString(v) {
		return nil, RaiseError(arg, "switch EDID data")
	}
	return strings.ToUpper(v), nil
}

// SwitchColor is valid_switch_color.
func SwitchColor(allowDefault bool) Coercer {
	return func(arg any) (any, error) {
		s, err := StrippedString(arg)
		if err != nil {
			return nil, err
		}
		v := strings.ToUpper(s.(string))
		if allowDefault && v == "DEFAULT" {
			return "default", nil
		}
		if !switchColor.MatchString(v) {
			return nil, RaiseError(arg, "switch color")
		}
		return v, nil
	}
}

// SwitchAtxClickDelay is valid_switch_atx_click_delay.
func SwitchAtxClickDelay(arg any) (any, error) {
	return number(arg, fptr(0), fptr(10), false, "switch ATX click delay")
}
