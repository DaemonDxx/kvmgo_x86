// Command h264sink writes an Annex B H264 stream into a ustreamer-compatible
// shared-memory sink. It is acceptance-test tooling, not part of the daemon.
//
// The implementation supports ABI v8 (current PiKVM/ustreamer 6.5x) and v11
// (newer ustreamer). It intentionally uses only the public shm layout so the
// VNC server sees exactly the same bytes as with a real ustreamer sink.
package main

import (
	"encoding/binary"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	magic      uint64 = 0xCAFEBABECAFEBABE
	dataSize          = 2 * 1024 * 1024
	formatH264        = 875967048 // V4L2_PIX_FMT_H264
)

type layout struct {
	version    uint32
	sharedSize int
	dataOffset int

	offsetID          int
	offsetUsed        int
	offsetLastClient  int
	offsetKeyRequest  int
	offsetWidth       int
	offsetHeight      int
	offsetFormat      int
	offsetStride      int
	offsetOnline      int
	offsetKey         int
	offsetGOP         int
	offsetGrabBegin   int
	offsetGrabEnd     int
	offsetEncodeBegin int
	offsetEncodeEnd   int
}

var layoutV8 = layout{
	version: 8, sharedSize: 144, dataOffset: 144,
	offsetID: 16, offsetUsed: 24, offsetLastClient: 32, offsetKeyRequest: 48,
	offsetWidth: 52, offsetHeight: 56, offsetFormat: 60, offsetStride: 64,
	offsetOnline: 68, offsetKey: 69, offsetGOP: 72,
	offsetGrabBegin: 80, offsetGrabEnd: 96, offsetEncodeBegin: 112, offsetEncodeEnd: 128,
}

var layoutV11 = layout{
	version: 11, sharedSize: 176, dataOffset: 176,
	offsetID: 16, offsetUsed: 24, offsetLastClient: 48, offsetKeyRequest: 80,
	offsetWidth: 84, offsetHeight: 88, offsetFormat: 92, offsetStride: 96,
	offsetOnline: 100, offsetKey: 101, offsetGOP: 104,
	offsetGrabBegin: 112, offsetGrabEnd: 128, offsetEncodeBegin: 144, offsetEncodeEnd: 160,
}

func main() {
	obj := flag.String("obj", "kvmd::ustreamer::h264", "shared-memory sink object")
	file := flag.String("file", "", "Annex B H264 file (required)")
	width := flag.Int("width", 1280, "frame width")
	height := flag.Int("height", 720, "frame height")
	fps := flag.Int("fps", 30, "frame rate")
	abi := flag.Int("abi", 8, "memsink ABI version (8 or 11)")
	flag.Parse()

	if *file == "" {
		log.Fatal("--file is required")
	}
	if *fps <= 0 {
		log.Fatal("--fps must be positive")
	}
	l := layoutV8
	switch *abi {
	case 8:
	case 11:
		l = layoutV11
	default:
		log.Fatalf("unsupported ABI %d", *abi)
	}

	stream, err := os.ReadFile(*file)
	if err != nil {
		log.Fatal(err)
	}
	frames := splitAccessUnits(stream)
	if len(frames) == 0 {
		log.Fatal("no access units in input")
	}
	log.Printf("loaded %d access units, %d keyframes", len(frames), countKeyframes(frames))

	path := "/dev/shm/" + strings.TrimPrefix(*obj, "/")
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC, 0o660)
	if err != nil {
		log.Fatal(err)
	}
	defer unix.Close(fd)
	_ = unix.Fchmod(fd, 0o660)
	if err := unix.Ftruncate(fd, int64(l.sharedSize+dataSize)); err != nil {
		log.Fatal(err)
	}
	mem, err := unix.Mmap(fd, 0, l.sharedSize+dataSize, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		log.Fatal(err)
	}
	defer unix.Munmap(mem)
	defer unix.Unlink(path)

	binary.LittleEndian.PutUint64(mem[0:], magic)
	binary.LittleEndian.PutUint32(mem[8:], l.version)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	interval := time.Second / time.Duration(*fps)
	id := uint64(0)
	gop := 0
	for index := 0; ; index++ {
		select {
		case <-stop:
			log.Printf("stopped after %d frames", index)
			return
		default:
		}

		frame := frames[index%len(frames)]
		key := isKeyframe(frame)
		if err := unix.Flock(fd, unix.LOCK_EX); err != nil {
			log.Fatal(err)
		}
		// Like ustreamer, wait for the next keyframe if a client requested one.
		if binary.LittleEndian.Uint32(mem[l.offsetKeyRequest:]) != 0 && !key {
			_ = unix.Flock(fd, unix.LOCK_UN)
			time.Sleep(interval)
			continue
		}
		if key {
			binary.LittleEndian.PutUint32(mem[l.offsetKeyRequest:], 0)
			gop = 0
		} else {
			gop++
		}
		id++
		copy(mem[l.dataOffset:], frame)
		binary.LittleEndian.PutUint64(mem[l.offsetID:], id)
		binary.LittleEndian.PutUint64(mem[l.offsetUsed:], uint64(len(frame)))
		binary.LittleEndian.PutUint32(mem[l.offsetWidth:], uint32(*width))
		binary.LittleEndian.PutUint32(mem[l.offsetHeight:], uint32(*height))
		binary.LittleEndian.PutUint32(mem[l.offsetFormat:], formatH264)
		binary.LittleEndian.PutUint32(mem[l.offsetStride:], 0)
		mem[l.offsetOnline] = 1
		if key {
			mem[l.offsetKey] = 1
		} else {
			mem[l.offsetKey] = 0
		}
		binary.LittleEndian.PutUint32(mem[l.offsetGOP:], uint32(gop))
		binary.LittleEndian.PutUint64(mem[0:], magic)
		binary.LittleEndian.PutUint32(mem[8:], l.version)
		_ = unix.Flock(fd, unix.LOCK_UN)

		if index%30 == 0 {
			log.Printf("frame=%d id=%d key=%v bytes=%d", index, id, key, len(frame))
		}
		time.Sleep(interval)
	}
}

// splitAccessUnits splits Annex B data at AUD NALs (type 9), or at slice
// starts when the stream has no AUDs. SPS/PPS/SEI stay with the following
// slice.
func splitAccessUnits(data []byte) [][]byte {
	type nal struct {
		start int
		typ   byte
	}
	var nals []nal
	for i := 0; i+3 < len(data); {
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 {
			typ := data[i+3] & 0x1f
			nals = append(nals, nal{start: i, typ: typ})
			i += 3
			continue
		}
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 0 && data[i+3] == 1 {
			typ := data[i+4] & 0x1f
			nals = append(nals, nal{start: i, typ: typ})
			i += 4
			continue
		}
		i++
	}
	if len(nals) == 0 {
		return nil
	}
	hasAUD := false
	for _, nal := range nals {
		if nal.typ == 9 {
			hasAUD = true
			break
		}
	}
	var frames [][]byte
	start := nals[0].start
	hasSlice := false
	for _, nal := range nals[1:] {
		boundary := false
		if hasAUD {
			// With AUDs every access unit starts with NAL type 9. A frame can
			// contain several slice NALs, so slices are not boundaries here.
			boundary = nal.typ == 9
		} else {
			boundary = (nal.typ == 1 || nal.typ == 5) && hasSlice
		}
		if boundary {
			frames = append(frames, append([]byte(nil), data[start:nal.start]...))
			start = nal.start
			hasSlice = false
		}
		if nal.typ == 1 || nal.typ == 5 {
			hasSlice = true
		}
	}
	frames = append(frames, append([]byte(nil), data[start:]...))
	return frames
}

func isKeyframe(frame []byte) bool {
	for i := 0; i+4 < len(frame); i++ {
		if frame[i] != 0 || frame[i+1] != 0 {
			continue
		}
		if frame[i+2] == 1 {
			if frame[i+3]&0x1f == 5 {
				return true
			}
			i += 2
		} else if frame[i+2] == 0 && frame[i+3] == 1 {
			if frame[i+4]&0x1f == 5 {
				return true
			}
			i += 3
		}
	}
	return false
}

func countKeyframes(frames [][]byte) int {
	count := 0
	for _, frame := range frames {
		if isKeyframe(frame) {
			count++
		}
	}
	return count
}
