package kvmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
)

func newLogTestApp(reader *LogReader) *App {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := &App{
		srv:       htserver.New(nil, logger),
		logReader: reader,
	}
	app.registerLogAPI()
	return app
}

func logTestRequest(t *testing.T, app *App, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	app.srv.Engine().ServeHTTP(rec, req)
	return rec
}

func logTestError(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("unmarshal error response: %v (%s)", err, rec.Body.String())
	}
	if envelope.OK {
		t.Fatalf("expected error envelope: %s", rec.Body.String())
	}
	return envelope.Result
}

func TestLogAPIDisabled(t *testing.T) {
	app := newLogTestApp(nil)

	rec := logTestRequest(t, app, "/log")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	result := logTestError(t, rec)
	if result["error"] != "LogReaderDisabledError" || result["error_msg"] != "LogReader is disabled" {
		t.Fatalf("error = %#v", result)
	}

	// The disabled check happens before query validation, like in Python.
	rec = logTestRequest(t, app, "/log?seek=nope")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if result := logTestError(t, rec); result["error"] != "LogReaderDisabledError" {
		t.Fatalf("error = %#v", result)
	}
}

func TestLogAPITextStream(t *testing.T) {
	const (
		first  = int64(1700000000123456)
		second = int64(1700000001000000)
	)
	lines := strings.Join([]string{
		fmt.Sprintf(`{"__REALTIME_TIMESTAMP":"%d","_SYSTEMD_UNIT":"kvmd.service","MESSAGE":"hello\n"}`, first),
		fmt.Sprintf(`{"__REALTIME_TIMESTAMP":"%d","_SYSTEMD_UNIT":"kvmd-streamer.service","MESSAGE":"world"}`, second),
	}, "\n")

	var gotArgs []string
	reader := newLogReader(func(_ context.Context, args ...string) (io.ReadCloser, error) {
		gotArgs = append([]string(nil), args...)
		return io.NopCloser(strings.NewReader(lines)), nil
	})
	app := newLogTestApp(reader)

	rec := logTestRequest(t, app, "/log?seek=15&follow=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if contentType := rec.Header().Get("Content-Type"); contentType != "text/plain" {
		t.Fatalf("Content-Type = %q, want text/plain", contentType)
	}

	want := fmt.Sprintf(
		"[%s kvmd.service] --- hello\r\n[%s kvmd-streamer.service] --- world\r\n",
		time.UnixMicro(first).Format("2006-01-02 15:04:05"),
		time.UnixMicro(second).Format("2006-01-02 15:04:05"),
	)
	if rec.Body.String() != want {
		t.Fatalf("body = %q, want %q", rec.Body.String(), want)
	}

	if !strings.Contains(strings.Join(gotArgs, " "), "--since 15 seconds ago") ||
		!strings.Contains(strings.Join(gotArgs, " "), "--follow") {
		t.Fatalf("args = %#v", gotArgs)
	}
}

func TestLogAPIValidation(t *testing.T) {
	called := false
	reader := newLogReader(func(_ context.Context, _ ...string) (io.ReadCloser, error) {
		called = true
		return io.NopCloser(strings.NewReader("")), nil
	})
	app := newLogTestApp(reader)

	for _, target := range []string{"/log?seek=nope", "/log?seek=-1", "/log?follow=maybe"} {
		rec := logTestRequest(t, app, target)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400: %s", target, rec.Code, rec.Body.String())
		}
		if result := logTestError(t, rec); result["error"] != "ValidatorError" {
			t.Fatalf("%s error = %#v", target, result)
		}
	}
	if called {
		t.Fatal("log reader must not be started for invalid arguments")
	}
}

func TestLogAPIReaderStartError(t *testing.T) {
	reader := newLogReader(func(_ context.Context, _ ...string) (io.ReadCloser, error) {
		return nil, fmt.Errorf("journalctl is not available")
	})
	app := newLogTestApp(reader)

	rec := logTestRequest(t, app, "/log")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
	result := logTestError(t, rec)
	if result["error"] != "LogReaderError" {
		t.Fatalf("error = %#v", result)
	}
}

func TestAppLogReaderFromConfig(t *testing.T) {
	dir := t.TempDir()
	keymapsDir := filepath.Join(dir, "keymaps")
	if err := os.MkdirAll(keymapsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	keymap := filepath.Join(keymapsDir, "en-us")
	if err := os.WriteFile(keymap, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	makeApp := func(logReaderCfg map[string]any) *App {
		main := map[string]any{
			"kvmd": map[string]any{
				"auth":       map[string]any{"enabled": false},
				"hid":        map[string]any{"type": "ch9329", "keymap": keymap},
				"atx":        map[string]any{"type": "disabled"},
				"msd":        map[string]any{"type": "disabled"},
				"log_reader": logReaderCfg,
			},
		}
		cfg, err := config.Make(main, map[string]any{}, config.MakeScheme())
		if err != nil {
			t.Fatalf("Make() error: %v", err)
		}
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		app, err := NewWithPlugins(cfg, logger, newFakeHID(), nil, nil, nil)
		if err != nil {
			t.Fatalf("NewWithPlugins() error: %v", err)
		}
		return app
	}

	if app := makeApp(nil); app.logReader == nil {
		t.Fatal("log reader must be enabled by default")
	}
	if app := makeApp(map[string]any{"enabled": false}); app.logReader != nil {
		t.Fatal("log reader must be disabled by config")
	}
}
