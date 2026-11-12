// Package fsnotify is the Go reimplementation of kvmd/inotify.py.
//
// It wraps github.com/fsnotify/fsnotify and exposes the same high-level
// operations used by the Python daemon: watching paths for all changes,
// collecting event series and detecting events that require recreating the
// watcher. There are no runtime consumers in this build yet; the wrapper is
// infrastructure for msd/otg, ugpio/otgconf and similar subsystems.
package fsnotify

import (
	"path/filepath"
	"sync"
	"time"

	fsnl "github.com/fsnotify/fsnotify"
)

// Op is a bitmask of filesystem changes.
type Op uint32

const (
	Create Op = 1 << iota
	Write
	Remove
	Rename
	Chmod
)

func mapOp(op fsnl.Op) Op {
	var out Op
	if op&fsnl.Create != 0 {
		out |= Create
	}
	if op&fsnl.Write != 0 {
		out |= Write
	}
	if op&fsnl.Remove != 0 {
		out |= Remove
	}
	if op&fsnl.Rename != 0 {
		out |= Rename
	}
	if op&fsnl.Chmod != 0 {
		out |= Chmod
	}
	return out
}

// Event is a single filesystem change.
type Event struct {
	Name string
	Op   Op
	// Restart reports that the event requires the watcher to be recreated
	// (the watched path itself was removed or renamed).
	Restart bool
}

// Watcher watches one or more paths.
type Watcher struct {
	inner *fsnl.Watcher

	mu     sync.Mutex
	roots  map[string]struct{}
	closed bool
}

// New creates a watcher.
func New() (*Watcher, error) {
	inner, err := fsnl.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &Watcher{
		inner: inner,
		roots: map[string]struct{}{},
	}, nil
}

// WatchAllChanges watches the given paths. Duplicate paths are ignored.
func (w *Watcher) WatchAllChanges(paths ...string) error {
	for _, path := range paths {
		abs, err := filepath.Abs(filepath.Clean(path))
		if err != nil {
			return err
		}

		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			return fsnl.ErrClosed
		}
		if _, ok := w.roots[abs]; ok {
			w.mu.Unlock()
			continue
		}
		w.roots[abs] = struct{}{}
		w.mu.Unlock()

		if err := w.inner.Add(abs); err != nil {
			w.mu.Lock()
			delete(w.roots, abs)
			w.mu.Unlock()
			return err
		}
	}
	return nil
}

// Watch watches a single path. It is an alias for WatchAllChanges.
func (w *Watcher) Watch(path string) error { return w.WatchAllChanges(path) }

// GetEvent returns the next event or nil on timeout. A nil event with a nil
// error means that no event arrived within the timeout.
func (w *Watcher) GetEvent(timeout time.Duration) (*Event, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case event, ok := <-w.inner.Events:
		if !ok {
			return nil, nil
		}
		return w.makeEvent(event), nil
	case err, ok := <-w.inner.Errors:
		if !ok {
			return nil, nil
		}
		return nil, err
	case <-timer.C:
		return nil, nil
	}
}

// GetSeries collects up to maxSeries events, waiting up to timeout after each
// individual event.
func (w *Watcher) GetSeries(timeout time.Duration, maxSeries int) ([]Event, error) {
	if maxSeries <= 0 {
		maxSeries = 64
	}
	var series []Event
	event, err := w.GetEvent(timeout)
	if err != nil || event == nil {
		return series, err
	}
	series = append(series, *event)
	for len(series) < maxSeries {
		event, err = w.GetEvent(timeout)
		if err != nil {
			return series, err
		}
		if event == nil {
			break
		}
		series = append(series, *event)
	}
	return series, nil
}

// ConsumeUntilRestart drains events until the timeout expires. restart is
// true when at least one restart event was seen; found is false when no
// events arrived at all.
func (w *Watcher) ConsumeUntilRestart(timeout time.Duration) (restart bool, found bool, err error) {
	series, err := w.GetSeries(timeout, 64)
	if err != nil {
		return false, len(series) > 0, err
	}
	for _, event := range series {
		if event.Restart {
			restart = true
		}
	}
	return restart, len(series) > 0, nil
}

// Close stops watching.
func (w *Watcher) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	w.mu.Unlock()
	return w.inner.Close()
}

func (w *Watcher) makeEvent(event fsnl.Event) *Event {
	out := &Event{Name: event.Name, Op: mapOp(event.Op)}
	if event.Op&(fsnl.Remove|fsnl.Rename) != 0 {
		w.mu.Lock()
		_, out.Restart = w.roots[filepath.Clean(event.Name)]
		w.mu.Unlock()
	}
	return out
}
