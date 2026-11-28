package vnc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/kvmdclient"
	"github.com/pikvm/pikvmgo/internal/mouse"
	"github.com/pikvm/pikvmgo/internal/tools"
	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

// wsSender is the subset of kvmdclient.WsSession used by the VNC client. It
// exists mostly to make the HID path testable with a fake websocket.
type wsSender interface {
	SendKeyEvent(key int, state bool) error
	SendMouseButtonEvent(button int, state bool) error
	SendMouseMoveEvent(x, y int) error
	SendMouseWheelEvent(dx, dy int) error
	Close() error
}

// vncClient is the state of one authenticated RFB client. It bridges the RFB
// main loop, the kvmd websocket and the video streamer.
type vncClient struct {
	app    *App
	logger *slog.Logger
	server *rfb.Server
	kvmd   *kvmdclient.Client

	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	failOnce sync.Once

	encMu     sync.RWMutex
	encodings rfb.ClientEncodings

	setupOnce sync.Once

	wsMu      sync.RWMutex
	ws        wsSender
	wsReady   chan struct{}
	readyOnce sync.Once

	symmapOnce sync.Once
	symmap     *keyboard.Symmap

	modsMu sync.Mutex
	mods   keyboard.SymmapModifiers

	mouseMu      sync.Mutex
	mouseMoveKey [4]int
	mouseButtons map[int]bool

	clipboardMu sync.Mutex
	clipboard   string

	infoMu   sync.Mutex
	infoHost string

	magic *magicHandler

	queue *frameQueue

	stateMu   sync.Mutex
	pending   bool
	cont      bool
	hasKey    atomic.Bool
	resetH264 bool
	lastGOP   int
}

func newVNCClient(ctx context.Context, app *App, logger *slog.Logger, server *rfb.Server) *vncClient {
	clientCtx, cancel := context.WithCancel(ctx)
	c := &vncClient{
		app:          app,
		logger:       logger,
		server:       server,
		kvmd:         app.kvmd,
		ctx:          clientCtx,
		cancel:       cancel,
		wsReady:      make(chan struct{}),
		mouseButtons: make(map[int]bool),
		mouseMoveKey: [4]int{-1, -1, -1, -1},
		queue:        newFrameQueue(),
	}
	c.magic = newMagicHandler(c.sendKeyEvent, c.printClipboard)
	return c
}

// useAuth switches subsequent kvmd HTTP/WS calls to the credentials entered
// during the RFB handshake. Empty credentials mean "reuse the daemon client"
// (VNCAuth authorizes through Unix-socket peer credentials).
func (c *vncClient) useAuth(user, passwd string) {
	if user == "" && passwd == "" {
		c.kvmd = c.app.kvmd
		return
	}
	c.kvmd = c.app.kvmd.WithAuth(user, passwd)
}

func (c *vncClient) encodingsSnapshot() rfb.ClientEncodings {
	c.encMu.RLock()
	defer c.encMu.RUnlock()
	return c.encodings
}

func (c *vncClient) fail(err error) {
	c.failOnce.Do(func() {
		if err != nil && !errors.Is(err, context.Canceled) {
			c.logger.Warn("client connection failed", "err", err)
		}
		c.cancel()
		_ = c.server.Close()
	})
}

// Close stops all client goroutines and releases the kvmd websocket.
func (c *vncClient) Close() {
	c.cancel()
	c.wsMu.Lock()
	if c.ws != nil {
		_ = c.ws.Close()
	}
	c.wsMu.Unlock()
	c.wg.Wait()
	if c.kvmd != nil && c.kvmd != c.app.kvmd {
		c.kvmd.Close()
	}
}

func (c *vncClient) start() {
	c.wg.Add(4)
	go c.kvmdLoop()
	go func() {
		defer c.wg.Done()
		c.applyStreamerParams()
	}()
	go c.streamerLoop()
	go c.senderLoop()
}

func (c *vncClient) setWS(ws wsSender) {
	c.wsMu.Lock()
	c.ws = ws
	c.wsMu.Unlock()
	c.readyOnce.Do(func() { close(c.wsReady) })
}

func (c *vncClient) wsSnapshot() wsSender {
	c.wsMu.RLock()
	defer c.wsMu.RUnlock()
	return c.ws
}

// OnSetEncodings is called by the RFB server after a valid SetEncodings list.
func (c *vncClient) OnSetEncodings(encodings rfb.ClientEncodings) error {
	c.encMu.Lock()
	c.encodings = encodings
	c.encMu.Unlock()
	for _, line := range encodings.Summary() {
		c.logger.Info("client features", "feature", line)
	}

	first := false
	c.setupOnce.Do(func() {
		first = true
		c.start()
	})
	if !first {
		go c.applyStreamerParams()
	}
	c.maybeRename()
	return nil
}

func (c *vncClient) maybeRename() {
	encodings := c.encodingsSnapshot()
	if !encodings.HasRename {
		return
	}
	c.infoMu.Lock()
	host := c.infoHost
	c.infoMu.Unlock()
	name := "PiKVM"
	if host != "" {
		name = host + " | PiKVM"
	}
	if err := c.server.WriteRename(name); err != nil {
		c.logger.Debug("can't send desktop name", "err", err)
	}
}

// OnKeyEvent handles a regular RFB key event carrying an X11 keysym.
func (c *vncClient) OnKeyEvent(keysym uint32, down bool) error {
	c.handleKeyEvent(int(keysym), down)
	return nil
}

// OnQEMUEvent handles the QEMU Extended Key Event message.
func (c *vncClient) OnQEMUEvent(subType uint8, down bool, code uint32) error {
	if subType != 0 {
		return fmt.Errorf("invalid QEMU sub-message type: %d", subType)
	}
	value := int(code)
	if value == 0xB7 {
		// For backwards compatibility 0xB7 is a synonym for PrintScreen.
		value = 0x54
	}
	if value&0x80 != 0 {
		value = (0xE0 << 8) | (value &^ 0x80)
	}
	if key, ok := keyboard.AT1_TO_EVDEV[value]; ok && key != 0 {
		c.switchModifiersEvdev(key, down)
		c.magic.handleKey(key, down)
	}
	return nil
}

// OnPointerEvent handles mouse movement, buttons and wheel scroll bits.
func (c *vncClient) OnPointerEvent(buttons, extButtons uint8, x, y uint16) error {
	if buttons&(0x40|0x20|0x10|0x08) != 0 {
		rate := c.app.config.ScrollRate
		dx := 0
		dy := 0
		if buttons&0x40 != 0 {
			dx = -rate
		} else if buttons&0x20 != 0 {
			dx = rate
		}
		if buttons&0x10 != 0 {
			dy = -rate
		} else if buttons&0x08 != 0 {
			dy = rate
		}
		c.sendMouseWheelEvent(dx, dy)
	}

	width, height := c.server.Size()
	move := [4]int{int(width), int(height), int(x), int(y)}
	c.mouseMu.Lock()
	changedMove := c.mouseMoveKey != move
	if changedMove {
		c.mouseMoveKey = move
	}
	c.mouseMu.Unlock()
	if changedMove && width > 0 && height > 0 {
		c.sendMouseMoveEvent(
			remapMouse(int(x), int(width)),
			remapMouse(int(y), int(height)),
		)
	}

	c.updateMouseButton(mouse.BtnLeft, buttons&0x1 != 0)
	c.updateMouseButton(mouse.BtnRight, buttons&0x4 != 0)
	c.updateMouseButton(mouse.BtnMiddle, buttons&0x2 != 0)
	c.updateMouseButton(mouse.BtnBack, extButtons&0x2 != 0)
	c.updateMouseButton(mouse.BtnForward, extButtons&0x1 != 0)
	return nil
}

// OnClientCutText stores the clipboard for Alt+Alt+P printing.
func (c *vncClient) OnClientCutText(text string) error {
	c.clipboardMu.Lock()
	c.clipboard = text
	c.clipboardMu.Unlock()
	return nil
}

// OnFramebufferUpdateRequest wakes the sender unless continuous updates are
// enabled, in which case frames are sent as they arrive.
func (c *vncClient) OnFramebufferUpdateRequest(incremental bool, x, y, width, height uint16) error {
	_ = incremental
	_ = x
	_ = y
	_ = width
	_ = height
	c.stateMu.Lock()
	if !c.cont {
		c.pending = true
	}
	c.stateMu.Unlock()
	c.queue.notify()
	return nil
}

func (c *vncClient) OnContinuousUpdates(enabled bool) error {
	c.stateMu.Lock()
	c.cont = enabled
	if enabled {
		c.pending = true
	}
	c.stateMu.Unlock()
	c.queue.notify()
	return nil
}

func (c *vncClient) kvmdLoop() {
	defer c.wg.Done()
	defer c.readyOnce.Do(func() { close(c.wsReady) })

	mouseOutput := c.app.config.MouseOutput
	if err := c.kvmd.Hid.SetParams(c.ctx, nil, &mouseOutput); err != nil {
		c.logger.Warn("can't apply HID params", "err", err)
	}

	ws, err := c.kvmd.Ws(true)
	if err != nil {
		c.fail(fmt.Errorf("can't connect to kvmd websocket: %w", err))
		return
	}
	c.setWS(ws)
	c.logger.Info("connected to kvmd websocket")

	for {
		eventType, event, err := ws.ReadEvent()
		if err != nil {
			if c.ctx.Err() == nil {
				c.fail(fmt.Errorf("kvmd websocket closed: %w", err))
			}
			return
		}
		c.handleWSEvent(eventType, event)
	}
}

func (c *vncClient) handleWSEvent(eventType string, event map[string]any) {
	switch eventType {
	case "info":
		node, _ := event["node"].(map[string]any)
		host, _ := node["host"].(string)
		if host == "" {
			return
		}
		c.infoMu.Lock()
		changed := c.infoHost != host
		c.infoHost = host
		c.infoMu.Unlock()
		if changed {
			name := host + " | PiKVM"
			c.app.shared.setName(name)
			c.maybeRename()
		}
	case "hid":
		encodings := c.encodingsSnapshot()
		if !encodings.HasLEDs {
			return
		}
		keyboardState, _ := event["keyboard"].(map[string]any)
		leds, _ := keyboardState["leds"].(map[string]any)
		if leds == nil {
			return
		}
		caps, _ := leds["caps"].(bool)
		scroll, _ := leds["scroll"].(bool)
		num, _ := leds["num"].(bool)
		if err := c.server.WriteLEDs(caps, scroll, num); err != nil {
			c.logger.Debug("can't send LEDs state", "err", err)
		}
	}
}

func (c *vncClient) applyStreamerParams() {
	encodings := c.encodingsSnapshot()
	state, err := c.kvmd.Streamer.GetState(c.ctx)
	if err != nil {
		if c.ctx.Err() == nil {
			c.logger.Warn("can't read streamer state", "err", err)
		}
		return
	}
	var quality *int
	if features, ok := state["features"].(map[string]any); ok {
		if hasQuality, _ := features["quality"].(bool); hasQuality {
			value := encodings.JPEGQuality
			quality = &value
		}
	}
	fps := c.app.config.DesiredFPS
	if err := c.kvmd.Streamer.SetParams(c.ctx, quality, &fps); err != nil {
		if c.ctx.Err() == nil {
			c.logger.Warn("can't apply streamer params", "err", err)
		}
	}
}

func (c *vncClient) pickSource() frameSource {
	encodings := c.encodingsSnapshot()
	sources := c.app.sources
	if len(sources) == 0 {
		return &httpSource{client: c.app.streamer}
	}
	for _, source := range sources {
		preferred := false
		switch source.Format() {
		case ustreamer.FormatH264:
			preferred = encodings.HasH264
		case ustreamer.FormatJPEG:
			preferred = encodings.HasTight
		}
		if preferred {
			c.logger.Info("using preferred streamer", "streamer", source)
			return source
		}
	}
	last := sources[len(sources)-1]
	c.logger.Info("using default streamer", "streamer", last)
	return last
}

func (c *vncClient) streamerLoop() {
	defer c.wg.Done()
	select {
	case <-c.ctx.Done():
		return
	case <-c.wsReady:
	}

	source := c.pickSource()
	defaultSource := source
	if len(c.app.sources) > 0 {
		defaultSource = c.app.sources[len(c.app.sources)-1]
	}

	for {
		if c.ctx.Err() != nil {
			return
		}
		reader, err := source.Open(c.ctx)
		if err != nil {
			var permanent *ustreamer.StreamerPermError
			_, isMemsink := source.(*memsinkSource)
			switch {
			case errors.As(err, &permanent) && source != defaultSource:
				c.logger.Warn("permanent streamer error, switching to default", "streamer", source, "err", err)
				source = defaultSource
			case (errors.Is(err, memsink.ErrNotInitialized) || errors.Is(err, memsink.ErrVersionMismatch)) && source != defaultSource:
				c.logger.Info("preferred streamer is not ready, switching to default", "streamer", source, "err", err)
				source = defaultSource
			case isMemsink && source != defaultSource:
				// Python maps every memsink failure except FileNotFoundError
				// to StreamerPermError and falls back to the default streamer.
				c.logger.Warn("memsink error, switching to default", "streamer", source, "err", err)
				source = defaultSource
			default:
				c.logger.Info("waiting for stream", "streamer", source, "err", err)
			}
			c.postText("Waiting for stream ...")
			if !sleepContext(c.ctx, time.Second) {
				return
			}
			continue
		}

		gop := 0
		streaming := false
		for {
			if c.ctx.Err() != nil {
				_ = reader.Close()
				return
			}
			keyRequired := !c.hasKey.Load() || gop > 3600
			frame, err := reader.ReadFrame(keyRequired)
			if err != nil {
				_ = reader.Close()
				if c.ctx.Err() != nil {
					return
				}
				var permanent *ustreamer.StreamerPermError
				_, isMemsink := source.(*memsinkSource)
				switch {
				case errors.As(err, &permanent) && source != defaultSource:
					c.logger.Warn("permanent streamer error, switching to default", "streamer", source, "err", err)
					source = defaultSource
				case (errors.Is(err, memsink.ErrNotInitialized) || errors.Is(err, memsink.ErrVersionMismatch)) && source != defaultSource:
					c.logger.Info("preferred streamer is not ready, switching to default", "streamer", source, "err", err)
					source = defaultSource
				case isMemsink && source != defaultSource:
					// Python maps every memsink failure except FileNotFoundError
					// to StreamerPermError and falls back to the default streamer.
					c.logger.Warn("memsink error, switching to default", "streamer", source, "err", err)
					source = defaultSource
				default:
					c.logger.Info("waiting for stream", "streamer", source, "err", err)
				}
				c.postText("Waiting for stream ...")
				if !sleepContext(c.ctx, time.Second) {
					return
				}
				break
			}
			if err := ustreamer.CheckFormat(source.Format(), frame.Format); err != nil {
				_ = reader.Close()
				c.logger.Warn("streamer format mismatch", "err", err)
				if source != defaultSource {
					source = defaultSource
				}
				c.postText("Waiting for stream ...")
				if !sleepContext(c.ctx, time.Second) {
					return
				}
				break
			}
			frame.Format = normalizeFormat(frame.Format)

			if frame.Format == ustreamer.FormatH264 {
				if frame.Key || frame.GOP > 0 {
					gop = 0
				} else {
					gop++
				}
			} else {
				gop = 0
			}
			if !streaming {
				c.logger.Info("streaming", "streamer", source)
				streaming = true
			}
			c.queue.push(frame)
		}
	}
}

func normalizeFormat(format int) int {
	if format == ustreamer.FormatMJPEG {
		return ustreamer.FormatJPEG
	}
	return format
}

func (c *vncClient) postText(text string) {
	width, height := c.server.Size()
	encodings := c.encodingsSnapshot()
	quality := encodings.JPEGQuality
	if quality <= 0 {
		quality = 75
	}
	data, err := makeTextJPEG(int(width), int(height), quality, text)
	if err != nil {
		c.logger.Warn("can't render text frame", "err", err)
		return
	}
	c.queue.push(&streamFrame{
		Data:   data,
		Width:  int(width),
		Height: int(height),
		Format: ustreamer.FormatJPEG,
	})
}

func (c *vncClient) senderLoop() {
	defer c.wg.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.queue.signal:
		}
		for {
			if !c.takeSendPermission() {
				break
			}
			frames := c.queue.popAll()
			for len(frames) == 0 {
				// An update request may arrive before the first frame. Keep
				// the permission and wait instead of dropping the request.
				select {
				case <-c.ctx.Done():
					return
				case <-c.queue.signal:
				}
				frames = c.queue.popAll()
			}
			last := coalesceFrames(frames)
			if last == nil {
				break
			}
			if err := c.sendFrame(last); err != nil {
				c.fail(err)
				return
			}
			if !c.continuousUpdates() {
				break
			}
		}
	}
}

func (c *vncClient) takeSendPermission() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.cont {
		return true
	}
	if c.pending {
		c.pending = false
		return true
	}
	return false
}

func (c *vncClient) continuousUpdates() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.cont
}

func (c *vncClient) allowAgain() {
	c.stateMu.Lock()
	c.pending = true
	c.stateMu.Unlock()
	c.queue.notify()
}

func (c *vncClient) sendFrame(frame *streamFrame) error {
	width, height := c.server.Size()
	if width != uint16(frame.Width) || height != uint16(frame.Height) {
		c.app.shared.setSize(uint16(frame.Width), uint16(frame.Height))
		encodings := c.encodingsSnapshot()
		if !encodings.HasResize {
			msg := fmt.Sprintf(
				"Resolution changed: %dx%d -> %dx%d\nPlease reconnect",
				width, height, frame.Width, frame.Height,
			)
			data, err := makeTextJPEG(int(width), int(height), encodings.JPEGQuality, msg)
			if err != nil {
				return err
			}
			return c.server.WriteJPEG(data)
		}
		if err := c.server.WriteResize(uint16(frame.Width), uint16(frame.Height)); err != nil {
			return err
		}
		c.hasKey.Store(false)
		c.resetH264 = true
	}

	switch frame.Format {
	case ustreamer.FormatJPEG:
		c.hasKey.Store(false)
		// Python marks the H264 decoder for reset after every JPEG frame
		// (rfb/__init__.py: _send_fb_jpeg), so a recovered H264 stream starts
		// with reset=1.
		c.resetH264 = true
		return c.server.WriteJPEG(frame.Data)
	case ustreamer.FormatH264:
		encodings := c.encodingsSnapshot()
		if !encodings.HasH264 {
			return fmt.Errorf("the client no longer accepts H264")
		}
		if !frame.Key && (!c.hasKey.Load() || frame.GOP <= 0 || frame.GOP != c.lastGOP+1) {
			c.hasKey.Store(false)
			c.resetH264 = true
			c.allowAgain()
			return nil
		}
		reset := frame.Key && c.resetH264
		c.hasKey.Store(true)
		c.lastGOP = frame.endGOP
		c.resetH264 = false
		return c.server.WriteH264(frame.Data, reset)
	default:
		return fmt.Errorf("unknown frame format: %d", frame.Format)
	}
}

func (c *vncClient) loadSymmap() *keyboard.Symmap {
	c.symmapOnce.Do(func() {
		symmap, err := keyboard.BuildSymmapCached(c.app.config.KeymapPath)
		if err != nil {
			c.logger.Warn("can't load keymap", "path", c.app.config.KeymapPath, "err", err)
			return
		}
		c.symmap = symmap
	})
	return c.symmap
}

func (c *vncClient) switchModifiersX11(code int, state bool) bool {
	var mod keyboard.SymmapModifiers
	switch code {
	case keyboard.X11ShiftLeft, keyboard.X11ShiftRight:
		mod = keyboard.SymmapShift
	case keyboard.X11AltGR:
		mod = keyboard.SymmapAltGR
	case keyboard.X11CtrlLeft, keyboard.X11CtrlRight:
		mod = keyboard.SymmapCtrl
	default:
		return false
	}
	c.modsMu.Lock()
	if state {
		c.mods |= mod
	} else {
		c.mods &^= mod
	}
	c.modsMu.Unlock()
	return true
}

func (c *vncClient) switchModifiersEvdev(key int, state bool) bool {
	var mod keyboard.SymmapModifiers
	switch {
	case key == keyboard.KeyLeftShift || key == keyboard.KeyRightShift:
		mod = keyboard.SymmapShift
	case key == keyboard.KeyRightAlt:
		mod = keyboard.SymmapAltGR
	case key == keyboard.KeyLeftCtrl || key == keyboard.KeyRightCtrl:
		mod = keyboard.SymmapCtrl
	default:
		return false
	}
	c.modsMu.Lock()
	if state {
		c.mods |= mod
	} else {
		c.mods &^= mod
	}
	c.modsMu.Unlock()
	return true
}

func (c *vncClient) currentMods() keyboard.SymmapModifiers {
	c.modsMu.Lock()
	defer c.modsMu.Unlock()
	return c.mods
}

func selectSymmapKey(variants []keyboard.SymmapEntry, mods keyboard.SymmapModifiers) (int, bool) {
	for _, variant := range variants {
		if variant.Mods == mods {
			return variant.Key, false
		}
	}
	return 0, false
}

func hasShiftVariant(variants []keyboard.SymmapEntry) (int, bool) {
	for _, variant := range variants {
		if variant.Mods == keyboard.SymmapShift && variant.Key != 0 {
			return variant.Key, true
		}
	}
	return 0, false
}

func (c *vncClient) handleKeyEvent(keysym int, down bool) {
	isModifier := c.switchModifiersX11(keysym, down)
	symmap := c.loadSymmap()
	if symmap == nil {
		return
	}
	variants := symmap.Lookup(keysym)
	if len(variants) == 0 {
		return
	}

	key := 0
	fakeShift := false
	if isModifier {
		key = variants[0].Key
	} else {
		mods := c.currentMods()
		key, _ = selectSymmapKey(variants, mods)
		if key == 0 && mods != 0 {
			key, _ = selectSymmapKey(variants, 0)
		}
		if key == 0 && mods == 0 {
			if shifted, ok := hasShiftVariant(variants); ok {
				key = shifted
				fakeShift = true
			}
		}
		if key == 0 {
			key = variants[0].Key
		}
	}

	if key == 0 {
		return
	}
	// Synthetic Shift must bypass the magic handler: it is not a client key
	// event and must not consume Alt+Alt taps before the real P arrives.
	if fakeShift {
		c.sendKeyEvent(keyboard.KeyLeftShift, true)
	}
	c.magic.handleKey(key, down)
	if fakeShift {
		c.sendKeyEvent(keyboard.KeyLeftShift, false)
	}
}

func remapMouse(value, size int) int {
	if size <= 1 {
		return 0
	}
	return tools.Remap(value, 0, size-1, mouse.RangeMin, mouse.RangeMax)
}

func (c *vncClient) printClipboard() {
	c.clipboardMu.Lock()
	text := c.clipboard
	c.clipboardMu.Unlock()
	if text == "" {
		return
	}
	c.logger.Info("printing clipboard", "chars", len([]rune(text)))
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	keymaps, err := c.kvmd.Hid.GetKeymaps(ctx)
	if err != nil {
		c.logger.Warn("can't read keymaps", "err", err)
		return
	}
	name := filepath.Base(c.app.config.KeymapPath)
	found := false
	for _, available := range keymaps.Available {
		if available == name {
			found = true
			break
		}
	}
	if !found {
		name = keymaps.Default
	}
	if err := c.kvmd.Hid.Print(ctx, text, 0, name); err != nil {
		c.logger.Warn("can't print clipboard", "err", err)
	}
}
