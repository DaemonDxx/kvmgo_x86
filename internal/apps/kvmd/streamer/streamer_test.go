package streamer

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/htclient"
	"github.com/pikvm/pikvmgo/internal/htserver"
)

func TestStreamerGetStateOnlineAndOffline(t *testing.T) {
	server := &fakeUstreamer{
		state: map[string]any{
			"source": map[string]any{
				"desired_fps": float64(24),
				"resolution": map[string]any{
					"width":  float64(1024),
					"height": float64(768),
				},
			},
			"encoder": map[string]any{"quality": float64(70)},
			"h264":    map[string]any{"bitrate": float64(2000), "gop": float64(15)},
		},
	}
	runner := &fakeRunner{running: true}
	streamer := newTestStreamer(t, server, runner, allFeaturesOverrides())

	state := streamer.GetState(context.Background())
	for _, key := range []string{"features", "limits", "params", "applied", "streamer", "snapshot"} {
		if _, ok := state[key]; !ok {
			t.Fatalf("GetState() has no %q: %#v", key, state)
		}
	}
	applied := state["applied"].(map[string]any)
	if applied["desired_fps"] != 24 || applied["quality"] != 70 ||
		applied["resolution"] != "1024x768" ||
		applied["h264_bitrate"] != 2000 || applied["h264_gop"] != 15 {
		t.Fatalf("applied = %#v", applied)
	}
	if _, ok := state["streamer"].(map[string]any); !ok {
		t.Fatalf("streamer state = %#v", state["streamer"])
	}
	if saved := state["snapshot"].(map[string]any)["saved"]; saved != nil {
		t.Fatalf("snapshot saved = %#v, want nil", saved)
	}

	runner.setRunning(false)
	state = streamer.GetState(context.Background())
	if state["streamer"] != nil {
		t.Fatalf("offline streamer state = %#v, want nil", state["streamer"])
	}
	applied = state["applied"].(map[string]any)
	if applied["desired_fps"] != 30 || applied["quality"] != 80 {
		t.Fatalf("offline applied = %#v, want desired params", applied)
	}
}

func TestStreamerSnapshotSaveLoadRemoveAndPreview(t *testing.T) {
	data := makeTestJPEG(t, 100, 50)
	server := &fakeUstreamer{online: true, width: 100, height: 50, snapshot: data}
	streamer := newTestStreamer(t, server, &fakeRunner{}, allFeaturesOverrides())

	snapshot, err := streamer.TakeSnapshot(context.Background(), true, false, false)
	if err != nil {
		t.Fatalf("TakeSnapshot(): %v", err)
	}
	if snapshot == nil || !snapshot.Online || snapshot.Width != 100 || snapshot.Height != 50 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	if !bytes.Equal(snapshot.Data, data) {
		t.Fatal("snapshot data was not returned as-is")
	}
	if got := snapshot.Headers.Get("X-UStreamer-Width"); got != "100" {
		t.Fatalf("X-UStreamer-Width = %q", got)
	}
	if got := snapshot.Headers.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := snapshot.Headers.Get("X-Other"); got != "" {
		t.Fatalf("unexpected X-Other header = %q", got)
	}

	if saved := streamer.snapshotState()["saved"].(map[string]any); saved["width"] != 100 {
		t.Fatalf("saved snapshot = %#v", saved)
	}
	loaded, err := streamer.TakeSnapshot(context.Background(), false, true, false)
	if err != nil {
		t.Fatalf("TakeSnapshot(load): %v", err)
	}
	if loaded != snapshot {
		t.Fatalf("loaded snapshot = %p, want %p", loaded, snapshot)
	}

	preview, err := snapshot.MakePreview(20, 20, 80)
	if err != nil {
		t.Fatalf("MakePreview(): %v", err)
	}
	previewConfig, err := jpeg.DecodeConfig(bytes.NewReader(preview))
	if err != nil {
		t.Fatalf("preview is not a JPEG: %v", err)
	}
	if previewConfig.Width != 20 || previewConfig.Height != 10 {
		t.Fatalf("preview size = %dx%d, want 20x10", previewConfig.Width, previewConfig.Height)
	}

	defaultPreview, err := snapshot.MakePreview(0, 0, 80)
	if err != nil {
		t.Fatalf("MakePreview(default): %v", err)
	}
	defaultConfig, err := jpeg.DecodeConfig(bytes.NewReader(defaultPreview))
	if err != nil {
		t.Fatal(err)
	}
	if defaultConfig.Width != 20 || defaultConfig.Height != 10 {
		t.Fatalf("default preview size = %dx%d, want 20x10", defaultConfig.Width, defaultConfig.Height)
	}

	original, err := snapshot.MakePreview(1000, 1000, 80)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, data) {
		t.Fatal("preview larger than the source must return original data")
	}

	streamer.RemoveSnapshot()
	loaded, err = streamer.TakeSnapshot(context.Background(), false, true, false)
	if err != nil || loaded != nil {
		t.Fatalf("snapshot after RemoveSnapshot() = %#v, err=%v", loaded, err)
	}

	server.setSnapshot(data, false, 100, 50)
	offline, err := streamer.TakeSnapshot(context.Background(), false, false, false)
	if err != nil || offline != nil {
		t.Fatalf("offline snapshot = %#v, err=%v", offline, err)
	}
	offline, err = streamer.TakeSnapshot(context.Background(), false, false, true)
	if err != nil || offline == nil || offline.Online {
		t.Fatalf("allowed offline snapshot = %#v, err=%v", offline, err)
	}
}

func TestStreamerSnapshotErrors(t *testing.T) {
	server := &fakeUstreamer{online: true, width: 10, height: 10, snapshotStatus: http.StatusServiceUnavailable}
	streamer := newTestStreamer(t, server, &fakeRunner{}, allFeaturesOverrides())
	if snapshot, err := streamer.TakeSnapshot(context.Background(), false, false, false); err == nil || snapshot != nil {
		t.Fatalf("TakeSnapshot() = %#v, %v; want error", snapshot, err)
	}

	bad := &Snapshot{Width: 10, Height: 10, Data: []byte("not jpeg")}
	if _, err := bad.MakePreview(5, 5, 80); err == nil {
		t.Fatal("MakePreview() must reject invalid JPEG")
	}
}

func TestStreamerPollStateGranularity(t *testing.T) {
	server := &fakeUstreamer{
		state: map[string]any{
			"source": map[string]any{
				"desired_fps": float64(30),
				"resolution":  map[string]any{"width": float64(1280), "height": float64(720)},
			},
			"encoder": map[string]any{"quality": float64(80)},
			"h264":    map[string]any{"bitrate": float64(1000), "gop": float64(0)},
		},
	}
	streamer := newTestStreamer(t, server, &fakeRunner{running: true}, allFeaturesOverrides())
	streamer.statePoll = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := streamer.PollState(ctx)

	streamer.TriggerState()
	select {
	case event := <-events:
		if _, ok := event["features"]; !ok {
			t.Fatalf("full state has no features: %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("no full state event")
	}

	streamer.SetParams(map[string]any{"desired_fps": 25})
	select {
	case event := <-events:
		params, ok := event["params"].(map[string]any)
		if !ok || params["desired_fps"] != 25 {
			t.Fatalf("params event = %#v", event)
		}
		if _, ok := event["limits"]; !ok {
			t.Fatalf("params event has no limits: %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("no params event")
	}
}

func TestApplyParamsWithSeparateH264Encoder(t *testing.T) {
	capture, encoder := &fakeRunner{}, &fakeRunner{}
	s := New(Options{
		Params:     NewParams(testStreamerSection(t, allFeaturesOverrides())),
		Runner:     capture,
		H264Runner: encoder,
	})
	s.EnsureStart()
	s.ApplyParams(map[string]any{"h264_bitrate": 2000, "h264_gop": 30}, false)
	if capture.restarts != 0 || encoder.restarts != 1 {
		t.Fatalf("bitrate/GOP restarted capture %d times and encoder %d times", capture.restarts, encoder.restarts)
	}
	if got := encoder.starts[1]; got["h264_bitrate"] != "2000" || got["h264_gop"] != "30" {
		t.Fatalf("encoder parameters = %v", got)
	}
	s.ApplyParams(map[string]any{"resolution": "1024x768"}, false)
	if capture.restarts != 1 || encoder.restarts != 2 || encoder.starts[2]["resolution"] != "1024x768" {
		t.Fatalf("resolution did not restart capture and encoder with new parameters")
	}
	s.Cleanup()
	if capture.running || encoder.running {
		t.Fatal("cleanup left a process running")
	}
}

type fakeRunner struct {
	mu       sync.Mutex
	running  bool
	starts   []map[string]string
	restarts int
	stops    []bool
}

func (f *fakeRunner) EnsureStart(params map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = true
	f.starts = append(f.starts, copyStringMap(params))
}

func (f *fakeRunner) EnsureRestart(params map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = true
	f.restarts++
	f.starts = append(f.starts, copyStringMap(params))
}

func (f *fakeRunner) EnsureStop(immediately bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = false
	f.stops = append(f.stops, immediately)
}

func (f *fakeRunner) IsRunning() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

func (f *fakeRunner) Cleanup() { f.EnsureStop(true) }

func (f *fakeRunner) setRunning(running bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = running
}

type fakeUstreamer struct {
	mu             sync.Mutex
	state          map[string]any
	snapshot       []byte
	online         bool
	width          int
	height         int
	snapshotStatus int
}

func (f *fakeUstreamer) setSnapshot(data []byte, online bool, width, height int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot = append([]byte(nil), data...)
	f.online = online
	f.width = width
	f.height = height
}

func (f *fakeUstreamer) snapshotResponse() ([]byte, bool, int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.snapshot...), f.online, f.width, f.height, f.snapshotStatus
}

func startFakeUstreamer(t *testing.T, fake *fakeUstreamer) string {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	dir, err := os.MkdirTemp("", "ust")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "u.sock")
	logger := testLogger()
	server := htserver.New(nil, logger)
	server.AddHTTP("GET", "/state", false, false, func(*gin.Context) (any, error) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.state, nil
	})
	server.AddRaw("GET", "/snapshot", false, false, func(c *gin.Context) error {
		data, online, width, height, status := fake.snapshotResponse()
		if status != 0 {
			return htserver.NewHTTPError("snapshot unavailable", status)
		}
		c.Header("X-UStreamer-Online", strconv.FormatBool(online))
		c.Header("X-UStreamer-Width", strconv.Itoa(width))
		c.Header("X-UStreamer-Height", strconv.Itoa(height))
		c.Header("Cache-Control", "no-cache")
		c.Header("X-Other", "drop-me")
		c.Data(http.StatusOK, "image/jpeg", data)
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, htserver.RunConfig{
			UnixPath:  sock,
			UnixRm:    true,
			UnixMode:  0o600,
			Heartbeat: 0,
			Logger:    logger,
		})
	}()
	waitForCondition(t, 3*time.Second, func() bool {
		_, err := os.Stat(sock)
		return err == nil
	})
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Error("fake ustreamer did not stop")
			}
		})
	}
	t.Cleanup(stop)
	return sock
}

func newTestStreamer(t *testing.T, server *fakeUstreamer, runner processRunner, overrides map[string]any) *Streamer {
	t.Helper()
	sock := startFakeUstreamer(t, server)
	client := htclient.NewClient(htclient.ClientOptions{
		UnixPath:  sock,
		Timeout:   time.Second,
		UserAgent: htclient.UserAgent("KVMD"),
	})
	return New(Options{
		Params:            NewParams(testStreamerSection(t, overrides)),
		Runner:            runner,
		Client:            client,
		SnapshotTimeout:   time.Second,
		StatePoll:         20 * time.Millisecond,
		UnixPath:          "/run/kvmd/ustreamer.sock",
		ProcessNamePrefix: "kvmd/streamer",
		Logger:            testLogger(),
	})
}

func allFeaturesOverrides() map[string]any {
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

func makeTestJPEG(t *testing.T, width, height int) []byte {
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
