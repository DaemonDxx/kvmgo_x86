//go:build linux

package htserver

import (
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

func peerCredentials(conn net.Conn) *UnixCredentials {
	sysConn, ok := conn.(syscall.Conn)
	if !ok {
		return nil
	}
	raw, err := sysConn.SyscallConn()
	if err != nil {
		return nil
	}
	var cred *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return nil
	}
	if sockErr != nil || cred == nil {
		return nil
	}
	// PID can be 0 when the client is outside the server's PID namespace.
	if cred.Pid < 0 || cred.Uid < 0 || cred.Gid < 0 {
		return nil
	}
	return &UnixCredentials{PID: int(cred.Pid), UID: int(cred.Uid), GID: int(cred.Gid)}
}
