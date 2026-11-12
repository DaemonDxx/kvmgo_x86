package info

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pikvm/pikvmgo/internal/env"
)

const (
	defaultUptimePath = "/proc/uptime"
	uptimeResolution  = 5 * time.Second
)

// UptimeInfoSubmanager implements the "uptime" info field.
type UptimeInfoSubmanager struct {
	path     string
	notifier *notifier
}

// NewUptime creates the uptime submanager. An empty path means /proc/uptime.
func NewUptime(path string) *UptimeInfoSubmanager {
	if path == "" {
		path = env.ProcfsPath(defaultUptimePath)
	}
	return &UptimeInfoSubmanager{path: path, notifier: newNotifier()}
}

// GetState returns the total uptime and its human-friendly parts.
func (u *UptimeInfoSubmanager) GetState() any {
	total := u.readUptime()
	days := total / 86400
	hours := (total % 86400) / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	return map[string]any{
		"total": total,
		"parts": map[string]any{
			"days":    days,
			"hours":   hours,
			"minutes": minutes,
			"seconds": seconds,
		},
	}
}

// TriggerState asks the poller to re-read uptime.
func (u *UptimeInfoSubmanager) TriggerState() { u.notifier.Notify() }

// PollState emits the state every five seconds or after a trigger.
func (u *UptimeInfoSubmanager) PollState(ctx context.Context) <-chan any {
	return pollPeriodic(ctx, u.notifier, uptimeResolution, u.GetState)
}

func (u *UptimeInfoSubmanager) readUptime() int {
	data, err := os.ReadFile(u.path)
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return int(value)
}
