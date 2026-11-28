//go:build linux

package memsink

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Writer publishes frames using uStreamer's v11 ABI. The object stays in
// place across restarts so clients with an existing mapping can keep reading.
type Writer struct {
	fd  int
	mem []byte
}

func Create(obj string) (*Writer, error) {
	name := strings.TrimPrefix(obj, "/")
	if name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("invalid memsink object name: %q", obj)
	}
	dataSize, err := DataSize(name)
	if err != nil {
		return nil, err
	}
	size := SharedSize + dataSize
	fd, err := unix.Open("/dev/shm/"+name, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o660)
	if err != nil {
		return nil, err
	}
	// OFD locks are independent of the flock used to exchange frames. Hold
	// one for the writer's lifetime without locking out any readers.
	lease := unix.Flock_t{Type: unix.F_WRLCK, Whence: unix.SEEK_SET, Len: 1}
	writer := &Writer{fd: fd}
	if err := unix.FcntlFlock(uintptr(fd), unix.F_OFD_SETLK, &lease); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("acquire writer lock for %q: %w", obj, err)
	}
	if err := writer.initialize(size); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("initialize %q: %w", obj, err)
	}
	return writer, nil
}

func (w *Writer) initialize(size int) (err error) {
	if err := lockShared(w.fd, time.Second); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlockShared(w.fd)) }()
	var st unix.Stat_t
	if err := unix.Fstat(w.fd, &st); err != nil {
		return err
	}
	switch st.Size {
	case 0:
		if err := unix.Ftruncate(w.fd, int64(size)); err != nil {
			return err
		}
	case int64(size):
	default:
		return fmt.Errorf("unexpected object size %d (want %d)", st.Size, size)
	}
	mem, err := unix.Mmap(w.fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return err
	}
	w.mem = mem
	version := binary.LittleEndian.Uint32(mem[OffsetVersion:])
	if version != 0 && version != Version {
		return ErrVersionMismatch
	}
	if err := unix.Fchmod(w.fd, 0o660); err != nil {
		return err
	}
	binary.LittleEndian.PutUint64(mem[OffsetMagic:], Magic)
	binary.LittleEndian.PutUint32(mem[OffsetVersion:], Version)
	binary.LittleEndian.PutUint64(mem[OffsetUsed:], 0)
	return nil
}

// Publish replaces the current frame and acknowledges pending keyframe
// requests once a new keyframe is available.
func (w *Writer) Publish(frame *Frame) error {
	if w.fd < 0 {
		return fmt.Errorf("memsink: writer closed")
	}
	if len(frame.Data) == 0 || len(frame.Data) > len(w.mem)-DataOffset {
		return fmt.Errorf("%w: frame size %d", ErrInvalidFrame, len(frame.Data))
	}
	if err := lockShared(w.fd, time.Second); err != nil {
		return err
	}
	mem := w.mem
	copy(mem[DataOffset:], frame.Data)
	id := binary.LittleEndian.Uint64(mem[OffsetID:]) + 1
	if id == 0 {
		id++
	}
	binary.LittleEndian.PutUint64(mem[OffsetID:], id)
	binary.LittleEndian.PutUint64(mem[OffsetUsed:], uint64(len(frame.Data)))
	binary.LittleEndian.PutUint32(mem[OffsetWidth:], uint32(frame.Width))
	binary.LittleEndian.PutUint32(mem[OffsetHeight:], uint32(frame.Height))
	binary.LittleEndian.PutUint32(mem[OffsetFormat:], uint32(frame.Format))
	binary.LittleEndian.PutUint32(mem[OffsetStride:], uint32(frame.Stride))
	binary.LittleEndian.PutUint32(mem[OffsetGOP:], uint32(frame.GOP))
	mem[OffsetOnline], mem[OffsetKey] = 0, 0
	if frame.Online {
		mem[OffsetOnline] = 1
	}
	if frame.Key {
		mem[OffsetKey] = 1
		mem[OffsetWantsKey] = 0
	}
	EncodeLongDouble(mem[OffsetGrabBeginTS:], frame.GrabBeginTS)
	EncodeLongDouble(mem[OffsetGrabEndTS:], frame.GrabEndTS)
	EncodeLongDouble(mem[OffsetEncodeBeginTS:], frame.EncodeBeginTS)
	EncodeLongDouble(mem[OffsetEncodeEndTS:], frame.EncodeEndTS)
	return unlockShared(w.fd)
}

func (w *Writer) Close() error {
	err := closeShared(w.fd, w.mem)
	w.fd, w.mem = -1, nil
	return err
}
