// Package vnc implements the kvmd-vnc daemon: an RFB server that proxies a
// real VNC client to the PiKVM HID and video subsystems.
package vnc

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/kvmdclient"
	"github.com/pikvm/pikvmgo/internal/network"
	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

const (
	framebufferWidth  = 800
	framebufferHeight = 600
	framebufferName   = "PiKVM"
)

// Config is the resolved VNC server configuration.
type Config struct {
	Host       string
	Port       int
	MaxClients int
	NoDelay    bool

	KeepAlive         bool
	KeepAliveIdle     time.Duration
	KeepAliveInterval time.Duration
	KeepAliveCount    int

	VNCAuthEnabled  bool
	VNCAuthFile     string
	VeNCryptEnabled bool
	TLS             *rfb.TLSOptions

	DesiredFPS  int
	MouseOutput string
	KeymapPath  string
	ScrollRate  int

	MemsinkJPEG memsink.Options
	MemsinkH264 memsink.Options
}

// SharedParams is the desktop state shared by all connected clients. The
// Python server uses it to keep the desktop name and the size of newly
// connected clients up to date.
type SharedParams struct {
	mu     sync.Mutex
	width  uint16
	height uint16
	name   string
}

func newSharedParams() *SharedParams {
	return &SharedParams{width: framebufferWidth, height: framebufferHeight, name: framebufferName}
}

func (p *SharedParams) snapshot() (uint16, uint16, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.width, p.height, p.name
}

func (p *SharedParams) setSize(width, height uint16) {
	p.mu.Lock()
	p.width = width
	p.height = height
	p.mu.Unlock()
}

func (p *SharedParams) setName(name string) {
	p.mu.Lock()
	p.name = name
	p.mu.Unlock()
}

// App is the VNC daemon.
type App struct {
	logger   *slog.Logger
	config   Config
	kvmd     *kvmdclient.Client
	streamer *ustreamer.Client
	shared   *SharedParams
	sources  []frameSource
}

// New builds the VNC application from the resolved configuration.
func New(cfg *config.Section, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg == nil {
		return nil, fmt.Errorf("missing configuration")
	}
	vncCfg := cfg.Section("vnc")
	if vncCfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "vnc")
	}
	serverCfg := vncCfg.Section("server")
	if serverCfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "vnc.server")
	}

	appConfig := Config{
		Host:        serverCfg.String("host"),
		Port:        serverCfg.Int("port"),
		MaxClients:  serverCfg.Int("max_clients"),
		NoDelay:     serverCfg.Bool("no_delay"),
		DesiredFPS:  vncCfg.Int("desired_fps"),
		MouseOutput: vncCfg.String("mouse_output"),
		KeymapPath:  vncCfg.String("keymap"),
		ScrollRate:  vncCfg.Int("scroll_rate"),
	}
	if memsinkCfg := vncCfg.Section("memsink"); memsinkCfg != nil {
		appConfig.MemsinkJPEG = readMemsinkOptions(memsinkCfg.Section("jpeg"))
		appConfig.MemsinkH264 = readMemsinkOptions(memsinkCfg.Section("h264"))
	}
	if keepaliveCfg := serverCfg.Section("keepalive"); keepaliveCfg != nil {
		appConfig.KeepAlive = keepaliveCfg.Bool("enabled")
		appConfig.KeepAliveIdle = time.Duration(keepaliveCfg.Int("idle")) * time.Second
		appConfig.KeepAliveInterval = time.Duration(keepaliveCfg.Int("interval")) * time.Second
		appConfig.KeepAliveCount = keepaliveCfg.Int("count")
	}
	if authCfg := vncCfg.Section("auth"); authCfg != nil {
		if vncauthCfg := authCfg.Section("vncauth"); vncauthCfg != nil {
			appConfig.VNCAuthEnabled = vncauthCfg.Bool("enabled")
			appConfig.VNCAuthFile = vncauthCfg.String("file")
		}
		if vencryptCfg := authCfg.Section("vencrypt"); vencryptCfg != nil {
			appConfig.VeNCryptEnabled = vencryptCfg.Bool("enabled")
		}
	}

	if tlsCfg := serverCfg.Section("tls"); tlsCfg != nil {
		certPath, keyPath := "", ""
		if x509Cfg := tlsCfg.Section("x509"); x509Cfg != nil {
			certPath = x509Cfg.String("cert")
			keyPath = x509Cfg.String("key")
		}
		if certPath != "" {
			if keyPath == "" {
				keyPath = certPath
			}
			certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
			if err != nil {
				logger.Warn("TLS is disabled: can't load certificate", "err", err)
			} else {
				suites, unknown := rfb.ParseCipherSuites(tlsCfg.String("ciphers"))
				for _, token := range unknown {
					logger.Warn("ignoring unknown TLS cipher", "cipher", token)
				}
				appConfig.TLS = &rfb.TLSOptions{
					Certificate:  certificate,
					CipherSuites: suites,
					Timeout:      time.Duration(tlsCfg.Float("timeout") * float64(time.Second)),
				}
				if appConfig.VeNCryptEnabled {
					logger.Warn("VeNCrypt TLS* variants use the X.509 certificate; anonymous TLS is not supported")
				}
			}
		}
	}

	app := &App{
		logger:   logger,
		config:   appConfig,
		kvmd:     kvmdclient.NewFromConfig(cfg, "-VNC"),
		streamer: ustreamer.NewFromConfig(cfg, "-VNC"),
		shared:   newSharedParams(),
	}
	// The order matches the Python daemon: H264 memsink, JPEG memsink, then
	// the HTTP ustreamer stream.
	if appConfig.MemsinkH264.Obj != "" {
		app.sources = append(app.sources, &memsinkSource{opts: appConfig.MemsinkH264, format: ustreamer.FormatH264})
	}
	if appConfig.MemsinkJPEG.Obj != "" {
		app.sources = append(app.sources, &memsinkSource{opts: appConfig.MemsinkJPEG, format: ustreamer.FormatJPEG})
	}
	app.sources = append(app.sources, &httpSource{client: app.streamer})
	return app, nil
}

func readMemsinkOptions(cfg *config.Section) memsink.Options {
	if cfg == nil {
		return memsink.Options{}
	}
	return memsink.Options{
		Obj:            cfg.String("sink"),
		LockTimeout:    time.Duration(cfg.Float("lock_timeout") * float64(time.Second)),
		WaitTimeout:    time.Duration(cfg.Float("wait_timeout") * float64(time.Second)),
		DropSameFrames: time.Duration(cfg.Float("drop_same_frames") * float64(time.Second)),
	}
}

// Close releases idle kvmd and ustreamer connections.
func (a *App) Close() {
	if a.kvmd != nil {
		a.kvmd.Close()
	}
	if a.streamer != nil {
		a.streamer.Close()
	}
}

// Run listens on the configured address and serves VNC clients until ctx is
// cancelled.
func (a *App) Run(ctx context.Context) error {
	return a.newNetworkServer().Run(ctx, a.handleClient)
}

// Serve serves VNC clients on an existing listener. It is used by tests and
// by callers that need the actual port.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	return a.newNetworkServer().Serve(ctx, ln, a.handleClient)
}

func (a *App) newNetworkServer() *network.Server {
	return network.NewServer(network.ServerConfig{
		Host:              a.config.Host,
		Port:              a.config.Port,
		MaxClients:        a.config.MaxClients,
		NoDelay:           a.config.NoDelay,
		KeepAlive:         a.config.KeepAlive,
		KeepAliveIdle:     a.config.KeepAliveIdle,
		KeepAliveInterval: a.config.KeepAliveInterval,
		KeepAliveCount:    a.config.KeepAliveCount,
		Logger:            a.logger,
	})
}

func (a *App) rfbOptions(security rfb.SecurityOptions) rfb.Options {
	width, height, name := a.shared.snapshot()
	return rfb.Options{
		Width:       width,
		Height:      height,
		Name:        name,
		PixelFormat: rfb.DefaultPixelFormat(),
		Security:    security,
	}
}
