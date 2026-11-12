package rfb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	defaultWidth  = 800
	defaultHeight = 600
	defaultName   = "PiKVM"

	// DefaultSetEncodingsTimeout is the time a client has to send
	// SetEncodings after authentication, matching the Python server.
	DefaultSetEncodingsTimeout = 5 * time.Second
)

// Handler receives client input and control messages from the RFB main loop.
// Callbacks run on the connection's read goroutine and must not block for a
// long time. Writes go through the Server methods, which are safe for
// concurrent use by a framebuffer sender.
type Handler interface {
	OnKeyEvent(keysym uint32, down bool) error
	OnQEMUEvent(subType uint8, down bool, code uint32) error
	OnPointerEvent(buttons, extButtons uint8, x, y uint16) error
	OnClientCutText(text string) error
	OnSetEncodings(encodings ClientEncodings) error
	OnFramebufferUpdateRequest(incremental bool, x, y, width, height uint16) error
	OnContinuousUpdates(enabled bool) error
}

// Options configures the RFB server handshake and framebuffer.
type Options struct {
	Width       uint16
	Height      uint16
	Name        string
	PixelFormat PixelFormat
	Security    SecurityOptions

	// AllowRaw keeps the diagnostic Raw framebuffer mode available and skips
	// the JPEG/Tight requirement. It is disabled for the real VNC proxy.
	AllowRaw bool
	// SetEncodingsTimeout is the time allowed between authentication and the
	// first SetEncodings message. Negative values disable the check.
	SetEncodingsTimeout time.Duration
}

// Server implements the RFB protocol on top of a single connection.
type Server struct {
	rw   net.Conn
	opts Options

	version     Version
	pixelFormat PixelFormat

	mu          sync.Mutex
	handler     Handler
	encodings   ClientEncodings
	width       uint16
	height      uint16
	contUpdates bool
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
	if opts.SetEncodingsTimeout == 0 {
		opts.SetEncodingsTimeout = DefaultSetEncodingsTimeout
	}
	return &Server{
		rw:          rw,
		opts:        opts,
		pixelFormat: opts.PixelFormat,
		width:       opts.Width,
		height:      opts.Height,
	}
}

// SetHandler installs the input/control callback receiver. It must be called
// before Serve.
func (s *Server) SetHandler(handler Handler) { s.handler = handler }

// Version returns the negotiated protocol version. It is valid after a
// successful Handshake.
func (s *Server) Version() Version { return s.version }

// Encodings returns the latest parsed SetEncodings state.
func (s *Server) Encodings() ClientEncodings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.encodings
}

// Size returns the current framebuffer size.
func (s *Server) Size() (uint16, uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.width, s.height
}

// Close terminates the client connection. It is safe to call concurrently
// with the main loop and framebuffer sender. It intentionally does not take
// the write mutex: a sender blocked on a full socket must be unblocked by the
// close, not wait behind it.
func (s *Server) Close() error {
	return s.rw.Close()
}

// Serve performs the RFB handshake and then runs the main message loop.
func (s *Server) Serve(ctx context.Context) error {
	if err := s.Handshake(ctx); err != nil {
		return err
	}
	if s.opts.SetEncodingsTimeout > 0 {
		// The deadline is cleared by the first SetEncodings message. If the
		// client sends other messages first, it still has the full window.
		_ = s.rw.SetReadDeadline(time.Now().Add(s.opts.SetEncodingsTimeout))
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
// cancelled.
func (s *Server) MainLoop(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var message [1]byte
		if _, err := io.ReadFull(s.rw, message[:]); err != nil {
			if s.opts.SetEncodingsTimeout > 0 && !s.encodingsSet() && isTimeout(err) {
				return fmt.Errorf("no SetEncodings message received from the client in %s", s.opts.SetEncodingsTimeout)
			}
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
			list, err := readSetEncodings(s.rw)
			if err != nil {
				return err
			}
			encodings := NewClientEncodings(list)
			if err := encodings.Validate(s.opts.AllowRaw); err != nil {
				return err
			}
			if err := s.applyEncodings(encodings); err != nil {
				return err
			}
		case MsgFramebufferUpdate:
			request, err := readFramebufferUpdateRequest(s.rw)
			if err != nil {
				return err
			}
			if handler := s.handlerFor(); handler != nil {
				if err := handler.OnFramebufferUpdateRequest(
					request.Incremental, request.X, request.Y, request.Width, request.Height,
				); err != nil {
					return err
				}
			} else if s.opts.AllowRaw {
				if err := s.WriteRawBlack(s.clamp(request)); err != nil {
					return err
				}
			}
		case MsgKeyEvent:
			event, err := readKeyEvent(s.rw)
			if err != nil {
				return err
			}
			if handler := s.handlerFor(); handler != nil {
				if err := handler.OnKeyEvent(event.Key, event.Down); err != nil {
					return err
				}
			}
		case MsgPointerEvent:
			event, err := s.readPointer()
			if err != nil {
				return err
			}
			if handler := s.handlerFor(); handler != nil {
				if err := handler.OnPointerEvent(event.Buttons, event.ExtButtons, event.X, event.Y); err != nil {
					return err
				}
			}
		case MsgClientCutText:
			text, err := readClientCutText(s.rw)
			if err != nil {
				return err
			}
			if handler := s.handlerFor(); handler != nil {
				if err := handler.OnClientCutText(text); err != nil {
					return err
				}
			}
		case MsgEnableContUpdates:
			event, err := readEnableContinuousUpdates(s.rw)
			if err != nil {
				return err
			}
			s.mu.Lock()
			s.contUpdates = event.Enabled
			s.mu.Unlock()
			if !event.Enabled {
				if err := s.writeRaw([]byte{MsgEnableContUpdates}); err != nil {
					return err
				}
			}
			if handler := s.handlerFor(); handler != nil {
				if err := handler.OnContinuousUpdates(event.Enabled); err != nil {
					return err
				}
			}
		case MsgQEMUKeyEvent:
			event, err := readQEMUKeyEvent(s.rw)
			if err != nil {
				return err
			}
			if handler := s.handlerFor(); handler != nil {
				if err := handler.OnQEMUEvent(event.SubType, event.Down, event.Code); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unknown message type %d", message[0])
		}
	}
}

func (s *Server) handlerFor() Handler { return s.handler }

func (s *Server) encodingsSet() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.encodings.Encodings) > 0
}

func (s *Server) applyEncodings(encodings ClientEncodings) error {
	s.mu.Lock()
	s.encodings = encodings
	s.mu.Unlock()
	if s.opts.SetEncodingsTimeout > 0 {
		_ = s.rw.SetReadDeadline(time.Time{})
	}

	if encodings.HasContUpdates {
		if err := s.writeRaw([]byte{MsgEnableContUpdates}); err != nil {
			return err
		}
	}
	if encodings.HasExtKeys {
		if err := s.writePseudoRect(EncodingExtKeys); err != nil {
			return err
		}
	}
	if encodings.HasExtMouse {
		if err := s.writePseudoRect(EncodingExtMouse); err != nil {
			return err
		}
	}
	if handler := s.handlerFor(); handler != nil {
		return handler.OnSetEncodings(encodings)
	}
	return nil
}

func (s *Server) readPointer() (pointerEvent, error) {
	s.mu.Lock()
	ext := s.encodings.HasExtMouse
	s.mu.Unlock()
	if !ext {
		return readPointerEvent(s.rw)
	}
	// The marker bit means that the extended button byte follows.
	var head [5]byte
	if _, err := io.ReadFull(s.rw, head[:]); err != nil {
		return pointerEvent{}, fmt.Errorf("can't read PointerEvent: %w", err)
	}
	event := pointerEvent{
		Buttons: head[0],
		X:       uint16(head[1])<<8 | uint16(head[2]),
		Y:       uint16(head[3])<<8 | uint16(head[4]),
	}
	if event.Buttons&0x80 != 0 {
		var extButtons [1]byte
		if _, err := io.ReadFull(s.rw, extButtons[:]); err != nil {
			return pointerEvent{}, fmt.Errorf("can't read extended PointerEvent: %w", err)
		}
		event.ExtButtons = extButtons[0]
		event.Buttons &^= 0x80
	}
	return event, nil
}

// WriteRawBlack writes a diagnostic black Raw update.
func (s *Server) WriteRawBlack(rect Rectangle) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bytesPerPixel := uint8(4)
	if s.pixelFormat.BitsPerPixel == 16 {
		bytesPerPixel = 2
	}
	return WriteFramebufferUpdateRawBlack(s.rw, rect, bytesPerPixel)
}

// WriteJPEG sends a JPEG frame using the best encoding supported by the
// client: JPEG when advertised, otherwise Tight-JPEG.
func (s *Server) WriteJPEG(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rect := Rectangle{Width: s.width, Height: s.height}
	switch {
	case s.encodings.HasJPEG:
		return WriteFramebufferUpdateJPEG(s.rw, rect, data)
	case s.encodings.HasTight:
		return WriteFramebufferUpdateTightJPEG(s.rw, rect, data)
	default:
		return fmt.Errorf("[Tight-]JPEG is not supported by client")
	}
}

// WriteH264 sends an Open H.264 frame. reset asks the client to reset its
// decoder state before consuming the data.
func (s *Server) WriteH264(data []byte, reset bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.encodings.HasH264 {
		return fmt.Errorf("H264 is not supported by client")
	}
	return WriteFramebufferUpdateH264(s.rw, Rectangle{Width: s.width, Height: s.height}, data, reset)
}

// WriteResize sends a DesktopSize pseudo-rectangle and updates the server
// framebuffer size.
func (s *Server) WriteResize(width, height uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.encodings.HasResize {
		return fmt.Errorf("DesktopSize is not supported by client")
	}
	if err := WriteFramebufferUpdateResize(s.rw, width, height); err != nil {
		return err
	}
	s.width = width
	s.height = height
	return nil
}

// WriteRename sends a DesktopName pseudo-rectangle.
func (s *Server) WriteRename(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.encodings.HasRename {
		return fmt.Errorf("DesktopName is not supported by client")
	}
	return WriteFramebufferUpdateRename(s.rw, name)
}

// WriteLEDs sends a QEMU LED State pseudo-rectangle.
func (s *Server) WriteLEDs(caps, scroll, num bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.encodings.HasLEDs {
		return fmt.Errorf("QEMU LED State is not supported by client")
	}
	return WriteFramebufferUpdateLEDs(s.rw, caps, scroll, num)
}

func (s *Server) writePseudoRect(encoding int32) error {
	return s.writeRawLocked(func() error {
		return writeFramebufferUpdateHeader(s.rw, Rectangle{}, encoding)
	})
}

func (s *Server) writeRaw(data []byte) error {
	return s.writeRawLocked(func() error {
		_, err := s.rw.Write(data)
		return err
	})
}

func (s *Server) writeRawLocked(write func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return write()
}

func (s *Server) clamp(request framebufferUpdateRequest) Rectangle {
	s.mu.Lock()
	width := s.width
	height := s.height
	s.mu.Unlock()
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

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// IsClosed reports whether err means that the peer simply went away. Such
// errors are normal and should not be logged as failures.
func IsClosed(err error) bool {
	return err == nil ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed)
}
