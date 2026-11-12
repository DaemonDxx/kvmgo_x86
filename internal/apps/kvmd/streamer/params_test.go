package streamer

import (
	"reflect"
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
)

func TestParamsClampAndFeatures(t *testing.T) {
	cfg := testStreamerSection(t, map[string]any{
		"quality": 80,
		"resolution": map[string]any{
			"default":   "1280x720",
			"available": []any{"1024x768", "1280x720"},
		},
		"desired_fps": map[string]any{
			"default": 100,
			"min":     0,
			"max":     90,
		},
		"h264_bitrate": map[string]any{
			"default": 100,
			"min":     25,
			"max":     50,
		},
		"h264_gop": map[string]any{
			"default": 50,
			"min":     0,
			"max":     10,
		},
	})
	params := NewParams(cfg)

	got := params.GetParams()
	want := map[string]any{
		"quality":      80,
		"resolution":   "1280x720",
		"desired_fps":  90,
		"h264_bitrate": 50,
		"h264_gop":     10,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GetParams() = %#v, want %#v", got, want)
	}

	features := params.GetFeatures()
	if features["quality"] != true || features["resolution"] != true || features["h264"] != true {
		t.Fatalf("GetFeatures() = %#v", features)
	}

	limits := params.GetLimits()
	fps := limits["desired_fps"].(map[string]any)
	if fps["min"] != 0 || fps["max"] != 90 {
		t.Fatalf("desired_fps limits = %#v", fps)
	}
	available := limits["available_resolutions"].([]string)
	if !reflect.DeepEqual(available, []string{"1024x768", "1280x720"}) {
		t.Fatalf("available_resolutions = %#v", available)
	}

	// Limits must be independent copies.
	fps["min"] = 999
	available[0] = "broken"
	limitsAgain := params.GetLimits()
	if limitsAgain["desired_fps"].(map[string]any)["min"] != 0 {
		t.Fatalf("limits were mutated: %#v", limitsAgain)
	}
	if limitsAgain["available_resolutions"].([]string)[0] != "1024x768" {
		t.Fatalf("available_resolutions were mutated: %#v", limitsAgain)
	}
}

func TestParamsDisabledFeatures(t *testing.T) {
	cfg := testStreamerSection(t, map[string]any{
		"quality":      0,
		"resolution":   map[string]any{"default": "", "available": []any{}},
		"h264_bitrate": map[string]any{"default": 0},
	})
	params := NewParams(cfg)

	if got := params.GetParams(); !reflect.DeepEqual(got, map[string]any{"desired_fps": 30}) {
		t.Fatalf("GetParams() = %#v", got)
	}
	if got := params.GetLimits(); len(got) != 1 {
		t.Fatalf("GetLimits() = %#v", got)
	}
	features := params.GetFeatures()
	if features["quality"] != false || features["resolution"] != false || features["h264"] != false {
		t.Fatalf("GetFeatures() = %#v", features)
	}
}

func TestSetParams(t *testing.T) {
	cfg := testStreamerSection(t, map[string]any{
		"quality": 80,
		"resolution": map[string]any{
			"default":   "1280x720",
			"available": []any{"1024x768", "1280x720"},
		},
		"desired_fps": map[string]any{
			"default": 30,
			"min":     1,
			"max":     60,
		},
		"h264_bitrate": map[string]any{
			"default": 1000,
			"min":     100,
			"max":     5000,
		},
		"h264_gop": map[string]any{
			"default": 0,
			"min":     0,
			"max":     60,
		},
	})
	params := NewParams(cfg)

	params.SetParams(map[string]any{
		"quality":      150,
		"desired_fps":  100,
		"resolution":   "1920x1080",
		"h264_bitrate": 50,
		"h264_gop":     70,
	})
	got := params.GetParams()
	if got["quality"] != 100 {
		t.Fatalf("quality = %#v, want 100", got["quality"])
	}
	if got["desired_fps"] != 30 {
		t.Fatalf("desired_fps should stay 30, got %#v", got["desired_fps"])
	}
	if got["resolution"] != "1280x720" {
		t.Fatalf("resolution should stay 1280x720, got %#v", got["resolution"])
	}
	if got["h264_bitrate"] != 1000 {
		t.Fatalf("h264_bitrate should stay 1000, got %#v", got["h264_bitrate"])
	}
	if got["h264_gop"] != 0 {
		t.Fatalf("h264_gop should stay 0, got %#v", got["h264_gop"])
	}

	params.SetParams(map[string]any{
		"quality":      0,
		"desired_fps":  float64(45),
		"resolution":   "1024x768",
		"h264_bitrate": 2000,
		"h264_gop":     30,
	})
	got = params.GetParams()
	want := map[string]any{
		"quality":      1,
		"resolution":   "1024x768",
		"desired_fps":  45,
		"h264_bitrate": 2000,
		"h264_gop":     30,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GetParams() = %#v, want %#v", got, want)
	}

	// Invalid types must not panic or change anything.
	params.SetParams(map[string]any{"quality": "high", "desired_fps": nil})
	if got := params.GetParams(); !reflect.DeepEqual(got, want) {
		t.Fatalf("GetParams() after invalid input = %#v, want %#v", got, want)
	}
}

func TestGetApplied(t *testing.T) {
	params := NewParams(testStreamerSection(t, map[string]any{
		"quality": 80,
		"resolution": map[string]any{
			"default":   "1280x720",
			"available": []any{"1280x720"},
		},
		"desired_fps": map[string]any{"default": 30, "min": 0, "max": 90},
		"h264_bitrate": map[string]any{
			"default": 1000,
			"min":     25,
			"max":     20000,
		},
		"h264_gop": map[string]any{"default": 0, "min": 0, "max": 60},
	}))

	ss := map[string]any{
		"source": map[string]any{
			"desired_fps": float64(24),
			"resolution": map[string]any{
				"width":  float64(1024),
				"height": float64(768),
			},
		},
		"encoder": map[string]any{"quality": float64(70)},
		"h264": map[string]any{
			"bitrate": float64(2000),
			"gop":     float64(15),
		},
	}
	applied := params.GetApplied(ss)
	want := map[string]any{
		"quality":      70,
		"resolution":   "1024x768",
		"desired_fps":  24,
		"h264_bitrate": 2000,
		"h264_gop":     15,
	}
	if !reflect.DeepEqual(applied, want) {
		t.Fatalf("GetApplied() = %#v, want %#v", applied, want)
	}
	if got := params.GetParams(); got["quality"] != 80 || got["desired_fps"] != 30 {
		t.Fatalf("GetApplied() mutated desired params: %#v", got)
	}

	for _, broken := range []map[string]any{
		nil,
		{"source": "broken"},
		{"source": map[string]any{"desired_fps": "broken"}},
		{
			"source": map[string]any{
				"desired_fps": float64(24),
				"resolution":  map[string]any{"width": float64(1024)},
			},
		},
		{
			"source": map[string]any{
				"desired_fps": float64(24),
				"resolution":  map[string]any{"width": float64(1024), "height": float64(768)},
			},
			"encoder": "broken",
		},
	} {
		got := params.GetApplied(broken)
		if !reflect.DeepEqual(got, params.GetParams()) {
			t.Fatalf("GetApplied(%#v) = %#v, want desired params", broken, got)
		}
	}

	// Missing h264 is allowed and leaves the desired H264 values in place.
	withoutH264 := params.GetApplied(map[string]any{
		"source": map[string]any{
			"desired_fps": float64(24),
			"resolution":  map[string]any{"width": float64(1024), "height": float64(768)},
		},
		"encoder": map[string]any{"quality": float64(70)},
	})
	if withoutH264["h264_bitrate"] != 1000 || withoutH264["h264_gop"] != 0 {
		t.Fatalf("missing h264 changed values: %#v", withoutH264)
	}
}

func testStreamerSection(t *testing.T, overrides map[string]any) *config.Section {
	t.Helper()
	main := map[string]any{
		"kvmd": map[string]any{
			"hid":      map[string]any{"type": "ch9329"},
			"atx":      map[string]any{"type": "disabled"},
			"msd":      map[string]any{"type": "disabled"},
			"streamer": overrides,
		},
	}
	cfg, err := config.Make(main, nil, config.MakeScheme())
	if err != nil {
		t.Fatalf("config.Make() error: %v", err)
	}
	return cfg.Section("kvmd").Section("streamer")
}
