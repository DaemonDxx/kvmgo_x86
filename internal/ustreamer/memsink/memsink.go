package memsink

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"
)

var (
	// ErrNoData is returned by WaitFrame when no new frame appeared before the
	// wait timeout. It is not fatal: the reader can simply try again.
	ErrNoData = errors.New("memsink: no new frame")
	// ErrUnsupported is returned on platforms without Linux shared memory.
	ErrUnsupported = errors.New("memsink is supported only on Linux")
	// ErrInvalidFrame means the sink metadata is inconsistent.
	ErrInvalidFrame = errors.New("memsink: invalid frame")

	errLockTimeout = errors.New("memsink: lock timeout")
)

// Options configures a memsink client.
type Options struct {
	Obj            string
	LockTimeout    time.Duration
	WaitTimeout    time.Duration
	DropSameFrames time.Duration
}

func (o Options) normalized() Options {
	if o.LockTimeout == 0 {
		o.LockTimeout = time.Second
	}
	if o.WaitTimeout == 0 {
		o.WaitTimeout = time.Second
	}
	return o
}

// Validate checks memsink options without touching shared memory.
func (o Options) Validate() error {
	if o.Obj == "" {
		return fmt.Errorf("memsink object name is empty")
	}
	if o.LockTimeout <= 0 {
		return fmt.Errorf("memsink lock_timeout must be > 0")
	}
	if o.WaitTimeout <= 0 {
		return fmt.Errorf("memsink wait_timeout must be > 0")
	}
	if o.DropSameFrames < 0 {
		return fmt.Errorf("memsink drop_same_frames must be >= 0")
	}
	if _, err := DataSize(o.Obj); err != nil {
		return err
	}
	return nil
}

// Frame is a single frame copied out of the shared memory sink.
type Frame struct {
	ID     uint64
	Used   int
	Width  int
	Height int
	Format int
	Stride int
	Online bool
	Key    bool
	GOP    int

	GrabBeginTS   float64
	GrabEndTS     float64
	EncodeBeginTS float64
	EncodeEndTS   float64

	Data []byte
}

type meta struct {
	used   int
	width  int
	height int
	format int
	stride int
	online bool
	key    bool
	gop    int

	grabBegin   float64
	grabEnd     float64
	encodeBegin float64
	encodeEnd   float64
}

func readMeta(mem []byte) meta {
	return meta{
		used:        int(binary.LittleEndian.Uint64(mem[OffsetUsed:])),
		width:       int(binary.LittleEndian.Uint32(mem[OffsetWidth:])),
		height:      int(binary.LittleEndian.Uint32(mem[OffsetHeight:])),
		format:      int(binary.LittleEndian.Uint32(mem[OffsetFormat:])),
		stride:      int(binary.LittleEndian.Uint32(mem[OffsetStride:])),
		online:      mem[OffsetOnline] != 0,
		key:         mem[OffsetKey] != 0,
		gop:         int(binary.LittleEndian.Uint32(mem[OffsetGOP:])),
		grabBegin:   DecodeLongDouble(mem[OffsetGrabBeginTS:]),
		grabEnd:     DecodeLongDouble(mem[OffsetGrabEndTS:]),
		encodeBegin: DecodeLongDouble(mem[OffsetEncodeBeginTS:]),
		encodeEnd:   DecodeLongDouble(mem[OffsetEncodeEndTS:]),
	}
}

func (m meta) sameGeometry(other meta) bool {
	return m.used == other.used &&
		m.width == other.width &&
		m.height == other.height &&
		m.format == other.format &&
		m.stride == other.stride &&
		m.online == other.online &&
		m.key == other.key &&
		m.gop == other.gop
}

func (m meta) frame(data []byte) *Frame {
	return &Frame{
		Used:          m.used,
		Width:         m.width,
		Height:        m.height,
		Format:        m.format,
		Stride:        m.stride,
		Online:        m.online,
		Key:           m.key,
		GOP:           m.gop,
		GrabBeginTS:   m.grabBegin,
		GrabEndTS:     m.grabEnd,
		EncodeBeginTS: m.encodeBegin,
		EncodeEndTS:   m.encodeEnd,
		Data:          data,
	}
}

// Sink is an open ustreamer memsink object.
type Sink struct {
	opts     Options
	dataSize int
	fd       int
	mem      []byte

	lastID      uint64
	lastFrameAt time.Time
	lastMeta    meta
	lastData    []byte
	hasFrame    bool
	closed      bool
}

// Open maps an existing ustreamer sink object. The object must already exist:
// the client never creates it, exactly like the Python binding.
func Open(opts Options) (*Sink, error) {
	opts = opts.normalized()
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	dataSize, err := DataSize(opts.Obj)
	if err != nil {
		return nil, err
	}
	fd, mem, err := openShared(opts.Obj, dataSize)
	if err != nil {
		return nil, fmt.Errorf("can't open memsink %q: %w", opts.Obj, err)
	}
	return &Sink{
		opts:     opts,
		dataSize: dataSize,
		fd:       fd,
		mem:      mem,
	}, nil
}

// Close unmaps the object and closes the file descriptor.
func (s *Sink) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	err := closeShared(s.fd, s.mem)
	s.fd = -1
	s.mem = nil
	return err
}

// Obj returns the sink object name.
func (s *Sink) Obj() string { return s.opts.Obj }

// DataSize returns the size of the data area.
func (s *Sink) DataSize() int { return s.dataSize }

// WaitFrame waits for a new frame and copies it out of shared memory.
//
// The locking algorithm mirrors ustreamer's _wait_frame(): it takes an
// exclusive flock, updates client_magic/last_client_ts on every acquisition,
// skips frames with an unchanged id, optionally drops identical frames inside
// the configured window, and returns ErrNoData when the wait timeout expires.
func (s *Sink) WaitFrame(keyRequired bool) (*Frame, error) {
	if s == nil || s.closed || s.mem == nil {
		return nil, fmt.Errorf("memsink: closed")
	}

	deadline := time.Now().Add(s.opts.WaitTimeout)
	for {
		if err := lockShared(s.fd, s.opts.LockTimeout); err != nil {
			if errors.Is(err, errLockTimeout) {
				if !time.Now().Before(deadline) {
					return nil, ErrNoData
				}
				time.Sleep(time.Millisecond)
				continue
			}
			return nil, err
		}

		now := time.Now()
		if binary.LittleEndian.Uint64(s.mem[OffsetMagic:]) != Magic ||
			binary.LittleEndian.Uint32(s.mem[OffsetVersion:]) != Version {
			if err := unlockShared(s.fd); err != nil {
				return nil, err
			}
			if !now.Before(deadline) {
				return nil, ErrNoData
			}
			time.Sleep(time.Millisecond)
			continue
		}

		// Let the sink know that the client is alive.
		binary.LittleEndian.PutUint64(s.mem[OffsetClientMagic:], Magic)
		EncodeLongDouble(s.mem[OffsetLastClientTS:], monotonicNow())

		id := binary.LittleEndian.Uint64(s.mem[OffsetID:])
		if id == s.lastID {
			if err := unlockShared(s.fd); err != nil {
				return nil, err
			}
			if !now.Before(deadline) {
				return nil, ErrNoData
			}
			time.Sleep(time.Millisecond)
			continue
		}

		m := readMeta(s.mem)
		if m.used == 0 {
			// The server writes an empty initialization frame before the
			// first real one. Treat it like "no data yet".
			if err := unlockShared(s.fd); err != nil {
				return nil, err
			}
			if !now.Before(deadline) {
				return nil, ErrNoData
			}
			time.Sleep(time.Millisecond)
			continue
		}
		if m.used < 0 || m.used > s.dataSize {
			_ = unlockShared(s.fd)
			return nil, fmt.Errorf("%w: used=%d data_size=%d", ErrInvalidFrame, m.used, s.dataSize)
		}

		if s.opts.DropSameFrames > 0 && s.hasFrame &&
			m.sameGeometry(s.lastMeta) &&
			s.lastFrameAt.Add(s.opts.DropSameFrames).After(now) &&
			bytes.Equal(s.lastData, s.mem[DataOffset:DataOffset+m.used]) {
			s.lastID = id
			if err := unlockShared(s.fd); err != nil {
				return nil, err
			}
			if !now.Before(deadline) {
				return nil, ErrNoData
			}
			time.Sleep(time.Millisecond)
			continue
		}

		data := make([]byte, m.used)
		copy(data, s.mem[DataOffset:DataOffset+m.used])

		frame := m.frame(data)
		frame.ID = id
		s.lastID = id
		s.lastFrameAt = time.Now()
		s.lastMeta = m
		s.lastData = data
		s.hasFrame = true

		if keyRequired && s.mem[OffsetWantsKey] == 0 {
			s.mem[OffsetWantsKey] = 1
		}
		if err := unlockShared(s.fd); err != nil {
			return nil, err
		}
		return frame, nil
	}
}

// IsNotExist reports whether err means that the sink object is missing.
func IsNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}
