package rfb

import (
	"encoding/binary"
	"fmt"
	"io"
)

// PixelFormat is the 16-byte RFB pixel format structure.
type PixelFormat struct {
	BitsPerPixel uint8
	Depth        uint8
	BigEndian    bool
	TrueColor    bool
	RedMax       uint16
	GreenMax     uint16
	BlueMax      uint16
	RedShift     uint8
	GreenShift   uint8
	BlueShift    uint8
}

// DefaultPixelFormat is the 32-bit little-endian true-colour format used by
// PiKVM (and by the Python server): 8 bits per channel at shifts 16/8/0.
func DefaultPixelFormat() PixelFormat {
	return PixelFormat{
		BitsPerPixel: 32,
		Depth:        24,
		BigEndian:    false,
		TrueColor:    true,
		RedMax:       255,
		GreenMax:     255,
		BlueMax:      255,
		RedShift:     16,
		GreenShift:   8,
		BlueShift:    0,
	}
}

func (p PixelFormat) marshal() [16]byte {
	var buf [16]byte
	buf[0] = p.BitsPerPixel
	buf[1] = p.Depth
	if p.BigEndian {
		buf[2] = 1
	}
	if p.TrueColor {
		buf[3] = 1
	}
	binary.BigEndian.PutUint16(buf[4:], p.RedMax)
	binary.BigEndian.PutUint16(buf[6:], p.GreenMax)
	binary.BigEndian.PutUint16(buf[8:], p.BlueMax)
	buf[10] = p.RedShift
	buf[11] = p.GreenShift
	buf[12] = p.BlueShift
	return buf
}

func (p *PixelFormat) unmarshal(buf []byte) error {
	if len(buf) < 16 {
		return fmt.Errorf("short pixel format: %d bytes", len(buf))
	}
	p.BitsPerPixel = buf[0]
	p.Depth = buf[1]
	p.BigEndian = buf[2] != 0
	p.TrueColor = buf[3] != 0
	p.RedMax = binary.BigEndian.Uint16(buf[4:])
	p.GreenMax = binary.BigEndian.Uint16(buf[6:])
	p.BlueMax = binary.BigEndian.Uint16(buf[8:])
	p.RedShift = buf[10]
	p.GreenShift = buf[11]
	p.BlueShift = buf[12]
	return nil
}

// ServerInit is the message sent after successful authentication.
type ServerInit struct {
	Width       uint16
	Height      uint16
	PixelFormat PixelFormat
	Name        string
}

// WriteServerInit writes a ServerInit message.
func WriteServerInit(w io.Writer, init ServerInit) error {
	var head [24]byte
	binary.BigEndian.PutUint16(head[0:], init.Width)
	binary.BigEndian.PutUint16(head[2:], init.Height)
	pixel := init.PixelFormat.marshal()
	copy(head[4:], pixel[:])
	binary.BigEndian.PutUint32(head[20:], uint32(len(init.Name)))
	if _, err := w.Write(head[:]); err != nil {
		return fmt.Errorf("can't write server init header: %w", err)
	}
	if _, err := io.WriteString(w, init.Name); err != nil {
		return fmt.Errorf("can't write server name: %w", err)
	}
	return nil
}

// ReadServerInit reads a ServerInit message. It is used by tests and by
// callers that need to speak to an RFB server.
func ReadServerInit(r io.Reader) (ServerInit, error) {
	var init ServerInit
	var head [24]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return init, fmt.Errorf("can't read server init header: %w", err)
	}
	init.Width = binary.BigEndian.Uint16(head[0:])
	init.Height = binary.BigEndian.Uint16(head[2:])
	if err := init.PixelFormat.unmarshal(head[4:20]); err != nil {
		return init, err
	}
	length := binary.BigEndian.Uint32(head[20:])
	if length > 1<<20 {
		return init, fmt.Errorf("server name is too long: %d bytes", length)
	}
	name := make([]byte, length)
	if _, err := io.ReadFull(r, name); err != nil {
		return init, fmt.Errorf("can't read server name: %w", err)
	}
	init.Name = string(name)
	return init, nil
}
