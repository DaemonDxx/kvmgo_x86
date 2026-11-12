package ustreamer

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGetStateAndSnapshot(t *testing.T) {
	sock, stop := startUStreamer(t)
	defer stop()

	client := NewClient(Options{UnixPath: sock, Timeout: 3 * time.Second})
	defer client.Close()

	state, err := client.GetState(context.Background())
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	if state["width"] != float64(640) {
		t.Fatalf("unexpected state: %#v", state)
	}

	snapshot, err := client.TakeSnapshot(context.Background(), 2*time.Second)
	if err != nil {
		t.Fatalf("TakeSnapshot: %v", err)
	}
	if !snapshot.Online || snapshot.Width != 640 || snapshot.Height != 480 {
		t.Fatalf("unexpected snapshot: %#v", snapshot)
	}
	if string(snapshot.Data) != "JPEGDATA" {
		t.Fatalf("unexpected snapshot data: %q", snapshot.Data)
	}
}

func TestStream(t *testing.T) {
	sock, stop := startUStreamer(t)
	defer stop()

	client := NewClient(Options{UnixPath: sock, Timeout: 3 * time.Second})
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := client.Reading(ctx)
	if err != nil {
		t.Fatalf("Reading: %v", err)
	}
	defer stream.Close()

	frame, err := stream.ReadFrame(false)
	if err != nil {
		t.Fatalf("ReadFrame(1): %v", err)
	}
	if !frame.Online || frame.Width != 640 || frame.Height != 480 || string(frame.Data) != "JPEG1" {
		t.Fatalf("unexpected frame 1: %#v", frame)
	}
	frame, err = stream.ReadFrame(true)
	if err != nil {
		t.Fatalf("ReadFrame(2): %v", err)
	}
	if string(frame.Data) != "JPEG2" {
		t.Fatalf("unexpected frame 2: %#v", frame)
	}

	_, err = stream.ReadFrame(false)
	var temp *StreamerTempError
	if !errors.As(err, &temp) || !strings.Contains(err.Error(), "EOF") {
		t.Fatalf("ReadFrame(EOF) = %v, want StreamerTempError", err)
	}
}

func TestFormatHelpers(t *testing.T) {
	if err := CheckFormat(FormatJPEG, FormatMJPEG); err != nil {
		t.Fatalf("CheckFormat(MJPEG->JPEG): %v", err)
	}
	if err := CheckFormat(FormatH264, FormatJPEG); err == nil {
		t.Fatalf("CheckFormat(H264, JPEG) unexpectedly succeeded")
	}
	if IsDiff(FormatJPEG) || !IsDiff(FormatH264) {
		t.Fatalf("IsDiff is wrong")
	}
	if FormatName(FormatJPEG) != "jpeg" || FormatName(FormatH264) != "h264" {
		t.Fatalf("FormatName is wrong")
	}
}

func startUStreamer(t *testing.T) (string, func()) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "ustreamer.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/state", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"result":{"width":640,"height":480,"online":true}}`)
	})
	mux.HandleFunc("/snapshot", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-UStreamer-Online", "true")
		w.Header().Set("X-UStreamer-Width", "640")
		w.Header().Set("X-UStreamer-Height", "480")
		_, _ = io.WriteString(w, "JPEGDATA")
	})
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("extra_headers") != "1" {
			http.Error(w, "missing extra_headers", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", `multipart/x-mixed-replace; boundary="frame"`)
		writer := multipart.NewWriter(w)
		_ = writer.SetBoundary("frame")
		defer func() { _ = writer.Close() }()
		for _, data := range []string{"JPEG1", "JPEG2"} {
			header := textproto.MIMEHeader{}
			header.Set("Content-Type", "image/jpeg")
			header.Set("X-UStreamer-Online", "true")
			header.Set("X-UStreamer-Width", "640")
			header.Set("X-UStreamer-Height", "480")
			part, err := writer.CreatePart(header)
			if err != nil {
				return
			}
			_, _ = io.WriteString(part, data)
		}
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	return sock, func() { _ = srv.Close() }
}
