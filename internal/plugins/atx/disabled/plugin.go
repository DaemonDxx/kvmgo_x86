// Package disabled implements the ATX stub backend.
package disabled

import (
	"context"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/atx"
)

// PluginOptions returns the disabled plugin options (none).
func PluginOptions() config.Scheme { return config.Scheme{} }

// Plugin reports that ATX management is unavailable and rejects every
// operation with AtxDisabledError.
type Plugin struct {
	notify chan struct{}
}

// New builds the disabled ATX backend.
func New(*config.Section) *Plugin {
	return &Plugin{notify: make(chan struct{}, 1)}
}

// Start implements atx.BaseAtx.
func (p *Plugin) Start(context.Context) error { return nil }

// GetState implements atx.BaseAtx.
func (p *Plugin) GetState() map[string]any {
	return map[string]any{
		"enabled": false,
		"busy":    false,
		"acts": map[string]any{
			"power": false,
			"reset": false,
		},
		"leds": map[string]any{
			"power": false,
			"hdd":   false,
		},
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

// Cleanup implements atx.BaseAtx.
func (p *Plugin) Cleanup() error { return nil }

// PowerOn implements atx.BaseAtx.
func (p *Plugin) PowerOn(bool) error { return &atx.AtxDisabledError{} }

// PowerOff implements atx.BaseAtx.
func (p *Plugin) PowerOff(bool) error { return &atx.AtxDisabledError{} }

// PowerOffHard implements atx.BaseAtx.
func (p *Plugin) PowerOffHard(bool) error { return &atx.AtxDisabledError{} }

// PowerResetHard implements atx.BaseAtx.
func (p *Plugin) PowerResetHard(bool) error { return &atx.AtxDisabledError{} }

// ClickPower implements atx.BaseAtx.
func (p *Plugin) ClickPower(bool) error { return &atx.AtxDisabledError{} }

// ClickPowerLong implements atx.BaseAtx.
func (p *Plugin) ClickPowerLong(bool) error { return &atx.AtxDisabledError{} }

// ClickReset implements atx.BaseAtx.
func (p *Plugin) ClickReset(bool) error { return &atx.AtxDisabledError{} }

var _ atx.BaseAtx = (*Plugin)(nil)
