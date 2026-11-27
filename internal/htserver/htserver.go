// Package htserver is the Go reimplementation of kvmd/htserver.py.
package htserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// HTTPError is an error with an associated HTTP status code.
type HTTPError struct {
	Msg    string
	Status int
	Name   string
}

func (e *HTTPError) Error() string { return e.Msg }

func (e *HTTPError) ErrorName() string {
	if e.Name != "" {
		return e.Name
	}
	return "HTTPError"
}

// NewHTTPError builds an HTTPError.
func NewHTTPError(msg string, status int) *HTTPError { return &HTTPError{Msg: msg, Status: status} }

var (
	// ErrUnauthorized is returned when authentication is required and missing.
	ErrUnauthorized = &HTTPError{Msg: "Unauthorized", Status: 401, Name: "UnauthorizedError"}
	// ErrForbidden is returned when credentials are invalid.
	ErrForbidden = &HTTPError{Msg: "Forbidden", Status: 403, Name: "ForbiddenError"}
	// ErrUnavailable is returned when a service is unavailable.
	ErrUnavailable = &HTTPError{Msg: "Service Unavailable", Status: 503, Name: "UnavailableError"}
)

// NamedError lets errors report their Python-compatible class name.
type NamedError interface {
	ErrorName() string
}

// StatusCoder lets errors report their HTTP status.
type StatusCoder interface {
	StatusCode() int
}

// AuthChecker is implemented by the application auth manager.
type AuthChecker interface {
	// Check returns nil on success, or an error (e.g. ErrUnauthorized).
	Check(r *http.Request, authRequired, allowUSC bool) error
}

// HandlerFunc handles an HTTP request and returns a JSON result.
type HandlerFunc func(*gin.Context) (any, error)

// RawHandlerFunc handles an HTTP request and writes the response itself.
type RawHandlerFunc func(*gin.Context) error

// WsTextHandler handles a textual websocket event.
type WsTextHandler func(*WsSession, map[string]any) error

// WsBinHandler handles a binary websocket frame (payload after the op byte).
type WsBinHandler func(*WsSession, []byte) error

// WsOpenHandler runs after a websocket session is accepted.
type WsOpenHandler func(*WsSession) error

// WsCloseHandler runs after a websocket session is removed.
type WsCloseHandler func(*WsSession)

// WsOptions configures a websocket endpoint. AuthRequired and AllowUSC
// default to true when nil, matching the Python exposed_http defaults.
type WsOptions struct {
	Path         string
	Session      func(*gin.Context) map[string]any
	Validate     func(*gin.Context) error
	OnOpen       WsOpenHandler
	OnClose      WsCloseHandler
	AuthRequired *bool
	AllowUSC     *bool
}

// RunConfig configures the server listener.
type RunConfig struct {
	UnixPath        string
	UnixRm          bool
	UnixMode        os.FileMode
	Heartbeat       time.Duration
	AccessLogFormat string
	Logger          *slog.Logger
}

// Server is an HTTP + WebSocket server over a Unix socket.
type Server struct {
	engine    *gin.Engine
	auth      AuthChecker
	heartbeat time.Duration
	logger    *slog.Logger
	access    *accessLogger

	upgrader websocket.Upgrader

	wsMu       sync.Mutex
	wsSessions map[*WsSession]struct{}
	wsText     map[string]WsTextHandler
	wsBin      map[byte]WsBinHandler
	wsWG       sync.WaitGroup
}

// New creates a new Server.
func New(auth AuthChecker, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		engine:     gin.New(),
		auth:       auth,
		logger:     logger,
		access:     newAccessLogger(DefaultAccessLogFormat),
		wsSessions: map[*WsSession]struct{}{},
		wsText:     map[string]WsTextHandler{},
		wsBin:      map[byte]WsBinHandler{},
		upgrader: websocket.Upgrader{
			CheckOrigin: func(*http.Request) bool { return true },
		},
	}
	s.engine.Use(s.accessLog())
	// aiohttp answers unknown routes with a plain-text 404 and wrong methods
	// with 405; gin's defaults differ, so the contract requires these.
	s.engine.HandleMethodNotAllowed = true
	s.engine.NoRoute(func(c *gin.Context) {
		c.Data(http.StatusNotFound, "text/plain; charset=utf-8", []byte("404: Not Found"))
	})
	s.engine.NoMethod(func(c *gin.Context) {
		c.Data(http.StatusMethodNotAllowed, "text/plain; charset=utf-8", []byte("405: Method Not Allowed"))
	})
	return s
}

// Engine exposes the underlying gin engine (for advanced use).
func (s *Server) Engine() *gin.Engine { return s.engine }

// AddHTTP registers a JSON handler.
func (s *Server) AddHTTP(method, path string, authRequired, allowUSC bool, h HandlerFunc) {
	s.engine.Handle(method, path, func(c *gin.Context) {
		if err := s.checkAuth(c, authRequired, allowUSC); err != nil {
			WriteError(c, err)
			return
		}
		result, err := h(c)
		if err != nil {
			WriteError(c, err)
			return
		}
		WriteJSON(c, result)
	})
}

// AddRaw registers a handler that writes its own response.
func (s *Server) AddRaw(method, path string, authRequired, allowUSC bool, h RawHandlerFunc) {
	s.engine.Handle(method, path, func(c *gin.Context) {
		if err := s.checkAuth(c, authRequired, allowUSC); err != nil {
			WriteError(c, err)
			return
		}
		if err := h(c); err != nil {
			WriteError(c, err)
		}
	})
}

// AddWSText registers a textual websocket event handler.
func (s *Server) AddWSText(eventType string, h WsTextHandler) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	s.wsText[eventType] = h
}

// AddWSBin registers a binary websocket handler for the given op.
func (s *Server) AddWSBin(op byte, h WsBinHandler) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	s.wsBin[op] = h
}

// AddWS registers a websocket endpoint.
func (s *Server) AddWS(opts WsOptions) {
	authRequired := true
	if opts.AuthRequired != nil {
		authRequired = *opts.AuthRequired
	}
	allowUSC := true
	if opts.AllowUSC != nil {
		allowUSC = *opts.AllowUSC
	}

	s.engine.GET(opts.Path, func(c *gin.Context) {
		s.wsWG.Add(1)
		defer s.wsWG.Done()
		if err := s.checkAuth(c, authRequired, allowUSC); err != nil {
			WriteError(c, err)
			return
		}
		if opts.Validate != nil {
			if err := opts.Validate(c); err != nil {
				WriteError(c, err)
				return
			}
		}
		conn, err := s.upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			s.logger.Warn("websocket upgrade failed", "err", err)
			return
		}
		ws := &WsSession{
			conn:   conn,
			server: s,
			token:  RequestAuthToken(c.Request),
			kwargs: map[string]any{},
		}
		if opts.Session != nil {
			ws.kwargs = opts.Session(c)
		}
		s.addWs(ws)
		defer func() {
			s.removeWs(ws)
			if opts.OnClose != nil {
				opts.OnClose(ws)
			}
		}()

		if s.heartbeat > 0 {
			ws.startHeartbeat(s.heartbeat)
		}
		if opts.OnOpen != nil {
			if err := opts.OnOpen(ws); err != nil {
				s.logger.Warn("websocket on-open failed", "err", err)
			}
		}
		ws.readLoop()
	})
}

func (s *Server) checkAuth(c *gin.Context, authRequired, allowUSC bool) error {
	if s.auth == nil {
		return nil
	}
	return s.auth.Check(c.Request, authRequired, allowUSC)
}

func (s *Server) addWs(ws *WsSession) {
	s.wsMu.Lock()
	s.wsSessions[ws] = struct{}{}
	n := len(s.wsSessions)
	s.wsMu.Unlock()
	s.logger.Debug("registered ws session", "clients", n)
}

func (s *Server) removeWs(ws *WsSession) {
	s.wsMu.Lock()
	delete(s.wsSessions, ws)
	n := len(s.wsSessions)
	s.wsMu.Unlock()
	ws.Close()
	s.logger.Debug("removed ws session", "clients", n)
}

// Broadcast sends a textual event to every websocket session. Sends run in
// parallel (like Python's asyncio.gather) so that one slow session cannot
// delay delivery to the others.
func (s *Server) Broadcast(eventType string, event any) {
	sessions := s.Sessions()
	var wg sync.WaitGroup
	for _, ws := range sessions {
		wg.Add(1)
		go func(ws *WsSession) {
			defer wg.Done()
			if err := ws.SendEvent(eventType, event); err != nil {
				s.logger.Debug("broadcast failed", "err", err)
			}
		}(ws)
	}
	wg.Wait()
}

// Sessions returns a snapshot of active websocket sessions.
func (s *Server) Sessions() []*WsSession {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	out := make([]*WsSession, 0, len(s.wsSessions))
	for ws := range s.wsSessions {
		out = append(out, ws)
	}
	return out
}

// CloseSessions closes every active websocket session.
func (s *Server) CloseSessions() {
	for _, ws := range s.Sessions() {
		_ = ws.Close()
	}
}

// WaitSessions waits until all websocket handler goroutines return, or the
// timeout expires. It must not be called from a websocket handler.
func (s *Server) WaitSessions(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		s.wsWG.Wait()
		close(done)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		s.logger.Warn("timed out waiting for websocket sessions to stop")
	}
}

// Run serves HTTP/WS on a Unix socket until ctx is cancelled.
func (s *Server) Run(ctx context.Context, cfg RunConfig) error {
	if cfg.Logger != nil {
		s.logger = cfg.Logger
	}
	if cfg.AccessLogFormat != "" {
		s.access = newAccessLogger(cfg.AccessLogFormat)
	}
	s.heartbeat = cfg.Heartbeat

	if cfg.UnixRm {
		if err := os.Remove(cfg.UnixPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("can't remove unix socket %q: %w", cfg.UnixPath, err)
		}
	}
	ln, err := listenUnix(ctx, cfg.UnixPath, cfg.UnixMode)
	if err != nil {
		return err
	}
	defer ln.Close()

	srv := &http.Server{
		Handler: s.engine,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return withConn(ctx, conn)
		},
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	s.logger.Info("listening", "socket", cfg.UnixPath)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// --- responses ---

// AuthCookieName is the session cookie used by the auth API.
const AuthCookieName = "auth_token"

// SetHTTPOnlyCookie sets a session cookie with HttpOnly and SameSite=Strict,
// matching Python's make_json_response(set_cookies=...).
func SetHTTPOnlyCookie(c *gin.Context, name, value string) {
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(name, value, 0, "/", "", false, true)
}

// WriteJSONSetCookies writes the success envelope and sets session cookies.
func WriteJSONSetCookies(c *gin.Context, result any, cookies map[string]string) {
	for name, value := range cookies {
		SetHTTPOnlyCookie(c, name, value)
	}
	WriteJSON(c, result)
}

// WriteJSON writes the {"ok":true,"result":...} envelope.
func WriteJSON(c *gin.Context, result any) {
	if result == nil {
		result = map[string]any{}
	}
	data, err := json.MarshalIndent(map[string]any{"ok": true, "result": result}, "", "    ")
	if err != nil {
		WriteError(c, err)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", data)
}

// WriteError writes the error envelope with the proper status.
func WriteError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	if sc, ok := err.(StatusCoder); ok {
		status = sc.StatusCode()
	} else if he, ok := err.(*HTTPError); ok {
		status = he.Status
	}
	name := ErrorName(err)
	data, _ := json.MarshalIndent(map[string]any{
		"ok": false,
		"result": map[string]any{
			"error":     name,
			"error_msg": err.Error(),
		},
	}, "", "    ")
	c.Data(status, "application/json; charset=utf-8", data)
}

// ErrorName returns the Python-compatible error class name.
func ErrorName(err error) string {
	var named NamedError
	if errors.As(err, &named) {
		return named.ErrorName()
	}
	t := reflect.TypeOf(err)
	if t == nil {
		return "Error"
	}
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.Name()
}

func (s *Server) accessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		size := c.Writer.Size()
		if size < 0 {
			size = 0
		}
		s.logger.Info(s.access.render(
			c.Request,
			c.Writer.Status(),
			size,
			c.Writer.Header(),
			start,
			time.Since(start),
		))
	}
}
