package media

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type fakeReader struct {
	format int
	frames chan *memsink.Frame
	closed chan struct{}
	once   sync.Once
}

func newFakeReader() *fakeReader {
	return newFakeReaderFormat(ustreamer.FormatJPEG)
}

func newFakeReaderFormat(format int) *fakeReader {
	return &fakeReader{
		format: format,
		frames: make(chan *memsink.Frame, 128),
		closed: make(chan struct{}),
	}
}

func (r *fakeReader) push(frame *memsink.Frame) {
	if frame.Format == 0 {
		frame.Format = r.format
	}
	r.frames <- frame
}

func (r *fakeReader) WaitFrame(bool) (*memsink.Frame, error) {
	select {
	case frame := <-r.frames:
		return frame, nil
	case <-r.closed:
		return nil, errors.New("reader closed")
	case <-time.After(10 * time.Millisecond):
		return nil, memsink.ErrNoData
	}
}

func (r *fakeReader) Close() error {
	r.once.Do(func() { close(r.closed) })
	return nil
}

type sentFrame struct {
	raw  bool
	op   byte
	data []byte
}

type fakeSender struct {
	ch  chan sentFrame
	err error
}

func newFakeSender() *fakeSender {
	return &fakeSender{ch: make(chan sentFrame, 128)}
}

func (s *fakeSender) SendBin(op byte, data []byte) error {
	if s.err != nil {
		return s.err
	}
	s.ch <- sentFrame{op: op, data: append([]byte(nil), data...)}
	return nil
}

func (s *fakeSender) SendBinRaw(data []byte) error {
	if s.err != nil {
		return s.err
	}
	s.ch <- sentFrame{raw: true, data: append([]byte(nil), data...)}
	return nil
}

func (s *fakeSender) Close() error { return nil }

func (s *fakeSender) next(t *testing.T) sentFrame {
	t.Helper()
	select {
	case frame := <-s.ch:
		return frame
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a frame")
		return sentFrame{}
	}
}

func (s *fakeSender) none(t *testing.T) {
	t.Helper()
	select {
	case frame := <-s.ch:
		t.Fatalf("unexpected frame: %+v", frame)
	case <-time.After(80 * time.Millisecond):
	}
}

func newTestSource(name string, format int, reader Reader) *Source {
	source := newSource(name, format, nil, func() (Reader, error) { return reader, nil }, testLogger())
	source.idleDelay = 5 * time.Millisecond
	source.retryDelay = 5 * time.Millisecond
	return source
}

func startClient(source *Source, sender Sender, pure bool) *Client {
	client := newClient(sender, source, pure)
	source.addClient(client)
	go client.run()
	return client
}

func TestSourceFanoutToSeveralClients(t *testing.T) {
	reader := newFakeReader()
	source := newTestSource(formatJPEG, ustreamer.FormatJPEG, reader)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go source.run(ctx)

	sender1 := newFakeSender()
	sender2 := newFakeSender()
	client1 := startClient(source, sender1, true)
	client2 := startClient(source, sender2, false)
	defer client1.close()
	defer client2.close()

	reader.push(&memsink.Frame{ID: 1, Key: true, Data: []byte("JPEG1")})

	if got := sender1.next(t); !got.raw || string(got.data) != "JPEG1" {
		t.Fatalf("pure frame = %+v", got)
	}
	if got := sender2.next(t); got.raw || got.op != 1 || got.data[0] != 1 || string(got.data[1:]) != "JPEG1" {
		t.Fatalf("regular frame = %+v", got)
	}
}

func TestClientQueueOverflow(t *testing.T) {
	source := newTestSource(formatH264, ustreamer.FormatH264, newFakeReaderFormat(ustreamer.FormatH264))
	client := newClient(newFakeSender(), source, false)
	frame := &memsink.Frame{ID: 1, Data: []byte("X")}

	for i := 0; i < clientQueueSize; i++ {
		if !client.enqueue(frame) {
			t.Fatalf("enqueue #%d unexpectedly overflowed", i)
		}
	}
	if got := len(client.queue); got != clientQueueSize {
		t.Fatalf("queue length = %d, want %d", got, clientQueueSize)
	}
	if client.enqueue(frame) {
		t.Fatal("enqueue did not report overflow")
	}
	if got := len(client.queue); got != 0 {
		t.Fatalf("queue was not flushed: %d", got)
	}
	client.enqueue(frame)
	if got := len(client.queue); got != 0 {
		t.Fatalf("queued delta before resync: %d", got)
	}
	client.enqueue(&memsink.Frame{Key: true})
	client.enqueue(frame)
	if got := len(client.queue); got != 2 {
		t.Fatalf("queue did not resume at IDR: %d", got)
	}
}

func TestSourceOverflowRequestsKeyframe(t *testing.T) {
	reader := newFakeReader()
	source := newTestSource(formatJPEG, ustreamer.FormatJPEG, reader)
	client := newClient(newFakeSender(), source, false)
	for i := 0; i < clientQueueSize; i++ {
		client.queue <- &memsink.Frame{ID: uint64(i)}
	}
	source.addClient(client)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go source.run(ctx)

	reader.push(&memsink.Frame{ID: 100, Key: false, Data: []byte("F")})

	deadline := time.Now().Add(2 * time.Second)
	for !source.wantsKey() {
		if time.Now().After(deadline) {
			t.Fatal("source did not request a keyframe after overflow")
		}
		time.Sleep(time.Millisecond)
	}
	if got := len(client.queue); got != 0 {
		t.Fatalf("client queue was not flushed: %d", got)
	}
}

func TestH264SenderWaitsForKeyframe(t *testing.T) {
	source := newTestSource(formatH264, ustreamer.FormatH264, newFakeReaderFormat(ustreamer.FormatH264))
	sender := newFakeSender()
	client := startClient(source, sender, true)
	defer client.close()

	client.enqueue(&memsink.Frame{Data: []byte("DELTA1")})
	client.enqueue(&memsink.Frame{Key: true, Data: []byte("KEY")})
	client.enqueue(&memsink.Frame{Key: false, Data: []byte("DELTA2")})

	if got := sender.next(t); string(got.data) != "KEY" || !got.raw {
		t.Fatalf("first sent frame = %+v", got)
	}
	if got := sender.next(t); string(got.data) != "DELTA2" || !got.raw {
		t.Fatalf("second sent frame = %+v", got)
	}
	sender.none(t)
}

func TestSourceDoesNotOpenSinkWithoutClients(t *testing.T) {
	var opened atomic.Int32
	reader := newFakeReader()
	source := newSource(formatJPEG, ustreamer.FormatJPEG, nil, func() (Reader, error) {
		opened.Add(1)
		return reader, nil
	}, testLogger())
	source.idleDelay = 5 * time.Millisecond
	source.retryDelay = 5 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		source.run(ctx)
	}()

	time.Sleep(40 * time.Millisecond)
	if opened.Load() != 0 {
		t.Fatalf("sink was opened without clients: %d", opened.Load())
	}

	client := startClient(source, newFakeSender(), false)
	defer client.close()
	deadline := time.Now().Add(2 * time.Second)
	for opened.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("sink was not opened after a client connected")
		}
		time.Sleep(time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("source goroutine did not stop")
	}
}

func TestClientStopsOnSendError(t *testing.T) {
	source := newTestSource(formatJPEG, ustreamer.FormatJPEG, newFakeReader())
	sender := newFakeSender()
	sender.err = errors.New("broken pipe")
	client := startClient(source, sender, true)
	client.enqueue(&memsink.Frame{Key: true, Data: []byte("X")})

	deadline := time.Now().Add(2 * time.Second)
	for source.hasClients() {
		if time.Now().After(deadline) {
			t.Fatal("client was not removed after a send error")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-client.done:
	case <-time.After(2 * time.Second):
		t.Fatal("sender goroutine did not stop")
	}
}

type scriptedReader struct {
	frames []*memsink.Frame
	err    error
}

func (r *scriptedReader) WaitFrame(bool) (*memsink.Frame, error) {
	if len(r.frames) == 0 {
		return nil, r.err
	}
	frame := r.frames[0]
	r.frames = r.frames[1:]
	return frame, nil
}

func (r *scriptedReader) Close() error { return nil }

func TestSourceRejectsWrongFormat(t *testing.T) {
	source := newTestSource(formatJPEG, ustreamer.FormatJPEG, newFakeReader())
	sender := newFakeSender()
	client := newClient(sender, source, true)
	source.addClient(client)

	reader := &scriptedReader{
		frames: []*memsink.Frame{{Format: ustreamer.FormatH264, Data: []byte("H264")}},
		err:    errors.New("stop"),
	}
	err := source.readLoop(context.Background(), reader)
	if err == nil || !strings.Contains(err.Error(), "invalid sink format") {
		t.Fatalf("readLoop = %v, want invalid sink format", err)
	}
	sender.none(t)
}
