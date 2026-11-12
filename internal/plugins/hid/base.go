package hid

import (
	"context"
	"math/rand"
	"reflect"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/mouse"
	"github.com/pikvm/pikvmgo/internal/validators"
)

const keySysRq = 99 // KEY_SYSRQ

// Driver is implemented by concrete HID backends. The Base type handles the
// common policy (ranges, jiggler, coalescing) and calls these raw methods.
type Driver interface {
	SendKeyEventRaw(key int, state bool)
	SendMouseButtonEventRaw(button int, state bool)
	SendMouseMoveEventRaw(toX, toY int)
	SendMouseRelativeEventRaw(deltaX, deltaY int)
	SendMouseWheelEventRaw(deltaX, deltaY int)
	ClearEventsRaw()
}

// BaseOptions returns the plugin options shared by all HID backends.
// It is the Go equivalent of BaseHid.get_plugin_options().
func BaseOptions() config.Scheme {
	return config.Scheme{
		"ignore_keys": config.O([]string{}, validators.StringListWith(validators.HIDKey)),
		"mouse_x_range": config.Scheme{
			"min": config.O(mouse.RangeMin, validators.HIDMouseMove),
			"max": config.O(mouse.RangeMax, validators.HIDMouseMove),
		},
		"mouse_y_range": config.Scheme{
			"min": config.O(mouse.RangeMin, validators.HIDMouseMove),
			"max": config.O(mouse.RangeMax, validators.HIDMouseMove),
		},
		"jiggler": config.Scheme{
			"enabled":  config.O(true, validators.Bool),
			"active":   config.O(false, validators.Bool),
			"interval": config.O(60, validators.IntF1),
		},
	}
}

// Base implements the common part of BaseHid. Concrete plugins embed it and
// call SetDriver/SetSnapshot during construction.
type Base struct {
	driver   Driver
	snapshot func() map[string]any

	ignoreKeys map[int]struct{}

	mouseXMin int
	mouseXMax int
	mouseYMin int
	mouseYMax int

	jMu        sync.Mutex
	jEnabled   bool
	jActive    bool
	jInterval  int
	jAbsolute  bool
	jLastX     int
	jLastY     int
	jActivity  time.Time
	jStop      context.CancelFunc
	jWG        sync.WaitGroup
	jStartedMu sync.Mutex

	notify chan struct{}
}

// NewBase builds the shared HID state from the plugin config section.
func NewBase(c *config.Section) *Base {
	b := &Base{
		ignoreKeys: map[int]struct{}{},
		mouseXMin:  mouse.RangeMin,
		mouseXMax:  mouse.RangeMax,
		mouseYMin:  mouse.RangeMin,
		mouseYMax:  mouse.RangeMax,
		jEnabled:   true,
		jInterval:  60,
		jAbsolute:  true,
		jActivity:  time.Now(),
		notify:     make(chan struct{}, 1),
	}
	if c == nil {
		return b
	}

	for _, name := range c.StringList("ignore_keys") {
		if code, ok := keyboard.WEB_TO_EVDEV[name]; ok {
			b.ignoreKeys[code] = struct{}{}
		}
	}
	for _, spec := range []struct {
		section string
		minKey  string
		maxKey  string
		min     *int
		max     *int
	}{
		{"mouse_x_range", "min", "max", &b.mouseXMin, &b.mouseXMax},
		{"mouse_y_range", "min", "max", &b.mouseYMin, &b.mouseYMax},
	} {
		if sub := c.Section(spec.section); sub != nil {
			if sub.Has(spec.minKey) {
				*spec.min = sub.Int(spec.minKey)
			}
			if sub.Has(spec.maxKey) {
				*spec.max = sub.Int(spec.maxKey)
			}
		}
	}
	if sub := c.Section("jiggler"); sub != nil {
		if sub.Has("enabled") {
			b.jEnabled = sub.Bool("enabled")
		}
		if sub.Has("active") {
			b.jActive = sub.Bool("active")
		}
		if sub.Has("interval") {
			b.jInterval = sub.Int("interval")
		}
	}
	return b
}

// SetDriver wires the concrete backend into Base.
func (b *Base) SetDriver(driver Driver) { b.driver = driver }

// SetSnapshot wires GetState of the concrete plugin into the state poller.
func (b *Base) SetSnapshot(snapshot func() map[string]any) { b.snapshot = snapshot }

// TriggerState schedules a state comparison/broadcast.
func (b *Base) TriggerState() {
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

// PollState yields state snapshots whenever they change. The channel is
// closed when ctx is cancelled.
func (b *Base) PollState(ctx context.Context) <-chan map[string]any {
	out := make(chan map[string]any, 1)
	go func() {
		defer close(out)
		var prev map[string]any
		emit := func() bool {
			if b.snapshot == nil {
				return true
			}
			cur := b.snapshot()
			if prev != nil && reflect.DeepEqual(prev, cur) {
				return true
			}
			prev = cur
			select {
			case out <- cur:
			case <-ctx.Done():
				return false
			}
			return true
		}
		if !emit() {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-b.notify:
				if !emit() {
					return
				}
			}
		}
	}()
	return out
}

// SendKeyEvent sends a key report and, for finish mode, releases the key
// unless it is a modifier or SysRq.
func (b *Base) SendKeyEvent(key int, state, finish bool) {
	if b.driver == nil {
		return
	}
	b.driver.SendKeyEventRaw(key, state)
	if state && finish {
		_, isMod := keyboard.AllModifiers[key]
		if !isMod && key != keySysRq {
			b.driver.SendKeyEventRaw(key, false)
		}
	}
	b.bumpActivity()
}

// SendKeyEvents sends a sequence of events, optionally ignoring configured keys.
func (b *Base) SendKeyEvents(keys []KeyEvent, noIgnoreKeys bool, delay time.Duration) {
	for _, event := range keys {
		if !noIgnoreKeys {
			if _, ignored := b.ignoreKeys[event.Key]; ignored {
				continue
			}
		}
		if delay > 0 {
			time.Sleep(delay)
		}
		b.SendKeyEvent(event.Key, event.State, false)
	}
}

// SendMouseButtonEvent sends a mouse button report.
func (b *Base) SendMouseButtonEvent(button int, state bool) {
	if b.driver == nil {
		return
	}
	b.driver.SendMouseButtonEventRaw(button, state)
	b.bumpActivity()
}

// SendMouseMoveEvent sends an absolute mouse position, applying the configured
// mouse ranges first.
func (b *Base) SendMouseMoveEvent(toX, toY int) {
	b.jMu.Lock()
	b.jLastX = toX
	b.jLastY = toY
	xMin, xMax := b.mouseXMin, b.mouseXMax
	yMin, yMax := b.mouseYMin, b.mouseYMax
	b.jMu.Unlock()

	if xMin != mouse.RangeMin || xMax != mouse.RangeMax {
		toX = mouse.Remap(toX, xMin, xMax)
	}
	if yMin != mouse.RangeMin || yMax != mouse.RangeMax {
		toY = mouse.Remap(toY, yMin, yMax)
	}
	if b.driver != nil {
		b.driver.SendMouseMoveEventRaw(toX, toY)
	}
	b.bumpActivity()
}

// SendMouseRelativeEvent sends a single relative mouse report.
func (b *Base) SendMouseRelativeEvent(deltaX, deltaY int) {
	if b.driver == nil {
		return
	}
	b.driver.SendMouseRelativeEventRaw(deltaX, deltaY)
	b.bumpActivity()
}

// SendMouseRelativeEvents sends one or many relative deltas with optional
// squashing (coalescing) as in the Python implementation.
func (b *Base) SendMouseRelativeEvents(deltas [][2]int, squash bool) {
	b.processDeltas(deltas, squash, b.SendMouseRelativeEvent)
}

// SendMouseWheelEvent sends a single wheel report.
func (b *Base) SendMouseWheelEvent(deltaX, deltaY int) {
	if b.driver == nil {
		return
	}
	b.driver.SendMouseWheelEventRaw(deltaX, deltaY)
	b.bumpActivity()
}

// SendMouseWheelEvents sends wheel deltas with optional squashing.
func (b *Base) SendMouseWheelEvents(deltas [][2]int, squash bool) {
	b.processDeltas(deltas, squash, b.SendMouseWheelEvent)
}

func (b *Base) processDeltas(deltas [][2]int, squash bool, handler func(int, int)) {
	if !squash {
		for _, delta := range deltas {
			handler(delta[0], delta[1])
		}
		return
	}
	prevX, prevY := 0, 0
	for _, delta := range deltas {
		if abs(prevX+delta[0]) > 127 || abs(prevY+delta[1]) > 127 {
			handler(prevX, prevY)
			prevX, prevY = delta[0], delta[1]
		} else {
			prevX += delta[0]
			prevY += delta[1]
		}
	}
	if prevX != 0 || prevY != 0 {
		handler(prevX, prevY)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ClearEvents drops pending commands in the backend queue.
func (b *Base) ClearEvents() {
	if b.driver != nil {
		b.driver.ClearEventsRaw()
	}
}

// GetInactivitySeconds returns seconds since the last input event.
func (b *Base) GetInactivitySeconds() int {
	b.jMu.Lock()
	activity := b.jActivity
	b.jMu.Unlock()
	return int(time.Since(activity).Seconds())
}

func (b *Base) bumpActivity() {
	b.jMu.Lock()
	b.jActivity = time.Now()
	b.jMu.Unlock()
}

// SetJigglerAbsolute selects absolute or relative jiggler movements.
func (b *Base) SetJigglerAbsolute(absolute bool) {
	b.jMu.Lock()
	b.jAbsolute = absolute
	b.jMu.Unlock()
}

// SetJigglerActive enables/disables jiggling if the feature is enabled.
func (b *Base) SetJigglerActive(active bool) {
	b.jMu.Lock()
	if b.jEnabled {
		b.jActive = active
	}
	b.jMu.Unlock()
	b.TriggerState()
}

// JigglerState returns the "jiggler" state object.
func (b *Base) JigglerState() map[string]any {
	b.jMu.Lock()
	defer b.jMu.Unlock()
	return map[string]any{
		"jiggler": map[string]any{
			"enabled":  b.jEnabled,
			"active":   b.jActive,
			"interval": b.jInterval,
		},
	}
}

// StartJiggler runs the jiggler systask until ctx is cancelled or Cleanup is
// called.
func (b *Base) StartJiggler(ctx context.Context) {
	b.jStartedMu.Lock()
	defer b.jStartedMu.Unlock()
	if !b.jEnabled || b.jStop != nil {
		return
	}
	jctx, cancel := context.WithCancel(ctx)
	b.jStop = cancel
	b.jWG.Add(1)
	go func() {
		defer b.jWG.Done()
		b.jiggleLoop(jctx)
	}()
}

// Cleanup stops the jiggler task.
func (b *Base) Cleanup() {
	b.jStartedMu.Lock()
	cancel := b.jStop
	b.jStop = nil
	b.jStartedMu.Unlock()
	if cancel != nil {
		cancel()
	}
	b.jWG.Wait()
}

func (b *Base) jiggleLoop(ctx context.Context) {
	var interval time.Duration
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		b.jMu.Lock()
		active := b.jActive
		absolute := b.jAbsolute
		activity := b.jActivity
		lastX, lastY := b.jLastX, b.jLastY
		b.jMu.Unlock()
		if !active || time.Since(activity) < interval {
			continue
		}

		if absolute {
			for _, move := range []int{100, -100, 100, -100, 100, -100, 100, -100, 100, -100, 0} {
				b.SendMouseMoveEvent(
					mouse.Normalize(lastX+move),
					mouse.Normalize(lastY+move),
				)
				if !sleepContext(ctx, 100*time.Millisecond) {
					return
				}
			}
		} else {
			for i := 0; i < 5; i++ {
				b.SendMouseRelativeEvent(10, 10)
				if !sleepContext(ctx, 100*time.Millisecond) {
					return
				}
				b.SendMouseRelativeEvent(-10, -10)
				if !sleepContext(ctx, 100*time.Millisecond) {
					return
				}
			}
		}
		interval = b.rollInterval()
	}
}

func (b *Base) rollInterval() time.Duration {
	b.jMu.Lock()
	base := b.jInterval
	b.jMu.Unlock()
	jitter := int(float64(base) * 0.25)
	lo := base - jitter
	if lo < 1 {
		lo = 1
	}
	hi := base + jitter
	if hi < lo {
		hi = lo
	}
	return time.Duration(lo+rand.Intn(hi-lo+1)) * time.Second
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
