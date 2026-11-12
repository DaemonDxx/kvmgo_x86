//go:build linux

package memsink

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const testFormatJPEG = 1195724874

type fakeSink struct {
	t        *testing.T
	name     string
	path     string
	fd       int
	mem      []byte
	dataSize int
	layout   layout
}

func newFakeSink(t *testing.T, suffix string) *fakeSink {
	t.Helper()
	return newFakeSinkLayout(t, suffix, layoutV11)
}

func newFakeSinkLayout(t *testing.T, suffix string, l layout) *fakeSink {
	t.Helper()
	name := fmt.Sprintf("pikvmgo-test-%d-%d:%s", os.Getpid(), time.Now().UnixNano(), suffix)
	path := "/dev/shm/" + name
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		t.Skipf("/dev/shm is unavailable: %v", err)
	}
	dataSize, err := DataSize("x:" + suffix)
	if err != nil {
		_ = unix.Close(fd)
		_ = unix.Unlink(path)
		t.Fatalf("DataSize: %v", err)
	}
	if err := unix.Ftruncate(fd, int64(l.sharedSize+dataSize)); err != nil {
		_ = unix.Close(fd)
		_ = unix.Unlink(path)
		t.Fatalf("ftruncate: %v", err)
	}
	mem, err := unix.Mmap(fd, 0, l.sharedSize+dataSize, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = unix.Close(fd)
		_ = unix.Unlink(path)
		t.Fatalf("mmap: %v", err)
	}
	sink := &fakeSink{t: t, name: name, path: path, fd: fd, mem: mem, dataSize: dataSize, layout: l}
	t.Cleanup(sink.close)
	sink.init()
	return sink
}

func (f *fakeSink) init() {
	binary.LittleEndian.PutUint64(f.mem[f.layout.offsetMagic:], Magic)
	binary.LittleEndian.PutUint32(f.mem[f.layout.offsetVersion:], f.layout.version)
}

func (f *fakeSink) close() {
	if f.mem != nil {
		_ = unix.Munmap(f.mem)
		f.mem = nil
	}
	if f.fd >= 0 {
		_ = unix.Close(f.fd)
		f.fd = -1
	}
	_ = unix.Unlink(f.path)
}

func (f *fakeSink) put(id uint64, data []byte, key bool) {
	f.t.Helper()
	if len(data) > f.dataSize {
		f.t.Fatalf("frame data too large: %d > %d", len(data), f.dataSize)
	}
	l := f.layout
	binary.LittleEndian.PutUint64(f.mem[l.offsetID:], id)
	binary.LittleEndian.PutUint64(f.mem[l.offsetUsed:], uint64(len(data)))
	binary.LittleEndian.PutUint32(f.mem[l.offsetWidth:], 640)
	binary.LittleEndian.PutUint32(f.mem[l.offsetHeight:], 480)
	binary.LittleEndian.PutUint32(f.mem[l.offsetFormat:], testFormatJPEG)
	binary.LittleEndian.PutUint32(f.mem[l.offsetStride:], 0)
	f.mem[l.offsetOnline] = 1
	if key {
		f.mem[l.offsetKey] = 1
	} else {
		f.mem[l.offsetKey] = 0
	}
	binary.LittleEndian.PutUint32(f.mem[l.offsetGOP:], 0)
	EncodeLongDouble(f.mem[l.offsetGrabBeginTS:], 100.25)
	EncodeLongDouble(f.mem[l.offsetGrabEndTS:], 100.5)
	EncodeLongDouble(f.mem[l.offsetEncodeBeginTS:], 101.25)
	EncodeLongDouble(f.mem[l.offsetEncodeEndTS:], 101.5)
	copy(f.mem[l.dataOffset:], data)
}

func (f *fakeSink) clientMagic() uint64 {
	if f.layout.offsetClientMagic < 0 {
		return 0
	}
	return binary.LittleEndian.Uint64(f.mem[f.layout.offsetClientMagic:])
}

func (f *fakeSink) lastClientTS() float64 {
	return DecodeLongDouble(f.mem[f.layout.offsetLastClientTS:])
}

func (f *fakeSink) wantsKey() bool {
	if f.layout.offsetWantsKey >= 0 {
		return f.mem[f.layout.offsetWantsKey] != 0
	}
	return f.mem[f.layout.offsetKeyRequested] != 0
}

func (f *fakeSink) clearLiveness() {
	if f.layout.offsetClientMagic >= 0 {
		binary.LittleEndian.PutUint64(f.mem[f.layout.offsetClientMagic:], 0)
	}
	EncodeLongDouble(f.mem[f.layout.offsetLastClientTS:], 0)
}

func TestWaitFrame(t *testing.T) {
	fake := newFakeSink(t, "jpeg")
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 100 * time.Millisecond, WaitTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(1, []byte("JPEGDATA"), true)
	frame, err := sink.WaitFrame(false)
	if err != nil {
		t.Fatalf("WaitFrame: %v", err)
	}
	if string(frame.Data) != "JPEGDATA" || frame.Used != 8 {
		t.Fatalf("unexpected frame: %#v", frame)
	}
	if frame.Width != 640 || frame.Height != 480 || frame.Format != testFormatJPEG || !frame.Online || !frame.Key {
		t.Fatalf("unexpected metadata: %#v", frame)
	}
	if frame.GrabBeginTS != 100.25 || frame.GrabEndTS != 100.5 ||
		frame.EncodeBeginTS != 101.25 || frame.EncodeEndTS != 101.5 {
		t.Fatalf("unexpected timestamps: %#v", frame)
	}
	if fake.clientMagic() != Magic {
		t.Fatalf("client_magic = %#x, want %#x", fake.clientMagic(), Magic)
	}
	if fake.lastClientTS() <= 0 {
		t.Fatalf("last_client_ts was not updated: %v", fake.lastClientTS())
	}
	if fake.wantsKey() {
		t.Fatal("wants.key unexpectedly set")
	}
}

func TestWaitFrameSameIDAndLiveness(t *testing.T) {
	fake := newFakeSink(t, "jpeg")
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 20 * time.Millisecond, WaitTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(10, []byte("A"), false)
	if _, err := sink.WaitFrame(false); err != nil {
		t.Fatalf("first WaitFrame: %v", err)
	}

	// Clear the liveness fields to prove they are refreshed even when no new
	// frame is available.
	fake.clearLiveness()

	start := time.Now()
	if _, err := sink.WaitFrame(false); !errors.Is(err, ErrNoData) {
		t.Fatalf("second WaitFrame = %v, want ErrNoData", err)
	}
	if time.Since(start) < 10*time.Millisecond {
		t.Fatalf("WaitFrame returned too early")
	}
	if fake.clientMagic() != Magic || fake.lastClientTS() <= 0 {
		t.Fatalf("liveness was not refreshed: magic=%#x ts=%v", fake.clientMagic(), fake.lastClientTS())
	}
}

func TestWaitFrameLegacyV8(t *testing.T) {
	fake := newFakeSinkLayout(t, "jpeg", layoutV8)
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 100 * time.Millisecond, WaitTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(1, []byte("JPEGDATA"), true)
	frame, err := sink.WaitFrame(false)
	if err != nil {
		t.Fatalf("WaitFrame: %v", err)
	}
	if string(frame.Data) != "JPEGDATA" || frame.Used != 8 {
		t.Fatalf("unexpected frame: %#v", frame)
	}
	if frame.Width != 640 || frame.Height != 480 || frame.Format != testFormatJPEG || !frame.Online || !frame.Key {
		t.Fatalf("unexpected metadata: %#v", frame)
	}
	if frame.GrabBeginTS != 100.25 || frame.GrabEndTS != 100.5 ||
		frame.EncodeBeginTS != 101.25 || frame.EncodeEndTS != 101.5 {
		t.Fatalf("unexpected timestamps: %#v", frame)
	}
	if fake.lastClientTS() <= 0 {
		t.Fatalf("last_client_ts was not updated: %v", fake.lastClientTS())
	}
}

func TestWaitFrameNotInitialized(t *testing.T) {
	fake := newFakeSink(t, "h264")
	// A freshly created sink has the right file size but no magic/version yet.
	binary.LittleEndian.PutUint64(fake.mem[OffsetMagic:], 0)
	binary.LittleEndian.PutUint32(fake.mem[OffsetVersion:], 0)

	sink, err := Open(Options{Obj: fake.name, LockTimeout: 10 * time.Millisecond, WaitTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()
	if _, err := sink.WaitFrame(true); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("WaitFrame = %v, want ErrNotInitialized", err)
	}
}

func TestWaitFrameKeyRequiredLegacyV8(t *testing.T) {
	fake := newFakeSinkLayout(t, "h264", layoutV8)
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 100 * time.Millisecond, WaitTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(1, []byte("H264"), false)
	if _, err := sink.WaitFrame(true); err != nil {
		t.Fatalf("WaitFrame: %v", err)
	}
	if !fake.wantsKey() {
		t.Fatal("key_requested was not set")
	}
}

func TestWaitFrameKeyRequired(t *testing.T) {
	fake := newFakeSink(t, "h264")
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 100 * time.Millisecond, WaitTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(1, []byte("H264"), false)
	if _, err := sink.WaitFrame(true); err != nil {
		t.Fatalf("WaitFrame: %v", err)
	}
	if !fake.wantsKey() {
		t.Fatal("wants.key was not set")
	}
}

func TestWaitFrameDropSameFrames(t *testing.T) {
	fake := newFakeSink(t, "jpeg")
	sink, err := Open(Options{
		Obj:            fake.name,
		LockTimeout:    50 * time.Millisecond,
		WaitTimeout:    15 * time.Millisecond,
		DropSameFrames: 25 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(1, []byte("SAME"), false)
	if _, err := sink.WaitFrame(false); err != nil {
		t.Fatalf("first WaitFrame: %v", err)
	}

	fake.put(2, []byte("SAME"), false)
	if _, err := sink.WaitFrame(false); !errors.Is(err, ErrNoData) {
		t.Fatalf("duplicate WaitFrame = %v, want ErrNoData", err)
	}

	time.Sleep(30 * time.Millisecond)
	fake.put(3, []byte("SAME"), false)
	if frame, err := sink.WaitFrame(false); err != nil || string(frame.Data) != "SAME" {
		t.Fatalf("WaitFrame after drop window = %v, %v", frame, err)
	}
}

func TestWaitFrameInvalid(t *testing.T) {
	fake := newFakeSink(t, "jpeg")
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 10 * time.Millisecond, WaitTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(1, []byte("X"), false)
	binary.LittleEndian.PutUint64(fake.mem[OffsetUsed:], uint64(fake.dataSize)+1)
	if _, err := sink.WaitFrame(false); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("WaitFrame(used too large) = %v, want ErrInvalidFrame", err)
	}

	binary.LittleEndian.PutUint64(fake.mem[OffsetMagic:], 0)
	if _, err := sink.WaitFrame(false); !errors.Is(err, ErrNotInitialized) {
		t.Fatalf("WaitFrame(bad magic) = %v, want ErrNotInitialized", err)
	}

	binary.LittleEndian.PutUint64(fake.mem[OffsetMagic:], Magic)
	binary.LittleEndian.PutUint32(fake.mem[OffsetVersion:], 999)
	if _, err := sink.WaitFrame(false); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("WaitFrame(bad version) = %v, want ErrVersionMismatch", err)
	}
}

func TestWaitFrameLockTimeoutIsNotFatal(t *testing.T) {
	fake := newFakeSink(t, "jpeg")
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 5 * time.Millisecond, WaitTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	if err := unix.Flock(fake.fd, unix.LOCK_EX); err != nil {
		t.Fatalf("flock: %v", err)
	}
	defer unix.Flock(fake.fd, unix.LOCK_UN)

	if _, err := sink.WaitFrame(false); !errors.Is(err, ErrNoData) {
		t.Fatalf("WaitFrame with busy lock = %v, want ErrNoData", err)
	}
}

func TestOpenMissingObject(t *testing.T) {
	name := fmt.Sprintf("pikvmgo-missing-%d-%d:jpeg", os.Getpid(), time.Now().UnixNano())
	if _, err := Open(Options{Obj: name}); !IsNotExist(err) {
		t.Fatalf("Open(missing) = %v, want not-exist", err)
	}
}

func TestOptionsValidate(t *testing.T) {
	for _, opts := range []Options{
		{},
		{Obj: "x:jpeg", LockTimeout: -1, WaitTimeout: time.Second},
		{Obj: "x:jpeg", LockTimeout: time.Second, WaitTimeout: -1},
		{Obj: "x:jpeg", LockTimeout: time.Second, WaitTimeout: time.Second, DropSameFrames: -1},
		{Obj: "x:png"},
	} {
		if err := opts.Validate(); err == nil {
			t.Fatalf("Validate(%+v) unexpectedly succeeded", opts)
		}
	}
}

func TestFrameDataIsCopied(t *testing.T) {
	fake := newFakeSink(t, "jpeg")
	sink, err := Open(Options{Obj: fake.name, LockTimeout: 50 * time.Millisecond, WaitTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer sink.Close()

	fake.put(7, []byte("ORIGINAL"), false)
	frame, err := sink.WaitFrame(false)
	if err != nil {
		t.Fatalf("WaitFrame: %v", err)
	}
	fake.put(8, []byte("CHANGED!"), false)
	if !bytes.Equal(frame.Data, []byte("ORIGINAL")) {
		t.Fatalf("frame data aliases shared memory: %q", frame.Data)
	}
}
