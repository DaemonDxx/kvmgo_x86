package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/pikvm/pikvmgo/internal/apps/common"
	"github.com/pikvm/pikvmgo/internal/apps/kvmd"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/logging"
)

func runDaemon(args []string) int {
	logging.Init(0)
	logger := logging.Get()

	fs := flag.NewFlagSet("kvmd", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: kvmd [options] [command]")
		fmt.Fprintln(fs.Output(), "Commands: htpasswd, totp, override, media")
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

	cfg, err := cf.Load(config.LoadAll())
	if err != nil {
		fmt.Fprintln(os.Stderr, "kvmd:", err)
		return 1
	}

	if cf.DumpConfig || cf.DumpChanges {
		out, err := config.Dump(cfg, cf.DumpChanges)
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
	application, err := kvmd.New(cfg, logger)
	if err != nil {
		logger.Info("can't initialize kvmd", "err", err)
		return 1
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := application.Run(ctx); err != nil {
		logger.Info("server error", "err", err)
		return 1
	}
	logger.Info("stopped")
	return 0
}
