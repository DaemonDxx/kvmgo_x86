// Package disabled implements the MSD stub backend.
package disabled

import (
	"context"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/msd"
)

// PluginOptions returns the disabled plugin options (none).
func PluginOptions() config.Scheme { return config.Scheme{} }

// Plugin reports that MSD management is unavailable and rejects every
// operation with MsdDisabledError.
type Plugin struct {
	notify chan struct{}
}

// New builds the disabled MSD backend.
func New(*config.Section) *Plugin {
	return &Plugin{notify: make(chan struct{}, 1)}
}

// Start implements msd.BaseMsd.
func (p *Plugin) Start(context.Context) error { return nil }

// GetState implements msd.BaseMsd.
func (p *Plugin) GetState() map[string]any {
	return map[string]any{
		"enabled": false,
		"online":  false,
		"busy":    false,
		"storage": nil,
		"drive":   nil,
	}
}

// TriggerState schedules a state broadcast.
func (p *Plugin) TriggerState() {
	select {
	case p.notify <- struct{}{}:
	default:
	}
}

// PollState yields the current state after each trigger. The channel is closed
// when ctx is cancelled.
func (p *Plugin) PollState(ctx context.Context) <-chan map[string]any {
	out := make(chan map[string]any, 1)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.notify:
				select {
				case out <- p.GetState():
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

// Cleanup implements msd.BaseMsd.
func (p *Plugin) Cleanup() error { return nil }

// Reset implements msd.BaseMsd.
func (p *Plugin) Reset() error { return &msd.MsdDisabledError{} }

// SetParams implements msd.BaseMsd.
func (p *Plugin) SetParams(msd.SetParams) error { return &msd.MsdDisabledError{} }

// SetConnected implements msd.BaseMsd.
func (p *Plugin) SetConnected(bool) error { return &msd.MsdDisabledError{} }

// ReadImage implements msd.BaseMsd.
func (p *Plugin) ReadImage(string) (msd.BaseMsdReader, error) {
	return nil, &msd.MsdDisabledError{}
}

// WriteImage implements msd.BaseMsd.
func (p *Plugin) WriteImage(string, int, bool, bool) (msd.BaseMsdWriter, error) {
	return nil, &msd.MsdDisabledError{}
}

// Remove implements msd.BaseMsd.
func (p *Plugin) Remove(string) error { return &msd.MsdDisabledError{} }

// IsRemoteURL implements msd.BaseMsd.
func (p *Plugin) IsRemoteURL(url string) bool { return msd.IsRemoteURL(url) }

var _ msd.BaseMsd = (*Plugin)(nil)
