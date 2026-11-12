//go:build linux

package memsink

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func openShared(obj string) (int, []byte, error) {
	path := "/dev/shm/" + strings.TrimPrefix(obj, "/")
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, &osPathError{path: path, err: err}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("fstat %s: %w", path, err)
	}
	if st.Size <= 0 {
		_ = unix.Close(fd)
		return -1, nil, ErrNotInitialized
	}
	size := int(st.Size)
	mem, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("mmap %s: %w", path, err)
	}
	return fd, mem, nil
}

func closeShared(fd int, mem []byte) error {
	var first error
	if mem != nil {
		if err := unix.Munmap(mem); err != nil {
			first = err
		}
	}
	if fd >= 0 {
		if err := unix.Close(fd); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func lockShared(fd int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return err
		}
		if !time.Now().Before(deadline) {
			return errLockTimeout
		}
		time.Sleep(time.Millisecond)
	}
}

func unlockShared(fd int) error {
	return unix.Flock(fd, unix.LOCK_UN)
}

func monotonicNow() float64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return float64(ts.Sec) + float64(ts.Nsec)/1e9
}

// osPathError keeps the /dev/shm path in the error so callers can report a
// useful message while errors.Is(err, fs.ErrNotExist) still works.
type osPathError struct {
	path string
	err  error
}

func (e *osPathError) Error() string { return e.path + ": " + e.err.Error() }
func (e *osPathError) Unwrap() error { return e.err }
