package ch9329

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

type fakePort struct {
	readBuf  bytes.Buffer
	writeBuf bytes.Buffer
}

func (f *fakePort) Read(p []byte) (int, error) {
	if f.readBuf.Len() == 0 {
		return 0, io.EOF
	}
	return f.readBuf.Read(p)
}

func (f *fakePort) Write(p []byte) (int, error) { return f.writeBuf.Write(p) }
func (f *fakePort) Close() error                { return nil }
func (f *fakePort) SetReadTimeout(time.Duration) error {
	return nil
}

func TestMakeFrame(t *testing.T) {
	got := MakeFrame(nil)
	want := []byte{0x57, 0xAB, 0x00, 0x01, 0x00, 0x03}
	if !bytes.Equal(got, want) {
		t.Fatalf("GET_INFO frame = % X, want % X", got, want)
	}

	cmd := []byte{0x00, 0x02, 0x08, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}
	got = MakeFrame(cmd)
	want = []byte{
		0x57, 0xAB,
		0x00, 0x02, 0x08, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x10,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("keyboard frame = % X, want % X", got, want)
	}
}

func TestXferInfoAndLED(t *testing.T) {
	port := &fakePort{}
	// 57 AB 00 81 03 00 00 0F 95: info response with LED byte 0x0F.
	port.readBuf.Write([]byte{0x57, 0xAB, 0x00, 0x81, 0x03, 0x00, 0x00, 0x0F, 0x95})
	conn := NewChipConnection(port)

	led, err := conn.Xfer(nil)
	if err != nil {
		t.Fatalf("Xfer() error: %v", err)
	}
	if led != 0x0F {
		t.Fatalf("led = %d, want 15", led)
	}
	if !bytes.Equal(port.writeBuf.Bytes(), MakeFrame(nil)) {
		t.Fatalf("written frame = % X", port.writeBuf.Bytes())
	}
}

func TestXferResponseError(t *testing.T) {
	port := &fakePort{}
	port.readBuf.Write([]byte{0x57, 0xAB, 0x00, 0x81, 0x01, 0x03, 0x87})
	conn := NewChipConnection(port)

	if _, err := conn.Xfer(nil); err == nil || !strings.Contains(err.Error(), "Response error code = 3") {
		t.Fatalf("Xfer() error = %v, want response error", err)
	}
}

func TestXferBadChecksum(t *testing.T) {
	port := &fakePort{}
	port.readBuf.Write([]byte{0x57, 0xAB, 0x00, 0x81, 0x03, 0x00, 0x00, 0x00, 0x00})
	conn := NewChipConnection(port)

	if _, err := conn.Xfer(nil); err == nil || !strings.Contains(err.Error(), "Invalid response checksum") {
		t.Fatalf("Xfer() error = %v, want checksum error", err)
	}
}

func TestXferShortResponse(t *testing.T) {
	port := &fakePort{}
	conn := NewChipConnection(port)

	if _, err := conn.Xfer(nil); err == nil || !strings.Contains(err.Error(), "Too short response") {
		t.Fatalf("Xfer() error = %v, want short response error", err)
	}
}

func TestXferNonInfoReturnsMinusOne(t *testing.T) {
	port := &fakePort{}
	// Response command byte is not 0x81, so there is no LED byte.
	// 57 AB 00 80 01 00 83
	port.readBuf.Write([]byte{0x57, 0xAB, 0x00, 0x80, 0x01, 0x00, 0x83})
	conn := NewChipConnection(port)

	led, err := conn.Xfer([]byte(CmdReset))
	if err != nil {
		t.Fatalf("Xfer() error: %v", err)
	}
	if led != -1 {
		t.Fatalf("led = %d, want -1", led)
	}
	if !bytes.Equal(port.writeBuf.Bytes(), MakeFrame([]byte(CmdReset))) {
		t.Fatalf("written frame = % X", port.writeBuf.Bytes())
	}
}

type timeoutPort struct{ fakePort }

func (t *timeoutPort) Read([]byte) (int, error) { return 0, nil }

func TestXferReadTimeout(t *testing.T) {
	port := &timeoutPort{}
	conn := NewChipConnection(port)
	if _, err := conn.Xfer(nil); err == nil || !strings.Contains(err.Error(), "Too short response") {
		t.Fatalf("Xfer() error = %v, want timeout/short response error", err)
	}
}
