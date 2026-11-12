package config

import "testing"

func TestMergeDeep(t *testing.T) {
	dst := map[string]any{
		"a": map[string]any{"x": 1, "y": 2},
		"b": []any{1, 2},
	}
	src := map[string]any{
		"a": map[string]any{"y": 3, "z": 4},
		"b": []any{9},
	}
	Merge(dst, src)

	a := dst["a"].(map[string]any)
	if a["x"] != 1 || a["y"] != 3 || a["z"] != 4 {
		t.Fatalf("unexpected merge result: %#v", a)
	}
	b := dst["b"].([]any)
	if len(b) != 1 || b[0] != 9 {
		t.Fatalf("list should be replaced: %#v", b)
	}
}

func TestMakeDefaultsAndOverride(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"hid": map[string]any{"type": "ch9329"},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
			"server": map[string]any{
				"unix_mode": 0o600,
			},
		},
	}
	override := map[string]any{
		"kvmd": map[string]any{
			"server": map[string]any{"heartbeat": 20.0},
		},
	}

	cfg, err := Make(main, override, MakeScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}

	kvmd := cfg.Section("kvmd")
	if kvmd == nil {
		t.Fatal("kvmd section missing")
	}
	if got := kvmd.Section("server").Int("unix_mode"); got != 0o600 {
		t.Fatalf("unix_mode = %d, want 384", got)
	}
	if got := kvmd.Section("server").Float("heartbeat"); got != 20.0 {
		t.Fatalf("heartbeat = %v, want 20", got)
	}
	if got := kvmd.Section("hid").String("type"); got != "ch9329" {
		t.Fatalf("hid.type = %q", got)
	}
	if got := kvmd.Section("streamer").Int("quality"); got != 80 {
		t.Fatalf("streamer.quality = %d, want 80", got)
	}

	unpacked := kvmd.Section("server").Unpack()
	if unpacked["unix_path"] == nil {
		t.Fatalf("unpack_as not applied: %#v", unpacked)
	}
}

func TestLoadRealMainConfig(t *testing.T) {
	main, err := LoadFile("../../../kvmd/configs/kvmd/main/v4plus-hdmi-rpi4.yaml")
	if err != nil {
		t.Skipf("reference config not available: %v", err)
	}
	if _, err := Make(main, map[string]any{}, MakeScheme()); err != nil {
		t.Fatalf("Make(real main.yaml) error: %v", err)
	}
}
