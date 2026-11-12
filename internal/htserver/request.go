package htserver

import (
	"context"
	"net"
	"net/http"
)

type connContextKey struct{}

func withConn(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, connContextKey{}, conn)
}

// UnixCredentials are the peer credentials of a Unix-socket client,
// equivalent to Python's RequestUnixCredentials.
type UnixCredentials struct {
	PID int
	UID int
	GID int
}

// RequestUnixCredentials returns SO_PEERCRED info for the request connection.
// It returns nil on non-Linux platforms and for non-Unix transports.
func RequestUnixCredentials(r *http.Request) *UnixCredentials {
	conn, ok := r.Context().Value(connContextKey{}).(net.Conn)
	if !ok || conn == nil {
		return nil
	}
	return peerCredentials(conn)
}

type authInfoContextKey struct{}

// SetRequestAuthInfo records the human-readable authentication info used by
// the access log (%P), the same way Python stores it on the aiohttp request.
func SetRequestAuthInfo(r *http.Request, info string) {
	*r = *r.WithContext(context.WithValue(r.Context(), authInfoContextKey{}, info))
}

// RequestAuthInfo returns the auth info recorded by SetRequestAuthInfo.
func RequestAuthInfo(r *http.Request) string {
	info, _ := r.Context().Value(authInfoContextKey{}).(string)
	return info
}

type authTokenContextKey struct{}

// SetRequestAuthToken records the token that authenticated the request, the
// same way Python stores it on the aiohttp request for WS session extending.
func SetRequestAuthToken(r *http.Request, token string) {
	*r = *r.WithContext(context.WithValue(r.Context(), authTokenContextKey{}, token))
}

// RequestAuthToken returns the token recorded by SetRequestAuthToken.
func RequestAuthToken(r *http.Request) string {
	token, _ := r.Context().Value(authTokenContextKey{}).(string)
	return token
}
