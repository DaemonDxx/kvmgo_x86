package kvmd

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/config"
)

func TestAppInfoAPIAndWebSocket(t *testing.T) {
	dir := t.TempDir()
	keymapsDir := filepath.Join(dir, "keymaps")
	if err := writeFile(keymapsDir, "en-us", ""); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(dir, "meta.yaml")
	if err := os.WriteFile(metaPath, []byte("server:\n  host: \"@auto\"\ntips:\n  left: hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	extrasDir := filepath.Join(dir, "extras")
	if err := os.MkdirAll(extrasDir, 0o755); err != nil {
		t.Fatal(err)
	}
	platformPath := filepath.Join(dir, "platform")
	if err := os.WriteFile(platformPath, []byte("PIKVM_MODEL=PiKVM V4\nPIKVM_VIDEO=HDMI\nPIKVM_BOARD=RPi4\n"), 0o600); err != nil {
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
			"info": map[string]any{
				"meta":   metaPath,
				"extras": extrasDir,
				"hw": map[string]any{
					"platform": platformPath,
				},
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
	cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := NewWithHid(cfg, logger, newFakeHID())
	if err != nil {
		t.Fatalf("NewWithHid() error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- app.Run(ctx) }()
	waitSocket(t, sock)

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
	}}

	legacy := getInfo(t, client, "http://unix/info")
	if _, ok := legacy["health"]; ok {
		t.Fatalf("legacy /info must not contain top-level health: %#v", legacy)
	}
	for _, key := range []string{"hw", "system", "auth", "meta", "extras", "uptime", "node", "fan"} {
		if _, ok := legacy[key]; !ok {
			t.Fatalf("legacy /info has no %q: %#v", key, legacy)
		}
	}
	hw := legacy["hw"].(map[string]any)
	if _, ok := hw["health"]; !ok {
		t.Fatalf("legacy hw has no health: %#v", hw)
	}
	if hw["platform"] == nil {
		t.Fatalf("legacy hw has no platform: %#v", hw)
	}
	system := legacy["system"].(map[string]any)
	if _, ok := system["platform"]; ok {
		t.Fatalf("legacy system must not contain platform: %#v", system)
	}
	if meta := legacy["meta"].(map[string]any); meta["tips"].(map[string]any)["left"] != "hello" {
		t.Fatalf("unexpected meta: %#v", meta)
	}

	full := getInfo(t, client, "http://unix/info?legacy=0")
	if _, ok := full["hw"]; ok {
		t.Fatalf("non-legacy /info must not contain hw: %#v", full)
	}
	if _, ok := full["health"]; !ok {
		t.Fatalf("non-legacy /info has no health: %#v", full)
	}
	if _, ok := full["system"].(map[string]any)["platform"]; !ok {
		t.Fatalf("non-legacy system has no platform: %#v", full["system"])
	}

	filtered := getInfo(t, client, "http://unix/info?fields=node,uptime")
	if len(filtered) != 2 {
		t.Fatalf("filtered /info = %#v", filtered)
	}
	if _, ok := filtered["node"]; !ok {
		t.Fatalf("filtered /info has no node: %#v", filtered)
	}
	if _, ok := filtered["uptime"]; !ok {
		t.Fatalf("filtered /info has no uptime: %#v", filtered)
	}

	hwOnly := getInfo(t, client, "http://unix/info?fields=hw")
	if len(hwOnly) != 1 {
		t.Fatalf("hw-only /info = %#v", hwOnly)
	}
	if _, ok := hwOnly["hw"]; !ok {
		t.Fatalf("hw-only /info has no hw: %#v", hwOnly)
	}

	for _, target := range []string{
		"http://unix/info?fields=unknown",
		"http://unix/info?legacy=0&fields=hw",
		"http://unix/info?legacy=maybe",
	} {
		resp, err := client.Get(target)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("GET %s = %d, want 400", target, resp.StatusCode)
		}
	}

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
	infoEvent := readFullInfoEvent(t, conn)
	if _, ok := infoEvent["hw"]; ok {
		t.Fatalf("ws info must not contain hw: %#v", infoEvent)
	}
	for _, key := range []string{"system", "auth", "meta", "extras", "health", "uptime", "node", "fan"} {
		if _, ok := infoEvent[key]; !ok {
			t.Fatalf("ws info has no %q: %#v", key, infoEvent)
		}
	}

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

func getInfo(t *testing.T, client *http.Client, target string) map[string]any {
	t.Helper()
	resp, err := client.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", target, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", target, resp.StatusCode, body)
	}
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("unmarshal %s: %v (%s)", target, err, body)
	}
	if !envelope.OK {
		t.Fatalf("GET %s returned not ok: %s", target, body)
	}
	return envelope.Result
}

func readFullInfoEvent(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	_ = conn.SetReadDeadline(deadline)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws info event: %v", err)
		}
		var event struct {
			EventType string         `json:"event_type"`
			Event     map[string]any `json:"event"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatalf("unmarshal ws event: %v", err)
		}
		if event.EventType != "info" {
			continue
		}
		if _, ok := event.Event["system"]; ok {
			return event.Event
		}
	}
}
