package vnc

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/jpeg"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/kvmdclient"
)

type fakeWS struct {
	mu     sync.Mutex
	frames []wsFrame
}

func (f *fakeWS) add(op byte, data []byte) {
	f.mu.Lock()
	f.frames = append(f.frames, wsFrame{Op: op, Data: append([]byte(nil), data...)})
	f.mu.Unlock()
}

func (f *fakeWS) SendKeyEvent(key int, state bool) error {
	mask := byte(0x80)
	if state {
		mask |= 1
	}
	f.add(1, []byte{mask, byte(key >> 8), byte(key)})
	return nil
}
func (f *fakeWS) SendMouseButtonEvent(button int, state bool) error {
	mask := byte(0x80)
	if state {
		mask |= 1
	}
	f.add(2, []byte{mask, byte(button >> 8), byte(button)})
	return nil
}
func (f *fakeWS) SendMouseMoveEvent(x, y int) error {
	f.add(3, []byte{byte(x >> 8), byte(x), byte(y >> 8), byte(y)})
	return nil
}
func (f *fakeWS) SendMouseWheelEvent(dx, dy int) error {
	f.add(5, []byte{0, byte(int8(dx)), byte(int8(dy))})
	return nil
}
func (f *fakeWS) Close() error { return nil }

func (f *fakeWS) snapshot() []wsFrame {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]wsFrame(nil), f.frames...)
}

func (f *fakeWS) len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.frames)
}

func newTestVNCClient(t *testing.T, keymapPath string) (*vncClient, *fakeWS) {
	t.Helper()
	serverConn, peer := net.Pipe()
	t.Cleanup(func() {
		_ = serverConn.Close()
		_ = peer.Close()
	})
	server := rfb.NewServer(serverConn, rfb.Options{Width: 800, Height: 600})
	app := &App{
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		config: Config{
			KeymapPath:  keymapPath,
			ScrollRate:  4,
			DesiredFPS:  30,
			MouseOutput: "usb",
		},
		shared: newSharedParams(),
	}
	client := newVNCClient(context.Background(), app, app.logger, server)
	ws := &fakeWS{}
	client.setWS(ws)
	t.Cleanup(client.Close)
	return client, ws
}

func writeEmptyKeymap(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "en-us")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestKeyEventAndFakeShift(t *testing.T) {
	client, ws := newTestVNCClient(t, writeEmptyKeymap(t))
	// XK_A requires Shift in the built-in mapping. With no modifiers held the
	// server must synthesize a Shift press/release (JUMP compatibility).
	client.handleKeyEvent(0x41, true)
	frames := ws.snapshot()
	if len(frames) != 3 {
		t.Fatalf("frames = %+v", frames)
	}
	want := []int{keyboard.KeyLeftShift, keyboard.EvdevNames["KEY_A"], keyboard.KeyLeftShift}
	wantState := []bool{true, true, false}
	for i, frame := range frames {
		if frame.Op != 1 {
			t.Fatalf("frame %d op = %d", i, frame.Op)
		}
		if got := int(binary.BigEndian.Uint16(frame.Data[1:])); got != want[i] {
			t.Fatalf("frame %d key = %d, want %d", i, got, want[i])
		}
		if got := frame.Data[0]&1 != 0; got != wantState[i] {
			t.Fatalf("frame %d state = %v, want %v", i, got, wantState[i])
		}
	}
}

func TestKeyEventWithModifiers(t *testing.T) {
	client, ws := newTestVNCClient(t, writeEmptyKeymap(t))
	client.handleKeyEvent(keyboard.X11ShiftLeft, true)
	client.handleKeyEvent(0x41, true)
	frames := ws.snapshot()
	if len(frames) != 2 {
		t.Fatalf("frames = %+v", frames)
	}
	if got := int(binary.BigEndian.Uint16(frames[0].Data[1:])); got != keyboard.KeyLeftShift {
		t.Fatalf("modifier key = %d", got)
	}
	if got := int(binary.BigEndian.Uint16(frames[1].Data[1:])); got != keyboard.EvdevNames["KEY_A"] {
		t.Fatalf("key = %d", got)
	}
}

func TestQEMUEvent(t *testing.T) {
	client, ws := newTestVNCClient(t, writeEmptyKeymap(t))
	if err := client.OnQEMUEvent(0, true, 0x1e); err != nil {
		t.Fatalf("OnQEMUEvent: %v", err)
	}
	frames := ws.snapshot()
	if len(frames) != 1 || frames[0].Op != 1 ||
		int(binary.BigEndian.Uint16(frames[0].Data[1:])) != keyboard.EvdevNames["KEY_A"] {
		t.Fatalf("frames = %+v", frames)
	}
	if err := client.OnQEMUEvent(1, true, 0x1e); err == nil {
		t.Fatal("invalid QEMU subtype accepted")
	}
}

func TestPointerSuppressesUnchangedEvents(t *testing.T) {
	client, ws := newTestVNCClient(t, writeEmptyKeymap(t))
	if err := client.OnPointerEvent(0x1, 0, 100, 100); err != nil {
		t.Fatal(err)
	}
	first := ws.len()
	if first == 0 {
		t.Fatal("no events sent")
	}
	if err := client.OnPointerEvent(0x1, 0, 100, 100); err != nil {
		t.Fatal(err)
	}
	if got := ws.len(); got != first {
		t.Fatalf("duplicate pointer event sent %d frames", got-first)
	}

	if err := client.OnPointerEvent(0x80, 0x2, 100, 100); err != nil {
		t.Fatal(err)
	}
	frames := ws.snapshot()[first:]
	foundBack := false
	for _, frame := range frames {
		if frame.Op == 2 && binary.BigEndian.Uint16(frame.Data[1:]) == 0x116 && frame.Data[0]&1 != 0 {
			foundBack = true
		}
	}
	if !foundBack {
		t.Fatalf("extended Back button not sent: %+v", frames)
	}
}

func TestPointerWheelRate(t *testing.T) {
	client, ws := newTestVNCClient(t, writeEmptyKeymap(t))
	if err := client.OnPointerEvent(0x40, 0, 1, 1); err != nil {
		t.Fatal(err)
	}
	for _, frame := range ws.snapshot() {
		if frame.Op == 5 {
			if frame.Data[1] != 0xFC || frame.Data[2] != 0x00 { // -4, 0
				t.Fatalf("wheel = %v", frame.Data)
			}
			return
		}
	}
	t.Fatal("wheel event not sent")
}

func TestMagicClipboardPrint(t *testing.T) {
	var printed int
	magic := newMagicHandler(func(int, bool) {}, func() { printed++ })
	for range 2 {
		magic.handleKey(keyboard.KeyLeftAlt, true)
		magic.handleKey(keyboard.KeyLeftAlt, false)
	}
	magic.handleKey(keyboard.EvdevNames["KEY_P"], true)
	if printed != 1 {
		t.Fatalf("printed = %d", printed)
	}
}

func TestMagicResetsOnNonAltKey(t *testing.T) {
	var printed int
	magic := newMagicHandler(func(int, bool) {}, func() { printed++ })
	magic.handleKey(keyboard.KeyLeftAlt, true)
	magic.handleKey(keyboard.KeyLeftAlt, false)
	// Any non-Alt keydown cancels the sequence, like Python's MagicHandler.
	magic.handleKey(keyboard.EvdevNames["KEY_X"], true)
	magic.handleKey(keyboard.EvdevNames["KEY_X"], false)
	magic.handleKey(keyboard.KeyLeftAlt, true)
	magic.handleKey(keyboard.KeyLeftAlt, false)
	magic.handleKey(keyboard.EvdevNames["KEY_P"], true)
	if printed != 0 {
		t.Fatalf("printed = %d, want 0", printed)
	}
}

func TestMagicSurvivesFakeShift(t *testing.T) {
	client, _ := newTestVNCClient(t, writeEmptyKeymap(t))
	printed := 0
	client.magic = newMagicHandler(client.sendKeyEvent, func() { printed++ })
	for range 2 {
		client.handleKeyEvent(0xffe9, true)
		client.handleKeyEvent(0xffe9, false)
	}
	// Uppercase P needs a synthetic Shift. That synthetic event must not
	// consume the two Alt taps.
	client.handleKeyEvent(0x50, true)
	if printed != 1 {
		t.Fatalf("printed = %d, want 1", printed)
	}
}

func TestMagicTimesOut(t *testing.T) {
	var printed int
	magic := newMagicHandler(func(int, bool) {}, func() { printed++ })
	for range 2 {
		magic.handleKey(keyboard.KeyLeftAlt, true)
		magic.handleKey(keyboard.KeyLeftAlt, false)
	}
	magic.ts = time.Now().Add(-3 * time.Second)
	magic.handleKey(keyboard.EvdevNames["KEY_P"], true)
	if printed != 0 {
		t.Fatalf("printed = %d after timeout", printed)
	}
}

func TestPrintClipboard(t *testing.T) {
	fake := startFakeProxy(t)
	app := &App{
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		config: Config{KeymapPath: "/usr/share/kvmd/keymaps/en-us"},
		kvmd:   kvmdclient.NewClient(kvmdclient.Options{UnixPath: fake.sock}),
		shared: newSharedParams(),
	}
	serverConn, peer := net.Pipe()
	t.Cleanup(func() {
		_ = serverConn.Close()
		_ = peer.Close()
	})
	server := rfb.NewServer(serverConn, rfb.Options{})
	client := newVNCClient(context.Background(), app, app.logger, server)
	t.Cleanup(client.Close)
	client.clipboard = "hello"
	client.printClipboard()
	if got := fake.firstPrint(); got != "hello" {
		t.Fatalf("printed = %q", got)
	}
}

func TestConcurrentSendKeyEvents(t *testing.T) {
	client, ws := newTestVNCClient(t, writeEmptyKeymap(t))
	const count = 200
	var wg sync.WaitGroup
	for i := range count {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			client.sendKeyEvent(30+i%5, i%2 == 0)
		}(i)
	}
	wg.Wait()
	if got := ws.len(); got != count {
		t.Fatalf("frames = %d, want %d", got, count)
	}
}

func TestFrameQueueEvictsOldest(t *testing.T) {
	queue := newFrameQueue()
	for i := range maxQueuedFrames + 2 {
		queue.push(&streamFrame{Data: []byte{byte(i)}, Width: 1, Height: 1})
	}
	frames := queue.popAll()
	if len(frames) != maxQueuedFrames {
		t.Fatalf("queue length = %d", len(frames))
	}
	if frames[0].Data[0] != 2 {
		t.Fatalf("oldest frame = %d, want 2", frames[0].Data[0])
	}
}

func TestCoalesceH264(t *testing.T) {
	frames := []*streamFrame{
		{Format: 875967048, Key: true, Width: 800, Height: 600, Data: []byte{1}},
		{Format: 875967048, Width: 800, Height: 600, Data: []byte{2}},
		{Format: 875967048, Width: 800, Height: 600, Data: []byte{3}},
	}
	last := coalesceFrames(frames)
	if last == nil || !last.Key || !bytes.Equal(last.Data, []byte{1, 2, 3}) {
		t.Fatalf("coalesced = %+v", last)
	}

	keyAfterDelta := []*streamFrame{
		{Format: 875967048, Width: 800, Height: 600, Data: []byte{1}},
		{Format: 875967048, Key: true, Width: 800, Height: 600, Data: []byte{2}},
	}
	last = coalesceFrames(keyAfterDelta)
	if !last.Key || !bytes.Equal(last.Data, []byte{2}) {
		t.Fatalf("key frame replaced delta: %+v", last)
	}
	gap := []*streamFrame{
		{Format: 875967048, Key: true, Width: 800, Height: 600, Data: []byte{1}},
		{Format: 875967048, Width: 800, Height: 600, GOP: 2, endGOP: 2, Data: []byte{3}},
	}
	last = coalesceFrames(gap)
	if last.Key || !bytes.Equal(last.Data, []byte{3}) {
		t.Fatalf("coalesced H.264 frames across a gap: %+v", last)
	}
}

func TestMakeTextJPEG(t *testing.T) {
	data, err := makeTextJPEG(320, 240, 70, "Waiting for stream ...\nsecond line")
	if err != nil {
		t.Fatalf("makeTextJPEG: %v", err)
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("jpeg.DecodeConfig: %v", err)
	}
	if config.Width != 320 || config.Height != 240 {
		t.Fatalf("size = %dx%d", config.Width, config.Height)
	}
	if _, err := makeTextJPEG(0, 10, 70, "x"); err == nil {
		t.Fatal("zero width accepted")
	}
}

func TestSendFrameJPEGResetsH264(t *testing.T) {
	serverConn, peer := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = serverConn.Close()
		_ = peer.Close()
	})

	server := rfb.NewServer(serverConn, rfb.Options{
		Width: 800, Height: 600,
		Security: rfb.SecurityOptions{NoneAllowed: true},
	})
	go func() { _ = server.Serve(ctx) }()

	readExact := func(n int) []byte {
		t.Helper()
		buf := make([]byte, n)
		if _, err := io.ReadFull(peer, buf); err != nil {
			t.Fatalf("read: %v", err)
		}
		return buf
	}
	writeAll := func(data []byte) {
		t.Helper()
		if _, err := peer.Write(data); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	// Minimal RFB 3.8 client: negotiate None auth, then advertise JPEG.
	if got := string(readExact(12)); got != "RFB 003.008\n" {
		t.Fatalf("server version = %q", got)
	}
	writeAll([]byte("RFB 003.008\n"))
	if types := readExact(2); types[0] != 1 || types[1] != 1 {
		t.Fatalf("security types = %v", types)
	}
	writeAll([]byte{1}) // SecurityNone
	readExact(4)        // SecurityResult
	writeAll([]byte{1}) // shared flag
	init := readExact(24)
	readExact(int(binary.BigEndian.Uint32(init[20:24])))

	encodings := []byte{2, 0, 0, 2}
	payload := make([]byte, 8)
	quality := int32(-23)
	binary.BigEndian.PutUint32(payload[0:], 21) // JPEG
	binary.BigEndian.PutUint32(payload[4:], uint32(quality))
	writeAll(append(encodings, payload...))

	deadline := time.Now().Add(2 * time.Second)
	for !server.Encodings().HasJPEG {
		if time.Now().After(deadline) {
			t.Fatal("server did not apply SetEncodings")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The server now writes framebuffer updates; drain them.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := peer.Read(buf); err != nil {
				return
			}
		}
	}()

	app := &App{
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		config: Config{KeymapPath: "/nonexistent", ScrollRate: 4},
		shared: newSharedParams(),
	}
	client := newVNCClient(context.Background(), app, app.logger, server)
	t.Cleanup(client.Close)
	client.encMu.Lock()
	client.encodings = rfb.ClientEncodings{HasJPEG: true, JPEGQuality: 100}
	client.encMu.Unlock()

	frame := &streamFrame{
		Format: 1195724874, // ustreamer.FormatJPEG
		Width:  800,
		Height: 600,
		Data:   []byte{0xFF, 0xD8, 0xFF, 0xD9},
	}
	if err := client.sendFrame(frame); err != nil {
		t.Fatalf("sendFrame(JPEG): %v", err)
	}
	if !client.resetH264 {
		t.Fatal("JPEG frame must mark the H264 decoder for reset, like Python")
	}
}
