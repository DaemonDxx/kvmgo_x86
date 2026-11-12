package kvmd

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
)

type fakeHID struct {
	*hid.Base

	mu          sync.Mutex
	keys        []hid.KeyEvent
	buttons     [][2]int
	moves       [][2]int
	relatives   [][2]int
	wheels      [][2]int
	mouseOutput string
}

func newFakeHID() *fakeHID {
	fake := &fakeHID{}
	fake.Base = hid.NewBase(nil)
	fake.Base.SetDriver(fake)
	fake.Base.SetSnapshot(fake.GetState)
	return fake
}

func (f *fakeHID) Start(context.Context) error { return nil }
func (f *fakeHID) Cleanup() error              { return nil }
func (f *fakeHID) Reset() error                { return nil }
func (f *fakeHID) SetConnected(bool)           {}
func (f *fakeHID) SetParams(_, mouseOutput *string, _ *bool) error {
	if mouseOutput != nil {
		f.mu.Lock()
		f.mouseOutput = *mouseOutput
		f.mu.Unlock()
	}
	return nil
}

func (f *fakeHID) GetState() map[string]any {
	return map[string]any{
		"enabled":   true,
		"online":    true,
		"busy":      false,
		"connected": nil,
		"keyboard": map[string]any{
			"online":  true,
			"leds":    map[string]bool{"num": false, "caps": false, "scroll": false},
			"outputs": map[string]any{"available": []any{}, "active": ""},
		},
		"mouse": map[string]any{
			"online":   true,
			"absolute": true,
			"outputs":  map[string]any{"available": []any{"usb", "usb_rel"}, "active": "usb"},
		},
		"jiggler": map[string]any{"enabled": true, "active": false, "interval": 60},
	}
}

func (f *fakeHID) SendKeyEventRaw(key int, state bool) {
	f.mu.Lock()
	f.keys = append(f.keys, hid.KeyEvent{Key: key, State: state})
	f.mu.Unlock()
}

func (f *fakeHID) SendMouseButtonEventRaw(button int, state bool) {
	code := 0
	if state {
		code = 1
	}
	f.mu.Lock()
	f.buttons = append(f.buttons, [2]int{button, code})
	f.mu.Unlock()
}

func (f *fakeHID) SendMouseMoveEventRaw(toX, toY int) {
	f.mu.Lock()
	f.moves = append(f.moves, [2]int{toX, toY})
	f.mu.Unlock()
}

func (f *fakeHID) SendMouseRelativeEventRaw(deltaX, deltaY int) {
	f.mu.Lock()
	f.relatives = append(f.relatives, [2]int{deltaX, deltaY})
	f.mu.Unlock()
}

func (f *fakeHID) SendMouseWheelEventRaw(deltaX, deltaY int) {
	f.mu.Lock()
	f.wheels = append(f.wheels, [2]int{deltaX, deltaY})
	f.mu.Unlock()
}

func (f *fakeHID) ClearEventsRaw() {}

func (f *fakeHID) keyEvents() []hid.KeyEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hid.KeyEvent(nil), f.keys...)
}

func (f *fakeHID) counts() (int, int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.keys), len(f.buttons), len(f.moves), len(f.relatives) + len(f.wheels)
}

func TestAppHIDAPIAndWebSocket(t *testing.T) {
	dir := t.TempDir()
	keymapsDir := filepath.Join(dir, "keymaps")
	if err := os.Mkdir(keymapsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keymapsDir, "en-us"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "kvmd.sock")

	main := map[string]any{
		"kvmd": map[string]any{
			"auth": map[string]any{"enabled": false},
			"hid": map[string]any{
				"type":   "ch9329",
				"keymap": filepath.Join(keymapsDir, "en-us"),
			},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
			"server": map[string]any{
				"unix":      sock,
				"unix_rm":   true,
				"unix_mode": 0o600,
				"heartbeat": 15.0,
			},
		},
	}
	scheme := config.MakeScheme()
	cfg, err := config.Make(main, map[string]any{}, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	fake := newFakeHID()
	app, err := NewWithHid(cfg, logger, fake)
	if err != nil {
		t.Fatalf("NewWithHid() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- app.Run(ctx) }()
	waitSocket(t, sock)

	// HTTP GET /hid uses the {"ok":true,"result":...} envelope.
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
	}}
	resp, err := client.Get("http://unix/hid")
	if err != nil {
		t.Fatalf("GET /hid: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("unmarshal /hid: %v (%s)", err, body)
	}
	if !envelope.OK || envelope.Result["enabled"] != true {
		t.Fatalf("unexpected /hid response: %s", body)
	}

	resp, err = client.Get("http://unix/hid/keymaps")
	if err != nil {
		t.Fatalf("GET /hid/keymaps: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var keymaps struct {
		OK     bool `json:"ok"`
		Result struct {
			Keymaps struct {
				Default   string   `json:"default"`
				Available []string `json:"available"`
			} `json:"keymaps"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &keymaps); err != nil {
		t.Fatalf("unmarshal keymaps: %v (%s)", err, body)
	}
	if !keymaps.OK || keymaps.Result.Keymaps.Default != "en-us" || len(keymaps.Result.Keymaps.Available) != 1 {
		t.Fatalf("unexpected keymaps response: %s", body)
	}

	// WebSocket: open, send text and binary input, verify HID got the events.
	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 3 * time.Second,
	}
	conn, _, err := dialer.Dial("ws://unix/ws", nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close()

	readEventOfType(t, conn, "loop")
	readEventOfType(t, conn, "hid")
	readEventOfType(t, conn, "hid_keymaps")

	if err := conn.WriteMessage(websocket.TextMessage, []byte(
		`{"event_type":"key","event":{"key":"KeyA","state":true}}`,
	)); err != nil {
		t.Fatalf("write text key: %v", err)
	}
	waitKeys(t, fake, 1)

	payload := []byte{0x80 | 0x01, 0, 0}
	binary.BigEndian.PutUint16(payload[1:], 30) // KEY_A
	frame := append([]byte{1}, payload...)
	if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		t.Fatalf("write bin key: %v", err)
	}
	waitKeys(t, fake, 2)

	// op=2: mouse button (binary evdev code 0x110 = BTN_LEFT).
	writeBin(t, conn, 2, []byte{0x80 | 0x01, 0x01, 0x10})
	// op=3: absolute move (>hh).
	move := make([]byte, 4)
	binary.BigEndian.PutUint16(move[0:], uint16(1000))
	binary.BigEndian.PutUint16(move[2:], uint16(2000))
	writeBin(t, conn, 3, move)
	// op=4: relative move, squash=0 + dx=6, dy=-6.
	writeBin(t, conn, 4, []byte{0x00, 0x06, 0xFA})
	// op=5: wheel, squash=1 + dx=0, dy=1.
	writeBin(t, conn, 5, []byte{0x01, 0x00, 0x01})

	// Text mouse events.
	writeText(t, conn, `{"event_type":"mouse_button","event":{"button":"left","state":true}}`)
	writeText(t, conn, `{"event_type":"mouse_move","event":{"to":{"x":10,"y":20}}}`)
	writeText(t, conn, `{"event_type":"mouse_relative","event":{"delta":[{"x":1,"y":2},{"x":3,"y":4}],"squash":true}}`)
	writeText(t, conn, `{"event_type":"mouse_wheel","event":{"delta":{"x":0,"y":-1}}}`)

	waitCounts(t, fake, 2, 2, 2, 4)

	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("Run() error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
}

func waitKeys(t *testing.T, fake *fakeHID, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(fake.keyEvents()) >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected %d key events, got %#v", want, fake.keyEvents())
}

func waitCounts(t *testing.T, fake *fakeHID, keys, buttons, moves, deltas int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		gotKeys, gotButtons, gotMoves, gotDeltas := fake.counts()
		if gotKeys >= keys && gotButtons >= buttons && gotMoves >= moves && gotDeltas >= deltas {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	k, b, m, d := fake.counts()
	t.Fatalf("unexpected event counts: keys=%d buttons=%d moves=%d deltas=%d", k, b, m, d)
}

func writeBin(t *testing.T, conn *websocket.Conn, op byte, payload []byte) {
	t.Helper()
	frame := append([]byte{op}, payload...)
	if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		t.Fatalf("write bin op=%d: %v", op, err)
	}
}

func writeText(t *testing.T, conn *websocket.Conn, message string) {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
		t.Fatalf("write text %s: %v", message, err)
	}
}

func readEventOfType(t *testing.T, conn *websocket.Conn, eventType string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	_ = conn.SetReadDeadline(deadline)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws event %q: %v", eventType, err)
		}
		var event struct {
			EventType string `json:"event_type"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatalf("unmarshal ws event: %v", err)
		}
		if event.EventType == eventType {
			return
		}
	}
}

func waitSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("socket %q did not appear", path)
}
