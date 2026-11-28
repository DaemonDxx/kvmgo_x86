//go:build live

package vnc

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
	"github.com/pikvm/pikvmgo/internal/ustreamer"
)

// These tests run against a real kvmd/ustreamer/kvmd-vnc stack. They are
// disabled by default and are driven by scripts/vnc-acceptance.sh.
//
// Required environment:
//
//	PIKVMGO_VNC_LIVE=1
//	PIKVMGO_LIVE_VNC_ADDR=127.0.0.1:15900
//	PIKVMGO_LIVE_AUTH=none|vncauth|vencrypt|x509|vencrypt-none
//
// Optional: PIKVMGO_LIVE_USER, PIKVMGO_LIVE_PASS,
// PIKVMGO_LIVE_VNCAUTH_PASS, PIKVMGO_LIVE_REJECT_VNCAUTH_PASS (for rotation
// tests), PIKVMGO_LIVE_H264=1.

type liveAuth struct {
	mode      string
	user      string
	pass      string
	vncPass   string
	expectBad bool
}

func liveEnabled(t *testing.T) {
	t.Helper()
	if os.Getenv("PIKVMGO_VNC_LIVE") != "1" {
		t.Skip("set PIKVMGO_VNC_LIVE=1 to run live VNC acceptance tests")
	}
}

func liveAuthFromEnv(t *testing.T) liveAuth {
	t.Helper()
	auth := liveAuth{
		mode:    strings.ToLower(strings.TrimSpace(os.Getenv("PIKVMGO_LIVE_AUTH"))),
		user:    envOr("PIKVMGO_LIVE_USER", "admin"),
		pass:    envOr("PIKVMGO_LIVE_PASS", "secret"),
		vncPass: envOr("PIKVMGO_LIVE_VNCAUTH_PASS", "secret"),
	}
	if auth.mode == "" {
		auth.mode = "none"
	}
	return auth
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func liveAddr(t *testing.T) string {
	t.Helper()
	addr := os.Getenv("PIKVMGO_LIVE_VNC_ADDR")
	if addr == "" {
		t.Fatal("PIKVMGO_LIVE_VNC_ADDR is not set")
	}
	return addr
}

type liveSession struct {
	conn net.Conn
	r    *bufio.Reader
	init rfb.ServerInit
}

func (s *liveSession) close() {
	if s != nil && s.conn != nil {
		_ = s.conn.Close()
	}
}

func connectLive(t *testing.T, auth liveAuth) *liveSession {
	t.Helper()
	session, err := tryConnectLive(liveAddr(t), auth)
	if err != nil {
		t.Fatalf("connect (%s): %v", auth.mode, err)
	}
	t.Cleanup(session.close)
	return session
}

func tryConnectLive(addr string, auth liveAuth) (*liveSession, error) {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	fail := func(format string, args ...any) (*liveSession, error) {
		_ = conn.Close()
		return nil, fmt.Errorf(format, args...)
	}

	version := make([]byte, 12)
	if _, err := io.ReadFull(conn, version); err != nil {
		return fail("read server version: %w", err)
	}
	if string(version) != rfb.ServerVersion {
		return fail("server version = %q", version)
	}
	if _, err := io.WriteString(conn, "RFB 003.008\n"); err != nil {
		return fail("write client version: %w", err)
	}

	types, err := readSecurityTypesRaw(conn)
	if err != nil {
		return fail("read security types: %w", err)
	}
	if len(types) == 0 {
		return fail("server offered no security types")
	}

	var stream net.Conn = conn
	switch auth.mode {
	case "none":
		if !containsByte(types, rfb.SecurityNone) {
			return fail("None is not offered: %v", types)
		}
		if _, err := conn.Write([]byte{rfb.SecurityNone}); err != nil {
			return fail("select None: %w", err)
		}
		if err := readSecurityResult(conn); err != nil {
			return fail("None: %w", err)
		}
	case "vncauth":
		if !containsByte(types, rfb.SecurityVNCAuth) {
			return fail("VNCAuth is not offered: %v", types)
		}
		if _, err := conn.Write([]byte{rfb.SecurityVNCAuth}); err != nil {
			return fail("select VNCAuth: %w", err)
		}
		challenge := make([]byte, 16)
		if _, err := io.ReadFull(conn, challenge); err != nil {
			return fail("read VNCAuth challenge: %w", err)
		}
		if _, err := conn.Write(encryptChallenge(challenge, []byte(auth.vncPass))); err != nil {
			return fail("write VNCAuth response: %w", err)
		}
		if err := readSecurityResult(conn); err != nil {
			return fail("VNCAuth: %w", err)
		}
	case "vencrypt", "vencrypt-none", "x509", "x509-none":
		if !containsByte(types, rfb.SecurityVeNCrypt) {
			return fail("VeNCrypt is not offered: %v", types)
		}
		inner, err := vencryptClientHandshake(conn)
		if err != nil {
			return fail("VeNCrypt negotiation: %w", err)
		}
		tlsNeeded := auth.mode == "x509" || auth.mode == "x509-none"
		selected := rfb.VeNCryptPlain
		if auth.mode == "vencrypt-none" {
			selected = rfb.VeNCryptNone
		} else if auth.mode == "x509-none" {
			selected = rfb.VeNCryptX509None
		} else if tlsNeeded {
			selected = rfb.VeNCryptX509Plain
		}
		if !containsUint32(inner, selected) {
			return fail("VeNCrypt type %d is not offered: %v", selected, inner)
		}
		if _, err := conn.Write(uint32Bytes(selected)); err != nil {
			return fail("select VeNCrypt type: %w", err)
		}
		if tlsNeeded {
			ack := make([]byte, 1)
			if _, err := io.ReadFull(conn, ack); err != nil {
				return fail("read TLS ack: %w", err)
			}
			if ack[0] != 1 {
				return fail("TLS ack = %d", ack[0])
			}
			tlsConn := tls.Client(conn, &tls.Config{
				InsecureSkipVerify: true, // self-signed acceptance certificate
				MinVersion:         tls.VersionTLS12,
			})
			if err := tlsConn.Handshake(); err != nil {
				return fail("TLS handshake: %w", err)
			}
			stream = tlsConn
		}
		switch selected {
		case rfb.VeNCryptNone, rfb.VeNCryptX509None, rfb.VeNCryptTLSNone:
			// no credentials
		default:
			var lengths [8]byte
			binary.BigEndian.PutUint32(lengths[0:], uint32(len(auth.user)))
			binary.BigEndian.PutUint32(lengths[4:], uint32(len(auth.pass)))
			if _, err := stream.Write(lengths[:]); err != nil {
				return fail("write credential lengths: %w", err)
			}
			if _, err := io.WriteString(stream, auth.user+auth.pass); err != nil {
				return fail("write credentials: %w", err)
			}
		}
		if err := readSecurityResult(stream); err != nil {
			return fail("VeNCrypt: %w", err)
		}
	default:
		return fail("unknown PIKVMGO_LIVE_AUTH mode %q", auth.mode)
	}

	if _, err := stream.Write([]byte{1}); err != nil { // ClientInit, shared
		return fail("write ClientInit: %w", err)
	}
	reader := bufio.NewReader(stream)
	init, err := rfb.ReadServerInit(reader)
	if err != nil {
		return fail("ReadServerInit: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	return &liveSession{conn: stream, r: reader, init: init}, nil
}

func readSecurityTypesRaw(r io.Reader) ([]byte, error) {
	var count [1]byte
	if _, err := io.ReadFull(r, count[:]); err != nil {
		return nil, err
	}
	if count[0] == 0 {
		reason, _ := readReasonRaw(r)
		return nil, fmt.Errorf("server refused security types: %q", reason)
	}
	types := make([]byte, int(count[0]))
	if _, err := io.ReadFull(r, types); err != nil {
		return nil, err
	}
	return types, nil
}

func readReasonRaw(r io.Reader) (string, error) {
	var length [4]byte
	if _, err := io.ReadFull(r, length[:]); err != nil {
		return "", err
	}
	size := binary.BigEndian.Uint32(length[:])
	if size > 1<<20 {
		return "", fmt.Errorf("reason is too long: %d", size)
	}
	reason := make([]byte, int(size))
	_, err := io.ReadFull(r, reason)
	return string(reason), err
}

func readSecurityResult(r io.Reader) error {
	var result [4]byte
	if _, err := io.ReadFull(r, result[:]); err != nil {
		return err
	}
	if binary.BigEndian.Uint32(result[:]) == 0 {
		return nil
	}
	reason, _ := readReasonRaw(r)
	if reason == "" {
		return rfb.ErrAuthFailed
	}
	return fmt.Errorf("%w: %s", rfb.ErrAuthFailed, reason)
}

func vencryptClientHandshake(conn net.Conn) ([]uint32, error) {
	if _, err := conn.Write([]byte{rfb.SecurityVeNCrypt}); err != nil {
		return nil, err
	}
	version := make([]byte, 2)
	if _, err := io.ReadFull(conn, version); err != nil {
		return nil, err
	}
	if version[0] != 0 || version[1] != 2 {
		return nil, fmt.Errorf("server VeNCrypt version = %d.%d", version[0], version[1])
	}
	if _, err := conn.Write([]byte{0, 2}); err != nil {
		return nil, err
	}
	ack := make([]byte, 1)
	if _, err := io.ReadFull(conn, ack); err != nil {
		return nil, err
	}
	if ack[0] != 0 {
		return nil, fmt.Errorf("VeNCrypt version ack = %d", ack[0])
	}
	count := make([]byte, 1)
	if _, err := io.ReadFull(conn, count); err != nil {
		return nil, err
	}
	types := make([]uint32, int(count[0]))
	for i := range types {
		var raw [4]byte
		if _, err := io.ReadFull(conn, raw[:]); err != nil {
			return nil, err
		}
		types[i] = binary.BigEndian.Uint32(raw[:])
	}
	return types, nil
}

func uint32Bytes(value uint32) []byte {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], value)
	return raw[:]
}

func containsByte(values []byte, value byte) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

type liveUpdate struct {
	encoding int32
	data     []byte
	reset    bool
	width    uint16
	height   uint16
}

func readLiveUpdate(t *testing.T, r *bufio.Reader) liveUpdate {
	t.Helper()
	for {
		kind, err := r.ReadByte()
		if err != nil {
			t.Fatalf("read message type: %v", err)
		}
		if kind == 150 { // EnableContinuousUpdates server message
			continue
		}
		if kind != 0 {
			t.Fatalf("unexpected message type %d", kind)
		}
		header := make([]byte, 3)
		if _, err := io.ReadFull(r, header); err != nil {
			t.Fatalf("read framebuffer header: %v", err)
		}
		count := binary.BigEndian.Uint16(header[1:])
		if count != 1 {
			t.Fatalf("rectangles = %d", count)
		}
		rect := make([]byte, 12)
		if _, err := io.ReadFull(r, rect); err != nil {
			t.Fatalf("read rectangle: %v", err)
		}
		encoding := int32(binary.BigEndian.Uint32(rect[8:]))
		width := binary.BigEndian.Uint16(rect[4:])
		height := binary.BigEndian.Uint16(rect[6:])
		switch encoding {
		case rfb.EncodingResize:
			return liveUpdate{encoding: encoding, width: width, height: height}
		case rfb.EncodingRename:
			var length [4]byte
			if _, err := io.ReadFull(r, length[:]); err != nil {
				t.Fatalf("read desktop name length: %v", err)
			}
			size := binary.BigEndian.Uint32(length[:])
			data := make([]byte, size)
			if _, err := io.ReadFull(r, data); err != nil {
				t.Fatalf("read desktop name: %v", err)
			}
			return liveUpdate{encoding: encoding, data: data}
		case rfb.EncodingLEDs:
			state := make([]byte, 1)
			if _, err := io.ReadFull(r, state); err != nil {
				t.Fatalf("read LEDs state: %v", err)
			}
			return liveUpdate{encoding: encoding, data: state}
		case rfb.EncodingExtKeys, rfb.EncodingExtMouse:
			continue
		case rfb.EncodingTight:
			control := make([]byte, 1)
			if _, err := io.ReadFull(r, control); err != nil {
				t.Fatalf("read Tight control: %v", err)
			}
			if control[0]&0x80 == 0 {
				t.Fatalf("unexpected Tight control 0x%02x", control[0])
			}
			lengthByte := make([]byte, 1)
			if _, err := io.ReadFull(r, lengthByte); err != nil {
				t.Fatalf("read Tight length: %v", err)
			}
			size := int(lengthByte[0] & 0x7f)
			if lengthByte[0]&0x80 != 0 {
				next := make([]byte, 1)
				if _, err := io.ReadFull(r, next); err != nil {
					t.Fatalf("read Tight length: %v", err)
				}
				size |= int(next[0]&0x7f) << 7
				if next[0]&0x80 != 0 {
					third := make([]byte, 1)
					if _, err := io.ReadFull(r, third); err != nil {
						t.Fatalf("read Tight length: %v", err)
					}
					size |= int(third[0]) << 14
				}
			}
			data := make([]byte, size)
			if _, err := io.ReadFull(r, data); err != nil {
				t.Fatalf("read Tight data: %v", err)
			}
			return liveUpdate{encoding: encoding, data: data, width: width, height: height}
		case rfb.EncodingJPEG:
			data, err := readJPEGPayload(r)
			if err != nil {
				t.Fatalf("read JPEG payload: %v", err)
			}
			return liveUpdate{encoding: encoding, data: data, width: width, height: height}
		case rfb.EncodingH264:
			flags := make([]byte, 8)
			if _, err := io.ReadFull(r, flags); err != nil {
				t.Fatalf("read H264 flags: %v", err)
			}
			size := binary.BigEndian.Uint32(flags[0:])
			reset := binary.BigEndian.Uint32(flags[4:]) != 0
			data := make([]byte, size)
			if _, err := io.ReadFull(r, data); err != nil {
				t.Fatalf("read H264 data: %v", err)
			}
			return liveUpdate{encoding: encoding, data: data, reset: reset, width: width, height: height}
		default:
			t.Fatalf("unexpected encoding %d", encoding)
		}
	}
}

func readJPEGPayload(r *bufio.Reader) ([]byte, error) {
	data := make([]byte, 0, 64*1024)
	var previous byte
	for {
		value, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		data = append(data, value)
		if previous == 0xff && value == 0xd9 {
			return data, nil
		}
		previous = value
		if len(data) > 16<<20 {
			return nil, errors.New("JPEG payload is too large")
		}
	}
}

func writeLiveSetEncodings(t *testing.T, conn net.Conn, encodings ...int32) {
	t.Helper()
	payload := []byte{0, 0, 0}
	binary.BigEndian.PutUint16(payload[1:], uint16(len(encodings)))
	for _, encoding := range encodings {
		payload = append(payload, uint32Bytes(uint32(encoding))...)
	}
	if _, err := conn.Write(append([]byte{2}, payload...)); err != nil {
		t.Fatalf("write SetEncodings: %v", err)
	}
}

func writeLiveFramebufferRequest(t *testing.T, conn net.Conn) {
	t.Helper()
	if _, err := conn.Write([]byte{3, 0, 0, 0, 0, 0, 0, 32, 0, 24}); err != nil {
		t.Fatalf("write FramebufferUpdateRequest: %v", err)
	}
}

func enableLiveContinuousUpdates(t *testing.T, conn net.Conn) {
	t.Helper()
	if _, err := conn.Write([]byte{150, 1, 0, 0, 0, 0, 0, 32, 0, 24}); err != nil {
		t.Fatalf("write EnableContinuousUpdates: %v", err)
	}
}

func writeLiveKey(t *testing.T, conn net.Conn, keysym uint32, down bool) {
	t.Helper()
	var payload [7]byte
	if down {
		payload[0] = 1
	}
	binary.BigEndian.PutUint32(payload[3:], keysym)
	if _, err := conn.Write(append([]byte{4}, payload[:]...)); err != nil {
		t.Fatalf("write key event: %v", err)
	}
}

func writeLiveQEMUKey(t *testing.T, conn net.Conn, down bool, code uint32) {
	t.Helper()
	payload := make([]byte, 11)
	if down {
		binary.BigEndian.PutUint16(payload[1:], 1)
	}
	binary.BigEndian.PutUint32(payload[7:], code)
	if _, err := conn.Write(append([]byte{255}, payload...)); err != nil {
		t.Fatalf("write QEMU key event: %v", err)
	}
}

func writeLivePointer(t *testing.T, conn net.Conn, buttons byte, x, y uint16, ext byte) {
	t.Helper()
	payload := []byte{5, buttons, byte(x >> 8), byte(x), byte(y >> 8), byte(y)}
	if buttons&0x80 != 0 {
		payload = append(payload, ext)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write pointer event: %v", err)
	}
}

func writeLiveClipboard(t *testing.T, conn net.Conn, text string) {
	t.Helper()
	payload := make([]byte, 7+len(text))
	binary.BigEndian.PutUint32(payload[3:], uint32(len(text)))
	copy(payload[7:], text)
	if _, err := conn.Write(append([]byte{6}, payload...)); err != nil {
		t.Fatalf("write ClientCutText: %v", err)
	}
}

func startLiveVideo(t *testing.T, session *liveSession, encodings ...int32) {
	t.Helper()
	writeLiveSetEncodings(t, session.conn, encodings...)
	enableLiveContinuousUpdates(t, session.conn)
	writeLiveFramebufferRequest(t, session.conn)
}

func waitForLiveVideo(t *testing.T, session *liveSession, encodings ...int32) []liveUpdate {
	t.Helper()
	startLiveVideo(t, session, encodings...)

	deadline := time.Now().Add(10 * time.Second)
	var updates []liveUpdate
	for time.Now().Before(deadline) {
		update := readLiveUpdate(t, session.r)
		updates = append(updates, update)
		switch update.encoding {
		case rfb.EncodingTight, rfb.EncodingJPEG, rfb.EncodingH264:
			return updates
		}
	}
	t.Fatalf("no video update within 10s; got %d updates", len(updates))
	return nil
}

func TestLiveVideoTight(t *testing.T) {
	liveEnabled(t)
	session := connectLive(t, liveAuthFromEnv(t))
	t.Logf("ServerInit: %dx%d %q", session.init.Width, session.init.Height, session.init.Name)
	updates := waitForLiveVideo(t, session, rfb.EncodingTight, -32, rfb.EncodingResize, rfb.EncodingContUpdates)
	last := updates[len(updates)-1]
	if last.encoding != rfb.EncodingTight {
		t.Fatalf("last encoding = %d, want Tight", last.encoding)
	}
	if len(last.data) < 2 || last.data[0] != 0xff || last.data[1] != 0xd8 {
		t.Fatalf("Tight payload is not JPEG: %x", last.data[:min(8, len(last.data))])
	}
}

func TestLiveVideoJPEG(t *testing.T) {
	liveEnabled(t)
	session := connectLive(t, liveAuthFromEnv(t))
	updates := waitForLiveVideo(t, session, rfb.EncodingJPEG, -32, rfb.EncodingResize)
	last := updates[len(updates)-1]
	if last.encoding != rfb.EncodingJPEG {
		t.Fatalf("last encoding = %d, want JPEG", last.encoding)
	}
	if len(last.data) < 2 || last.data[0] != 0xff || last.data[1] != 0xd8 {
		t.Fatalf("JPEG payload is not JPEG: %x", last.data[:min(8, len(last.data))])
	}
}

func TestLiveUI(t *testing.T) {
	liveEnabled(t)
	session := connectLive(t, liveAuthFromEnv(t))
	updates := waitForLiveVideo(t, session,
		rfb.EncodingTight, -32, rfb.EncodingResize, rfb.EncodingRename,
		rfb.EncodingLEDs, rfb.EncodingContUpdates, rfb.EncodingExtKeys, rfb.EncodingExtMouse,
	)

	var sawResize, sawRename, sawVideo bool
	scan := func(update liveUpdate) {
		switch update.encoding {
		case rfb.EncodingResize:
			sawResize = true
		case rfb.EncodingRename:
			sawRename = len(update.data) > 0
		case rfb.EncodingTight:
			sawVideo = true
		}
	}
	for _, update := range updates {
		scan(update)
	}
	// DesktopName arrives from the asynchronous kvmd info event and may be
	// sent slightly after the first video frame. Continuous updates keep the
	// stream flowing, so a few more rectangles are cheap.
	for i := 0; i < 60 && (!sawRename || !sawResize); i++ {
		scan(readLiveUpdate(t, session.r))
	}
	if !sawVideo {
		t.Fatal("no video frame")
	}
	if !sawRename {
		t.Fatal("no DesktopName update")
	}
	if !sawResize && (session.init.Width != 1280 || session.init.Height != 720) {
		t.Fatalf("expected a resize update, ServerInit=%dx%d", session.init.Width, session.init.Height)
	}

	// Input must not break the connection; the CH9329 byte stream is checked
	// by scripts/vnc-acceptance.sh via socat's raw log.
	writeLiveClipboard(t, session.conn, "acceptance")
	writeLiveKey(t, session.conn, 0xffe9, true)
	writeLiveKey(t, session.conn, 0xffe9, false)
	writeLiveKey(t, session.conn, 0xffe9, true)
	writeLiveKey(t, session.conn, 0xffe9, false)
	writeLiveKey(t, session.conn, 0x50, true)
	writeLiveKey(t, session.conn, 0x50, false)
	time.Sleep(500 * time.Millisecond)
}

func TestLiveLEDs(t *testing.T) {
	liveEnabled(t)
	if os.Getenv("PIKVMGO_LIVE_EXPECT_LEDS") != "1" {
		t.Skip("set PIKVMGO_LIVE_EXPECT_LEDS=1 when kvmd HID reports LEDs")
	}
	session := connectLive(t, liveAuthFromEnv(t))
	startLiveVideo(t, session, rfb.EncodingTight, -32, rfb.EncodingLEDs, rfb.EncodingContUpdates)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		update := readLiveUpdate(t, session.r)
		if update.encoding == rfb.EncodingLEDs {
			if len(update.data) != 1 {
				t.Fatalf("LEDs payload = %v", update.data)
			}
			return
		}
	}
	t.Fatal("no QEMU LED State update")
}

func TestLiveNoResize(t *testing.T) {
	liveEnabled(t)
	session := connectLive(t, liveAuthFromEnv(t))
	startLiveVideo(t, session, rfb.EncodingTight, -32) // deliberately no DesktopSize
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		update := readLiveUpdate(t, session.r)
		if update.encoding == rfb.EncodingResize {
			t.Fatal("server sent DesktopSize although the client did not advertise it")
		}
		if update.encoding == rfb.EncodingTight {
			if len(update.data) < 2 || update.data[0] != 0xff || update.data[1] != 0xd8 {
				t.Fatalf("no-resize update is not a JPEG text frame: %x", update.data[:min(8, len(update.data))])
			}
			return
		}
	}
	t.Fatal("no Tight JPEG update without DesktopSize")
}

func TestLiveInput(t *testing.T) {
	liveEnabled(t)
	session := connectLive(t, liveAuthFromEnv(t))
	_ = waitForLiveVideo(t, session,
		rfb.EncodingTight, -32, rfb.EncodingExtKeys, rfb.EncodingExtMouse,
	)

	// Printable keys and modifiers.
	writeLiveKey(t, session.conn, 0x61, true)
	writeLiveKey(t, session.conn, 0x61, false)
	writeLiveKey(t, session.conn, 0x41, true) // fake Shift
	writeLiveKey(t, session.conn, 0x41, false)
	writeLiveKey(t, session.conn, 0xffe1, true) // Shift
	writeLiveKey(t, session.conn, 0x61, true)
	writeLiveKey(t, session.conn, 0x61, false)
	writeLiveKey(t, session.conn, 0xffe1, false)
	writeLiveKey(t, session.conn, 0xffea, true) // AltGr
	writeLiveKey(t, session.conn, 0x71, true)
	writeLiveKey(t, session.conn, 0x71, false)
	writeLiveKey(t, session.conn, 0xffea, false)
	writeLiveKey(t, session.conn, 0xffe3, true) // Ctrl
	writeLiveKey(t, session.conn, 0x63, true)
	writeLiveKey(t, session.conn, 0x63, false)
	writeLiveKey(t, session.conn, 0xffe3, false)

	// QEMU Extended Key Event: 0x1e is the AT1 code for KEY_A.
	writeLiveQEMUKey(t, session.conn, true, 0x1e)
	writeLiveQEMUKey(t, session.conn, false, 0x1e)

	// Mouse corners, all buttons, wheel and extended buttons.
	writeLivePointer(t, session.conn, 0x00, 0, 0, 0)
	writeLivePointer(t, session.conn, 0x00, 1279, 719, 0)
	writeLivePointer(t, session.conn, 0x01, 100, 100, 0)
	writeLivePointer(t, session.conn, 0x00, 100, 100, 0)
	writeLivePointer(t, session.conn, 0x04, 100, 100, 0)
	writeLivePointer(t, session.conn, 0x00, 100, 100, 0)
	writeLivePointer(t, session.conn, 0x02, 100, 100, 0)
	writeLivePointer(t, session.conn, 0x00, 100, 100, 0)
	writeLivePointer(t, session.conn, 0x80, 100, 100, 0x2) // back
	writeLivePointer(t, session.conn, 0x80, 100, 100, 0x0)
	writeLivePointer(t, session.conn, 0x80, 100, 100, 0x1) // forward
	writeLivePointer(t, session.conn, 0x80, 100, 100, 0x0)
	writeLivePointer(t, session.conn, 0x08, 100, 100, 0) // wheel up
	writeLivePointer(t, session.conn, 0x00, 100, 100, 0)
	writeLivePointer(t, session.conn, 0x10, 100, 100, 0) // wheel down
	writeLivePointer(t, session.conn, 0x00, 100, 100, 0)

	// Clipboard print: Alt, Alt, P. The text must reach /hid/print and then
	// the CH9329 keyboard frames.
	writeLiveClipboard(t, session.conn, "acceptance")
	writeLiveKey(t, session.conn, 0xffe9, true)
	writeLiveKey(t, session.conn, 0xffe9, false)
	writeLiveKey(t, session.conn, 0xffe9, true)
	writeLiveKey(t, session.conn, 0xffe9, false)
	writeLiveKey(t, session.conn, 0x50, true)
	writeLiveKey(t, session.conn, 0x50, false)

	time.Sleep(2 * time.Second)
}

func TestLiveAuth(t *testing.T) {
	liveEnabled(t)
	auth := liveAuthFromEnv(t)
	if auth.mode == "vencrypt-none" || auth.mode == "x509-none" {
		session := connectLive(t, auth)
		if session.init.Name == "" {
			t.Fatal("empty desktop name")
		}
		return
	}
	if auth.mode == "none" {
		session := connectLive(t, auth)
		if session.init.Name == "" {
			t.Fatal("empty desktop name")
		}
		return
	}

	// Correct credentials.
	session := connectLive(t, auth)
	if session.init.Name == "" {
		t.Fatal("empty desktop name")
	}
	session.close()

	// Wrong password must be rejected.
	bad := auth
	switch auth.mode {
	case "vncauth":
		// VNCAuth uses only the first 8 bytes of the password. Change the
		// beginning, otherwise appending "-wrong" would produce the same DES
		// key for an already 8-byte-long password.
		bad.vncPass = envOr("PIKVMGO_LIVE_REJECT_VNCAUTH_PASS", "!"+auth.vncPass)
	case "vencrypt", "x509":
		bad.pass = auth.pass + "-wrong"
	default:
		t.Fatalf("unsupported auth mode %q", auth.mode)
	}
	session, err := tryConnectLive(liveAddr(t), bad)
	if err == nil {
		session.close()
		t.Fatalf("wrong password was accepted in %s mode", auth.mode)
	}
	if !errors.Is(err, rfb.ErrAuthFailed) {
		t.Fatalf("expected authentication rejection in %s mode, got %v", auth.mode, err)
	}
}

func TestLiveRejectWithoutJPEG(t *testing.T) {
	liveEnabled(t)
	session := connectLive(t, liveAuthFromEnv(t))
	writeLiveSetEncodings(t, session.conn, 0, -32) // Raw only
	_ = session.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var one [1]byte
	if _, err := io.ReadFull(session.r, one[:]); err == nil {
		t.Fatal("server did not close a client without Tight/JPEG")
	}
}

func TestLiveSetEncodingsTimeout(t *testing.T) {
	liveEnabled(t)
	session := connectLive(t, liveAuthFromEnv(t))
	start := time.Now()
	_ = session.conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	var one [1]byte
	_, err := io.ReadFull(session.r, one[:])
	if err == nil {
		t.Fatal("server did not close a client without SetEncodings")
	}
	if elapsed := time.Since(start); elapsed < 4*time.Second {
		t.Fatalf("connection closed too early: %v", elapsed)
	}
}

func TestLiveLifecycle(t *testing.T) {
	liveEnabled(t)
	auth := liveAuthFromEnv(t)
	encodings := []int32{rfb.EncodingTight, -32, rfb.EncodingResize, rfb.EncodingContUpdates}

	// Two clients connected at the same time must both receive video.
	first := connectLive(t, auth)
	second := connectLive(t, auth)
	startLiveVideo(t, first, encodings...)
	startLiveVideo(t, second, encodings...)
	for name, session := range map[string]*liveSession{"first": first, "second": second} {
		deadline := time.Now().Add(10 * time.Second)
		sawVideo := false
		for time.Now().Before(deadline) && !sawVideo {
			update := readLiveUpdate(t, session.r)
			if update.encoding == rfb.EncodingTight || update.encoding == rfb.EncodingJPEG {
				sawVideo = true
			}
		}
		if !sawVideo {
			t.Fatalf("%s concurrent client did not receive video", name)
		}
	}
	first.close()
	second.close()

	// Sequential reconnects must not exhaust the server.
	for i := 0; i < 5; i++ {
		session := connectLive(t, auth)
		_ = waitForLiveVideo(t, session, encodings...)
		session.close()
	}

	// The memsink client must be released after the last disconnect. The
	// harness configures a short ustreamer client TTL for this check.
	if sock := os.Getenv("PIKVMGO_LIVE_USTREAMER_SOCK"); sock != "" {
		client := ustreamer.NewClient(ustreamer.Options{UnixPath: sock})
		defer client.Close()
		deadline := time.Now().Add(8 * time.Second)
		for {
			state, err := client.GetState(context.Background())
			if err != nil {
				t.Fatalf("ustreamer state: %v", err)
			}
			sinks, _ := state["sinks"].(map[string]any)
			jpeg, _ := sinks["jpeg"].(map[string]any)
			if jpeg != nil {
				if hasClients, _ := jpeg["has_clients"].(bool); !hasClients {
					break
				}
			} else {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("ustreamer JPEG sink still has clients: %#v", state)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
}

func TestLiveH264(t *testing.T) {
	liveEnabled(t)
	if os.Getenv("PIKVMGO_LIVE_H264") != "1" {
		t.Skip("set PIKVMGO_LIVE_H264=1 to run the H264 memsink test")
	}
	session := connectLive(t, liveAuthFromEnv(t))
	updates := waitForLiveVideo(t, session,
		rfb.EncodingH264, rfb.EncodingTight, -32, rfb.EncodingResize,
	)
	last := updates[len(updates)-1]
	if last.encoding != rfb.EncodingH264 {
		t.Fatalf("last encoding = %d, want H264", last.encoding)
	}
	if len(last.data) < 5 || !hasH264NAL(last.data, 5) {
		t.Fatalf("first H264 frame is not a keyframe: %x", last.data[:min(16, len(last.data))])
	}
	if !hasH264NAL(last.data, 7) || !hasH264NAL(last.data, 8) {
		t.Fatal("first H264 keyframe is missing SPS/PPS")
	}
	if !last.reset {
		t.Fatal("H264 reset flag is not set for the first frame")
	}

	sawDelta := false
	for range 120 {
		update := readLiveUpdate(t, session.r)
		if update.encoding == rfb.EncodingH264 && !update.reset && !hasH264NAL(update.data, 5) {
			sawDelta = true
			break
		}
	}
	if !sawDelta {
		t.Fatal("no H264 delta frame after the keyframe")
	}
}

func hasH264NAL(data []byte, want byte) bool {
	for i := 0; i+4 < len(data); i++ {
		if data[i] != 0 || data[i+1] != 0 {
			continue
		}
		var offset int
		switch {
		case data[i+2] == 1:
			offset = i + 3
		case data[i+2] == 0 && i+4 < len(data) && data[i+3] == 1:
			offset = i + 4
		default:
			continue
		}
		if offset < len(data) && data[offset]&0x1f == want {
			return true
		}
	}
	return false
}
