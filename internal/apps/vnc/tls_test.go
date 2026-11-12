package vnc

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
)

func writeTestCertificate(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "PiKVM test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "server.crt")
	keyPath := filepath.Join(dir, "server.key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath
}

func sameUint32(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func startTLSClient(t *testing.T, conn net.Conn, expected []uint32, selected uint32) *tls.Conn {
	t.Helper()
	inner := negotiateVeNCrypt(t, conn)
	if !sameUint32(inner, expected) {
		t.Fatalf("VeNCrypt auth types = %v, want %v", inner, expected)
	}
	selectVeNCryptType(t, conn, inner, selected)
	if ack := readFull(t, conn, 1)[0]; ack != 1 {
		t.Fatalf("VeNCrypt TLS ack = %d", ack)
	}
	tlsConn := tls.Client(conn, &tls.Config{
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS12,
	})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatalf("TLS handshake: %v", err)
	}
	t.Cleanup(func() { _ = tlsConn.Close() })
	return tlsConn
}

func TestX509PlainSuccess(t *testing.T) {
	certPath, keyPath := writeTestCertificate(t)
	addr := startTestApp(t, testConfigWithTLS(t, startFakeKVMD(t, false), false, false, true, "", certPath, keyPath))
	conn := dialRFB(t, addr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != rfb.SecurityVeNCrypt {
		t.Fatalf("security types = %v", types)
	}
	tlsConn := startTLSClient(t, conn, []uint32{
		rfb.VeNCryptPlain, rfb.VeNCryptX509Plain, rfb.VeNCryptTLSPlain,
	}, rfb.VeNCryptX509Plain)
	writeVeNCryptPlain(t, tlsConn, "admin", "secret")
	if got := readUint32(t, tlsConn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := tlsConn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, tlsConn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestX509PlainFailure(t *testing.T) {
	certPath, keyPath := writeTestCertificate(t)
	addr := startTestApp(t, testConfigWithTLS(t, startFakeKVMD(t, false), false, false, true, "", certPath, keyPath))
	conn := dialRFB(t, addr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	_ = readSecurityTypes(t, conn)
	tlsConn := startTLSClient(t, conn, []uint32{
		rfb.VeNCryptPlain, rfb.VeNCryptX509Plain, rfb.VeNCryptTLSPlain,
	}, rfb.VeNCryptX509Plain)
	writeVeNCryptPlain(t, tlsConn, "admin", "bad")
	if got := readUint32(t, tlsConn); got != 1 {
		t.Fatalf("security result = %d", got)
	}
	if reason := readReason(t, tlsConn); reason != "Invalid username or password" {
		t.Fatalf("reason = %q", reason)
	}
}

func TestTLSPlainUsesCertificate(t *testing.T) {
	certPath, keyPath := writeTestCertificate(t)
	addr := startTestApp(t, testConfigWithTLS(t, startFakeKVMD(t, false), false, false, true, "", certPath, keyPath))
	conn := dialRFB(t, addr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	_ = readSecurityTypes(t, conn)
	tlsConn := startTLSClient(t, conn, []uint32{
		rfb.VeNCryptPlain, rfb.VeNCryptX509Plain, rfb.VeNCryptTLSPlain,
	}, rfb.VeNCryptTLSPlain)
	writeVeNCryptPlain(t, tlsConn, "admin", "secret")
	if got := readUint32(t, tlsConn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := tlsConn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, tlsConn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestX509VNCAuth(t *testing.T) {
	certPath, keyPath := writeTestCertificate(t)
	passFile := filepath.Join(t.TempDir(), "vncpasswd")
	if err := os.WriteFile(passFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := startTestApp(t, testConfigWithTLS(
		t, startFakeKVMD(t, false), false, true, true, passFile, certPath, keyPath))
	conn := dialRFB(t, addr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 2 || types[0] != rfb.SecurityVeNCrypt || types[1] != rfb.SecurityVNCAuth {
		t.Fatalf("security types = %v", types)
	}
	tlsConn := startTLSClient(t, conn, []uint32{
		rfb.VeNCryptPlain, rfb.VeNCryptX509Plain, rfb.VeNCryptTLSPlain,
		rfb.VeNCryptVNCAuth, rfb.VeNCryptX509VNCAuth, rfb.VeNCryptTLSVNCAuth,
	}, rfb.VeNCryptX509VNCAuth)
	challenge := readFull(t, tlsConn, 16)
	if _, err := tlsConn.Write(encryptChallenge(challenge, []byte("secret"))); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, tlsConn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := tlsConn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, tlsConn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestX509None(t *testing.T) {
	certPath, keyPath := writeTestCertificate(t)
	addr := startTestApp(t, testConfigWithTLS(t, startFakeKVMD(t, true), true, false, true, "", certPath, keyPath))
	conn := dialRFB(t, addr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 2 || types[0] != rfb.SecurityVeNCrypt || types[1] != rfb.SecurityNone {
		t.Fatalf("security types = %v", types)
	}
	tlsConn := startTLSClient(t, conn, []uint32{
		rfb.VeNCryptNone, rfb.VeNCryptX509None, rfb.VeNCryptTLSNone,
	}, rfb.VeNCryptX509None)
	if got := readUint32(t, tlsConn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := tlsConn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if init := readServerInit(t, tlsConn); init.Name != "PiKVM" {
		t.Fatalf("ServerInit = %+v", init)
	}
}

func TestTLSNotAdvertisedWithoutCertificate(t *testing.T) {
	addr := startTestApp(t, testConfig(t, startFakeKVMD(t, false), false, false, true, ""))
	conn := dialRFB(t, addr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	_ = readSecurityTypes(t, conn)
	inner := negotiateVeNCrypt(t, conn)
	if len(inner) != 1 || inner[0] != rfb.VeNCryptPlain {
		t.Fatalf("VeNCrypt auth types = %v, want [Plain]", inner)
	}
	for _, authType := range inner {
		if authType >= rfb.VeNCryptTLSNone && authType <= rfb.VeNCryptX509Plain {
			t.Fatalf("TLS auth type %d advertised without certificate", authType)
		}
	}
}
