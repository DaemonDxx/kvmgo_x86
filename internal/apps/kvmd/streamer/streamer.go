package streamer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"math"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/aiotools"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htclient"
	"github.com/pikvm/pikvmgo/internal/tools"
)

const (
	stateFull     uint8 = 0xFF
	stateParams   uint8 = 0x01
	stateStreamer uint8 = 0x02
	stateSnapshot uint8 = 0x04
)

var snapshotHeaderAllow = map[string]bool{
	"x-timestamp":                 true,
	"access-control-allow-origin": true,
	"cache-control":               true,
	"pragma":                      true,
	"expires":                     true,
}

// processRunner is the subset of Runner used by Streamer. Tests replace it
// with a fake.
type processRunner interface {
	EnsureStart(params map[string]string)
	EnsureRestart(params map[string]string)
	EnsureStop(immediately bool)
	IsRunning() bool
	Cleanup()
}

// Options configures a Streamer. Params and Runner are required; the client
// may be nil when no ustreamer is expected (for example in focused tests).
type Options struct {
	Params            *Params
	Runner            processRunner
	H264Runner        processRunner
	Client            *htclient.Client
	SnapshotTimeout   time.Duration
	StatePoll         time.Duration
	UnixPath          string
	ProcessNamePrefix string
	Logger            *slog.Logger
}

// Streamer combines parameters, process supervision and ustreamer state.
type Streamer struct {
	params *Params
	runner processRunner
	h264   processRunner
	client *htclient.Client
	logger *slog.Logger

	snapshotTimeout time.Duration
	statePoll       time.Duration
	unixPath        string
	processPrefix   string

	snapshotMu sync.Mutex
	snapshot   *Snapshot

	notifier   *aiotools.Notifier
	maskMu     sync.Mutex
	notifyMask uint8
}

// Snapshot is one JPEG frame returned by ustreamer.
type Snapshot struct {
	Online  bool
	Width   int
	Height  int
	Headers http.Header
	Data    []byte
}

// New builds a Streamer from explicit dependencies.
func New(opts Options) *Streamer {
	if opts.Params == nil {
		opts.Params = NewParams(nil)
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.StatePoll <= 0 {
		opts.StatePoll = time.Second
	}
	return &Streamer{
		params:          opts.Params,
		runner:          opts.Runner,
		h264:            opts.H264Runner,
		client:          opts.Client,
		logger:          opts.Logger,
		snapshotTimeout: opts.SnapshotTimeout,
		statePoll:       opts.StatePoll,
		unixPath:        opts.UnixPath,
		processPrefix:   opts.ProcessNamePrefix,
		notifier:        aiotools.NewNotifier(),
	}
}

// NewFromConfig builds a Streamer with a real Runner and HTTP client from the
// resolved global configuration.
func NewFromConfig(root *config.Section, logger *slog.Logger) (*Streamer, error) {
	if root == nil {
		return nil, fmt.Errorf("missing configuration")
	}
	kvmdCfg := root.Section("kvmd")
	if kvmdCfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "kvmd")
	}
	cfg := kvmdCfg.Section("streamer")
	if cfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "kvmd.streamer")
	}
	if logger == nil {
		logger = slog.Default()
	}

	cmdAppend := append([]string(nil), cfg.StringList("cmd_append")...)
	if cfg.Bool("h264_boost") {
		cmdAppend = append(cmdAppend, "--h264-boost")
	}
	if cfg.Bool("slowdown") {
		cmdAppend = append(cmdAppend, "--slowdown")
	}
	if cfg.Bool("passthrough") {
		cmdAppend = append(cmdAppend, "--v4p")
	}

	runner := NewRunner(RunnerConfig{
		ResetDelay:    durationFromSeconds(cfg.Float("reset_delay")),
		ShutdownDelay: durationFromSeconds(cfg.Float("shutdown_delay")),
		PreStartCmd: tools.BuildCmd(
			cfg.StringList("pre_start_cmd"),
			cfg.StringList("pre_start_cmd_remove"),
			cfg.StringList("pre_start_cmd_append"),
		),
		Cmd: tools.BuildCmd(
			cfg.StringList("cmd"),
			cfg.StringList("cmd_remove"),
			cmdAppend,
		),
		PostStopCmd: tools.BuildCmd(
			cfg.StringList("post_stop_cmd"),
			cfg.StringList("post_stop_cmd_remove"),
			cfg.StringList("post_stop_cmd_append"),
		),
		Logger: logger,
	})

	// Python passes kvmd.streamer.timeout to the /state HTTP client
	// (apps/kvmd/__init__.py); clients.streamer.http.timeout belongs to the
	// other apps (vnc/media), not to kvmd itself.
	clientTimeout := durationFromSeconds(cfg.Float("timeout"))
	if clientTimeout <= 0 {
		clientTimeout = 2 * time.Second
	}

	unixPath := cfg.String("unix")
	client := htclient.NewClient(htclient.ClientOptions{
		UnixPath:  unixPath,
		Timeout:   clientTimeout,
		UserAgent: htclient.UserAgent("KVMD"),
	})

	params := NewParams(cfg)
	var h264Runner processRunner
	if cmd := cfg.StringList("h264_cmd"); len(cmd) > 0 {
		configured := params.GetParams()
		for _, key := range []string{keyH264Bitrate, keyH264GOP, keyResolution} {
			if _, ok := configured[key]; !ok {
				return nil, fmt.Errorf("kvmd.streamer.h264_cmd requires %s settings", key)
			}
		}
		h264Runner = NewRunner(RunnerConfig{
			ShutdownDelay: durationFromSeconds(cfg.Float("shutdown_delay")),
			Cmd:           cmd,
			Logger:        logger.With("encoder", "h264"),
		})
	}
	return New(Options{
		Params:            params,
		Runner:            runner,
		H264Runner:        h264Runner,
		Client:            client,
		SnapshotTimeout:   durationFromSeconds(cfg.Float("snapshot_timeout")),
		StatePoll:         durationFromSeconds(cfg.Float("state_poll")),
		UnixPath:          unixPath,
		ProcessNamePrefix: cfg.String("process_name_prefix"),
		Logger:            logger,
	}), nil
}

// EnsureStart starts the runner if needed.
func (s *Streamer) EnsureStart() {
	params := s.makeParams()
	if s.runner != nil {
		s.runner.EnsureStart(params)
	}
	if s.h264 != nil {
		s.h264.EnsureStart(params)
	}
}

// EnsureRestart restarts the runner with the current parameters.
func (s *Streamer) EnsureRestart() {
	params := s.makeParams()
	if s.runner != nil {
		s.runner.EnsureRestart(params)
	}
	if s.h264 != nil {
		s.h264.EnsureRestart(params)
	}
}

// EnsureStop schedules a delayed stop.
func (s *Streamer) EnsureStop() {
	if s.h264 != nil {
		s.h264.EnsureStop(false)
	}
	if s.runner != nil {
		s.runner.EnsureStop(false)
	}
}

// Cleanup stops the streamer immediately and releases idle HTTP connections.
func (s *Streamer) Cleanup() {
	if s.h264 != nil {
		s.h264.Cleanup()
	}
	if s.runner != nil {
		s.runner.Cleanup()
	}
	if s.client != nil {
		s.client.CloseIdleConnections()
	}
}

// SetParams applies parameter changes and notifies the poller.
func (s *Streamer) SetParams(params map[string]any) {
	s.params.SetParams(params)
	s.notify(stateParams)
}

// ApplyParams updates the requested parameters and restarts the affected
// processes. A bitrate or GOP change only needs to restart a separate encoder.
func (s *Streamer) ApplyParams(changes map[string]any, reset bool) {
	before := s.makeParams()
	if len(changes) != 0 {
		s.SetParams(changes)
	}
	after := s.makeParams()
	if reset || (s.h264 == nil && len(changes) != 0) ||
		before[keyResolution] != after[keyResolution] ||
		before[keyDesiredFPS] != after[keyDesiredFPS] ||
		before[keyQuality] != after[keyQuality] {
		s.EnsureRestart()
		return
	}
	if s.h264 != nil && (before[keyH264Bitrate] != after[keyH264Bitrate] ||
		before[keyH264GOP] != after[keyH264GOP]) {
		s.h264.EnsureRestart(after)
	}
}

// GetParams returns a copy of the desired parameters.
func (s *Streamer) GetParams() map[string]any {
	return s.params.GetParams()
}

// GetState returns the full /streamer payload.
func (s *Streamer) GetState(ctx context.Context) map[string]any {
	ss := s.getStreamerState(ctx)
	var streamerState any
	if ss != nil {
		streamerState = ss
	}
	return map[string]any{
		"features": s.params.GetFeatures(),
		"limits":   s.params.GetLimits(),
		"params":   s.params.GetParams(),
		"applied":  s.params.GetApplied(ss),
		"streamer": streamerState,
		"snapshot": s.snapshotState(),
	}
}

// TriggerState requests a full state refresh in PollState.
func (s *Streamer) TriggerState() {
	s.notify(stateFull)
}

// PollState streams partial streamer updates, using the same granularity as
// the Python implementation.
func (s *Streamer) PollState(ctx context.Context) <-chan map[string]any {
	out := make(chan map[string]any)
	go func() {
		defer close(out)
		prev := map[string]any{}

		for {
			mask, ok := s.waitMask(ctx)
			if !ok {
				return
			}
			if mask == stateFull {
				full := s.GetState(ctx)
				prev = full
				select {
				case out <- full:
				case <-ctx.Done():
					return
				}
				continue
			}
			if mask == 0 {
				mask = stateStreamer
			}

			update := map[string]any{}
			check := func(key string, value any) {
				if !reflect.DeepEqual(prev[key], value) {
					update[key] = value
					prev[key] = value
				}
			}

			if mask&stateParams != 0 {
				check("params", s.params.GetParams())
			}
			if mask&stateStreamer != 0 {
				ss := s.getStreamerState(ctx)
				var streamerState any
				if ss != nil {
					streamerState = ss
				}
				check("streamer", streamerState)
				check("applied", s.params.GetApplied(ss))
			}
			if mask&stateSnapshot != 0 {
				check("snapshot", s.snapshotState())
			}
			if _, ok := update["params"]; ok {
				update["limits"] = s.params.GetLimits()
			} else if _, ok := update["applied"]; ok {
				update["limits"] = s.params.GetLimits()
			}
			if len(update) == 0 {
				continue
			}
			select {
			case out <- update:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// TakeSnapshot fetches a snapshot from ustreamer. With load=true it returns the
// cached snapshot instead. Offline frames are only returned when allowOffline
// is set.
func (s *Streamer) TakeSnapshot(ctx context.Context, save, load, allowOffline bool) (*Snapshot, error) {
	if load {
		s.snapshotMu.Lock()
		snapshot := s.snapshot
		s.snapshotMu.Unlock()
		return snapshot, nil
	}
	if s.client == nil {
		return nil, fmt.Errorf("streamer client is not configured")
	}

	reqCtx := ctx
	cancel := func() {}
	if s.snapshotTimeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, s.snapshotTimeout)
	}
	defer cancel()

	resp, err := s.client.Get(reqCtx, "/snapshot", nil)
	if err != nil {
		s.logger.Error("Can't connect to streamer", "err", tools.Efmt(err))
		return nil, err
	}
	defer resp.Body.Close()
	if err := htclient.RaiseNot200(resp); err != nil {
		s.logger.Error("Invalid streamer response from /snapshot", "err", tools.Efmt(err))
		return nil, err
	}

	online := strings.EqualFold(resp.Header.Get("X-UStreamer-Online"), "true")
	width, err := strconv.Atoi(resp.Header.Get("X-UStreamer-Width"))
	if err != nil || width < 1 {
		return nil, fmt.Errorf("invalid X-UStreamer-Width header: %q", resp.Header.Get("X-UStreamer-Width"))
	}
	height, err := strconv.Atoi(resp.Header.Get("X-UStreamer-Height"))
	if err != nil || height < 1 {
		return nil, fmt.Errorf("invalid X-UStreamer-Height header: %q", resp.Header.Get("X-UStreamer-Height"))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	snapshot := &Snapshot{
		Online:  online,
		Width:   width,
		Height:  height,
		Headers: selectSnapshotHeaders(resp.Header),
		Data:    data,
	}
	if !snapshot.Online && !allowOffline {
		s.logger.Error("Stream is offline, no signal or so")
		return nil, nil
	}
	if save {
		s.snapshotMu.Lock()
		s.snapshot = snapshot
		s.snapshotMu.Unlock()
		s.notify(stateSnapshot)
	}
	return snapshot, nil
}

// RemoveSnapshot drops the cached snapshot.
func (s *Streamer) RemoveSnapshot() {
	s.snapshotMu.Lock()
	s.snapshot = nil
	s.snapshotMu.Unlock()
}

// MakePreview decodes the JPEG, scales it down to fit max_width/max_height
// preserving the aspect ratio (nearest-neighbour) and re-encodes it.
func (snapshot *Snapshot) MakePreview(maxWidth, maxHeight, quality int) ([]byte, error) {
	if maxWidth < 0 || maxHeight < 0 {
		return nil, fmt.Errorf("preview dimensions must be non-negative")
	}
	if quality <= 0 {
		quality = 80
	}

	targetWidth, targetHeight := previewSize(snapshot.Width, snapshot.Height, maxWidth, maxHeight)
	if targetWidth == snapshot.Width && targetHeight == snapshot.Height {
		return snapshot.Data, nil
	}

	src, err := jpeg.Decode(bytes.NewReader(snapshot.Data))
	if err != nil {
		return nil, fmt.Errorf("can't decode snapshot: %w", err)
	}
	srcBounds := src.Bounds()
	srcWidth := srcBounds.Dx()
	srcHeight := srcBounds.Dy()
	if targetWidth == srcWidth && targetHeight == srcHeight {
		return snapshot.Data, nil
	}

	dst := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
	for y := 0; y < targetHeight; y++ {
		srcY := srcBounds.Min.Y + y*srcHeight/targetHeight
		for x := 0; x < targetWidth; x++ {
			srcX := srcBounds.Min.X + x*srcWidth/targetWidth
			dst.Set(x, y, src.At(srcX, srcY))
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func previewSize(width, height, maxWidth, maxHeight int) (int, int) {
	if width < 1 || height < 1 {
		return width, height
	}
	if maxWidth == 0 && maxHeight == 0 {
		maxWidth = width / 5
		maxHeight = height / 5
	} else {
		if maxWidth == 0 || maxWidth > width {
			maxWidth = width
		}
		if maxHeight == 0 || maxHeight > height {
			maxHeight = height
		}
	}
	if maxWidth >= width && maxHeight >= height {
		return width, height
	}

	scale := math.Min(float64(maxWidth)/float64(width), float64(maxHeight)/float64(height))
	targetWidth := int(math.Round(float64(width) * scale))
	targetHeight := int(math.Round(float64(height) * scale))
	if targetWidth < 1 {
		targetWidth = 1
	}
	if targetHeight < 1 {
		targetHeight = 1
	}
	if targetWidth > width {
		targetWidth = width
	}
	if targetHeight > height {
		targetHeight = height
	}
	return targetWidth, targetHeight
}

func (s *Streamer) getStreamerState(ctx context.Context) map[string]any {
	if s.runner == nil || !s.runner.IsRunning() || s.client == nil {
		return nil
	}
	resp, err := s.client.Get(ctx, "/state", nil)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if err := htclient.RaiseNot200(resp); err != nil {
		s.logger.Error("Invalid streamer response from /state", "err", tools.Efmt(err))
		return nil
	}
	var envelope struct {
		Result map[string]any `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		s.logger.Error("Invalid streamer response from /state", "err", err)
		return nil
	}
	if envelope.Result == nil {
		s.logger.Error("Invalid streamer response from /state", "err", "missing result")
		return nil
	}
	return envelope.Result
}

func (s *Streamer) snapshotState() map[string]any {
	s.snapshotMu.Lock()
	snapshot := s.snapshot
	s.snapshotMu.Unlock()
	if snapshot == nil {
		return map[string]any{"saved": nil}
	}
	return map[string]any{
		"saved": map[string]any{
			"online": snapshot.Online,
			"width":  snapshot.Width,
			"height": snapshot.Height,
		},
	}
}

func (s *Streamer) makeParams() map[string]string {
	params := s.params.GetParams()
	out := make(map[string]string, len(params)+2)
	out["unix"] = s.unixPath
	out["process_name_prefix"] = s.processPrefix
	for key, value := range params {
		out[key] = fmt.Sprint(value)
	}
	return out
}

func (s *Streamer) notify(mask uint8) {
	s.maskMu.Lock()
	s.notifyMask |= mask
	s.maskMu.Unlock()
	s.notifier.Notify()
}

func (s *Streamer) waitMask(ctx context.Context) (uint8, bool) {
	if s.notifier.WaitTimeout(ctx, s.statePoll) {
		s.maskMu.Lock()
		mask := s.notifyMask
		s.notifyMask = 0
		s.maskMu.Unlock()
		if mask == 0 {
			mask = stateStreamer
		}
		return mask, true
	}
	if ctx.Err() != nil {
		return 0, false
	}
	// A notification can arrive just after the timeout.
	s.maskMu.Lock()
	mask := s.notifyMask
	s.notifyMask = 0
	s.maskMu.Unlock()
	if mask != 0 {
		return mask, true
	}
	return stateStreamer, true
}

func selectSnapshotHeaders(headers http.Header) http.Header {
	out := make(http.Header)
	for key, values := range headers {
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "x-ustreamer-") || snapshotHeaderAllow[lower] {
			out[key] = append([]string(nil), values...)
		}
	}
	return out
}

func durationFromSeconds(value float64) time.Duration {
	if value <= 0 {
		return 0
	}
	return time.Duration(value * float64(time.Second))
}
