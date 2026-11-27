// Package ustreamer is the Go client for the ustreamer HTTP API used by the
// media and VNC daemons.
package ustreamer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htclient"
)

// V4L2 pixel formats used by ustreamer.
const (
	FormatJPEG  = 1195724874 // V4L2_PIX_FMT_JPEG
	FormatH264  = 875967048  // V4L2_PIX_FMT_H264
	FormatMJPEG = 1196444237 // V4L2_PIX_FMT_MJPEG
)

// IsDiff reports whether a format only encodes differences between frames.
func IsDiff(format int) bool { return format == FormatH264 }

// StreamerError is the base error for streamer client failures.
type StreamerError struct{ Msg string }

func (e *StreamerError) Error() string { return e.Msg }

// StreamerTempError means the streamer can be retried or a fallback can be
// used.
type StreamerTempError struct{ Err error }

func (e *StreamerTempError) Error() string { return e.Err.Error() }
func (e *StreamerTempError) Unwrap() error { return e.Err }

// StreamerPermError means the streamer/sink cannot work.
type StreamerPermError struct{ Err error }

func (e *StreamerPermError) Error() string { return e.Err.Error() }
func (e *StreamerPermError) Unwrap() error { return e.Err }

// Tempf builds a StreamerTempError.
func Tempf(format string, args ...any) error {
	return &StreamerTempError{Err: fmt.Errorf(format, args...)}
}

// Permf builds a StreamerPermError.
func Permf(format string, args ...any) error {
	return &StreamerPermError{Err: fmt.Errorf(format, args...)}
}

// Options configures a ustreamer client.
type Options struct {
	UnixPath  string
	Timeout   time.Duration
	UserAgent string
}

// Client speaks to ustreamer over its Unix socket.
type Client struct {
	opts       Options
	http       *htclient.Client
	streamHTTP *http.Client
}

// NewClient builds a ustreamer client.
func NewClient(opts Options) *Client {
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Second
	}
	if opts.UserAgent == "" {
		opts.UserAgent = htclient.UserAgent("KVMD")
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: opts.Timeout}
			return dialer.DialContext(ctx, "unix", opts.UnixPath)
		},
		ResponseHeaderTimeout: opts.Timeout,
	}
	return &Client{
		opts: opts,
		http: htclient.NewClient(htclient.ClientOptions{
			UnixPath:  opts.UnixPath,
			Timeout:   opts.Timeout,
			UserAgent: opts.UserAgent,
		}),
		streamHTTP: &http.Client{Transport: transport},
	}
}

// OptionsFromConfig reads the ustreamer client options from a resolved config.
func OptionsFromConfig(root *config.Section, app string) Options {
	if app == "" {
		app = "KVMD"
	}
	if strings.HasPrefix(app, "-") {
		// Python passes raw app names like "-VNC"; BaseHttpClient turns them
		// into "KVMD-VNC/<version>".
		app = "KVMD" + app
	}
	opts := Options{UserAgent: htclient.UserAgent(app)}
	if root == nil {
		return opts
	}
	if kvmd := root.Section("kvmd"); kvmd != nil {
		if streamer := kvmd.Section("streamer"); streamer != nil {
			opts.UnixPath = streamer.String("unix")
		}
	}
	if clients := root.Section("clients"); clients != nil {
		if streamer := clients.Section("streamer"); streamer != nil {
			if httpCfg := streamer.Section("http"); httpCfg != nil {
				opts.Timeout = time.Duration(httpCfg.Float("timeout") * float64(time.Second))
			}
		}
	}
	return opts
}

// NewFromConfig builds a client from a resolved configuration.
func NewFromConfig(root *config.Section, app string) *Client {
	return NewClient(OptionsFromConfig(root, app))
}

// Close releases idle HTTP connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// GetState calls GET /state and returns its result.
func (c *Client) GetState(ctx context.Context) (map[string]any, error) {
	resp, err := c.http.Get(ctx, "/state", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := htclient.RaiseNot200(resp); err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if result, ok := payload["result"].(map[string]any); ok {
		return result, nil
	}
	// Some ustreamer builds return the state map directly.
	return payload, nil
}

// Snapshot is a single still frame plus its ustreamer metadata.
type Snapshot struct {
	Online  bool
	Width   int
	Height  int
	Headers http.Header
	Data    []byte
}

// TakeSnapshot calls GET /snapshot with the given timeout.
func (c *Client) TakeSnapshot(ctx context.Context, timeout time.Duration) (*Snapshot, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	resp, err := c.http.Get(ctx, "/snapshot", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := htclient.RaiseNot200(resp); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	online := resp.Header.Get("X-UStreamer-Online") == "true"
	width, _ := strconv.Atoi(resp.Header.Get("X-UStreamer-Width"))
	height, _ := strconv.Atoi(resp.Header.Get("X-UStreamer-Height"))
	return &Snapshot{
		Online:  online,
		Width:   width,
		Height:  height,
		Headers: resp.Header.Clone(),
		Data:    data,
	}, nil
}

// Frame is one frame from the MJPEG HTTP stream.
type Frame struct {
	Online bool
	Width  int
	Height int
	Data   []byte
	Format int
}

// Stream is a live multipart/x-mixed-replace JPEG stream.
type Stream struct {
	response *http.Response
	reader   *multipart.Reader
}

// timeoutReader bounds every Read with a per-read timeout, like aiohttp's
// sock_read option in the Python client. A stalled ustreamer would otherwise
// block ReadFrame forever on a still-open socket.
type timeoutReader struct {
	r       io.Reader
	timeout time.Duration
}

type readResult struct {
	data []byte
	err  error
}

func (t *timeoutReader) Read(p []byte) (int, error) {
	if t.timeout <= 0 {
		return t.r.Read(p)
	}
	ch := make(chan readResult, 1)
	go func() {
		buf := make([]byte, len(p))
		n, err := t.r.Read(buf)
		ch <- readResult{data: buf[:n], err: err}
	}()
	timer := time.NewTimer(t.timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		copy(p, res.data)
		return len(res.data), res.err
	case <-timer.C:
		return 0, os.ErrDeadlineExceeded
	}
}

// Reading opens GET /stream?extra_headers=1. The context controls the stream
// lifetime: cancelling it aborts blocking frame reads.
func (c *Client) Reading(ctx context.Context) (*Stream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/stream?extra_headers=1", nil)
	if err != nil {
		return nil, Tempf("stream request: %v", err)
	}
	req.Header.Set("User-Agent", c.opts.UserAgent)
	resp, err := c.streamHTTP.Do(req)
	if err != nil {
		return nil, Tempf("%v", err)
	}
	if err := htclient.RaiseNot200(resp); err != nil {
		return nil, Tempf("%v", err)
	}
	_, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		_ = resp.Body.Close()
		return nil, Tempf("invalid multipart content type: %q", resp.Header.Get("Content-Type"))
	}
	return &Stream{
		response: resp,
		reader:   multipart.NewReader(&timeoutReader{r: resp.Body, timeout: c.opts.Timeout}, params["boundary"]),
	}, nil
}

// ReadFrame reads the next JPEG frame. keyRequired is accepted for API
// compatibility with memsink; HTTP JPEG streams always contain whole frames.
func (s *Stream) ReadFrame(keyRequired bool) (*Frame, error) {
	_ = keyRequired
	part, err := s.reader.NextPart()
	if err != nil {
		if err == io.EOF {
			return nil, Tempf("reached EOF")
		}
		return nil, Tempf("%v", err)
	}
	defer part.Close()

	data, err := io.ReadAll(part)
	if err != nil {
		return nil, Tempf("%v", err)
	}
	if len(data) == 0 {
		return nil, Tempf("reached EOF")
	}

	onlineHeader := part.Header.Get("X-UStreamer-Online")
	if onlineHeader == "" {
		return nil, Tempf("missing X-UStreamer-Online header")
	}
	width, err := strconv.Atoi(part.Header.Get("X-UStreamer-Width"))
	if err != nil {
		return nil, Tempf("invalid X-UStreamer-Width: %v", err)
	}
	height, err := strconv.Atoi(part.Header.Get("X-UStreamer-Height"))
	if err != nil {
		return nil, Tempf("invalid X-UStreamer-Height: %v", err)
	}
	return &Frame{
		Online: onlineHeader == "true",
		Width:  width,
		Height: height,
		Data:   data,
		Format: FormatJPEG,
	}, nil
}

// Close closes the stream and the underlying HTTP response.
func (s *Stream) Close() error {
	if s == nil || s.response == nil {
		return nil
	}
	return s.response.Body.Close()
}

// String renders the client for logs.
func (c *Client) String() string {
	return fmt.Sprintf("UStreamerClient(%s)", c.opts.UnixPath)
}

// CheckFormat verifies that a memsink/HTTP frame matches the expected format.
func CheckFormat(expected, actual int) error {
	if actual == FormatMJPEG {
		actual = FormatJPEG
	}
	if actual != expected {
		return Permf("invalid sink format: %d", actual)
	}
	return nil
}

// FormatName returns a human-readable format name.
func FormatName(format int) string {
	switch format {
	case FormatJPEG:
		return "jpeg"
	case FormatH264:
		return "h264"
	case FormatMJPEG:
		return "mjpeg"
	default:
		return strings.ToLower(strconv.Itoa(format))
	}
}
