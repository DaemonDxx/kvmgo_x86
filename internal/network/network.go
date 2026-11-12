// Package network contains small networking helpers shared by the IPMI, media
// and VNC daemons. It is a Go port of the useful parts of kvmd/network.py plus
// a small TCP server with graceful shutdown.
package network

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// GetListenHost returns the bind address for a configured host. An empty
// value means all interfaces, preferring IPv6 when it is available.
func GetListenHost(host string) string {
	if host != "" {
		return host
	}
	if isIPv6Enabled() {
		return "::"
	}
	return "0.0.0.0"
}

func isIPv6Enabled() bool {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err == nil {
		_ = ln.Close()
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		var sysErr *syscall.Errno
		if errors.As(opErr.Err, &sysErr) {
			switch *sysErr {
			case syscall.EADDRNOTAVAIL, syscall.EAFNOSUPPORT:
				return false
			case syscall.EADDRINUSE:
				return true
			}
		}
	}
	return true
}

// Handler serves one accepted TCP connection. The context is cancelled when
// the server shuts down.
type Handler func(ctx context.Context, conn *net.TCPConn) error

// ServerConfig configures a TCPServer.
type ServerConfig struct {
	Host              string
	Port              int
	MaxClients        int
	NoDelay           bool
	KeepAlive         bool
	KeepAlivePeriod   time.Duration
	KeepAliveIdle     time.Duration
	KeepAliveInterval time.Duration
	KeepAliveCount    int
	ShutdownTimeout   time.Duration
	Logger            *slog.Logger
}

// Server accepts TCP connections and runs a handler per connection.
type Server struct {
	config ServerConfig
}

// NewServer builds a TCP server.
func NewServer(config ServerConfig) *Server {
	if config.ShutdownTimeout == 0 {
		config.ShutdownTimeout = 5 * time.Second
	}
	if config.KeepAlivePeriod == 0 {
		config.KeepAlivePeriod = 30 * time.Second
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &Server{config: config}
}

// Addr returns the listen address in host:port form.
func (s *Server) Addr() string {
	return net.JoinHostPort(GetListenHost(s.config.Host), strconv.Itoa(s.config.Port))
}

// Run listens and serves until ctx is cancelled. It waits up to
// ShutdownTimeout for active handlers to finish.
func (s *Server) Run(ctx context.Context, handler Handler) error {
	addr := s.Addr()
	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	s.config.Logger.Info("listening", "addr", addr)
	return s.Serve(ctx, ln, handler)
}

// Serve serves on an existing listener. It is useful for tests and for
// callers that need the actual port (for example, port 0).
func (s *Server) Serve(ctx context.Context, ln net.Listener, handler Handler) error {
	var (
		wg       sync.WaitGroup
		handlers = make(chan struct{}, max(1, s.config.MaxClients))
		active   sync.Map // *net.TCPConn -> struct{}
	)

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			s.config.Logger.Warn("accept failed", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		tcp, ok := conn.(*net.TCPConn)
		if !ok {
			_ = conn.Close()
			continue
		}
		tuneTCP(tcp, s.config)

		select {
		case handlers <- struct{}{}:
			wg.Add(1)
			active.Store(tcp, struct{}{})
			go func() {
				defer wg.Done()
				defer func() { <-handlers }()
				defer active.Delete(tcp)
				defer tcp.Close()
				if err := handler(ctx, tcp); err != nil && ctx.Err() == nil {
					s.config.Logger.Warn("client failed", "remote", tcp.RemoteAddr().String(), "err", err)
				}
			}()
		default:
			// Too many clients: reject immediately instead of blocking accept.
			_ = tcp.Close()
		}
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(s.config.ShutdownTimeout):
		count := 0
		active.Range(func(key, _ any) bool {
			count++
			_ = key.(*net.TCPConn).Close()
			return true
		})
		return fmt.Errorf("shutdown timeout waiting for %d clients", count)
	}
}

func tuneTCP(conn *net.TCPConn, cfg ServerConfig) {
	_ = conn.SetNoDelay(cfg.NoDelay)
	_ = conn.SetKeepAlive(cfg.KeepAlive)
	if !cfg.KeepAlive {
		return
	}
	switch {
	case cfg.KeepAliveIdle > 0 || cfg.KeepAliveInterval > 0 || cfg.KeepAliveCount > 0:
		_ = conn.SetKeepAliveConfig(net.KeepAliveConfig{
			Enable:   true,
			Idle:     cfg.KeepAliveIdle,
			Interval: cfg.KeepAliveInterval,
			Count:    cfg.KeepAliveCount,
		})
	case cfg.KeepAlivePeriod > 0:
		_ = conn.SetKeepAlivePeriod(cfg.KeepAlivePeriod)
	}
}
