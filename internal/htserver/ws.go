package htserver

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// wsWriteTimeout bounds a single frame write. A client that stopped reading
	// must not block broadcast for everyone else.
	wsWriteTimeout = 5 * time.Second
	// wsReadLimit matches aiohttp's default max_msg_size (4 MiB).
	wsReadLimit = 4 << 20
)

// WsSession is an active websocket client session.
type WsSession struct {
	conn   *websocket.Conn
	server *Server
	token  string
	kwargs map[string]any

	writeMu sync.Mutex
	closeMu sync.Mutex
	closed  bool

	stopHeartbeat chan struct{}
	// readTimeout is set by startHeartbeat before readLoop starts: a session
	// that does not answer ping within pongWait is considered dead.
	readTimeout time.Duration
}

type wsEvent struct {
	EventType string         `json:"event_type"`
	Event     map[string]any `json:"event"`
}

// Token returns the auth token associated with the session.
func (w *WsSession) Token() string { return w.token }

// SetToken records the auth token for the session.
func (w *WsSession) SetToken(token string) { w.token = token }

// Kwargs returns per-session keyword arguments.
func (w *WsSession) Kwargs() map[string]any { return w.kwargs }

// SetKwarg sets a per-session keyword argument.
func (w *WsSession) SetKwarg(key string, value any) { w.kwargs[key] = value }

// IsAlive reports whether the connection is still open.
func (w *WsSession) IsAlive() bool {
	w.closeMu.Lock()
	defer w.closeMu.Unlock()
	return !w.closed
}

// SendEvent sends a textual event frame: {"event_type":...,"event":...}.
func (w *WsSession) SendEvent(eventType string, event any) error {
	return w.writeJSON(map[string]any{"event_type": eventType, "event": event})
}

// SendBin sends a binary frame: op byte + payload.
func (w *WsSession) SendBin(op byte, data []byte) error {
	buf := make([]byte, 0, len(data)+1)
	buf = append(buf, op)
	buf = append(buf, data...)
	return w.writeMessage(websocket.BinaryMessage, buf)
}

// SendBinRaw sends a binary frame without the leading op byte. It is used by
// the media server's "pure" websocket mode.
func (w *WsSession) SendBinRaw(data []byte) error {
	return w.writeMessage(websocket.BinaryMessage, data)
}

func (w *WsSession) writeJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.writeMessage(websocket.TextMessage, data)
}

// writeMessage serializes a frame with a write deadline. On failure the
// connection is closed: gorilla cannot resume a partially written frame, so
// the session is dead for streaming purposes anyway.
func (w *WsSession) writeMessage(messageType int, data []byte) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	if err := w.conn.WriteMessage(messageType, data); err != nil {
		_ = w.Close()
		return err
	}
	return nil
}

// Close terminates the session.
func (w *WsSession) Close() error {
	w.closeMu.Lock()
	if w.closed {
		w.closeMu.Unlock()
		return nil
	}
	w.closed = true
	stop := w.stopHeartbeat
	w.stopHeartbeat = nil
	w.closeMu.Unlock()

	if stop != nil {
		close(stop)
	}
	return w.conn.Close()
}

// startHeartbeat mirrors aiohttp's heartbeat: a ping is sent every d, and the
// connection is dropped if nothing (including the pong) arrives within 1.5*d.
func (w *WsSession) startHeartbeat(d time.Duration) {
	pongWait := d + d/2
	w.closeMu.Lock()
	if w.closed {
		w.closeMu.Unlock()
		return
	}
	stop := make(chan struct{})
	w.stopHeartbeat = stop
	w.readTimeout = pongWait
	w.closeMu.Unlock()

	w.conn.SetReadLimit(wsReadLimit)
	w.conn.SetPongHandler(func(string) error {
		return w.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	_ = w.conn.SetReadDeadline(time.Now().Add(pongWait))

	go func() {
		ticker := time.NewTicker(d)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				deadline := time.Now().Add(wsWriteTimeout)
				if err := w.conn.WriteControl(websocket.PingMessage, nil, deadline); err != nil {
					_ = w.Close()
					return
				}
			case <-stop:
				return
			}
		}
	}()
}

func (w *WsSession) readLoop() {
	for {
		mt, data, err := w.conn.ReadMessage()
		if err != nil {
			return
		}
		if w.readTimeout > 0 {
			_ = w.conn.SetReadDeadline(time.Now().Add(w.readTimeout))
		}
		switch mt {
		case websocket.TextMessage:
			var ev wsEvent
			if err := json.Unmarshal(data, &ev); err != nil {
				w.server.logger.Warn("can't parse ws event", "err", err)
				continue
			}
			w.server.wsMu.Lock()
			h := w.server.wsText[ev.EventType]
			w.server.wsMu.Unlock()
			if h == nil {
				w.server.logger.Warn("unknown ws event", "event_type", ev.EventType)
				continue
			}
			if err := h(w, ev.Event); err != nil {
				w.server.logger.Warn("ws handler error", "event_type", ev.EventType, "err", err)
			}

		case websocket.BinaryMessage:
			if len(data) < 1 {
				// Python's _ws_loop breaks the session on an empty binary frame.
				return
			}
			op := data[0]
			payload := data[1:]
			w.server.wsMu.Lock()
			h := w.server.wsBin[op]
			w.server.wsMu.Unlock()
			if op == 0 && h == nil { // default ping-pong
				_ = w.SendBin(255, nil)
				continue
			}
			if h == nil {
				w.server.logger.Warn("unknown ws binary op", "op", op)
				continue
			}
			if err := h(w, payload); err != nil {
				w.server.logger.Warn("ws bin handler error", "op", op, "err", err)
			}
		}
	}
}
