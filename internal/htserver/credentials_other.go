//go:build !linux

package htserver

import "net"

// SO_PEERCRED is Linux-specific; USC is unavailable on other platforms.
func peerCredentials(net.Conn) *UnixCredentials { return nil }
