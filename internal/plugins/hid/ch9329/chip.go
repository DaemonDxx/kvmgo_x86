package ch9329

import (
	"fmt"
	"io"
	"time"

	"go.bug.st/serial"
)

const (
	frameHeader0 = 0x57
	frameHeader1 = 0xAB

	// CmdGetInfo is sent when there is no pending command; also used for LED
	// and online status polling.
	CmdGetInfo = "\x00\x01\x00"
	// CmdReset resets the CH9329 chip.
	CmdReset = "\x00\x0F\x00"
)

// ChipResponseError is returned when the chip response is malformed or reports
// an error.
type ChipResponseError struct {
	Msg string
}

func (e *ChipResponseError) Error() string { return e.Msg }

// ErrorName matches the Python exception class name.
func (e *ChipResponseError) ErrorName() string { return "ChipResponseError" }

func chipError(format string, args ...any) error {
	return &ChipResponseError{Msg: fmt.Sprintf(format, args...)}
}

// Port is the subset of serial.Port used by the CH9329 protocol. Keeping it
// narrow makes the protocol testable without real hardware.
type Port interface {
	io.ReadWriteCloser
	SetReadTimeout(timeout time.Duration) error
}

// OpenFunc opens a serial port. It is a variable so tests can inject a mock.
type OpenFunc func(device string, mode *serial.Mode) (Port, error)

// Chip describes a CH9329 connection.
type Chip struct {
	Device      string
	Speed       int
	ReadTimeout time.Duration
	OpenFn      OpenFunc
}

// NewChip builds a Chip description.
func NewChip(device string, speed int, readTimeout time.Duration) *Chip {
	return &Chip{Device: device, Speed: speed, ReadTimeout: readTimeout}
}

// Open opens the serial port and configures the read timeout.
func (c *Chip) Open() (Port, error) {
	openFn := c.OpenFn
	if openFn == nil {
		openFn = func(device string, mode *serial.Mode) (Port, error) {
			return serial.Open(device, mode)
		}
	}
	port, err := openFn(c.Device, &serial.Mode{BaudRate: c.Speed})
	if err != nil {
		return nil, err
	}
	timeout := c.ReadTimeout
	if timeout <= 0 {
		timeout = serial.NoTimeout
	}
	if err := port.SetReadTimeout(timeout); err != nil {
		_ = port.Close()
		return nil, err
	}
	return port, nil
}

// Checksum returns sum(data) % 256.
func Checksum(data []byte) byte {
	var sum int
	for _, b := range data {
		sum += int(b)
	}
	return byte(sum % 256)
}

// MakeFrame wraps a command into the CH9329 wire format:
// 0x57 0xAB + cmd + checksum.
func MakeFrame(cmd []byte) []byte {
	if len(cmd) == 0 {
		cmd = []byte(CmdGetInfo)
	}
	frame := make([]byte, 0, len(cmd)+3)
	frame = append(frame, frameHeader0, frameHeader1)
	frame = append(frame, cmd...)
	frame = append(frame, Checksum(frame))
	return frame
}

// ChipConnection performs request/response exchanges over an open port.
type ChipConnection struct {
	port Port
}

// NewChipConnection wraps an open port.
func NewChipConnection(port Port) *ChipConnection {
	return &ChipConnection{port: port}
}

// Xfer sends a command (or GET_INFO when cmd is empty) and parses the
// response. It returns the LED byte for info responses, or -1 otherwise.
func (c *ChipConnection) Xfer(cmd []byte) (int, error) {
	frame := MakeFrame(cmd)
	if err := writeAll(c.port, frame); err != nil {
		return 0, err
	}
	return c.recv()
}

func (c *ChipConnection) recv() (int, error) {
	data := make([]byte, 5)
	if err := readExact(c.port, data); err != nil {
		return 0, chipError("Too short response, HID might be disconnected")
	}
	if data[4] != 0 {
		rest := make([]byte, int(data[4])+1)
		if err := readExact(c.port, rest); err != nil {
			return 0, chipError("Too short response, HID might be disconnected")
		}
		data = append(data, rest...)
	}
	if len(data) < 2 {
		return 0, chipError("Too short response, HID might be disconnected")
	}
	if Checksum(data[:len(data)-1]) != data[len(data)-1] {
		return 0, chipError("Invalid response checksum")
	}
	if len(data) > 5 && data[4] == 1 && data[5] != 0 {
		return 0, chipError("Response error code = %d", data[5])
	}
	if data[3] == 0x81 && len(data) > 7 {
		return int(data[7]), nil
	}
	return -1, nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// readExact reads exactly len(buf) bytes. serial.Port returns (0, nil) on a
// read timeout, so io.ReadFull cannot be used here: it would spin forever.
func readExact(r io.Reader, buf []byte) error {
	filled := 0
	for filled < len(buf) {
		n, err := r.Read(buf[filled:])
		filled += n
		if filled == len(buf) {
			return nil
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
	}
	return nil
}
