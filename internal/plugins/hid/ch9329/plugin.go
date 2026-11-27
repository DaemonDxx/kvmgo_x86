package ch9329

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
)

const readInterval = 100 * time.Millisecond

// Plugin is the CH9329 HID backend. It replaces the Python multiprocessing
// process with a goroutine and a FIFO that grows with pending input.
type Plugin struct {
	*hid.Base

	logger   *slog.Logger
	chip     *Chip
	keyboard *Keyboard
	mouse    *Mouse

	cmdMu    sync.Mutex
	cmds     [][]byte
	cmdReady chan struct{}
	stopped  bool

	online         atomic.Bool
	busy           atomic.Bool
	resetRequested atomic.Bool

	startMu sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// New builds a CH9329 plugin using the default logger.
func New(c *config.Section) *Plugin {
	return NewWithLogger(c, slog.Default())
}

// NewWithLogger builds a CH9329 plugin.
func NewWithLogger(c *config.Section, logger *slog.Logger) *Plugin {
	if logger == nil {
		logger = slog.Default()
	}
	device := "/dev/kvmd-hid"
	speed := 9600
	readTimeout := 0.3
	if c != nil {
		if c.Has("device") {
			device = c.String("device")
		}
		if c.Has("speed") {
			speed = c.Int("speed")
		}
		if c.Has("read_timeout") {
			readTimeout = c.Float("read_timeout")
		}
	}

	p := &Plugin{
		logger:   logger,
		chip:     NewChip(device, speed, time.Duration(readTimeout*float64(time.Second))),
		keyboard: NewKeyboard(),
		mouse:    NewMouse(),
		cmdReady: make(chan struct{}, 1),
	}
	p.Base = hid.NewBase(c)
	p.Base.SetDriver(p)
	p.Base.SetSnapshot(p.GetState)
	return p
}

// Start launches the HID command loop and the jiggler.
func (p *Plugin) Start(ctx context.Context) error {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	if p.cancel != nil {
		return nil
	}
	p.ctx, p.cancel = context.WithCancel(ctx)
	p.cmdMu.Lock()
	p.stopped = false
	p.cmdMu.Unlock()
	p.wg.Add(1)
	go p.loop()
	p.Base.StartJiggler(p.ctx)
	return nil
}

// Cleanup stops the HID loop and the jiggler.
func (p *Plugin) Cleanup() error {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	p.cmdMu.Lock()
	p.stopped = true
	p.cmds = nil
	p.cmdMu.Unlock()
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.wg.Wait()
	p.Base.Cleanup()
	p.online.Store(false)
	return nil
}

// GetState returns the HID state object compatible with GET /hid.
func (p *Plugin) GetState() map[string]any {
	online := p.online.Load()
	absolute := p.mouse.IsAbsolute()
	state := map[string]any{
		"enabled":   true,
		"online":    online,
		"busy":      p.busy.Load(),
		"connected": nil,
		"keyboard": map[string]any{
			"online": online,
			"leds":   p.keyboard.Leds(),
			"outputs": map[string]any{
				"available": []any{},
				"active":    "",
			},
		},
		"mouse": map[string]any{
			"online":   online,
			"absolute": absolute,
			"outputs": map[string]any{
				"available": []any{"usb", "usb_rel"},
				"active":    map[bool]string{true: "usb", false: "usb_rel"}[absolute],
			},
		},
	}
	for key, value := range p.Base.JigglerState() {
		state[key] = value
	}
	return state
}

// Reset asks the HID loop to reset the chip and the local report state.
func (p *Plugin) Reset() error {
	p.resetRequested.Store(true)
	p.TriggerState()
	return nil
}

// SetParams applies keyboard/mouse output and jiggler settings.
func (p *Plugin) SetParams(keyboardOutput, mouseOutput *string, jiggler *bool) error {
	_ = keyboardOutput
	if mouseOutput != nil {
		p.logger.Info("HID : mouse output", "output", *mouseOutput)
		absolute := *mouseOutput == "usb"
		p.mouse.SetAbsolute(absolute)
		p.Base.SetJigglerAbsolute(absolute)
		p.TriggerState()
	}
	if jiggler != nil {
		p.Base.SetJigglerActive(*jiggler)
	}
	return nil
}

// SetConnected is a no-op for CH9329, matching the Python base class.
func (p *Plugin) SetConnected(connected bool) { _ = connected }

// --- raw driver methods ---

func (p *Plugin) SendKeyEventRaw(key int, state bool) {
	p.queueCmd(func() []byte {
		cmd, err := p.keyboard.ProcessKey(key, state)
		if err != nil {
			p.logger.Debug("HID : ignoring key event", "key", key, "err", err)
		}
		return cmd
	})
}

func (p *Plugin) SendMouseButtonEventRaw(button int, state bool) {
	p.queueCmd(func() []byte { return p.mouse.ProcessButton(button, state) })
}

func (p *Plugin) SendMouseMoveEventRaw(toX, toY int) {
	p.queueCmd(func() []byte { return p.mouse.ProcessMove(toX, toY) })
}

func (p *Plugin) SendMouseRelativeEventRaw(deltaX, deltaY int) {
	p.queueCmd(func() []byte { return p.mouse.ProcessRelative(deltaX, deltaY) })
}

func (p *Plugin) SendMouseWheelEventRaw(deltaX, deltaY int) {
	p.queueCmd(func() []byte { return p.mouse.ProcessWheel(deltaX, deltaY) })
}

func (p *Plugin) ClearEventsRaw() {
	p.cmdMu.Lock()
	p.cmds = nil
	p.cmdMu.Unlock()
}

// Build and enqueue each report under the same lock. Concurrent input must
// not enqueue an older keyboard or mouse state after a newer one.
func (p *Plugin) queueCmd(build func() []byte) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()
	if p.stopped {
		return
	}
	if cmd := build(); len(cmd) != 0 {
		p.cmds = append(p.cmds, cmd)
		p.signalCmdReady()
	}
}

func (p *Plugin) nextCmd() []byte {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()
	if len(p.cmds) == 0 {
		return nil // A wake-up may still be pending after ClearEventsRaw.
	}
	cmd := p.cmds[0]
	p.cmds[0] = nil
	if len(p.cmds) == 1 {
		p.cmds = nil
	} else {
		p.cmds = p.cmds[1:]
		p.signalCmdReady()
	}
	return cmd
}

func (p *Plugin) signalCmdReady() {
	select {
	case p.cmdReady <- struct{}{}:
	default:
	}
}

// --- HID loop ---

func (p *Plugin) loop() {
	defer p.wg.Done()
	backoff := time.Second
	for {
		if p.ctx.Err() != nil {
			return
		}
		err := p.runSession()
		if p.ctx.Err() != nil {
			return
		}
		p.online.Store(false)
		p.TriggerState()
		p.ClearEventsRaw()
		p.logger.Warn("HID : loop error", "err", err)
		timer := time.NewTimer(backoff)
		select {
		case <-p.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = 2 * time.Second
	}
}

func (p *Plugin) runSession() error {
	port, err := p.chip.Open()
	if err != nil {
		return err
	}
	defer port.Close()

	conn := NewChipConnection(port)
	if err := p.processCmd(conn, nil); err != nil {
		return err
	}

	ticker := time.NewTicker(readInterval)
	defer ticker.Stop()
	for {
		if p.resetRequested.Swap(false) {
			if err := p.resetChip(conn); err != nil {
				return err
			}
		}
		select {
		case <-p.ctx.Done():
			return nil
		case <-p.cmdReady:
			cmd := p.nextCmd()
			if cmd == nil {
				continue
			}
			if err := p.processCmd(conn, cmd); err != nil {
				return err
			}
		case <-ticker.C:
			if err := p.processCmd(conn, nil); err != nil {
				return err
			}
		}
	}
}

func (p *Plugin) resetChip(conn *ChipConnection) error {
	p.busy.Store(true)
	p.TriggerState()
	defer func() {
		p.busy.Store(false)
		p.TriggerState()
	}()
	if _, err := conn.Xfer([]byte(CmdReset)); err != nil {
		return err
	}
	p.keyboard.Reset()
	p.mouse.Reset()
	return nil
}

func (p *Plugin) processCmd(conn *ChipConnection, cmd []byte) error {
	led, err := conn.Xfer(cmd)
	if err != nil {
		if p.online.Swap(false) {
			p.TriggerState()
		}
		return err
	}
	if !p.online.Swap(true) {
		p.TriggerState()
	}
	if led >= 0 {
		p.keyboard.SetLeds(byte(led))
		p.TriggerState()
	}
	return nil
}
