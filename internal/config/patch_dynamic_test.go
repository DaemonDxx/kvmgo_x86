package config_test

import (
	"strings"
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
)

func TestPatchDynamicHIDOptions(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
		},
	}
	scheme := config.MakeScheme()

	changed, err := config.PatchDynamic(main, nil, scheme, registry.Options)
	if err != nil {
		t.Fatalf("PatchDynamic() error: %v", err)
	}
	if !changed {
		t.Fatal("PatchDynamic() must report a scheme change")
	}

	cfg, err := config.Make(main, nil, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	hid := cfg.Section("kvmd").Section("hid")
	if got := hid.String("device"); got != "/dev/kvmd-hid" {
		t.Fatalf("device = %q", got)
	}
	if got := hid.Int("speed"); got != 9600 {
		t.Fatalf("speed = %d", got)
	}
	if got := hid.Float("read_timeout"); got != 0.3 {
		t.Fatalf("read_timeout = %v", got)
	}
	if got := hid.Section("jiggler").Int("interval"); got != 60 {
		t.Fatalf("jiggler.interval = %d", got)
	}
}

func TestPatchDynamicUsesOverrideType(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "otg"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
		},
	}
	override := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
		},
	}
	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, override, scheme, registry.Options); err != nil {
		t.Fatalf("PatchDynamic() error: %v", err)
	}
	cfg, err := config.Make(main, override, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	hid := cfg.Section("kvmd").Section("hid")
	if got := hid.String("type"); got != "ch9329" {
		t.Fatalf("type = %q", got)
	}
	if got := hid.String("device"); got != "/dev/kvmd-hid" {
		t.Fatalf("device = %q", got)
	}
}

func TestPatchDynamicUnknownPlugin(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "does-not-exist"},
		},
	}
	_, err := config.PatchDynamic(main, nil, config.MakeScheme(), registry.Options)
	if err == nil || !strings.Contains(err.Error(), "Unknown plugin 'hid/does-not-exist'") {
		t.Fatalf("PatchDynamic() error = %v", err)
	}
}
