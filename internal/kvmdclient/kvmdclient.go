// Package kvmdclient is the typed Go client for the kvmd HTTP and WebSocket
// API. It replaces the ad-hoc request handling in kvmd/clients/kvmd.py and is
// shared by the IPMI, media and VNC daemons.
package kvmdclient

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htclient"
)

// Options configures a kvmd client.
type Options struct {
	UnixPath  string
	Timeout   time.Duration
	UserAgent string
	// Headers are added to every HTTP and WebSocket request. Per-request
	// headers override them.
	Headers http.Header
}

// Client is a typed kvmd API client. Its sub-clients mirror the Python
// KvmdClientSession: Auth, Streamer, Hid, Atx and Switch.
type Client struct {
	opts Options
	http *htclient.Client

	Auth     *AuthAPI
	Streamer *StreamerAPI
	Hid      *HidAPI
	Atx      *AtxAPI
	Switch   *SwitchAPI
}

// NewClient builds a client for a kvmd Unix socket.
func NewClient(opts Options) *Client {
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Second
	}
	if opts.UserAgent == "" {
		opts.UserAgent = htclient.UserAgent("KVMD")
	} else if strings.HasPrefix(opts.UserAgent, "-") {
		opts.UserAgent = htclient.UserAgent("KVMD" + opts.UserAgent)
	}
	c := &Client{
		opts: opts,
		http: htclient.NewClient(htclient.ClientOptions{
			UnixPath:  opts.UnixPath,
			Timeout:   opts.Timeout,
			UserAgent: opts.UserAgent,
			Headers:   opts.Headers,
		}),
	}
	c.Auth = &AuthAPI{client: c}
	c.Streamer = &StreamerAPI{client: c}
	c.Hid = &HidAPI{client: c}
	c.Atx = &AtxAPI{client: c}
	c.Switch = &SwitchAPI{client: c}
	return c
}

// OptionsFromConfig reads the kvmd client options from a resolved config.
func OptionsFromConfig(root *config.Section, app string) Options {
	if app == "" {
		app = "KVMD"
	}
	if strings.HasPrefix(app, "-") {
		// Python's make_streamer_client/make_kvmd_client receive raw names
		// like "-VNC" and BaseHttpClient prefixes them with "KVMD".
		app = "KVMD" + app
	}
	opts := Options{UserAgent: htclient.UserAgent(app)}
	if root == nil {
		return opts
	}
	if kvmd := root.Section("kvmd"); kvmd != nil {
		if server := kvmd.Section("server"); server != nil {
			opts.UnixPath = server.String("unix")
		}
	}
	if clients := root.Section("clients"); clients != nil {
		if kvmd := clients.Section("kvmd"); kvmd != nil {
			opts.Timeout = time.Duration(kvmd.Float("timeout") * float64(time.Second))
		}
	}
	return opts
}

// NewFromConfig builds a client from a resolved configuration.
func NewFromConfig(root *config.Section, app string) *Client {
	return NewClient(OptionsFromConfig(root, app))
}

// WithAuth returns a new client that sends the given KVMD credentials with
// every HTTP and WebSocket request. Empty credentials keep the original
// headers (VNCAuth relies on Unix-socket peer credentials instead).
func (c *Client) WithAuth(user, passwd string) *Client {
	opts := c.opts
	if opts.Headers == nil {
		opts.Headers = make(http.Header)
	} else {
		opts.Headers = opts.Headers.Clone()
	}
	if user != "" || passwd != "" {
		opts.Headers.Set("X-KVMD-User", user)
		opts.Headers.Set("X-KVMD-Passwd", passwd)
	}
	return NewClient(opts)
}

// Close releases idle HTTP connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// HTTP exposes the underlying raw client for callers that need an endpoint
// not covered by the typed API.
func (c *Client) HTTP() *htclient.Client { return c.http }

// AuthAPI implements the /auth endpoints.
type AuthAPI struct{ client *Client }

// Check calls /auth/check. Missing or invalid credentials are reported as
// (false, nil), matching kvmd client behavior.
func (a *AuthAPI) Check(ctx context.Context, user, passwd string) (bool, error) {
	headers := http.Header{
		"X-KVMD-User":   []string{user},
		"X-KVMD-Passwd": []string{passwd},
	}
	resp, err := a.client.http.DoHeaders(ctx, http.MethodGet, "/auth/check", nil, nil, "", headers)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return false, nil
	default:
		return false, htclient.RaiseNot200(resp)
	}
}

// StreamerAPI implements the /streamer endpoints.
type StreamerAPI struct{ client *Client }

// GetState returns GET /streamer's result.
func (s *StreamerAPI) GetState(ctx context.Context) (map[string]any, error) {
	return s.client.http.GetResult(ctx, "/streamer", nil)
}

// SetParams applies streamer parameters; nil values are omitted.
func (s *StreamerAPI) SetParams(ctx context.Context, quality, desiredFPS *int) error {
	query := url.Values{}
	if quality != nil {
		query.Set("quality", strconv.Itoa(*quality))
	}
	if desiredFPS != nil {
		query.Set("desired_fps", strconv.Itoa(*desiredFPS))
	}
	resp, err := s.client.http.Post(ctx, "/streamer/set_params", query, nil, "")
	if err != nil {
		return err
	}
	return closeResponse(resp)
}

// Keymaps is the result of GET /hid/keymaps.
type Keymaps struct {
	Default   string
	Available []string
}

// HidAPI implements the /hid endpoints.
type HidAPI struct{ client *Client }

// GetKeymaps returns the default and available keyboard layouts.
func (h *HidAPI) GetKeymaps(ctx context.Context) (Keymaps, error) {
	result, err := h.client.http.GetResult(ctx, "/hid/keymaps", nil)
	if err != nil {
		return Keymaps{}, err
	}
	keymaps, _ := result["keymaps"].(map[string]any)
	out := Keymaps{}
	out.Default, _ = keymaps["default"].(string)
	switch available := keymaps["available"].(type) {
	case []any:
		out.Available = make([]string, 0, len(available))
		for _, item := range available {
			if name, ok := item.(string); ok {
				out.Available = append(out.Available, name)
			}
		}
	case []string:
		out.Available = append([]string(nil), available...)
	}
	return out, nil
}

// Print sends text to /hid/print.
func (h *HidAPI) Print(ctx context.Context, text string, limit int, keymapName string) error {
	query := url.Values{}
	query.Set("limit", strconv.Itoa(limit))
	query.Set("keymap", keymapName)
	resp, err := h.client.http.Post(ctx, "/hid/print", query, strings.NewReader(text), "text/plain; charset=utf-8")
	if err != nil {
		return err
	}
	return closeResponse(resp)
}

// SetParams applies HID output parameters; nil values are omitted.
func (h *HidAPI) SetParams(ctx context.Context, keyboardOutput, mouseOutput *string) error {
	query := url.Values{}
	if keyboardOutput != nil {
		query.Set("keyboard_output", *keyboardOutput)
	}
	if mouseOutput != nil {
		query.Set("mouse_output", *mouseOutput)
	}
	resp, err := h.client.http.Post(ctx, "/hid/set_params", query, nil, "")
	if err != nil {
		return err
	}
	return closeResponse(resp)
}

// AtxAPI implements the /atx endpoints.
type AtxAPI struct{ client *Client }

// GetState returns GET /atx's result.
func (a *AtxAPI) GetState(ctx context.Context) (map[string]any, error) {
	return a.client.http.GetResult(ctx, "/atx", nil)
}

// SwitchPower calls /atx/power. A busy ATX (409) is reported as (false, nil).
func (a *AtxAPI) SwitchPower(ctx context.Context, action string) (bool, error) {
	query := url.Values{"action": []string{action}}
	resp, err := a.client.http.Post(ctx, "/atx/power", query, nil, "")
	if err != nil {
		return false, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		_ = resp.Body.Close()
		return true, nil
	case http.StatusConflict:
		_ = resp.Body.Close()
		return false, nil
	default:
		return false, htclient.RaiseNot200(resp)
	}
}

// SwitchAPI implements the /switch endpoints used by multi-port KVMs.
type SwitchAPI struct{ client *Client }

// SetActivePrev switches to the previous port.
func (s *SwitchAPI) SetActivePrev(ctx context.Context) error {
	resp, err := s.client.http.Post(ctx, "/switch/set_active_prev", nil, nil, "")
	if err != nil {
		return err
	}
	return closeResponse(resp)
}

// SetActiveNext switches to the next port.
func (s *SwitchAPI) SetActiveNext(ctx context.Context) error {
	resp, err := s.client.http.Post(ctx, "/switch/set_active_next", nil, nil, "")
	if err != nil {
		return err
	}
	return closeResponse(resp)
}

// SetActive switches to a specific port.
func (s *SwitchAPI) SetActive(ctx context.Context, port float64) error {
	query := url.Values{"port": []string{strconv.FormatFloat(port, 'f', -1, 64)}}
	resp, err := s.client.http.Post(ctx, "/switch/set_active", query, nil, "")
	if err != nil {
		return err
	}
	return closeResponse(resp)
}

// WsSession is a typed kvmd WebSocket session.
type WsSession struct {
	*htclient.WsClient
}

// Ws connects to /ws. stream=true asks kvmd to start the video stream for
// the lifetime of the session.
func (c *Client) Ws(stream bool) (*WsSession, error) {
	query := url.Values{"stream": []string{strconv.Itoa(boolInt(stream))}}
	header := c.opts.Headers.Clone()
	if header == nil {
		header = make(http.Header)
	}
	header.Set("User-Agent", c.opts.UserAgent)
	ws, err := htclient.DialWs(htclient.WsOptions{
		UnixPath:         c.opts.UnixPath,
		Path:             "/ws?" + query.Encode(),
		Header:           header,
		HandshakeTimeout: c.opts.Timeout,
	})
	if err != nil {
		return nil, err
	}
	return &WsSession{WsClient: ws}, nil
}

// SendKeyEvent sends an absolute evdev key event (WS op 1).
func (w *WsSession) SendKeyEvent(key int, state bool) error {
	mask := byte(0x80)
	if state {
		mask |= 0x01
	}
	payload := []byte{mask, byte(key >> 8), byte(key)}
	return w.SendBin(1, payload)
}

// SendMouseButtonEvent sends a mouse button event (WS op 2).
func (w *WsSession) SendMouseButtonEvent(button int, state bool) error {
	mask := byte(0x80)
	if state {
		mask |= 0x01
	}
	payload := []byte{mask, byte(button >> 8), byte(button)}
	return w.SendBin(2, payload)
}

// SendMouseMoveEvent sends absolute mouse coordinates (WS op 3).
func (w *WsSession) SendMouseMoveEvent(x, y int) error {
	payload := []byte{byte(x >> 8), byte(x), byte(y >> 8), byte(y)}
	return w.SendBin(3, payload)
}

// SendMouseRelativeEvent sends a relative mouse movement (WS op 4).
func (w *WsSession) SendMouseRelativeEvent(dx, dy int) error {
	return w.SendBin(4, []byte{0, byte(int8(clampInt8(dx))), byte(int8(clampInt8(dy)))})
}

// SendMouseWheelEvent sends a mouse wheel delta (WS op 5).
func (w *WsSession) SendMouseWheelEvent(dx, dy int) error {
	return w.SendBin(5, []byte{0, byte(int8(clampInt8(dx))), byte(int8(clampInt8(dy)))})
}

// ReadEvent reads the next textual event.
func (w *WsSession) ReadEvent() (string, map[string]any, error) {
	return w.WsClient.ReadEvent()
}

// ReadBin reads the next binary frame.
func (w *WsSession) ReadBin() (byte, []byte, error) {
	return w.WsClient.ReadBin()
}

// SendEvent sends a textual event.
func (w *WsSession) SendEvent(eventType string, event any) error {
	return w.WsClient.SendEvent(eventType, event)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func clampInt8(value int) int {
	if value < -128 {
		return -128
	}
	if value > 127 {
		return 127
	}
	return value
}

// String renders a client for logs.
func (c *Client) String() string {
	return fmt.Sprintf("KvmdClient(%s)", c.opts.UnixPath)
}

// Ptr is a tiny helper for optional parameters.
func Ptr[T any](value T) *T { return &value }

func closeResponse(resp *http.Response) error {
	if err := htclient.RaiseNot200(resp); err != nil {
		return err
	}
	return resp.Body.Close()
}
