package rfb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
)

const (
	defaultWidth  = 800
	defaultHeight = 600
	defaultName   = "PiKVM"
)

// Options configures the RFB server handshake and framebuffer.
type Options struct {
	Width       uint16
	Height      uint16
	Name        string
	PixelFormat PixelFormat
	Security    SecurityOptions
}

// Server implements the RFB protocol on top of a single connection.
type Server struct {
	rw   net.Conn
	opts Options

	version     Version
	pixelFormat PixelFormat
	encodings   []int32
}

// NewServer builds an RFB server for one connection.
func NewServer(rw net.Conn, opts Options) *Server {
	if opts.Width == 0 {
		opts.Width = defaultWidth
	}
	if opts.Height == 0 {
		opts.Height = defaultHeight
	}
	if opts.Name == "" {
		opts.Name = defaultName
	}
	if opts.PixelFormat.BitsPerPixel == 0 {
		opts.PixelFormat = DefaultPixelFormat()
	}
	return &Server{
		rw:          rw,
		opts:        opts,
		pixelFormat: opts.PixelFormat,
	}
}

// Version returns the negotiated protocol version. It is valid after a
// successful Handshake.
func (s *Server) Version() Version { return s.version }

// Serve performs the RFB handshake and then runs the main message loop.
func (s *Server) Serve(ctx context.Context) error {
	if err := s.Handshake(ctx); err != nil {
		return err
	}
	return s.MainLoop(ctx)
}

// Handshake negotiates the protocol version and security type, then exchanges
// ClientInit/ServerInit.
func (s *Server) Handshake(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := io.WriteString(s.rw, ServerVersion); err != nil {
		return fmt.Errorf("can't write server version: %w", err)
	}
	var versionText [12]byte
	if _, err := io.ReadFull(s.rw, versionText[:]); err != nil {
		return fmt.Errorf("can't read client version: %w", err)
	}
	version, err := ParseVersion(string(versionText[:]))
	if err != nil {
		return err
	}
	s.version = version

	types := s.opts.Security.types(version)
	if len(types) == 0 {
		reason := "The client uses a very old protocol 3.3 and VNCAuth or NoneAuth is disabled"
		if err := writeSecurityTypesFailure(s.rw, version, reason); err != nil {
			return err
		}
		return ErrNoSecurityTypes
	}

	if err := writeSecurityTypes(s.rw, version, types); err != nil {
		return err
	}
	var selected uint8
	if version == Version33 {
		// The server selects the first offered type without asking the client.
		selected = types[0]
	} else {
		var err error
		selected, err = readSecuritySelection(s.rw, types)
		if err != nil {
			return err
		}
	}

	switch selected {
	case SecurityNone:
		// RFB 3.3 has no SecurityResult for NoneAuth. The Python server sends
		// it anyway, but we follow the specification.
		if version != Version33 {
			if err := writeSecurityResult(s.rw, version, true, ""); err != nil {
				return err
			}
		}
	case SecurityVNCAuth:
		allow, err := vncAuthHandshake(s.rw, s.opts.Security)
		if err != nil {
			return err
		}
		if err := writeSecurityResult(s.rw, version, allow, "Invalid password"); err != nil {
			return err
		}
		if !allow {
			return ErrAuthFailed
		}
	case SecurityVeNCrypt:
		allow, upgraded, err := vencryptHandshake(ctx, s.rw, version, s.opts.Security)
		if err != nil {
			return err
		}
		if upgraded != nil {
			s.rw = upgraded
		}
		if !allow {
			return ErrAuthFailed
		}
	default:
		return fmt.Errorf("unexpected security type %d", selected)
	}

	// ClientInit: one shared flag. It is advisory for this server.
	var shared [1]byte
	if _, err := io.ReadFull(s.rw, shared[:]); err != nil {
		return fmt.Errorf("can't read ClientInit: %w", err)
	}
	if err := WriteServerInit(s.rw, ServerInit{
		Width:       s.opts.Width,
		Height:      s.opts.Height,
		PixelFormat: s.opts.PixelFormat,
		Name:        s.opts.Name,
	}); err != nil {
		return err
	}
	return nil
}

// MainLoop reads client messages until the connection fails or the context is
// cancelled. In this stage keyboard, mouse and clipboard messages are parsed
// but ignored; a framebuffer update request is answered with a black Raw
// rectangle.
func (s *Server) MainLoop(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var message [1]byte
		if _, err := io.ReadFull(s.rw, message[:]); err != nil {
			return fmt.Errorf("can't read message type: %w", err)
		}
		switch message[0] {
		case MsgSetPixelFormat:
			pixel, err := readSetPixelFormat(s.rw)
			if err != nil {
				return err
			}
			if pixel.BitsPerPixel != 16 && pixel.BitsPerPixel != 32 {
				return fmt.Errorf("unsupported bits-per-pixel %d", pixel.BitsPerPixel)
			}
			s.pixelFormat = pixel
		case MsgSetEncodings:
			encodings, err := readSetEncodings(s.rw)
			if err != nil {
				return err
			}
			s.encodings = encodings
		case MsgFramebufferUpdate:
			request, err := readFramebufferUpdateRequest(s.rw)
			if err != nil {
				return err
			}
			rect := s.clamp(request)
			if err := WriteFramebufferUpdateRawBlack(s.rw, rect, s.bytesPerPixel()); err != nil {
				return err
			}
		case MsgKeyEvent:
			if _, err := readKeyEvent(s.rw); err != nil {
				return err
			}
		case MsgPointerEvent:
			if _, err := readPointerEvent(s.rw); err != nil {
				return err
			}
		case MsgClientCutText:
			if _, err := readClientCutText(s.rw); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown message type %d", message[0])
		}
	}
}

func (s *Server) bytesPerPixel() uint8 {
	if s.pixelFormat.BitsPerPixel == 16 {
		return 2
	}
	return 4
}

// clamp keeps the requested rectangle inside the framebuffer while preserving
// the requested size for valid requests.
func (s *Server) clamp(request framebufferUpdateRequest) Rectangle {
	width := s.opts.Width
	height := s.opts.Height
	rect := Rectangle{X: request.X, Y: request.Y}
	if rect.X >= width || rect.Y >= height {
		return Rectangle{}
	}
	rect.Width = request.Width
	rect.Height = request.Height
	if rect.Width == 0 || uint32(rect.X)+uint32(rect.Width) > uint32(width) {
		rect.Width = width - rect.X
	}
	if rect.Height == 0 || uint32(rect.Y)+uint32(rect.Height) > uint32(height) {
		rect.Height = height - rect.Y
	}
	return rect
}

// IsClosed reports whether err means that the peer simply went away. Such
// errors are normal and should not be logged as failures.
func IsClosed(err error) bool {
	return err == nil ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed)
}
