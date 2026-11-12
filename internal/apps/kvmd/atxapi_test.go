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
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/atx"
)

type fakeATX struct {
	mu      sync.Mutex
	err     error
	power   []string
	clicks  []string
	notify  chan struct{}
	enabled bool
}

func newFakeATX() *fakeATX {
	return &fakeATX{notify: make(chan struct{}, 1), enabled: true}
}

func (f *fakeATX) Start(context.Context) error { return nil }
func (f *fakeATX) Cleanup() error              { return nil }

func (f *fakeATX) GetState() map[string]any {
	return map[string]any{
		"enabled": true,
		"busy":    false,
		"acts":    map[string]any{"power": false, "reset": false},
		"leds":    map[string]any{"power": true, "hdd": false},
	}
}

func (f *fakeATX) TriggerState() {
	select {
	case f.notify <- struct{}{}:
	default:
	}
}

func (f *fakeATX) PollState(ctx context.Context) <-chan map[string]any {
	out := make(chan map[string]any, 1)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-f.notify:
				select {
				case out <- f.GetState():
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

func (f *fakeATX) setError(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *fakeATX) record(kind, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if kind == "power" {
		f.power = append(f.power, value)
	} else {
		f.clicks = append(f.clicks, value)
	}
	return f.err
}

func (f *fakeATX) PowerOn(wait bool) error  { return f.record("power", waitString("on", wait)) }
func (f *fakeATX) PowerOff(wait bool) error { return f.record("power", waitString("off", wait)) }
func (f *fakeATX) PowerOffHard(wait bool) error {
	return f.record("power", waitString("off_hard", wait))
}
func (f *fakeATX) PowerResetHard(wait bool) error {
	return f.record("power", waitString("reset_hard", wait))
}
func (f *fakeATX) ClickPower(wait bool) error { return f.record("click", waitString("power", wait)) }
func (f *fakeATX) ClickPowerLong(wait bool) error {
	return f.record("click", waitString("power_long", wait))
}
func (f *fakeATX) ClickReset(wait bool) error { return f.record("click", waitString("reset", wait)) }

func waitString(action string, wait bool) string {
	if wait {
		return action + ":wait"
	}
	return action
}

func TestAppATXAPI(t *testing.T) {
	dir := t.TempDir()
	keymapsDir := filepath.Join(dir, "keymaps")
	if err := os.MkdirAll(keymapsDir, 0o755); err != nil {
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
	cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	fake := newFakeATX()
	app, err := NewWithAtx(cfg, logger, newFakeHID(), nil, fake)
	if err != nil {
		t.Fatalf("NewWithAtx() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-errc:
			if err != nil {
				t.Errorf("Run() error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
	})
	waitSocket(t, sock)

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
	}}

	status, body := atxRequest(t, client, "GET", "http://unix/atx")
	if status != http.StatusOK {
		t.Fatalf("GET /atx status = %d, body = %s", status, body)
	}
	result := atxResult(t, body)
	if result["enabled"] != true {
		t.Fatalf("GET /atx result = %#v", result)
	}

	for _, item := range []struct {
		path string
		want int
	}{
		{"/atx/power?action=on", http.StatusOK},
		{"/atx/power?action=off&wait=yes", http.StatusOK},
		{"/atx/power?action=off_hard&wait=0", http.StatusOK},
		{"/atx/power?action=reset_hard", http.StatusOK},
		{"/atx/click?button=power", http.StatusOK},
		{"/atx/click?button=power_long&wait=1", http.StatusOK},
		{"/atx/click?button=reset", http.StatusOK},
	} {
		status, body = atxRequest(t, client, "POST", "http://unix"+item.path)
		if status != item.want {
			t.Fatalf("POST %s status = %d, body = %s", item.path, status, body)
		}
	}

	fake.mu.Lock()
	power := append([]string(nil), fake.power...)
	clicks := append([]string(nil), fake.clicks...)
	fake.mu.Unlock()
	wantPower := []string{"on", "off:wait", "off_hard", "reset_hard"}
	if len(power) != len(wantPower) {
		t.Fatalf("power calls = %v, want %v", power, wantPower)
	}
	for i := range wantPower {
		if power[i] != wantPower[i] {
			t.Fatalf("power calls = %v, want %v", power, wantPower)
		}
	}
	wantClicks := []string{"power", "power_long:wait", "reset"}
	if len(clicks) != len(wantClicks) {
		t.Fatalf("click calls = %v, want %v", clicks, wantClicks)
	}
	for i := range wantClicks {
		if clicks[i] != wantClicks[i] {
			t.Fatalf("click calls = %v, want %v", clicks, wantClicks)
		}
	}

	for _, path := range []string{
		"/atx/power?action=nope",
		"/atx/power?action=on&wait=maybe",
		"/atx/click?button=nope",
		"/atx/click?button=power&wait=maybe",
	} {
		status, body = atxRequest(t, client, "POST", "http://unix"+path)
		if status != http.StatusBadRequest {
			t.Fatalf("POST %s status = %d, body = %s", path, status, body)
		}
		errorBody := atxError(t, body)
		if errorBody["error"] != "ValidatorError" {
			t.Fatalf("POST %s error = %#v", path, errorBody)
		}
	}

	fake.setError(&atx.AtxIsBusyError{})
	status, body = atxRequest(t, client, "POST", "http://unix/atx/power?action=on")
	if status != http.StatusConflict {
		t.Fatalf("busy status = %d, body = %s", status, body)
	}
	errorBody := atxError(t, body)
	if errorBody["error"] != "AtxIsBusyError" || errorBody["error_msg"] != "Performing another ATX operation, please try again later" {
		t.Fatalf("busy error = %#v", errorBody)
	}

	fake.setError(&atx.AtxDisabledError{})
	status, body = atxRequest(t, client, "POST", "http://unix/atx/click?button=power")
	if status != http.StatusBadRequest {
		t.Fatalf("disabled status = %d, body = %s", status, body)
	}
	errorBody = atxError(t, body)
	if errorBody["error"] != "AtxDisabledError" || errorBody["error_msg"] != "ATX is disabled" {
		t.Fatalf("disabled error = %#v", errorBody)
	}

	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 5 * time.Second,
	}
	conn, _, err := dialer.Dial("ws://unix/ws?stream=0", nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws event: %v", err)
		}
		var event map[string]any
		if err := json.Unmarshal(data, &event); err != nil {
			continue
		}
		if event["event_type"] != "atx" {
			continue
		}
		state, _ := event["event"].(map[string]any)
		if state["enabled"] != true {
			t.Fatalf("ws atx event = %#v", event)
		}
		break
	}
}

func atxRequest(t *testing.T, client *http.Client, method, url string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

func atxResult(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("unmarshal envelope: %v (%s)", err, body)
	}
	if !envelope.OK {
		t.Fatalf("unexpected error envelope: %s", body)
	}
	return envelope.Result
}

func atxError(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("unmarshal envelope: %v (%s)", err, body)
	}
	if envelope.OK {
		t.Fatalf("expected error envelope: %s", body)
	}
	return envelope.Result
}
