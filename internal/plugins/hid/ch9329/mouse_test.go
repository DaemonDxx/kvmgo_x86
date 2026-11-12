package ch9329

import (
	"bytes"
	"testing"

	"github.com/pikvm/pikvmgo/internal/mouse"
)

func TestMouseAbsolute(t *testing.T) {
	m := NewMouse()
	if !m.IsAbsolute() {
		t.Fatal("mouse must start in absolute mode")
	}

	got := m.ProcessButton(mouse.BtnLeft, true)
	want := []byte{0x00, 0x04, 0x07, 0x02, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("left down = % X, want % X", got, want)
	}

	got = m.ProcessMove(0, 0)
	want = []byte{0x00, 0x04, 0x07, 0x02, 0x01, 0x00, 0x08, 0x00, 0x08, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("move 0,0 = % X, want % X", got, want)
	}

	got = m.ProcessMove(mouse.RangeMax, mouse.RangeMax)
	want = []byte{0x00, 0x04, 0x07, 0x02, 0x01, 0x00, 0x10, 0x00, 0x10, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("move max = % X, want % X", got, want)
	}

	got = m.ProcessMove(mouse.RangeMin, mouse.RangeMin)
	want = []byte{0x00, 0x04, 0x07, 0x02, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("move min = % X, want % X", got, want)
	}

	got = m.ProcessButton(mouse.BtnLeft, false)
	if got[4] != 0x00 {
		t.Fatalf("buttons = %#x, want 0", got[4])
	}
}

func TestMouseButtons(t *testing.T) {
	for _, test := range []struct {
		button int
		code   byte
	}{
		{mouse.BtnLeft, 0x01},
		{mouse.BtnRight, 0x02},
		{mouse.BtnMiddle, 0x04},
		{mouse.BtnBack, 0x08},
		{mouse.BtnForward, 0x10},
	} {
		m := NewMouse()
		got := m.ProcessButton(test.button, true)
		if got[4] != test.code {
			t.Fatalf("button %#x => %#x, want %#x", test.button, got[4], test.code)
		}
	}
}

func TestMouseRelative(t *testing.T) {
	m := NewMouse()
	m.SetAbsolute(false)

	got := m.ProcessRelative(6, -6)
	want := []byte{0x00, 0x05, 0x05, 0x01, 0x00, 0x02, 0xFE, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("relative = % X, want % X", got, want)
	}

	// The movement must not be repeated by a button report.
	got = m.ProcessButton(mouse.BtnLeft, true)
	want = []byte{0x00, 0x05, 0x05, 0x01, 0x01, 0x00, 0x00, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("button after relative = % X, want % X", got, want)
	}

	got = m.ProcessRelative(300, -300)
	if got[5] != 0x2B || got[6] != 0xD5 {
		t.Fatalf("clamped relative = % X", got)
	}
}

func TestMouseWheel(t *testing.T) {
	m := NewMouse()

	got := m.ProcessWheel(123, 1)
	if got[len(got)-1] != 0x01 {
		t.Fatalf("wheel up = %#x", got[len(got)-1])
	}
	got = m.ProcessWheel(0, -1)
	if got[len(got)-1] != 0xFF {
		t.Fatalf("wheel down = %#x", got[len(got)-1])
	}
	got = m.ProcessWheel(0, 0)
	if got[len(got)-1] != 0x00 {
		t.Fatalf("wheel idle = %#x", got[len(got)-1])
	}
}

func TestMouseWireFrames(t *testing.T) {
	m := NewMouse()
	absolute := MakeFrame(m.ProcessMove(0, 0))
	wantAbsolute := []byte{
		0x57, 0xAB,
		0x00, 0x04, 0x07, 0x02, 0x00, 0x00, 0x08, 0x00, 0x08, 0x00,
		0x1F,
	}
	if !bytes.Equal(absolute, wantAbsolute) {
		t.Fatalf("absolute frame = % X, want % X", absolute, wantAbsolute)
	}

	m.SetAbsolute(false)
	relative := MakeFrame(m.ProcessRelative(6, -6))
	wantRelative := []byte{
		0x57, 0xAB,
		0x00, 0x05, 0x05, 0x01, 0x00, 0x02, 0xFE, 0x00,
		0x0D,
	}
	if !bytes.Equal(relative, wantRelative) {
		t.Fatalf("relative frame = % X, want % X", relative, wantRelative)
	}
}
