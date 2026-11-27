package config_test

import (
	"strings"
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
	atxregistry "github.com/pikvm/pikvmgo/internal/plugins/atx/registry"
	authregistry "github.com/pikvm/pikvmgo/internal/plugins/auth/registry"
	hidregistry "github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
	msdregistry "github.com/pikvm/pikvmgo/internal/plugins/msd/registry"
)

func testProvider(section, name string) (config.Scheme, error) {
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
		return nil, &unknownPluginError{section: section, name: name}
	}
}

type unknownPluginError struct {
	section string
	name    string
}

func (e *unknownPluginError) Error() string {
	return "Unknown plugin '" + e.section + "/" + e.name + "'"
}

func TestPatchDynamicAuthOptions(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
			"auth": map[string]any{
				"internal": map[string]any{"type": "htpasswd"},
				"external": map[string]any{"type": "forbidden"},
			},
		},
	}
	scheme := config.MakeScheme()
	changed, err := config.PatchDynamic(main, nil, scheme, testProvider)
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
	auth := cfg.Section("kvmd").Section("auth")
	if got := auth.Section("internal").String("file"); got != "/etc/kvmd/htpasswd" {
		t.Fatalf("internal.file = %q", got)
	}
	if auth.Section("external").Has("file") {
		t.Fatal("forbidden external backend must not add htpasswd options")
	}
}

func TestPatchDynamicAuthUsesOverrideType(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
			"auth": map[string]any{
				"internal": map[string]any{"type": "htpasswd"},
			},
		},
	}
	override := map[string]any{
		"kvmd": map[string]any{
			"auth": map[string]any{
				"internal": map[string]any{"file": "/tmp/custom-htpasswd"},
				"external": map[string]any{"type": "forbidden"},
			},
		},
	}
	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, override, scheme, testProvider); err != nil {
		t.Fatalf("PatchDynamic() error: %v", err)
	}
	cfg, err := config.Make(main, override, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	auth := cfg.Section("kvmd").Section("auth")
	if got := auth.Section("internal").String("file"); got != "/tmp/custom-htpasswd" {
		t.Fatalf("internal.file = %q", got)
	}
	if got := auth.Section("external").String("type"); got != "forbidden" {
		t.Fatalf("external.type = %q", got)
	}
}

func TestPatchDynamicHIDOptions(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
		},
	}
	scheme := config.MakeScheme()

	changed, err := config.PatchDynamic(main, nil, scheme, testProvider)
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
	if _, err := config.PatchDynamic(main, override, scheme, testProvider); err != nil {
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

func TestPatchDynamicATXOptions(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "gpio"},
			"msd": map[string]any{"type": "disabled"},
		},
	}
	scheme := config.MakeScheme()

	changed, err := config.PatchDynamic(main, nil, scheme, testProvider)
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
	atx := cfg.Section("kvmd").Section("atx")
	if got := atx.String("device"); got != "/dev/kvmd-gpio" {
		t.Fatalf("device = %q", got)
	}
	if got := atx.Int("power_led_pin"); got != 24 {
		t.Fatalf("power_led_pin = %d", got)
	}
	if got := atx.Int("reset_switch_pin"); got != 27 {
		t.Fatalf("reset_switch_pin = %d", got)
	}
	if got := atx.Float("long_click_delay"); got != 5.5 {
		t.Fatalf("long_click_delay = %v", got)
	}
}

func TestPatchDynamicATXDisabledHasNoExtraOptions(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
		},
	}
	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, nil, scheme, testProvider); err != nil {
		t.Fatalf("PatchDynamic() error: %v", err)
	}
	cfg, err := config.Make(main, nil, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	atx := cfg.Section("kvmd").Section("atx")
	if atx.Has("device") {
		t.Fatal("disabled ATX backend must not add gpio options")
	}
}

func TestPatchDynamicMSDOptions(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "otg"},
		},
	}
	scheme := config.MakeScheme()

	changed, err := config.PatchDynamic(main, nil, scheme, testProvider)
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
	msd := cfg.Section("kvmd").Section("msd")
	cmd := msd.StringList("remount_cmd")
	if len(cmd) != 4 || cmd[3] != "{mode}" {
		t.Fatalf("remount_cmd = %#v", cmd)
	}
}

func TestPatchDynamicMSDDisabledHasNoExtraOptions(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
		},
	}
	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, nil, scheme, testProvider); err != nil {
		t.Fatalf("PatchDynamic() error: %v", err)
	}
	cfg, err := config.Make(main, nil, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	msd := cfg.Section("kvmd").Section("msd")
	if msd.Has("remount_cmd") {
		t.Fatal("disabled MSD backend must not add otg options")
	}
}

func TestPatchDynamicUnknownPlugin(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "does-not-exist"},
		},
	}
	_, err := config.PatchDynamic(main, nil, config.MakeScheme(), testProvider)
	if err == nil || !strings.Contains(err.Error(), "Unknown plugin 'hid/does-not-exist'") {
		t.Fatalf("PatchDynamic() error = %v", err)
	}
}

func TestPatchDynamicLoadFlags(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "does-not-exist"},
			"auth": map[string]any{
				"internal": map[string]any{"type": "htpasswd"},
				"external": map[string]any{"type": ""},
			},
		},
	}

	// Auth-only tools must ignore an unknown HID type, like Python's
	// load_auth=True without load_hid.
	if _, err := config.PatchDynamic(main, nil, config.MakeScheme(), testProvider, config.LoadFlags{Auth: true}); err != nil {
		t.Fatalf("auth-only PatchDynamic() error: %v", err)
	}
	// Full loading must surface the unknown plugin.
	if _, err := config.PatchDynamic(main, nil, config.MakeScheme(), testProvider, config.LoadAll()); err == nil {
		t.Fatal("LoadAll must report the unknown HID plugin")
	}
}
