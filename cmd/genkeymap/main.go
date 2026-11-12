// Command genkeymap generates internal/keyboard/mappings.go from keymap.csv.
//
// It is the Go replacement for the Python genmap.py + Mako template.
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"go/format"
	"os"
	"sort"
	"strconv"
	"strings"
)

// evdevCodes maps Linux evdev key names to numeric codes
// (linux/input-event-codes.h). Only names present in keymap.csv are listed.
var evdevCodes = map[string]int{
	"KEY_0": 11, "KEY_1": 2, "KEY_102ND": 86, "KEY_2": 3, "KEY_3": 4, "KEY_4": 5,
	"KEY_5": 6, "KEY_6": 7, "KEY_7": 8, "KEY_8": 9, "KEY_9": 10,
	"KEY_A": 30, "KEY_APOSTROPHE": 40, "KEY_B": 48, "KEY_BACKSLASH": 43,
	"KEY_BACKSPACE": 14, "KEY_C": 46, "KEY_CAPSLOCK": 58, "KEY_COMMA": 51,
	"KEY_CONTEXT_MENU": 127, "KEY_D": 32, "KEY_DELETE": 111, "KEY_DOT": 52,
	"KEY_DOWN": 108, "KEY_E": 18, "KEY_END": 107, "KEY_ENTER": 28,
	"KEY_EQUAL": 13, "KEY_ESC": 1, "KEY_F": 33,
	"KEY_F1": 59, "KEY_F2": 60, "KEY_F3": 61, "KEY_F4": 62, "KEY_F5": 63,
	"KEY_F6": 64, "KEY_F7": 65, "KEY_F8": 66, "KEY_F9": 67, "KEY_F10": 68,
	"KEY_F11": 87, "KEY_F12": 88, "KEY_F13": 183, "KEY_F14": 184, "KEY_F15": 185,
	"KEY_F16": 186, "KEY_F17": 187, "KEY_F18": 188, "KEY_F19": 189, "KEY_F20": 190,
	"KEY_F21": 191, "KEY_F22": 192, "KEY_F23": 193, "KEY_F24": 194,
	"KEY_G": 34, "KEY_GRAVE": 41, "KEY_H": 35, "KEY_HENKAN": 92, "KEY_HOME": 102,
	"KEY_I": 23, "KEY_INSERT": 110, "KEY_J": 36, "KEY_K": 37, "KEY_KATAKANA": 90,
	"KEY_KP0": 82, "KEY_KP1": 79, "KEY_KP2": 80, "KEY_KP3": 81, "KEY_KP4": 75,
	"KEY_KP5": 76, "KEY_KP6": 77, "KEY_KP7": 71, "KEY_KP8": 72, "KEY_KP9": 73,
	"KEY_KPASTERISK": 55, "KEY_KPDOT": 83, "KEY_KPENTER": 96, "KEY_KPMINUS": 74,
	"KEY_KPPLUS": 78, "KEY_KPSLASH": 98,
	"KEY_L": 38, "KEY_LEFT": 105, "KEY_LEFTALT": 56, "KEY_LEFTBRACE": 26,
	"KEY_LEFTCTRL": 29, "KEY_LEFTMETA": 125, "KEY_LEFTSHIFT": 42,
	"KEY_M": 50, "KEY_MINUS": 12, "KEY_MUHENKAN": 94, "KEY_MUTE": 113,
	"KEY_N": 49, "KEY_NUMLOCK": 69, "KEY_O": 24, "KEY_P": 25,
	"KEY_PAGEDOWN": 109, "KEY_PAGEUP": 104, "KEY_PAUSE": 119, "KEY_POWER": 116,
	"KEY_Q": 16, "KEY_R": 19, "KEY_RIGHT": 106, "KEY_RIGHTALT": 100,
	"KEY_RIGHTBRACE": 27, "KEY_RIGHTCTRL": 97, "KEY_RIGHTMETA": 126,
	"KEY_RIGHTSHIFT": 54, "KEY_RO": 89,
	"KEY_S": 31, "KEY_SCROLLLOCK": 70, "KEY_SEMICOLON": 39, "KEY_SLASH": 53,
	"KEY_SPACE": 57, "KEY_SYSRQ": 99, "KEY_T": 20, "KEY_TAB": 15, "KEY_U": 22,
	"KEY_UP": 103, "KEY_V": 47, "KEY_VOLUMEDOWN": 114, "KEY_VOLUMEUP": 115,
	"KEY_W": 17, "KEY_X": 45, "KEY_Y": 21, "KEY_YEN": 124, "KEY_Z": 44,
}

type keymapRow struct {
	webName   string
	evdevName string
	mcuCode   int
	usbCode   int
	usbIsMod  bool
	at1Code   int
	x11Keys   []x11Key
}

type x11Key struct {
	code  int
	name  string
	shift bool
}

func main() {
	csvPath := flag.String("csv", "keymap.csv", "path to keymap.csv")
	keysymsPath := flag.String("keysyms", "keysyms.csv", "path to keysyms.csv (X11 keysym names)")
	unicodePath := flag.String("unicode", "keysym_unicode.csv", "path to keysym_unicode.csv (Unicode to keysym)")
	outPath := flag.String("out", "internal/keyboard/mappings.go", "output Go file")
	keysymsOutPath := flag.String("keysyms-out", "internal/keyboard/keysyms.go", "output Go file with keysym tables")
	flag.Parse()

	keysyms, err := readKeysyms(*keysymsPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "genkeymap:", err)
		os.Exit(1)
	}
	unicodeKeysyms, err := readUnicodeKeysyms(*unicodePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "genkeymap:", err)
		os.Exit(1)
	}
	rows, err := readKeymap(*csvPath, keysyms)
	if err != nil {
		fmt.Fprintln(os.Stderr, "genkeymap:", err)
		os.Exit(1)
	}
	if err := writeMappings(*outPath, rows); err != nil {
		fmt.Fprintln(os.Stderr, "genkeymap:", err)
		os.Exit(1)
	}
	if err := writeKeysyms(*keysymsOutPath, keysyms, unicodeKeysyms); err != nil {
		fmt.Fprintln(os.Stderr, "genkeymap:", err)
		os.Exit(1)
	}
	fmt.Printf("generated %s (%d keys) and %s (%d names)\n", *outPath, len(rows), *keysymsOutPath, len(keysyms))
}

func readKeymap(path string, keysyms map[string]int) ([]keymapRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("empty keymap")
	}

	rows := make([]keymapRow, 0, len(records)-1)
	for i, rec := range records[1:] {
		if len(rec) < 4 {
			continue
		}
		evdevName := strings.TrimSpace(strings.TrimPrefix(rec[1], "\ufeff"))
		if _, ok := evdevCodes[evdevName]; !ok {
			return nil, fmt.Errorf("row %d: unknown evdev name %q", i+2, evdevName)
		}
		mcu, err := strconv.Atoi(strings.TrimSpace(rec[2]))
		if err != nil {
			return nil, fmt.Errorf("row %d: bad mcu_code: %w", i+2, err)
		}
		usbRaw := strings.TrimSpace(rec[3])
		isMod := strings.HasPrefix(usbRaw, "^")
		usbCode, err := strconv.ParseInt(strings.TrimPrefix(usbRaw, "^"), 0, 32)
		if err != nil {
			return nil, fmt.Errorf("row %d: bad usb_key: %w", i+2, err)
		}
		at1Code := 0
		at1Raw := ""
		if len(rec) > 5 {
			at1Raw = strings.TrimSpace(rec[5])
		}
		if at1Raw != "" {
			at1Code64, err := strconv.ParseInt(at1Raw, 0, 32)
			if err != nil {
				return nil, fmt.Errorf("row %d: bad at1_code: %w", i+2, err)
			}
			at1Code = int(at1Code64)
		}
		var x11Keys []x11Key
		if len(rec) > 6 {
			for _, name := range strings.Split(rec[6], ",") {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				shift := strings.HasPrefix(name, "^")
				name = strings.TrimPrefix(name, "^")
				shortName := strings.TrimPrefix(name, "XK_")
				if strings.HasPrefix(shortName, "XF86_") {
					shortName = "XF86" + shortName[5:]
				}
				code, ok := keysyms[shortName]
				if !ok {
					return nil, fmt.Errorf("row %d: unknown X11 keysym %q", i+2, name)
				}
				x11Keys = append(x11Keys, x11Key{code: code, name: name, shift: shift})
			}
		}
		rows = append(rows, keymapRow{
			webName:   strings.TrimSpace(strings.TrimPrefix(rec[0], "\ufeff")),
			evdevName: evdevName,
			mcuCode:   mcu,
			usbCode:   int(usbCode),
			usbIsMod:  isMod,
			at1Code:   at1Code,
			x11Keys:   x11Keys,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].mcuCode < rows[j].mcuCode
	})
	return rows, nil
}

func readKeysyms(path string) (map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	keysyms := make(map[string]int, len(records))
	for i, rec := range records {
		if i == 0 && len(rec) > 0 && strings.EqualFold(strings.TrimSpace(rec[0]), "name") {
			continue
		}
		if len(rec) < 2 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		code, err := strconv.ParseInt(strings.TrimSpace(rec[1]), 0, 32)
		if err != nil {
			return nil, fmt.Errorf("keysyms row %d: bad code: %w", i+1, err)
		}
		keysyms[name] = int(code)
	}
	return keysyms, nil
}

func readUnicodeKeysyms(path string) (map[uint32]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	table := make(map[uint32]int, len(records))
	for i, rec := range records {
		if i == 0 {
			continue
		}
		if len(rec) < 2 {
			continue
		}
		ucs, err := strconv.ParseUint(strings.TrimSpace(rec[0]), 0, 32)
		if err != nil {
			return nil, fmt.Errorf("unicode keysyms row %d: bad UCS: %w", i+1, err)
		}
		keysym, err := strconv.ParseInt(strings.TrimSpace(rec[1]), 0, 32)
		if err != nil {
			return nil, fmt.Errorf("unicode keysyms row %d: bad keysym: %w", i+1, err)
		}
		if _, exists := table[uint32(ucs)]; !exists {
			table[uint32(ucs)] = int(keysym)
		}
	}
	return table, nil
}

func writeMappings(path string, rows []keymapRow) error {
	var b strings.Builder
	b.WriteString("// Code generated by cmd/genkeymap from keymap.csv. DO NOT EDIT.\n\n")
	b.WriteString("package keyboard\n\n")
	b.WriteString("// McuKey is the MCU-specific key code.\n")
	b.WriteString("type McuKey struct {\n\tCode int\n}\n\n")
	b.WriteString("// UsbKey is the USB HID key code and modifier flag.\n")
	b.WriteString("type UsbKey struct {\n\tCode  int\n\tIsMod bool\n}\n\n")
	b.WriteString("// Key combines the MCU and USB representations of a key.\n")
	b.WriteString("type Key struct {\n\tMCU McuKey\n\tUSB UsbKey\n}\n\n")

	b.WriteString("// EvdevNames maps evdev key names to numeric codes.\n")
	b.WriteString("var EvdevNames = map[string]int{\n")
	names := make([]string, 0, len(evdevCodes))
	for n := range evdevCodes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "\t%q: %d,\n", n, evdevCodes[n])
	}
	b.WriteString("}\n\n")

	b.WriteString("// KEYMAP maps an evdev key code to its Key description.\n")
	b.WriteString("var KEYMAP = map[int]Key{\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "\t%d: {MCU: McuKey{Code: %d}, USB: UsbKey{Code: 0x%02X, IsMod: %t}}, // %s\n",
			evdevCodes[row.evdevName], row.mcuCode, row.usbCode, row.usbIsMod, row.evdevName)
	}
	b.WriteString("}\n\n")

	b.WriteString("// WEB_TO_EVDEV maps web key names to evdev key codes.\n")
	b.WriteString("var WEB_TO_EVDEV = map[string]int{\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "\t%q: %d, // %s\n", row.webName, evdevCodes[row.evdevName], row.evdevName)
	}
	b.WriteString("}\n\n")

	at1Rows := make([]keymapRow, 0, len(rows))
	for _, row := range rows {
		if row.at1Code != 0 {
			at1Rows = append(at1Rows, row)
		}
	}
	sort.Slice(at1Rows, func(i, j int) bool {
		return at1Rows[i].at1Code < at1Rows[j].at1Code
	})
	b.WriteString("// AT1_TO_EVDEV maps PS/2 (AT1) scan codes to evdev key codes.\n")
	b.WriteString("var AT1_TO_EVDEV = map[int]int{\n")
	for _, row := range at1Rows {
		fmt.Fprintf(&b, "\t%d: %d, // %s\n", row.at1Code, evdevCodes[row.evdevName], row.evdevName)
	}
	b.WriteString("}\n\n")

	type x11Row struct {
		code  int
		name  string
		shift bool
		at1   int
	}
	var x11Rows []x11Row
	for _, row := range at1Rows {
		for _, key := range row.x11Keys {
			x11Rows = append(x11Rows, x11Row{code: key.code, name: key.name, shift: key.shift, at1: row.at1Code})
		}
	}
	sort.Slice(x11Rows, func(i, j int) bool {
		if x11Rows[i].code != x11Rows[j].code {
			return x11Rows[i].code < x11Rows[j].code
		}
		return x11Rows[i].shift && !x11Rows[j].shift
	})
	b.WriteString("// X11_TO_AT1 maps X11 keysyms to the built-in AT1 layout.\n")
	b.WriteString("var X11_TO_AT1 = map[int]At1Key{\n")
	seen := map[int]string{}
	for _, row := range x11Rows {
		if previous, exists := seen[row.code]; exists {
			return fmt.Errorf("duplicate X11 keysym %q (0x%X), previous %q", row.name, row.code, previous)
		}
		seen[row.code] = row.name
		fmt.Fprintf(&b, "\t0x%X: {Code: %d, Shift: %t}, // %s\n", row.code, row.at1, row.shift, row.name)
	}
	b.WriteString("}\n")

	src, err := format.Source([]byte(b.String()))
	if err != nil {
		return fmt.Errorf("formatting generated source: %w", err)
	}
	return os.WriteFile(path, src, 0o644)
}

func writeKeysyms(path string, keysyms map[string]int, unicodeKeysyms map[uint32]int) error {
	var b strings.Builder
	b.WriteString("// Code generated by cmd/genkeymap from keysyms.csv and keysym_unicode.csv. DO NOT EDIT.\n\n")
	b.WriteString("package keyboard\n\n")

	b.WriteString("// KeysymNames maps short X11 keysym names (without the XK_ prefix) to codes.\n")
	b.WriteString("var KeysymNames = map[string]int{\n")
	names := make([]string, 0, len(keysyms))
	for name := range keysyms {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(&b, "\t%q: 0x%X,\n", name, keysyms[name])
	}
	b.WriteString("}\n\n")

	b.WriteString("// unicodeKeysyms maps Unicode code points to legacy X11 keysyms, the\n")
	b.WriteString("// non-deprecated part of libxkbcommon's keysymtab.\n")
	b.WriteString("var unicodeKeysyms = map[uint32]int{\n")
	ucs := make([]uint32, 0, len(unicodeKeysyms))
	for code := range unicodeKeysyms {
		ucs = append(ucs, code)
	}
	sort.Slice(ucs, func(i, j int) bool { return ucs[i] < ucs[j] })
	for _, code := range ucs {
		fmt.Fprintf(&b, "\t0x%X: 0x%X,\n", code, unicodeKeysyms[code])
	}
	b.WriteString("}\n")

	src, err := format.Source([]byte(b.String()))
	if err != nil {
		return fmt.Errorf("formatting generated keysyms: %w", err)
	}
	return os.WriteFile(path, src, 0o644)
}
