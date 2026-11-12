package kvmd

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/validators"
)

func TestLogReaderPollLog(t *testing.T) {
	lines := strings.Join([]string{
		`{"__REALTIME_TIMESTAMP":"1700000000123456","_SYSTEMD_UNIT":"kvmd.service","MESSAGE":"hello\r\n"}`,
		`{"__REALTIME_TIMESTAMP":"1700000001000000","_SYSTEMD_UNIT":"kvmd-streamer.service","MESSAGE":"  spaced  "}`,
		`{"__REALTIME_TIMESTAMP":"1700000002000000","_SYSTEMD_UNIT":"kvmd.service","MESSAGE":[104,105]}`,
		`not a json line`,
	}, "\n")

	var gotArgs []string
	reader := newLogReader(func(_ context.Context, args ...string) (io.ReadCloser, error) {
		gotArgs = append([]string(nil), args...)
		return io.NopCloser(strings.NewReader(lines)), nil
	})

	records, err := reader.PollLog(context.Background(), 0, false)
	if err != nil {
		t.Fatalf("PollLog() error: %v", err)
	}

	var got []Record
	for record := range records {
		got = append(got, record)
	}
	if len(got) != 3 {
		t.Fatalf("records = %#v, want 3", got)
	}

	wantDT := time.UnixMicro(1700000000123456)
	if !got[0].DT.Equal(wantDT) {
		t.Fatalf("DT = %v, want %v", got[0].DT, wantDT)
	}
	if got[0].Service != "kvmd.service" || got[0].Msg != "hello" {
		t.Fatalf("record[0] = %#v", got[0])
	}
	if got[1].Service != "kvmd-streamer.service" || got[1].Msg != "  spaced" {
		t.Fatalf("record[1] = %#v", got[1])
	}
	if got[2].Msg != "hi" {
		t.Fatalf("record[2] = %#v", got[2])
	}

	wantArgs := []string{"--output=json", "--priority=debug", "--boot", "--unit", "kvmd*"}
	if strings.Join(gotArgs, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Fatalf("args = %#v, want %#v", gotArgs, wantArgs)
	}
}

func TestLogReaderArgsSeekAndFollow(t *testing.T) {
	var gotArgs []string
	reader := newLogReader(func(_ context.Context, args ...string) (io.ReadCloser, error) {
		gotArgs = append([]string(nil), args...)
		return io.NopCloser(strings.NewReader("")), nil
	})

	records, err := reader.PollLog(context.Background(), 42, true)
	if err != nil {
		t.Fatalf("PollLog() error: %v", err)
	}
	for range records {
	}

	want := []string{
		"--output=json", "--priority=debug", "--boot", "--unit", "kvmd*",
		"--since", "42 seconds ago", "--follow",
	}
	if strings.Join(gotArgs, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("args = %#v, want %#v", gotArgs, want)
	}
}

func TestLogReaderStartError(t *testing.T) {
	wantErr := errors.New("journalctl failed")
	reader := newLogReader(func(_ context.Context, _ ...string) (io.ReadCloser, error) {
		return nil, wantErr
	})

	if _, err := reader.PollLog(context.Background(), 0, false); !errors.Is(err, wantErr) {
		t.Fatalf("PollLog() error = %v, want %v", err, wantErr)
	}
}

func TestLogSeekValidator(t *testing.T) {
	for _, value := range []string{"0", "1", "3600"} {
		parsed, err := validators.LogSeek(value)
		if err != nil {
			t.Fatalf("LogSeek(%q) error: %v", value, err)
		}
		if parsed.(int) < 0 {
			t.Fatalf("LogSeek(%q) = %v", value, parsed)
		}
	}
	for _, value := range []string{"", "nope", "-1", "1.5"} {
		if _, err := validators.LogSeek(value); err == nil {
			t.Fatalf("LogSeek(%q) expected an error", value)
		} else if !strings.Contains(err.Error(), "log seek") {
			t.Fatalf("LogSeek(%q) error = %v", value, err)
		}
	}
}
