// Package common holds shared configuration and CLI plumbing for kvmd
// companion commands.
package common

import (
	"flag"
	"fmt"

	"github.com/pikvm/pikvmgo/internal/config"
	atxregistry "github.com/pikvm/pikvmgo/internal/plugins/atx/registry"
	authregistry "github.com/pikvm/pikvmgo/internal/plugins/auth/registry"
	hidregistry "github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
	msdregistry "github.com/pikvm/pikvmgo/internal/plugins/msd/registry"
)

// ConfigFlags is the common set of config-related command line flags.
type ConfigFlags struct {
	Paths       config.Paths
	DumpConfig  bool
	DumpChanges bool
}

// NewConfigFlags returns flags initialized with the standard config paths.
func NewConfigFlags() *ConfigFlags {
	return &ConfigFlags{Paths: config.DefaultPaths()}
}

// AddConfigFlags registers the common flags on fs. The same ConfigFlags may be
// registered on several flag sets (for example, before and after a subcommand).
func AddConfigFlags(fs *flag.FlagSet, cf *ConfigFlags) {
	fs.StringVar(&cf.Paths.Main, "main-config", cf.Paths.Main, "Set the main default config")
	fs.StringVar(&cf.Paths.LegacyAuth, "legacy-auth-config", cf.Paths.LegacyAuth, "Set the legacy auth config (don't use it)")
	fs.StringVar(&cf.Paths.OverrideDir, "override-dir", cf.Paths.OverrideDir, "Set the override.d directory")
	fs.StringVar(&cf.Paths.Override, "override-config", cf.Paths.Override, "Set the override config")
	fs.BoolVar(&cf.DumpConfig, "m", cf.DumpConfig, "View current configuration (include all overrides)")
	fs.BoolVar(&cf.DumpConfig, "dump-config", cf.DumpConfig, "View current configuration (include all overrides)")
	fs.BoolVar(&cf.DumpChanges, "M", cf.DumpChanges, "Show only changed configuration fields")
	fs.BoolVar(&cf.DumpChanges, "dump-config-changes", cf.DumpChanges, "Show only changed configuration fields")
}

// Load resolves the configuration with all raw and dynamic patches applied.
// By default no plugin sections are patched; pass config.LoadFlags for the
// sections the command needs (Python's load_auth/load_hid/...). Dumps (-m/-M)
// always patch everything, like Python's load_all=dump_only.
func (cf *ConfigFlags) Load(flags ...config.LoadFlags) (*config.Section, error) {
	main, override, err := config.LoadRaw(cf.Paths)
	if err != nil {
		return nil, err
	}
	config.PatchRaw(main)
	config.PatchRaw(override)

	opts := config.LoadFlags{}
	if len(flags) > 0 {
		opts = flags[0]
	}
	if cf.DumpConfig || cf.DumpChanges {
		opts = config.LoadAll()
	}

	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, override, scheme, PluginOptions, opts); err != nil {
		return nil, err
	}
	return config.Make(main, override, scheme)
}

// ParseFlagsAndArgs parses flags allowing them to appear after positional
// arguments, which Go's flag package does not support on its own.
func ParseFlagsAndArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// PluginOptions returns the dynamic option schema for a plugin type.
func PluginOptions(section, name string) (config.Scheme, error) {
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
