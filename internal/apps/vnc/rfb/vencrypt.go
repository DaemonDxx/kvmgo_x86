package rfb

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

// VeNCrypt authentication subtypes. TLS-based subtypes (256+) are handled in
// a later stage.
const (
	VeNCryptNone    uint32 = 1
	VeNCryptVNCAuth uint32 = 2
	VeNCryptPlain   uint32 = 256
)

const (
	vencryptVersionMajor = 0
	vencryptVersionMinor = 2
	maxCredentialSize    = 1 << 20
)

// UserPassFunc checks a username/password pair for VeNCrypt/Plain.
type UserPassFunc func(user, passwd string) (bool, error)

func (s SecurityOptions) vencryptAuthTypes() []uint32 {
	if s.NoneAllowed {
		return []uint32{VeNCryptNone}
	}
	types := make([]uint32, 0, 2)
	if s.UserPass != nil {
		types = append(types, VeNCryptPlain)
	}
	if s.VNCAuth != nil {
		types = append(types, VeNCryptVNCAuth)
	}
	return types
}

func (s SecurityOptions) vencryptAvailable() bool {
	return s.VeNCrypt && len(s.vencryptAuthTypes()) > 0
}

// vencryptHandshake performs the inner VeNCrypt negotiation. The outer RFB
// version is needed for the SecurityResult reason field.
func vencryptHandshake(rw io.ReadWriter, version Version, opts SecurityOptions) (bool, error) {
	if _, err := rw.Write([]byte{vencryptVersionMajor, vencryptVersionMinor}); err != nil {
		return false, fmt.Errorf("can't write VeNCrypt version: %w", err)
	}
	var clientVersion [2]byte
	if _, err := io.ReadFull(rw, clientVersion[:]); err != nil {
		return false, fmt.Errorf("can't read VeNCrypt version: %w", err)
	}
	if clientVersion[0] != vencryptVersionMajor || clientVersion[1] != vencryptVersionMinor {
		if _, err := rw.Write([]byte{1}); err != nil {
			return false, fmt.Errorf("can't write VeNCrypt version refusal: %w", err)
		}
		return false, fmt.Errorf("unsupported VeNCrypt version %d.%d",
			clientVersion[0], clientVersion[1])
	}
	if _, err := rw.Write([]byte{0}); err != nil {
		return false, fmt.Errorf("can't write VeNCrypt version ack: %w", err)
	}

	authTypes := opts.vencryptAuthTypes()
	list := make([]byte, 1+4*len(authTypes))
	list[0] = byte(len(authTypes))
	for i, authType := range authTypes {
		binary.BigEndian.PutUint32(list[1+i*4:], authType)
	}
	if _, err := rw.Write(list); err != nil {
		return false, fmt.Errorf("can't write VeNCrypt auth types: %w", err)
	}

	var selected uint32
	if err := binary.Read(rw, binary.BigEndian, &selected); err != nil {
		return false, fmt.Errorf("can't read VeNCrypt auth type: %w", err)
	}
	if !containsUint32(authTypes, selected) {
		return false, fmt.Errorf("invalid VeNCrypt auth type %d", selected)
	}

	var (
		allow  bool
		reason string
		err    error
	)
	switch selected {
	case VeNCryptNone:
		allow = true
		reason = "Access denied"
	case VeNCryptPlain:
		allow, err = vencryptUserPass(rw, opts.UserPass)
		reason = "Invalid username or password"
	case VeNCryptVNCAuth:
		allow, err = vncAuthHandshake(rw, opts)
		reason = "Invalid password"
	default:
		return false, fmt.Errorf("unexpected VeNCrypt auth type %d", selected)
	}
	if err != nil {
		return false, err
	}
	if err := writeSecurityResult(rw, version, allow, reason); err != nil {
		return false, err
	}
	return allow, nil
}

func vencryptUserPass(rw io.ReadWriter, check UserPassFunc) (bool, error) {
	if check == nil {
		return false, fmt.Errorf("VeNCrypt/Plain is not configured")
	}
	var lengths [8]byte
	if _, err := io.ReadFull(rw, lengths[:]); err != nil {
		return false, fmt.Errorf("can't read VeNCrypt credentials length: %w", err)
	}
	userLength := binary.BigEndian.Uint32(lengths[0:])
	passwdLength := binary.BigEndian.Uint32(lengths[4:])
	if userLength > maxCredentialSize || passwdLength > maxCredentialSize {
		return false, fmt.Errorf("VeNCrypt credentials are too long")
	}
	user := make([]byte, userLength)
	if _, err := io.ReadFull(rw, user); err != nil {
		return false, fmt.Errorf("can't read VeNCrypt user: %w", err)
	}
	passwd := make([]byte, passwdLength)
	if _, err := io.ReadFull(rw, passwd); err != nil {
		return false, fmt.Errorf("can't read VeNCrypt password: %w", err)
	}
	allow, err := check(strings.TrimSpace(string(user)), string(passwd))
	if err != nil {
		return false, fmt.Errorf("can't check VeNCrypt credentials: %w", err)
	}
	return allow, nil
}

func containsUint32(values []uint32, value uint32) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}
