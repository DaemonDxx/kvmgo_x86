package kvmd

import (
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/plugins/auth/htpasswd"
	"github.com/pikvm/pikvmgo/internal/validators"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func writeHtpasswd(t *testing.T, users map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "htpasswd")
	var content string
	for name, passwd := range users {
		content += name + ":" + htpasswd.FormatSSHA512(passwd, []byte("saltsalt")) + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func makeAuthSections(t *testing.T, internalMain, externalMain map[string]any) (*config.Section, *config.Section) {
	t.Helper()
	internalScheme := config.Scheme{
		"type": config.O("htpasswd", validators.StrippedString),
	}
	for key, value := range htpasswd.PluginOptions() {
		internalScheme[key] = value
	}
	scheme := config.Scheme{
		"internal": internalScheme,
		"external": config.Scheme{
			"type": config.O("", validators.StrippedString),
		},
	}
	main := map[string]any{
		"internal": internalMain,
		"external": externalMain,
	}
	cfg, err := config.Make(main, nil, scheme)
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	return cfg.Section("internal"), cfg.Section("external")
}

func newTestManager(t *testing.T, internalMain, externalMain map[string]any, mutate func(*AuthManagerConfig)) *AuthManager {
	t.Helper()
	internal, external := makeAuthSections(t, internalMain, externalMain)
	cfg := AuthManagerConfig{
		Enabled:  true,
		Internal: internal,
		External: external,
		Logger:   testLogger(),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	manager, err := NewAuthManager(cfg)
	if err != nil {
		t.Fatalf("NewAuthManager() error: %v", err)
	}
	return manager
}

func TestAuthManagerLoginCheckLogout(t *testing.T) {
	path := writeHtpasswd(t, map[string]string{"alice": "secret"})
	manager := newTestManager(t, map[string]any{"file": path}, nil, nil)

	if _, ok := manager.Login("alice", "wrong", 0); ok {
		t.Fatal("login with wrong password must fail")
	}
	token, ok := manager.Login("alice", "secret", 0)
	if !ok || token == "" {
		t.Fatal("login with valid password failed")
	}
	if user, ok := manager.CheckToken(token); !ok || user != "alice" {
		t.Fatalf("CheckToken() = %q, %v", user, ok)
	}
	manager.Logout(token)
	if _, ok := manager.CheckToken(token); ok {
		t.Fatal("token must be invalid after logout")
	}
}

func TestAuthManagerExpireAndExtend(t *testing.T) {
	path := writeHtpasswd(t, map[string]string{"alice": "secret"})
	manager := newTestManager(t, map[string]any{"file": path}, nil, func(cfg *AuthManagerConfig) {
		cfg.Expire = 10
		cfg.Extend = true
	})
	current := time.Now()
	manager.now = func() time.Time { return current }

	token, ok := manager.Login("alice", "secret", 0)
	if !ok {
		t.Fatal("login failed")
	}
	current = current.Add(11 * time.Second)
	if _, ok := manager.CheckToken(token); ok {
		t.Fatal("session must expire after the global limit")
	}

	token, _ = manager.Login("alice", "secret", 0)
	manager.StartWSSession(token)
	current = current.Add(20 * time.Second)
	if _, ok := manager.CheckToken(token); !ok {
		t.Fatal("session with an open websocket must not expire")
	}
	manager.StopWSSession(token)
	if _, ok := manager.CheckToken(token); !ok {
		t.Fatal("session must stay valid for the requested period after WS close")
	}
	current = current.Add(11 * time.Second)
	if _, ok := manager.CheckToken(token); ok {
		t.Fatal("session must expire after the requested period")
	}
}

func TestAuthManagerTOTP(t *testing.T) {
	path := writeHtpasswd(t, map[string]string{"alice": "secret"})
	secretPath := filepath.Join(t.TempDir(), "totp.secret")
	const secret = "JBSWY3DPEHPK3PXP"
	if err := os.WriteFile(secretPath, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, map[string]any{"file": path}, nil, func(cfg *AuthManagerConfig) {
		cfg.TOTPSecretPath = secretPath
	})
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	manager.totpNow = func() time.Time { return fixed }
	opts := totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}

	code, err := totp.GenerateCodeCustom(secret, fixed, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Login("alice", "secret"+code, 0); !ok {
		t.Fatal("TOTP login failed")
	}
	if _, ok := manager.Login("alice", "secret", 0); ok {
		t.Fatal("login without TOTP code must fail")
	}

	prevCode, err := totp.GenerateCodeCustom(secret, fixed.Add(-30*time.Second), opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Login("alice", "secret"+prevCode, 0); !ok {
		t.Fatal("TOTP code in the previous window must be accepted")
	}

	oldCode, err := totp.GenerateCodeCustom(secret, fixed.Add(-90*time.Second), opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Login("alice", "secret"+oldCode, 0); ok {
		t.Fatal("TOTP code outside ±1 window must be rejected")
	}
}

func TestAuthManagerForceInternalAndUSC(t *testing.T) {
	path := writeHtpasswd(t, map[string]string{"alice": "secret"})
	external := map[string]any{"type": "forbidden"}

	forced := newTestManager(t, map[string]any{"file": path}, external, func(cfg *AuthManagerConfig) {
		cfg.ForceIntUsers = []string{"alice"}
	})
	if _, ok := forced.Login("alice", "secret", 0); !ok {
		t.Fatal("force_users must route the user to the internal backend")
	}

	notForced := newTestManager(t, map[string]any{"file": path}, external, nil)
	if _, ok := notForced.Login("alice", "secret", 0); ok {
		t.Fatal("external forbidden backend must deny the user")
	}

	notForced.uscUIDs = map[int]string{1000: "alice", 1001: "bob"}
	if user := notForced.CheckUnixCredentials(&htserver.UnixCredentials{UID: 1000}); user != "alice" {
		t.Fatalf("CheckUnixCredentials() = %q", user)
	}
	if user := notForced.CheckUnixCredentials(&htserver.UnixCredentials{UID: 9999}); user != "" {
		t.Fatalf("unknown UID must not authenticate, got %q", user)
	}
}

func TestAuthManagerRequestChain(t *testing.T) {
	path := writeHtpasswd(t, map[string]string{"alice": "secret"})
	manager := newTestManager(t, map[string]any{"file": path}, nil, nil)
	token, ok := manager.Login("alice", "secret", 0)
	if !ok {
		t.Fatal("login failed")
	}

	tests := []struct {
		name string
		req  *http.Request
		want error
	}{
		{
			name: "token",
			req:  requestWithCookie(token),
			want: nil,
		},
		{
			name: "bad token",
			req:  requestWithCookie("0000000000000000000000000000000000000000000000000000000000000000"),
			want: htserver.ErrForbidden,
		},
		{
			name: "xhdr",
			req: func() *http.Request {
				req := httptest.NewRequest("GET", "/hid", nil)
				req.Header.Set("X-KVMD-User", "alice")
				req.Header.Set("X-KVMD-Passwd", "secret")
				return req
			}(),
			want: nil,
		},
		{
			name: "basic",
			req: func() *http.Request {
				req := httptest.NewRequest("GET", "/hid", nil)
				req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:secret")))
				return req
			}(),
			want: nil,
		},
		{
			name: "bad basic",
			req: func() *http.Request {
				req := httptest.NewRequest("GET", "/hid", nil)
				req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:wrong")))
				return req
			}(),
			want: htserver.ErrForbidden,
		},
		{
			name: "no auth",
			req:  httptest.NewRequest("GET", "/hid", nil),
			want: htserver.ErrUnauthorized,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := manager.Check(test.req, true, false)
			if err != test.want {
				t.Fatalf("Check() = %v, want %v", err, test.want)
			}
		})
	}

	req := requestWithCookie(token)
	req.URL.Path = "/public"
	manager.unauthPaths["/public"] = struct{}{}
	if err := manager.Check(req, true, false); err != nil {
		t.Fatalf("unauth path must be public, got %v", err)
	}
}

func TestAuthManagerRequestAuthInfo(t *testing.T) {
	path := writeHtpasswd(t, map[string]string{"alice": "secret"})
	manager := newTestManager(t, map[string]any{"file": path}, nil, nil)
	token, ok := manager.Login("alice", "secret", 0)
	if !ok {
		t.Fatal("login failed")
	}

	xhdr := func(passwd string) *http.Request {
		req := httptest.NewRequest("GET", "/hid", nil)
		req.Header.Set("X-KVMD-User", "alice")
		req.Header.Set("X-KVMD-Passwd", passwd)
		return req
	}
	basic := func(passwd string) *http.Request {
		req := httptest.NewRequest("GET", "/hid", nil)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:"+passwd)))
		return req
	}

	tests := []struct {
		name string
		req  *http.Request
		want string
	}{
		{"xhdr", xhdr("secret"), "alice (xhdr)"},
		{"xhdr forbidden", xhdr("wrong"), "alice (xhdr)"},
		{"token", requestWithCookie(token), "alice (token)"},
		{
			"bad token",
			requestWithCookie("0000000000000000000000000000000000000000000000000000000000000000"),
			"- (token)",
		},
		{"basic", basic("secret"), "alice (basic)"},
		{"basic forbidden", basic("wrong"), "alice (basic)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_ = manager.Check(test.req, true, false)
			if got := htserver.RequestAuthInfo(test.req); got != test.want {
				t.Fatalf("RequestAuthInfo() = %q, want %q", got, test.want)
			}
		})
	}
}

func requestWithCookie(token string) *http.Request {
	req := httptest.NewRequest("GET", "/hid", nil)
	req.AddCookie(&http.Cookie{Name: htserver.AuthCookieName, Value: token})
	return req
}

func TestReadGroupMembers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "group")
	content := "root:x:0:\nkvmd-selfauth:x:999:alice,bob\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	members, err := readGroupMembers(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := members["kvmd-selfauth"]; len(got) != 2 || got[0] != "alice" || got[1] != "bob" {
		t.Fatalf("members = %#v", got)
	}
}
