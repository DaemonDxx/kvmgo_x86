package vnc

import (
	"context"
	"encoding/binary"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/config"
)

type wsFrame struct {
	Op   byte
	Data []byte
}

type fakeProxy struct {
	t      *testing.T
	sock   string
	server *http.Server
	ln     net.Listener

	mu             sync.Mutex
	hidParams      []url.Values
	streamerParams []url.Values
	prints         []string
	wsQueries      []url.Values
	frames         chan wsFrame
	started        chan struct{}
	wsClosed       chan struct{}
	streamClosed   chan struct{}
}

func startFakeProxy(t *testing.T) *fakeProxy {
	t.Helper()
	dir, err := os.MkdirTemp("", "pikvmgo-vnc-proxy-*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "kvmd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	fake := &fakeProxy{
		t:            t,
		sock:         sock,
		ln:           ln,
		frames:       make(chan wsFrame, 256),
		started:      make(chan struct{}),
		wsClosed:     make(chan struct{}, 4),
		streamClosed: make(chan struct{}, 4),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/check", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/hid/set_params", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		fake.hidParams = append(fake.hidParams, r.URL.Query())
		fake.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/hid/keymaps", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true,"result":{"keymaps":{"default":"en-us","available":["en-us"]}}}`)
	})
	mux.HandleFunc("/hid/print", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		fake.mu.Lock()
		fake.prints = append(fake.prints, string(data))
		fake.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/streamer", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true,"result":{"features":{"quality":true},"limits":{}}}`)
	})
	mux.HandleFunc("/streamer/set_params", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		fake.streamerParams = append(fake.streamerParams, r.URL.Query())
		fake.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/ws", fake.handleWS)
	mux.HandleFunc("/stream", fake.handleStream)
	fake.server = &http.Server{Handler: mux}
	go func() { _ = fake.server.Serve(ln) }()
	t.Cleanup(func() {
		_ = fake.server.Close()
		_ = ln.Close()
	})
	return fake
}

func (f *fakeProxy) handleWS(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	f.mu.Lock()
	f.wsQueries = append(f.wsQueries, r.URL.Query())
	f.mu.Unlock()
	select {
	case <-f.started:
	default:
		close(f.started)
	}
	_ = conn.WriteJSON(map[string]any{
		"event_type": "info",
		"event":      map[string]any{"node": map[string]any{"host": "pikvm.local"}},
	})
	_ = conn.WriteJSON(map[string]any{
		"event_type": "hid",
		"event": map[string]any{
			"keyboard": map[string]any{"leds": map[string]any{"caps": true, "scroll": false, "num": true}},
		},
	})
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			f.wsClosed <- struct{}{}
			return
		}
		if messageType != websocket.BinaryMessage || len(data) < 2 {
			continue
		}
		f.frames <- wsFrame{Op: data[0], Data: append([]byte(nil), data[1:]...)}
	}
}

func (f *fakeProxy) handleStream(w http.ResponseWriter, r *http.Request) {
	defer func() { f.streamClosed <- struct{}{} }()
	data, err := makeTextJPEG(640, 480, 80, "video")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	mw := multipart.NewWriter(w)
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+mw.Boundary())
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	header := textproto.MIMEHeader{
		"Content-Type":       []string{"image/jpeg"},
		"X-UStreamer-Online": []string{"true"},
		"X-UStreamer-Width":  []string{"640"},
		"X-UStreamer-Height": []string{"480"},
	}
	writePart := func() bool {
		part, err := mw.CreatePart(header)
		if err != nil {
			return false
		}
		if _, err := part.Write(data); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	if !writePart() {
		return
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if !writePart() {
				return
			}
		}
	}
}

func (f *fakeProxy) waitFrame(t *testing.T, timeout time.Duration) wsFrame {
	t.Helper()
	select {
	case frame := <-f.frames:
		return frame
	case <-time.After(timeout):
		t.Fatal("timed out waiting for websocket frame")
		return wsFrame{}
	}
}

func (f *fakeProxy) waitOp(t *testing.T, op byte, timeout time.Duration) wsFrame {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case frame := <-f.frames:
			if frame.Op == op {
				return frame
			}
		case <-deadline:
			t.Fatalf("timed out waiting for websocket op %d", op)
			return wsFrame{}
		}
	}
}

func (f *fakeProxy) waitButton(t *testing.T, code uint16, timeout time.Duration) wsFrame {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case frame := <-f.frames:
			if frame.Op == 2 && len(frame.Data) == 3 && binary.BigEndian.Uint16(frame.Data[1:]) == code {
				return frame
			}
		case <-deadline:
			t.Fatalf("timed out waiting for mouse button 0x%x", code)
			return wsFrame{}
		}
	}
}

func (f *fakeProxy) printCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prints)
}

func (f *fakeProxy) firstPrint() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.prints) == 0 {
		return ""
	}
	return f.prints[0]
}

func testProxyConfig(t *testing.T, sock, keymap string) *config.Section {
	t.Helper()
	main := kvmdTestConfig(sock, true)
	main["vnc"] = map[string]any{
		"server": map[string]any{"host": "127.0.0.1", "port": 5900},
		"keymap": keymap,
		"auth": map[string]any{
			"vncauth":  map[string]any{"enabled": false},
			"vencrypt": map[string]any{"enabled": false},
		},
	}
	cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("config.Make: %v", err)
	}
	return cfg
}

func writeSetEncodings(t *testing.T, conn net.Conn, encodings ...int32) {
	t.Helper()
	payload := []byte{0, 0, 0} // padding + uint16 count
	binary.BigEndian.PutUint16(payload[1:], uint16(len(encodings)))
	for _, encoding := range encodings {
		var raw [4]byte
		binary.BigEndian.PutUint32(raw[:], uint32(encoding))
		payload = append(payload, raw[:]...)
	}
	if _, err := conn.Write(append([]byte{2}, payload...)); err != nil {
		t.Fatalf("write SetEncodings: %v", err)
	}
}

func writeFramebufferRequest(t *testing.T, conn net.Conn) {
	t.Helper()
	if _, err := conn.Write([]byte{3, 0, 0, 0, 0, 0, 0, 32, 0, 24}); err != nil {
		t.Fatalf("write FB request: %v", err)
	}
}

func writeKey(t *testing.T, conn net.Conn, keysym uint32, down bool) {
	t.Helper()
	var payload [7]byte
	if down {
		payload[0] = 1
	}
	binary.BigEndian.PutUint32(payload[3:], keysym)
	if _, err := conn.Write(append([]byte{4}, payload[:]...)); err != nil {
		t.Fatalf("write key: %v", err)
	}
}

func writePointer(t *testing.T, conn net.Conn, buttons byte, x, y uint16, ext byte) {
	t.Helper()
	payload := []byte{5, buttons, byte(x >> 8), byte(x), byte(y >> 8), byte(y)}
	if buttons&0x80 != 0 {
		payload = append(payload, ext)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write pointer: %v", err)
	}
}

// readFramebufferUpdate reads one FramebufferUpdate and returns its encoding
// and payload. Server-to-client message 150 is skipped.
func readFramebufferUpdate(t *testing.T, conn net.Conn) (int32, []byte) {
	t.Helper()
	for {
		var kind [1]byte
		if _, err := io.ReadFull(conn, kind[:]); err != nil {
			t.Fatalf("read message type: %v", err)
		}
		if kind[0] == 150 {
			continue
		}
		if kind[0] != 0 {
			t.Fatalf("message type = %d", kind[0])
		}
		header := readFull(t, conn, 3)
		count := binary.BigEndian.Uint16(header[1:])
		if count != 1 {
			t.Fatalf("rectangles = %d", count)
		}
		rectHeader := readFull(t, conn, 12)
		encoding := int32(binary.BigEndian.Uint32(rectHeader[8:]))
		switch encoding {
		case -223: // resize
			return encoding, nil
		case -307: // desktop name
			length := int(binary.BigEndian.Uint32(readFull(t, conn, 4)))
			return encoding, readFull(t, conn, length)
		case -261: // QEMU LEDs
			return encoding, readFull(t, conn, 1)
		case -258, -316: // ext keys / ext mouse
			continue
		case 7: // Tight
			control := readFull(t, conn, 1)[0]
			if control&0x80 == 0 {
				t.Fatalf("unexpected Tight control = 0x%02x", control)
			}
			byte1 := int(readFull(t, conn, 1)[0])
			length := byte1 & 0x7f
			if byte1&0x80 != 0 {
				byte2 := int(readFull(t, conn, 1)[0])
				length |= (byte2 & 0x7f) << 7
				if byte2&0x80 != 0 {
					byte3 := int(readFull(t, conn, 1)[0])
					length |= byte3 << 14
				}
			}
			return encoding, readFull(t, conn, length)
		default:
			t.Fatalf("unexpected encoding %d", encoding)
		}
	}
}

type fakeFrameSource struct {
	format int
	frames chan *streamFrame
}

func (s *fakeFrameSource) Open(ctx context.Context) (frameReader, error) {
	return &fakeFrameReader{source: s, ctx: ctx}, nil
}
func (s *fakeFrameSource) Format() int    { return s.format }
func (s *fakeFrameSource) String() string { return "fake" }

type fakeFrameReader struct {
	source *fakeFrameSource
	ctx    context.Context
}

func (r *fakeFrameReader) ReadFrame(bool) (*streamFrame, error) {
	select {
	case <-r.ctx.Done():
		return nil, r.ctx.Err()
	case frame := <-r.source.frames:
		return frame, nil
	}
}
func (r *fakeFrameReader) Close() error { return nil }

func startTestAppWithSources(t *testing.T, cfg *config.Section, sources []frameSource) string {
	t.Helper()
	app, err := New(cfg, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	app.sources = sources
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

func readH264Update(t *testing.T, conn net.Conn) (data []byte, reset bool) {
	t.Helper()
	for {
		var kind [1]byte
		if _, err := io.ReadFull(conn, kind[:]); err != nil {
			t.Fatalf("read message type: %v", err)
		}
		if kind[0] == 150 {
			continue
		}
		if kind[0] != 0 {
			t.Fatalf("message type = %d", kind[0])
		}
		header := readFull(t, conn, 3)
		if binary.BigEndian.Uint16(header[1:]) != 1 {
			t.Fatalf("rectangles = %d", binary.BigEndian.Uint16(header[1:]))
		}
		rect := readFull(t, conn, 12)
		encoding := int32(binary.BigEndian.Uint32(rect[8:]))
		switch encoding {
		case -258, -316:
			continue
		case -223:
			continue
		case 50:
			flags := readFull(t, conn, 8)
			length := int(binary.BigEndian.Uint32(flags[0:]))
			reset = binary.BigEndian.Uint32(flags[4:]) != 0
			return readFull(t, conn, length), reset
		default:
			t.Fatalf("unexpected encoding %d", encoding)
		}
	}
}

func TestH264AndResizePseudoEncoding(t *testing.T) {
	fake := startFakeProxy(t)
	keymapPath := filepath.Join(t.TempDir(), "en-us")
	if err := os.WriteFile(keymapPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	source := &fakeFrameSource{
		format: 875967048, // V4L2_PIX_FMT_H264
		frames: make(chan *streamFrame, 8),
	}
	source.frames <- &streamFrame{Format: 875967048, Width: 1024, Height: 768, Key: true, Data: []byte{0, 0, 0, 1, 0x67}}
	source.frames <- &streamFrame{Format: 875967048, Width: 1024, Height: 768, Data: []byte{0, 0, 1}}
	source.frames <- &streamFrame{Format: 875967048, Width: 1024, Height: 768, Data: []byte{0, 0, 2}}

	appAddr := startTestAppWithSources(t, testProxyConfig(t, fake.sock, keymapPath), []frameSource{source})
	conn := dialRFB(t, appAddr)
	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	_ = readSecurityTypes(t, conn)
	if _, err := conn.Write([]byte{1}); err != nil { // SecurityNone
		t.Fatal(err)
	}
	_ = readUint32(t, conn)
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	_ = readServerInit(t, conn)

	writeSetEncodings(t, conn, 7, -32, -223, 50)
	writeFramebufferRequest(t, conn)

	encoding, _ := readFramebufferUpdate(t, conn)
	if encoding != -223 {
		t.Fatalf("expected resize, got %d", encoding)
	}
	// The first H264 frame follows the resize. Deltas are coalesced into it
	// because they share geometry and the key flag stays set.
	data, reset := readH264Update(t, conn)
	if !reset {
		t.Fatal("H264 reset flag is not set after resize")
	}
	if len(data) < 5 {
		t.Fatalf("H264 data length = %d", len(data))
	}
	_ = conn.Close()
}

func TestRealVideoAndInputProxy(t *testing.T) {
	fake := startFakeProxy(t)
	keymapPath := filepath.Join(t.TempDir(), "en-us")
	if err := os.WriteFile(keymapPath, []byte("U0061 0x1e\nU0050 0x19\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appAddr := startTestApp(t, testProxyConfig(t, fake.sock, keymapPath))
	conn := dialRFB(t, appAddr)

	expectServerVersion(t, conn)
	writeClientVersion(t, conn, "RFB 003.008\n")
	types := readSecurityTypes(t, conn)
	if len(types) != 1 || types[0] != 0x01 {
		t.Fatalf("security types = %v", types)
	}
	if _, err := conn.Write([]byte{0x01}); err != nil {
		t.Fatal(err)
	}
	if got := readUint32(t, conn); got != 0 {
		t.Fatalf("security result = %d", got)
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	_ = readServerInit(t, conn)

	writeSetEncodings(t, conn, 7, -32, -223, -258, -316, -313, -307, -261)
	// EnableContinuousUpdates: enabled + x/y/width/height.
	if _, err := conn.Write([]byte{150, 1, 0, 0, 0, 0, 0, 32, 0, 24}); err != nil {
		t.Fatal(err)
	}
	writeFramebufferRequest(t, conn)

	sawResize := false
	sawVideo := false
	sawRename := false
	sawLEDs := false
	updateDeadline := time.Now().Add(5 * time.Second)
	for !(sawResize && sawVideo && sawRename && sawLEDs) && time.Now().Before(updateDeadline) {
		encoding, data := readFramebufferUpdate(t, conn)
		switch encoding {
		case -223:
			sawResize = true
		case -307:
			switch got := string(data); got {
			case "pikvm.local | PiKVM":
				sawRename = true
			case "PiKVM":
				// Initial name before the kvmd info event arrives.
			default:
				t.Fatalf("desktop name = %q", got)
			}
		case -261:
			sawLEDs = true
			if len(data) != 1 || data[0] != 0b110 {
				t.Fatalf("LEDs state = %v", data)
			}
		case 7:
			sawVideo = true
			if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
				t.Fatalf("video data is not JPEG: %x", data[:min(8, len(data))])
			}
		default:
			t.Fatalf("unexpected update %d", encoding)
		}
	}
	if !sawResize || !sawVideo || !sawRename || !sawLEDs {
		t.Fatalf("missing updates: resize=%v video=%v rename=%v leds=%v", sawResize, sawVideo, sawRename, sawLEDs)
	}

	// Wait for the fake kvmd websocket to be established.
	select {
	case <-fake.started:
	case <-time.After(5 * time.Second):
		t.Fatal("kvmd websocket was not connected")
	}

	// Plain key: XK_a -> AT1 0x1e -> KEY_A.
	writeKey(t, conn, 0x61, true)
	frame := fake.waitFrame(t, 3*time.Second)
	if frame.Op != 1 || len(frame.Data) != 3 || frame.Data[0]&0x01 == 0 ||
		binary.BigEndian.Uint16(frame.Data[1:]) != 30 {
		t.Fatalf("key frame = %+v", frame)
	}

	// Mouse: move is sent before the button state, like the Python server.
	writePointer(t, conn, 0x1, 100, 100, 0)
	frame = fake.waitFrame(t, 3*time.Second)
	if frame.Op != 3 || len(frame.Data) != 4 {
		t.Fatalf("mouse move frame = %+v", frame)
	}
	frame = fake.waitButton(t, 0x110, 3*time.Second)
	if frame.Data[0]&0x01 == 0 {
		t.Fatalf("left button was not pressed: %+v", frame)
	}
	writePointer(t, conn, 0x08, 100, 100, 0)
	frame = fake.waitOp(t, 5, 3*time.Second)
	if len(frame.Data) != 3 {
		t.Fatalf("wheel frame = %+v", frame)
	}

	// Extended buttons: back is bit 1 of the extra byte.
	writePointer(t, conn, 0x80, 100, 100, 0x2)
	frame = fake.waitButton(t, 0x116, 3*time.Second)
	if frame.Data[0]&0x01 == 0 {
		t.Fatalf("extended button was not pressed: %+v", frame)
	}

	// Clipboard Alt+Alt+P must call /hid/print instead of forwarding P.
	clipboard := []byte{6, 0, 0, 0, 0, 0, 0, 4, 't', 'e', 's', 't'}
	if _, err := conn.Write(clipboard); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		writeKey(t, conn, 0xFFE9, true)
		writeKey(t, conn, 0xFFE9, false)
	}
	writeKey(t, conn, 0x50, true)
	deadline := time.Now().Add(3 * time.Second)
	for fake.printCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := fake.firstPrint(); got != "test" {
		t.Fatalf("printed = %q, want %q", got, "test")
	}

	fake.mu.Lock()
	wsQueries := append([]url.Values(nil), fake.wsQueries...)
	hidParams := append([]url.Values(nil), fake.hidParams...)
	streamerParams := append([]url.Values(nil), fake.streamerParams...)
	fake.mu.Unlock()
	if len(wsQueries) == 0 || wsQueries[0].Get("stream") != "1" {
		t.Fatalf("ws queries = %v", wsQueries)
	}
	if len(hidParams) == 0 || hidParams[0].Get("mouse_output") != "usb" {
		t.Fatalf("hid params = %v", hidParams)
	}
	if len(streamerParams) == 0 || streamerParams[0].Get("quality") != "10" ||
		streamerParams[0].Get("desired_fps") != "30" {
		t.Fatalf("streamer params = %v", streamerParams)
	}

	// Disconnecting the RFB client must close the kvmd websocket.
	_ = conn.Close()
	select {
	case <-fake.wsClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("kvmd websocket was not closed")
	}
	select {
	case <-fake.streamClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("ustreamer HTTP stream was not closed")
	}
}
