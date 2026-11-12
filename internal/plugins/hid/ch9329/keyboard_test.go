package ch9329

import (
	"bytes"
	"testing"
)

const (
	keyA       = 30
	keyB       = 48
	keyC       = 46
	keyD       = 32
	keyE       = 18
	keyF       = 33
	keyG       = 34
	keyShift   = 42
	keyCtrl    = 29
	keyLeftAlt = 56
)

func TestKeyboardReport(t *testing.T) {
	kb := NewKeyboard()
	got, err := kb.ProcessKey(keyA, true)
	if err != nil {
		t.Fatalf("ProcessKey() error: %v", err)
	}
	want := []byte{0x00, 0x02, 0x08, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("report = % X, want % X", got, want)
	}

	got, _ = kb.ProcessKey(keyA, false)
	want = []byte{0x00, 0x02, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("release report = % X, want % X", got, want)
	}
}

func TestKeyboardModifiers(t *testing.T) {
	kb := NewKeyboard()

	got, _ := kb.ProcessKey(keyShift, true)
	want := []byte{0x00, 0x02, 0x08, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("shift down = % X, want % X", got, want)
	}

	got, _ = kb.ProcessKey(keyA, true)
	want = []byte{0x00, 0x02, 0x08, 0x02, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("shift+a = % X, want % X", got, want)
	}

	got, _ = kb.ProcessKey(keyShift, false)
	want = []byte{0x00, 0x02, 0x08, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("shift up = % X, want % X", got, want)
	}

	got, _ = kb.ProcessKey(keyCtrl, true)
	got, _ = kb.ProcessKey(keyLeftAlt, true)
	if got[3] != 0x05 {
		t.Fatalf("mods = %#x, want 0x05", got[3])
	}
}

func TestKeyboardSixKeyLimit(t *testing.T) {
	kb := NewKeyboard()
	for _, key := range []int{keyA, keyB, keyC, keyD, keyE, keyF, keyG} {
		if _, err := kb.ProcessKey(key, true); err != nil {
			t.Fatalf("ProcessKey(%d) error: %v", key, err)
		}
	}
	got, _ := kb.ProcessKey(keyA, true)
	want := []byte{0x00, 0x02, 0x08, 0x00, 0x00, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09}
	if !bytes.Equal(got, want) {
		t.Fatalf("seven keys report = % X, want % X", got, want)
	}
}

func TestKeyboardLeds(t *testing.T) {
	kb := NewKeyboard()
	kb.SetLeds(0x05)
	leds := kb.Leds()
	if !leds["num"] || leds["caps"] || !leds["scroll"] {
		t.Fatalf("unexpected leds: %#v", leds)
	}
	kb.SetLeds(0x02)
	leds = kb.Leds()
	if leds["num"] || !leds["caps"] || leds["scroll"] {
		t.Fatalf("unexpected leds: %#v", leds)
	}
}

func TestKeyboardUnknownKey(t *testing.T) {
	kb := NewKeyboard()
	if _, err := kb.ProcessKey(999999, true); err == nil {
		t.Fatal("ProcessKey() must reject unknown key")
	}
}
