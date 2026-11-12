package kvmd

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/aiotools"
	"github.com/pikvm/pikvmgo/internal/apps/kvmd/streamer"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
)

// snapshotTaker is the subset of *streamer.Streamer used by Snapshoter. It is
// an interface so unit tests can replace ustreamer with a fake.
type snapshotTaker interface {
	TakeSnapshot(ctx context.Context, save, load, allowOffline bool) (*streamer.Snapshot, error)
}

// Snapshoter periodically refreshes the cached stream snapshot in the
// background and keeps ustreamer alive while a snapshot is in flight. It is
// the Go equivalent of kvmd/apps/kvmd/snapshoter.py.
type Snapshoter struct {
	hid      hid.BaseHid
	streamer snapshotTaker
	logger   *slog.Logger

	idleInterval time.Duration
	liveInterval time.Duration

	wakeupKey  int
	wakeupMove int

	onlineDelay  time.Duration
	retries      int
	retriesDelay time.Duration

	mu          sync.Mutex
	snapshoting bool
}

// SnapshoterOptions configures a Snapshoter from explicit values.
type SnapshoterOptions struct {
	Hid          hid.BaseHid
	Streamer     snapshotTaker
	IdleInterval time.Duration
	LiveInterval time.Duration
	WakeupKey    int
	WakeupMove   int
	OnlineDelay  time.Duration
	Retries      int
	RetriesDelay time.Duration
	Logger       *slog.Logger
}

// NewSnapshoter builds a Snapshoter from explicit dependencies.
func NewSnapshoter(opts SnapshoterOptions) *Snapshoter {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	opts.IdleInterval, opts.LiveInterval = normalizeIntervals(opts.IdleInterval, opts.LiveInterval)
	return &Snapshoter{
		hid:          opts.Hid,
		streamer:     opts.Streamer,
		logger:       opts.Logger,
		idleInterval: opts.IdleInterval,
		liveInterval: opts.LiveInterval,
		wakeupKey:    opts.WakeupKey,
		wakeupMove:   opts.WakeupMove,
		onlineDelay:  opts.OnlineDelay,
		retries:      opts.Retries,
		retriesDelay: opts.RetriesDelay,
	}
}

// NewSnapshoterFromConfig builds a Snapshoter from the resolved kvmd.snapshot
// configuration section. A missing section disables periodic snapshots.
func NewSnapshoterFromConfig(root *config.Section, h hid.BaseHid, st *streamer.Streamer, logger *slog.Logger) *Snapshoter {
	opts := SnapshoterOptions{Hid: h, Streamer: st, Logger: logger}
	var cfg *config.Section
	if root != nil {
		if kvmdCfg := root.Section("kvmd"); kvmdCfg != nil {
			cfg = kvmdCfg.Section("snapshot")
		}
	}
	if cfg != nil {
		opts.IdleInterval = durationSeconds(cfg.Float("idle_interval"))
		opts.LiveInterval = durationSeconds(cfg.Float("live_interval"))
		opts.WakeupKey = keyboard.WEB_TO_EVDEV[cfg.String("wakeup_key")]
		opts.WakeupMove = cfg.Int("wakeup_move")
		opts.OnlineDelay = durationSeconds(cfg.Float("online_delay"))
		opts.Retries = cfg.Int("retries")
		opts.RetriesDelay = durationSeconds(cfg.Float("retries_delay"))
	}
	return NewSnapshoter(opts)
}

// Snapshoting reports whether a snapshot is currently being taken.
func (s *Snapshoter) Snapshoting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshoting
}

func (s *Snapshoter) setSnapshoting(value bool) {
	s.mu.Lock()
	s.snapshoting = value
	s.mu.Unlock()
}

// Run takes periodic snapshots until ctx is cancelled. isLive reports whether
// an interactive stream client is connected; notifier wakes the stream
// controller whenever snapshoting() changes.
func (s *Snapshoter) Run(ctx context.Context, isLive func() bool, notifier *aiotools.Notifier) {
	if s.idleInterval <= 0 && s.liveInterval <= 0 {
		<-ctx.Done()
		return
	}
	s.logger.Info(fmt.Sprintf("Running periodic stream snapshot: idle=%.2f; live=%.2f ...",
		s.idleInterval.Seconds(), s.liveInterval.Seconds()))

	sleepInterval := s.idleInterval
	if s.liveInterval < sleepInterval {
		sleepInterval = s.liveInterval
	}

	var lastSnapshot time.Time
	for {
		live := isLive()
		interval := s.idleInterval
		if live {
			interval = s.liveInterval
		}
		if time.Since(lastSnapshot) >= interval {
			s.takeSnapshot(ctx, live, notifier)
			lastSnapshot = time.Now()
		}
		if !sleepContext(ctx, sleepInterval) {
			return
		}
	}
}

func (s *Snapshoter) takeSnapshot(ctx context.Context, live bool, notifier *aiotools.Notifier) {
	if !live {
		s.logger.Info("Time to take the new idle snapshot")
	}
	s.setSnapshoting(true)
	s.notify(notifier)
	defer func() {
		s.setSnapshoting(false)
		s.notify(notifier)
	}()

	if !live {
		s.wakeup(ctx)
	}

	retries := s.retries
	for retries > 0 {
		snapshot, err := s.streamer.TakeSnapshot(ctx, true, false, false)
		if err == nil && snapshot != nil {
			if !live {
				s.logger.Info(fmt.Sprintf("New idle snapshot saved: %dx%d", snapshot.Width, snapshot.Height))
			}
			return
		}
		retries--
		if !sleepContext(ctx, s.retriesDelay) {
			return
		}
	}
	s.logger.Error(fmt.Sprintf("Can't take snapshot after %d retries", s.retries))
}

func (s *Snapshoter) wakeup(ctx context.Context) {
	if s.hid == nil {
		return
	}
	if s.wakeupKey > 0 {
		s.logger.Info("Waking up using keyboard ...")
		s.hid.SendKeyEvents([]hid.KeyEvent{
			{Key: s.wakeupKey, State: true},
			{Key: s.wakeupKey, State: false},
		}, true, 0)
	}
	if s.wakeupMove != 0 {
		s.logger.Info(fmt.Sprintf("Waking up using mouse move for %d units ...", s.wakeupMove))
		for _, move := range [][2]int{{0, 0}, {s.wakeupMove, s.wakeupMove}, {0, 0}} {
			s.hid.SendMouseMoveEvent(move[0], move[1])
		}
	}
	if s.onlineDelay > 0 {
		s.logger.Info(fmt.Sprintf("Waiting %.2f seconds for online ...", s.onlineDelay.Seconds()))
		sleepContext(ctx, s.onlineDelay)
	}
}

func (s *Snapshoter) notify(notifier *aiotools.Notifier) {
	if notifier != nil {
		notifier.Notify()
	}
}

func normalizeIntervals(idle, live time.Duration) (time.Duration, time.Duration) {
	if idle <= 0 && live <= 0 {
		return 0, 0
	}
	if idle <= 0 {
		idle = live
	}
	if live <= 0 {
		live = idle
	}
	return idle, live
}

func durationSeconds(seconds float64) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds * float64(time.Second))
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
