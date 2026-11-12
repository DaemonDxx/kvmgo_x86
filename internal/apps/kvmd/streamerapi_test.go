package kvmd

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/apps/kvmd/streamer"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htclient"
	"github.com/pikvm/pikvmgo/internal/htserver"
)

func TestAppStreamerAPIAndWebSocket(t *testing.T) {
	dir := shortTestDir(t, "kv")
	ustreamerSock := filepath.Join(dir, "u.sock")
	server := &fakeStreamerServer{
		state: map[string]any{
			"source": map[string]any{
				"desired_fps": float64(30),
				"resolution": map[string]any{
					"width":  float64(1280),
					"height": float64(720),
				},
			},
			"encoder": map[string]any{"quality": float64(80)},
			"h264":    map[string]any{"bitrate": float64(1000), "gop": float64(0)},
		},
		online:   true,
		width:    100,
		height:   50,
		snapshot: makeStreamerJPEG(t, 100, 50),
	}
	startFakeStreamerServer(t, ustreamerSock, server)

	runner := &fakeStreamerRunner{running: true}
	app, kvmdSock := startStreamerTestApp(t, dir, ustreamerSock, runner, true, streamerFeatures(), nil)
	client := streamerHTTPClient(kvmdSock)

	waitAppCondition(t, 3*time.Second, func() bool { return runner.startCount() >= 1 })

	result := streamerJSON(t, client, "GET", "http://unix/streamer")
	if result["streamer"] == nil {
		t.Fatalf("online streamer state is nil: %#v", result)
	}
	applied := result["applied"].(map[string]any)
	if applied["desired_fps"] != float64(30) || applied["resolution"] != "1280x720" {
		t.Fatalf("unexpected applied params: %#v", applied)
	}

	resp, body := streamerRequest(t, client, "POST", "http://unix/streamer/set_params?desired_fps=25")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set_params status = %d: %s", resp.StatusCode, body)
	}
	waitAppCondition(t, 3*time.Second, func() bool { return runner.restartCount() >= 1 })
	if got := app.streamer.GetParams()["desired_fps"]; got != 25 {
		t.Fatalf("desired_fps = %#v, want 25", got)
	}

	restarts := runner.restartCount()
	resp, body = streamerRequest(t, client, "POST", "http://unix/streamer/reset")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset status = %d: %s", resp.StatusCode, body)
	}
	waitAppCondition(t, 3*time.Second, func() bool { return runner.restartCount() > restarts })

	resp, snapshot := streamerRequest(t, client, "GET", "http://unix/streamer/snapshot?save=1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("snapshot status = %d: %s", resp.StatusCode, snapshot)
	}
	if got := resp.Header.Get("X-UStreamer-Width"); got != "100" {
		t.Fatalf("snapshot width header = %q", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("snapshot cache-control = %q", got)
	}
	if !bytes.Equal(snapshot, server.snapshotData()) {
		t.Fatal("snapshot data does not match the fake ustreamer response")
	}

	resp, preview := streamerRequest(t, client, "GET",
		"http://unix/streamer/snapshot?load=1&preview=1&preview_max_width=20&preview_max_height=20")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preview status = %d: %s", resp.StatusCode, preview)
	}
	previewConfig, err := jpeg.DecodeConfig(bytes.NewReader(preview))
	if err != nil {
		t.Fatalf("preview is not a JPEG: %v", err)
	}
	if previewConfig.Width != 20 || previewConfig.Height != 10 {
		t.Fatalf("preview size = %dx%d, want 20x10", previewConfig.Width, previewConfig.Height)
	}

	resp, body = streamerRequest(t, client, "GET",
		"http://unix/streamer/snapshot?load=1&preview=1&preview_max_width=bad")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid preview status = %d: %s", resp.StatusCode, body)
	}

	resp, body = streamerRequest(t, client, "DELETE", "http://unix/streamer/snapshot")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete snapshot status = %d: %s", resp.StatusCode, body)
	}
	resp, body = streamerRequest(t, client, "GET", "http://unix/streamer/snapshot?load=1")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("snapshot after delete status = %d: %s", resp.StatusCode, body)
	}
	resp, body = streamerRequest(t, client, "GET", "http://unix/streamer/snapshot?save=maybe")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid save status = %d: %s", resp.StatusCode, body)
	}

	server.setOnline(false)
	resp, body = streamerRequest(t, client, "GET", "http://unix/streamer/snapshot")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("offline snapshot status = %d: %s", resp.StatusCode, body)
	}
	resp, body = streamerRequest(t, client, "GET", "http://unix/streamer/snapshot?allow_offline=1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("allow_offline snapshot status = %d: %s", resp.StatusCode, body)
	}

	conn := dialStreamerWS(t, kvmdSock, "stream=0")
	defer conn.Close()
	streamerEvent, clientsEvent := readStreamerAndClients(t, conn)
	if streamerEvent["features"] == nil || streamerEvent["streamer"] == nil {
		t.Fatalf("unexpected streamer WS event: %#v", streamerEvent)
	}
	if clientsEvent["count"] != float64(0) {
		t.Fatalf("clients event = %#v", clientsEvent)
	}
}

func TestAppStreamerControllerFollowsWSClients(t *testing.T) {
	dir := shortTestDir(t, "kv")
	ustreamerSock := filepath.Join(dir, "u.sock")
	startFakeStreamerServer(t, ustreamerSock, &fakeStreamerServer{
		state: map[string]any{
			"source": map[string]any{
				"desired_fps": float64(30),
				"resolution":  map[string]any{"width": float64(1280), "height": float64(720)},
			},
			"encoder": map[string]any{"quality": float64(80)},
		},
	})

	runner := &fakeStreamerRunner{}
	_, kvmdSock := startStreamerTestApp(t, dir, ustreamerSock, runner, false, streamerFeatures(), nil)
	time.Sleep(100 * time.Millisecond)
	if runner.startCount() != 0 || runner.isRunning() {
		t.Fatal("streamer must not start without clients when forever=false")
	}

	conn := dialStreamerWS(t, kvmdSock, "")
	waitAppCondition(t, 3*time.Second, func() bool {
		return runner.startCount() >= 1 && runner.isRunning()
	})
	clientsEvent := readStreamerEvent(t, conn, "clients")
	if clientsEvent["count"] != float64(1) {
		t.Fatalf("clients event = %#v", clientsEvent)
	}

	_ = conn.Close()
	waitAppCondition(t, 3*time.Second, func() bool {
		return runner.stopCount() >= 1 && !runner.isRunning()
	})
}

func TestAppStreamerUnsupportedParams(t *testing.T) {
	dir := shortTestDir(t, "kv")
	ustreamerSock := filepath.Join(dir, "u.sock")
	startFakeStreamerServer(t, ustreamerSock, &fakeStreamerServer{})

	runner := &fakeStreamerRunner{running: true}
	overrides := map[string]any{
		"quality":      0,
		"resolution":   map[string]any{"default": "", "available": []any{}},
		"desired_fps":  map[string]any{"default": 30, "min": 0, "max": 90},
		"h264_bitrate": map[string]any{"default": 0},
	}
	app, kvmdSock := startStreamerTestApp(t, dir, ustreamerSock, runner, true, overrides, nil)
	client := streamerHTTPClient(kvmdSock)
	waitAppCondition(t, 3*time.Second, func() bool { return runner.startCount() >= 1 })

	for _, tc := range []struct {
		query     string
		errorName string
	}{
		{"quality=50", "StreamerQualityNotSupported"},
		{"resolution=1024x768", "StreamerResolutionNotSupported"},
		{"h264_bitrate=1000", "StreamerH264NotSupported"},
		{"h264_gop=10", "StreamerH264NotSupported"},
	} {
		resp, body := streamerRequest(t, client, "POST", "http://unix/streamer/set_params?"+tc.query)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s status = %d: %s", tc.query, resp.StatusCode, body)
		}
		var envelope struct {
			Result struct {
				Error string `json:"error"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatalf("unmarshal error for %s: %v", tc.query, err)
		}
		if envelope.Result.Error != tc.errorName {
			t.Fatalf("%s error = %q, want %q", tc.query, envelope.Result.Error, tc.errorName)
		}
	}

	resp, body := streamerRequest(t, client, "POST", "http://unix/streamer/set_params?desired_fps=20")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("desired_fps status = %d: %s", resp.StatusCode, body)
	}
	waitAppCondition(t, 3*time.Second, func() bool { return runner.restartCount() >= 1 })
	if got := app.streamer.GetParams()["desired_fps"]; got != 20 {
		t.Fatalf("desired_fps = %#v, want 20", got)
	}
}

type fakeStreamerRunner struct {
	mu       sync.Mutex
	running  bool
	starts   int
	restarts int
	stops    int
}

func (f *fakeStreamerRunner) EnsureStart(map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = true
	f.starts++
}

func (f *fakeStreamerRunner) EnsureRestart(map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = true
	f.restarts++
}

func (f *fakeStreamerRunner) EnsureStop(bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = false
	f.stops++
}

func (f *fakeStreamerRunner) IsRunning() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

func (f *fakeStreamerRunner) Cleanup() { f.EnsureStop(true) }

func (f *fakeStreamerRunner) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.starts
}

func (f *fakeStreamerRunner) restartCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.restarts
}

func (f *fakeStreamerRunner) stopCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stops
}

func (f *fakeStreamerRunner) isRunning() bool { return f.IsRunning() }

type fakeStreamerServer struct {
	mu       sync.Mutex
	state    map[string]any
	snapshot []byte
	online   bool
	width    int
	height   int
	started  chan struct{}
	gate     <-chan struct{}
	once     sync.Once
}

func (f *fakeStreamerServer) snapshotData() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.snapshot...)
}

func (f *fakeStreamerServer) setOnline(online bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.online = online
}

func startFakeStreamerServer(t *testing.T, sock string, fake *fakeStreamerServer) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := htserver.New(nil, logger)
	server.AddHTTP("GET", "/state", false, false, func(*gin.Context) (any, error) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.state, nil
	})
	server.AddRaw("GET", "/snapshot", false, false, func(c *gin.Context) error {
		fake.mu.Lock()
		data := append([]byte(nil), fake.snapshot...)
		online := fake.online
		width := fake.width
		height := fake.height
		started := fake.started
		gate := fake.gate
		fake.mu.Unlock()
		if started != nil {
			fake.once.Do(func() { close(started) })
		}
		if gate != nil {
			<-gate
		}
		c.Header("X-UStreamer-Online", strconv.FormatBool(online))
		c.Header("X-UStreamer-Width", strconv.Itoa(width))
		c.Header("X-UStreamer-Height", strconv.Itoa(height))
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "image/jpeg", data)
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, htserver.RunConfig{
			UnixPath: sock,
			UnixRm:   true,
			UnixMode: 0o600,
			Logger:   logger,
		})
	}()
	waitSocket(t, sock)
	var once sync.Once
	t.Cleanup(func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Error("fake ustreamer did not stop")
			}
		})
	})
}

func startStreamerTestApp(t *testing.T, dir, ustreamerSock string, runner *fakeStreamerRunner, forever bool, overrides map[string]any, snapshotConfig map[string]any) (*App, string) {
	t.Helper()
	keymapsDir := filepath.Join(dir, "keymaps")
	if err := writeFile(keymapsDir, "en-us", ""); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "kvmd.sock")
	streamerCfg := map[string]any{
		"forever":          forever,
		"state_poll":       0.1,
		"timeout":          1.0,
		"snapshot_timeout": 1.0,
	}
	for key, value := range overrides {
		streamerCfg[key] = value
	}
	main := map[string]any{
		"kvmd": map[string]any{
			"auth": map[string]any{"enabled": false},
			"hid": map[string]any{
				"type":   "ch9329",
				"keymap": filepath.Join(keymapsDir, "en-us"),
			},
			"atx":      map[string]any{"type": "disabled"},
			"msd":      map[string]any{"type": "disabled"},
			"streamer": streamerCfg,
			"snapshot": snapshotConfig,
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
		t.Fatalf("config.Make() error: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := htclient.NewClient(htclient.ClientOptions{
		UnixPath:  ustreamerSock,
		Timeout:   time.Second,
		UserAgent: htclient.UserAgent("KVMD"),
	})
	st := streamer.New(streamer.Options{
		Params:            streamer.NewParams(cfg.Section("kvmd").Section("streamer")),
		Runner:            runner,
		Client:            client,
		SnapshotTimeout:   time.Second,
		StatePoll:         100 * time.Millisecond,
		UnixPath:          ustreamerSock,
		ProcessNamePrefix: "kvmd/streamer",
		Logger:            logger,
	})
	app, err := NewWithStreamer(cfg, logger, newFakeHID(), st)
	if err != nil {
		t.Fatalf("NewWithStreamer() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- app.Run(ctx) }()
	waitSocket(t, sock)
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
	return app, sock
}

func streamerHTTPClient(sock string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
	}}
}

func streamerRequest(t *testing.T, client *http.Client, method, target string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("read %s: %v", target, err)
	}
	return resp, body
}

func streamerJSON(t *testing.T, client *http.Client, method, target string) map[string]any {
	t.Helper()
	resp, body := streamerRequest(t, client, method, target)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s = %d: %s", method, target, resp.StatusCode, body)
	}
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("unmarshal %s: %v", target, err)
	}
	if !envelope.OK {
		t.Fatalf("%s returned not ok: %s", target, body)
	}
	return envelope.Result
}

func dialStreamerWS(t *testing.T, sock, query string) *websocket.Conn {
	t.Helper()
	target := "ws://unix/ws"
	if query != "" {
		target += "?" + query
	}
	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 3 * time.Second,
	}
	conn, _, err := dialer.Dial(target, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	return conn
}

func readStreamerAndClients(t *testing.T, conn *websocket.Conn) (map[string]any, map[string]any) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var streamerEvent map[string]any
	var clientsEvent map[string]any
	for streamerEvent == nil || clientsEvent == nil {
		_ = conn.SetReadDeadline(deadline)
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws streamer events: %v", err)
		}
		var event struct {
			EventType string         `json:"event_type"`
			Event     map[string]any `json:"event"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatalf("unmarshal ws event: %v", err)
		}
		switch event.EventType {
		case "streamer":
			if event.Event["features"] != nil {
				streamerEvent = event.Event
			}
		case "clients":
			clientsEvent = event.Event
		}
	}
	return streamerEvent, clientsEvent
}

func readStreamerEvent(t *testing.T, conn *websocket.Conn, eventType string) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read ws event %q: %v", eventType, err)
		}
		var event struct {
			EventType string         `json:"event_type"`
			Event     map[string]any `json:"event"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatalf("unmarshal ws event: %v", err)
		}
		if event.EventType == eventType {
			return event.Event
		}
	}
}

func streamerFeatures() map[string]any {
	return map[string]any{
		"quality": 80,
		"resolution": map[string]any{
			"default":   "1280x720",
			"available": []any{"1024x768", "1280x720"},
		},
		"desired_fps": map[string]any{"default": 30, "min": 0, "max": 90},
		"h264_bitrate": map[string]any{
			"default": 1000,
			"min":     25,
			"max":     20000,
		},
		"h264_gop": map[string]any{"default": 0, "min": 0, "max": 60},
	}
}

func makeStreamerJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func shortTestDir(t *testing.T, prefix string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func waitAppCondition(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition was not met in %s", timeout)
}
