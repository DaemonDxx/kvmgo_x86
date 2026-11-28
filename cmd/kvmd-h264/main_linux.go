//go:build linux

// Command kvmd-h264 encodes uStreamer's JPEG frames for the H.264 memsink.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pikvm/pikvmgo/internal/ustreamer"
	"github.com/pikvm/pikvmgo/internal/ustreamer/memsink"
)

type encoderConfig struct {
	width, height     int
	fps, bitrate, gop int
}

func main() {
	defaultDevice := os.Getenv("VAAPI_DEVICE_PATH")
	if defaultDevice == "" {
		defaultDevice = "/dev/dri/renderD128"
	}
	device := flag.String("device", defaultDevice, "VAAPI render node")
	jpeg := flag.String("jpeg-sink", "kvmd::ustreamer::jpeg", "JPEG input memsink")
	h264 := flag.String("h264-sink", "kvmd::ffmpeg::h264", "H.264 output memsink")
	resolution := flag.String("resolution", "1920x1080", "H.264 output resolution")
	fps := flag.Int("fps", 30, "H.264 output frame rate")
	bitrate := flag.Int("bitrate", 4000, "target bitrate in kbit/s")
	gop := flag.Int("gop", 30, "maximum interval between IDRs in frames")
	flag.Parse()

	w, h, ok := strings.Cut(*resolution, "x")
	width, widthErr := strconv.Atoi(w)
	height, heightErr := strconv.Atoi(h)
	if !ok || widthErr != nil || heightErr != nil || width <= 0 || height <= 0 || width%2 != 0 || height%2 != 0 {
		log.Fatalf("invalid H.264 resolution %q (expected even width and height)", *resolution)
	}
	if *fps < 1 || *fps > 120 || *bitrate < 25 || *bitrate > 20000 || *gop < 1 || *gop > 60 {
		log.Fatal("invalid H.264 encoding parameters")
	}
	cfg := encoderConfig{width: width, height: height, fps: *fps, bitrate: *bitrate, gop: *gop}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *device, *jpeg, *h264, cfg); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, device, jpeg, h264 string, cfg encoderConfig) error {
	input, err := memsink.Open(memsink.Options{
		Obj:         jpeg,
		LockTimeout: 10 * time.Millisecond,
		WaitTimeout: 8 * time.Millisecond,
	})
	if err != nil {
		return err
	}
	defer input.Close()

	sink, err := memsink.Create(h264)
	if err != nil {
		return err
	}
	defer sink.Close()

	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// One tee output describes each encoded packet while the other carries
	// its bytes. Publishing can start as soon as the packet is encoded.
	cmd := exec.CommandContext(childCtx, "/usr/bin/ffmpeg",
		"-nostdin", "-hide_banner", "-loglevel", "error", "-vaapi_device", device,
		"-f", "image2pipe", "-framerate", strconv.Itoa(cfg.fps),
		"-probesize", "32", "-analyzeduration", "1", "-c:v", "mjpeg", "-i", "pipe:0",
		"-map", "0:v:0", "-vf", fmt.Sprintf("scale=%d:%d:out_range=tv,format=nv12,hwupload", cfg.width, cfg.height),
		"-c:v", "h264_vaapi", "-async_depth", "1", "-b:v", fmt.Sprintf("%dk", cfg.bitrate), "-bf", "0", "-g", strconv.Itoa(cfg.gop),
		"-f", "tee", "[f=framecrc:flush_packets=1]pipe:3|[f=h264:flush_packets=1]pipe:1",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	packetInfo, childInfo, err := os.Pipe()
	if err != nil {
		return err
	}
	defer packetInfo.Close()
	defer childInfo.Close()
	cmd.ExtraFiles = []*os.File{childInfo}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = childInfo.Close()

	metadata := make(chan memsink.Frame, 16)
	feeder := make(chan error, 1)
	go func() {
		defer stdin.Close()
		err := sendJPEG(childCtx, input, stdin, metadata, cfg.fps)
		feeder <- err
		if err != nil {
			cancel()
		}
	}()
	readErr := publishPackets(childCtx, packetInfo, stdout, metadata, sink, cfg)
	cancel()
	waitErr := cmd.Wait()
	if err := <-feeder; err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("feed MJPEG to FFmpeg: %w", err)
	}
	if readErr != nil {
		return fmt.Errorf("read H.264 packets: %w", readErr)
	}
	if waitErr != nil {
		return fmt.Errorf("FFmpeg stopped: %w", waitErr)
	}
	return errors.New("FFmpeg output ended")
}

func sendJPEG(ctx context.Context, input *memsink.Sink, output io.Writer, metadata chan<- memsink.Frame, fps int) error {
	clock := time.NewTicker(time.Second / time.Duration(fps))
	defer clock.Stop()

	var lastFrame *memsink.Frame
	lastUpdated := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-clock.C:
		}

		frame, err := input.WaitFrame(false)
		if err == nil {
			if err := ustreamer.CheckFormat(ustreamer.FormatJPEG, frame.Format); err != nil {
				return err
			}
			lastFrame, lastUpdated = frame, time.Now()
		} else if !errors.Is(err, memsink.ErrNoData) {
			return err
		}
		if time.Since(lastUpdated) > 5*time.Second {
			return errors.New("JPEG memsink stopped publishing frames")
		}
		if lastFrame == nil {
			continue
		}

		// Repeat the last JPEG at the encoder cadence when uStreamer skips
		// static frames, so the next IDR is available within one GOP.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case metadata <- memsink.Frame{
			Online:      lastFrame.Online,
			GrabBeginTS: lastFrame.GrabBeginTS,
			GrabEndTS:   lastFrame.GrabEndTS,
		}:
		}
		if _, err := output.Write(lastFrame.Data); err != nil {
			return err
		}
	}
}
