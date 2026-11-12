// Package aiotools provides async primitives replacing kvmd/aiotools.py.
package aiotools

import (
	"context"
	"sync"
	"time"
)

// Notifier is a coalescing signal, the Go equivalent of AioNotifier.
type Notifier struct {
	mu   sync.Mutex
	ch   chan struct{}
	dead bool
}

// NewNotifier creates a new notifier.
func NewNotifier() *Notifier {
	return &Notifier{ch: make(chan struct{}, 1)}
}

// Notify signals all current and future waiters (coalescing).
func (n *Notifier) Notify() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.dead {
		return
	}
	select {
	case n.ch <- struct{}{}:
	default:
	}
}

// Wait blocks until Notify is called or ctx is cancelled.
// It returns true when notified and false when cancelled.
func (n *Notifier) Wait(ctx context.Context) bool {
	n.mu.Lock()
	ch := n.ch
	n.mu.Unlock()
	select {
	case <-ch:
		return true
	case <-ctx.Done():
		return false
	}
}

// WaitTimeout waits up to d for a notification.
func (n *Notifier) WaitTimeout(ctx context.Context, d time.Duration) bool {
	tctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return n.Wait(tctx)
}

// Close wakes all waiters and disables further notifications.
func (n *Notifier) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.dead {
		n.dead = true
		close(n.ch)
	}
}
