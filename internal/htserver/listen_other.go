//go:build !linux

package htserver

import (
	"context"
	"net"
	"os"
)

// On non-Linux hosts SO_PASSCRED is unavailable; we still bind a Unix socket
// so the daemon can be built and tested on macOS.
func listenUnix(ctx context.Context, path string, mode os.FileMode) (net.Listener, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	if mode != 0 {
		_ = os.Chmod(path, mode)
	}
	return ln, nil
}
