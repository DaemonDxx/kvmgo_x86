package vnc

// sendKeyEvent forwards one evdev key event to kvmd over the websocket.
func (c *vncClient) sendKeyEvent(key int, state bool) {
	ws := c.wsSnapshot()
	if ws == nil {
		return
	}
	if err := ws.SendKeyEvent(key, state); err != nil && c.ctx.Err() == nil {
		c.logger.Debug("can't send key event", "key", key, "state", state, "err", err)
	}
}

func (c *vncClient) sendMouseButtonEvent(button int, state bool) {
	ws := c.wsSnapshot()
	if ws == nil {
		return
	}
	if err := ws.SendMouseButtonEvent(button, state); err != nil && c.ctx.Err() == nil {
		c.logger.Debug("can't send mouse button", "button", button, "state", state, "err", err)
	}
}

func (c *vncClient) sendMouseMoveEvent(x, y int) {
	ws := c.wsSnapshot()
	if ws == nil {
		return
	}
	if err := ws.SendMouseMoveEvent(x, y); err != nil && c.ctx.Err() == nil {
		c.logger.Debug("can't send mouse move", "x", x, "y", y, "err", err)
	}
}

func (c *vncClient) sendMouseWheelEvent(dx, dy int) {
	ws := c.wsSnapshot()
	if ws == nil {
		return
	}
	if err := ws.SendMouseWheelEvent(dx, dy); err != nil && c.ctx.Err() == nil {
		c.logger.Debug("can't send mouse wheel", "dx", dx, "dy", dy, "err", err)
	}
}

// updateMouseButton suppresses repeated identical button states.
func (c *vncClient) updateMouseButton(button int, state bool) {
	c.mouseMu.Lock()
	previous, seen := c.mouseButtons[button]
	if seen && previous == state {
		c.mouseMu.Unlock()
		return
	}
	c.mouseButtons[button] = state
	c.mouseMu.Unlock()
	c.sendMouseButtonEvent(button, state)
}
