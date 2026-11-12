package vnc

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
)

// handleClient authenticates and serves one RFB connection.
func (a *App) handleClient(ctx context.Context, conn *net.TCPConn) error {
	logger := a.logger.With("remote", conn.RemoteAddr().String())
	logger.Info("connected client")
	defer logger.Info("connection closed")

	// Unblock a client waiting in a read when the daemon is shutting down.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	// kvmd auth disabled means /auth/check("", "") returns OK, exactly like the
	// Python VNC daemon's none_auth_only detection.
	noneAllowed, err := a.kvmd.Auth.Check(ctx, "", "")
	if err != nil {
		return fmt.Errorf("can't check kvmd auth mode: %w", err)
	}

	security := rfb.SecurityOptions{
		NoneAllowed: noneAllowed,
		VeNCrypt:    a.config.VeNCryptEnabled,
		TLS:         a.config.TLS,
	}
	if !noneAllowed {
		security.UserPass = func(user, passwd string) (bool, error) {
			return a.kvmd.Auth.Check(ctx, user, passwd)
		}
		check, err := vncAuthFunc(a.config.VNCAuthEnabled, a.config.VNCAuthFile)
		if err != nil {
			logger.Error("can't load VNCAuth passwords", "err", err)
		}
		security.VNCAuth = check
	}

	server := rfb.NewServer(conn, a.rfbOptions(security))
	client := newVNCClient(ctx, a, logger, server)
	server.SetHandler(client)
	defer client.Close()

	err = server.Serve(ctx)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, rfb.ErrAuthFailed):
		logger.Warn("authentication failed")
		return nil
	case errors.Is(err, rfb.ErrNoSecurityTypes):
		logger.Warn("no security types available", "hint", "enable VNCAuth or disable kvmd auth")
		return nil
	case rfb.IsClosed(err):
		return nil
	default:
		return err
	}
}
