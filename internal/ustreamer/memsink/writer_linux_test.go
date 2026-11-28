//go:build linux

package memsink

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestWriterRestartAndKeyframeRequest(t *testing.T) {
	name := fmt.Sprintf("pikvmgo-writer-%d-%d.h264", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { _ = os.Remove("/dev/shm/" + name) })

	create := func() *Writer {
		t.Helper()
		writer, err := Create(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = writer.Close() })
		return writer
	}
	writer := create()
	if other, err := Create(name); err == nil {
		_ = other.Close()
		t.Fatal("second writer acquired the same object")
	}

	reader, err := Open(Options{Obj: name, WaitTimeout: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	frame := Frame{Data: []byte{0, 0, 1, 0x65, 1}, Width: 1920, Height: 1080, Format: 875967048, Key: true, Online: true}
	if err := writer.Publish(&frame); err != nil {
		t.Fatal(err)
	}
	first, err := reader.WaitFrame(true)
	if err != nil || !first.Key || first.Width != frame.Width || first.Height != frame.Height {
		t.Fatalf("read first frame: %+v, %v", first, err)
	}
	if _, err := reader.WaitFrame(true); !errors.Is(err, ErrNoData) {
		t.Fatalf("wait for next keyframe: %v", err)
	}
	if writer.mem[OffsetWantsKey] != 1 {
		t.Fatal("keyframe request was lost while waiting for new data")
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	writer = create()
	if err := writer.Publish(&frame); err != nil {
		t.Fatal(err)
	}
	second, err := reader.WaitFrame(false)
	if err != nil || !second.Key || second.ID != first.ID+1 {
		t.Fatalf("read after restart: %+v, %v", second, err)
	}
	if writer.mem[OffsetWantsKey] != 0 {
		t.Fatal("keyframe request was not cleared by publishing an IDR")
	}
}
