package media

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

func startTestServer(t *testing.T, app *App) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "media.sock")
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- app.Serve(ctx, htserver.RunConfig{
			UnixPath: sock,
			UnixRm:   true,
			UnixMode: 0o600,
			Logger:   testLogger(),
		})
	}()
	waitSocket(t, sock)
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-errCh:
			if err != nil {
				t.Errorf("media server: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("media server did not stop")
		}
	})
	return sock
}

func waitSocket(t *testing.T, sock string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.Dial("unix", sock)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("socket %q was not created", sock)
}

func unixHTTPClient(sock string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
}

func dialWS(t *testing.T, sock, path string) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 3 * time.Second,
	}
	conn, resp, err := dialer.Dial("ws://unix"+path, nil)
	if err != nil {
		if resp != nil {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("dial %s: %v (%s)", path, err, body)
		}
		t.Fatalf("dial %s: %v", path, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	return conn
}

func readTextEvent(t *testing.T, conn *websocket.Conn) (string, map[string]any) {
	t.Helper()
	mt, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read event: %v", err)
	}
	if mt != websocket.TextMessage {
		t.Fatalf("message type = %d, want text", mt)
	}
	var event struct {
		EventType string         `json:"event_type"`
		Event     map[string]any `json:"event"`
	}
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	return event.EventType, event.Event
}

func readBinary(t *testing.T, conn *websocket.Conn) []byte {
	t.Helper()
	mt, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read binary: %v", err)
	}
	if mt != websocket.BinaryMessage {
		t.Fatalf("message type = %d, want binary", mt)
	}
	return data
}

func sendStart(t *testing.T, conn *websocket.Conn, format string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"event_type": "start",
		"event":      map[string]any{"type": "video", "format": format},
	})
	if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
		t.Fatalf("send start: %v", err)
	}
}

func fetchRootVideo(t *testing.T, sock string) map[string]map[string]any {
	t.Helper()
	resp, err := unixHTTPClient(sock).Get("http://unix/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d", resp.StatusCode)
	}
	var payload struct {
		OK     bool `json:"ok"`
		Result struct {
			Media struct {
				Video map[string]map[string]any `json:"video"`
			} `json:"media"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !payload.OK {
		t.Fatalf("GET / returned ok=false: %+v", payload)
	}
	return payload.Result.Media.Video
}

func TestRootInfo(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		app := newApp(map[string]*Source{}, testLogger())
		sock := startTestServer(t, app)
		if video := fetchRootVideo(t, sock); video == nil || len(video) != 0 {
			t.Fatalf("video formats = %+v", video)
		}
	})

	t.Run("jpeg_only", func(t *testing.T) {
		app := newApp(map[string]*Source{
			formatJPEG: newTestSource(formatJPEG, ustreamer.FormatJPEG, newFakeReader()),
		}, testLogger())
		sock := startTestServer(t, app)
		video := fetchRootVideo(t, sock)
		if len(video) != 1 {
			t.Fatalf("video formats = %+v", video)
		}
		if _, ok := video[formatJPEG]; !ok {
			t.Fatalf("jpeg is missing: %+v", video)
		}
	})

	t.Run("jpeg_and_h264", func(t *testing.T) {
		sources := map[string]*Source{
			formatJPEG: newTestSource(formatJPEG, ustreamer.FormatJPEG, newFakeReader()),
			formatH264: newTestSource(formatH264, ustreamer.FormatH264, newFakeReaderFormat(ustreamer.FormatH264)),
		}
		sources[formatH264].meta = map[string]any{"profile_level_id": "42E01F"}
		app := newApp(sources, testLogger())
		sock := startTestServer(t, app)

		video := fetchRootVideo(t, sock)
		if len(video) != 2 {
			t.Fatalf("video formats = %+v", video)
		}
		if _, ok := video[formatJPEG]; !ok {
			t.Fatalf("jpeg is missing: %+v", video)
		}
		if got := video[formatH264]["profile_level_id"]; got != "42E01F" {
			t.Fatalf("h264 profile_level_id = %v", got)
		}
	})
}

func TestWSRejectsUnknownVideo(t *testing.T) {
	app := newApp(map[string]*Source{
		formatJPEG: newTestSource(formatJPEG, ustreamer.FormatJPEG, newFakeReader()),
	}, testLogger())
	sock := startTestServer(t, app)

	resp, err := unixHTTPClient(sock).Get("http://unix/ws?video=png")
	if err != nil {
		t.Fatalf("GET /ws: %v", err)
	}
	defer resp.Body.Close()
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
	result, _ := payload["result"].(map[string]any)
	if result["error"] != "ValidatorError" {
		t.Fatalf("unexpected error body: %+v", payload)
	}
}

func TestWSProfileChanges(t *testing.T) {
	reader := newFakeReaderFormat(ustreamer.FormatH264)
	source := newTestSource(formatH264, ustreamer.FormatH264, reader)
	app := newApp(map[string]*Source{formatH264: source}, testLogger())
	source.profileChanged = func() { app.mediaChanged <- struct{}{} }
	sock := startTestServer(t, app)
	conn := dialWS(t, sock, "/ws")
	_, initial := readTextEvent(t, conn)
	if len(initial["video"].(map[string]any)) != 0 {
		t.Fatalf("advertised profile before any SPS: %v", initial)
	}
	for _, level := range []struct {
		byteValue byte
		profile   string
	}{{0x28, "640028"}, {0x1f, "64001F"}} {
		reader.push(&memsink.Frame{Key: true, Data: []byte{0, 0, 0, 1, 0x67, 0x64, 0, level.byteValue, 0xff}})
		kind, info := readTextEvent(t, conn)
		h264 := info["video"].(map[string]any)[formatH264].(map[string]any)
		if kind != eventMedia || h264["profile_level_id"] != level.profile {
			t.Fatalf("unexpected media event: %q %v", kind, info)
		}
	}
}

func TestWSPureMode(t *testing.T) {
	reader := newFakeReader()
	source := newTestSource(formatJPEG, ustreamer.FormatJPEG, reader)
	app := newApp(map[string]*Source{formatJPEG: source}, testLogger())
	sock := startTestServer(t, app)

	conn := dialWS(t, sock, "/ws?video=jpeg")
	reader.push(&memsink.Frame{ID: 1, Key: true, Data: []byte("RAWJPEG")})

	if got := readBinary(t, conn); string(got) != "RAWJPEG" {
		t.Fatalf("pure frame = %q", got)
	}

	// A ping in pure mode must not produce the op 255 pong.
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0}); err != nil {
		t.Fatalf("send ping: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("pure mode answered a ping")
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
}

func TestWSRegularMode(t *testing.T) {
	jpegReader := newFakeReader()
	h264Reader := newFakeReaderFormat(ustreamer.FormatH264)
	sources := map[string]*Source{
		formatJPEG: newTestSource(formatJPEG, ustreamer.FormatJPEG, jpegReader),
		formatH264: newTestSource(formatH264, ustreamer.FormatH264, h264Reader),
	}
	sources[formatH264].meta = map[string]any{"profile_level_id": "42E01F"}
	app := newApp(sources, testLogger())
	sock := startTestServer(t, app)

	conn := dialWS(t, sock, "/ws")
	eventType, event := readTextEvent(t, conn)
	if eventType != eventMedia {
		t.Fatalf("first event = %q", eventType)
	}
	media, _ := event["video"].(map[string]any)
	if len(media) != 2 {
		t.Fatalf("media event = %+v", event)
	}

	sendStart(t, conn, formatJPEG)
	jpegReader.push(&memsink.Frame{ID: 1, Key: false, Data: []byte("JPEG1")})
	if got := readBinary(t, conn); got[0] != 1 || got[1] != 0 || string(got[2:]) != "JPEG1" {
		t.Fatalf("jpeg frame = %v", got)
	}

	// Ping/pong works in the regular mode.
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{0}); err != nil {
		t.Fatalf("send ping: %v", err)
	}
	if got := readBinary(t, conn); len(got) != 1 || got[0] != 255 {
		t.Fatalf("pong = %v", got)
	}

	sendStart(t, conn, formatH264)
	h264Reader.push(&memsink.Frame{ID: 1, Key: false, Data: []byte("DELTA")})
	h264Reader.push(&memsink.Frame{ID: 2, Key: true, Data: []byte("KEY")})
	if got := readBinary(t, conn); got[0] != 1 || got[1] != 1 || string(got[2:]) != "KEY" {
		t.Fatalf("h264 key frame = %v", got)
	}
	h264Reader.push(&memsink.Frame{ID: 3, Key: false, Data: []byte("DELTA2")})
	if got := readBinary(t, conn); got[0] != 1 || got[1] != 0 || string(got[2:]) != "DELTA2" {
		t.Fatalf("h264 delta frame = %v", got)
	}
}

func TestWSKeyframeRequest(t *testing.T) {
	reader := newFakeReaderFormat(ustreamer.FormatH264)
	source := newTestSource(formatH264, ustreamer.FormatH264, reader)
	app := newApp(map[string]*Source{formatH264: source}, testLogger())
	sock := startTestServer(t, app)

	conn := dialWS(t, sock, "/ws?video=h264")
	reader.push(&memsink.Frame{ID: 1, Key: true, Data: []byte("KEY")})
	if got := readBinary(t, conn); string(got) != "KEY" {
		t.Fatalf("key frame = %q", got)
	}

	// The keyframe flag is cleared after the key frame.
	deadline := time.Now().Add(time.Second)
	for source.wantsKey() {
		if time.Now().After(deadline) {
			t.Fatal("key_required was not cleared")
		}
		time.Sleep(time.Millisecond)
	}

	if err := conn.WriteMessage(websocket.BinaryMessage, []byte{1}); err != nil {
		t.Fatalf("send key request: %v", err)
	}
	deadline = time.Now().Add(time.Second)
	for !source.wantsKey() {
		if time.Now().After(deadline) {
			t.Fatal("op 1 did not request a keyframe")
		}
		time.Sleep(time.Millisecond)
	}
}
