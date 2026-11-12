package info

import (
	"context"
	"os"
	"time"
)

// NodeInfoSubmanager implements the "node" info field.
type NodeInfoSubmanager struct {
	notifier *notifier
}

// NewNode creates the node submanager.
func NewNode() *NodeInfoSubmanager {
	return &NodeInfoSubmanager{notifier: newNotifier()}
}

// GetState returns the machine hostname.
func (n *NodeInfoSubmanager) GetState() any {
	host, _ := os.Hostname()
	return map[string]any{"host": host}
}

// TriggerState asks the poller to re-check the hostname.
func (n *NodeInfoSubmanager) TriggerState() { n.notifier.Notify() }

// PollState emits the state when it changes (checked once per second).
func (n *NodeInfoSubmanager) PollState(ctx context.Context) <-chan any {
	return pollChanged(ctx, n.notifier, time.Second, n.GetState)
}

func pollChanged(ctx context.Context, notifier *notifier, interval time.Duration, get func() any) <-chan any {
	out := make(chan any)
	go func() {
		defer close(out)
		var prev any
		first := true
		for {
			notified := notifier.WaitTimeout(ctx, interval)
			if ctx.Err() != nil {
				return
			}
			if notified {
				prev = nil
				first = true
			}
			state := get()
			if first || !deepEqual(state, prev) {
				prev = state
				first = false
				select {
				case out <- state:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}
