//go:build linux

package vnc

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

func TestMemsinkSourceReadsRealSink(t *testing.T) {
	name := fmt.Sprintf("pikvmgo-vnc-%d-%d.jpeg", os.Getpid(), time.Now().UnixNano())
	path := "/dev/shm/" + name
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		t.Skipf("/dev/shm is unavailable: %v", err)
	}
	defer func() {
		_ = unix.Close(fd)
		_ = unix.Unlink(path)
	}()
	dataSize, err := memsink.DataSize(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Ftruncate(fd, int64(memsink.SharedSize+dataSize)); err != nil {
		t.Fatal(err)
	}
	mem, err := unix.Mmap(fd, 0, memsink.SharedSize+dataSize, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(mem)

	binary.LittleEndian.PutUint64(mem[memsink.OffsetMagic:], memsink.Magic)
	binary.LittleEndian.PutUint32(mem[memsink.OffsetVersion:], memsink.Version)
	binary.LittleEndian.PutUint64(mem[memsink.OffsetID:], 1)
	binary.LittleEndian.PutUint64(mem[memsink.OffsetUsed:], 4)
	binary.LittleEndian.PutUint32(mem[memsink.OffsetWidth:], 640)
	binary.LittleEndian.PutUint32(mem[memsink.OffsetHeight:], 480)
	binary.LittleEndian.PutUint32(mem[memsink.OffsetFormat:], ustreamer.FormatJPEG)
	mem[memsink.OffsetOnline] = 1
	copy(mem[memsink.DataOffset:], []byte{0xFF, 0xD8, 0xFF, 0xD9})

	source := &memsinkSource{
		opts: memsink.Options{
			Obj:         name,
			LockTimeout: 100 * time.Millisecond,
			WaitTimeout: 100 * time.Millisecond,
		},
		format: ustreamer.FormatJPEG,
	}
	reader, err := source.Open(context.Background())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer reader.Close()
	frame, err := reader.ReadFrame(false)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if frame.Width != 640 || frame.Height != 480 || len(frame.Data) != 4 {
		t.Fatalf("frame = %+v", frame)
	}
	if err := ustreamer.CheckFormat(ustreamer.FormatJPEG, frame.Format); err != nil {
		t.Fatalf("format: %v", err)
	}
}
