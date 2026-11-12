package info

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pikvm/pikvmgo/internal/config"
)

var extrasNameRe = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

// ExtrasInfoSubmanager implements the "extras" info field.
type ExtrasInfoSubmanager struct {
	config   *config.Section
	basePath string
	notifier *notifier
}

// NewExtras creates the extras submanager. config is the resolved global
// configuration used to resolve "port" values from manifests.
func NewExtras(cfg *config.Section, path string) *ExtrasInfoSubmanager {
	return &ExtrasInfoSubmanager{config: cfg, basePath: path, notifier: newNotifier()}
}

// GetState reads every <extras>/<name>/manifest.yaml. Systemd status is not
// available in the Go port, so daemon extras always report enabled/started as
// false.
func (e *ExtrasInfoSubmanager) GetState() any {
	entries, err := os.ReadDir(e.basePath)
	if err != nil {
		return nil
	}
	extras := map[string]any{}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !entry.IsDir() {
			continue
		}
		manifest, err := loadYAMLMap(filepath.Join(e.basePath, name, "manifest.yaml"))
		if err != nil || manifest == nil {
			continue
		}
		e.rewriteDaemon(manifest)
		e.rewritePort(manifest)
		extras[extrasNameRe.ReplaceAllString(name, "_")] = manifest
	}
	return extras
}

// TriggerState asks the poller to re-read extras.
func (e *ExtrasInfoSubmanager) TriggerState() { e.notifier.Notify() }

// PollState emits the state after each trigger.
func (e *ExtrasInfoSubmanager) PollState(ctx context.Context) <-chan any {
	return pollOnNotify(ctx, e.notifier, e.GetState)
}

func (e *ExtrasInfoSubmanager) rewriteDaemon(extra map[string]any) {
	daemon, ok := extra["daemon"].(string)
	if !ok || strings.TrimSpace(daemon) == "" {
		return
	}
	extra["enabled"] = false
	extra["started"] = false
}

func (e *ExtrasInfoSubmanager) rewritePort(extra map[string]any) {
	portPath, ok := extra["port"].(string)
	if !ok || strings.TrimSpace(portPath) == "" {
		return
	}
	extra["port"] = e.resolvePort(portPath)
}

func (e *ExtrasInfoSubmanager) resolvePort(path string) int {
	parts := make([]string, 0)
	for _, part := range strings.Split(path, "/") {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return 0
	}
	section := e.config
	for _, part := range parts[:len(parts)-1] {
		if section == nil {
			return 0
		}
		section = section.Section(part)
	}
	if section == nil {
		return 0
	}
	switch value := section.Get(parts[len(parts)-1]).(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	}
	return 0
}
