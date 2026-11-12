package htclient

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/htserver"
)

func TestUserAgent(t *testing.T) {
	if got := UserAgent("KVMD"); !strings.HasPrefix(got, "KVMD/") {
		t.Fatalf("UserAgent() = %q", got)
	}
}

func TestRaiseNot200(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTeapot,
		Status:     "418 I'm a teapot",
		Body:       io.NopCloser(strings.NewReader("")),
	}
	err := RaiseNot200(resp)
	responseError, ok := err.(*ClientResponseError)
	if !ok {
		t.Fatalf("RaiseNot200() = %T, want *ClientResponseError", err)
	}
	if responseError.Status != http.StatusTeapot {
		t.Fatalf("status = %d", responseError.Status)
	}

	okResp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}
	if err := RaiseNot200(okResp); err != nil {
		t.Fatalf("RaiseNot200(200) = %v", err)
	}
}

func TestRaiseKnownNot200(t *testing.T) {
	body := `{"ok":false,"result":{"error":"BusyError","error_msg":"busy"}}`
	resp := &http.Response{
		StatusCode: http.StatusConflict,
		Status:     "409 Conflict",
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	err := RaiseKnownNot200(resp, "BusyError")
	named, ok := err.(*NamedError)
	if !ok {
		t.Fatalf("RaiseKnownNot200() = %T, want *NamedError", err)
	}
	if named.ErrorName() != "BusyError" || named.Error() != "busy" {
		t.Fatalf("unexpected named error: %#v", named)
	}

	resp = &http.Response{
		StatusCode: http.StatusForbidden,
		Status:     "403 Forbidden",
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	err = RaiseKnownNot200(resp, "OtherError")
	responseError, ok := err.(*ClientResponseError)
	if !ok {
		t.Fatalf("RaiseKnownNot200() = %T, want *ClientResponseError", err)
	}
	if responseError.Name != "BusyError" || responseError.Msg != "busy" {
		t.Fatalf("unexpected response error: %#v", responseError)
	}

	// Backward-compatible top-level error fields.
	resp = &http.Response{
		StatusCode: http.StatusBadRequest,
		Status:     "400 Bad Request",
		Body:       io.NopCloser(strings.NewReader(`{"ok":false,"error":"OldError","error_msg":"old"}`)),
	}
	err = RaiseKnownNot200(resp)
	responseError, ok = err.(*ClientResponseError)
	if !ok || responseError.Name != "OldError" || responseError.Msg != "old" {
		t.Fatalf("unexpected top-level error: %#v", err)
	}
}

func TestClientHTTP(t *testing.T) {
	sock, stop := startTestServer(t)
	defer stop()

	client := NewClient(ClientOptions{UnixPath: sock, Timeout: 3 * time.Second})

	result, err := client.GetResult(context.Background(), "/ok", nil)
	if err != nil {
		t.Fatalf("GetResult(/ok): %v", err)
	}
	if result["hello"] != "world" {
		t.Fatalf("unexpected result: %#v", result)
	}

	_, err = client.GetResult(context.Background(), "/fail", nil)
	responseError, ok := err.(*ClientResponseError)
	if !ok {
		t.Fatalf("GetResult(/fail) = %T, want *ClientResponseError", err)
	}
	if responseError.Status != http.StatusConflict || responseError.Name != "HTTPError" || responseError.Msg != "boom" {
		t.Fatalf("unexpected response error: %#v", responseError)
	}

	_, err = client.GetResult(context.Background(), "/unknown", nil)
	responseError, ok = err.(*ClientResponseError)
	if !ok || responseError.Name != "BusyError" || responseError.Msg != "busy" {
		t.Fatalf("unexpected unknown response error: %#v", err)
	}
}

func TestWsClient(t *testing.T) {
	sock, stop := startTestServer(t)
	defer stop()

	client, err := DialWs(WsOptions{UnixPath: sock, HandshakeTimeout: 3 * time.Second})
	if err != nil {
		t.Fatalf("DialWs(): %v", err)
	}
	defer client.Close()
	if err := client.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}

	eventType, event, err := client.ReadEvent()
	if err != nil {
		t.Fatalf("ReadEvent(loop): %v", err)
	}
	if eventType != "loop" || event == nil {
		t.Fatalf("unexpected loop event: %q %#v", eventType, event)
	}

	if err := client.SendEvent("ping", map[string]any{}); err != nil {
		t.Fatalf("SendEvent(ping): %v", err)
	}
	eventType, _, err = client.ReadEvent()
	if err != nil {
		t.Fatalf("ReadEvent(pong): %v", err)
	}
	if eventType != "pong" {
		t.Fatalf("unexpected event: %q", eventType)
	}

	if err := client.SendBin(0, nil); err != nil {
		t.Fatalf("SendBin(0): %v", err)
	}
	op, _, err := client.ReadBin()
	if err != nil {
		t.Fatalf("ReadBin(): %v", err)
	}
	if op != 255 {
		t.Fatalf("bin ping op = %d, want 255", op)
	}
}

func startTestServer(t *testing.T) (string, func()) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	dir := t.TempDir()
	sock := filepath.Join(dir, "test.sock")

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := htserver.New(nil, logger)
	srv.AddHTTP("GET", "/ok", false, false, func(*gin.Context) (any, error) {
		return map[string]any{"hello": "world"}, nil
	})
	srv.AddHTTP("GET", "/fail", false, false, func(*gin.Context) (any, error) {
		return nil, htserver.NewHTTPError("boom", http.StatusConflict)
	})
	srv.AddHTTP("GET", "/unknown", false, false, func(*gin.Context) (any, error) {
		return nil, &testBusyError{}
	})
	srv.AddWS(htserver.WsOptions{
		Path: "/ws",
		OnOpen: func(ws *htserver.WsSession) error {
			return ws.SendEvent("loop", map[string]any{"version": map[string]any{"major": 4, "minor": 234}})
		},
	})
	srv.AddWSText("ping", func(ws *htserver.WsSession, _ map[string]any) error {
		return ws.SendEvent("pong", map[string]any{})
	})

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		errc <- srv.Run(ctx, htserver.RunConfig{
			UnixPath: sock,
			UnixRm:   true,
			UnixMode: 0o600,
		})
	}()
	waitSocket(t, sock)

	stop := func() {
		cancel()
		select {
		case err := <-errc:
			if err != nil {
				t.Errorf("server error: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
	}
	return sock, stop
}

type testBusyError struct{}

func (e *testBusyError) Error() string     { return "busy" }
func (e *testBusyError) ErrorName() string { return "BusyError" }

func waitSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("socket %s did not appear", path)
}
