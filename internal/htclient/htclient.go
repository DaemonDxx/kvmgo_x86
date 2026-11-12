// Package htclient is the Go reimplementation of kvmd/htclient.py and the
// Unix-socket HTTP client base from kvmd/clients.
package htclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pikvm/pikvmgo/internal/version"
)

// UserAgent builds the "App/version" user-agent string used by kvmd daemons.
func UserAgent(app string) string {
	return app + "/" + version.Version
}

// NamedError is an error reported by a remote daemon with a Python-compatible
// class name.
type NamedError struct {
	Name string
	Msg  string
}

func (e *NamedError) Error() string { return e.Msg }

// ErrorName returns the remote error class name.
func (e *NamedError) ErrorName() string { return e.Name }

// ClientResponseError describes a non-200 response.
type ClientResponseError struct {
	Status int
	Reason string
	Name   string
	Msg    string
}

func (e *ClientResponseError) Error() string {
	switch {
	case e.Name != "" && e.Msg != "":
		return fmt.Sprintf("%s: %s (%d %s)", e.Name, e.Msg, e.Status, e.Reason)
	case e.Name != "":
		return fmt.Sprintf("%s (%d %s)", e.Name, e.Status, e.Reason)
	case e.Msg != "":
		return fmt.Sprintf("%s (%d %s)", e.Msg, e.Status, e.Reason)
	default:
		return fmt.Sprintf("%d %s", e.Status, e.Reason)
	}
}

// ErrorName returns the Python-compatible error class name.
func (e *ClientResponseError) ErrorName() string { return "ClientResponseError" }

// ClientOptions configures a Unix-socket HTTP client.
type ClientOptions struct {
	UnixPath  string
	Timeout   time.Duration
	UserAgent string
	// Headers are added to every request. Per-request headers override them.
	Headers http.Header
}

// Client is a small HTTP client that talks to a Unix socket.
type Client struct {
	opts       ClientOptions
	httpClient *http.Client
	baseURL    string
}

// NewClient creates an HTTP client for the given Unix socket.
func NewClient(opts ClientOptions) *Client {
	if opts.UserAgent == "" {
		opts.UserAgent = UserAgent("KVMD")
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", opts.UnixPath)
		},
	}
	opts.Headers = cloneHeader(opts.Headers)
	return &Client{
		opts:       opts,
		httpClient: &http.Client{Transport: transport, Timeout: opts.Timeout},
		baseURL:    "http://localhost",
	}
}

// CloseIdleConnections releases pooled connections.
func (c *Client) CloseIdleConnections() { c.httpClient.CloseIdleConnections() }

func cloneHeader(header http.Header) http.Header {
	if header == nil {
		return nil
	}
	out := make(http.Header, len(header))
	for key, values := range header {
		out[key] = append([]string(nil), values...)
	}
	return out
}

// Get performs a GET request. The caller owns the response body.
func (c *Client) Get(ctx context.Context, path string, query url.Values) (*http.Response, error) {
	return c.Do(ctx, http.MethodGet, path, query, nil, "")
}

// Post performs a POST request. The caller owns the response body.
func (c *Client) Post(ctx context.Context, path string, query url.Values, body io.Reader, contentType string) (*http.Response, error) {
	return c.Do(ctx, http.MethodPost, path, query, body, contentType)
}

// Do performs an HTTP request against the Unix socket.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body io.Reader, contentType string) (*http.Response, error) {
	return c.DoHeaders(ctx, method, path, query, body, contentType, nil)
}

// DoHeaders is Do with additional request headers.
func (c *Client) DoHeaders(
	ctx context.Context,
	method, path string,
	query url.Values,
	body io.Reader,
	contentType string,
	headers http.Header,
) (*http.Response, error) {
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	for key, values := range c.opts.Headers {
		req.Header[key] = append([]string(nil), values...)
	}
	for key, values := range headers {
		req.Header[key] = append([]string(nil), values...)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.opts.UserAgent)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return c.httpClient.Do(req)
}

// GetResult performs GET and decodes the kvmd {"ok":true,"result":...} envelope.
func (c *Client) GetResult(ctx context.Context, path string, query url.Values) (map[string]any, error) {
	resp, err := c.Get(ctx, path, query)
	if err != nil {
		return nil, err
	}
	return decodeResult(resp)
}

// PostResult performs POST and decodes the kvmd {"ok":true,"result":...} envelope.
func (c *Client) PostResult(ctx context.Context, path string, query url.Values) (map[string]any, error) {
	resp, err := c.Post(ctx, path, query, nil, "")
	if err != nil {
		return nil, err
	}
	return decodeResult(resp)
}

// RaiseNot200 closes the response body and returns an error for non-200
// responses, matching htclient.raise_not_200().
func RaiseNot200(resp *http.Response) error {
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	drainAndClose(resp.Body)
	return &ClientResponseError{
		Status: resp.StatusCode,
		Reason: statusReason(resp),
	}
}

// RaiseKnownNot200 closes the response body and parses the kvmd error
// envelope. If the remote error name is listed in known, a *NamedError is
// returned; otherwise a *ClientResponseError is returned.
func RaiseKnownNot200(resp *http.Response, known ...string) error {
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	name, msg := parseErrorEnvelope(resp.Body)
	drainAndClose(resp.Body)
	for _, candidate := range known {
		if candidate == name {
			return &NamedError{Name: name, Msg: msg}
		}
	}
	return &ClientResponseError{
		Status: resp.StatusCode,
		Reason: statusReason(resp),
		Name:   name,
		Msg:    msg,
	}
}

func decodeResult(resp *http.Response) (map[string]any, error) {
	if err := RaiseKnownNot200(resp); err != nil {
		return nil, err
	}
	defer drainAndClose(resp.Body)
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, err
	}
	if !envelope.OK {
		return nil, fmt.Errorf("remote daemon returned ok=false")
	}
	if envelope.Result == nil {
		envelope.Result = map[string]any{}
	}
	return envelope.Result, nil
}

func parseErrorEnvelope(body io.Reader) (string, string) {
	var envelope struct {
		Result struct {
			Error    string `json:"error"`
			ErrorMsg string `json:"error_msg"`
		} `json:"result"`
		Error    string `json:"error"`
		ErrorMsg string `json:"error_msg"`
	}
	if err := json.NewDecoder(body).Decode(&envelope); err != nil {
		return "", ""
	}
	if envelope.Result.Error != "" || envelope.Result.ErrorMsg != "" {
		return envelope.Result.Error, envelope.Result.ErrorMsg
	}
	return envelope.Error, envelope.ErrorMsg
}

func statusReason(resp *http.Response) string {
	if text := http.StatusText(resp.StatusCode); text != "" {
		return text
	}
	_, reason, ok := strings.Cut(resp.Status, " ")
	if ok {
		return reason
	}
	return resp.Status
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
}
