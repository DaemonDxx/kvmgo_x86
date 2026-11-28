package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// Paths holds configuration file locations.
type Paths struct {
	Main        string
	LegacyAuth  string
	OverrideDir string
	Override    string
}

// DefaultPaths mirrors kvmd/apps/__init__.py defaults.
func DefaultPaths() Paths {
	return Paths{
		Main:        "/usr/lib/kvmd/main.yaml",
		LegacyAuth:  "/etc/kvmd/auth.yaml",
		OverrideDir: "/etc/kvmd/override.d",
		Override:    "/etc/kvmd/override.yaml",
	}
}

// LoadFile reads a YAML file into a string-keyed map.
func LoadFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid YAML in the file %q: %w", path, err)
	}
	if raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("top-level of the file %q must be a dictionary", path)
	}
	return m, nil
}

// ListYAMLDir returns all regular files (and symlinks) in dir, sorted.
// Like Python's listed_yaml_dir, it does not filter by extension for
// backward compatibility.
func ListYAMLDir(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	paths := make([]string, 0, len(names))
	for _, name := range names {
		p := filepath.Join(dir, name)
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if info.Mode().IsRegular() {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// LoadRaw assembles the main and override maps following kvmd precedence:
// main and main.d (defaults) <- legacy auth <- override.d/* <- override.yaml.
func LoadRaw(paths Paths) (map[string]any, map[string]any, error) {
	main, err := LoadFile(paths.Main)
	if err != nil {
		return nil, nil, fmt.Errorf("can't read config file %q: %w", paths.Main, err)
	}
	defaults, err := ListYAMLDir(filepath.Join(filepath.Dir(paths.Main), "main.d"))
	if err != nil && !os.IsNotExist(err) {
		return nil, nil, fmt.Errorf("can't list image defaults: %w", err)
	}
	for _, path := range defaults {
		fragment, err := LoadFile(path)
		if err != nil {
			return nil, nil, fmt.Errorf("can't read image defaults %q: %w", path, err)
		}
		Merge(main, fragment)
	}

	override := map[string]any{}

	if paths.LegacyAuth != "" {
		if fi, err := os.Stat(paths.LegacyAuth); err == nil && (fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0) {
			legacy, err := LoadFile(paths.LegacyAuth)
			if err != nil {
				return nil, nil, fmt.Errorf("can't read config file %q: %w", paths.LegacyAuth, err)
			}
			Merge(override, map[string]any{"kvmd": map[string]any{"auth": legacy}})
		}
	}

	if paths.OverrideDir != "" {
		files, err := ListYAMLDir(paths.OverrideDir)
		if err == nil {
			for _, p := range files {
				part, err := LoadFile(p)
				if err != nil {
					return nil, nil, fmt.Errorf("can't read config file %q: %w", p, err)
				}
				Merge(override, part)
			}
		}
	}

	if paths.Override != "" {
		if _, err := os.Stat(paths.Override); err == nil {
			ov, err := LoadFile(paths.Override)
			if err != nil {
				return nil, nil, fmt.Errorf("can't read config file %q: %w", paths.Override, err)
			}
			Merge(override, ov)
		}
	}

	return main, override, nil
}
