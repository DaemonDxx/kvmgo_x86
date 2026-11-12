package kvmd

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/config"
)

func TestBuildPrometheusMetrics(t *testing.T) {
	atxState := map[string]any{
		"enabled": false,
		"leds":    map[string]any{"power": true, "hdd": true},
	}
	infoState := map[string]any{
		"health": map[string]any{
			"cpu":        map[string]any{"percent": 12.5},
			"mem":        map[string]any{"total": int64(2048), "percent": float64(5)},
			"temp":       map[string]any{"cpu": 42.0},
			"throttling": map[string]any{"flags": false},
		},
		"fan": map[string]any{"monitored": false, "state": nil},
	}

	text := buildPrometheusMetrics(atxState, infoState)
	for _, want := range []string{
		"# TYPE pikvm_atx_enabled gauge\npikvm_atx_enabled 0\n",
		"# TYPE pikvm_atx_power gauge\npikvm_atx_power 1\n",
		"pikvm_hw_cpu_percent 12.5",
		"pikvm_hw_mem_total 2048",
		"pikvm_hw_mem_percent 5.0",
		"pikvm_hw_temp_cpu 42.0",
		"pikvm_hw_throttling_flags 0",
		"pikvm_fan_monitored 0",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("metrics have no %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "pikvm_atx_hdd") || strings.Contains(text, "pikvm_fan_state") {
		t.Fatalf("unexpected metrics:\n%s", text)
	}
}

func TestAppExportAPI(t *testing.T) {
	dir := t.TempDir()
	keymapsDir := filepath.Join(dir, "keymaps")
	if err := os.MkdirAll(keymapsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keymapsDir, "en-us"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "kvmd.sock")

	main := map[string]any{
		"kvmd": map[string]any{
			"auth": map[string]any{"enabled": false},
			"hid": map[string]any{
				"type":   "ch9329",
				"keymap": filepath.Join(keymapsDir, "en-us"),
			},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
			"server": map[string]any{
				"unix":      sock,
				"unix_rm":   true,
				"unix_mode": 0o600,
				"heartbeat": 15.0,
			},
		},
	}
	cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := NewWithLogReader(cfg, logger, newFakeHID(), nil, newFakeATX(), newFakeMSD(), nil)
	if err != nil {
		t.Fatalf("NewWithLogReader() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-errc:
			if err != nil {
				t.Errorf("Run() error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
	})
	waitSocket(t, sock)

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
	}}
	resp, err := client.Get("http://unix/export/prometheus/metrics")
	if err != nil {
		t.Fatalf("GET metrics: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	text := string(body)
	for _, want := range []string{"pikvm_atx_enabled 1", "pikvm_atx_power 1", "pikvm_fan_monitored 0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("metrics have no %q:\n%s", want, text)
		}
	}
}
