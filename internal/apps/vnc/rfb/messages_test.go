package rfb

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestReadSetPixelFormat(t *testing.T) {
	pixel := DefaultPixelFormat()
	marshaled := pixel.marshal()
	payload := append([]byte{0, 0, 0}, marshaled[:]...)

	got, err := readSetPixelFormat(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("readSetPixelFormat: %v", err)
	}
	if got != pixel {
		t.Fatalf("pixel format = %+v, want %+v", got, pixel)
	}
}

func TestReadSetPixelFormatShort(t *testing.T) {
	if _, err := readSetPixelFormat(bytes.NewReader([]byte{0, 0, 0})); err == nil {
		t.Fatal("readSetPixelFormat accepted a short message")
	}
}

func TestReadSetEncodings(t *testing.T) {
	encodings := []int32{-223, 0, 7, 21}
	var payload bytes.Buffer
	payload.Write([]byte{0})
	if err := binary.Write(&payload, binary.BigEndian, uint16(len(encodings))); err != nil {
		t.Fatal(err)
	}
	for _, encoding := range encodings {
		if err := binary.Write(&payload, binary.BigEndian, encoding); err != nil {
			t.Fatal(err)
		}
	}

	got, err := readSetEncodings(&payload)
	if err != nil {
		t.Fatalf("readSetEncodings: %v", err)
	}
	if len(got) != len(encodings) {
		t.Fatalf("encodings = %v", got)
	}
	for i := range got {
		if got[i] != encodings[i] {
			t.Fatalf("encodings = %v, want %v", got, encodings)
		}
	}
}

func TestReadSetEncodingsLimits(t *testing.T) {
	for _, count := range []uint16{0, 1025} {
		var payload bytes.Buffer
		payload.Write([]byte{0})
		if err := binary.Write(&payload, binary.BigEndian, count); err != nil {
			t.Fatal(err)
		}
		if _, err := readSetEncodings(&payload); err == nil {
			t.Fatalf("readSetEncodings accepted count %d", count)
		}
	}
}

func TestReadFramebufferUpdateRequest(t *testing.T) {
	payload := []byte{
		1,          // incremental
		0x00, 0x0a, // x
		0x00, 0x0b, // y
		0x01, 0x40, // width
		0x00, 0xf0, // height
	}
	request, err := readFramebufferUpdateRequest(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("readFramebufferUpdateRequest: %v", err)
	}
	if !request.Incremental || request.X != 10 || request.Y != 11 || request.Width != 320 || request.Height != 240 {
		t.Fatalf("request = %+v", request)
	}
}

func TestReadKeyEvent(t *testing.T) {
	payload := []byte{1, 0, 0, 0, 0, 0x00, 0x41}
	event, err := readKeyEvent(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("readKeyEvent: %v", err)
	}
	if !event.Down || event.Key != 0x41 {
		t.Fatalf("event = %+v", event)
	}
}

func TestReadPointerEvent(t *testing.T) {
	payload := []byte{0x05, 0x01, 0x02, 0x03, 0x04}
	event, err := readPointerEvent(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("readPointerEvent: %v", err)
	}
	if event.Buttons != 5 || event.X != 0x102 || event.Y != 0x304 {
		t.Fatalf("event = %+v", event)
	}
}

func TestReadClientCutText(t *testing.T) {
	payload := []byte{0, 0, 0, 0, 0, 0, 5, 'h', 'e', 'l', 'l', 'o'}
	text, err := readClientCutText(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("readClientCutText: %v", err)
	}
	if text != "hello" {
		t.Fatalf("text = %q", text)
	}
}

func TestWriteFramebufferUpdateRawBlack(t *testing.T) {
	var out bytes.Buffer
	rect := Rectangle{X: 10, Y: 20, Width: 3, Height: 4}
	if err := WriteFramebufferUpdateRawBlack(&out, rect, 2); err != nil {
		t.Fatalf("WriteFramebufferUpdateRawBlack: %v", err)
	}
	data := out.Bytes()
	if len(data) != 16+3*4*2 {
		t.Fatalf("message length = %d", len(data))
	}
	if data[0] != 0 || data[1] != 0 {
		t.Fatalf("header = %v", data[:2])
	}
	if got := binary.BigEndian.Uint16(data[2:]); got != 1 {
		t.Fatalf("number of rectangles = %d", got)
	}
	if got := binary.BigEndian.Uint16(data[4:]); got != 10 {
		t.Fatalf("x = %d", got)
	}
	if got := binary.BigEndian.Uint16(data[6:]); got != 20 {
		t.Fatalf("y = %d", got)
	}
	if got := binary.BigEndian.Uint16(data[8:]); got != 3 {
		t.Fatalf("width = %d", got)
	}
	if got := binary.BigEndian.Uint16(data[10:]); got != 4 {
		t.Fatalf("height = %d", got)
	}
	if got := int32(binary.BigEndian.Uint32(data[12:])); got != EncodingRaw {
		t.Fatalf("encoding = %d", got)
	}
	for i, value := range data[16:] {
		if value != 0 {
			t.Fatalf("pixel byte %d = %d, want 0", i, value)
		}
	}
}

func TestServerInitRoundTrip(t *testing.T) {
	want := ServerInit{
		Width:       800,
		Height:      600,
		PixelFormat: DefaultPixelFormat(),
		Name:        "PiKVM",
	}
	var out bytes.Buffer
	if err := WriteServerInit(&out, want); err != nil {
		t.Fatalf("WriteServerInit: %v", err)
	}
	got, err := ReadServerInit(&out)
	if err != nil {
		t.Fatalf("ReadServerInit: %v", err)
	}
	if got != want {
		t.Fatalf("ServerInit = %+v, want %+v", got, want)
	}
}
