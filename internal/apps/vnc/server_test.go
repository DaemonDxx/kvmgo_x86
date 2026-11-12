package vnc

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
	"github.com/pikvm/pikvmgo/internal/config"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// startFakeKVMD serves /auth/check on a Unix socket. authDisabled mimics
// kvmd.auth.enabled=false: the empty credentials are accepted.
func startFakeKVMD(t *testing.T, authDisabled bool) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "pikvmgo-vnc-*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "kvmd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/check" {
			http.NotFound(w, r)
			return
		}
		user := r.Header.Get("X-KVMD-User")
		passwd := r.Header.Get("X-KVMD-Passwd")
		if authDisabled || (user == "admin" && passwd == "secret") {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = server.Close()
		<-done
	})
	return sock
}

func kvmdTestConfig(kvmdSock string, authDisabled bool) map[string]any {
	return map[string]any{
		"kvmd": map[string]any{
			"auth":   map[string]any{"enabled": !authDisabled},
			"server": map[string]any{"unix": kvmdSock},
			"hid":    map[string]any{"type": "ch9329"},
			"atx":    map[string]any{"type": "disabled"},
			"msd":    map[string]any{"type": "disabled"},
		},
	}
}

func testConfig(t *testing.T, kvmdSock string, authDisabled, vncAuthEnabled, vencryptEnabled bool, vncPassFile string) *config.Section {
	t.Helper()
	return testConfigWithTLS(t, kvmdSock, authDisabled, vncAuthEnabled, vencryptEnabled, vncPassFile, "", "")
}

func testConfigWithTLS(
	t *testing.T,
	kvmdSock string,
	authDisabled, vncAuthEnabled, vencryptEnabled bool,
	vncPassFile, certPath, keyPath string,
) *config.Section {
	t.Helper()
	main := kvmdTestConfig(kvmdSock, authDisabled)
	vncauth := map[string]any{"enabled": vncAuthEnabled}
	if vncPassFile != "" {
		vncauth["file"] = vncPassFile
	}
	server := map[string]any{"host": "127.0.0.1", "port": 5900}
	if certPath != "" {
		server["tls"] = map[string]any{
			"ciphers": "ALL:@SECLEVEL=0",
			"timeout": 5.0,
			"x509":    map[string]any{"cert": certPath, "key": keyPath},
		}
	}
	main["vnc"] = map[string]any{
		"server": server,
		"auth": map[string]any{
			"vncauth":  vncauth,
			"vencrypt": map[string]any{"enabled": vencryptEnabled},
		},
	}
	cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("config.Make: %v", err)
	}
	return cfg
}

func startTestApp(t *testing.T, cfg *config.Section) string {
	t.Helper()
	app, err := New(cfg, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("server did not stop")
		}
		app.Close()
	})
	return ln.Addr().String()
}

func dialRFB(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	return conn
}

func readFull(t *testing.T, r io.Reader, size int) []byte {
	t.Helper()
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		t.Fatalf("read %d bytes: %v", size, err)
	}
	return buf
}

func readUint32(t *testing.T, r io.Reader) uint32 {
	t.Helper()
	return binary.BigEndian.Uint32(readFull(t, r, 4))
}

func readReason(t *testing.T, r io.Reader) string {
	t.Helper()
	length := readUint32(t, r)
	if length > 1<<20 {
		t.Fatalf("reason length = %d", length)
	}
	return string(readFull(t, r, int(length)))
}

func expectServerVersion(t *testing.T, conn net.Conn) {
	t.Helper()
	if got := string(readFull(t, conn, 12)); got != rfb.ServerVersion {
		t.Fatalf("server version = %q", got)
	}
}

func writeClientVersion(t *testing.T, conn net.Conn, version string) {
	t.Helper()
	if _, err := io.WriteString(conn, version); err != nil {
		t.Fatalf("write client version: %v", err)
	}
}

func readSecurityTypes(t *testing.T, conn net.Conn) []byte {
	t.Helper()
	count := readFull(t, conn, 1)[0]
	if count == 0 {
		t.Fatalf("server refused security types: %q", readReason(t, conn))
	}
	return readFull(t, conn, int(count))
}

func readServerInit(t *testing.T, conn net.Conn) rfb.ServerInit {
	t.Helper()
	init, err := rfb.ReadServerInit(conn)
	if err != nil {
		t.Fatalf("ReadServerInit: %v", err)
	}
	return init
}

func writeUint32(t *testing.T, conn net.Conn, value uint32) {
	t.Helper()
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], value)
	if _, err := conn.Write(raw[:]); err != nil {
		t.Fatalf("write uint32: %v", err)
	}
}

func containsUint32(values []uint32, value uint32) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// negotiateVeNCrypt performs the version exchange and returns the advertised
// VeNCrypt auth types.
func negotiateVeNCrypt(t *testing.T, conn net.Conn) []uint32 {
	t.Helper()
	if _, err := conn.Write([]byte{rfb.SecurityVeNCrypt}); err != nil {
		t.Fatalf("select VeNCrypt: %v", err)
	}
	version := readFull(t, conn, 2)
	if version[0] != 0 || version[1] != 2 {
		t.Fatalf("VeNCrypt server version = %d.%d", version[0], version[1])
	}
	if _, err := conn.Write([]byte{0, 2}); err != nil {
		t.Fatalf("write VeNCrypt version: %v", err)
	}
	if ack := readFull(t, conn, 1)[0]; ack != 0 {
		t.Fatalf("VeNCrypt version ack = %d", ack)
	}
	count := int(readFull(t, conn, 1)[0])
	types := make([]uint32, count)
	for i := range types {
		types[i] = readUint32(t, conn)
	}
	return types
}

func selectVeNCryptType(t *testing.T, conn net.Conn, types []uint32, selected uint32) {
	t.Helper()
	if !containsUint32(types, selected) {
		t.Fatalf("VeNCrypt auth type %d is not offered: %v", selected, types)
	}
	writeUint32(t, conn, selected)
}

func writeVeNCryptPlain(t *testing.T, conn net.Conn, user, passwd string) {
	t.Helper()
	var lengths [8]byte
	binary.BigEndian.PutUint32(lengths[0:], uint32(len(user)))
	binary.BigEndian.PutUint32(lengths[4:], uint32(len(passwd)))
	if _, err := conn.Write(lengths[:]); err != nil {
		t.Fatalf("write credential lengths: %v", err)
	}
	if _, err := conn.Write([]byte(user + passwd)); err != nil {
		t.Fatalf("write credentials: %v", err)
	}
}

func expectBlackRaw(t *testing.T, conn net.Conn, width, height uint16) {
	t.Helper()
	header := readFull(t, conn, 16)
	if header[0] != 0 {
		t.Fatalf("message type = %d", header[0])
	}
	if got := binary.BigEndian.Uint16(header[2:]); got != 1 {
		t.Fatalf("rectangles = %d", got)
	}
	if got := binary.BigEndian.Uint16(header[8:]); got != width {
		t.Fatalf("width = %d, want %d", got, width)
	}
	if got := binary.BigEndian.Uint16(header[10:]); got != height {
		t.Fatalf("height = %d, want %d", got, height)
	}
	if got := int32(binary.BigEndian.Uint32(header[12:])); got != rfb.EncodingRaw {
		t.Fatalf("encoding = %d", got)
	}
	pixels := readFull(t, conn, int(width)*int(height)*4)
	for i, value := range pixels {
		if value != 0 {
			t.Fatalf("pixel byte %d = %d, want zero", i, value)
		}
	}
}

func TestNoneAuthWhenKVMDIsDisabled(t *testing.T) {
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, true), true, false, false, ""))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityNone {
		t.Fatalf("security types = %v, want None", types)
	}
	if _, err := conn.Write([]byte{rfb.SecurityNone}); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	init := readServerInit(t, conn)
	if init.Width != 800 || init.Height != 600 || init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
	if init.PixelFormat != rfb.DefaultPixelFormat() {
		t.Fatalf("pixel format = %+v", init.PixelFormat)
	}
}

func TestNoneIsNotOfferedWhenKVMDAuthIsEnabled(t *testing.T) {
	passFile := filepath.Join(t.TempDir(), "vncpasswd")
	if err := os.WriteFile(passFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, true, false, passFile))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityVNCAuth {
		t.Fatalf("security types = %v, want VNCAuth only", types)
	}
}

func TestVNCAuthSuccess(t *testing.T) {
	passFile := filepath.Join(t.TempDir(), "vncpasswd")
	if err := os.WriteFile(passFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, true, false, passFile))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityVNCAuth {
		t.Fatalf("security types = %v", types)
	}
	if _, err := conn.Write([]byte{rfb.SecurityVNCAuth}); err != nil {
		t.Fatal(err)
	}
	challenge := readFull(t, conn, 16)
	response := encryptChallenge(challenge, []byte("secret"))
	if _, err := conn.Write(response); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	init := readServerInit(t, conn)
	if init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestVNCAuthFailure(t *testing.T) {
	passFile := filepath.Join(t.TempDir(), "vncpasswd")
	if err := os.WriteFile(passFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, true, false, passFile))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityVNCAuth {
		t.Fatalf("security types = %v", types)
	}
	if _, err := conn.Write([]byte{rfb.SecurityVNCAuth}); err != nil {
		t.Fatal(err)
	}
	_ = readFull(t, conn, 16)
	if _, err := conn.Write(make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, conn); got != 1 {
		t.Fatalf("security result = %d", got)
	}
	if reason := readReason(t, conn); reason != "Invalid password" {
		t.Fatalf("reason = %q", reason)
	}
}

func TestVNCAuthRFB33(t *testing.T) {
	passFile := filepath.Join(t.TempDir(), "vncpasswd")
	if err := os.WriteFile(passFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, true, false, passFile))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.003\n")
	if got := readUint32(t, conn); got != uint32(rfb.SecurityVNCAuth) {
		t.Fatalf("security type = %d", got)
	}
	challenge := readFull(t, conn, 16)
	if _, err := conn.Write(encryptChallenge(challenge, []byte("secret"))); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, conn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestFramebufferUpdateIsBlackRaw(t *testing.T) {
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, true), true, false, false, ""))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityNone {
		t.Fatalf("security types = %v", types)
	}
	if _, err := conn.Write([]byte{rfb.SecurityNone}); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	_ = readServerInit(t, conn)

	// SetEncodings with the DesktopSize pseudo-encoding.
	if _, err := conn.Write([]byte{
		rfb.MsgSetEncodings, 0, 0, 1,
		0xff, 0xff, 0xff, 0x21,
	}); err != nil {
		t.Fatal(err)
	}
	// FramebufferUpdateRequest: non-incremental 64x48 at (0, 0).
	if _, err := conn.Write([]byte{
		rfb.MsgFramebufferUpdate, 0,
		0, 0, 0, 0,
		0, 64, 0, 48,
	}); err != nil {
		t.Fatal(err)
	}
	expectBlackRaw(t, conn, 64, 48)

	// Ignored input messages must not break the connection.
	if _, err := conn.Write([]byte{rfb.MsgKeyEvent, 1, 0, 0, 0, 0, 0, 0x41}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{rfb.MsgPointerEvent, 0, 0, 1, 0, 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{rfb.MsgClientCutText, 0, 0, 0, 0, 0, 0, 3, 'a', 'b', 'c'}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{
		rfb.MsgFramebufferUpdate, 0,
		0, 0, 0, 0,
		0, 2, 0, 2,
	}); err != nil {
		t.Fatal(err)
	}
	expectBlackRaw(t, conn, 2, 2)
}

func TestNoSecurityTypes(t *testing.T) {
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, false, false, ""))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	if count := readFull(t, conn, 1)[0]; count != 0 {
		t.Fatalf("security type count = %d", count)
	}
	if reason := readReason(t, conn); reason == "" {
		t.Fatal("empty reason")
	}
}

func TestVeNCryptNoneWhenKVMDIsDisabled(t *testing.T) {
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, true), true, false, true, ""))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 2 || types[0] != rfb.SecurityVeNCrypt || types[1] != rfb.SecurityNone {
		t.Fatalf("security types = %v, want [VeNCrypt None]", types)
	}
	inner := negotiateVeNCrypt(t, conn)
	if len(inner) != 1 || inner[0] != rfb.VeNCryptNone {
		t.Fatalf("VeNCrypt auth types = %v, want [None]", inner)
	}
	selectVeNCryptType(t, conn, inner, rfb.VeNCryptNone)
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, conn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestVeNCryptPlainSuccess(t *testing.T) {
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, false, true, ""))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityVeNCrypt {
		t.Fatalf("security types = %v, want [VeNCrypt]", types)
	}
	inner := negotiateVeNCrypt(t, conn)
	if len(inner) != 1 || inner[0] != rfb.VeNCryptPlain {
		t.Fatalf("VeNCrypt auth types = %v, want [Plain]", inner)
	}
	selectVeNCryptType(t, conn, inner, rfb.VeNCryptPlain)
	writeVeNCryptPlain(t, conn, "admin", "secret")
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, conn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestVeNCryptPlainFailure(t *testing.T) {
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, false, true, ""))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityVeNCrypt {
		t.Fatalf("security types = %v", types)
	}
	inner := negotiateVeNCrypt(t, conn)
	selectVeNCryptType(t, conn, inner, rfb.VeNCryptPlain)
	writeVeNCryptPlain(t, conn, "admin", "bad")
	if got := readUint32(t, conn); got != 1 {
		t.Fatalf("security result = %d", got)
	}
	if reason := readReason(t, conn); reason != "Invalid username or password" {
		t.Fatalf("reason = %q", reason)
	}
}

func TestVeNCryptVNCAuth(t *testing.T) {
	passFile := filepath.Join(t.TempDir(), "vncpasswd")
	if err := os.WriteFile(passFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appAddr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, true, true, passFile))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 2 || types[0] != rfb.SecurityVeNCrypt || types[1] != rfb.SecurityVNCAuth {
		t.Fatalf("security types = %v, want [VeNCrypt VNCAuth]", types)
	}
	inner := negotiateVeNCrypt(t, conn)
	if len(inner) != 2 || inner[0] != rfb.VeNCryptPlain || inner[1] != rfb.VeNCryptVNCAuth {
		t.Fatalf("VeNCrypt auth types = %v, want [Plain VNCAuth]", inner)
	}
	selectVeNCryptType(t, conn, inner, rfb.VeNCryptVNCAuth)
	challenge := readFull(t, conn, 16)
	if _, err := conn.Write(encryptChallenge(challenge, []byte("secret"))); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, conn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestNewRequiresConfiguration(t *testing.T) {
	if _, err := New(nil, testLogger()); err == nil {
		t.Fatal("New(nil) unexpectedly succeeded")
	}
	main := kvmdTestConfig("/tmp/kvmd.sock", true)
	cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(cfg, testLogger()); err != nil {
		t.Fatalf("New(default config): %v", err)
	}
}
