package rfb

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Client-to-server message types.
const (
	MsgSetPixelFormat    uint8 = 0
	MsgSetEncodings      uint8 = 2
	MsgFramebufferUpdate uint8 = 3
	MsgKeyEvent          uint8 = 4
	MsgPointerEvent      uint8 = 5
	MsgClientCutText     uint8 = 6
	MsgEnableContUpdates uint8 = 150
	MsgQEMUKeyEvent      uint8 = 255
)

// maxCutTextSize bounds ClientCutText payloads. Real clipboard updates are
// far smaller, and the limit prevents an accidental huge allocation.
const maxCutTextSize = 16 << 20

type framebufferUpdateRequest struct {
	Incremental bool
	X           uint16
	Y           uint16
	Width       uint16
	Height      uint16
}

type keyEvent struct {
	Down bool
	Key  uint32
}

type pointerEvent struct {
	Buttons    uint8
	ExtButtons uint8
	X          uint16
	Y          uint16
}

type enableContinuousUpdates struct {
	Enabled bool
}

type qemuKeyEvent struct {
	SubType uint8
	Down    bool
	Code    uint32
}

func readSetPixelFormat(r io.Reader) (PixelFormat, error) {
	var buf [19]byte // 3 bytes padding + 16-byte pixel format
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return PixelFormat{}, fmt.Errorf("can't read SetPixelFormat: %w", err)
	}
	var pixel PixelFormat
	if err := pixel.unmarshal(buf[3:]); err != nil {
		return PixelFormat{}, fmt.Errorf("can't read SetPixelFormat: %w", err)
	}
	return pixel, nil
}

func readSetEncodings(r io.Reader) ([]int32, error) {
	var head [3]byte // 1 byte padding + uint16 count
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, fmt.Errorf("can't read SetEncodings header: %w", err)
	}
	count := int(binary.BigEndian.Uint16(head[1:]))
	if count == 0 {
		return nil, fmt.Errorf("empty encodings list received")
	}
	if count > 1024 {
		return nil, fmt.Errorf("too many encodings: %d", count)
	}
	raw := make([]byte, count*4)
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, fmt.Errorf("can't read SetEncodings list: %w", err)
	}
	encodings := make([]int32, count)
	for i := range encodings {
		encodings[i] = int32(binary.BigEndian.Uint32(raw[i*4:]))
	}
	return encodings, nil
}

func readFramebufferUpdateRequest(r io.Reader) (framebufferUpdateRequest, error) {
	var buf [9]byte // incremental flag + x/y/width/height
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return framebufferUpdateRequest{}, fmt.Errorf("can't read FramebufferUpdateRequest: %w", err)
	}
	return framebufferUpdateRequest{
		Incremental: buf[0] != 0,
		X:           binary.BigEndian.Uint16(buf[1:]),
		Y:           binary.BigEndian.Uint16(buf[3:]),
		Width:       binary.BigEndian.Uint16(buf[5:]),
		Height:      binary.BigEndian.Uint16(buf[7:]),
	}, nil
}

func readKeyEvent(r io.Reader) (keyEvent, error) {
	var buf [7]byte // down flag + 2 bytes padding + uint32 key
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return keyEvent{}, fmt.Errorf("can't read KeyEvent: %w", err)
	}
	return keyEvent{Down: buf[0] != 0, Key: binary.BigEndian.Uint32(buf[3:])}, nil
}

func readPointerEvent(r io.Reader) (pointerEvent, error) {
	var buf [5]byte // buttons + x + y
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return pointerEvent{}, fmt.Errorf("can't read PointerEvent: %w", err)
	}
	return pointerEvent{
		Buttons: buf[0],
		X:       binary.BigEndian.Uint16(buf[1:]),
		Y:       binary.BigEndian.Uint16(buf[3:]),
	}, nil
}

func readEnableContinuousUpdates(r io.Reader) (enableContinuousUpdates, error) {
	var buf [9]byte // enabled + x/y/width/height
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return enableContinuousUpdates{}, fmt.Errorf("can't read EnableContinuousUpdates: %w", err)
	}
	return enableContinuousUpdates{Enabled: buf[0] != 0}, nil
}

func readQEMUKeyEvent(r io.Reader) (qemuKeyEvent, error) {
	var buf [11]byte // subtype + down + keysym + keycode
	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return qemuKeyEvent{}, fmt.Errorf("can't read QEMU key event: %w", err)
	}
	return qemuKeyEvent{
		SubType: buf[0],
		Down:    binary.BigEndian.Uint16(buf[1:]) != 0,
		// The keysym is intentionally skipped; PiKVM forwards the AT1 keycode.
		Code: binary.BigEndian.Uint32(buf[7:]),
	}, nil
}

func readClientCutText(r io.Reader) (string, error) {
	var head [7]byte // 3 bytes padding + uint32 length
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", fmt.Errorf("can't read ClientCutText header: %w", err)
	}
	length := binary.BigEndian.Uint32(head[3:])
	if length > maxCutTextSize {
		return "", fmt.Errorf("ClientCutText is too long: %d bytes", length)
	}
	text := make([]byte, length)
	if _, err := io.ReadFull(r, text); err != nil {
		return "", fmt.Errorf("can't read ClientCutText data: %w", err)
	}
	return string(text), nil
}
