package keyboard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveKeysym(t *testing.T) {
	if got := ResolveKeysym("a"); got != 0x61 {
		t.Fatalf("ResolveKeysym(a) = 0x%X", got)
	}
	if got := ResolveKeysym("Cyrillic_a"); got != 0x6c1 {
		t.Fatalf("ResolveKeysym(Cyrillic_a) = 0x%X", got)
	}
	if got := ResolveKeysym("U0430"); got != 0x430 {
		t.Fatalf("ResolveKeysym(U0430) = 0x%X", got)
	}
	if got := ResolveKeysym("no-such-keysym"); got != 0 {
		t.Fatalf("ResolveKeysym(no-such-keysym) = 0x%X", got)
	}
}

func TestKeysymForRune(t *testing.T) {
	cases := map[rune]int{
		'a':  0x61,
		'!':  0x21,
		'\n': 0xff0a,
		'\t': 0xff09,
		'а':  0x6c1,
		'А':  0x6e1,
		'€':  0x20ac,
	}
	for r, want := range cases {
		if got := KeysymForRune(r); got != want {
			t.Fatalf("KeysymForRune(%q) = 0x%X, want 0x%X", r, got, want)
		}
	}
	if got := KeysymForRune(0); got != 0 {
		t.Fatalf("KeysymForRune(0) = 0x%X", got)
	}
	if got := KeysymForRune('\U0001F600'); got != 0x1F600|0x01000000 {
		t.Fatalf("KeysymForRune(emoji) = 0x%X", got)
	}
}

func TestBuildSymmapAndPrinter(t *testing.T) {
	symmap := ParseSymmap([]byte(`
# comment
map 0x10
include something
a 0x1e
A 0x1e shift
Cyrillic_a 0x1e
Cyrillic_A 0x1e shift
q 0x10
Q 0x10 shift
Shift_L 0x2a shift
`))

	if key, ok := symmap.SymmapKeyForRune('a'); !ok || key != 30 {
		t.Fatalf("a -> %d, %v; want KEY_A", key, ok)
	}
	entries := symmap.LookupRune('A')
	if len(entries) == 0 || entries[0].Key != 30 || entries[0].Mods != SymmapShift {
		t.Fatalf("A -> %#v", entries)
	}
	if key, ok := symmap.SymmapKeyForRune('!'); !ok || key != 2 {
		t.Fatalf("! -> %d, %v; want KEY_1", key, ok)
	}
	if entries := symmap.LookupRune('!'); len(entries) == 0 || entries[0].Mods != SymmapShift {
		t.Fatalf("! entries = %#v", entries)
	}
	if key, ok := symmap.SymmapKeyForRune('а'); !ok || key != 30 {
		t.Fatalf("Cyrillic а -> %d, %v; want KEY_A", key, ok)
	}
	if key, ok := symmap.SymmapKeyForRune('q'); !ok || key != 16 {
		t.Fatalf("q -> %d, %v; want KEY_Q", key, ok)
	}

	// A modifier must not be mapped with itself; the built-in unshifted
	// mapping must still be present.
	shiftEntries := symmap.Lookup(ResolveKeysym("Shift_L"))
	for _, entry := range shiftEntries {
		if entry.Mods&SymmapShift != 0 {
			t.Fatalf("Shift_L mapped with Shift: %#v", shiftEntries)
		}
	}

	events := TextToKeyEvents("a", symmap)
	if len(events) != 2 || events[0] != (KeyEvent{Key: 30, State: true}) ||
		events[1] != (KeyEvent{Key: 30, State: false}) {
		t.Fatalf("TextToKeyEvents(a) = %#v", events)
	}

	events = TextToKeyEvents("A", symmap)
	want := []KeyEvent{
		{Key: KeyLeftShift, State: true},
		{Key: 30, State: true},
		{Key: 30, State: false},
		{Key: KeyLeftShift, State: false},
	}
	if !equalEvents(events, want) {
		t.Fatalf("TextToKeyEvents(A) = %#v", events)
	}

	events = TextToKeyEvents("!", symmap)
	want = []KeyEvent{
		{Key: KeyLeftShift, State: true},
		{Key: 2, State: true},
		{Key: 2, State: false},
		{Key: KeyLeftShift, State: false},
	}
	if !equalEvents(events, want) {
		t.Fatalf("TextToKeyEvents(!) = %#v", events)
	}

	events = TextToKeyEvents(" ", symmap)
	want = []KeyEvent{{Key: 57, State: true}, {Key: 57, State: false}}
	if !equalEvents(events, want) {
		t.Fatalf("TextToKeyEvents(space) = %#v", events)
	}
}

func TestLayoutPriorityAndAddUpper(t *testing.T) {
	symmap := ParseSymmap([]byte("a 0x10\na 0x11 addupper\n"))
	if key, _ := symmap.SymmapKeyForRune('a'); key != 16 {
		t.Fatalf("layout must take priority, got %d", key)
	}
	entries := symmap.LookupRune('A')
	if len(entries) == 0 || entries[0].Key != 17 || entries[0].Mods != SymmapShift {
		t.Fatalf("addupper A -> %#v", entries)
	}
}

func TestPrinterNormalizesQuotesAndDashes(t *testing.T) {
	symmap := ParseSymmap(nil)
	events := TextToKeyEvents("‘’", symmap)
	want := []KeyEvent{
		{Key: 40, State: true}, {Key: 40, State: false},
		{Key: 40, State: true}, {Key: 40, State: false},
	}
	if !equalEvents(events, want) {
		t.Fatalf("curly quotes = %#v", events)
	}
	if events := TextToKeyEvents("\u2014", symmap); len(events) != 0 {
		t.Fatalf("em dash should be skipped, got %#v", events)
	}
}

func TestBuildSymmapCached(t *testing.T) {
	path := filepath.Join(t.TempDir(), "layout")
	if err := os.WriteFile(path, []byte("a 0x10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := BuildSymmapCached(path)
	if err != nil {
		t.Fatalf("BuildSymmapCached: %v", err)
	}
	second, err := BuildSymmapCached(path)
	if err != nil {
		t.Fatalf("BuildSymmapCached (cached): %v", err)
	}
	if first != second {
		t.Fatalf("expected the same cached pointer")
	}
	if key, _ := first.SymmapKeyForRune('a'); key != 16 {
		t.Fatalf("cached symmap a -> %d", key)
	}
}

func equalEvents(got, want []KeyEvent) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
