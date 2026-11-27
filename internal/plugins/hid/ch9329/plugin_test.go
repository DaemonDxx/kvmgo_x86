package ch9329

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"go.bug.st/serial"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/keyboard"
)

type mockPort struct {
	mu      sync.Mutex
	readBuf []byte
	closed  bool
	written chan []byte
}

func newMockPort() *mockPort {
	return &mockPort{written: make(chan []byte, 1024)}
}

func (m *mockPort) Read(p []byte) (int, error) {
	for {
		m.mu.Lock()
		if len(m.readBuf) > 0 {
			n := copy(p, m.readBuf)
			m.readBuf = m.readBuf[n:]
			m.mu.Unlock()
			return n, nil
		}
		closed := m.closed
		m.mu.Unlock()
		if closed {
			return 0, io.EOF
		}
		time.Sleep(time.Millisecond)
	}
}

func (m *mockPort) Write(p []byte) (int, error) {
	frame := append([]byte(nil), p...)
	select {
	case m.written <- frame:
	default:
	}
	m.mu.Lock()
	// Every request is answered with a successful GET_INFO response carrying
	// LED byte 0x05 (NumLock + ScrollLock).
	m.readBuf = append(m.readBuf, 0x57, 0xAB, 0x00, 0x81, 0x03, 0x00, 0x00, 0x05, 0x8B)
	m.mu.Unlock()
	return len(p), nil
}

func (m *mockPort) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}

func (m *mockPort) SetReadTimeout(time.Duration) error { return nil }

func makeTestConfig(t *testing.T) *config.Section {
	t.Helper()
	scheme := config.Scheme{
		"kvmd": config.Scheme{
			"hid": PluginOptions(),
		},
	}
	cfg, err := config.Make(map[string]any{}, map[string]any{}, scheme)
	if err != nil {
		t.Fatalf("config.Make() error: %v", err)
	}
	return cfg.Section("kvmd").Section("hid")
}

func TestPluginQueuesKeyboardAndReset(t *testing.T) {
	port := newMockPort()
	plugin := New(makeTestConfig(t))
	plugin.chip.OpenFn = func(string, *serial.Mode) (Port, error) { return port, nil }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := plugin.Start(ctx); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	defer plugin.Cleanup()

	plugin.SendKeyEvent(keyboard.WEB_TO_EVDEV["KeyA"], true, false)

	keyCommand := []byte{0x00, 0x02, 0x08, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00}
	keyFrame := MakeFrame(keyCommand)
	waitFrame(t, port.written, keyFrame)

	state := plugin.GetState()
	if online, _ := state["online"].(bool); !online {
		t.Fatalf("online = %#v, want true", state["online"])
	}
	kb := state["keyboard"].(map[string]any)
	leds := kb["leds"].(map[string]bool)
	if !leds["num"] || leds["caps"] || !leds["scroll"] {
		t.Fatalf("unexpected leds: %#v", leds)
	}

	plugin.Reset()
	waitFrame(t, port.written, MakeFrame([]byte(CmdReset)))
}

func TestPluginSendsKeyReleaseAfterLargeBacklog(t *testing.T) {
	port := newMockPort()
	port.written = make(chan []byte, 2048)
	plugin := New(makeTestConfig(t))
	plugin.chip.OpenFn = func(string, *serial.Mode) (Port, error) { return port, nil }

	// Keep the UART consumer paused while building the backlog. With the old
	// limit of 1024 commands, the key press fit but the release was dropped.
	for i := 0; i < 1023; i++ {
		plugin.SendMouseMoveEvent(0, 0)
	}
	key := keyboard.WEB_TO_EVDEV["KeyA"]
	plugin.SendKeyEvent(key, true, false)
	plugin.SendKeyEvent(key, false, false)

	if err := plugin.Start(t.Context()); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	t.Cleanup(func() { _ = plugin.Cleanup() })

	waitFrame(t, port.written, MakeFrame([]byte{0, 2, 8, 0, 0, 4, 0, 0, 0, 0, 0}))
	waitFrame(t, port.written, MakeFrame([]byte{0, 2, 8, 0, 0, 0, 0, 0, 0, 0, 0}))
}

func waitFrame(t *testing.T, frames <-chan []byte, want []byte) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case frame := <-frames:
			if bytes.Equal(frame, want) {
				return
			}
		case <-timeout:
			t.Fatalf("frame % X was not sent", want)
		}
	}
}
