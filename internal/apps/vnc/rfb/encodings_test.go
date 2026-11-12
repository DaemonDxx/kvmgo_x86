package rfb

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClientEncodings(t *testing.T) {
	tests := []struct {
		name        string
		encodings   []int32
		resize      bool
		tight       bool
		jpeg        bool
		h264        bool
		quality     int
		extKeys     bool
		extMouse    bool
		contUpdates bool
	}{
		{
			name:      "raw only",
			encodings: []int32{0},
		},
		{
			name:      "tight with quality",
			encodings: []int32{EncodingTight, -32, -25},
			tight:     true,
			quality:   80,
		},
		{
			name:      "jpeg with quality",
			encodings: []int32{EncodingJPEG, -23},
			jpeg:      true,
			quality:   100,
		},
		{
			name:        "h264 and pseudo",
			encodings:   []int32{EncodingH264, EncodingResize, EncodingExtKeys, EncodingExtMouse, EncodingContUpdates},
			h264:        true,
			resize:      true,
			extKeys:     true,
			extMouse:    true,
			contUpdates: true,
		},
		{
			name:      "highest quality wins",
			encodings: []int32{EncodingTight, -23, -30},
			tight:     true,
			quality:   100,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := NewClientEncodings(test.encodings)
			if got.HasResize != test.resize || got.HasTight != test.tight ||
				got.HasJPEG != test.jpeg || got.HasH264 != test.h264 {
				t.Fatalf("features = %+v", got)
			}
			if got.HasExtKeys != test.extKeys || got.HasExtMouse != test.extMouse ||
				got.HasContUpdates != test.contUpdates {
				t.Fatalf("pseudo features = %+v", got)
			}
			if got.JPEGQuality != test.quality {
				t.Fatalf("quality = %d, want %d", got.JPEGQuality, test.quality)
			}
		})
	}
}

func TestClientEncodingsValidate(t *testing.T) {
	if err := (ClientEncodings{}).Validate(false); err == nil {
		t.Fatal("empty encodings accepted")
	}
	if err := NewClientEncodings([]int32{0}).Validate(false); err == nil {
		t.Fatal("Raw-only client accepted")
	}
	if err := NewClientEncodings([]int32{EncodingTight, -32}).Validate(false); err != nil {
		t.Fatalf("Tight+quality rejected: %v", err)
	}
	if err := NewClientEncodings([]int32{EncodingTight}).Validate(false); err == nil {
		t.Fatal("Tight without quality accepted")
	}
	if err := NewClientEncodings([]int32{EncodingJPEG, -32}).Validate(false); err != nil {
		t.Fatalf("JPEG+quality rejected: %v", err)
	}
	if err := NewClientEncodings([]int32{0}).Validate(true); err != nil {
		t.Fatalf("AllowRaw rejected: %v", err)
	}
}

func TestEncodeTightJPEGLength(t *testing.T) {
	tests := []struct {
		length int
		want   []byte
	}{
		{0, []byte{0x9F, 0x00}},
		{127, []byte{0x9F, 0x7F}},
		{128, []byte{0x9F, 0x80, 0x01}},
		{16383, []byte{0x9F, 0xFF, 0x7F}},
		{16384, []byte{0x9F, 0x80, 0x80, 0x01}},
		{4194303, []byte{0x9F, 0xFF, 0xFF, 0xFF}},
	}
	for _, test := range tests {
		got, err := EncodeTightJPEGLength(test.length)
		if err != nil {
			t.Fatalf("EncodeTightJPEGLength(%d): %v", test.length, err)
		}
		if !bytes.Equal(got, test.want) {
			t.Fatalf("EncodeTightJPEGLength(%d) = %x, want %x", test.length, got, test.want)
		}
	}
	if _, err := EncodeTightJPEGLength(4194304); err == nil {
		t.Fatal("oversized Tight payload accepted")
	}
}

type recordingHandler struct {
	mu          sync.Mutex
	keys        [][2]any
	qemu        [][3]any
	pointers    [][4]int
	cuts        []string
	encodings   ClientEncodings
	fbRequests  int
	contUpdates bool
}

func (h *recordingHandler) OnKeyEvent(keysym uint32, down bool) error {
	h.mu.Lock()
	h.keys = append(h.keys, [2]any{keysym, down})
	h.mu.Unlock()
	return nil
}
func (h *recordingHandler) OnQEMUEvent(subType uint8, down bool, code uint32) error {
	h.mu.Lock()
	h.qemu = append(h.qemu, [3]any{subType, down, code})
	h.mu.Unlock()
	return nil
}
func (h *recordingHandler) OnPointerEvent(buttons, extButtons uint8, x, y uint16) error {
	h.mu.Lock()
	h.pointers = append(h.pointers, [4]int{int(buttons), int(extButtons), int(x), int(y)})
	h.mu.Unlock()
	return nil
}
func (h *recordingHandler) OnClientCutText(text string) error {
	h.mu.Lock()
	h.cuts = append(h.cuts, text)
	h.mu.Unlock()
	return nil
}
func (h *recordingHandler) OnSetEncodings(encodings ClientEncodings) error {
	h.mu.Lock()
	h.encodings = encodings
	h.mu.Unlock()
	return nil
}
func (h *recordingHandler) OnFramebufferUpdateRequest(incremental bool, x, y, width, height uint16) error {
	h.mu.Lock()
	h.fbRequests++
	h.mu.Unlock()
	return nil
}
func (h *recordingHandler) OnContinuousUpdates(enabled bool) error {
	h.mu.Lock()
	h.contUpdates = enabled
	h.mu.Unlock()
	return nil
}

func testHandshakeInput() []byte {
	input := []byte("RFB 003.008\n")
	input = append(input, SecurityNone, 1)
	return input
}

func appendSetEncodings(input []byte, encodings ...int32) []byte {
	input = append(input, MsgSetEncodings, 0, 0, 0)
	binary.BigEndian.PutUint16(input[len(input)-2:], uint16(len(encodings)))
	for _, encoding := range encodings {
		var raw [4]byte
		binary.BigEndian.PutUint32(raw[:], uint32(encoding))
		input = append(input, raw[:]...)
	}
	return input
}

func TestSetEncodingsWritesPseudoRects(t *testing.T) {
	input := testHandshakeInput()
	input = appendSetEncodings(input, EncodingTight, -32, EncodingExtKeys, EncodingExtMouse, EncodingContUpdates)
	conn := newScriptedConn(input)
	handler := &recordingHandler{}
	server := NewServer(conn, Options{Security: SecurityOptions{NoneAllowed: true}})
	server.SetHandler(handler)
	if err := server.Serve(context.Background()); !IsClosed(err) {
		t.Fatalf("Serve: %v", err)
	}

	output := conn.output.Bytes()
	pos := len(ServerVersion) + 2 + 4
	init, err := ReadServerInit(bytes.NewReader(output[pos:]))
	if err != nil {
		t.Fatalf("ReadServerInit: %v", err)
	}
	pos += 24 + len(init.Name)
	if pos >= len(output) || output[pos] != MsgEnableContUpdates {
		t.Fatalf("missing ContUpdates capability: %x", output[pos:])
	}
	pos++
	want := []int32{EncodingExtKeys, EncodingExtMouse}
	for _, encoding := range want {
		if pos+16 > len(output) {
			t.Fatalf("missing pseudo-rect %d", encoding)
		}
		if got := int32(binary.BigEndian.Uint32(output[pos+12:])); got != encoding {
			t.Fatalf("pseudo encoding = %d, want %d", got, encoding)
		}
		pos += 16
	}
	if handler.encodings.HasTight != true || handler.encodings.JPEGQuality != 10 {
		t.Fatalf("handler encodings = %+v", handler.encodings)
	}
}

func TestQEMUAndExtendedMouseMessages(t *testing.T) {
	input := testHandshakeInput()
	input = appendSetEncodings(input, EncodingTight, -32, EncodingExtMouse)
	// PointerEvent with marker bit and extra button byte.
	input = append(input, MsgPointerEvent, 0x81, 0x01, 0x02, 0x03, 0x04, 0x01)
	// QEMU Extended Key Event: subtype 0, down, keysym, AT1 code 0x1c.
	input = append(input, MsgQEMUKeyEvent, 0, 0, 1, 0, 0, 0, 0x41, 0, 0, 0, 0x1c)
	conn := newScriptedConn(input)
	handler := &recordingHandler{}
	server := NewServer(conn, Options{Security: SecurityOptions{NoneAllowed: true}})
	server.SetHandler(handler)
	if err := server.Serve(context.Background()); !IsClosed(err) {
		t.Fatalf("Serve: %v", err)
	}
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if len(handler.pointers) != 1 {
		t.Fatalf("pointers = %v", handler.pointers)
	}
	pointer := handler.pointers[0]
	if pointer[0] != 0x1 || pointer[1] != 0x1 || pointer[2] != 0x0102 || pointer[3] != 0x0304 {
		t.Fatalf("pointer = %v", pointer)
	}
	if len(handler.qemu) != 1 || handler.qemu[0][0] != uint8(0) ||
		handler.qemu[0][1] != true || handler.qemu[0][2] != uint32(0x1c) {
		t.Fatalf("qemu = %v", handler.qemu)
	}
}

func TestContUpdatesDisableMessage(t *testing.T) {
	input := testHandshakeInput()
	input = appendSetEncodings(input, EncodingTight, -32, EncodingContUpdates)
	// Disable continuous updates: message + enabled + x/y/width/height.
	input = append(input, MsgEnableContUpdates, 0, 0, 0, 0, 0, 0, 32, 0, 24)
	conn := newScriptedConn(input)
	handler := &recordingHandler{}
	server := NewServer(conn, Options{Security: SecurityOptions{NoneAllowed: true}})
	server.SetHandler(handler)
	if err := server.Serve(context.Background()); !IsClosed(err) {
		t.Fatalf("Serve: %v", err)
	}
	handler.mu.Lock()
	disabled := !handler.contUpdates
	handler.mu.Unlock()
	if !disabled {
		t.Fatal("continuous updates stayed enabled")
	}
}

func TestNoSetEncodingsTimeout(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()
	server := NewServer(serverConn, Options{
		Security:            SecurityOptions{NoneAllowed: true},
		SetEncodingsTimeout: 100 * time.Millisecond,
	})
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(context.Background()) }()

	client := clientConn
	if _, err := io.ReadFull(client, make([]byte, len(ServerVersion))); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(client, "RFB 003.008\n"); err != nil {
		t.Fatal(err)
	}
	head := make([]byte, 2)
	if _, err := io.ReadFull(client, head); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(client, string([]byte{SecurityNone})); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(client, make([]byte, 4)); err != nil { // security result
		t.Fatal(err)
	}
	if _, err := io.WriteString(client, string([]byte{1})); err != nil { // shared flag
		t.Fatal(err)
	}
	if _, err := ReadServerInit(client); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-errCh:
		if err == nil || !strings.Contains(err.Error(), "no SetEncodings") {
			t.Fatalf("Serve error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not close the connection")
	}
}
