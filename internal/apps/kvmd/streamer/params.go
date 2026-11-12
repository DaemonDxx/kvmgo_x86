// Package streamer implements the Go port of kvmd/apps/kvmd/streamer:
// ustreamer parameters, process supervision and the exposed stream state.
package streamer

import (
	"fmt"
	"log/slog"
	"math"
	"sync"

	"github.com/pikvm/pikvmgo/internal/config"
)

const (
	keyDesiredFPS           = "desired_fps"
	keyQuality              = "quality"
	keyResolution           = "resolution"
	keyAvailableResolutions = "available_resolutions"
	keyH264                 = "h264"
	keyH264Bitrate          = "h264_bitrate"
	keyH264GOP              = "h264_gop"
)

// Params holds the desired ustreamer parameters, their limits and features.
type Params struct {
	mu sync.Mutex

	hasQuality    bool
	hasResolution bool
	hasH264       bool

	params     map[string]any
	limits     map[string]any
	available  []string
	fpsMin     int
	fpsMax     int
	bitrateMin int
	bitrateMax int
	gopMin     int
	gopMax     int
}

// NewParams builds Params from the resolved kvmd.streamer configuration
// section, matching the Python Params constructor.
func NewParams(cfg *config.Section) *Params {
	var (
		quality     int
		resolution  string
		available   []string
		desiredFPS  int
		desiredMin  int
		desiredMax  int
		h264Bitrate int
		h264Min     int
		h264Max     int
		h264GOP     int
		h264GOPMin  int
		h264GOPMax  int
	)
	if cfg != nil {
		quality = cfg.Int("quality")
		if sub := cfg.Section("resolution"); sub != nil {
			resolution = sub.String("default")
			available = append([]string(nil), sub.StringList("available")...)
		}
		if sub := cfg.Section("desired_fps"); sub != nil {
			desiredFPS = sub.Int("default")
			desiredMin = sub.Int("min")
			desiredMax = sub.Int("max")
		}
		if sub := cfg.Section("h264_bitrate"); sub != nil {
			h264Bitrate = sub.Int("default")
			h264Min = sub.Int("min")
			h264Max = sub.Int("max")
		}
		if sub := cfg.Section("h264_gop"); sub != nil {
			h264GOP = sub.Int("default")
			h264GOPMin = sub.Int("min")
			h264GOPMax = sub.Int("max")
		}
	}

	p := &Params{
		hasQuality:    quality != 0,
		hasResolution: resolution != "",
		hasH264:       h264Bitrate != 0,
		params:        map[string]any{keyDesiredFPS: clamp(desiredFPS, desiredMin, desiredMax)},
		limits: map[string]any{
			keyDesiredFPS: map[string]any{"min": desiredMin, "max": desiredMax},
		},
		available:  available,
		fpsMin:     desiredMin,
		fpsMax:     desiredMax,
		bitrateMin: h264Min,
		bitrateMax: h264Max,
		gopMin:     h264GOPMin,
		gopMax:     h264GOPMax,
	}
	if p.hasQuality {
		p.params[keyQuality] = quality
	}
	if p.hasResolution {
		p.params[keyResolution] = resolution
		p.limits[keyAvailableResolutions] = append([]string(nil), available...)
	}
	if p.hasH264 {
		p.params[keyH264Bitrate] = clamp(h264Bitrate, h264Min, h264Max)
		p.params[keyH264GOP] = clamp(h264GOP, h264GOPMin, h264GOPMax)
		p.limits[keyH264Bitrate] = map[string]any{"min": h264Min, "max": h264Max}
		p.limits[keyH264GOP] = map[string]any{"min": h264GOPMin, "max": h264GOPMax}
	}
	return p
}

// GetParams returns a copy of the desired parameters.
func (p *Params) GetParams() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return copyMap(p.params)
}

// GetLimits returns a deep copy of the configured limits.
func (p *Params) GetLimits() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()

	limits := make(map[string]any, len(p.limits))
	for key, value := range p.limits {
		switch typed := value.(type) {
		case map[string]any:
			limits[key] = copyMap(typed)
		case []string:
			limits[key] = append([]string(nil), typed...)
		default:
			limits[key] = typed
		}
	}
	return limits
}

// GetFeatures reports which optional parameter groups are available.
func (p *Params) GetFeatures() map[string]any {
	return map[string]any{
		keyQuality:    p.hasQuality,
		keyResolution: p.hasResolution,
		keyH264:       p.hasH264,
	}
}

// SetParams applies validated parameter changes. Quality is clamped to
// 1..100, resolution must be in the available list, and numeric limits are
// checked exactly like the Python implementation. Unknown or invalid values
// are ignored.
func (p *Params) SetParams(params map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()

	newParams := copyMap(p.params)

	if value, ok := intValue(params[keyQuality]); ok && p.hasQuality {
		newParams[keyQuality] = clamp(value, 1, 100)
	}
	if value, ok := params[keyResolution].(string); ok && p.hasResolution {
		for _, candidate := range p.available {
			if candidate == value {
				newParams[keyResolution] = value
				break
			}
		}
	}
	if value, ok := intValue(params[keyDesiredFPS]); ok {
		if p.fpsMin <= value && value <= p.fpsMax {
			newParams[keyDesiredFPS] = value
		}
	}
	if p.hasH264 {
		if value, ok := intValue(params[keyH264Bitrate]); ok {
			if p.bitrateMin <= value && value <= p.bitrateMax {
				newParams[keyH264Bitrate] = value
			}
		}
		if value, ok := intValue(params[keyH264GOP]); ok {
			if p.gopMin <= value && value <= p.gopMax {
				newParams[keyH264GOP] = value
			}
		}
	}
	p.params = newParams
}

// GetApplied merges the desired parameters with the ustreamer /state response.
// A malformed response is logged and ignored, so the caller always receives a
// valid parameter map.
func (p *Params) GetApplied(ss map[string]any) map[string]any {
	p.mu.Lock()
	applied := copyMap(p.params)
	p.mu.Unlock()

	if ss == nil {
		return applied
	}
	if err := p.mergeApplied(applied, ss); err != nil {
		slog.Default().Warn("invalid streamer response", "state", ss, "err", err)
		p.mu.Lock()
		applied = copyMap(p.params)
		p.mu.Unlock()
	}
	return applied
}

func (p *Params) mergeApplied(applied, ss map[string]any) error {
	source, ok := ss["source"].(map[string]any)
	if !ok {
		return fmt.Errorf("missing source object")
	}
	desiredFPS, ok := intValue(source[keyDesiredFPS])
	if !ok {
		return fmt.Errorf("missing source.desired_fps")
	}
	applied[keyDesiredFPS] = desiredFPS

	if p.hasResolution {
		resolution, ok := source[keyResolution].(map[string]any)
		if !ok {
			return fmt.Errorf("missing source.resolution")
		}
		width, okWidth := intValue(resolution["width"])
		height, okHeight := intValue(resolution["height"])
		if !okWidth || !okHeight {
			return fmt.Errorf("invalid source.resolution")
		}
		applied[keyResolution] = fmt.Sprintf("%dx%d", width, height)
	}

	if p.hasQuality {
		encoder, ok := ss["encoder"].(map[string]any)
		if !ok {
			return fmt.Errorf("missing encoder object")
		}
		quality, ok := intValue(encoder[keyQuality])
		if !ok {
			return fmt.Errorf("missing encoder.quality")
		}
		applied[keyQuality] = quality
	}

	if p.hasH264 {
		if raw, exists := ss[keyH264]; exists {
			h264, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("invalid h264 object")
			}
			bitrate, okBitrate := intValue(h264["bitrate"])
			gop, okGOP := intValue(h264["gop"])
			if !okBitrate || !okGOP {
				return fmt.Errorf("invalid h264 parameters")
			}
			applied[keyH264Bitrate] = bitrate
			applied[keyH264GOP] = gop
		}
	}
	return nil
}

func clamp(value, min, max int) int {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func copyMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func intValue(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int8:
		return int(typed), true
	case int16:
		return int(typed), true
	case int32:
		return int(typed), true
	case int64:
		return int(typed), true
	case uint:
		return int(typed), true
	case uint8:
		return int(typed), true
	case uint16:
		return int(typed), true
	case uint32:
		return int(typed), true
	case uint64:
		if uint64(int(typed)) != typed {
			return 0, false
		}
		return int(typed), true
	case float32:
		f := float64(typed)
		if math.Trunc(f) != f {
			return 0, false
		}
		return int(f), true
	case float64:
		if math.Trunc(typed) != typed {
			return 0, false
		}
		return int(typed), true
	}
	return 0, false
}
