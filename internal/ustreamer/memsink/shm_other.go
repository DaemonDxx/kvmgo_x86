//go:build !linux

package memsink

import "time"

func openShared(_ string, _ int) (int, []byte, error) {
	return -1, nil, ErrUnsupported
}

func closeShared(_ int, _ []byte) error { return nil }

func lockShared(_ int, _ time.Duration) error { return ErrUnsupported }

func unlockShared(_ int) error { return ErrUnsupported }

func monotonicNow() float64 { return 0 }
