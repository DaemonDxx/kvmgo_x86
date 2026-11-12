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

	"github.com/pikvm/pikvmgo/internal/apps/kvmd"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/logging"
	atxregistry "github.com/pikvm/pikvmgo/internal/plugins/atx/registry"
	authregistry "github.com/pikvm/pikvmgo/internal/plugins/auth/registry"
	hidregistry "github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
	msdregistry "github.com/pikvm/pikvmgo/internal/plugins/msd/registry"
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
	config.PatchRaw(main)
	config.PatchRaw(override)

	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, override, scheme, pluginOptions); err != nil {
		fmt.Fprintln(os.Stderr, "kvmd:", err)
		return 1
	}
	cfg, err := config.Make(main, override, scheme)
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

func pluginOptions(section, name string) (config.Scheme, error) {
	switch section {
	case "auth":
		return authregistry.Options(section, name)
	case "hid":
		return hidregistry.Options(section, name)
	case "atx":
		return atxregistry.Options(section, name)
	case "msd":
		return msdregistry.Options(section, name)
	default:
		return nil, fmt.Errorf("Unknown plugin '%s/%s'", section, name)
	}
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
