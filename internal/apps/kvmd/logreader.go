package kvmd

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Record is a single service log entry.
type Record struct {
	DT      time.Time
	Service string
	Msg     string
}

// journalRunner starts journalctl and returns its stdout. It is injectable so
// that tests can avoid a real journald.
type journalRunner func(ctx context.Context, args ...string) (io.ReadCloser, error)

// LogReader reads service logs from journalctl or a container's s6 log directory.
type LogReader struct {
	run   journalRunner
	s6Dir string
}

// NewLogReader builds a LogReader backed by the journalctl command.
func NewLogReader() *LogReader {
	return &LogReader{run: runJournalctl}
}

func newLogReader(run journalRunner) *LogReader {
	return &LogReader{run: run}
}

// LogReaderDisabledError is returned when kvmd.log_reader.enabled is false.
type LogReaderDisabledError struct{}

func (e *LogReaderDisabledError) Error() string { return "LogReader is disabled" }

// ErrorName matches the Python exception class name.
func (e *LogReaderDisabledError) ErrorName() string { return "LogReaderDisabledError" }

// StatusCode reports the HTTP status for the disabled log reader.
func (e *LogReaderDisabledError) StatusCode() int { return 400 }

// PollLog streams service records. When follow is true the returned channel
// stays open until ctx is cancelled or the log source stops.
func (r *LogReader) PollLog(ctx context.Context, seek int, follow bool) (<-chan Record, error) {
	if r.s6Dir != "" {
		return pollS6Log(ctx, r.s6Dir, seek, follow)
	}

	args := []string{
		"--output=json",
		"--priority=debug",
		"--boot",
		"--unit", "kvmd*",
	}
	if seek > 0 {
		args = append(args, "--since", fmt.Sprintf("%d seconds ago", seek))
	}
	if follow {
		args = append(args, "--follow")
	}

	stream, err := r.run(ctx, args...)
	if err != nil {
		return nil, err
	}

	records := make(chan Record)
	go func() {
		defer close(records)
		defer stream.Close()

		scanner := bufio.NewScanner(stream)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			record, ok := parseRecord(scanner.Bytes())
			if !ok {
				continue
			}
			select {
			case records <- record:
			case <-ctx.Done():
				return
			}
		}
		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			slog.Default().Warn("log reader failed", "err", err)
		}
	}()
	return records, nil
}

func runJournalctl(ctx context.Context, args ...string) (io.ReadCloser, error) {
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		return nil, err
	}
	return &cmdReadCloser{ReadCloser: stdout, cmd: cmd}, nil
}

// cmdReadCloser reaps journalctl after its stdout is closed.
type cmdReadCloser struct {
	io.ReadCloser
	cmd *exec.Cmd
}

func (c *cmdReadCloser) Close() error {
	err := c.ReadCloser.Close()
	if waitErr := c.cmd.Wait(); err == nil {
		err = waitErr
	}
	return err
}

type journalEntry struct {
	RealtimeTimestamp string          `json:"__REALTIME_TIMESTAMP"`
	Unit              string          `json:"_SYSTEMD_UNIT"`
	Message           json.RawMessage `json:"MESSAGE"`
}

func parseRecord(line []byte) (Record, bool) {
	var entry journalEntry
	if err := json.Unmarshal(line, &entry); err != nil {
		return Record{}, false
	}
	micros, err := strconv.ParseInt(entry.RealtimeTimestamp, 10, 64)
	if err != nil {
		return Record{}, false
	}
	return Record{
		DT:      time.UnixMicro(micros),
		Service: entry.Unit,
		// Python's str.rstrip() removes all trailing whitespace.
		Msg: strings.TrimRightFunc(decodeJournalMessage(entry.Message), unicode.IsSpace),
	}, true
}

func decodeJournalMessage(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	var data []byte
	if err := json.Unmarshal(raw, &data); err == nil {
		return string(data)
	}
	return ""
}
