package rfb

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Security types from the RFB protocol.
const (
	SecurityInvalid  uint8 = 0
	SecurityNone     uint8 = 1
	SecurityVNCAuth  uint8 = 2
	SecurityVeNCrypt uint8 = 19
)

// ErrAuthFailed is returned when the selected security type rejects the
// client. The caller must not continue with the RFB handshake.
var ErrAuthFailed = errors.New("authentication failed")

// ErrNoSecurityTypes is returned when neither None nor VNCAuth can be
// offered to the client (for example, when kvmd auth is enabled but VNCAuth
// is disabled).
var ErrNoSecurityTypes = errors.New("no supported security types")

// VNCAuthFunc checks a VNC DES response against the configured passwords.
// challenge and response are both 16 bytes.
type VNCAuthFunc func(challenge, response []byte) (bool, error)

// SecurityOptions describes the security types offered during the RFB
// handshake. A nil VNCAuth callback disables the VNCAuth type.
type SecurityOptions struct {
	NoneAllowed bool
	VNCAuth     VNCAuthFunc
	VeNCrypt    bool
	UserPass    UserPassFunc
	TLS         *TLSOptions
	Rand        io.Reader
}

func (s SecurityOptions) random() io.Reader {
	if s.Rand != nil {
		return s.Rand
	}
	return rand.Reader
}

func (s SecurityOptions) types(version Version) []uint8 {
	types := make([]uint8, 0, 3)
	if version > Version33 && s.vencryptAvailable() {
		types = append(types, SecurityVeNCrypt)
	}
	if s.NoneAllowed {
		types = append(types, SecurityNone)
	}
	if s.VNCAuth != nil {
		types = append(types, SecurityVNCAuth)
	}
	return types
}

func writeSecurityTypes(w io.Writer, version Version, types []uint8) error {
	if version == Version33 {
		// In 3.3 the server selects the security type itself.
		if err := binary.Write(w, binary.BigEndian, uint32(types[0])); err != nil {
			return fmt.Errorf("can't write security type: %w", err)
		}
		return nil
	}
	buf := make([]byte, 1+len(types))
	buf[0] = uint8(len(types))
	copy(buf[1:], types)
	if _, err := w.Write(buf); err != nil {
		return fmt.Errorf("can't write security types: %w", err)
	}
	return nil
}

func readSecuritySelection(r io.Reader, types []uint8) (uint8, error) {
	var selected uint8
	if err := binary.Read(r, binary.BigEndian, &selected); err != nil {
		return SecurityInvalid, fmt.Errorf("can't read security type: %w", err)
	}
	for _, offered := range types {
		if selected == offered {
			return selected, nil
		}
	}
	return SecurityInvalid, fmt.Errorf("invalid security type %d", selected)
}

func writeSecurityResult(w io.Writer, version Version, allow bool, reason string) error {
	var result uint32
	if !allow {
		result = 1
	}
	if err := binary.Write(w, binary.BigEndian, result); err != nil {
		return fmt.Errorf("can't write security result: %w", err)
	}
	if !allow && version.AtLeast(Version38) {
		if err := writeReason(w, reason); err != nil {
			return err
		}
	}
	return nil
}

func writeSecurityTypesFailure(w io.Writer, version Version, reason string) error {
	if version == Version33 {
		if err := binary.Write(w, binary.BigEndian, uint32(0)); err != nil {
			return fmt.Errorf("can't write empty security type list: %w", err)
		}
	} else {
		if _, err := w.Write([]byte{0}); err != nil {
			return fmt.Errorf("can't write empty security type list: %w", err)
		}
	}
	return writeReason(w, reason)
}

func writeReason(w io.Writer, text string) error {
	if uint64(len(text)) > uint64(^uint32(0)) {
		return fmt.Errorf("reason string is too long")
	}
	if err := binary.Write(w, binary.BigEndian, uint32(len(text))); err != nil {
		return fmt.Errorf("can't write reason length: %w", err)
	}
	if _, err := io.WriteString(w, text); err != nil {
		return fmt.Errorf("can't write reason: %w", err)
	}
	return nil
}

func vncAuthHandshake(rw io.ReadWriter, opts SecurityOptions) (bool, error) {
	challenge := make([]byte, 16)
	if _, err := io.ReadFull(opts.random(), challenge); err != nil {
		return false, fmt.Errorf("can't generate VNC challenge: %w", err)
	}
	if _, err := rw.Write(challenge); err != nil {
		return false, fmt.Errorf("can't write VNC challenge: %w", err)
	}
	response := make([]byte, 16)
	if _, err := io.ReadFull(rw, response); err != nil {
		return false, fmt.Errorf("can't read VNC response: %w", err)
	}
	allow, err := opts.VNCAuth(challenge, response)
	if err != nil {
		return false, fmt.Errorf("can't check VNC response: %w", err)
	}
	return allow, nil
}
