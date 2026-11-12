package kvmd

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/pikvm/pikvmgo/internal/keyboard"
	"github.com/pikvm/pikvmgo/internal/plugins/hid"
)

func TestPrintUsesKeymap(t *testing.T) {
	gin.SetMode(gin.TestMode)
	keymapsDir := t.TempDir()
	keymapPath := filepath.Join(keymapsDir, "en-us")
	if err := os.WriteFile(keymapPath, []byte("a 0x1e\nA 0x1e shift\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	fake := newFakeHID()
	api := &hidAPI{
		hid:        fake,
		keymapPath: keymapPath,
		logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest("POST", "/hid/print?limit=10", strings.NewReader("aA"))
	if _, err := api.printText(ctx); err != nil {
		t.Fatalf("printText: %v", err)
	}

	want := []hid.KeyEvent{
		{Key: 30, State: true},
		{Key: 30, State: false},
		{Key: keyboard.KeyLeftShift, State: true},
		{Key: 30, State: true},
		{Key: 30, State: false},
		{Key: keyboard.KeyLeftShift, State: false},
	}
	got := fake.keyEvents()
	if len(got) != len(want) {
		t.Fatalf("events = %#v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event %d = %#v, want %#v", i, got[i], want[i])
		}
	}
}

func TestPrintRejectsBadKeymap(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := newFakeHID()
	api := &hidAPI{
		hid:        fake,
		keymapPath: filepath.Join(t.TempDir(), "en-us"),
		logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/hid/print?keymap=../etc/passwd", strings.NewReader("x"))
	if _, err := api.printText(ctx); err == nil {
		t.Fatal("expected a validation error")
	}
	if len(fake.keyEvents()) != 0 {
		t.Fatalf("unexpected key events: %#v", fake.keyEvents())
	}
}
