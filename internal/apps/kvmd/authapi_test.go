package kvmd

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/pikvm/pikvmgo/internal/config"
	atxregistry "github.com/pikvm/pikvmgo/internal/plugins/atx/registry"
	"github.com/pikvm/pikvmgo/internal/plugins/auth/htpasswd"
	authregistry "github.com/pikvm/pikvmgo/internal/plugins/auth/registry"
	hidregistry "github.com/pikvm/pikvmgo/internal/plugins/hid/registry"
	msdregistry "github.com/pikvm/pikvmgo/internal/plugins/msd/registry"
)

func testPluginOptions(section, name string) (config.Scheme, error) {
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
		return nil, &unknownPluginError{section: section, name: name}
	}
}

type unknownPluginError struct {
	section string
	name    string
}

func (e *unknownPluginError) Error() string {
	return "Unknown plugin '" + e.section + "/" + e.name + "'"
}

func TestAppAuthAPI(t *testing.T) {
	dir := t.TempDir()
	keymapsDir := filepath.Join(dir, "keymaps")
	if err := writeFile(keymapsDir, "en-us", ""); err != nil {
		t.Fatal(err)
	}
	htpasswdPath := filepath.Join(dir, "htpasswd")
	if err := writeFile(dir, "htpasswd", "alice:"+htpasswd.FormatSSHA512("secret", []byte("salt1234"))+"\n"); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "kvmd.sock")

	main := map[string]any{
		"kvmd": map[string]any{
			"auth": map[string]any{
				"enabled": true,
				"internal": map[string]any{
					"type": "htpasswd",
					"file": htpasswdPath,
				},
				// Do not depend on /etc/kvmd/totp.secret (which exists and is
				// unreadable on some Linux test hosts).
				"totp": map[string]any{"secret": map[string]any{"file": ""}},
			},
			"hid": map[string]any{
				"type":   "ch9329",
				"keymap": filepath.Join(keymapsDir, "en-us"),
			},
			"atx": map[string]any{"type": "disabled"},
			"msd": map[string]any{"type": "disabled"},
			"server": map[string]any{
				"unix":      sock,
				"unix_rm":   true,
				"unix_mode": 0o600,
				"heartbeat": 15.0,
			},
		},
	}
	scheme := config.MakeScheme()
	if _, err := config.PatchDynamic(main, nil, scheme, testPluginOptions); err != nil {
		t.Fatalf("PatchDynamic() error: %v", err)
	}
	cfg, err := config.Make(main, nil, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := NewWithHid(cfg, logger, newFakeHID())
	if err != nil {
		t.Fatalf("NewWithHid() error: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- app.Run(ctx) }()
	waitSocket(t, sock)

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return net.Dial("unix", sock)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	if resp := doRequest(t, client, "GET", "http://unix/hid", nil, "", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /hid without auth = %d, want 401", resp.StatusCode)
	}

	resp, token := login(t, client, nil, url.Values{"user": {"alice"}, "passwd": {"secret"}, "expire": {"0"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d", resp.StatusCode)
	}
	cookie := findCookie(t, resp, htserverAuthCookieName)
	if cookie.Value != token {
		t.Fatalf("cookie token = %q, want %q", cookie.Value, token)
	}
	if !cookie.HttpOnly {
		t.Fatal("auth cookie must be HttpOnly")
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("auth cookie SameSite = %v, want Strict", cookie.SameSite)
	}

	authCookie := &http.Cookie{Name: htserverAuthCookieName, Value: token}
	if resp := doRequest(t, client, "GET", "http://unix/auth/check", nil, "", []*http.Cookie{authCookie}); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/check = %d", resp.StatusCode)
	}
	if resp := doRequest(t, client, "GET", "http://unix/hid", nil, "", []*http.Cookie{authCookie}); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /hid with cookie = %d", resp.StatusCode)
	}

	headers := http.Header{"X-KVMD-User": {"alice"}, "X-KVMD-Passwd": {"secret"}}
	if resp := doRequest(t, client, "GET", "http://unix/hid", nil, "", nil, headers); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /hid with xhdr = %d", resp.StatusCode)
	}
	basic := http.Header{"Authorization": {"Basic YWxpY2U6c2VjcmV0"}}
	if resp := doRequest(t, client, "GET", "http://unix/hid", nil, "", nil, basic); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /hid with basic auth = %d", resp.StatusCode)
	}
	badBasic := http.Header{"Authorization": {"Basic YWxpY2U6d3Jvbmc="}}
	if resp := doRequest(t, client, "GET", "http://unix/hid", nil, "", nil, badBasic); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("GET /hid with bad basic auth = %d, want 403", resp.StatusCode)
	}
	if resp, _ := login(t, client, nil, url.Values{"user": {"alice"}, "passwd": {"wrong"}}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("login with wrong password = %d, want 403", resp.StatusCode)
	}

	redirectResp, _ := login(t, client, nil, url.Values{
		"user":     {"alice"},
		"passwd":   {"secret"},
		"redirect": {"/kvm"},
	})
	if redirectResp.StatusCode != http.StatusFound || redirectResp.Header.Get("Location") != "/kvm" {
		t.Fatalf("login redirect = %d %q", redirectResp.StatusCode, redirectResp.Header.Get("Location"))
	}
	if cookie := findCookie(t, redirectResp, htserverAuthCookieName); cookie.Value == "" {
		t.Fatal("redirect response must set auth cookie")
	}

	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", sock)
		},
		HandshakeTimeout: 3 * time.Second,
	}
	if conn, resp, err := dialer.Dial("ws://unix/ws", nil); err == nil {
		_ = conn.Close()
		t.Fatal("websocket without auth must fail")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("websocket without auth status = %v, err = %v", resp, err)
	}
	conn, _, err := dialer.Dial("ws://unix/ws", http.Header{
		"Cookie": []string{htserverAuthCookieName + "=" + token},
	})
	if err != nil {
		t.Fatalf("authenticated ws dial: %v", err)
	}
	readEventOfType(t, conn, "loop")
	_ = conn.Close()

	if resp := doRequest(t, client, "POST", "http://unix/auth/logout", nil, "", []*http.Cookie{authCookie}); resp.StatusCode != http.StatusOK {
		t.Fatalf("logout status = %d", resp.StatusCode)
	}
	if resp := doRequest(t, client, "GET", "http://unix/hid", nil, "", []*http.Cookie{authCookie}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("GET /hid after logout = %d, want 403", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("Run() error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
}

const htserverAuthCookieName = "auth_token"

func login(t *testing.T, client *http.Client, headers http.Header, form url.Values) (*http.Response, string) {
	t.Helper()
	resp := doRequest(t, client, "POST", "http://unix/auth/login",
		strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil, headers)
	token := ""
	if cookie := findCookieOptional(resp, htserverAuthCookieName); cookie != nil {
		token = cookie.Value
	}
	return resp, token
}

func doRequest(t *testing.T, client *http.Client, method, target string, body io.Reader, contentType string, cookies []*http.Cookie, headers ...http.Header) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	for _, header := range headers {
		for key, values := range header {
			for _, value := range values {
				req.Header.Add(key, value)
			}
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp
}

func findCookie(t *testing.T, resp *http.Response, name string) *http.Cookie {
	t.Helper()
	cookie := findCookieOptional(resp, name)
	if cookie == nil {
		t.Fatalf("cookie %q is missing", name)
	}
	return cookie
}

func findCookieOptional(resp *http.Response, name string) *http.Cookie {
	for _, cookie := range resp.Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func writeFile(dir, name, content string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600)
}
