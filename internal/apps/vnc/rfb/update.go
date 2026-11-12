package rfb

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Raw encoding identifier.
const EncodingRaw int32 = 0

// maxRawFrameBytes bounds a single raw framebuffer update. It protects the
// server from a malicious client requesting an enormous rectangle.
const maxRawFrameBytes = 256 << 20

// Rectangle is a framebuffer update rectangle.
type Rectangle struct {
	X      uint16
	Y      uint16
	Width  uint16
	Height uint16
}

// WriteFramebufferUpdateRawBlack writes a single Raw rectangle filled with
// black pixels. bytesPerPixel must match the client pixel format (2 for
// 16bpp, 4 for 32bpp).
func WriteFramebufferUpdateRawBlack(w io.Writer, rect Rectangle, bytesPerPixel uint8) error {
	if bytesPerPixel == 0 {
		return fmt.Errorf("invalid bytes per pixel")
	}
	size := int64(rect.Width) * int64(rect.Height) * int64(bytesPerPixel)
	if size > maxRawFrameBytes {
		return fmt.Errorf("raw framebuffer update is too large: %d bytes", size)
	}

	var head [12]byte
	head[0] = 0 // FramebufferUpdate
	head[1] = 0 // padding
	binary.BigEndian.PutUint16(head[2:], 1)
	binary.BigEndian.PutUint16(head[4:], rect.X)
	binary.BigEndian.PutUint16(head[6:], rect.Y)
	binary.BigEndian.PutUint16(head[8:], rect.Width)
	binary.BigEndian.PutUint16(head[10:], rect.Height)
	if _, err := w.Write(head[:]); err != nil {
		return fmt.Errorf("can't write framebuffer update: %w", err)
	}

	var encoding [4]byte
	binary.BigEndian.PutUint32(encoding[:], uint32(EncodingRaw))
	if _, err := w.Write(encoding[:]); err != nil {
		return fmt.Errorf("can't write raw encoding: %w", err)
	}

	zeros := make([]byte, 4096)
	for remaining := size; remaining > 0; {
		chunk := int64(len(zeros))
		if remaining < chunk {
			chunk = remaining
		}
		if _, err := w.Write(zeros[:chunk]); err != nil {
			return fmt.Errorf("can't write raw pixels: %w", err)
		}
		remaining -= chunk
	}
	return nil
}
