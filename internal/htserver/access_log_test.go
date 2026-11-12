package htserver

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestAccessLoggerAiohttpFormat(t *testing.T) {
	t.Setenv("KVMD_ACCESS_TEST", "env-value")

	req := httptest.NewRequest(http.MethodGet, "/hid?x=1", nil)
	req.RemoteAddr = "192.0.2.7:4321"
	req.Header.Set("X-Real-IP", "198.51.100.9")
	req.Header.Set("Referer", "http://example/")
	SetRequestAuthInfo(req, "test (token)")

	responseHeaders := http.Header{}
	responseHeaders.Set("X-Out", "out-value")

	start := time.Date(2026, time.November, 12, 16, 35, 0, 0, time.FixedZone("MSK", 3*3600))
	logger := newAccessLogger(
		"[%P / %{X-Real-IP}i] '%r' => %s; size=%b ---" +
			" time='%t'; T=%T; TF=%Tf; D=%D; out='%{X-Out}o';" +
			" env='%{KVMD_ACCESS_TEST}e'; missing='%{Nope}i'; %% %q",
	)
	got := logger.render(req, http.StatusOK, 123, responseHeaders, start, 250*time.Millisecond)
	want := "[test (token) / 198.51.100.9] 'GET /hid?x=1 HTTP/1.1' => 200; size=123 ---" +
		" time='[12/Nov/2026:16:35:00 +0300]'; T=0; TF=0.250000; D=250000;" +
		" out='out-value'; env='env-value'; missing='-'; % %q"
	if got != want {
		t.Fatalf("access log mismatch:\n got: %q\nwant: %q", got, want)
	}
}

func TestAccessLoggerDefaults(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "203.0.113.5:1"
	got := newAccessLogger("%P|%a|%r|%{X-Real-IP}i|%{Referer}i|%{User-Agent}i").
		render(req, 401, 0, nil, time.Now(), 0)
	want := "-|203.0.113.5|POST / HTTP/1.1|-|-|-"
	if got != want {
		t.Fatalf("access log mismatch: got %q, want %q", got, want)
	}
}

func TestAccessLoggerUnknownDirectives(t *testing.T) {
	logger := newAccessLogger("100%% %q %{bad}x %")
	got := logger.render(nil, 200, 0, nil, time.Now(), 0)
	want := "100% %q %{bad}x %"
	if got != want {
		t.Fatalf("access log mismatch: got %q, want %q", got, want)
	}
}

type captureSlogHandler struct {
	messages chan string
}

func (h *captureSlogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureSlogHandler) Handle(_ context.Context, record slog.Record) error {
	select {
	case h.messages <- record.Message:
	default:
	}
	return nil
}

func (h *captureSlogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureSlogHandler) WithGroup(string) slog.Handler      { return h }

func TestServerAccessLogRunConfig(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)

	dir := t.TempDir()
	sock := filepath.Join(dir, "kvmd.sock")
	handler := &captureSlogHandler{messages: make(chan string, 16)}
	logger := slog.New(handler)

	srv := New(nil, logger)
	srv.AddHTTP("GET", "/x", false, false, func(c *gin.Context) (any, error) {
		SetRequestAuthInfo(c.Request, "alice (xhdr)")
		return map[string]any{"ok": true}, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx, RunConfig{
			UnixPath:        sock,
			UnixRm:          true,
			UnixMode:        0o600,
			AccessLogFormat: "[%P] '%r' => %s; size=%b",
			Logger:          logger,
		})
	}()
	waitSocket(t, sock)

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
	}}
	resp, err := client.Get("http://unix/x?y=1")
	if err != nil {
		t.Fatalf("GET /x: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	var line string
	deadline := time.After(2 * time.Second)
	for line == "" {
		select {
		case message := <-handler.messages:
			if strings.Contains(message, "'GET /x?y=1") {
				line = message
			}
		case <-deadline:
			t.Fatal("access log line was not emitted")
		}
	}
	wantPrefix := "[alice (xhdr)] 'GET /x?y=1 HTTP/1.1' => 200; size="
	if !strings.HasPrefix(line, wantPrefix) {
		t.Fatalf("access log line = %q, want prefix %q", line, wantPrefix)
	}
}
