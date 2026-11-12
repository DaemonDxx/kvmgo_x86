// Command kvmd is the main PiKVM daemon (Go reimplementation).
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/logging"
	"github.com/pikvm/pikvmgo/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	logging.Init(0)
	logger := logging.Get()

	fs := flag.NewFlagSet("kvmd", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	mainConfig := fs.String("main-config", "/usr/lib/kvmd/main.yaml", "Set the main default config")
	legacyAuth := fs.String("legacy-auth-config", "/etc/kvmd/auth.yaml", "Set the legacy auth config (don't use it)")
	overrideDir := fs.String("override-dir", "/etc/kvmd/override.d", "Set the override.d directory")
	overrideConfig := fs.String("override-config", "/etc/kvmd/override.yaml", "Set the override config")
	dumpConfig := fs.Bool("m", false, "View current configuration (include all overrides)")
	dumpChanges := fs.Bool("M", false, "Show only changed configuration fields")
	runFlag := fs.Bool("run", false, "Run the service")
	showHelp := fs.Bool("help", false, "Show help")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showHelp {
		fs.Usage()
		return 0
	}

	paths := config.Paths{
		Main:        *mainConfig,
		LegacyAuth:  *legacyAuth,
		OverrideDir: *overrideDir,
		Override:    *overrideConfig,
	}

	main, override, err := config.LoadRaw(paths)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kvmd:", err)
		return 1
	}
	cfg, err := config.Make(main, override, config.MakeScheme())
	if err != nil {
		fmt.Fprintln(os.Stderr, "kvmd:", err)
		return 1
	}

	if *dumpConfig || *dumpChanges {
		out, err := config.Dump(cfg, *dumpChanges)
		if err != nil {
			fmt.Fprintln(os.Stderr, "kvmd:", err)
			return 1
		}
		fmt.Print(out)
		return 0
	}

	if !*runFlag {
		fmt.Fprintln(os.Stderr, "To prevent accidental startup, you must specify the --run option to start.")
		fmt.Fprintln(os.Stderr, "Try the --help option to find out what this service does.")
		fmt.Fprintln(os.Stderr, "Make sure you understand exactly what you are doing!")
		return 1
	}

	return serve(cfg, logger)
}

func serve(cfg *config.Section, logger *slog.Logger) int {
	gin.SetMode(gin.ReleaseMode)

	major, minor, err := version.Parts()
	if err != nil {
		logger.Error("invalid version", "err", err)
		return 1
	}

	srv := htserver.New(nil, logger)
	srv.AddWS(htserver.WsOptions{
		Path: "/ws",
		Session: func(c *gin.Context) map[string]any {
			return map[string]any{"stream": parseBoolDefault(c.Query("stream"), true)}
		},
		OnOpen: func(ws *htserver.WsSession) error {
			return ws.SendEvent("loop", map[string]any{
				"version": map[string]any{"major": major, "minor": minor},
			})
		},
	})
	srv.AddWSText("ping", func(ws *htserver.WsSession, _ map[string]any) error {
		return ws.SendEvent("pong", map[string]any{})
	})

	serverCfg := cfg.Section("kvmd").Section("server")
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	runCfg := htserver.RunConfig{
		UnixPath:  serverCfg.String("unix"),
		UnixRm:    serverCfg.Bool("unix_rm"),
		UnixMode:  os.FileMode(serverCfg.Int("unix_mode")),
		Heartbeat: time.Duration(serverCfg.Float("heartbeat") * float64(time.Second)),
		Logger:    logger,
	}
	if err := srv.Run(ctx, runCfg); err != nil {
		logger.Error("server error", "err", err)
		return 1
	}
	logger.Info("stopped")
	return 0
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
