// Package info implements kvmd/apps/kvmd/info: the state exposed by /info and
// the periodic "info" websocket events.
package info

import (
	"context"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/aiotools"
	"github.com/pikvm/pikvmgo/internal/config"
)

// Submanager is the Go equivalent of BaseInfoSubmanager.
type Submanager interface {
	GetState() any
	PollState(ctx context.Context) <-chan any
	TriggerState()
}

// InfoManager aggregates all info submanagers.
type InfoManager struct {
	subs  map[string]Submanager
	order []string
}

var defaultOrder = []string{
	"system",
	"auth",
	"meta",
	"extras",
	"health",
	"uptime",
	"node",
	"fan",
}

type notifier = aiotools.Notifier

func newNotifier() *notifier { return aiotools.NewNotifier() }

func deepEqual(a, b any) bool { return reflect.DeepEqual(a, b) }

// New builds an InfoManager from the resolved global configuration.
func New(root *config.Section) *InfoManager {
	kvmd := child(root, "kvmd")
	infoCfg := child(kvmd, "info")
	authCfg := child(kvmd, "auth")
	streamerCfg := child(kvmd, "streamer")
	hwCfg := child(infoCfg, "hw")
	fanCfg := child(infoCfg, "fan")

	subs := map[string]Submanager{
		"system": NewSystem(SystemOptions{
			PlatformPath: configString(hwCfg, "platform", "/usr/lib/kvmd/platform"),
			StreamerCmd:  configStrings(streamerCfg, "cmd", []string{"/bin/true"}),
		}),
		"auth":   NewAuth(configBool(authCfg, "enabled", true)),
		"meta":   NewMeta(configString(infoCfg, "meta", "/etc/kvmd/meta.yaml")),
		"extras": NewExtras(root, configString(infoCfg, "extras", "/usr/share/kvmd/extras")),
		"health": NewHealth(HealthOptions{
			VcgencmdCmd:     configStrings(hwCfg, "vcgencmd_cmd", []string{"/usr/bin/vcgencmd"}),
			IgnorePast:      configBool(hwCfg, "ignore_past", false),
			StatePoll:       configDuration(hwCfg, "state_poll", 5*time.Second),
			ThermalPath:     defaultThermalPath,
			ProcStatPath:    defaultProcStatPath,
			ProcMeminfoPath: defaultProcMeminfoPath,
		}),
		"uptime": NewUptime(""),
		"node":   NewNode(),
		"fan": NewFan(FanOptions{
			Daemon:    configString(fanCfg, "daemon", "kvmd-fan"),
			UnixPath:  configString(fanCfg, "unix", ""),
			Timeout:   configDuration(fanCfg, "timeout", 5*time.Second),
			StatePoll: configDuration(fanCfg, "state_poll", 5*time.Second),
		}),
	}
	return &InfoManager{subs: subs, order: append([]string(nil), defaultOrder...)}
}

// Fields returns submanager names in the Python declaration order.
func (m *InfoManager) Fields() []string {
	return append([]string(nil), m.order...)
}

// TriggerState asks every submanager to re-read its state.
func (m *InfoManager) TriggerState() {
	for _, field := range m.order {
		if sub := m.subs[field]; sub != nil {
			sub.TriggerState()
		}
	}
}

// GetState returns the requested fields collected concurrently. An empty field
// list means all submanagers.
func (m *InfoManager) GetState(fields []string) map[string]any {
	fields = m.normalizeFields(fields)
	state := make(map[string]any, len(fields))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, field := range fields {
		sub := m.subs[field]
		if sub == nil {
			continue
		}
		wg.Add(1)
		go func(field string, sub Submanager) {
			defer wg.Done()
			value := sub.GetState()
			mu.Lock()
			state[field] = value
			mu.Unlock()
		}(field, sub)
	}
	wg.Wait()
	return state
}

// GetStateLegacy implements the old "hw" aggregate. The health and platform
// parts are moved under "hw"; "system" is removed unless it was requested
// explicitly.
func (m *InfoManager) GetStateLegacy(fields []string) map[string]any {
	fieldsSet := make(map[string]struct{})
	if len(fields) == 0 {
		for _, field := range m.order {
			fieldsSet[field] = struct{}{}
		}
	} else {
		for _, field := range fields {
			fieldsSet[field] = struct{}{}
		}
	}

	_, systemRequested := fieldsSet["system"]

	hw := false
	if _, ok := fieldsSet["hw"]; ok {
		hw = true
		delete(fieldsSet, "hw")
		fieldsSet["health"] = struct{}{}
		fieldsSet["system"] = struct{}{}
	}
	keys := make([]string, 0, len(fieldsSet))
	for field := range fieldsSet {
		keys = append(keys, field)
	}

	state := m.GetState(keys)
	if hw {
		var platform any
		if systemState, ok := state["system"].(map[string]any); ok {
			platform = systemState["platform"]
			delete(systemState, "platform")
		}
		state["hw"] = map[string]any{
			"health":   state["health"],
			"platform": platform,
		}
		delete(state, "health")
		if !systemRequested {
			delete(state, "system")
		}
	}
	return state
}

// PollState merges the per-field pollers into a stream of partial updates:
// {"field": state}. The channel is closed when ctx is cancelled.
func (m *InfoManager) PollState(ctx context.Context) <-chan map[string]any {
	out := make(chan map[string]any)
	var wg sync.WaitGroup
	for _, field := range m.order {
		sub := m.subs[field]
		if sub == nil {
			continue
		}
		wg.Add(1)
		go func(field string, sub Submanager) {
			defer wg.Done()
			for value := range sub.PollState(ctx) {
				select {
				case out <- map[string]any{field: value}:
				case <-ctx.Done():
					return
				}
			}
		}(field, sub)
	}
	go func() {
		wg.Wait()
		close(out)
	}()
	return out
}

func (m *InfoManager) normalizeFields(fields []string) []string {
	if len(fields) == 0 {
		return append([]string(nil), m.order...)
	}
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if _, ok := seen[field]; ok {
			continue
		}
		seen[field] = struct{}{}
		out = append(out, field)
	}
	sort.Strings(out)
	return out
}

// pollOnNotify returns a poller that emits a fresh state after each trigger.
func pollOnNotify(ctx context.Context, notifier *aiotools.Notifier, get func() any) <-chan any {
	out := make(chan any)
	go func() {
		defer close(out)
		for {
			if !notifier.Wait(ctx) {
				return
			}
			select {
			case out <- get():
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

// pollPeriodic emits state on every interval or trigger.
func pollPeriodic(ctx context.Context, notifier *aiotools.Notifier, interval time.Duration, get func() any) <-chan any {
	out := make(chan any)
	go func() {
		defer close(out)
		for {
			notifier.WaitTimeout(ctx, interval)
			if ctx.Err() != nil {
				return
			}
			select {
			case out <- get():
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

func child(section *config.Section, key string) *config.Section {
	if section == nil {
		return nil
	}
	return section.Section(key)
}

func configString(section *config.Section, key, def string) string {
	if section == nil {
		return def
	}
	value := section.String(key)
	if value == "" {
		return def
	}
	return value
}

func configStrings(section *config.Section, key string, def []string) []string {
	if section == nil {
		return def
	}
	value := section.StringList(key)
	if len(value) == 0 {
		return def
	}
	return value
}

func configBool(section *config.Section, key string, def bool) bool {
	if section == nil {
		return def
	}
	if !section.Has(key) {
		return def
	}
	return section.Bool(key)
}

func configDuration(section *config.Section, key string, def time.Duration) time.Duration {
	if section == nil {
		return def
	}
	value := time.Duration(section.Float(key) * float64(time.Second))
	if value <= 0 {
		return def
	}
	return value
}
