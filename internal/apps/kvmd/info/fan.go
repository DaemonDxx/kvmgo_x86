package info

import (
	"context"
	"encoding/json"
	"log/slog"
	"os/exec"
	"strings"
	"time"

	"github.com/pikvm/pikvmgo/internal/htclient"
)

// FanOptions configures FanInfoSubmanager.
type FanOptions struct {
	Daemon    string
	UnixPath  string
	Timeout   time.Duration
	StatePoll time.Duration
}

type FanInfoSubmanager struct {
	daemon     string
	unixPath   string
	timeout    time.Duration
	statePoll  time.Duration
	notifier   *notifier
	unitStatus func(context.Context, string) (bool, error)
}

func NewFan(opts FanOptions) *FanInfoSubmanager {
	if opts.StatePoll <= 0 {
		opts.StatePoll = 5 * time.Second
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Second
	}
	return &FanInfoSubmanager{daemon: opts.Daemon, unixPath: opts.UnixPath, timeout: opts.Timeout, statePoll: opts.StatePoll, notifier: newNotifier(), unitStatus: fanUnitMonitored}
}

// fanUnitMonitored uses systemctl's machine-readable properties. The enabled
// states match SystemdUnitInfo.get_status in KVMD.
func fanUnitMonitored(ctx context.Context, name string) (bool, error) {
	if !strings.HasSuffix(name, ".service") {
		name += ".service"
	}
	data, err := exec.CommandContext(ctx, "systemctl", "show", "--property=ActiveState,UnitFileState", "--", name).Output()
	if err != nil {
		return false, err
	}
	var active, enabled bool
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "ActiveState":
			active = value == "active"
		case "UnitFileState":
			switch value {
			case "enabled", "enabled-runtime", "static", "indirect", "generated":
				enabled = true
			}
		}
	}
	return active || enabled, nil
}

func (f *FanInfoSubmanager) GetState() any { return f.getState(context.Background()) }

func (f *FanInfoSubmanager) getState(parent context.Context) map[string]any {
	result := map[string]any{"monitored": false, "state": nil}
	if f.unixPath == "" {
		return result
	}
	ctx, cancel := context.WithTimeout(parent, f.timeout)
	defer cancel()
	monitored, err := f.unitStatus(ctx, f.daemon)
	if err != nil {
		slog.Error("Can't get fan service status", "daemon", f.daemon, "err", err)
		return result
	}
	result["monitored"] = monitored
	if !monitored {
		return result
	}
	client := htclient.NewClient(htclient.ClientOptions{UnixPath: f.unixPath, Timeout: f.timeout, UserAgent: htclient.UserAgent("KVMD")})
	defer client.CloseIdleConnections()
	// Give the HTTP operation its own timeout, as in the Python implementation.
	requestCtx, requestCancel := context.WithTimeout(parent, f.timeout)
	defer requestCancel()
	state, err := client.GetResult(requestCtx, "/state", nil)
	if err != nil {
		slog.Error("Can't read fan state", "err", err)
		return result
	}
	result["state"] = state
	return result
}

func (f *FanInfoSubmanager) TriggerState() { f.notifier.Notify() }

func (f *FanInfoSubmanager) PollState(ctx context.Context) <-chan any {
	if f.unixPath == "" {
		return pollOnNotify(ctx, f.notifier, f.GetState)
	}
	out := make(chan any)
	go func() {
		defer close(out)
		var prev string
		for {
			forced := f.notifier.WaitTimeout(ctx, f.statePoll)
			if ctx.Err() != nil {
				return
			}
			state := f.getState(ctx)
			// Normalize a copy for comparison, preserving the actual timestamp in events.
			raw, _ := json.Marshal(state)
			var pure map[string]any
			_ = json.Unmarshal(raw, &pure)
			if fan, ok := pure["state"].(map[string]any); ok {
				if service, ok := fan["service"].(map[string]any); ok {
					service["now_ts"] = 0
				}
			}
			normalized, _ := json.Marshal(pure)
			if !forced && prev == string(normalized) {
				continue
			}
			prev = string(normalized)
			select {
			case out <- state:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}
