//go:build linux

package htserver

import (
	"context"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func listenUnix(ctx context.Context, path string, mode os.FileMode) (net.Listener, error) {
	lc := net.ListenConfig{
		Control: func(_, _ string, c syscall.RawConn) error {
			var serr error
			if err := c.Control(func(fd uintptr) {
				serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PASSCRED, 1)
			}); err != nil {
				return err
			}
			return serr
		},
	}
	ln, err := lc.Listen(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	if mode != 0 {
		_ = os.Chmod(path, mode)
	}
	return ln, nil
}
