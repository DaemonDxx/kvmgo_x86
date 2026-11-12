package media

import (
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
)

func testMain() map[string]any {
	return map[string]any{
		"kvmd": map[string]any{
			"auth": map[string]any{"enabled": false},
			"hid":  map[string]any{"type": "ch9329"},
			"atx":  map[string]any{"type": "disabled"},
			"msd":  map[string]any{"type": "disabled"},
		},
		"media": map[string]any{
			"memsink": map[string]any{
				"jpeg": map[string]any{
					"sink": "kvmd::ustreamer::jpeg",
				},
				"h264": map[string]any{
					"sink": "",
				},
			},
		},
	}
}

func TestNewFromConfig(t *testing.T) {
	cfg, err := config.Make(testMain(), map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("config.Make: %v", err)
	}
	app, err := New(cfg, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(app.sources) != 1 {
		t.Fatalf("sources = %+v", app.sources)
	}
	if app.sources[formatJPEG] == nil {
		t.Fatal("jpeg source is missing")
	}
	info := app.mediaInfo()
	video, _ := info["video"].(map[string]any)
	if len(video) != 1 {
		t.Fatalf("media info = %+v", info)
	}
	if _, ok := video[formatJPEG]; !ok {
		t.Fatalf("media info = %+v", info)
	}
}

func TestNewRejectsInvalidSink(t *testing.T) {
	main := testMain()
	main["media"].(map[string]any)["memsink"].(map[string]any)["jpeg"].(map[string]any)["sink"] = "kvmd::ustreamer::png"
	cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("config.Make: %v", err)
	}
	if _, err := New(cfg, testLogger()); err == nil {
		t.Fatal("New accepted an invalid sink suffix")
	}
}

func TestNewRequiresConfiguration(t *testing.T) {
	if _, err := New(nil, testLogger()); err == nil {
		t.Fatal("New(nil) unexpectedly succeeded")
	}
}
