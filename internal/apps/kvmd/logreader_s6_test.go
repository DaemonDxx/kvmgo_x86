package kvmd

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testS6Stamp = "2006-01-02 15:04:05.000000000"

func TestLogAPIS6History(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("@400000000000000100000000.s",
		now.Add(-time.Hour).Format(testS6Stamp)+"  kvmd.service old entry\n"+
			now.Add(-time.Minute).Format(testS6Stamp)+"  kvmd-vnc.service saved entry\n")
	write("current", "invalid line\n"+now.Format(testS6Stamp)+"  kvmd-media.service live entry  \n")
	write("lock", now.Format(testS6Stamp)+"  wrong.service not a log file\n")
	app := newLogTestApp(&LogReader{s6Dir: dir})
	rec := logTestRequest(t, app, "/log?seek=300")
	want := "[" + now.Add(-time.Minute).Format("2006-01-02 15:04:05") + " kvmd-vnc.service] --- saved entry\r\n" +
		"[" + now.Format("2006-01-02 15:04:05") + " kvmd-media.service] --- live entry\r\n"
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/plain" || rec.Body.String() != want {
		t.Fatalf("status=%d, content type=%q, body=%q, want %q", rec.Code,
			rec.Header().Get("Content-Type"), rec.Body.String(), want)
	}
}

func TestS6LogFollowAcrossRotation(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "current")
	stamp := time.Now().Format(testS6Stamp) + "  kvmd.service "
	appendTo := func(path, text string) {
		t.Helper()
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.WriteString(text)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("write error %v, close error %v", err, closeErr)
		}
	}

	appendTo(current, stamp+"first\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	records, err := pollS6Log(ctx, dir, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(message string) {
		t.Helper()
		select {
		case record, ok := <-records:
			if !ok || record.Msg != message || record.Service != "kvmd.service" {
				t.Fatalf("got %#v (open=%v), want %q", record, ok, message)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %q", message)
		}
	}
	expect("first")

	appendTo(current, stamp+"second\n")
	archive := filepath.Join(dir, "@400000000000000100000000.s")
	if err := os.Rename(current, archive); err != nil {
		t.Fatal(err)
	}
	appendTo(current, stamp+"last incomplete")
	expect("second")
	appendTo(current, " line\n")
	expect("last incomplete line")

	cancel()
	select {
	case record, ok := <-records:
		if ok {
			t.Fatalf("follow replayed a record: %#v", record)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("follow didn't stop when the client disconnected")
	}
}

func TestS6LogFileMissing(t *testing.T) {
	_, err := pollS6Log(t.Context(), filepath.Join(t.TempDir(), "missing"), 0, false)
	if err == nil || !strings.Contains(err.Error(), "open s6 log directory") {
		t.Fatalf("expected error opening directory, got %v", err)
	}
}
