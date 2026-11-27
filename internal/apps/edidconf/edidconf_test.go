package edidconf

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pikvm/pikvmgo/internal/edid"
)

func TestExportImportAndPresets(t *testing.T) {
	presets := filepath.Join("..", "..", "..", "third_party", "pikvm-v4.234", "configs", "kvmd", "edid")
	raw, err := os.ReadFile(filepath.Join(presets, "v3.hex"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "edid.hex")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"--edid", path, "--export-bin", "-"}, strings.NewReader(""), &out, &stderr); code != 0 {
		t.Fatalf("%d %s", code, &stderr)
	}
	if len(out.Bytes()) != 256 || !strings.Contains(stderr.String(), "Manufacturer ID:") {
		t.Fatalf("binary/diagnostics %d %s", out.Len(), &stderr)
	}
	binary := append([]byte(nil), out.Bytes()...)
	out.Reset()
	stderr.Reset()
	if code := run([]string{"--edid", path, "--import", "-", "--set-mfc-id", "ABC"}, bytes.NewReader(binary), &out, &stderr); code != 0 {
		t.Fatalf("%d %s", code, &stderr)
	}
	data, _ := os.ReadFile(path)
	e, err := edid.Parse(data)
	if err != nil || e.Manufacturer() != "ABC" {
		t.Fatalf("import failed %v", err)
	}
	for _, preset := range []string{"v0", "v1", "v2", "v3", "v4mini", "v4plus", "v0.1080p-by-default", "v1.1080p-by-default", "v2.1080p-by-default", "v3.1080p-by-default", "v4mini.no-1920x1200", "v4plus.no-1920x1200"} {
		stderr.Reset()
		if code := run([]string{"--edid", path, "--presets", presets, "--import-preset", preset, "--set-mfc-id", "XYZ"}, nil, &out, &stderr); code != 0 {
			t.Fatalf("%s: %d %s", preset, code, &stderr)
		}
		data, _ = os.ReadFile(path)
		e, err = edid.Parse(data)
		if err != nil || e.Manufacturer() != "XYZ" {
			t.Fatalf("preset override failed %v", err)
		}
	}
	before, _ := os.ReadFile(path)
	for _, args := range [][]string{{"--set-product-id", "65536"}, {"--set-serial", "4294967296"}, {"--import-preset", "../escape"}, {"--set-mfc-id", "!ab"}} {
		if code := run(append([]string{"--edid", path}, args...), nil, &out, &stderr); code == 0 {
			t.Fatalf("invalid command succeeded %v", args)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("invalid command changed EDID")
		}
	}
}

func TestDisplayImportAndApplyOrder(t *testing.T) {
	source := filepath.Join("..", "..", "..", "third_party", "pikvm-v4.234", "configs", "kvmd", "edid", "v3.hex")
	path := filepath.Join(t.TempDir(), "out.hex")
	var events []string
	deps := editorIO{
		findDisplay: func() (string, error) { return source, nil },
		control:     func(w io.Writer, args ...string) error { events = append(events, strings.Join(args, " ")); return nil },
		pause:       func(d time.Duration) { events = append(events, "pause "+d.String()) },
	}
	var out, stderr bytes.Buffer
	code := runEditor([]string{"--edid", path, "--import-display", "--set-mfc-id", "XYZ", "--clear", "--apply", "--device", "/dev/test-video"}, nil, &out, &stderr, deps)
	if code != 0 {
		t.Fatalf("%d %s", code, &stderr)
	}
	want := []string{"--device=/dev/test-video --clear-edid", "pause 1s", "--device=/dev/test-video --set-edid=file=" + path + " --info-edid"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("got %v want %v", events, want)
	}
	data, _ := os.ReadFile(path)
	e, err := edid.Parse(data)
	if err != nil || e.Manufacturer() != "XYZ" {
		t.Fatal("import not saved before apply")
	}
	events = nil
	deps.control = func(io.Writer, ...string) error { return fmt.Errorf("device failure") }
	if code := runEditor([]string{"--edid", path, "--clear", "--apply"}, nil, &out, &stderr, deps); code == 0 {
		t.Fatal("device error ignored")
	}
	if len(events) != 0 {
		t.Fatal("continued after failed clear")
	}
}

func TestFindDisplay(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "gpu-card")
	if err := os.Symlink("../../card2", link); err != nil {
		t.Fatal(err)
	}
	connector := filepath.Join(dir, "card2", "card2-HDMI-A-2")
	if err := os.MkdirAll(connector, 0755); err != nil {
		t.Fatal(err)
	}
	status := filepath.Join(connector, "status")
	if err := os.WriteFile(status, []byte("connected\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := displayPathAt(link, dir)
	if err != nil || path != filepath.Join(connector, "edid") {
		t.Fatalf("%q %v", path, err)
	}
	if err = os.WriteFile(status, []byte("disconnected\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = displayPathAt(link, dir); err == nil {
		t.Fatal("disconnected display accepted")
	}
}
