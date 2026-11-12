package kvmd

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/aiotools"
	"github.com/pikvm/pikvmgo/internal/apps/kvmd/streamer"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
)

type fakeSnapshotFunc func(ctx context.Context, save, load, allowOffline bool) (*streamer.Snapshot, error)

type fakeSnapshotTaker struct {
	mu    sync.Mutex
	calls int
	take  fakeSnapshotFunc
}

func (f *fakeSnapshotTaker) TakeSnapshot(ctx context.Context, save, load, allowOffline bool) (*streamer.Snapshot, error) {
	f.mu.Lock()
	f.calls++
	take := f.take
	f.mu.Unlock()
	if take != nil {
		return take(ctx, save, load, allowOffline)
	}
	return &streamer.Snapshot{Online: true, Width: 100, Height: 50}, nil
}

func (f *fakeSnapshotTaker) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestNormalizeIntervals(t *testing.T) {
	for _, tc := range []struct {
		name               string
		idle, live         time.Duration
		wantIdle, wantLive time.Duration
	}{
		{"both zero", 0, 0, 0, 0},
		{"only idle", 5 * time.Second, 0, 5 * time.Second, 5 * time.Second},
		{"only live", 0, 3 * time.Second, 3 * time.Second, 3 * time.Second},
		{"both set", 2 * time.Second, 4 * time.Second, 2 * time.Second, 4 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotIdle, gotLive := normalizeIntervals(tc.idle, tc.live)
			if gotIdle != tc.wantIdle || gotLive != tc.wantLive {
				t.Fatalf("normalizeIntervals(%v, %v) = %v, %v; want %v, %v",
					tc.idle, tc.live, gotIdle, gotLive, tc.wantIdle, tc.wantLive)
			}
		})
	}
}

func TestSnapshoterDisabled(t *testing.T) {
	taker := &fakeSnapshotTaker{}
	snapshoter := NewSnapshoter(SnapshoterOptions{
		Streamer: taker,
		Retries:  1,
		Logger:   testLogger(),
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		snapshoter.Run(ctx, func() bool { return false }, aiotools.NewNotifier())
	}()
	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("disabled snapshoter did not stop")
	}
	if got := taker.callCount(); got != 0 {
		t.Fatalf("disabled snapshoter took %d snapshots", got)
	}
}

func TestSnapshoterIdleWakesUpAndSaves(t *testing.T) {
	hidFake := newFakeHID()
	taker := &fakeSnapshotTaker{}
	snapshoter := NewSnapshoter(SnapshoterOptions{
		Hid:          hidFake,
		Streamer:     taker,
		IdleInterval: 10 * time.Second,
		LiveInterval: 10 * time.Second,
		WakeupKey:    30, // KEY_A
		WakeupMove:   100,
		Retries:      3,
		RetriesDelay: time.Millisecond,
		Logger:       testLogger(),
	})

	notifier := aiotools.NewNotifier()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		snapshoter.Run(ctx, func() bool { return false }, notifier)
	}()

	waitAppCondition(t, time.Second, func() bool {
		return taker.callCount() >= 1 && !snapshoter.Snapshoting()
	})

	keys, buttons, moves, deltas := hidFake.counts()
	if keys != 2 || buttons != 0 || moves != 3 || deltas != 0 {
		t.Fatalf("wakeup events: keys=%d buttons=%d moves=%d deltas=%d", keys, buttons, moves, deltas)
	}
	if got, want := hidFake.keyEvents(), []hid.KeyEvent{{Key: 30, State: true}, {Key: 30, State: false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("wakeup keys = %#v, want %#v", got, want)
	}
	if !notifier.WaitTimeout(ctx, time.Second) {
		t.Fatal("snapshoter did not notify the stream controller")
	}

	cancel()
	<-done
}

func TestSnapshoterLiveDoesNotWakeUp(t *testing.T) {
	hidFake := newFakeHID()
	taker := &fakeSnapshotTaker{}
	snapshoter := NewSnapshoter(SnapshoterOptions{
		Hid:          hidFake,
		Streamer:     taker,
		IdleInterval: time.Minute,
		LiveInterval: time.Minute,
		WakeupKey:    30,
		WakeupMove:   100,
		Retries:      1,
		Logger:       testLogger(),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		snapshoter.Run(ctx, func() bool { return true }, aiotools.NewNotifier())
	}()

	waitAppCondition(t, time.Second, func() bool {
		return taker.callCount() >= 1 && !snapshoter.Snapshoting()
	})
	keys, buttons, moves, deltas := hidFake.counts()
	if keys != 0 || buttons != 0 || moves != 0 || deltas != 0 {
		t.Fatalf("live snapshot must not wake up the host: keys=%d buttons=%d moves=%d deltas=%d",
			keys, buttons, moves, deltas)
	}

	cancel()
	<-done
}

func TestSnapshoterRetriesThenSucceeds(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	taker := &fakeSnapshotTaker{take: func(context.Context, bool, bool, bool) (*streamer.Snapshot, error) {
		mu.Lock()
		attempts++
		attempt := attempts
		mu.Unlock()
		if attempt < 3 {
			return nil, nil
		}
		return &streamer.Snapshot{Online: true, Width: 64, Height: 32}, nil
	}}
	snapshoter := NewSnapshoter(SnapshoterOptions{
		Streamer:     taker,
		IdleInterval: 10 * time.Second,
		LiveInterval: 10 * time.Second,
		Retries:      5,
		RetriesDelay: time.Millisecond,
		Logger:       testLogger(),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		snapshoter.Run(ctx, func() bool { return false }, aiotools.NewNotifier())
	}()

	waitAppCondition(t, time.Second, func() bool {
		return taker.callCount() >= 3 && !snapshoter.Snapshoting()
	})
	if got := taker.callCount(); got != 3 {
		t.Fatalf("TakeSnapshot calls = %d, want 3", got)
	}

	cancel()
	<-done
}

func TestSnapshoterGivesUpAfterRetries(t *testing.T) {
	const retries = 3
	for _, tc := range []struct {
		name string
		take fakeSnapshotFunc
	}{
		{"offline", func(context.Context, bool, bool, bool) (*streamer.Snapshot, error) {
			return nil, nil
		}},
		{"error", func(context.Context, bool, bool, bool) (*streamer.Snapshot, error) {
			return nil, errors.New("streamer is down")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			taker := &fakeSnapshotTaker{take: tc.take}
			snapshoter := NewSnapshoter(SnapshoterOptions{
				Streamer:     taker,
				IdleInterval: 10 * time.Second,
				LiveInterval: 10 * time.Second,
				Retries:      retries,
				RetriesDelay: time.Millisecond,
				Logger:       testLogger(),
			})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				snapshoter.Run(ctx, func() bool { return false }, aiotools.NewNotifier())
			}()

			waitAppCondition(t, time.Second, func() bool {
				return taker.callCount() >= retries && !snapshoter.Snapshoting()
			})
			if got := taker.callCount(); got != retries {
				t.Fatalf("TakeSnapshot calls = %d, want %d", got, retries)
			}

			cancel()
			<-done
		})
	}
}

func TestSnapshoterSnapshotingFlagDuringSnapshot(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	taker := &fakeSnapshotTaker{take: func(context.Context, bool, bool, bool) (*streamer.Snapshot, error) {
		once.Do(func() { close(started) })
		<-release
		return &streamer.Snapshot{Online: true, Width: 10, Height: 10}, nil
	}}
	snapshoter := NewSnapshoter(SnapshoterOptions{
		Streamer:     taker,
		IdleInterval: 10 * time.Second,
		LiveInterval: 10 * time.Second,
		Retries:      1,
		Logger:       testLogger(),
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		snapshoter.Run(ctx, func() bool { return false }, aiotools.NewNotifier())
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("snapshot was not started")
	}
	if !snapshoter.Snapshoting() {
		t.Fatal("Snapshoting() is false while a snapshot is in flight")
	}

	close(release)
	waitAppCondition(t, time.Second, func() bool { return !snapshoter.Snapshoting() })

	cancel()
	<-done
}

// TestAppStreamerControllerKeepsStreamerDuringSnapshot verifies the integration
// between the periodic snapshoter and the stream controller: ustreamer must stay
// alive while a snapshot is being taken and may stop once the snapshot is done.
func TestAppStreamerControllerKeepsStreamerDuringSnapshot(t *testing.T) {
	dir := shortTestDir(t, "snap")
	ustreamerSock := filepath.Join(dir, "u.sock")

	started := make(chan struct{})
	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)

	server := &fakeStreamerServer{
		state: map[string]any{
			"source": map[string]any{
				"desired_fps": float64(30),
				"resolution":  map[string]any{"width": float64(1280), "height": float64(720)},
			},
			"encoder": map[string]any{"quality": float64(80)},
		},
		online:   true,
		width:    100,
		height:   50,
		snapshot: makeStreamerJPEG(t, 100, 50),
		started:  started,
		gate:     gate,
	}
	startFakeStreamerServer(t, ustreamerSock, server)

	runner := &fakeStreamerRunner{}
	snapshotConfig := map[string]any{
		"idle_interval": 10.0,
		"live_interval": 10.0,
		"online_delay":  0.0,
	}
	_, _ = startStreamerTestApp(t, dir, ustreamerSock, runner, false, streamerFeatures(), snapshotConfig)

	// The periodic snapshot reaches ustreamer and blocks there.
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("periodic snapshot was not started")
	}
	// While the snapshot is in flight, the controller must start ustreamer even
	// without interactive clients.
	waitAppCondition(t, 3*time.Second, func() bool {
		return runner.startCount() >= 1 && runner.isRunning()
	})

	// Releasing the snapshot allows the controller to stop the idle ustreamer.
	releaseGate()
	waitAppCondition(t, 3*time.Second, func() bool {
		return runner.stopCount() >= 1 && !runner.isRunning()
	})
}
