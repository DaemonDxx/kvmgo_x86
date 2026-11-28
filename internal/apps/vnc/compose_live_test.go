//go:build live

package vnc

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/vnc/rfb"
	"github.com/pikvm/pikvmgo/internal/plugins/hid/ch9329"
)

func TestLiveComposeVideoAndInput(t *testing.T) {
	liveEnabled(t)
	if os.Getenv("PIKVMGO_LIVE_COMPOSE") != "1" {
		t.Skip("requires the Compose E2E fixtures")
	}

	const hidLog = "/run/kvmd/ch9329.bin"
	pressed := waitForComposeReport(t, hidLog, 0, 0x05) // Browser KeyB.
	released := waitForComposeReport(t, hidLog, pressed, 0)
	t.Log("CH9329 received browser key press and release")

	frame, err := os.ReadFile("/e2e/frame.jpg")
	if err != nil {
		t.Fatal(err)
	}
	session := connectLive(t, liveAuthFromEnv(t))
	updates := waitForLiveVideo(t, session, rfb.EncodingTight, -32, rfb.EncodingResize, rfb.EncodingContUpdates)
	last := updates[len(updates)-1]
	if last.encoding != rfb.EncodingTight || !bytes.Equal(last.data, frame) {
		t.Fatalf("VNC frame did not match the JPEG fixture (encoding %d, %d bytes)", last.encoding, len(last.data))
	}

	writeLiveKey(t, session.conn, 'z', true)
	pressed = waitForComposeReport(t, hidLog, released, 0x1d) // VNC Z.
	writeLiveKey(t, session.conn, 'z', false)
	waitForComposeReport(t, hidLog, pressed, 0)
	t.Log("VNC fixture and CH9329 key press and release passed")
}

// Return the offset just after the matching report so a preceding release
// cannot satisfy the next assertion. The emulator writes complete frames.
func waitForComposeReport(t *testing.T, path string, offset int, usage byte) int {
	t.Helper()
	report := ch9329.MakeFrame([]byte{0, 2, 8, 0, 0, usage, 0, 0, 0, 0, 0})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		journal, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if offset <= len(journal) {
			if index := bytes.Index(journal[offset:], report); index >= 0 {
				return offset + index + len(report)
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("CH9329 keyboard report for usage %#02x missing after byte %d", usage, offset)
	return 0
}
