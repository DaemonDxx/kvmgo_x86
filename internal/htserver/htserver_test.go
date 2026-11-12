package htserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestServerWS(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)

	dir := t.TempDir()
	sock := filepath.Join(dir, "kvmd.sock")

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	srv := New(nil, logger)
	closed := make(chan *WsSession, 1)
	srv.AddWS(WsOptions{
		Path: "/ws",
		OnOpen: func(ws *WsSession) error {
			return ws.SendEvent("loop", map[string]any{
				"version": map[string]any{"major": 4, "minor": 234},
			})
		},
		OnClose: func(ws *WsSession) {
			closed <- ws
		},
	})
	srv.AddWSText("ping", func(ws *WsSession, _ map[string]any) error {
		return ws.SendEvent("pong", map[string]any{})
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errc := make(chan error, 1)
	go func() {
		errc <- srv.Run(ctx, RunConfig{
			UnixPath: sock,
			UnixRm:   true,
			UnixMode: 0o600,
		})
	}()

	waitSocket(t, sock)

	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 3 * time.Second,
	}
	conn, _, err := dialer.Dial("ws://unix/ws", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// First event: loop with the version.
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read loop: %v", err)
	}
	var ev struct {
		EventType string `json:"event_type"`
		Event     struct {
			Version struct {
				Major int `json:"major"`
				Minor int `json:"minor"`
			} `json:"version"`
		} `json:"event"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatalf("unmarshal loop: %v", err)
	}
	if ev.EventType != "loop" || ev.Event.Version.Major != 4 {
		t.Fatalf("unexpected loop event: %s", data)
	}

	// Text ping -> pong.
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"event_type":"ping","event":{}}`)); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	_, data, err = conn.ReadMessage()
	if err != nil {
		t.Fatalf("read pong: %v", err)
	}
	var pong struct {
		EventType string `json:"event_type"`
	}
	if err := json.Unmarshal(data, &pong); err != nil || pong.EventType != "pong" {
		t.Fatalf("unexpected pong: %s (%v)", data, err)
	}

	// Binary ping (op 0) -> op 255.
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0}); err != nil {
		t.Fatalf("write bin ping: %v", err)
	}
	mt, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read bin pong: %v", err)
	}
	if mt != websocket.BinaryMessage || len(data) != 1 || data[0] != 255 {
		t.Fatalf("unexpected bin pong: type=%d data=%v", mt, data)
	}

	if err := conn.Close(); err != nil {
		t.Fatalf("close ws: %v", err)
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("OnClose hook was not called")
	}

	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("server error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestWriteErrorEnvelope(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.GET("/fail", func(c *gin.Context) {
		WriteError(c, NewHTTPError("boom", http.StatusTeapot))
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/fail", nil)
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusTeapot)
	}
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			Error    string `json:"error"`
			ErrorMsg string `json:"error_msg"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("unmarshal error envelope: %v (%s)", err, rec.Body.String())
	}
	if envelope.OK {
		t.Fatal("error envelope must have ok=false")
	}
	if envelope.Result.Error != "HTTPError" || envelope.Result.ErrorMsg != "boom" {
		t.Fatalf("unexpected error envelope: %s", rec.Body.String())
	}
}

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
