package rfb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// scriptedConn reads a preloaded client script and captures server output.
type scriptedConn struct {
	reader *bytes.Reader
	output bytes.Buffer
}

func newScriptedConn(input []byte) *scriptedConn {
	return &scriptedConn{reader: bytes.NewReader(input)}
}

func (c *scriptedConn) Read(buf []byte) (int, error)  { return c.reader.Read(buf) }
func (c *scriptedConn) Write(buf []byte) (int, error) { return c.output.Write(buf) }
func (c *scriptedConn) Close() error                  { return nil }
func (c *scriptedConn) LocalAddr() net.Addr           { return scriptedAddr("local") }
func (c *scriptedConn) RemoteAddr() net.Addr          { return scriptedAddr("remote") }
func (c *scriptedConn) SetDeadline(time.Time) error   { return nil }
func (c *scriptedConn) SetReadDeadline(time.Time) error {
	return nil
}
func (c *scriptedConn) SetWriteDeadline(time.Time) error {
	return nil
}

type scriptedAddr string

func (a scriptedAddr) Network() string { return "scripted" }
func (a scriptedAddr) String() string  { return string(a) }

func testSecurity() SecurityOptions {
	return SecurityOptions{NoneAllowed: true}
}

func TestHandshakeNoneVersions(t *testing.T) {
	tests := []struct {
		name            string
		clientVersion   string
		effective       Version
		selection       []byte
		securityResult  bool
		securityTypeLen int
	}{
		{"3.3", "RFB 003.003\n", Version33, nil, false, 4},
		{"3.5 as 3.3", "RFB 003.005\n", Version33, nil, false, 4},
		{"3.7", "RFB 003.007\n", Version37, []byte{SecurityNone}, true, 2},
		{"3.8", "RFB 003.008\n", Version38, []byte{SecurityNone}, true, 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := append([]byte(test.clientVersion), test.selection...)
			input = append(input, 1) // shared flag
			conn := newScriptedConn(input)

			server := NewServer(conn, Options{Security: testSecurity()})
			if err := server.Handshake(context.Background()); err != nil {
				t.Fatalf("Handshake: %v", err)
			}
			if server.Version() != test.effective {
				t.Fatalf("version = %v, want %v", server.Version(), test.effective)
			}

			output := conn.output.Bytes()
			if !bytes.HasPrefix(output, []byte(ServerVersion)) {
				t.Fatalf("output = %q", output)
			}
			pos := len(ServerVersion)
			if test.effective == Version33 {
				if got := binary.BigEndian.Uint32(output[pos:]); got != uint32(SecurityNone) {
					t.Fatalf("security type = %d", got)
				}
			} else {
				if output[pos] != 1 || output[pos+1] != SecurityNone {
					t.Fatalf("security types = %v", output[pos:pos+2])
				}
				if test.securityResult {
					if got := binary.BigEndian.Uint32(output[pos+2:]); got != 0 {
						t.Fatalf("security result = %d", got)
					}
				}
			}
			pos += test.securityTypeLen
			if test.securityResult {
				pos += 4
			}
			init, err := ReadServerInit(bytes.NewReader(output[pos:]))
			if err != nil {
				t.Fatalf("ReadServerInit: %v", err)
			}
			if init.Width != 800 || init.Height != 600 || init.Name != "PiKVM" {
				t.Fatalf("ServerInit = %+v", init)
			}
			if init.PixelFormat != DefaultPixelFormat() {
				t.Fatalf("pixel format = %+v", init.PixelFormat)
			}
		})
	}
}

func TestHandshakeNoSecurityTypes(t *testing.T) {
	for _, version := range []string{"RFB 003.003\n", "RFB 003.008\n"} {
		t.Run(version[:11], func(t *testing.T) {
			conn := newScriptedConn([]byte(version))
			server := NewServer(conn, Options{})
			err := server.Handshake(context.Background())
			if !errors.Is(err, ErrNoSecurityTypes) {
				t.Fatalf("Handshake error = %v", err)
			}
			output := conn.output.Bytes()
			pos := len(ServerVersion)
			if version == "RFB 003.003\n" {
				if got := binary.BigEndian.Uint32(output[pos:]); got != 0 {
					t.Fatalf("security types = %d", got)
				}
				pos += 4
			} else {
				if output[pos] != 0 {
					t.Fatalf("security type count = %d", output[pos])
				}
				pos++
			}
			reason, err := readTestReason(bytes.NewReader(output[pos:]))
			if err != nil {
				t.Fatalf("read reason: %v", err)
			}
			if reason == "" {
				t.Fatal("empty reason")
			}
		})
	}
}

func TestHandshakeVNCAuth(t *testing.T) {
	challenge := []byte("0123456789abcdef")
	response := []byte("fedcba9876543210")
	check := func(gotChallenge, gotResponse []byte) (bool, error) {
		return bytes.Equal(gotChallenge, challenge) && bytes.Equal(gotResponse, response), nil
	}

	version := "RFB 003.008\n"
	input := []byte(version)
	input = append(input, SecurityVNCAuth)
	input = append(input, response...)
	input = append(input, 1) // shared flag
	conn := newScriptedConn(input)

	server := NewServer(conn, Options{
		Security: SecurityOptions{
			VNCAuth: check,
			Rand:    bytes.NewReader(challenge),
		},
	})
	if err := server.Handshake(context.Background()); err != nil {
		t.Fatalf("Handshake: %v", err)
	}

	output := conn.output.Bytes()
	pos := len(ServerVersion)
	if output[pos] != 1 || output[pos+1] != SecurityVNCAuth {
		t.Fatalf("security types = %v", output[pos:pos+2])
	}
	pos += 2
	if !bytes.Equal(output[pos:pos+16], challenge) {
		t.Fatalf("challenge = %x", output[pos:pos+16])
	}
	pos += 16
	if got := binary.BigEndian.Uint32(output[pos:]); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	pos += 4
	init, err := ReadServerInit(bytes.NewReader(output[pos:]))
	if err != nil {
		t.Fatalf("ReadServerInit: %v", err)
	}
	if init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestHandshakeVNCAuthFailure(t *testing.T) {
	check := func(_, _ []byte) (bool, error) { return false, nil }
	challenge := []byte("0123456789abcdef")

	t.Run("3.8 reason", func(t *testing.T) {
		input := []byte("RFB 003.008\n")
		input = append(input, SecurityVNCAuth)
		input = append(input, make([]byte, 16)...)
		conn := newScriptedConn(input)
		server := NewServer(conn, Options{
			Security: SecurityOptions{VNCAuth: check, Rand: bytes.NewReader(challenge)},
		})
		err := server.Handshake(context.Background())
		if !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("Handshake error = %v", err)
		}
		output := conn.output.Bytes()
		pos := len(ServerVersion) + 2 + 16
		if got := binary.BigEndian.Uint32(output[pos:]); got != 1 {
			t.Fatalf("security result = %d", got)
		}
		pos += 4
		reason, err := readTestReason(bytes.NewReader(output[pos:]))
		if err != nil {
			t.Fatalf("read reason: %v", err)
		}
		if reason != "Invalid password" {
			t.Fatalf("reason = %q", reason)
		}
	})

	t.Run("3.3 no reason", func(t *testing.T) {
		input := []byte("RFB 003.003\n")
		input = append(input, make([]byte, 16)...)
		conn := newScriptedConn(input)
		server := NewServer(conn, Options{
			Security: SecurityOptions{VNCAuth: check, Rand: bytes.NewReader(challenge)},
		})
		err := server.Handshake(context.Background())
		if !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("Handshake error = %v", err)
		}
		output := conn.output.Bytes()
		want := len(ServerVersion) + 4 + 16 + 4
		if len(output) != want {
			t.Fatalf("output length = %d, want %d (%x)", len(output), want, output)
		}
		if got := binary.BigEndian.Uint32(output[len(output)-4:]); got != 1 {
			t.Fatalf("security result = %d", got)
		}
	})

	t.Run("3.7 no reason", func(t *testing.T) {
		input := []byte("RFB 003.007\n")
		input = append(input, SecurityVNCAuth)
		input = append(input, make([]byte, 16)...)
		conn := newScriptedConn(input)
		server := NewServer(conn, Options{
			Security: SecurityOptions{VNCAuth: check, Rand: bytes.NewReader(challenge)},
		})
		err := server.Handshake(context.Background())
		if !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("Handshake error = %v", err)
		}
		output := conn.output.Bytes()
		want := len(ServerVersion) + 2 + 16 + 4
		if len(output) != want {
			t.Fatalf("output length = %d, want %d (%x)", len(output), want, output)
		}
		if got := binary.BigEndian.Uint32(output[len(output)-4:]); got != 1 {
			t.Fatalf("security result = %d", got)
		}
	})
}

func TestMainLoopBlackRawUpdate(t *testing.T) {
	input := []byte("RFB 003.008\n")
	input = append(input, SecurityNone, 1)

	// SetPixelFormat: 16bpp, little endian, true colour.
	pixel := DefaultPixelFormat()
	pixel.BitsPerPixel = 16
	pixel.Depth = 16
	marshaled := pixel.marshal()
	input = append(input, MsgSetPixelFormat, 0, 0, 0)
	input = append(input, marshaled[:]...)

	// SetEncodings: one pseudo-encoding (-223). AllowRaw keeps the
	// diagnostic black-frame behavior available without JPEG/Tight.
	input = append(input, MsgSetEncodings, 0, 0, 1)
	var encoding [4]byte
	encodingValue := int32(-223)
	binary.BigEndian.PutUint32(encoding[:], uint32(encodingValue))
	input = append(input, encoding[:]...)

	// FramebufferUpdateRequest: 2x2 at the origin.
	input = append(input, MsgFramebufferUpdate, 0, 0, 0, 0, 0, 0, 2, 0, 2)

	// Ignored input messages.
	input = append(input, MsgKeyEvent, 1, 0, 0, 0, 0, 0, 0x41)
	input = append(input, MsgPointerEvent, 0, 0, 0, 0, 0)
	input = append(input, MsgClientCutText, 0, 0, 0, 0, 0, 0, 0)

	conn := newScriptedConn(input)
	server := NewServer(conn, Options{Security: SecurityOptions{NoneAllowed: true}, AllowRaw: true})
	err := server.Serve(context.Background())
	if !IsClosed(err) {
		t.Fatalf("Serve error = %v, want normal EOF", err)
	}

	output := conn.output.Bytes()
	pos := len(ServerVersion) + 2 + 4
	init, err := ReadServerInit(bytes.NewReader(output[pos:]))
	if err != nil {
		t.Fatalf("ReadServerInit: %v", err)
	}
	pos += 24 + len(init.Name)
	if pos >= len(output) {
		t.Fatal("missing framebuffer update")
	}
	update := output[pos:]
	if len(update) != 16+2*2*2 {
		t.Fatalf("update length = %d (%x)", len(update), update)
	}
	if update[0] != 0 || binary.BigEndian.Uint16(update[2:]) != 1 {
		t.Fatalf("update header = %x", update[:4])
	}
	if w, h := binary.BigEndian.Uint16(update[8:]), binary.BigEndian.Uint16(update[10:]); w != 2 || h != 2 {
		t.Fatalf("update size = %dx%d", w, h)
	}
	if got := int32(binary.BigEndian.Uint32(update[12:])); got != EncodingRaw {
		t.Fatalf("encoding = %d", got)
	}
	for _, value := range update[16:] {
		if value != 0 {
			t.Fatal("raw pixels are not black")
		}
	}
}

func TestMainLoopUnknownMessage(t *testing.T) {
	input := []byte("RFB 003.008\n")
	input = append(input, SecurityNone, 1)
	input = append(input, 99)
	conn := newScriptedConn(input)
	server := NewServer(conn, Options{Security: SecurityOptions{NoneAllowed: true}})
	err := server.Serve(context.Background())
	if err == nil || IsClosed(err) {
		t.Fatalf("Serve error = %v", err)
	}
}

func readTestReason(r io.Reader) (string, error) {
	var raw [4]byte
	if _, err := io.ReadFull(r, raw[:]); err != nil {
		return "", err
	}
	length := binary.BigEndian.Uint32(raw[:])
	if length > 1<<20 {
		return "", fmt.Errorf("reason is too long")
	}
	text := make([]byte, length)
	if _, err := io.ReadFull(r, text); err != nil {
		return "", err
	}
	return string(text), nil
}
