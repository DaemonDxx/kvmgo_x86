package htclient

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// WsOptions configures a Unix-socket websocket client.
type WsOptions struct {
	UnixPath         string
	Path             string
	Header           http.Header
	HandshakeTimeout time.Duration
}

// WsClient is a small JSON websocket client speaking the kvmd event protocol.
type WsClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

type wsEvent struct {
	EventType string         `json:"event_type"`
	Event     map[string]any `json:"event"`
}

// DialWs connects to a kvmd websocket endpoint over a Unix socket.
func DialWs(opts WsOptions) (*WsClient, error) {
	if opts.Path == "" {
		opts.Path = "/ws"
	}
	if opts.HandshakeTimeout == 0 {
		opts.HandshakeTimeout = 5 * time.Second
	}
	dialer := websocket.Dialer{
		NetDial: func(_, _ string) (net.Conn, error) {
			return net.Dial("unix", opts.UnixPath)
		},
		HandshakeTimeout: opts.HandshakeTimeout,
	}
	conn, _, err := dialer.Dial("ws://localhost"+opts.Path, opts.Header)
	if err != nil {
		return nil, err
	}
	return &WsClient{conn: conn}, nil
}

// SetReadDeadline sets the deadline for future read operations.
func (w *WsClient) SetReadDeadline(deadline time.Time) error {
	return w.conn.SetReadDeadline(deadline)
}

// ReadEvent reads the next textual event frame.
func (w *WsClient) ReadEvent() (string, map[string]any, error) {
	messageType, data, err := w.conn.ReadMessage()
	if err != nil {
		return "", nil, err
	}
	if messageType != websocket.TextMessage {
		return "", nil, fmt.Errorf("unexpected ws message type: %d", messageType)
	}
	var event wsEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return "", nil, err
	}
	if event.Event == nil {
		event.Event = map[string]any{}
	}
	return event.EventType, event.Event, nil
}

// ReadBin reads the next binary frame and returns its op byte plus payload.
func (w *WsClient) ReadBin() (byte, []byte, error) {
	messageType, data, err := w.conn.ReadMessage()
	if err != nil {
		return 0, nil, err
	}
	if messageType != websocket.BinaryMessage {
		return 0, nil, fmt.Errorf("unexpected ws message type: %d", messageType)
	}
	if len(data) < 1 {
		return 0, nil, fmt.Errorf("empty binary frame")
	}
	return data[0], data[1:], nil
}

// SendEvent sends a textual websocket event.
func (w *WsClient) SendEvent(eventType string, event any) error {
	data, err := json.Marshal(map[string]any{"event_type": eventType, "event": event})
	if err != nil {
		return err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return w.conn.WriteMessage(websocket.TextMessage, data)
}

// SendBin sends a binary frame: op byte followed by payload.
func (w *WsClient) SendBin(op byte, data []byte) error {
	frame := make([]byte, 0, len(data)+1)
	frame = append(frame, op)
	frame = append(frame, data...)
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return w.conn.WriteMessage(websocket.BinaryMessage, frame)
}

// Close terminates the websocket connection.
func (w *WsClient) Close() error {
	return w.conn.Close()
}
