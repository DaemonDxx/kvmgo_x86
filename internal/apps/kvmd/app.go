// Package kvmd wires the main PiKVM daemon subsystems into the HTTP/WS server.
package kvmd

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/apps/kvmd/info"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
	"github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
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
	keymapPath string
}

// New constructs the daemon from the resolved config.
func New(cfg *config.Section, logger *slog.Logger) (*App, error) {
	return NewWithHid(cfg, logger, nil)
}

// NewWithHid constructs the daemon with an injected HID backend (used by
// tests). When h is nil, the backend is selected from kvmd.hid.type.
func NewWithHid(cfg *config.Section, logger *slog.Logger, h hid.BaseHid) (*App, error) {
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
	keymapPath := ""
	if hidCfg != nil {
		keymapPath = hidCfg.String("keymap")
	}

	auth, err := NewAuthManagerFromConfig(kvmdCfg, logger)
	if err != nil {
		return nil, err
	}

	app := &App{
		cfg:        cfg,
		logger:     logger,
		srv:        htserver.New(auth, logger),
		auth:       auth,
		info:       info.New(cfg),
		hid:        h,
		keymapPath: keymapPath,
	}
	app.registerWebSocket()
	app.registerHIDAPI()
	app.registerAuthAPI()
	app.registerInfoAPI()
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
		Session: func(c *gin.Context) map[string]any {
			return map[string]any{"stream": parseBoolDefault(c.Query("stream"), true)}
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
			return nil
		},
		OnClose: func(ws *htserver.WsSession) {
			a.auth.StopWSSession(ws.Token())
			a.hid.ClearEvents()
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

	states := a.hid.PollState(ctx)
	go func() {
		for state := range states {
			a.srv.Broadcast("hid", state)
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
	return a.srv.Run(ctx, htserver.RunConfig{
		UnixPath:  serverCfg.String("unix"),
		UnixRm:    serverCfg.Bool("unix_rm"),
		UnixMode:  os.FileMode(serverCfg.Int("unix_mode")),
		Heartbeat: time.Duration(serverCfg.Float("heartbeat") * float64(time.Second)),
		Logger:    a.logger,
	})
}

func parseBoolDefault(s string, def bool) bool {
	switch s {
	case "":
		return def
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}
	return def
}
