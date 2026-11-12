package keyboard

import (
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SymmapModifiers describes the modifiers required to produce a keysym.
type SymmapModifiers int

const (
	// SymmapShift means the Shift key must be held.
	SymmapShift SymmapModifiers = 1 << iota
	// SymmapAltGR means AltGr (Right Alt) must be held.
	SymmapAltGR
	// SymmapCtrl means Ctrl must be held. The printer skips these entries.
	SymmapCtrl
)

// At1Key is one AT1 (PS/2) scan code with its required modifiers.
type At1Key struct {
	Code  int
	Shift bool
	Altgr bool
	Ctrl  bool
}

// SymmapEntry is one evdev key code and the modifiers needed for it.
type SymmapEntry struct {
	Mods SymmapModifiers
	Key  int
}

// Symmap maps an X11 keysym to an ordered list of evdev alternatives. The
// order matches the kvmd Python implementation: layout entries first, then the
// built-in AT1 mapping.
type Symmap struct {
	entries map[int][]SymmapEntry
}

// Lookup returns the alternatives for an X11 keysym.
func (s *Symmap) Lookup(keysym int) []SymmapEntry {
	if s == nil {
		return nil
	}
	return s.entries[keysym]
}

// LookupRune returns the alternatives for a Unicode character.
func (s *Symmap) LookupRune(r rune) []SymmapEntry {
	return s.Lookup(KeysymForRune(r))
}

// BuildSymmap reads a qemu-keymap layout file and merges it with the built-in
// X11 -> AT1 mapping, the same way kvmd/keyboard/keysym.py does.
func BuildSymmap(path string) (*Symmap, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseSymmap(data), nil
}

type symmapCacheEntry struct {
	modTime time.Time
	size    int64
	symmap  *Symmap
}

var symmapCache = struct {
	sync.Mutex
	entries map[string]symmapCacheEntry
	order   []string
}{entries: map[string]symmapCacheEntry{}}

// BuildSymmapCached is BuildSymmap with a small mtime-keyed cache, matching
// the functools.lru_cache(maxsize=10) used by the Python daemon.
func BuildSymmapCached(path string) (*Symmap, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	symmapCache.Lock()
	if entry, ok := symmapCache.entries[path]; ok &&
		entry.modTime.Equal(st.ModTime()) && entry.size == st.Size() {
		symmapCache.Unlock()
		return entry.symmap, nil
	}
	symmapCache.Unlock()

	symmap, err := BuildSymmap(path)
	if err != nil {
		return nil, err
	}

	symmapCache.Lock()
	if _, exists := symmapCache.entries[path]; !exists {
		symmapCache.order = append(symmapCache.order, path)
		if len(symmapCache.order) > 10 {
			oldest := symmapCache.order[0]
			symmapCache.order = symmapCache.order[1:]
			delete(symmapCache.entries, oldest)
		}
	}
	symmapCache.entries[path] = symmapCacheEntry{
		modTime: st.ModTime(),
		size:    st.Size(),
		symmap:  symmap,
	}
	symmapCache.Unlock()
	return symmap, nil
}

// ParseSymmap parses a qemu-keymap layout. Invalid lines are ignored, matching
// the Python parser (which logs and continues).
func ParseSymmap(data []byte) *Symmap {
	layout, order := parseLayout(string(data))
	symmap := &Symmap{entries: map[int][]SymmapEntry{}}

	for _, keysym := range order {
		for _, key := range layout[keysym] {
			symmap.add(keysym, key)
		}
	}

	// The built-in table only supplements values missing from the layout.
	builtinKeys := make([]int, 0, len(X11_TO_AT1))
	for keysym := range X11_TO_AT1 {
		builtinKeys = append(builtinKeys, keysym)
	}
	sort.Ints(builtinKeys)
	for _, keysym := range builtinKeys {
		symmap.add(keysym, X11_TO_AT1[keysym])
	}
	return symmap
}

func (s *Symmap) add(keysym int, key At1Key) {
	if keysym == 0 {
		return
	}
	evdev, ok := AT1_TO_EVDEV[key.Code]
	if !ok {
		return
	}
	// A modifier cannot be produced with itself. Python logs this and skips
	// the mapping; we do the same without the log noise.
	if (isShiftCode(evdev) && key.Shift) ||
		(isAltCode(evdev) && key.Altgr) ||
		(isCtrlCode(evdev) && key.Ctrl) {
		return
	}

	mods := SymmapModifiers(0)
	if key.Shift {
		mods |= SymmapShift
	}
	if key.Altgr {
		mods |= SymmapAltGR
	}
	if key.Ctrl {
		mods |= SymmapCtrl
	}

	for _, entry := range s.entries[keysym] {
		if entry.Mods == mods {
			return
		}
	}
	s.entries[keysym] = append(s.entries[keysym], SymmapEntry{Mods: mods, Key: evdev})
}

func parseLayout(text string) (map[int][]At1Key, []int) {
	layout := map[int][]At1Key{}
	var order []int

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") ||
			strings.HasPrefix(line, "map ") || strings.HasPrefix(line, "include ") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		keysym := ResolveKeysym(parts[0])
		if keysym == 0 {
			continue
		}
		at1, err := strconv.ParseUint(parts[1], 0, 32)
		if err != nil {
			continue
		}
		rest := parts[2:]
		key := At1Key{
			Code:  int(at1),
			Shift: containsToken(rest, "shift"),
			Altgr: containsToken(rest, "altgr"),
			Ctrl:  containsToken(rest, "ctrl"),
		}
		if _, exists := layout[keysym]; !exists {
			order = append(order, keysym)
		}
		layout[keysym] = append(layout[keysym], key)

		if containsToken(rest, "addupper") {
			if upper := ResolveKeysym(strings.ToUpper(parts[0])); upper != 0 {
				if _, exists := layout[upper]; !exists {
					order = append(order, upper)
				}
				layout[upper] = append(layout[upper], At1Key{Code: key.Code, Shift: true})
			}
		}
	}
	return layout, order
}

func containsToken(tokens []string, want string) bool {
	for _, token := range tokens {
		if token == want {
			return true
		}
	}
	return false
}

// ResolveKeysym resolves a short X11 keysym name (without the XK_ prefix).
// It also accepts the Uxxxx notation used by kvmd.
func ResolveKeysym(name string) int {
	if code, ok := KeysymNames[name]; ok {
		return code
	}
	if len(name) == 5 && name[0] == 'U' {
		if code, err := strconv.ParseUint(name[1:], 16, 32); err == nil {
			return int(code)
		}
	}
	return 0
}

// KeysymForRune is a port of xkbcommon's xkb_utf32_to_keysym().
func KeysymForRune(r rune) int {
	ucs := uint32(r)
	if (ucs >= 0x20 && ucs <= 0x7e) || (ucs >= 0xa0 && ucs <= 0xff) {
		return int(ucs)
	}
	if (ucs >= 0x08 && ucs <= 0x0b) || ucs == 0x0d || ucs == 0x1b {
		return int(ucs) | 0xff00
	}
	if ucs == 0x7f {
		return 0xffff // XK_Delete
	}
	if ucs == 0 || (ucs >= 0xd800 && ucs <= 0xdfff) || ucs > 0x10ffff {
		return 0
	}
	if keysym, ok := unicodeKeysyms[ucs]; ok {
		return keysym
	}
	return int(ucs | 0x01000000)
}

func isShiftCode(code int) bool {
	_, ok := Shifts[code]
	return ok
}

func isAltCode(code int) bool {
	_, ok := Alts[code]
	return ok
}

func isCtrlCode(code int) bool {
	_, ok := Ctrl[code]
	return ok
}

// SymmapKeyForRune resolves a single printable rune to the first non-control
// mapping. It is a convenience helper for tests and diagnostic tools.
func (s *Symmap) SymmapKeyForRune(r rune) (int, bool) {
	for _, entry := range s.LookupRune(r) {
		if entry.Mods&SymmapCtrl == 0 {
			return entry.Key, true
		}
	}
	return 0, false
}

func (m SymmapModifiers) String() string {
	var parts []string
	if m&SymmapShift != 0 {
		parts = append(parts, "shift")
	}
	if m&SymmapAltGR != 0 {
		parts = append(parts, "altgr")
	}
	if m&SymmapCtrl != 0 {
		parts = append(parts, "ctrl")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "+")
}
