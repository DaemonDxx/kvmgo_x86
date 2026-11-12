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

// maxTightJPEGBytes is the largest JPEG payload representable by a three-byte
// Tight length. It matches the Python server's limit.
const maxTightJPEGBytes = 4194303

// Rectangle is a framebuffer update rectangle.
type Rectangle struct {
	X      uint16
	Y      uint16
	Width  uint16
	Height uint16
}

// writeFramebufferUpdateHeader writes a single-rectangle FramebufferUpdate
// header with the given encoding.
func writeFramebufferUpdateHeader(w io.Writer, rect Rectangle, encoding int32) error {
	var head [16]byte
	head[0] = 0 // FramebufferUpdate
	head[1] = 0 // padding
	binary.BigEndian.PutUint16(head[2:], 1)
	binary.BigEndian.PutUint16(head[4:], rect.X)
	binary.BigEndian.PutUint16(head[6:], rect.Y)
	binary.BigEndian.PutUint16(head[8:], rect.Width)
	binary.BigEndian.PutUint16(head[10:], rect.Height)
	binary.BigEndian.PutUint32(head[12:], uint32(encoding))
	if _, err := w.Write(head[:]); err != nil {
		return fmt.Errorf("can't write framebuffer update header: %w", err)
	}
	return nil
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
	if err := writeFramebufferUpdateHeader(w, rect, EncodingRaw); err != nil {
		return err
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

// EncodeTightJPEGLength encodes a Tight compressed-length prefix for JPEG
// data. The three compact forms mirror the Tight specification and the Python
// server implementation.
func EncodeTightJPEGLength(length int) ([]byte, error) {
	if length < 0 || length > maxTightJPEGBytes {
		return nil, fmt.Errorf("Tight JPEG payload is too large: %d", length)
	}
	switch {
	case length <= 127:
		return []byte{0b10011111, byte(length & 0x7F)}, nil
	case length <= 16383:
		return []byte{
			0b10011111,
			byte(length&0x7F) | 0x80,
			byte(length >> 7 & 0x7F),
		}, nil
	default:
		return []byte{
			0b10011111,
			byte(length&0x7F) | 0x80,
			byte(length>>7&0x7F) | 0x80,
			byte(length >> 14 & 0xFF),
		}, nil
	}
}

// WriteFramebufferUpdateJPEG writes a plain JPEG rectangle.
func WriteFramebufferUpdateJPEG(w io.Writer, rect Rectangle, data []byte) error {
	if err := writeFramebufferUpdateHeader(w, rect, EncodingJPEG); err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("can't write JPEG data: %w", err)
	}
	return nil
}

// WriteFramebufferUpdateTightJPEG writes a Tight rectangle carrying JPEG data
// with the "jpeg" compression flag and no filtering or palette.
func WriteFramebufferUpdateTightJPEG(w io.Writer, rect Rectangle, data []byte) error {
	length, err := EncodeTightJPEGLength(len(data))
	if err != nil {
		return err
	}
	if err := writeFramebufferUpdateHeader(w, rect, EncodingTight); err != nil {
		return err
	}
	if _, err := w.Write(length); err != nil {
		return fmt.Errorf("can't write Tight length: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("can't write Tight JPEG data: %w", err)
	}
	return nil
}

// WriteFramebufferUpdateH264 writes an Open H.264 rectangle.
func WriteFramebufferUpdateH264(w io.Writer, rect Rectangle, data []byte, reset bool) error {
	if err := writeFramebufferUpdateHeader(w, rect, EncodingH264); err != nil {
		return err
	}
	var flags [8]byte
	binary.BigEndian.PutUint32(flags[0:], uint32(len(data)))
	if reset {
		binary.BigEndian.PutUint32(flags[4:], 1)
	}
	if _, err := w.Write(flags[:]); err != nil {
		return fmt.Errorf("can't write H264 length: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("can't write H264 data: %w", err)
	}
	return nil
}

// WriteFramebufferUpdateResize writes a DesktopSize pseudo-rectangle.
func WriteFramebufferUpdateResize(w io.Writer, width, height uint16) error {
	return writeFramebufferUpdateHeader(w, Rectangle{Width: width, Height: height}, EncodingResize)
}

// WriteFramebufferUpdateRename writes a DesktopName pseudo-rectangle.
func WriteFramebufferUpdateRename(w io.Writer, name string) error {
	if err := writeFramebufferUpdateHeader(w, Rectangle{}, EncodingRename); err != nil {
		return err
	}
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(name)))
	if _, err := w.Write(length[:]); err != nil {
		return fmt.Errorf("can't write desktop name length: %w", err)
	}
	if _, err := io.WriteString(w, name); err != nil {
		return fmt.Errorf("can't write desktop name: %w", err)
	}
	return nil
}

// WriteFramebufferUpdateLEDs writes a QEMU LED State pseudo-rectangle.
func WriteFramebufferUpdateLEDs(w io.Writer, caps, scroll, num bool) error {
	if err := writeFramebufferUpdateHeader(w, Rectangle{}, EncodingLEDs); err != nil {
		return err
	}
	var state byte
	if scroll {
		state |= 1
	}
	if num {
		state |= 1 << 1
	}
	if caps {
		state |= 1 << 2
	}
	if _, err := w.Write([]byte{state}); err != nil {
		return fmt.Errorf("can't write LEDs state: %w", err)
	}
	return nil
}
