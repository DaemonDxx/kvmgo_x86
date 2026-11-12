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
	"github.com/pikvm/pikvmgo/internal/plugins/msd"
)

type fakeMSD struct {
	mu      sync.Mutex
	err     error
	params  []msd.SetParams
	calls   []string
	notify  chan struct{}
	enabled bool
}

func newFakeMSD() *fakeMSD {
	return &fakeMSD{notify: make(chan struct{}, 1), enabled: true}
}

func (f *fakeMSD) Start(context.Context) error { return nil }
func (f *fakeMSD) Cleanup() error              { return nil }

func (f *fakeMSD) GetState() map[string]any {
	return map[string]any{
		"enabled": true,
		"online":  true,
		"busy":    false,
		"storage": map[string]any{"images": []any{}},
		"drive":   nil,
	}
}

func (f *fakeMSD) TriggerState() {
	select {
	case f.notify <- struct{}{}:
	default:
	}
}

func (f *fakeMSD) PollState(ctx context.Context) <-chan map[string]any {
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

func (f *fakeMSD) setError(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *fakeMSD) record(call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	return f.err
}

func (f *fakeMSD) Reset() error { return f.record("reset") }

func (f *fakeMSD) SetParams(params msd.SetParams) error {
	f.mu.Lock()
	f.params = append(f.params, params)
	f.mu.Unlock()
	return f.record("set_params")
}

func (f *fakeMSD) SetConnected(bool) error { return f.record("set_connected") }

func (f *fakeMSD) ReadImage(name string) (msd.BaseMsdReader, error) {
	return nil, f.record("read:" + name)
}

func (f *fakeMSD) WriteImage(name string, size int, activate, removeIncomplete bool) (msd.BaseMsdWriter, error) {
	return nil, f.record("write:" + name)
}

func (f *fakeMSD) Remove(name string) error { return f.record("remove:" + name) }

func (f *fakeMSD) IsRemoteURL(url string) bool { return msd.IsRemoteURL(url) }

func TestAppMSDAPI(t *testing.T) {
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
	fake := newFakeMSD()
	app, err := NewWithPlugins(cfg, logger, newFakeHID(), nil, newFakeATX(), fake)
	if err != nil {
		t.Fatalf("NewWithPlugins() error: %v", err)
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

	status, body := msdRequest(t, client, "GET", "http://unix/msd")
	if status != http.StatusOK {
		t.Fatalf("GET /msd status = %d, body = %s", status, body)
	}
	result := msdResult(t, body)
	if result["enabled"] != true {
		t.Fatalf("GET /msd result = %#v", result)
	}

	for _, item := range []struct {
		method string
		path   string
	}{
		{"POST", "/msd/set_params?image=test.img&guess=1&cdrom=0&rw=1&foo=bar"},
		{"POST", "/msd/set_params?image=http://example.com/test.iso"},
		{"POST", "/msd/set_params?image="},
		{"POST", "/msd/set_connected?connected=1"},
		{"POST", "/msd/remove?image=test.img"},
		{"POST", "/msd/reset"},
		{"GET", "/msd/read?image=test.img&compress=lzma"},
		{"POST", "/msd/write?image=test.img&activate=1"},
		{"POST", "/msd/write_remote?url=http://example.com/test.iso&image=test.iso"},
	} {
		status, body = msdRequest(t, client, item.method, "http://unix"+item.path)
		if status != http.StatusOK {
			t.Fatalf("%s %s status = %d, body = %s", item.method, item.path, status, body)
		}
	}

	fake.mu.Lock()
	params := append([]msd.SetParams(nil), fake.params...)
	calls := append([]string(nil), fake.calls...)
	fake.mu.Unlock()
	if len(params) != 3 {
		t.Fatalf("set_params calls = %d, want 3", len(params))
	}
	if params[0].Name == nil || *params[0].Name != "test.img" {
		t.Fatalf("first name = %#v", params[0].Name)
	}
	if params[0].Guess == nil || !*params[0].Guess || params[0].CDROM == nil || *params[0].CDROM || params[0].RW == nil || !*params[0].RW {
		t.Fatalf("first params = %#v", params[0])
	}
	if params[0].RemoteParams["foo"] != "bar" {
		t.Fatalf("remote params = %#v", params[0].RemoteParams)
	}
	if params[1].RemoteURL == nil || *params[1].RemoteURL != "http://example.com/test.iso" {
		t.Fatalf("remote url = %#v", params[1].RemoteURL)
	}
	if params[2].Name == nil || *params[2].Name != "" {
		t.Fatalf("eject name = %#v", params[2].Name)
	}
	for _, want := range []string{
		"set_connected",
		"remove:test.img",
		"reset",
		"read:test.img",
		"write:test.img",
	} {
		if !msdContains(calls, want) {
			t.Fatalf("calls = %v, want %q", calls, want)
		}
	}

	for _, item := range []struct {
		method string
		path   string
	}{
		{"POST", "/msd/set_connected"},
		{"POST", "/msd/set_connected?connected=maybe"},
		{"POST", "/msd/remove?image=../bad"},
		{"GET", "/msd/read"},
		{"GET", "/msd/read?image=test.img&compress=nope"},
		{"POST", "/msd/write?image=../bad"},
		{"POST", "/msd/write_remote?url=nope"},
	} {
		status, body = msdRequest(t, client, item.method, "http://unix"+item.path)
		if status != http.StatusBadRequest {
			t.Fatalf("%s %s status = %d, body = %s", item.method, item.path, status, body)
		}
		errorBody := msdError(t, body)
		if errorBody["error"] != "ValidatorError" {
			t.Fatalf("%s %s error = %#v", item.method, item.path, errorBody)
		}
	}

	fake.setError(&msd.MsdIsBusyError{})
	status, body = msdRequest(t, client, "POST", "http://unix/msd/set_connected?connected=1")
	if status != http.StatusConflict {
		t.Fatalf("busy status = %d, body = %s", status, body)
	}
	errorBody := msdError(t, body)
	if errorBody["error"] != "MsdIsBusyError" || errorBody["error_msg"] != "Performing another MSD operation, please try again later" {
		t.Fatalf("busy error = %#v", errorBody)
	}

	fake.setError(&msd.MsdDisabledError{})
	status, body = msdRequest(t, client, "POST", "http://unix/msd/reset")
	if status != http.StatusBadRequest {
		t.Fatalf("disabled status = %d, body = %s", status, body)
	}
	errorBody = msdError(t, body)
	if errorBody["error"] != "MsdDisabledError" || errorBody["error_msg"] != "MSD is disabled" {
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
		if event["event_type"] != "msd" {
			continue
		}
		state, _ := event["event"].(map[string]any)
		if state["enabled"] != true {
			t.Fatalf("ws msd event = %#v", event)
		}
		break
	}
}

func msdRequest(t *testing.T, client *http.Client, method, url string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func msdResult(t *testing.T, body []byte) map[string]any {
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

func msdError(t *testing.T, body []byte) map[string]any {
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

func msdContains(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}
