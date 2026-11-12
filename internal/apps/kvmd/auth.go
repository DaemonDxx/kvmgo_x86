package kvmd

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/htserver"
	authplugin "github.com/pikvm/pikvmgo/internal/plugins/auth"
	authregistry "github.com/pikvm/pikvmgo/internal/plugins/auth/registry"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// AuthManagerConfig configures the daemon auth manager. It mirrors the
// constructor arguments of kvmd/apps/kvmd/auth.py.
type AuthManagerConfig struct {
	Enabled        bool
	Expire         int
	Extend         bool
	USCUsers       []string
	USCGroups      []string
	UnauthPaths    []string
	Internal       *config.Section
	External       *config.Section
	ForceIntUsers  []string
	TOTPSecretPath string
	Logger         *slog.Logger
}

type authSession struct {
	user      string
	expireReq int
	expireTS  time.Time // zero means an infinite session
	wsStarted int
}

// AuthManager owns login sessions and implements htserver.AuthChecker.
type AuthManager struct {
	enabled     bool
	expire      int
	extend      bool
	unauthPaths map[string]struct{}
	intService  authplugin.BaseAuthService
	extService  authplugin.BaseAuthService
	forceInt    map[string]struct{}
	uscUIDs     map[int]string
	totpSecret  string
	logger      *slog.Logger

	mu       sync.Mutex
	sessions map[string]*authSession

	now     func() time.Time
	totpNow func() time.Time
}

// NewAuthManager builds the auth manager from resolved configuration sections.
func NewAuthManager(cfg AuthManagerConfig) (*AuthManager, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	manager := &AuthManager{
		enabled:     cfg.Enabled,
		expire:      cfg.Expire,
		extend:      cfg.Extend,
		unauthPaths: make(map[string]struct{}, len(cfg.UnauthPaths)),
		forceInt:    make(map[string]struct{}, len(cfg.ForceIntUsers)),
		totpSecret:  cfg.TOTPSecretPath,
		logger:      logger,
		sessions:    map[string]*authSession{},
		now:         time.Now,
		totpNow:     time.Now,
	}
	for _, path := range cfg.UnauthPaths {
		manager.unauthPaths[path] = struct{}{}
	}
	for _, name := range cfg.ForceIntUsers {
		manager.forceInt[name] = struct{}{}
	}

	if !cfg.Enabled {
		logger.Warn("AUTHORIZATION IS DISABLED")
		return manager, nil
	}
	if cfg.Expire > 0 {
		logger.Info("Maximum user session time is limited", "expire", formatSeconds(cfg.Expire))
	}
	if cfg.Extend {
		logger.Info("Enabled WS-based session extending")
	}

	manager.uscUIDs = loadUSCUids(cfg.USCUsers, cfg.USCGroups, logger)
	if len(manager.uscUIDs) > 0 {
		names := make([]string, 0, len(manager.uscUIDs))
		for _, name := range manager.uscUIDs {
			names = append(names, name)
		}
		sort.Strings(names)
		logger.Info("Selfauth UNIX socket access is allowed for users", "users", names)
	}
	if len(manager.unauthPaths) > 0 {
		paths := make([]string, 0, len(manager.unauthPaths))
		for path := range manager.unauthPaths {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		logger.Info("Authorization is disabled for APIs", "paths", paths)
	}

	internal, err := authregistry.New(cfg.Internal, logger)
	if err != nil {
		return nil, err
	}
	manager.intService = internal
	logger.Info("Using internal auth service", "plugin", internal.PluginName())

	if cfg.External != nil && cfg.External.String("type") != "" {
		external, err := authregistry.New(cfg.External, logger)
		if err != nil {
			return nil, err
		}
		manager.extService = external
		logger.Info("Using external auth service", "plugin", external.PluginName())
	}
	return manager, nil
}

// NewAuthManagerFromConfig builds the manager from kvmd.auth config.
func NewAuthManagerFromConfig(kvmdCfg *config.Section, logger *slog.Logger) (*AuthManager, error) {
	if kvmdCfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "kvmd")
	}
	authCfg := kvmdCfg.Section("auth")
	if authCfg == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "kvmd.auth")
	}
	usc := authCfg.Section("usc")
	if usc == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "kvmd.auth.usc")
	}
	internal := authCfg.Section("internal")
	if internal == nil {
		return nil, fmt.Errorf("missing %q section in configuration", "kvmd.auth.internal")
	}
	external := authCfg.Section("external")
	totpSecret := ""
	if totpCfg := authCfg.Section("totp"); totpCfg != nil {
		if secret := totpCfg.Section("secret"); secret != nil {
			totpSecret = secret.String("file")
		}
	}

	unauthPaths := []string(nil)
	authRequiredForMetrics := true
	if prom := kvmdCfg.Section("prometheus"); prom != nil {
		if promAuth := prom.Section("auth"); promAuth != nil {
			authRequiredForMetrics = promAuth.Bool("enabled")
		}
	}
	if !authRequiredForMetrics {
		unauthPaths = []string{"/export/prometheus/metrics"}
	}

	return NewAuthManager(AuthManagerConfig{
		Enabled:        authCfg.Bool("enabled"),
		Expire:         authCfg.Int("expire"),
		Extend:         authCfg.Bool("extend"),
		USCUsers:       append(usc.StringList("kvmd_users"), usc.StringList("users")...),
		USCGroups:      append(usc.StringList("kvmd_groups"), usc.StringList("groups")...),
		UnauthPaths:    unauthPaths,
		Internal:       internal,
		External:       external,
		ForceIntUsers:  internal.StringList("force_users"),
		TOTPSecretPath: totpSecret,
		Logger:         logger,
	})
}

// IsAuthEnabled reports whether authentication is enabled.
func (a *AuthManager) IsAuthEnabled() bool { return a.enabled }

// IsAuthRequired reports whether the given path needs authentication.
func (a *AuthManager) IsAuthRequired(path string, authRequired bool) bool {
	if !a.enabled || !authRequired {
		return false
	}
	_, unauth := a.unauthPaths[path]
	return !unauth
}

// Authorize checks the credentials through TOTP and the selected backend.
func (a *AuthManager) Authorize(user, passwd string) bool {
	if !a.enabled || a.intService == nil {
		return false
	}

	if a.totpSecret != "" {
		secret, err := os.ReadFile(a.totpSecret)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				a.logger.Error("Can't read TOTP secret", "path", a.totpSecret, "err", err)
				return false
			}
			a.logger.Debug("TOTP secret file is missing, TOTP is disabled", "path", a.totpSecret)
			secret = nil
		}
		secretText := strings.TrimSpace(string(secret))
		if secretText != "" {
			code := passwd
			if len(passwd) >= 6 {
				code = passwd[len(passwd)-6:]
				passwd = passwd[:len(passwd)-6]
			} else {
				passwd = ""
			}
			ok, err := totp.ValidateCustom(code, secretText, a.totpNow(), totp.ValidateOpts{
				Period:    30,
				Skew:      1,
				Digits:    otp.DigitsSix,
				Algorithm: otp.AlgorithmSHA1,
			})
			if err != nil || !ok {
				a.logger.Error("Got access denied by TOTP", "user", user)
				return false
			}
		}
	}

	service := a.intService
	if _, forced := a.forceInt[user]; !forced && a.extService != nil {
		service = a.extService
	}
	ok := service.Authorize(user, passwd)
	if ok {
		a.logger.Info("Authorized user", "user", user, "plugin", service.PluginName())
	} else {
		a.logger.Error("Got access denied", "user", user, "plugin", service.PluginName())
	}
	return ok
}

// Login authorizes the user and creates a session token.
func (a *AuthManager) Login(user, passwd string, expire int) (string, bool) {
	if !a.enabled || !a.Authorize(user, passwd) {
		return "", false
	}
	session := &authSession{
		user:      user,
		expireReq: expire,
		expireTS:  a.makeExpireTS(expire),
	}

	a.mu.Lock()
	token := a.makeNewTokenLocked(session)
	count := a.sessionsNumberLocked(user)
	a.mu.Unlock()

	a.logger.Info("Logged in user",
		"user", user,
		"expire", formatExpireTS(session.expireTS, a.now()),
		"sessions", count,
	)
	return token, true
}

// makeNewTokenLocked stores session under a fresh token. a.mu must be held.
func (a *AuthManager) makeNewTokenLocked(session *authSession) string {
	for i := 0; i < 10; i++ {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			continue
		}
		token := hex.EncodeToString(buf)
		if _, exists := a.sessions[token]; exists {
			continue
		}
		a.sessions[token] = session
		return token
	}
	panic("can't generate a unique auth token")
}

func (a *AuthManager) makeExpireTS(expire int) time.Time {
	if a.expire <= 0 {
		if expire <= 0 {
			return time.Time{}
		}
		return a.now().Add(time.Duration(expire) * time.Second)
	}
	if expire <= 0 || expire > a.expire {
		expire = a.expire
	}
	return a.now().Add(time.Duration(expire) * time.Second)
}

// Logout closes all sessions of the token's user.
func (a *AuthManager) Logout(token string) {
	if !a.enabled {
		return
	}
	a.mu.Lock()
	session := a.sessions[token]
	if session == nil {
		a.mu.Unlock()
		return
	}
	user := session.user
	count := 0
	for key, candidate := range a.sessions {
		if candidate.user == user {
			delete(a.sessions, key)
			count++
		}
	}
	a.mu.Unlock()
	a.logger.Info("Logged out user", "user", user, "sessions_closed", count)
}

// CheckToken resolves a token to a user name.
func (a *AuthManager) CheckToken(token string) (string, bool) {
	if !a.enabled {
		return "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	session := a.sessions[token]
	if session == nil {
		return "", false
	}
	if session.expireTS.IsZero() || a.now().Before(session.expireTS) {
		return session.user, true
	}
	delete(a.sessions, token)
	a.logger.Info("The user session is expired",
		"user", session.user,
		"sessions_left", a.sessionsNumberLocked(session.user),
	)
	return "", false
}

// StartWSSession suspends expiration while a websocket is open.
func (a *AuthManager) StartWSSession(token string) {
	a.renewWSSession(token, true)
}

// StopWSSession restores expiration after a websocket is closed.
func (a *AuthManager) StopWSSession(token string) {
	a.renewWSSession(token, false)
}

func (a *AuthManager) renewWSSession(token string, start bool) {
	if !a.enabled || !a.extend {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	session := a.sessions[token]
	if session == nil {
		return
	}
	if start {
		session.wsStarted++
	} else {
		session.wsStarted--
	}
	if session.wsStarted <= 0 {
		session.expireTS = a.makeExpireTS(session.expireReq)
	} else {
		session.expireTS = time.Time{}
	}
}

func (a *AuthManager) sessionsNumberLocked(user string) int {
	count := 0
	for _, session := range a.sessions {
		if session.user == user {
			count++
		}
	}
	return count
}

// CheckUnixCredentials maps SO_PEERCRED UID to an allowed user name.
func (a *AuthManager) CheckUnixCredentials(creds *htserver.UnixCredentials) string {
	if !a.enabled || creds == nil {
		return ""
	}
	return a.uscUIDs[creds.UID]
}

// Sysprep calls Sysprep on the configured services.
func (a *AuthManager) Sysprep() error {
	if !a.enabled {
		return nil
	}
	if err := a.intService.Sysprep(); err != nil {
		return err
	}
	if a.extService != nil {
		return a.extService.Sysprep()
	}
	return nil
}

// Cleanup calls Cleanup on the configured services.
func (a *AuthManager) Cleanup() error {
	if !a.enabled {
		return nil
	}
	err := a.intService.Cleanup()
	if a.extService != nil {
		if extErr := a.extService.Cleanup(); err == nil {
			err = extErr
		}
	}
	return err
}

// --- htserver.AuthChecker ---

// Check implements the xhdr -> token -> basic -> USC chain.
func (a *AuthManager) Check(r *http.Request, authRequired, allowUSC bool) error {
	if !a.IsAuthRequired(r.URL.Path, authRequired) {
		return nil
	}
	for _, checker := range []func(*http.Request) (bool, error){a.checkXHDR, a.checkToken, a.checkBasic} {
		ok, err := checker(r)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	if allowUSC {
		if creds := htserver.RequestUnixCredentials(r); creds != nil {
			if user := a.CheckUnixCredentials(creds); user != "" {
				htserver.SetRequestAuthInfo(r, fmt.Sprintf("%s[%d] (unix)", user, creds.UID))
				return nil
			}
		}
		return htserver.ErrUnauthorized
	}
	return htserver.ErrUnauthorized
}

func (a *AuthManager) checkXHDR(r *http.Request) (bool, error) {
	userValue := r.Header.Get("X-KVMD-User")
	if userValue == "" {
		return false, nil
	}
	parsedUser, err := validators.User(userValue)
	if err != nil {
		return false, err
	}
	htserver.SetRequestAuthInfo(r, fmt.Sprintf("%s (xhdr)", parsedUser))
	parsedPasswd, err := validators.Passwd(r.Header.Get("X-KVMD-Passwd"))
	if err != nil {
		return false, err
	}
	if !a.Authorize(parsedUser.(string), parsedPasswd.(string)) {
		return false, htserver.ErrForbidden
	}
	return true, nil
}

func (a *AuthManager) checkToken(r *http.Request) (bool, error) {
	cookie, err := r.Cookie(htserver.AuthCookieName)
	if err != nil || cookie.Value == "" {
		return false, nil
	}
	parsedToken, err := validators.AuthToken(cookie.Value)
	if err != nil {
		return false, err
	}
	token := parsedToken.(string)
	user, ok := a.CheckToken(token)
	if !ok {
		htserver.SetRequestAuthInfo(r, "- (token)")
		return false, htserver.ErrForbidden
	}
	htserver.SetRequestAuthInfo(r, fmt.Sprintf("%s (token)", user))
	htserver.SetRequestAuthToken(r, token)
	return true, nil
}

func (a *AuthManager) checkBasic(r *http.Request) (bool, error) {
	header := r.Header.Get("Authorization")
	if len(header) < 6 || !strings.EqualFold(header[:6], "basic ") {
		return false, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(header[6:])
	if err != nil {
		return false, htserver.ErrUnauthorized
	}
	parts := strings.Split(string(decoded), ":")
	if len(parts) != 2 {
		return false, htserver.ErrUnauthorized
	}
	parsedUser, err := validators.User(parts[0])
	if err != nil {
		return false, err
	}
	htserver.SetRequestAuthInfo(r, fmt.Sprintf("%s (basic)", parsedUser))
	parsedPasswd, err := validators.Passwd(parts[1])
	if err != nil {
		return false, err
	}
	if !a.Authorize(parsedUser.(string), parsedPasswd.(string)) {
		return false, htserver.ErrForbidden
	}
	return true, nil
}

func formatSeconds(seconds int) string {
	return (time.Duration(seconds) * time.Second).String()
}

func formatExpireTS(expireTS time.Time, now time.Time) string {
	if expireTS.IsZero() {
		return "INF"
	}
	return "[" + formatSeconds(int(expireTS.Sub(now).Seconds())) + "]"
}

// --- USC helpers ---

func loadUSCUids(users, groups []string, logger *slog.Logger) map[int]string {
	uids := map[int]string{}
	userUIDs := map[string]int{}

	lookup := func(name string) (int, bool) {
		if uid, ok := userUIDs[name]; ok {
			return uid, true
		}
		account, err := user.Lookup(name)
		if err != nil {
			return 0, false
		}
		uid, err := strconv.Atoi(account.Uid)
		if err != nil || uid < 0 {
			return 0, false
		}
		userUIDs[name] = uid
		return uid, true
	}

	for _, name := range users {
		if uid, ok := lookup(name); ok {
			uids[uid] = name
		}
	}

	groupMembers := map[string][]string{}
	if len(groups) > 0 {
		var err error
		groupMembers, err = readGroupMembers("/etc/group")
		if err != nil {
			if logger != nil {
				logger.Warn("Can't read group database for USC", "path", "/etc/group", "err", err)
			}
			return uids
		}
	}
	for _, group := range groups {
		for _, member := range groupMembers[group] {
			if uid, ok := lookup(member); ok {
				uids[uid] = member
			}
		}
	}
	return uids
}

func readGroupMembers(path string) (map[string][]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	result := map[string][]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 || fields[3] == "" {
			continue
		}
		members := make([]string, 0)
		for _, member := range strings.Split(fields[3], ",") {
			member = strings.TrimSpace(member)
			if member != "" {
				members = append(members, member)
			}
		}
		// Keep empty groups out of the map, like pwd.getgrall() members.
		if len(members) > 0 {
			result[fields[0]] = members
		}
	}
	return result, nil
}

var _ htserver.AuthChecker = (*AuthManager)(nil)
