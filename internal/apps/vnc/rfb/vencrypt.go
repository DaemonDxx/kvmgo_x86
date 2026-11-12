package rfb

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
)

// VeNCrypt authentication subtypes.
const (
	VeNCryptNone    uint32 = 1
	VeNCryptVNCAuth uint32 = 2
	VeNCryptPlain   uint32 = 256

	VeNCryptTLSNone     uint32 = 257
	VeNCryptTLSVNCAuth  uint32 = 258
	VeNCryptTLSPlain    uint32 = 259
	VeNCryptX509None    uint32 = 260
	VeNCryptX509VNCAuth uint32 = 261
	VeNCryptX509Plain   uint32 = 262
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
		types := []uint32{VeNCryptNone}
		if s.TLS != nil {
			types = append(types, VeNCryptX509None, VeNCryptTLSNone)
		}
		return types
	}
	types := make([]uint32, 0, 6)
	if s.UserPass != nil {
		types = append(types, VeNCryptPlain)
		if s.TLS != nil {
			types = append(types, VeNCryptX509Plain, VeNCryptTLSPlain)
		}
	}
	if s.VNCAuth != nil {
		types = append(types, VeNCryptVNCAuth)
		if s.TLS != nil {
			types = append(types, VeNCryptX509VNCAuth, VeNCryptTLSVNCAuth)
		}
	}
	return types
}

func (s SecurityOptions) vencryptAvailable() bool {
	return s.VeNCrypt && len(s.vencryptAuthTypes()) > 0
}

// vencryptHandshake performs the inner VeNCrypt negotiation. The outer RFB
// version is needed for the SecurityResult reason field. The returned
// connection differs from conn when a TLS security type was selected.
func vencryptHandshake(ctx context.Context, conn net.Conn, version Version, opts SecurityOptions) (bool, net.Conn, error) {
	if _, err := conn.Write([]byte{vencryptVersionMajor, vencryptVersionMinor}); err != nil {
		return false, nil, fmt.Errorf("can't write VeNCrypt version: %w", err)
	}
	var clientVersion [2]byte
	if _, err := io.ReadFull(conn, clientVersion[:]); err != nil {
		return false, nil, fmt.Errorf("can't read VeNCrypt version: %w", err)
	}
	if clientVersion[0] != vencryptVersionMajor || clientVersion[1] != vencryptVersionMinor {
		if _, err := conn.Write([]byte{1}); err != nil {
			return false, nil, fmt.Errorf("can't write VeNCrypt version refusal: %w", err)
		}
		return false, nil, fmt.Errorf("unsupported VeNCrypt version %d.%d",
			clientVersion[0], clientVersion[1])
	}
	if _, err := conn.Write([]byte{0}); err != nil {
		return false, nil, fmt.Errorf("can't write VeNCrypt version ack: %w", err)
	}

	authTypes := opts.vencryptAuthTypes()
	list := make([]byte, 1+4*len(authTypes))
	list[0] = byte(len(authTypes))
	for i, authType := range authTypes {
		binary.BigEndian.PutUint32(list[1+i*4:], authType)
	}
	if _, err := conn.Write(list); err != nil {
		return false, nil, fmt.Errorf("can't write VeNCrypt auth types: %w", err)
	}

	var selected uint32
	if err := binary.Read(conn, binary.BigEndian, &selected); err != nil {
		return false, nil, fmt.Errorf("can't read VeNCrypt auth type: %w", err)
	}
	if !containsUint32(authTypes, selected) {
		return false, nil, fmt.Errorf("invalid VeNCrypt auth type %d", selected)
	}

	if isVeNCryptTLS(selected) {
		if opts.TLS == nil {
			return false, nil, fmt.Errorf("VeNCrypt TLS auth type %d is not configured", selected)
		}
		// TLS Ack is written before the TLS handshake, like the Python server.
		if _, err := conn.Write([]byte{1}); err != nil {
			return false, nil, fmt.Errorf("can't write VeNCrypt TLS ack: %w", err)
		}
		tlsConn, err := startTLS(ctx, conn, opts.TLS)
		if err != nil {
			return false, nil, err
		}
		conn = tlsConn
	}

	var (
		allow  bool
		reason string
		err    error
	)
	switch selected {
	case VeNCryptNone, VeNCryptX509None, VeNCryptTLSNone:
		allow = true
		reason = "Access denied"
	case VeNCryptPlain, VeNCryptX509Plain, VeNCryptTLSPlain:
		allow, err = vencryptUserPass(conn, opts.UserPass)
		reason = "Invalid username or password"
	case VeNCryptVNCAuth, VeNCryptX509VNCAuth, VeNCryptTLSVNCAuth:
		allow, err = vncAuthHandshake(conn, opts)
		reason = "Invalid password"
	default:
		return false, nil, fmt.Errorf("unexpected VeNCrypt auth type %d", selected)
	}
	if err != nil {
		return false, nil, err
	}
	if err := writeSecurityResult(conn, version, allow, reason); err != nil {
		return false, nil, err
	}
	return allow, conn, nil
}

func isVeNCryptTLS(authType uint32) bool {
	return authType >= VeNCryptTLSNone && authType <= VeNCryptX509Plain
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
