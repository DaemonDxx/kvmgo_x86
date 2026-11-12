package rfb

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func newEncodedServer(t *testing.T, encodings ...int32) (*Server, *scriptedConn) {
	t.Helper()
	conn := newScriptedConn(nil)
	server := NewServer(conn, Options{})
	if err := server.applyEncodings(NewClientEncodings(encodings)); err != nil {
		t.Fatalf("applyEncodings: %v", err)
	}
	conn.output.Reset()
	return server, conn
}

func TestWriteJPEGEncodings(t *testing.T) {
	t.Run("plain JPEG", func(t *testing.T) {
		server, conn := newEncodedServer(t, EncodingJPEG, -23, EncodingTight)
		if err := server.WriteJPEG([]byte{0xFF, 0xD8, 0x00}); err != nil {
			t.Fatalf("WriteJPEG: %v", err)
		}
		output := conn.output.Bytes()
		if len(output) != 16+3 {
			t.Fatalf("output length = %d", len(output))
		}
		if got := int32(binary.BigEndian.Uint32(output[12:])); got != EncodingJPEG {
			t.Fatalf("encoding = %d", got)
		}
	})
	t.Run("Tight JPEG", func(t *testing.T) {
		server, conn := newEncodedServer(t, EncodingTight, -32)
		data := bytes.Repeat([]byte{0xAA}, 200)
		if err := server.WriteJPEG(data); err != nil {
			t.Fatalf("WriteJPEG: %v", err)
		}
		output := conn.output.Bytes()
		if got := int32(binary.BigEndian.Uint32(output[12:])); got != EncodingTight {
			t.Fatalf("encoding = %d", got)
		}
		if len(output) < 17 {
			t.Fatal("missing Tight length")
		}
		if output[16] != 0x9F || output[17] != 0xC8 || output[18] != 0x01 {
			t.Fatalf("tight length = %x", output[16:19])
		}
	})
	t.Run("no encoding", func(t *testing.T) {
		server, _ := newEncodedServer(t, 0)
		if err := server.WriteJPEG([]byte{0xFF, 0xD8}); err == nil {
			t.Fatal("WriteJPEG succeeded without JPEG/Tight")
		}
	})
}

func TestWriteH264(t *testing.T) {
	server, conn := newEncodedServer(t, EncodingH264, EncodingTight, -32)
	if err := server.WriteH264([]byte{0, 0, 0, 1, 0x67}, true); err != nil {
		t.Fatalf("WriteH264: %v", err)
	}
	output := conn.output.Bytes()
	if len(output) != 16+8+5 {
		t.Fatalf("output length = %d", len(output))
	}
	if got := int32(binary.BigEndian.Uint32(output[12:])); got != EncodingH264 {
		t.Fatalf("encoding = %d", got)
	}
	if got := binary.BigEndian.Uint32(output[16:]); got != 5 {
		t.Fatalf("length = %d", got)
	}
	if got := binary.BigEndian.Uint32(output[20:]); got != 1 {
		t.Fatalf("reset = %d", got)
	}
}

func TestWritePseudoEncodings(t *testing.T) {
	server, conn := newEncodedServer(t,
		EncodingTight, -32, EncodingResize, EncodingRename, EncodingLEDs,
	)
	if err := server.WriteResize(1024, 768); err != nil {
		t.Fatalf("WriteResize: %v", err)
	}
	if width, height := server.Size(); width != 1024 || height != 768 {
		t.Fatalf("size = %dx%d", width, height)
	}
	if err := server.WriteRename("host | PiKVM"); err != nil {
		t.Fatalf("WriteRename: %v", err)
	}
	if err := server.WriteLEDs(true, false, true); err != nil {
		t.Fatalf("WriteLEDs: %v", err)
	}
	output := conn.output.Bytes()
	// Resize.
	if got := int32(binary.BigEndian.Uint32(output[12:])); got != EncodingResize {
		t.Fatalf("resize encoding = %d", got)
	}
	pos := 16
	// Rename.
	if got := int32(binary.BigEndian.Uint32(output[pos+12:])); got != EncodingRename {
		t.Fatalf("rename encoding = %d", got)
	}
	pos += 16
	length := int(binary.BigEndian.Uint32(output[pos:]))
	pos += 4
	if got := string(output[pos : pos+length]); got != "host | PiKVM" {
		t.Fatalf("name = %q", got)
	}
	pos += length
	// LEDs.
	if got := int32(binary.BigEndian.Uint32(output[pos+12:])); got != EncodingLEDs {
		t.Fatalf("leds encoding = %d", got)
	}
	if state := output[pos+16]; state != 0b110 {
		t.Fatalf("leds state = %04b", state)
	}
}
