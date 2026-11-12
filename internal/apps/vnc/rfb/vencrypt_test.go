package rfb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

func writeUint32(buf *bytes.Buffer, value uint32) {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], value)
	buf.Write(raw[:])
}

type vencryptOutput struct {
	outerTypes []uint8
	authTypes  []uint32
	challenge  []byte
	result     uint32
	reason     string
	init       ServerInit
}

// parseVeNCryptOutput parses a VeNCrypt handshake output. extraResultOffset
// skips auth-specific data written before SecurityResult (for example the VNC
// challenge).
func parseVeNCryptOutput(t *testing.T, output []byte, extraResultOffset int) vencryptOutput {
	t.Helper()
	var parsed vencryptOutput
	pos := len(ServerVersion)

	outerCount := int(output[pos])
	pos++
	parsed.outerTypes = append([]uint8(nil), output[pos:pos+outerCount]...)
	pos += outerCount

	if len(output) < pos+2 || output[pos] != vencryptVersionMajor || output[pos+1] != vencryptVersionMinor {
		t.Fatalf("VeNCrypt server version = %v", output[pos:pos+2])
	}
	pos += 2
	if output[pos] != 0 {
		t.Fatalf("VeNCrypt version ack = %d", output[pos])
	}
	pos++

	authCount := int(output[pos])
	pos++
	for i := 0; i < authCount; i++ {
		parsed.authTypes = append(parsed.authTypes, binary.BigEndian.Uint32(output[pos+i*4:]))
	}
	pos += authCount * 4
	pos += extraResultOffset

	if len(output) < pos+4 {
		t.Fatalf("missing security result: %x", output)
	}
	parsed.result = binary.BigEndian.Uint32(output[pos:])
	pos += 4
	if parsed.result != 0 {
		parsed.reason, _ = readTestReason(bytes.NewReader(output[pos:]))
		return parsed
	}
	init, err := ReadServerInit(bytes.NewReader(output[pos:]))
	if err != nil {
		t.Fatalf("ReadServerInit: %v", err)
	}
	parsed.init = init
	return parsed
}

func TestVeNCryptOuterTypes(t *testing.T) {
	conn := newScriptedConn([]byte("RFB 003.008\n" + string([]byte{SecurityVeNCrypt})))
	server := NewServer(conn, Options{Security: SecurityOptions{
		NoneAllowed: true,
		VeNCrypt:    true,
	}})
	// The handshake stops after receiving the selection because the rest of
	// the VeNCrypt negotiation is not scripted; we only need the outer list.
	_ = server.Handshake(context.Background())
	output := conn.output.Bytes()
	pos := len(ServerVersion)
	count := int(output[pos])
	types := output[pos+1 : pos+1+count]
	if len(types) != 2 || types[0] != SecurityVeNCrypt || types[1] != SecurityNone {
		t.Fatalf("security types = %v, want [VeNCrypt None]", types)
	}
}

func TestVeNCryptNotOfferedInRFB33(t *testing.T) {
	input := []byte("RFB 003.003\n")
	input = append(input, 1) // shared flag
	conn := newScriptedConn(input)
	server := NewServer(conn, Options{Security: SecurityOptions{
		NoneAllowed: true,
		VeNCrypt:    true,
	}})
	if err := server.Handshake(context.Background()); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	output := conn.output.Bytes()
	if got := binary.BigEndian.Uint32(output[len(ServerVersion):]); got != uint32(SecurityNone) {
		t.Fatalf("security type = %d, want None", got)
	}
}

func TestVeNCryptNone(t *testing.T) {
	var input bytes.Buffer
	input.WriteString("RFB 003.008\n")
	input.WriteByte(SecurityVeNCrypt)
	input.Write([]byte{vencryptVersionMajor, vencryptVersionMinor})
	writeUint32(&input, VeNCryptNone)
	input.WriteByte(1) // shared flag

	conn := newScriptedConn(input.Bytes())
	server := NewServer(conn, Options{Security: SecurityOptions{
		NoneAllowed: true,
		VeNCrypt:    true,
	}})
	if err := server.Handshake(context.Background()); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	parsed := parseVeNCryptOutput(t, conn.output.Bytes(), 0)
	if len(parsed.outerTypes) != 2 || parsed.outerTypes[0] != SecurityVeNCrypt || parsed.outerTypes[1] != SecurityNone {
		t.Fatalf("outer types = %v", parsed.outerTypes)
	}
	if len(parsed.authTypes) != 1 || parsed.authTypes[0] != VeNCryptNone {
		t.Fatalf("auth types = %v", parsed.authTypes)
	}
	if parsed.result != 0 {
		t.Fatalf("result = %d", parsed.result)
	}
	if parsed.init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", parsed.init)
	}
}

func TestVeNCryptPlainSuccess(t *testing.T) {
	user := " admin "
	passwd := "secret"
	var input bytes.Buffer
	input.WriteString("RFB 003.008\n")
	input.WriteByte(SecurityVeNCrypt)
	input.Write([]byte{vencryptVersionMajor, vencryptVersionMinor})
	writeUint32(&input, VeNCryptPlain)
	writeUint32(&input, uint32(len(user)))
	writeUint32(&input, uint32(len(passwd)))
	input.WriteString(user)
	input.WriteString(passwd)
	input.WriteByte(1) // shared flag

	gotUser, gotPasswd := "", ""
	conn := newScriptedConn(input.Bytes())
	server := NewServer(conn, Options{Security: SecurityOptions{
		VeNCrypt: true,
		UserPass: func(user, passwd string) (bool, error) {
			gotUser, gotPasswd = user, passwd
			return user == "admin" && passwd == "secret", nil
		},
	}})
	if err := server.Handshake(context.Background()); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	if gotUser != "admin" || gotPasswd != "secret" {
		t.Fatalf("credentials = %q/%q", gotUser, gotPasswd)
	}
	parsed := parseVeNCryptOutput(t, conn.output.Bytes(), 0)
	if len(parsed.outerTypes) != 1 || parsed.outerTypes[0] != SecurityVeNCrypt {
		t.Fatalf("outer types = %v", parsed.outerTypes)
	}
	if len(parsed.authTypes) != 1 || parsed.authTypes[0] != VeNCryptPlain {
		t.Fatalf("auth types = %v", parsed.authTypes)
	}
	if parsed.result != 0 {
		t.Fatalf("result = %d", parsed.result)
	}
	if parsed.init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", parsed.init)
	}
}

func TestVeNCryptPlainFailure(t *testing.T) {
	var input bytes.Buffer
	input.WriteString("RFB 003.008\n")
	input.WriteByte(SecurityVeNCrypt)
	input.Write([]byte{vencryptVersionMajor, vencryptVersionMinor})
	writeUint32(&input, VeNCryptPlain)
	writeUint32(&input, 5)
	writeUint32(&input, 3)
	input.WriteString("admin")
	input.WriteString("bad")

	conn := newScriptedConn(input.Bytes())
	server := NewServer(conn, Options{Security: SecurityOptions{
		VeNCrypt: true,
		UserPass: func(_, _ string) (bool, error) { return false, nil },
	}})
	err := server.Handshake(context.Background())
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("Handshake error = %v", err)
	}
	parsed := parseVeNCryptOutput(t, conn.output.Bytes(), 0)
	if parsed.result != 1 {
		t.Fatalf("result = %d", parsed.result)
	}
	if parsed.reason != "Invalid username or password" {
		t.Fatalf("reason = %q", parsed.reason)
	}
}

func TestVeNCryptVNCAuth(t *testing.T) {
	challenge := []byte("0123456789abcdef")
	response := []byte("fedcba9876543210")
	check := func(gotChallenge, gotResponse []byte) (bool, error) {
		return bytes.Equal(gotChallenge, challenge) && bytes.Equal(gotResponse, response), nil
	}

	var input bytes.Buffer
	input.WriteString("RFB 003.008\n")
	input.WriteByte(SecurityVeNCrypt)
	input.Write([]byte{vencryptVersionMajor, vencryptVersionMinor})
	writeUint32(&input, VeNCryptVNCAuth)
	input.Write(response)
	input.WriteByte(1) // shared flag

	conn := newScriptedConn(input.Bytes())
	server := NewServer(conn, Options{Security: SecurityOptions{
		VeNCrypt: true,
		UserPass: func(_, _ string) (bool, error) { return true, nil },
		VNCAuth:  check,
		Rand:     bytes.NewReader(challenge),
	}})
	if err := server.Handshake(context.Background()); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	parsed := parseVeNCryptOutput(t, conn.output.Bytes(), 16)
	if len(parsed.outerTypes) != 2 || parsed.outerTypes[0] != SecurityVeNCrypt || parsed.outerTypes[1] != SecurityVNCAuth {
		t.Fatalf("outer types = %v", parsed.outerTypes)
	}
	if len(parsed.authTypes) != 2 || parsed.authTypes[0] != VeNCryptPlain || parsed.authTypes[1] != VeNCryptVNCAuth {
		t.Fatalf("auth types = %v", parsed.authTypes)
	}
	if parsed.result != 0 {
		t.Fatalf("result = %d", parsed.result)
	}
	if parsed.init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", parsed.init)
	}
}

func TestVeNCryptInvalidAuthType(t *testing.T) {
	var input bytes.Buffer
	input.WriteString("RFB 003.008\n")
	input.WriteByte(SecurityVeNCrypt)
	input.Write([]byte{vencryptVersionMajor, vencryptVersionMinor})
	writeUint32(&input, 9999)

	conn := newScriptedConn(input.Bytes())
	server := NewServer(conn, Options{Security: SecurityOptions{
		VeNCrypt: true,
		UserPass: func(_, _ string) (bool, error) { return true, nil },
	}})
	err := server.Handshake(context.Background())
	if err == nil || errors.Is(err, ErrAuthFailed) {
		t.Fatalf("Handshake error = %v", err)
	}
}

func TestVeNCryptUnsupportedVersion(t *testing.T) {
	var input bytes.Buffer
	input.WriteString("RFB 003.008\n")
	input.WriteByte(SecurityVeNCrypt)
	input.Write([]byte{0, 1})

	conn := newScriptedConn(input.Bytes())
	server := NewServer(conn, Options{Security: SecurityOptions{
		VeNCrypt: true,
		UserPass: func(_, _ string) (bool, error) { return true, nil },
	}})
	err := server.Handshake(context.Background())
	if err == nil {
		t.Fatal("Handshake with VeNCrypt 0.1 unexpectedly succeeded")
	}
	output := conn.output.Bytes()
	if output[len(ServerVersion)+4] != 1 {
		t.Fatalf("version refusal = %d", output[len(ServerVersion)+4])
	}
}
