package kvmd

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// AuthApi implements /auth/login, /auth/logout and /auth/check.
type AuthApi struct {
	auth           *AuthManager
	allowRedirects map[string]struct{}
}

func newAuthApi(auth *AuthManager, allowRedirects []string) *AuthApi {
	redirects := map[string]struct{}{"": {}}
	for _, value := range allowRedirects {
		redirects[value] = struct{}{}
	}
	return &AuthApi{auth: auth, allowRedirects: redirects}
}

func (api *AuthApi) register(srv *htserver.Server) {
	srv.AddRaw("POST", "/auth/login", false, false, api.login)
	srv.AddHTTP("POST", "/auth/logout", true, false, api.logout)
	srv.AddHTTP("GET", "/auth/check", true, false, func(*gin.Context) (any, error) {
		return map[string]any{}, nil
	})
}

func (a *App) registerAuthAPI() {
	authCfg := a.cfg.Section("kvmd").Section("auth")
	allowRedirects := []string(nil)
	if authCfg != nil {
		allowRedirects = authCfg.StringList("allow_redirects")
	}
	newAuthApi(a.auth, allowRedirects).register(a.srv)
}

func (api *AuthApi) login(c *gin.Context) error {
	if !api.auth.IsAuthEnabled() {
		htserver.WriteJSON(c, nil)
		return nil
	}
	if err := c.Request.ParseForm(); err != nil {
		return err
	}
	redirect, err := api.checkRedirect(c.Request.PostForm.Get("redirect"))
	if err != nil {
		return err
	}
	user, err := validators.User(c.Request.PostForm.Get("user"))
	if err != nil {
		return err
	}
	passwd, err := validators.Passwd(c.Request.PostForm.Get("passwd"))
	if err != nil {
		return err
	}
	// Python uses params.get("expire", "0"): an absent field defaults to 0,
	// but a present empty field goes through valid_expire and fails with 400.
	expireValue := "0"
	if values, ok := c.Request.PostForm["expire"]; ok && len(values) > 0 {
		expireValue = values[0]
	}
	expire, err := validators.Expire(expireValue)
	if err != nil {
		return err
	}

	token, ok := api.auth.Login(user.(string), passwd.(string), expire.(int))
	if !ok {
		return htserver.ErrForbidden
	}
	if redirect != "" {
		// Python raises aiohttp's HTTPFound with the token cookie. aiohttp's
		// set_cookie defaults are Path=/ only (no HttpOnly/SameSite), and the
		// body is "302: Found".
		c.SetCookie(htserver.AuthCookieName, token, 0, "/", "", false, false)
		c.Header("Location", redirect)
		c.Data(http.StatusFound, "text/plain; charset=utf-8", []byte("302: Found"))
		return nil
	}
	htserver.WriteJSONSetCookies(c, nil, map[string]string{htserver.AuthCookieName: token})
	return nil
}

func (api *AuthApi) checkRedirect(value string) (string, error) {
	redirect := strings.ToLower(value)
	if _, ok := api.allowRedirects[redirect]; !ok {
		return "", validators.RaiseError(value, "login redirect")
	}
	return redirect, nil
}

func (api *AuthApi) logout(c *gin.Context) (any, error) {
	if api.auth.IsAuthEnabled() {
		token, err := c.Cookie(htserver.AuthCookieName)
		if err != nil {
			token = ""
		}
		parsed, err := validators.AuthToken(token)
		if err != nil {
			return nil, err
		}
		api.auth.Logout(parsed.(string))
	}
	return map[string]any{}, nil
}
