package info

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/env"
	"github.com/pikvm/pikvmgo/internal/version"
)

const defaultDeviceTreePath = "/proc/device-tree"

// SystemOptions configures SystemInfoSubmanager.
type SystemOptions struct {
	PlatformPath   string
	StreamerCmd    []string
	DeviceTreePath string
	Uname          func() map[string]any
	RunCommand     func(context.Context, []string) (string, error)
}

// SystemInfoSubmanager implements the "system" info field.
type SystemInfoSubmanager struct {
	platformPath   string
	streamerCmd    []string
	deviceTreePath string
	uname          func() map[string]any
	runCommand     func(context.Context, []string) (string, error)

	mu      sync.Mutex
	dtCache map[string]string

	notifier *notifier
}

// NewSystem creates the system submanager.
func NewSystem(opts SystemOptions) *SystemInfoSubmanager {
	if opts.DeviceTreePath == "" {
		opts.DeviceTreePath = env.ProcfsPath(defaultDeviceTreePath)
	}
	if opts.Uname == nil {
		opts.Uname = defaultUname
	}
	if opts.RunCommand == nil {
		opts.RunCommand = runCommand
	}
	return &SystemInfoSubmanager{
		platformPath:   opts.PlatformPath,
		streamerCmd:    append([]string(nil), opts.StreamerCmd...),
		deviceTreePath: opts.DeviceTreePath,
		uname:          opts.Uname,
		runCommand:     opts.RunCommand,
		dtCache:        map[string]string{},
		notifier:       newNotifier(),
	}
}

// GetState returns the system state.
func (s *SystemInfoSubmanager) GetState() any {
	base, baseOK := s.readDTFile("model", false)
	serial, serialOK := s.readDTFile("serial-number", true)
	platform := s.readPlatformFile()
	streamer := s.getStreamerInfo()

	platformState := map[string]any{
		"type":   "rpi",
		"base":   nil,
		"serial": nil,
		"model":  platform["model"],
		"video":  platform["video"],
		"board":  platform["board"],
	}
	if baseOK {
		platformState["base"] = base
	}
	if serialOK {
		platformState["serial"] = serial
	}

	return map[string]any{
		"kvmd":     map[string]any{"version": version.Version},
		"streamer": streamer,
		"kernel":   s.uname(),
		"platform": platformState,
	}
}

// TriggerState asks the poller to re-read the state.
func (s *SystemInfoSubmanager) TriggerState() { s.notifier.Notify() }

// PollState emits the state after each trigger.
func (s *SystemInfoSubmanager) PollState(ctx context.Context) <-chan any {
	return pollOnNotify(ctx, s.notifier, s.GetState)
}

func (s *SystemInfoSubmanager) readDTFile(name string, upper bool) (string, bool) {
	s.mu.Lock()
	if value, ok := s.dtCache[name]; ok {
		s.mu.Unlock()
		return value, true
	}
	s.mu.Unlock()

	path := filepath.Join(s.deviceTreePath, name)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	value := strings.Trim(string(data), " \t\r\n\x00")
	if upper {
		value = strings.ToUpper(value)
	}

	s.mu.Lock()
	s.dtCache[name] = value
	s.mu.Unlock()
	return value, true
}

func (s *SystemInfoSubmanager) readPlatformFile() map[string]any {
	out := map[string]any{"model": nil, "video": nil, "board": nil}
	if s.platformPath == "" {
		return out
	}
	data, err := os.ReadFile(s.platformPath)
	if err != nil {
		return out
	}
	parsed := map[string]string{}
	for _, row := range strings.Split(string(data), "\n") {
		row = strings.TrimSpace(row)
		key, value, ok := strings.Cut(row, "=")
		if !ok {
			continue
		}
		parsed[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	for _, key := range []string{"model", "video", "board"} {
		if value, ok := parsed["PIKVM_"+strings.ToUpper(key)]; ok {
			out[key] = value
		}
	}
	return out
}

func (s *SystemInfoSubmanager) getStreamerInfo() map[string]any {
	app := ""
	if len(s.streamerCmd) > 0 {
		app = filepath.Base(s.streamerCmd[0])
	}
	versionText := ""
	features := map[string]bool{}
	if len(s.streamerCmd) == 0 {
		return map[string]any{"app": app, "version": versionText, "features": features}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	path := s.streamerCmd[0]
	versionText, versionErr := s.runCommand(ctx, []string{path, "--version"})
	featuresText, featuresErr := s.runCommand(ctx, []string{path, "--features"})
	versionText = strings.TrimSpace(versionText)
	featuresText = strings.TrimSpace(featuresText)
	if versionErr != nil || featuresErr != nil {
		return map[string]any{
			"app":      app,
			"version":  "",
			"features": features,
		}
	}
	for _, line := range strings.Split(featuresText, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		features[fields[1]] = fields[0] == "+"
	}
	return map[string]any{
		"app":      app,
		"version":  versionText,
		"features": features,
	}
}

func defaultUname() map[string]any {
	fields := []struct {
		key  string
		flag string
	}{
		{"system", "-s"},
		{"release", "-r"},
		{"version", "-v"},
		{"machine", "-m"},
	}
	out := make(map[string]any, len(fields))
	for _, field := range fields {
		data, err := exec.Command("uname", field.flag).Output()
		value := ""
		if err == nil {
			value = strings.TrimSpace(string(data))
		}
		out[field.key] = value
	}
	return out
}

func runCommand(ctx context.Context, cmd []string) (string, error) {
	if len(cmd) == 0 {
		return "", fmt.Errorf("empty command")
	}
	out, err := exec.CommandContext(ctx, cmd[0], cmd[1:]...).Output()
	return strings.TrimSpace(string(out)), err
}
