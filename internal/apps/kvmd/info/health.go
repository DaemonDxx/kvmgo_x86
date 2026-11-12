package info

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/env"
)

const (
	defaultThermalPath     = "/sys/class/thermal/thermal_zone0/temp"
	defaultProcStatPath    = "/proc/stat"
	defaultProcMeminfoPath = "/proc/meminfo"
)

// HealthOptions configures HealthInfoSubmanager.
type HealthOptions struct {
	VcgencmdCmd     []string
	IgnorePast      bool
	StatePoll       time.Duration
	ThermalPath     string
	ProcStatPath    string
	ProcMeminfoPath string
	RunCommand      func(context.Context, []string) (string, error)
}

// HealthInfoSubmanager implements the "health" info field.
type HealthInfoSubmanager struct {
	vcgencmdCmd     []string
	ignorePast      bool
	statePoll       time.Duration
	thermalPath     string
	procStatPath    string
	procMeminfoPath string
	runCommand      func(context.Context, []string) (string, error)
	notifier        *notifier

	mu      sync.Mutex
	prevCPU *cpuTimes
}

type cpuTimes struct {
	user, nice, system, idle, iowait, irq, softirq, steal, guest, guestNice float64
}

// NewHealth creates the health submanager.
func NewHealth(opts HealthOptions) *HealthInfoSubmanager {
	if len(opts.VcgencmdCmd) == 0 {
		opts.VcgencmdCmd = []string{"/usr/bin/vcgencmd"}
	}
	if opts.StatePoll <= 0 {
		opts.StatePoll = 5 * time.Second
	}
	if opts.ThermalPath == "" {
		opts.ThermalPath = env.SysfsPath(defaultThermalPath)
	}
	if opts.ProcStatPath == "" {
		opts.ProcStatPath = env.ProcfsPath(defaultProcStatPath)
	}
	if opts.ProcMeminfoPath == "" {
		opts.ProcMeminfoPath = env.ProcfsPath(defaultProcMeminfoPath)
	}
	if opts.RunCommand == nil {
		opts.RunCommand = runCommand
	}
	return &HealthInfoSubmanager{
		vcgencmdCmd:     append([]string(nil), opts.VcgencmdCmd...),
		ignorePast:      opts.IgnorePast,
		statePoll:       opts.StatePoll,
		thermalPath:     opts.ThermalPath,
		procStatPath:    opts.ProcStatPath,
		procMeminfoPath: opts.ProcMeminfoPath,
		runCommand:      opts.RunCommand,
		notifier:        newNotifier(),
	}
}

// GetState returns temperature, CPU load, memory and throttling flags.
func (h *HealthInfoSubmanager) GetState() any {
	return map[string]any{
		"temp": map[string]any{
			"cpu": h.cpuTemp(),
		},
		"cpu": map[string]any{
			"percent": h.cpuPercent(),
		},
		"mem":        h.memInfo(),
		"throttling": h.throttling(),
	}
}

// TriggerState asks the poller to re-read the state.
func (h *HealthInfoSubmanager) TriggerState() { h.notifier.Notify() }

// PollState emits the state whenever it changes.
func (h *HealthInfoSubmanager) PollState(ctx context.Context) <-chan any {
	out := make(chan any)
	go func() {
		defer close(out)
		var prev any
		first := true
		for {
			notified := h.notifier.WaitTimeout(ctx, h.statePoll)
			if ctx.Err() != nil {
				return
			}
			if notified {
				prev = nil
				first = true
			}
			state := h.GetState()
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

func (h *HealthInfoSubmanager) cpuTemp() any {
	data, err := os.ReadFile(h.thermalPath)
	if err != nil {
		return nil
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
	if err != nil {
		return nil
	}
	return value / 1000
}

func (h *HealthInfoSubmanager) cpuPercent() any {
	times, err := readCPUTimes(h.procStatPath)
	if err != nil {
		return nil
	}

	h.mu.Lock()
	prev := h.prevCPU
	h.prevCPU = &times
	h.mu.Unlock()

	current := times
	if prev != nil {
		current = current.sub(*prev)
	}

	user := current.user - current.guest
	nice := current.nice - current.guestNice
	idleAll := current.idle + current.iowait
	systemAll := current.system + current.irq + current.softirq
	virtual := current.guest + current.guestNice
	total := user + nice + systemAll + idleAll + current.steal + virtual
	if total < 1 {
		total = 1
	}
	return int(
		nice/total*100 +
			user/total*100 +
			systemAll/total*100 +
			(current.steal+current.guest)/total*100,
	)
}

func (h *HealthInfoSubmanager) memInfo() map[string]any {
	out := map[string]any{"percent": nil, "total": nil, "available": nil}
	data, err := os.ReadFile(h.procMeminfoPath)
	if err != nil {
		return out
	}
	values := map[string]int64{}
	for _, line := range strings.Split(string(data), "\n") {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		value, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		values[strings.TrimSpace(key)] = value
	}
	total, ok := values["MemTotal"]
	if !ok {
		return out
	}
	available, ok := values["MemAvailable"]
	if !ok {
		return out
	}
	percent := 0.0
	if total > 0 {
		percent = float64(total-available) / float64(total) * 100
	}
	const kB = 1024
	return map[string]any{
		"percent":   percent,
		"total":     total * kB,
		"available": available * kB,
	}
}

func (h *HealthInfoSubmanager) throttling() any {
	cmd := append(append([]string(nil), h.vcgencmdCmd...), "get_throttled")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	text, err := h.runCommand(ctx, cmd)
	if err != nil {
		return nil
	}
	parts := strings.Split(text, "=")
	rawFlags := strings.TrimSpace(parts[len(parts)-1])
	rawFlags = strings.TrimPrefix(strings.TrimPrefix(rawFlags, "0x"), "0X")
	flags, err := strconv.ParseInt(rawFlags, 16, 64)
	if err != nil {
		return nil
	}
	return map[string]any{
		"raw_flags": flags,
		"parsed_flags": map[string]any{
			"undervoltage": map[string]any{
				"now":  flags&(1<<0) != 0,
				"past": flags&(1<<16) != 0,
			},
			"freq_capped": map[string]any{
				"now":  flags&(1<<1) != 0,
				"past": flags&(1<<17) != 0,
			},
			"throttled": map[string]any{
				"now":  flags&(1<<2) != 0,
				"past": flags&(1<<18) != 0,
			},
		},
		"ignore_past": h.ignorePast,
	}
}

func readCPUTimes(path string) (cpuTimes, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cpuTimes{}, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return cpuTimes{}, os.ErrInvalid
		}
		values := make([]float64, 10)
		for i := 0; i < len(values) && i+1 < len(fields); i++ {
			value, err := strconv.ParseFloat(fields[i+1], 64)
			if err != nil {
				return cpuTimes{}, err
			}
			values[i] = value
		}
		return cpuTimes{
			user:      values[0],
			nice:      values[1],
			system:    values[2],
			idle:      values[3],
			iowait:    values[4],
			irq:       values[5],
			softirq:   values[6],
			steal:     values[7],
			guest:     values[8],
			guestNice: values[9],
		}, nil
	}
	return cpuTimes{}, os.ErrNotExist
}

func (t cpuTimes) sub(other cpuTimes) cpuTimes {
	return cpuTimes{
		user:      t.user - other.user,
		nice:      t.nice - other.nice,
		system:    t.system - other.system,
		idle:      t.idle - other.idle,
		iowait:    t.iowait - other.iowait,
		irq:       t.irq - other.irq,
		softirq:   t.softirq - other.softirq,
		steal:     t.steal - other.steal,
		guest:     t.guest - other.guest,
		guestNice: t.guestNice - other.guestNice,
	}
}
