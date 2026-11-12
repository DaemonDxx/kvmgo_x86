package media

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

// Reader is the frame source used by a Source. *memsink.Sink implements it;
// tests inject fake readers.
type Reader interface {
	WaitFrame(keyRequired bool) (*memsink.Frame, error)
	Close() error
}

type openFunc func() (Reader, error)

// Source owns one video format, its reader goroutine and the attached clients.
type Source struct {
	name   string
	format int
	meta   map[string]any
	open   openFunc
	logger *slog.Logger

	idleDelay  time.Duration
	retryDelay time.Duration

	mu          sync.Mutex
	clients     map[*Client]struct{}
	keyRequired bool
}

func newSource(name string, format int, meta map[string]any, open openFunc, logger *slog.Logger) *Source {
	if logger == nil {
		logger = slog.Default()
	}
	if meta == nil {
		meta = map[string]any{}
	}
	return &Source{
		name:       name,
		format:     format,
		meta:       meta,
		open:       open,
		logger:     logger,
		idleDelay:  time.Second,
		retryDelay: time.Second,
		clients:    map[*Client]struct{}{},
	}
}

func (s *Source) isDiff() bool { return s.format == ustreamer.FormatH264 }

func (s *Source) addClient(c *Client) {
	s.mu.Lock()
	s.clients[c] = struct{}{}
	s.mu.Unlock()
}

func (s *Source) removeClient(c *Client) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
}

func (s *Source) hasClients() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients) > 0
}

func (s *Source) clientsSnapshot() []*Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Client, 0, len(s.clients))
	for c := range s.clients {
		out = append(out, c)
	}
	return out
}

func (s *Source) setKeyRequired(value bool) {
	s.mu.Lock()
	s.keyRequired = value
	s.mu.Unlock()
}

func (s *Source) wantsKey() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keyRequired
}

func (s *Source) requestKeyframe() {
	if s.isDiff() {
		s.setKeyRequired(true)
	}
}

// run is the single reader goroutine of the source. It never opens the sink
// while there are no clients.
func (s *Source) run(ctx context.Context) {
	for ctx.Err() == nil {
		if !s.hasClients() {
			if !sleepContext(ctx, s.idleDelay) {
				return
			}
			continue
		}

		reader, err := s.open()
		if err != nil {
			s.logger.Error("can't open memsink",
				"source", s.name, "error_type", memsinkErrorType(err), "err", err)
			if !sleepContext(ctx, s.retryDelay) {
				return
			}
			continue
		}

		s.logger.Info("streaming", "source", s.name)
		err = s.readLoop(ctx, reader)
		if closeErr := reader.Close(); closeErr != nil {
			s.logger.Warn("can't close memsink", "source", s.name, "err", closeErr)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, memsink.ErrNoData) {
			s.logger.Error("memsink read failed",
				"source", s.name, "error_type", memsinkErrorType(err), "err", err)
		}
		if !sleepContext(ctx, s.retryDelay) {
			return
		}
	}
}

func (s *Source) readLoop(ctx context.Context, reader Reader) error {
	for ctx.Err() == nil && s.hasClients() {
		keyRequired := s.isDiff() && s.wantsKey()
		frame, err := reader.WaitFrame(keyRequired)
		if err != nil {
			if errors.Is(err, memsink.ErrNoData) {
				continue
			}
			return err
		}
		if err := ustreamer.CheckFormat(s.format, frame.Format); err != nil {
			return err
		}
		if frame.Key {
			s.setKeyRequired(false)
		}
		for _, client := range s.clientsSnapshot() {
			if !client.enqueue(frame) {
				// The client is too slow: its queue was flushed and the sink
				// must produce a fresh keyframe.
				s.setKeyRequired(true)
			}
		}
	}
	return nil
}

func memsinkErrorType(err error) string {
	if memsink.IsNotExist(err) {
		return "temp"
	}
	return "perm"
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
