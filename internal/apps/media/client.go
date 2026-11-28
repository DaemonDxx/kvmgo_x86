package media

import (
	"sync"

	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

const clientQueueSize = 32

// Sender is the subset of *htserver.WsSession used by the frame sender.
type Sender interface {
	SendBin(op byte, data []byte) error
	SendBinRaw(data []byte) error
	Close() error
}

// Client is one websocket stream attached to a Source.
type Client struct {
	ws   Sender
	src  *Source
	pure bool

	queue         chan *memsink.Frame
	waitingForKey bool // only accessed by the source goroutine
	done          chan struct{}
	closeOnce     sync.Once
}

func newClient(ws Sender, src *Source, pure bool) *Client {
	return &Client{
		ws:    ws,
		src:   src,
		pure:  pure,
		queue: make(chan *memsink.Frame, clientQueueSize),
		done:  make(chan struct{}),
	}
}

// enqueue puts a frame into the client queue without blocking. Overflow
// clears the queue and returns false so the source can request a keyframe.
func (c *Client) enqueue(frame *memsink.Frame) bool {
	if c.waitingForKey && !frame.Key {
		return true
	}
	select {
	case c.queue <- frame:
		c.waitingForKey = false
		return true
	default:
	}
	for {
		select {
		case <-c.queue:
		default:
			if c.src.isDiff() {
				if frame.Key {
					c.queue <- frame
					c.waitingForKey = false
					return true
				}
				c.waitingForKey = true
			}
			return false
		}
	}
}

func (c *Client) close() {
	c.closeOnce.Do(func() { close(c.done) })
}

// run is the per-client sender goroutine.
func (c *Client) run() {
	needKey := c.src.isDiff()
	hasKey := false
	if needKey {
		c.src.setKeyRequired(true)
	}

	for {
		select {
		case <-c.done:
			return
		case frame := <-c.queue:
			hasKey = !needKey || hasKey || frame.Key
			if !hasKey {
				continue
			}

			var err error
			if c.pure {
				err = c.ws.SendBinRaw(frame.Data)
			} else {
				payload := make([]byte, len(frame.Data)+1)
				if frame.Key {
					payload[0] = 1
				}
				copy(payload[1:], frame.Data)
				err = c.ws.SendBin(1, payload)
			}
			if err != nil {
				c.src.removeClient(c)
				c.close()
				return
			}
		}
	}
}
