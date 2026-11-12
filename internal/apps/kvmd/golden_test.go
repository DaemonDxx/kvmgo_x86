//go:build golden

package kvmd

// Golden compatibility tests against the Python kvmd daemon.
//
// The canonical responses in testdata/golden are captured from Python by
// testdata/golden/capture (see capture/Dockerfile and `make golden-capture`).
// This test starts the Go daemon with the same (localized) configuration,
// replays the same cases and compares the results byte-for-byte after
// normalizing the fields that are inherently volatile.
//
// `go test -run TestGolden -golden.update` writes the actual Go responses to
// testdata/golden/_actual for inspection. It never overwrites the canonical
// files: the canon is always captured from Python.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/config"
	atxregistry "github.com/pikvm/pikvmgo/internal/plugins/atx/registry"
	authregistry "github.com/pikvm/pikvmgo/internal/plugins/auth/registry"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
	hidregistry "github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
	msdregistry "github.com/pikvm/pikvmgo/internal/plugins/msd/registry"
)

var goldenUpdate = flag.Bool("golden.update", false, "write actual Go responses to testdata/golden/_actual")

type goldenCase struct {
	Name       string            `json:"name"`
	Method     string            `json:"method"`
	Path       string            `json:"path"`
	Headers    map[string]string `json:"headers"`
	Form       *string           `json:"form"`
	SaveCookie bool              `json:"save_cookie"`
	UseCookie  bool              `json:"use_cookie"`
}

type goldenWSStep struct {
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Base64 string `json:"base64"`
}

type goldenWSSpec struct {
	Name    string         `json:"name"`
	Path    string         `json:"path"`
	Collect []string       `json:"collect"`
	Steps   []goldenWSStep `json:"steps"`
}

type goldenWSAuthSpec struct {
	Path string `json:"path"`
}

type goldenScenario struct {
	Name     string            `json:"name"`
	Override string            `json:"override"`
	HTTP     []goldenCase      `json:"http"`
	WS       *goldenWSSpec     `json:"ws"`
	WSAuth   *goldenWSAuthSpec `json:"ws_auth"`
}

type goldenCases struct {
	Scenarios []goldenScenario `json:"scenarios"`
}

func TestGolden(t *testing.T) {
	goldenDir, err := filepath.Abs(filepath.Join("testdata", "golden"))
	if err != nil {
		t.Fatal(err)
	}
	var cases goldenCases
	readJSONFile(t, filepath.Join(goldenDir, "cases.json"), &cases)

	for _, scenario := range cases.Scenarios {
		scenario := scenario
		t.Run(scenario.Name, func(t *testing.T) {
			runGoldenScenario(t, goldenDir, scenario)
		})
	}
}

func runGoldenScenario(t *testing.T, goldenDir string, scenario goldenScenario) {
	t.Helper()

	t.Setenv("PIKVMGO_ETC_PREFIX", filepath.Join(goldenDir, "fakes"))
	t.Setenv("PIKVMGO_SYSFS_PREFIX", filepath.Join(goldenDir, "fakes"))
	t.Setenv("PIKVMGO_PROCFS_PREFIX", filepath.Join(goldenDir, "fakes"))

	dir, err := os.MkdirTemp("", "g")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")

	cfg := loadGoldenConfig(t, goldenDir, scenario.Override, sock)
	fake := newGoldenHID(t, filepath.Join(goldenDir, "fixtures", "hid.json"))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := NewWithHid(cfg, logger, fake)
	if err != nil {
		t.Fatalf("NewWithHid() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run() error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	}()
	waitSocket(t, sock)

	runGoldenWS(t, goldenDir, scenario, sock, fake)
	runGoldenHTTP(t, goldenDir, scenario, sock)
	runGoldenWSAuth(t, goldenDir, scenario, sock)
}

func loadGoldenConfig(t *testing.T, goldenDir, overrideName, sock string) *config.Section {
	t.Helper()

	main, err := config.LoadFile(filepath.Join(goldenDir, "config", "main.yaml"))
	if err != nil {
		t.Fatalf("load main config: %v", err)
	}
	override, err := config.LoadFile(filepath.Join(goldenDir, overrideName))
	if err != nil {
		t.Fatalf("load override config: %v", err)
	}
	override = localizeGolden(override, goldenDir).(map[string]any)

	kvmdSection, _ := override["kvmd"].(map[string]any)
	serverSection, _ := kvmdSection["server"].(map[string]any)
	serverSection["unix"] = sock
	serverSection["unix_rm"] = true
	serverSection["unix_mode"] = 0o600

	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, override, scheme, goldenPluginOptions); err != nil {
		t.Fatalf("PatchDynamic() error: %v", err)
	}
	cfg, err := config.Make(main, override, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	return cfg
}

func goldenPluginOptions(section, name string) (config.Scheme, error) {
	switch section {
	case "auth":
		return authregistry.Options(section, name)
	case "hid":
		return hidregistry.Options(section, name)
	case "atx":
		return atxregistry.Options(section, name)
	case "msd":
		return msdregistry.Options(section, name)
	default:
		return nil, fmt.Errorf("unknown plugin %q/%q", section, name)
	}
}

func localizeGolden(value any, goldenDir string) any {
	switch typed := value.(type) {
	case string:
		if typed == "/golden" {
			return goldenDir
		}
		if strings.HasPrefix(typed, "/golden/") {
			return filepath.Join(goldenDir, strings.TrimPrefix(typed, "/golden/"))
		}
		return typed
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = localizeGolden(item, goldenDir)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = localizeGolden(item, goldenDir)
		}
		return out
	default:
		return value
	}
}

// --- HTTP ---

var authTokenRe = regexp.MustCompile(`auth_token=[0-9a-f]{64}`)

func runGoldenHTTP(t *testing.T, goldenDir string, scenario goldenScenario, sock string) {
	t.Helper()

	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	var token string

	for _, item := range scenario.HTTP {
		var body io.Reader
		if item.Form != nil {
			body = strings.NewReader(*item.Form)
		}
		req, err := http.NewRequest(item.Method, "http://unix"+item.Path, body)
		if err != nil {
			t.Fatalf("%s: build request: %v", item.Name, err)
		}
		if item.Form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for key, value := range item.Headers {
			req.Header.Set(key, value)
		}
		if item.UseCookie {
			if token == "" {
				t.Fatalf("%s: no login cookie was captured", item.Name)
			}
			req.Header.Set("Cookie", "auth_token="+token)
		}

		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: request failed: %v", item.Name, err)
		}
		raw, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("%s: read body: %v", item.Name, err)
		}

		record := map[string]any{
			"status":  float64(resp.StatusCode),
			"headers": responseHeaders(resp.Header),
			"body":    decodeBody(raw, resp.Header.Get("Content-Type")),
		}
		if item.SaveCookie {
			for _, cookie := range resp.Header.Values("Set-Cookie") {
				if match := authTokenRe.FindString(cookie); match != "" {
					token = strings.TrimPrefix(match, "auth_token=")
					break
				}
			}
			if token == "" {
				t.Fatalf("%s: no auth token in response", item.Name)
			}
		}

		wantPath := filepath.Join(goldenDir, "http", scenario.Name, item.Name+".json")
		want := readJSONAny(t, wantPath)
		got := normalizeGolden(record, nil)
		want = normalizeGolden(want, nil)
		if !reflect.DeepEqual(got, want) {
			describeMismatch(t, "HTTP "+item.Name, got, want)
			if *goldenUpdate {
				writeActualJSON(t, filepath.Join(goldenDir, "_actual", "http", scenario.Name, item.Name+".json"), record)
			}
		}
	}
}

func responseHeaders(headers http.Header) map[string]any {
	out := map[string]any{}
	if value := headers.Get("Content-Type"); value != "" {
		out["content-type"] = value
	}
	if value := headers.Get("Location"); value != "" {
		out["location"] = value
	}
	if cookies := headers.Values("Set-Cookie"); len(cookies) > 0 {
		items := make([]any, len(cookies))
		for i, cookie := range cookies {
			items[i] = cookie
		}
		out["set-cookie"] = items
	}
	return out
}

func decodeBody(raw []byte, contentType string) any {
	var value any
	if err := json.Unmarshal(raw, &value); err == nil {
		return value
	}
	return map[string]any{
		"text":         string(raw),
		"base64":       base64.StdEncoding.EncodeToString(raw),
		"content_type": contentType,
	}
}

// --- WebSocket ---

func runGoldenWS(t *testing.T, goldenDir string, scenario goldenScenario, sock string, fake *goldenHID) {
	t.Helper()
	if scenario.WS == nil {
		return
	}
	spec := scenario.WS

	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 5 * time.Second,
	}
	conn, _, err := dialer.Dial("ws://unix"+spec.Path, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.Close()

	reader := startWSReader(conn)
	events := map[string]any{}
	collectDeadline := time.NewTimer(10 * time.Second)
	defer collectDeadline.Stop()
collect:
	for len(events) < len(spec.Collect) {
		select {
		case frame := <-reader:
			if frame.err != nil {
				t.Fatalf("read ws event: %v", frame.err)
			}
			if frame.event == nil {
				continue
			}
			eventType, _ := frame.event["event_type"].(string)
			if !containsString(spec.Collect, eventType) {
				continue
			}
			if _, exists := events[eventType]; !exists {
				events[eventType] = frame.event
			}
		case <-collectDeadline.C:
			break collect
		}
	}
	for _, name := range spec.Collect {
		if _, ok := events[name]; !ok {
			t.Fatalf("missing ws event %q; got %v", name, mapKeys(events))
		}
	}

	gotEvents := map[string]any{}
	for name, event := range events {
		gotEvents[name] = event
	}

	// Input steps. The daemon acknowledges nothing here; the ping/pong at the
	// end proves that the connection survived every frame and that the handlers
	// consumed ops 1..5.
	for _, step := range spec.Steps {
		switch step.Kind {
		case "text":
			if err := conn.WriteMessage(websocket.TextMessage, []byte(step.Text)); err != nil {
				t.Fatalf("write text: %v", err)
			}
		case "binary":
			data, err := base64.StdEncoding.DecodeString(step.Base64)
			if err != nil {
				t.Fatalf("decode binary step: %v", err)
			}
			if err := conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
				t.Fatalf("write binary: %v", err)
			}
		default:
			t.Fatalf("unknown step kind %q", step.Kind)
		}
	}

	var transcript []any
	pongs, binary := 0, 0
	stepDeadline := time.NewTimer(5 * time.Second)
	defer stepDeadline.Stop()
steps:
	for pongs < 2 || binary < 1 {
		select {
		case frame := <-reader:
			if frame.err != nil {
				t.Fatalf("read ws transcript: %v", frame.err)
			}
			if frame.event != nil && frame.event["event_type"] == "pong" {
				transcript = append(transcript, map[string]any{
					"type":  "text",
					"event": frame.event,
				})
				pongs++
				continue
			}
			if frame.binary != "" {
				transcript = append(transcript, map[string]any{
					"type": "binary",
					"data": frame.binary,
				})
				binary++
			}
		case <-stepDeadline.C:
			break steps
		}
	}
	if pongs != 2 || binary != 1 {
		t.Fatalf("unexpected ws transcript: pongs=%d binary=%d", pongs, binary)
	}

	record := map[string]any{
		"events":     gotEvents,
		"transcript": transcript,
	}
	wantPath := filepath.Join(goldenDir, "ws", scenario.Name+".json")
	want := readJSONAny(t, wantPath)
	got := normalizeGolden(record, nil)
	want = normalizeGolden(want, nil)
	if !reflect.DeepEqual(got, want) {
		describeMismatch(t, "WS "+spec.Name, got, want)
		if *goldenUpdate {
			writeActualJSON(t, filepath.Join(goldenDir, "_actual", "ws", scenario.Name+".json"), record)
		}
	}

	// Ops 1..5 plus the text inputs must have reached the HID backend.
	if keys := fake.keyCount(); keys < 2 {
		t.Fatalf("expected at least 2 key events, got %d", keys)
	}
	if buttons := fake.buttonCount(); buttons < 2 {
		t.Fatalf("expected at least 2 mouse button events, got %d", buttons)
	}
	if moves := fake.moveCount(); moves < 2 {
		t.Fatalf("expected at least 2 mouse moves, got %d", moves)
	}
	if deltas := fake.deltaCount(); deltas < 3 {
		t.Fatalf("expected at least 3 delta events, got %d", deltas)
	}
}

type wsFrame struct {
	event  map[string]any
	binary string
	err    error
}

// startWSReader runs a single reader goroutine. gorilla/websocket does not
// allow reading again after a read deadline has expired, so the test must never
// poll with deadlines; it selects on this channel instead.
func startWSReader(conn *websocket.Conn) <-chan wsFrame {
	out := make(chan wsFrame)
	go func() {
		for {
			messageType, data, err := conn.ReadMessage()
			if err != nil {
				out <- wsFrame{err: err}
				return
			}
			switch messageType {
			case websocket.TextMessage:
				var event map[string]any
				if err := json.Unmarshal(data, &event); err == nil {
					out <- wsFrame{event: event}
				}
			case websocket.BinaryMessage:
				out <- wsFrame{binary: fmt.Sprintf("%x", data)}
			}
		}
	}()
	return out
}

func runGoldenWSAuth(t *testing.T, goldenDir string, scenario goldenScenario, sock string) {
	t.Helper()
	if scenario.WSAuth == nil {
		return
	}
	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 5 * time.Second,
	}
	conn, resp, err := dialer.Dial("ws://unix"+scenario.WSAuth.Path, nil)
	if err == nil {
		_ = conn.Close()
		t.Fatal("websocket without credentials unexpectedly succeeded")
	}
	if resp == nil {
		t.Fatalf("websocket handshake failed without an HTTP response: %v", err)
	}
	got := map[string]any{"status": float64(resp.StatusCode)}
	want := readJSONAny(t, filepath.Join(goldenDir, "ws", scenario.Name+"-auth.json"))
	if !reflect.DeepEqual(got, want) {
		describeMismatch(t, "WS auth", got, want)
	}
}

// --- normalization ---

func normalizeGolden(value any, path []string) any {
	switch typed := value.(type) {
	case map[string]any:
		if isPlainTextBody(typed) {
			out := make(map[string]any, len(typed))
			text, _ := typed["text"].(string)
			text = normalizePrometheusText(text)
			for key, item := range typed {
				switch key {
				case "text":
					out[key] = text
				case "base64":
					out[key] = base64.StdEncoding.EncodeToString([]byte(text))
				default:
					out[key] = normalizeGolden(item, append(path, key))
				}
			}
			return out
		}
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if key == "set-cookie" {
				out[key] = normalizeCookies(item)
				continue
			}
			out[key] = normalizeGolden(item, append(path, key))
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = normalizeGolden(item, path)
		}
		return out
	case string:
		if hasPathSuffix(path, "node", "host") || hasPathSegment(path, "kernel") {
			return "<string>"
		}
		return typed
	case bool:
		if len(path) > 0 && path[len(path)-1] == "online" {
			return "<bool>"
		}
		return typed
	case float64:
		if len(path) > 0 && path[len(path)-1] == "inactivity" {
			return "<number>"
		}
		if hasPathSuffix(path, "health", "cpu", "percent") || hasPathSegmentPair(path, "health", "mem") {
			return "<number>"
		}
		return typed
	default:
		return value
	}
}

var prometheusVolatileRe = regexp.MustCompile(`(?m)^(pikvm_hw_(?:cpu|mem|temp|uptime)(?:_\w+)*)\s+\S+$`)

func isPlainTextBody(value map[string]any) bool {
	contentType, _ := value["content_type"].(string)
	_, hasText := value["text"]
	return hasText && strings.HasPrefix(contentType, "text/plain")
}

func normalizePrometheusText(text string) string {
	return prometheusVolatileRe.ReplaceAllString(text, "$1 <number>")
}

func normalizeCookies(value any) any {
	items, ok := value.([]any)
	if !ok {
		return value
	}
	out := make([]any, len(items))
	for i, item := range items {
		text, ok := item.(string)
		if !ok {
			out[i] = item
			continue
		}
		parts := strings.Split(text, "; ")
		for j := range parts {
			if authTokenRe.MatchString(parts[j]) {
				parts[j] = authTokenRe.ReplaceAllString(parts[j], "auth_token=<token>")
			}
		}
		// Cookie attribute order is not part of the contract; aiohttp and
		// net/http emit the same attributes in different order.
		if len(parts) > 1 {
			sort.Strings(parts[1:])
		}
		out[i] = strings.Join(parts, "; ")
	}
	return out
}

func hasPathSuffix(path []string, suffix ...string) bool {
	if len(path) < len(suffix) {
		return false
	}
	offset := len(path) - len(suffix)
	for i, part := range suffix {
		if path[offset+i] != part {
			return false
		}
	}
	return true
}

func hasPathSegment(path []string, segment string) bool {
	for _, part := range path {
		if part == segment {
			return true
		}
	}
	return false
}

func hasPathSegmentPair(path []string, first, second string) bool {
	for i := 0; i+1 < len(path); i++ {
		if path[i] == first && path[i+1] == second {
			return true
		}
	}
	return false
}

// --- helpers ---

func readJSONFile(t *testing.T, path string, out any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

func readJSONAny(t *testing.T, path string) any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v", path, err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode golden %s: %v", path, err)
	}
	return out
}

func writeActualJSON(t *testing.T, path string, value any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Error(err)
		return
	}
	data, err := json.MarshalIndent(value, "", "    ")
	if err != nil {
		t.Error(err)
		return
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Error(err)
	}
}

func describeMismatch(t *testing.T, name string, got, want any) {
	t.Helper()
	gotJSON, _ := json.MarshalIndent(got, "", "    ")
	wantJSON, _ := json.MarshalIndent(want, "", "    ")
	t.Errorf("%s mismatch\n--- got ---\n%s\n--- want (from Python) ---\n%s", name, gotJSON, wantJSON)
}

func containsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func mapKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	return out
}

// --- fake HID ---

type goldenHID struct {
	*hid.Base

	state map[string]any

	mu      sync.Mutex
	keys    int
	buttons int
	moves   int
	deltas  int
}

func newGoldenHID(t *testing.T, fixture string) *goldenHID {
	t.Helper()
	var state map[string]any
	readJSONFile(t, fixture, &state)
	fake := &goldenHID{state: state}
	fake.Base = hid.NewBase(nil)
	fake.Base.SetDriver(fake)
	fake.Base.SetSnapshot(fake.GetState)
	return fake
}

func (f *goldenHID) Start(context.Context) error           { return nil }
func (f *goldenHID) Cleanup() error                        { f.Base.Cleanup(); return nil }
func (f *goldenHID) Reset() error                          { return nil }
func (f *goldenHID) SetConnected(bool)                     {}
func (f *goldenHID) SetParams(_, _ *string, _ *bool) error { return nil }
func (f *goldenHID) GetState() map[string]any              { return f.state }

func (f *goldenHID) SendKeyEventRaw(int, bool)         { f.mu.Lock(); f.keys++; f.mu.Unlock() }
func (f *goldenHID) SendMouseButtonEventRaw(int, bool) { f.mu.Lock(); f.buttons++; f.mu.Unlock() }
func (f *goldenHID) SendMouseMoveEventRaw(int, int)    { f.mu.Lock(); f.moves++; f.mu.Unlock() }
func (f *goldenHID) SendMouseRelativeEventRaw(int, int) {
	f.mu.Lock()
	f.deltas++
	f.mu.Unlock()
}
func (f *goldenHID) SendMouseWheelEventRaw(int, int) {
	f.mu.Lock()
	f.deltas++
	f.mu.Unlock()
}
func (f *goldenHID) ClearEventsRaw() {}

func (f *goldenHID) keyCount() int    { f.mu.Lock(); defer f.mu.Unlock(); return f.keys }
func (f *goldenHID) buttonCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.buttons }
func (f *goldenHID) moveCount() int   { f.mu.Lock(); defer f.mu.Unlock(); return f.moves }
func (f *goldenHID) deltaCount() int  { f.mu.Lock(); defer f.mu.Unlock(); return f.deltas }
