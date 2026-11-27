package kvmd

import (
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/htserver"
	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/mouse"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
	"github.com/pikvm/pikvmgo/internal/validators"
)

type hidAPI struct {
	hid        hid.BaseHid
	keymapPath string
	logger     *slog.Logger
}

func (a *App) registerHIDAPI() {
	api := &hidAPI{hid: a.hid, keymapPath: a.keymapPath, logger: a.logger}
	srv := a.srv
	const authRequired = true
	const allowUSC = true

	srv.AddHTTP("GET", "/hid", authRequired, allowUSC, func(*gin.Context) (any, error) {
		return api.hid.GetState(), nil
	})
	srv.AddHTTP("POST", "/hid/set_params", authRequired, allowUSC, api.setParams)
	srv.AddHTTP("POST", "/hid/set_connected", authRequired, allowUSC, api.setConnected)
	srv.AddHTTP("POST", "/hid/reset", authRequired, allowUSC, func(*gin.Context) (any, error) {
		return map[string]any{}, api.hid.Reset()
	})
	srv.AddHTTP("GET", "/hid/inactivity", authRequired, allowUSC, func(*gin.Context) (any, error) {
		return map[string]any{"inactivity": api.hid.GetInactivitySeconds()}, nil
	})
	srv.AddHTTP("GET", "/hid/keymaps", authRequired, allowUSC, func(*gin.Context) (any, error) {
		return api.keymapsState(), nil
	})
	srv.AddHTTP("POST", "/hid/print", authRequired, allowUSC, api.printText)

	srv.AddHTTP("POST", "/hid/events/send_shortcut", authRequired, allowUSC, api.sendShortcut)
	srv.AddHTTP("POST", "/hid/events/send_key", authRequired, allowUSC, api.sendKey)
	srv.AddHTTP("POST", "/hid/events/send_mouse_button", authRequired, allowUSC, api.sendMouseButton)
	srv.AddHTTP("POST", "/hid/events/send_mouse_move", authRequired, allowUSC, api.sendMouseMove)
	srv.AddHTTP("POST", "/hid/events/send_mouse_relative", authRequired, allowUSC, api.sendMouseRelative)
	srv.AddHTTP("POST", "/hid/events/send_mouse_wheel", authRequired, allowUSC, api.sendMouseWheel)

	srv.AddWSBin(1, api.wsBinKey)
	srv.AddWSBin(2, api.wsBinMouseButton)
	srv.AddWSBin(3, api.wsBinMouseMove)
	srv.AddWSBin(4, api.wsBinMouseRelative)
	srv.AddWSBin(5, api.wsBinMouseWheel)

	srv.AddWSText("key", api.wsKey)
	srv.AddWSText("mouse_button", api.wsMouseButton)
	srv.AddWSText("mouse_move", api.wsMouseMove)
	srv.AddWSText("mouse_relative", api.wsMouseRelative)
	srv.AddWSText("mouse_wheel", api.wsMouseWheel)
}

// --- HTTP handlers ---

func (api *hidAPI) setParams(c *gin.Context) (any, error) {
	var keyboardOutput *string
	var mouseOutput *string
	var jiggler *bool

	if value, ok := c.GetQuery("keyboard_output"); ok {
		parsed, err := validators.HIDKeyboardOutput(value)
		if err != nil {
			return nil, err
		}
		s := parsed.(string)
		keyboardOutput = &s
	}
	if value, ok := c.GetQuery("mouse_output"); ok {
		parsed, err := validators.HIDMouseOutput(value)
		if err != nil {
			return nil, err
		}
		s := parsed.(string)
		mouseOutput = &s
	}
	if value, ok := c.GetQuery("jiggler"); ok {
		parsed, err := validators.Bool(value)
		if err != nil {
			return nil, err
		}
		b := parsed.(bool)
		jiggler = &b
	}
	if err := api.hid.SetParams(keyboardOutput, mouseOutput, jiggler); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

func (api *hidAPI) setConnected(c *gin.Context) (any, error) {
	parsed, err := validators.Bool(c.Query("connected"))
	if err != nil {
		return nil, err
	}
	api.hid.SetConnected(parsed.(bool))
	return map[string]any{}, nil
}

func (a *App) keymapsState() map[string]any {
	return (&hidAPI{keymapPath: a.keymapPath, logger: a.logger}).keymapsState()
}

func (api *hidAPI) keymapsState() map[string]any {
	keymaps := map[string]any{
		"default":   filepath.Base(api.keymapPath),
		"available": []string{},
	}
	dir := filepath.Dir(api.keymapPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if api.logger != nil {
			api.logger.Error("can't load keymaps list", "dir", dir, "err", err)
		}
		return map[string]any{"keymaps": keymaps}
	}
	available := make([]string, 0, len(entries))
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		// os.Stat follows symlinks, like Python's os.stat + S_ISREG.
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			continue
		}
		_ = file.Close()
		available = append(available, entry.Name())
	}
	sort.Strings(available)
	keymaps["available"] = available
	return map[string]any{"keymaps": keymaps}
}

func (api *hidAPI) printText(c *gin.Context) (any, error) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, err
	}
	text := string(body)

	limit := 1024
	if value, ok := c.GetQuery("limit"); ok {
		parsed, err := validators.IntF0(value)
		if err != nil {
			return nil, err
		}
		limit = parsed.(int)
	}
	if limit > 0 {
		if runes := []rune(text); len(runes) > limit {
			text = string(runes[:limit])
		}
	}

	keymapName, hasKeymap := c.GetQuery("keymap")
	if !hasKeymap {
		keymapName = filepath.Base(api.keymapPath)
	}
	parsed, err := validators.PrintableFilename(keymapName)
	if err != nil {
		return nil, err
	}
	keymapName = parsed.(string)
	path := filepath.Join(filepath.Dir(api.keymapPath), keymapName)
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, validators.RaiseError(keymapName, "keymap")
	}
	symmap, err := keyboard.BuildSymmapCached(path)
	if err != nil {
		return nil, validators.RaiseError(keymapName, "keymap")
	}

	delay := 0.0
	if value, ok := c.GetQuery("slow"); ok {
		parsed, err := validators.Bool(value)
		if err != nil {
			return nil, err
		}
		if parsed.(bool) {
			delay = 0.02
		}
	}
	if value, ok := c.GetQuery("delay"); ok {
		parsed, err := validators.NumberFloat(floatPtr(0), floatPtr(5))(value)
		if err != nil {
			return nil, err
		}
		delay = parsed.(float64)
	}

	rawEvents := keyboard.TextToKeyEvents(text, symmap)
	events := make([]hid.KeyEvent, len(rawEvents))
	for i, event := range rawEvents {
		events[i] = hid.KeyEvent{Key: event.Key, State: event.State}
	}
	api.hid.SendKeyEvents(events, true, time.Duration(delay*float64(time.Second)))
	return map[string]any{}, nil
}

func (api *hidAPI) sendShortcut(c *gin.Context) (any, error) {
	parsed, err := validators.StringListWith(validators.HIDKey)(c.Query("keys"))
	if err != nil {
		return nil, err
	}
	items := parsed.([]any)
	if len(items) == 0 {
		return map[string]any{}, nil
	}
	keys := make([]int, 0, len(items))
	for _, item := range items {
		code, ok := keyboard.WEB_TO_EVDEV[item.(string)]
		if !ok {
			return nil, fmt.Errorf("unknown key %q", item)
		}
		keys = append(keys, code)
	}
	events := make([]hid.KeyEvent, 0, len(keys)*2)
	for _, key := range keys {
		events = append(events, hid.KeyEvent{Key: key, State: true})
	}
	for i := len(keys) - 1; i >= 0; i-- {
		events = append(events, hid.KeyEvent{Key: keys[i], State: false})
	}
	api.hid.SendKeyEvents(events, true, 50*time.Millisecond)
	return map[string]any{}, nil
}

func (api *hidAPI) sendKey(c *gin.Context) (any, error) {
	parsed, err := validators.HIDKey(c.Query("key"))
	if err != nil {
		return nil, err
	}
	key := keyboard.WEB_TO_EVDEV[parsed.(string)]
	if value, ok := c.GetQuery("state"); ok {
		state, err := parseBool(value)
		if err != nil {
			return nil, err
		}
		finish := false
		if value, ok := c.GetQuery("finish"); ok {
			finish, err = parseBool(value)
			if err != nil {
				return nil, err
			}
		}
		api.hid.SendKeyEvent(key, state, finish)
	} else {
		api.hid.SendKeyEvent(key, true, false)
		api.hid.SendKeyEvent(key, false, false)
	}
	return map[string]any{}, nil
}

func (api *hidAPI) sendMouseButton(c *gin.Context) (any, error) {
	parsed, err := validators.HIDMouseButton(c.Query("button"))
	if err != nil {
		return nil, err
	}
	button := mouse.MouseToEvdev[parsed.(string)]
	if value, ok := c.GetQuery("state"); ok {
		state, err := parseBool(value)
		if err != nil {
			return nil, err
		}
		api.hid.SendMouseButtonEvent(button, state)
	} else {
		api.hid.SendMouseButtonEvent(button, true)
		api.hid.SendMouseButtonEvent(button, false)
	}
	return map[string]any{}, nil
}

func (api *hidAPI) sendMouseMove(c *gin.Context) (any, error) {
	toX, err := parseMouseMove(c.Query("to_x"))
	if err != nil {
		return nil, err
	}
	toY, err := parseMouseMove(c.Query("to_y"))
	if err != nil {
		return nil, err
	}
	api.hid.SendMouseMoveEvent(toX, toY)
	return map[string]any{}, nil
}

func (api *hidAPI) sendMouseRelative(c *gin.Context) (any, error) {
	deltaX, deltaY, err := parseMouseDeltaQuery(c)
	if err != nil {
		return nil, err
	}
	api.hid.SendMouseRelativeEvent(deltaX, deltaY)
	return map[string]any{}, nil
}

func (api *hidAPI) sendMouseWheel(c *gin.Context) (any, error) {
	deltaX, deltaY, err := parseMouseDeltaQuery(c)
	if err != nil {
		return nil, err
	}
	api.hid.SendMouseWheelEvent(deltaX, deltaY)
	return map[string]any{}, nil
}

func parseMouseDeltaQuery(c *gin.Context) (int, int, error) {
	parsedX, err := validators.HIDMouseDelta(c.Query("delta_x"))
	if err != nil {
		return 0, 0, err
	}
	parsedY, err := validators.HIDMouseDelta(c.Query("delta_y"))
	if err != nil {
		return 0, 0, err
	}
	return parsedX.(int), parsedY.(int), nil
}

func parseMouseMove(value string) (int, error) {
	parsed, err := validators.HIDMouseMove(value)
	if err != nil {
		return 0, err
	}
	return parsed.(int), nil
}

func parseBool(value string) (bool, error) {
	parsed, err := validators.Bool(value)
	if err != nil {
		return false, err
	}
	return parsed.(bool), nil
}

func floatPtr(value float64) *float64 { return &value }

// --- WebSocket binary handlers ---

func (api *hidAPI) wsBinKey(_ *htserver.WsSession, data []byte) error {
	if len(data) < 1 {
		return nil
	}
	mask := data[0]
	state := mask&0b01 != 0
	finish := mask&0b10 != 0
	var key int
	if mask&0b10000000 != 0 {
		if len(data) < 3 {
			return nil
		}
		key = int(binary.BigEndian.Uint16(data[1:3]))
	} else {
		code, ok := keyboard.WEB_TO_EVDEV[decodeKeyName(data[1:])]
		if !ok {
			return nil
		}
		key = code
	}
	if _, ok := keyboard.KEYMAP[key]; !ok {
		return nil
	}
	api.hid.SendKeyEvent(key, state, finish)
	return nil
}

func (api *hidAPI) wsBinMouseButton(_ *htserver.WsSession, data []byte) error {
	if len(data) < 1 {
		return nil
	}
	mask := data[0]
	state := mask&0b01 != 0
	var button int
	if mask&0b10000000 != 0 {
		if len(data) < 3 {
			return nil
		}
		button = int(binary.BigEndian.Uint16(data[1:3]))
	} else {
		code, ok := mouse.MouseToEvdev[decodeKeyName(data[1:])]
		if !ok {
			return nil
		}
		button = code
	}
	api.hid.SendMouseButtonEvent(button, state)
	return nil
}

func (api *hidAPI) wsBinMouseMove(_ *htserver.WsSession, data []byte) error {
	if len(data) < 4 {
		return nil
	}
	toX := int(int16(binary.BigEndian.Uint16(data[0:2])))
	toY := int(int16(binary.BigEndian.Uint16(data[2:4])))
	api.hid.SendMouseMoveEvent(mouse.Normalize(toX), mouse.Normalize(toY))
	return nil
}

func (api *hidAPI) wsBinMouseRelative(_ *htserver.WsSession, data []byte) error {
	deltas, squash, ok := parseBinaryDeltas(data)
	if !ok {
		return nil
	}
	api.hid.SendMouseRelativeEvents(deltas, squash)
	return nil
}

func (api *hidAPI) wsBinMouseWheel(_ *htserver.WsSession, data []byte) error {
	deltas, squash, ok := parseBinaryDeltas(data)
	if !ok {
		return nil
	}
	api.hid.SendMouseWheelEvents(deltas, squash)
	return nil
}

func parseBinaryDeltas(data []byte) ([][2]int, bool, bool) {
	if len(data) < 1 || (len(data)-1)%2 != 0 {
		return nil, false, false
	}
	squash := data[0]&0b01 != 0
	deltas := make([][2]int, 0, (len(data)-1)/2)
	for i := 1; i+1 < len(data); i += 2 {
		deltaX := int(int8(data[i]))
		deltaY := int(int8(data[i+1]))
		deltas = append(deltas, [2]int{
			mouse.NormalizeDelta(deltaX),
			mouse.NormalizeDelta(deltaY),
		})
	}
	return deltas, squash, true
}

// --- WebSocket text handlers ---

func (api *hidAPI) wsKey(_ *htserver.WsSession, event map[string]any) error {
	name, ok := event["key"].(string)
	if !ok {
		return nil
	}
	key, ok := keyboard.WEB_TO_EVDEV[name]
	if !ok {
		return nil
	}
	state, ok := valueBool(event["state"])
	if !ok {
		return nil
	}
	finish := false
	if raw, exists := event["finish"]; exists {
		finish, ok = valueBool(raw)
		if !ok {
			return nil
		}
	}
	api.hid.SendKeyEvent(key, state, finish)
	return nil
}

func (api *hidAPI) wsMouseButton(_ *htserver.WsSession, event map[string]any) error {
	name, ok := event["button"].(string)
	if !ok {
		return nil
	}
	button, ok := mouse.MouseToEvdev[name]
	if !ok {
		return nil
	}
	state, ok := valueBool(event["state"])
	if !ok {
		return nil
	}
	api.hid.SendMouseButtonEvent(button, state)
	return nil
}

func (api *hidAPI) wsMouseMove(_ *htserver.WsSession, event map[string]any) error {
	to, ok := event["to"].(map[string]any)
	if !ok {
		return nil
	}
	toX, ok := valueInt(to["x"])
	if !ok {
		return nil
	}
	toY, ok := valueInt(to["y"])
	if !ok {
		return nil
	}
	api.hid.SendMouseMoveEvent(mouse.Normalize(toX), mouse.Normalize(toY))
	return nil
}

func (api *hidAPI) wsMouseRelative(_ *htserver.WsSession, event map[string]any) error {
	deltas, squash, ok := parseTextDeltas(event)
	if !ok {
		return nil
	}
	api.hid.SendMouseRelativeEvents(deltas, squash)
	return nil
}

func (api *hidAPI) wsMouseWheel(_ *htserver.WsSession, event map[string]any) error {
	deltas, squash, ok := parseTextDeltas(event)
	if !ok {
		return nil
	}
	api.hid.SendMouseWheelEvents(deltas, squash)
	return nil
}

func parseTextDeltas(event map[string]any) ([][2]int, bool, bool) {
	raw, exists := event["delta"]
	if !exists {
		return nil, false, false
	}
	var items []any
	if list, ok := raw.([]any); ok {
		items = list
	} else {
		items = []any{raw}
	}
	deltas := make([][2]int, 0, len(items))
	for _, item := range items {
		delta, ok := item.(map[string]any)
		if !ok {
			return nil, false, false
		}
		deltaX, ok := valueInt(delta["x"])
		if !ok {
			return nil, false, false
		}
		deltaY, ok := valueInt(delta["y"])
		if !ok {
			return nil, false, false
		}
		deltas = append(deltas, [2]int{
			mouse.NormalizeDelta(deltaX),
			mouse.NormalizeDelta(deltaY),
		})
	}
	squash := false
	if raw, exists := event["squash"]; exists {
		var ok bool
		squash, ok = valueBool(raw)
		if !ok {
			return nil, false, false
		}
	}
	return deltas, squash, true
}

func valueInt(value any) (int, bool) {
	switch v := value.(type) {
	case float64:
		return int(v), true
	case float32:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	}
	return 0, false
}

func valueBool(value any) (bool, bool) {
	switch v := value.(type) {
	case bool:
		return v, true
	case float64:
		return v != 0, true
	case int:
		return v != 0, true
	case string:
		parsed, err := validators.Bool(v)
		if err != nil {
			return false, false
		}
		return parsed.(bool), true
	}
	return false, false
}

func decodeKeyName(data []byte) string {
	return strings.TrimRight(string(data), "\x00")
}
