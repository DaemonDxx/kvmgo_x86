//go:build linux

package media

import (
	"encoding/binary"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

type shmWriter struct {
	t    *testing.T
	name string
	path string
	fd   int
	mem  []byte
}

func newShmWriter(t *testing.T, suffix string) *shmWriter {
	t.Helper()
	name := fmt.Sprintf("pikvmgo-media-%d-%d:%s", os.Getpid(), time.Now().UnixNano(), suffix)
	path := "/dev/shm/" + name
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		t.Skipf("/dev/shm is unavailable: %v", err)
	}
	dataSize, err := memsink.DataSize("x:" + suffix)
	if err != nil {
		_ = unix.Close(fd)
		_ = unix.Unlink(path)
		t.Fatalf("DataSize: %v", err)
	}
	if err := unix.Ftruncate(fd, int64(memsink.SharedSize+dataSize)); err != nil {
		_ = unix.Close(fd)
		_ = unix.Unlink(path)
		t.Fatalf("ftruncate: %v", err)
	}
	mem, err := unix.Mmap(fd, 0, memsink.SharedSize+dataSize, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = unix.Close(fd)
		_ = unix.Unlink(path)
		t.Fatalf("mmap: %v", err)
	}
	binary.LittleEndian.PutUint64(mem[memsink.OffsetMagic:], memsink.Magic)
	binary.LittleEndian.PutUint32(mem[memsink.OffsetVersion:], memsink.Version)

	writer := &shmWriter{t: t, name: name, path: path, fd: fd, mem: mem}
	t.Cleanup(writer.close)
	return writer
}

func (w *shmWriter) close() {
	if w.mem != nil {
		_ = unix.Munmap(w.mem)
		w.mem = nil
	}
	if w.fd >= 0 {
		_ = unix.Close(w.fd)
		w.fd = -1
	}
	_ = unix.Unlink(w.path)
}

func (w *shmWriter) put(id uint64, key bool, data []byte) {
	w.t.Helper()
	binary.LittleEndian.PutUint64(w.mem[memsink.OffsetID:], id)
	binary.LittleEndian.PutUint64(w.mem[memsink.OffsetUsed:], uint64(len(data)))
	binary.LittleEndian.PutUint32(w.mem[memsink.OffsetWidth:], 640)
	binary.LittleEndian.PutUint32(w.mem[memsink.OffsetHeight:], 480)
	binary.LittleEndian.PutUint32(w.mem[memsink.OffsetFormat:], ustreamer.FormatJPEG)
	w.mem[memsink.OffsetOnline] = 1
	if key {
		w.mem[memsink.OffsetKey] = 1
	} else {
		w.mem[memsink.OffsetKey] = 0
	}
	memsink.EncodeLongDouble(w.mem[memsink.OffsetGrabBeginTS:], 100)
	memsink.EncodeLongDouble(w.mem[memsink.OffsetGrabEndTS:], 101)
	memsink.EncodeLongDouble(w.mem[memsink.OffsetEncodeBeginTS:], 102)
	memsink.EncodeLongDouble(w.mem[memsink.OffsetEncodeEndTS:], 103)
	copy(w.mem[memsink.DataOffset:], data)
}

func TestMediaReadsRealMemsink(t *testing.T) {
	writer := newShmWriter(t, "jpeg")
	source := newSource(formatJPEG, ustreamer.FormatJPEG, nil, func() (Reader, error) {
		return memsink.Open(memsink.Options{
			Obj:         writer.name,
			LockTimeout: 100 * time.Millisecond,
			WaitTimeout: 20 * time.Millisecond,
		})
	}, testLogger())
	source.idleDelay = 5 * time.Millisecond
	source.retryDelay = 5 * time.Millisecond

	app := newApp(map[string]*Source{formatJPEG: source}, testLogger())
	sock := startTestServer(t, app)
	conn := dialWS(t, sock, "/ws?video=jpeg")

	writer.put(1, true, []byte("REALJPEG1"))
	if got := readBinary(t, conn); string(got) != "REALJPEG1" {
		t.Fatalf("frame 1 = %q", got)
	}

	writer.put(2, false, []byte("REALJPEG2"))
	if got := readBinary(t, conn); string(got) != "REALJPEG2" {
		t.Fatalf("frame 2 = %q", got)
	}
}
