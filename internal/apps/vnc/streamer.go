package vnc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

var errInvalidFrameSize = errors.New("invalid frame size")

// streamFrame is one frame from a video source.
type streamFrame struct {
	Data   []byte
	Width  int
	Height int
	Format int
	Key    bool
	GOP    int
	endGOP int // position of the last frame if several frames were coalesced
}

type frameReader interface {
	ReadFrame(keyRequired bool) (*streamFrame, error)
	Close() error
}

type frameSource interface {
	Open(ctx context.Context) (frameReader, error)
	Format() int
	String() string
}

// memsinkSource reads frames from a ustreamer shared-memory sink.
type memsinkSource struct {
	opts   memsink.Options
	format int
}

func (s *memsinkSource) Format() int { return s.format }

func (s *memsinkSource) String() string {
	return fmt.Sprintf("memsink(%s, %s)", s.opts.Obj, ustreamer.FormatName(s.format))
}

func (s *memsinkSource) Open(ctx context.Context) (frameReader, error) {
	sink, err := memsink.Open(s.opts)
	if err != nil {
		return nil, err
	}
	return &memsinkReader{ctx: ctx, sink: sink, format: s.format}, nil
}

type memsinkReader struct {
	ctx    context.Context
	sink   *memsink.Sink
	format int
}

func (r *memsinkReader) ReadFrame(keyRequired bool) (*streamFrame, error) {
	started := time.Now()
	for {
		if err := r.ctx.Err(); err != nil {
			return nil, err
		}
		frame, err := r.sink.WaitFrame(keyRequired)
		if err != nil {
			if errors.Is(err, memsink.ErrNoData) && (r.format != ustreamer.FormatH264 || time.Since(started) < 3*time.Second) {
				continue
			}
			return nil, err
		}
		if len(frame.Data) == 0 {
			continue
		}
		return &streamFrame{
			Data:   frame.Data,
			Width:  frame.Width,
			Height: frame.Height,
			Format: frame.Format,
			Key:    frame.Key,
			GOP:    frame.GOP,
			endGOP: frame.GOP,
		}, nil
	}
}

func (r *memsinkReader) Close() error { return r.sink.Close() }

// httpSource reads JPEG frames from the ustreamer /stream endpoint.
type httpSource struct {
	client *ustreamer.Client
}

func (s *httpSource) Format() int { return ustreamer.FormatJPEG }

func (s *httpSource) String() string { return fmt.Sprintf("ustreamer(%s)", s.client) }

func (s *httpSource) Open(ctx context.Context) (frameReader, error) {
	stream, err := s.client.Reading(ctx)
	if err != nil {
		return nil, err
	}
	return &httpReader{stream: stream}, nil
}

type httpReader struct {
	stream *ustreamer.Stream
}

func (r *httpReader) ReadFrame(keyRequired bool) (*streamFrame, error) {
	frame, err := r.stream.ReadFrame(keyRequired)
	if err != nil {
		return nil, err
	}
	return &streamFrame{
		Data:   frame.Data,
		Width:  frame.Width,
		Height: frame.Height,
		Format: frame.Format,
	}, nil
}

func (r *httpReader) Close() error { return r.stream.Close() }

// frameQueue is a bounded queue that drops the oldest frame when full. Frames
// are never silently merged here: coalescing is a sender concern.
type frameQueue struct {
	mu     sync.Mutex
	frames []*streamFrame
	signal chan struct{}
}

const maxQueuedFrames = 10

func newFrameQueue() *frameQueue {
	return &frameQueue{signal: make(chan struct{}, 1)}
}

func (q *frameQueue) push(frame *streamFrame) {
	q.mu.Lock()
	if len(q.frames) >= maxQueuedFrames {
		q.frames = q.frames[1:]
	}
	q.frames = append(q.frames, frame)
	q.mu.Unlock()
	q.notify()
}

func (q *frameQueue) popAll() []*streamFrame {
	q.mu.Lock()
	frames := q.frames
	q.frames = nil
	q.mu.Unlock()
	return frames
}

func (q *frameQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.frames)
}

func (q *frameQueue) notify() {
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

// coalesceFrames merges consecutive H264 deltas while keeping the frame that
// the client must decode from. JPEG frames replace each other, so only the
// last one matters.
func coalesceFrames(frames []*streamFrame) *streamFrame {
	var last *streamFrame
	for _, frame := range frames {
		if last == nil {
			last = frame
			continue
		}
		if frame.Format == ustreamer.FormatH264 &&
			last.Format == ustreamer.FormatH264 &&
			!frame.Key &&
			(frame.GOP <= 0 || frame.GOP == last.endGOP+1) &&
			frame.Width == last.Width &&
			frame.Height == last.Height &&
			len(last.Data)+len(frame.Data) <= 4194304 {
			last.Data = append(last.Data, frame.Data...)
			last.endGOP = frame.endGOP
			continue
		}
		last = frame
	}
	return last
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
