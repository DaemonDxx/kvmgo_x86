package info

import (
	"context"
	"time"
)

// FanOptions configures FanInfoSubmanager.
type FanOptions struct {
	Daemon    string
	UnixPath  string
	Timeout   time.Duration
	StatePoll time.Duration
}

// FanInfoSubmanager implements the "fan" info field. The kvmd-fan socket
// client is not ported yet, so the fan is always reported as not monitored.
type FanInfoSubmanager struct {
	daemon    string
	unixPath  string
	timeout   time.Duration
	statePoll time.Duration
	notifier  *notifier
}

// NewFan creates the fan submanager.
func NewFan(opts FanOptions) *FanInfoSubmanager {
	if opts.StatePoll <= 0 {
		opts.StatePoll = 5 * time.Second
	}
	return &FanInfoSubmanager{
		daemon:    opts.Daemon,
		unixPath:  opts.UnixPath,
		timeout:   opts.Timeout,
		statePoll: opts.StatePoll,
		notifier:  newNotifier(),
	}
}

// GetState always reports the fan as not monitored.
func (f *FanInfoSubmanager) GetState() any {
	return map[string]any{
		"monitored": false,
		"state":     nil,
	}
}

// TriggerState asks the poller to re-read the state.
func (f *FanInfoSubmanager) TriggerState() { f.notifier.Notify() }

// PollState emits the state after each trigger. When a fan socket is
// configured, the state is also re-checked periodically, matching Python's
// polling cadence (the value is still always not monitored for now).
func (f *FanInfoSubmanager) PollState(ctx context.Context) <-chan any {
	if f.unixPath == "" {
		return pollOnNotify(ctx, f.notifier, f.GetState)
	}
	return pollChanged(ctx, f.notifier, f.statePoll, f.GetState)
}
