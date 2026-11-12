package info

import (
	"context"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// MetaInfoSubmanager implements the "meta" info field.
type MetaInfoSubmanager struct {
	metaPath string
	notifier *notifier
}

// NewMeta creates the meta submanager.
func NewMeta(path string) *MetaInfoSubmanager {
	return &MetaInfoSubmanager{metaPath: path, notifier: newNotifier()}
}

// GetState loads meta.yaml. Following the Python implementation, a missing or
// malformed file, or a file without server.host, yields nil.
func (m *MetaInfoSubmanager) GetState() any {
	meta, err := loadYAMLMap(m.metaPath)
	if err != nil {
		return nil
	}
	if meta == nil {
		meta = map[string]any{}
	}
	server, ok := meta["server"].(map[string]any)
	if !ok {
		return nil
	}
	if _, ok := server["host"]; !ok {
		return nil
	}
	if host, ok := server["host"].(string); ok && host == "@auto" {
		if hostname, err := os.Hostname(); err == nil {
			server["host"] = hostname
		}
	}
	return meta
}

// ServerHost returns meta.server.host or the machine hostname.
func (m *MetaInfoSubmanager) ServerHost() string {
	if state, ok := m.GetState().(map[string]any); ok {
		if server, ok := state["server"].(map[string]any); ok {
			host := strings.TrimSpace(toString(server["host"]))
			if host != "" {
				return host
			}
		}
	}
	host, _ := os.Hostname()
	return host
}

// TriggerState asks the poller to re-read meta.yaml.
func (m *MetaInfoSubmanager) TriggerState() { m.notifier.Notify() }

// PollState emits the state after each trigger.
func (m *MetaInfoSubmanager) PollState(ctx context.Context) <-chan any {
	return pollOnNotify(ctx, m.notifier, m.GetState)
}

func loadYAMLMap(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := yaml.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func toString(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}
