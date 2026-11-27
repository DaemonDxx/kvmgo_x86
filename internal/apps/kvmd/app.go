// Package kvmd wires the main PiKVM daemon subsystems into the HTTP/WS server.
package kvmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/aiotools"
	"github.com/pikvm/pikvmgo/internal/apps/kvmd/info"
	"github.com/pikvm/pikvmgo/internal/apps/kvmd/streamer"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/plugins/atx"
	atxregistry "github.com/pikvm/pikvmgo/internal/plugins/atx/registry"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
	"github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
	"github.com/pikvm/pikvmgo/internal/plugins/msd"
	msdregistry "github.com/pikvm/pikvmgo/internal/plugins/msd/registry"
	"github.com/pikvm/pikvmgo/internal/validators"
	"github.com/pikvm/pikvmgo/internal/version"
)

// App is the main kvmd application.
type App struct {
	cfg        *config.Section
	logger     *slog.Logger
	srv        *htserver.Server
	auth       *AuthManager
	info       *info.InfoManager
	hid        hid.BaseHid
	atx        atx.BaseAtx
	msd        msd.BaseMsd
	streamer   *streamer.Streamer
	snapshoter *Snapshoter
	logReader  *LogReader
	keymapPath string

	streamForever    bool
	streamerNotifier *aiotools.Notifier

	streamerMu        sync.Mutex
	newStreamerParams map[string]any
	resetStreamer     bool
}

// New constructs the daemon from the resolved config.
func New(cfg *config.Section, logger *slog.Logger) (*App, error) {
	return NewWithHid(cfg, logger, nil)
}

// NewWithHid constructs the daemon with an injected HID backend (used by
// tests). When h is nil, the backend is selected from kvmd.hid.type.
func NewWithHid(cfg *config.Section, logger *slog.Logger, h hid.BaseHid) (*App, error) {
	return NewWithStreamer(cfg, logger, h, nil)
}

// NewWithStreamer constructs the daemon with an injected streamer (used by
// tests). When st is nil, the streamer is built from the configuration.
func NewWithStreamer(cfg *config.Section, logger *slog.Logger, h hid.BaseHid, st *streamer.Streamer) (*App, error) {
	return NewWithAtx(cfg, logger, h, st, nil)
}

// NewWithAtx constructs the daemon with an injected ATX backend (used by
// tests). When ax is nil, the backend is selected from kvmd.atx.type.
func NewWithAtx(
	cfg *config.Section,
	logger *slog.Logger,
	h hid.BaseHid,
	st *streamer.Streamer,
	ax atx.BaseAtx,
) (*App, error) {
	return NewWithPlugins(cfg, logger, h, st, ax, nil)
}

// NewWithPlugins constructs the daemon with injected ATX and MSD backends
// (used by tests). Nil backends are selected from kvmd.atx.type and
// kvmd.msd.type.
func NewWithPlugins(
	cfg *config.Section,
	logger *slog.Logger,
	h hid.BaseHid,
	st *streamer.Streamer,
	ax atx.BaseAtx,
	md msd.BaseMsd,
) (*App, error) {
	return NewWithLogReader(cfg, logger, h, st, ax, md, nil)
}

// NewWithLogReader constructs the daemon with an injected log reader (used by
// tests). When lr is nil, it is built according to kvmd.log_reader.enabled.
func NewWithLogReader(
	cfg *config.Section,
	logger *slog.Logger,
	h hid.BaseHid,
	st *streamer.Streamer,
	ax atx.BaseAtx,
	md msd.BaseMsd,
	lr *LogReader,
) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}
	gin.SetMode(gin.ReleaseMode)
	kvmdCfg := cfg.Section("kvmd")
	if kvmdCfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "kvmd")
	}
	hidCfg := kvmdCfg.Section("hid")
	if h == nil {
		var err error
		h, err = registry.New(hidCfg, logger)
		if err != nil {
			return nil, err
		}
	}
	if ax == nil {
		var err error
		ax, err = atxregistry.New(kvmdCfg.Section("atx"), logger)
		if err != nil {
			return nil, err
		}
	}
	if md == nil {
		var err error
		md, err = msdregistry.New(kvmdCfg.Section("msd"), logger)
		if err != nil {
			return nil, err
		}
	}
	keymapPath := ""
	if hidCfg != nil {
		keymapPath = hidCfg.String("keymap")
	}

	auth, err := NewAuthManagerFromConfig(kvmdCfg, logger)
	if err != nil {
		return nil, err
	}
	if st == nil {
		st, err = streamer.NewFromConfig(cfg, logger)
		if err != nil {
			return nil, err
		}
	}

	streamForever := false
	if streamerCfg := kvmdCfg.Section("streamer"); streamerCfg != nil {
		streamForever = streamerCfg.Bool("forever")
	}

	if lr == nil {
		logReaderCfg := kvmdCfg.Section("log_reader")
		if logReaderCfg == nil || logReaderCfg.Bool("enabled") {
			lr = NewLogReader()
			if logReaderCfg != nil {
				lr.s6Dir = logReaderCfg.String("s6_dir")
			}
		}
	}

	app := &App{
		cfg:               cfg,
		logger:            logger,
		srv:               htserver.New(auth, logger),
		auth:              auth,
		info:              info.New(cfg),
		hid:               h,
		atx:               ax,
		msd:               md,
		streamer:          st,
		snapshoter:        NewSnapshoterFromConfig(cfg, h, st, logger),
		logReader:         lr,
		keymapPath:        keymapPath,
		streamForever:     streamForever,
		streamerNotifier:  aiotools.NewNotifier(),
		newStreamerParams: map[string]any{},
	}
	app.registerWebSocket()
	app.registerHIDAPI()
	app.registerATXAPI()
	app.registerMSDAPI()
	app.registerAuthAPI()
	app.registerInfoAPI()
	app.registerStreamerAPI()
	app.registerLogAPI()
	app.registerExportAPI()
	return app, nil
}

func (a *App) registerInfoAPI() {
	newInfoApi(a.info).register(a.srv)
}

// Server exposes the HTTP/WS server (for tests and advanced wiring).
func (a *App) Server() *htserver.Server { return a.srv }

func (a *App) registerWebSocket() {
	major, minor, err := version.Parts()
	if err != nil {
		major, minor = 0, 0
	}
	a.srv.AddWS(htserver.WsOptions{
		Path: "/ws",
		Validate: func(c *gin.Context) error {
			// Python validates ?stream= before the upgrade and answers 400.
			if value, ok := c.GetQuery("stream"); ok {
				if _, err := validators.Bool(value); err != nil {
					return err
				}
			}
			return nil
		},
		Session: func(c *gin.Context) map[string]any {
			stream := true
			if value, ok := c.GetQuery("stream"); ok {
				if parsed, err := validators.Bool(value); err == nil {
					stream = parsed.(bool)
				}
			}
			return map[string]any{"stream": stream}
		},
		OnOpen: func(ws *htserver.WsSession) error {
			a.auth.StartWSSession(ws.Token())
			a.hid.ClearEvents()
			if err := ws.SendEvent("loop", map[string]any{
				"version": map[string]any{"major": major, "minor": minor},
			}); err != nil {
				return err
			}
			if err := ws.SendEvent("hid", a.hid.GetState()); err != nil {
				return err
			}
			keymaps := a.keymapsState()
			if err := ws.SendEvent("hid_keymaps", keymaps); err != nil {
				return err
			}
			if err := ws.SendEvent("info", a.info.GetState(nil)); err != nil {
				return err
			}
			a.info.TriggerState()
			a.atx.TriggerState()
			a.msd.TriggerState()
			a.streamer.TriggerState()
			a.streamerNotifier.Notify()
			return nil
		},
		OnClose: func(ws *htserver.WsSession) {
			a.auth.StopWSSession(ws.Token())
			a.hid.ClearEvents()
			a.streamerNotifier.Notify()
		},
	})
	a.srv.AddWSText("ping", func(ws *htserver.WsSession, _ map[string]any) error {
		return ws.SendEvent("pong", map[string]any{})
	})
}

// Run starts HID subsystems and serves until ctx is cancelled.
func (a *App) Run(ctx context.Context) error {
	if err := a.auth.Sysprep(); err != nil {
		return err
	}
	defer a.auth.Cleanup()
	if err := a.hid.Start(ctx); err != nil {
		return err
	}
	defer a.hid.Cleanup()
	if err := a.atx.Start(ctx); err != nil {
		return err
	}
	defer a.atx.Cleanup()
	if err := a.msd.Start(ctx); err != nil {
		return err
	}
	defer a.msd.Cleanup()

	streamCtx, streamCancel := context.WithCancel(ctx)
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		a.streamController(streamCtx)
	}()
	go func() {
		for state := range a.streamer.PollState(streamCtx) {
			a.srv.Broadcast("streamer", state)
		}
	}()
	defer func() {
		streamCancel()
		<-streamDone
		a.streamer.Cleanup()
	}()

	snapshotCtx, snapshotCancel := context.WithCancel(ctx)
	snapshotDone := make(chan struct{})
	go func() {
		defer close(snapshotDone)
		a.snapshoter.Run(snapshotCtx, func() bool { return a.streamClients() > 0 }, a.streamerNotifier)
	}()
	defer func() {
		snapshotCancel()
		<-snapshotDone
	}()

	states := a.hid.PollState(ctx)
	go func() {
		for state := range states {
			a.srv.Broadcast("hid", state)
		}
	}()

	atxStates := a.atx.PollState(ctx)
	go func() {
		for state := range atxStates {
			a.srv.Broadcast("atx", state)
		}
	}()

	msdStates := a.msd.PollState(ctx)
	go func() {
		for state := range msdStates {
			a.srv.Broadcast("msd", state)
		}
	}()

	pollCtx, pollCancel := context.WithCancel(ctx)
	defer pollCancel()
	go func() {
		for state := range a.info.PollState(pollCtx) {
			a.srv.Broadcast("info", state)
		}
	}()

	serverCfg := a.cfg.Section("kvmd").Section("server")
	err := a.srv.Run(ctx, htserver.RunConfig{
		UnixPath:        serverCfg.String("unix"),
		UnixRm:          serverCfg.Bool("unix_rm"),
		UnixMode:        os.FileMode(serverCfg.Int("unix_mode")),
		Heartbeat:       time.Duration(serverCfg.Float("heartbeat") * float64(time.Second)),
		AccessLogFormat: serverCfg.String("access_log_format"),
		Logger:          a.logger,
	})
	// Python's _on_shutdown closes every websocket before subsystem cleanup.
	// http.Server.Shutdown does not track hijacked connections, so do it here.
	a.srv.CloseSessions()
	a.srv.WaitSessions(2 * time.Second)
	return err
}

// streamController starts and stops ustreamer according to websocket clients,
// kvmd.streamer.forever and the periodic snapshoter, and applies deferred
// parameter changes.
func (a *App) streamController(ctx context.Context) {
	prev := false
	for {
		clients := a.streamClients()
		a.srv.Broadcast("clients", map[string]any{"count": clients})

		cur := clients > 0 || a.snapshoter.Snapshoting() || a.streamForever
		switch {
		case !prev && cur:
			a.streamer.EnsureStart()
		case prev && !cur:
			a.streamer.EnsureStop()
		}
		prev = cur

		if a.hasNewStreamerParams() {
			// Python's controller waits for one second of quiet before
			// applying accumulated params, so a burst of set_params requests
			// (e.g. dragging the quality slider) causes a single restart.
			if a.streamerNotifier.WaitTimeout(ctx, time.Second) {
				continue
			}
			if ctx.Err() != nil {
				return
			}
			a.streamer.SetParams(a.takeNewStreamerParams())
			a.setResetStreamer(true)
		}
		if a.takeResetStreamer() {
			a.streamer.EnsureRestart()
		}

		if !a.streamerNotifier.Wait(ctx) {
			return
		}
	}
}

func (a *App) streamClients() int {
	count := 0
	for _, ws := range a.srv.Sessions() {
		stream, _ := ws.Kwargs()["stream"].(bool)
		if stream {
			count++
		}
	}
	return count
}

func (a *App) addNewStreamerParams(params map[string]any) {
	a.streamerMu.Lock()
	for key, value := range params {
		a.newStreamerParams[key] = value
	}
	a.streamerMu.Unlock()
	a.streamerNotifier.Notify()
}

func (a *App) hasNewStreamerParams() bool {
	a.streamerMu.Lock()
	defer a.streamerMu.Unlock()
	return len(a.newStreamerParams) > 0
}

func (a *App) takeNewStreamerParams() map[string]any {
	a.streamerMu.Lock()
	defer a.streamerMu.Unlock()
	params := a.newStreamerParams
	a.newStreamerParams = map[string]any{}
	return params
}

func (a *App) setResetStreamer(reset bool) {
	a.streamerMu.Lock()
	a.resetStreamer = reset
	a.streamerMu.Unlock()
}

func (a *App) takeResetStreamer() bool {
	a.streamerMu.Lock()
	defer a.streamerMu.Unlock()
	reset := a.resetStreamer
	a.resetStreamer = false
	return reset
}

func (a *App) requestStreamerReset() {
	a.streamerMu.Lock()
	a.resetStreamer = true
	a.streamerMu.Unlock()
	a.streamerNotifier.Notify()
}
