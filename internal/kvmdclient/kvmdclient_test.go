package kvmdclient

import (
	"context"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/version"
)

func TestClientHTTP(t *testing.T) {
	sock, _, stop := startKVMD(t)
	defer stop()

	client := NewClient(Options{UnixPath: sock, Timeout: 3 * time.Second})
	defer client.Close()
	ctx := context.Background()

	ok, err := client.Auth.Check(ctx, "test", "secret")
	if err != nil || !ok {
		t.Fatalf("Auth.Check(valid) = %v, %v", ok, err)
	}
	ok, err = client.Auth.Check(ctx, "test", "wrong")
	if err != nil || ok {
		t.Fatalf("Auth.Check(invalid) = %v, %v", ok, err)
	}

	state, err := client.Streamer.GetState(ctx)
	if err != nil {
		t.Fatalf("Streamer.GetState: %v", err)
	}
	if state["hello"] != "streamer" {
		t.Fatalf("unexpected streamer state: %#v", state)
	}
	if err := client.Streamer.SetParams(ctx, Ptr(75), nil); err != nil {
		t.Fatalf("Streamer.SetParams: %v", err)
	}

	keymaps, err := client.Hid.GetKeymaps(ctx)
	if err != nil {
		t.Fatalf("Hid.GetKeymaps: %v", err)
	}
	if keymaps.Default != "en-us" || len(keymaps.Available) != 2 || keymaps.Available[1] != "ru" {
		t.Fatalf("unexpected keymaps: %#v", keymaps)
	}
	if err := client.Hid.Print(ctx, "hello", 10, "en-us"); err != nil {
		t.Fatalf("Hid.Print: %v", err)
	}
	if err := client.Hid.SetParams(ctx, Ptr("otg"), nil); err != nil {
		t.Fatalf("Hid.SetParams: %v", err)
	}

	atx, err := client.Atx.GetState(ctx)
	if err != nil {
		t.Fatalf("Atx.GetState: %v", err)
	}
	if atx["enabled"] != true {
		t.Fatalf("unexpected atx state: %#v", atx)
	}
	switched, err := client.Atx.SwitchPower(ctx, "on")
	if err != nil || !switched {
		t.Fatalf("Atx.SwitchPower(on) = %v, %v", switched, err)
	}
	switched, err = client.Atx.SwitchPower(ctx, "busy")
	if err != nil || switched {
		t.Fatalf("Atx.SwitchPower(busy) = %v, %v", switched, err)
	}

	if err := client.Switch.SetActivePrev(ctx); err != nil {
		t.Fatalf("Switch.SetActivePrev: %v", err)
	}
	if err := client.Switch.SetActiveNext(ctx); err != nil {
		t.Fatalf("Switch.SetActiveNext: %v", err)
	}
	if err := client.Switch.SetActive(ctx, 1.5); err != nil {
		t.Fatalf("Switch.SetActive: %v", err)
	}
}

func TestWsSession(t *testing.T) {
	sock, bins, stop := startKVMD(t)
	defer stop()

	client := NewClient(Options{UnixPath: sock, Timeout: 3 * time.Second})
	defer client.Close()
	ws, err := client.Ws(true)
	if err != nil {
		t.Fatalf("Ws: %v", err)
	}
	defer ws.Close()
	if err := ws.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}

	eventType, _, err := ws.ReadEvent()
	if err != nil {
		t.Fatalf("ReadEvent: %v", err)
	}
	if eventType != "loop" {
		t.Fatalf("event = %q, want loop", eventType)
	}

	cases := []struct {
		name string
		send func() error
		want string
	}{
		{"key", func() error { return ws.SendKeyEvent(0x1c, true) }, "81001c"},
		{"button", func() error { return ws.SendMouseButtonEvent(1, true) }, "810001"},
		{"move", func() error { return ws.SendMouseMoveEvent(0x1234, -2) }, "1234fffe"},
		{"relative", func() error { return ws.SendMouseRelativeEvent(-1, 2) }, "00ff02"},
		{"wheel", func() error { return ws.SendMouseWheelEvent(1, -1) }, "0001ff"},
	}
	for i, tc := range cases {
		if err := tc.send(); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		select {
		case got := <-bins:
			wantOp := byte(i + 1)
			if len(got) < 1 || got[0] != wantOp {
				t.Fatalf("%s: op = %v, want %d", tc.name, got, wantOp)
			}
			if encoded := hex.EncodeToString(got[1:]); encoded != tc.want {
				t.Fatalf("%s payload = %s, want %s", tc.name, encoded, tc.want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: no frame received", tc.name)
		}
	}
}

func TestWithAuthHeaders(t *testing.T) {
	sock, _, stop := startKVMD(t)
	defer stop()

	client := NewClient(Options{UnixPath: sock, Timeout: 3 * time.Second}).WithAuth("test", "secret")
	defer client.Close()
	result, err := client.HTTP().GetResult(context.Background(), "/echo-headers", nil)
	if err != nil {
		t.Fatalf("GetResult: %v", err)
	}
	if result["user"] != "test" || result["passwd"] != "secret" {
		t.Fatalf("headers = %#v", result)
	}

	anonymous := NewClient(Options{UnixPath: sock, Timeout: 3 * time.Second})
	defer anonymous.Close()
	result, err = anonymous.HTTP().GetResult(context.Background(), "/echo-headers", nil)
	if err != nil {
		t.Fatalf("anonymous GetResult: %v", err)
	}
	if result["user"] != "" || result["passwd"] != "" {
		t.Fatalf("anonymous headers = %#v", result)
	}
}

func TestOptionsFromConfig(t *testing.T) {
	cfg, err := config.Make(map[string]any{
		"kvmd": map[string]any{
			"server": map[string]any{"unix": "/tmp/kvmd.sock"},
			"hid":    map[string]any{"type": "ch9329"},
			"atx":    map[string]any{"type": "disabled"},
			"msd":    map[string]any{"type": "disabled"},
		},
		"clients": map[string]any{
			"kvmd": map[string]any{"timeout": 2.5},
		},
	}, map[string]any{}, config.MakeScheme())
	if err != nil {
		t.Fatalf("config.Make: %v", err)
	}
	opts := OptionsFromConfig(cfg, "kvmd-ipmi")
	if opts.UnixPath != "/tmp/kvmd.sock" {
		t.Fatalf("UnixPath = %q", opts.UnixPath)
	}
	if opts.Timeout != 2500*time.Millisecond {
		t.Fatalf("Timeout = %v", opts.Timeout)
	}
	if opts.UserAgent != "kvmd-ipmi/"+version.Version {
		t.Fatalf("UserAgent = %q", opts.UserAgent)
	}
}

func startKVMD(t *testing.T) (string, chan []byte, func()) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	sock := filepath.Join(t.TempDir(), "kvmd.sock")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := htserver.New(nil, logger)

	srv.AddHTTP("GET", "/auth/check", false, false, func(c *gin.Context) (any, error) {
		if c.GetHeader("X-KVMD-User") == "test" && c.GetHeader("X-KVMD-Passwd") == "secret" {
			return map[string]any{}, nil
		}
		return nil, htserver.NewHTTPError("forbidden", http.StatusForbidden)
	})
	srv.AddHTTP("GET", "/streamer", false, false, func(*gin.Context) (any, error) {
		return map[string]any{"hello": "streamer"}, nil
	})
	srv.AddHTTP("GET", "/echo-headers", false, false, func(c *gin.Context) (any, error) {
		return map[string]any{
			"user":   c.GetHeader("X-KVMD-User"),
			"passwd": c.GetHeader("X-KVMD-Passwd"),
		}, nil
	})
	srv.AddHTTP("POST", "/streamer/set_params", false, false, func(c *gin.Context) (any, error) {
		if c.Query("quality") != "75" || c.Query("desired_fps") != "" {
			return nil, htserver.NewHTTPError("bad params", http.StatusBadRequest)
		}
		return map[string]any{}, nil
	})
	srv.AddHTTP("GET", "/hid/keymaps", false, false, func(*gin.Context) (any, error) {
		return map[string]any{"keymaps": map[string]any{
			"default":   "en-us",
			"available": []any{"en-us", "ru"},
		}}, nil
	})
	srv.AddHTTP("POST", "/hid/print", false, false, func(c *gin.Context) (any, error) {
		body, _ := io.ReadAll(c.Request.Body)
		if string(body) != "hello" || c.Query("limit") != "10" || c.Query("keymap") != "en-us" {
			return nil, htserver.NewHTTPError("bad print", http.StatusBadRequest)
		}
		return map[string]any{}, nil
	})
	srv.AddHTTP("POST", "/hid/set_params", false, false, func(c *gin.Context) (any, error) {
		if c.Query("keyboard_output") != "otg" || c.Query("mouse_output") != "" {
			return nil, htserver.NewHTTPError("bad params", http.StatusBadRequest)
		}
		return map[string]any{}, nil
	})
	srv.AddHTTP("GET", "/atx", false, false, func(*gin.Context) (any, error) {
		return map[string]any{"enabled": true}, nil
	})
	srv.AddHTTP("POST", "/atx/power", false, false, func(c *gin.Context) (any, error) {
		if c.Query("action") == "busy" {
			return nil, htserver.NewHTTPError("busy", http.StatusConflict)
		}
		return map[string]any{}, nil
	})
	srv.AddHTTP("POST", "/switch/set_active_prev", false, false, func(*gin.Context) (any, error) {
		return map[string]any{}, nil
	})
	srv.AddHTTP("POST", "/switch/set_active_next", false, false, func(*gin.Context) (any, error) {
		return map[string]any{}, nil
	})
	srv.AddHTTP("POST", "/switch/set_active", false, false, func(c *gin.Context) (any, error) {
		if c.Query("port") != "1.5" {
			return nil, htserver.NewHTTPError("bad port", http.StatusBadRequest)
		}
		return map[string]any{}, nil
	})

	bins := make(chan []byte, 16)
	srv.AddWS(htserver.WsOptions{
		Path: "/ws",
		OnOpen: func(ws *htserver.WsSession) error {
			return ws.SendEvent("loop", map[string]any{"version": map[string]any{"major": 4, "minor": 234}})
		},
	})
	for op := byte(1); op <= 5; op++ {
		op := op
		srv.AddWSBin(op, func(_ *htserver.WsSession, data []byte) error {
			frame := append([]byte{op}, data...)
			select {
			case bins <- frame:
			default:
			}
			return nil
		})
	}

	return sock, bins, startServer(t, srv, sock)
}

func startServer(t *testing.T, srv *htserver.Server, sock string) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		errc <- srv.Run(ctx, htserver.RunConfig{UnixPath: sock, UnixRm: true, UnixMode: 0o600})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("socket %s did not appear", sock)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return func() {
		cancel()
		select {
		case err := <-errc:
			if err != nil {
				t.Errorf("server: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("server did not stop")
		}
	}
}
