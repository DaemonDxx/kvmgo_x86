package media

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/common"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/logging"
)

// Run executes kvmd-media and returns a process exit code.
func Run(args []string) int {
	logging.Init(0)
	logger := logging.Get()

	fs := flag.NewFlagSet("kvmd-media", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: kvmd-media [options]")
		fmt.Fprintln(fs.Output(), "Options:")
		fs.PrintDefaults()
	}

	cf := common.NewConfigFlags()
	common.AddConfigFlags(fs, cf)
	runFlag := fs.Bool("run", false, "Run the service")
	showHelp := fs.Bool("help", false, "Show help")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showHelp {
		fs.Usage()
		return 0
	}

	cfg, err := cf.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "kvmd-media:", err)
		return 1
	}

	if cf.DumpConfig || cf.DumpChanges {
		out, err := config.Dump(cfg, cf.DumpChanges)
		if err != nil {
			fmt.Fprintln(os.Stderr, "kvmd-media:", err)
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
	app, err := New(cfg, logger)
	if err != nil {
		logger.Error("can't initialize kvmd-media", "err", err)
		return 1
	}

	serverCfg := cfg.Section("media").Section("server")
	if serverCfg == nil {
		logger.Error("missing media.server section")
		return 1
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := app.Serve(ctx, htserver.RunConfig{
		UnixPath:        serverCfg.String("unix"),
		UnixRm:          serverCfg.Bool("unix_rm"),
		UnixMode:        os.FileMode(serverCfg.Int("unix_mode")),
		Heartbeat:       time.Duration(serverCfg.Float("heartbeat") * float64(time.Second)),
		AccessLogFormat: serverCfg.String("access_log_format"),
		Logger:          logger,
	}); err != nil {
		logger.Error("server error", "err", err)
		return 1
	}
	logger.Info("stopped")
	return 0
}
