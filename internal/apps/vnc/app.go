// Package vnc implements the kvmd-vnc daemon: an RFB server that proxies a
// real VNC client to the PiKVM HID and video subsystems.
package vnc

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/kvmdclient"
	"github.com/pikvm/pikvmgo/internal/network"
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
}

// App is the VNC daemon.
type App struct {
	logger *slog.Logger
	config Config
	kvmd   *kvmdclient.Client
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
		Host:       serverCfg.String("host"),
		Port:       serverCfg.Int("port"),
		MaxClients: serverCfg.Int("max_clients"),
		NoDelay:    serverCfg.Bool("no_delay"),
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

	return &App{
		logger: logger,
		config: appConfig,
		kvmd:   kvmdclient.NewFromConfig(cfg, "-VNC"),
	}, nil
}

// Close releases idle kvmd connections.
func (a *App) Close() {
	if a.kvmd != nil {
		a.kvmd.Close()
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
	return rfb.Options{
		Width:       framebufferWidth,
		Height:      framebufferHeight,
		Name:        framebufferName,
		PixelFormat: rfb.DefaultPixelFormat(),
		Security:    security,
	}
}
