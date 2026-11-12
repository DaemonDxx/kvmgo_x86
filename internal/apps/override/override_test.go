package override

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
)

func writeMain(t *testing.T, dir string) string {
	t.Helper()
	main := filepath.Join(dir, "main.yaml")
	content := []byte(`kvmd:
    hid:
        type: otg
    atx:
        type: disabled
    msd:
        type: disabled
`)
	if err := os.WriteFile(main, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return main
}

func runOverride(t *testing.T, main, override string, args ...string) (int, string, string) {
	t.Helper()
	base := []string{
		"--main-config", main,
		"--legacy-auth-config", filepath.Join(t.TempDir(), "missing-auth.yaml"),
		"--override-dir", filepath.Join(t.TempDir(), "missing.d"),
		"--override-config", override,
	}
	args = append(base, args...)
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestOverrideWritesAndValidates(t *testing.T) {
	dir := t.TempDir()
	main := writeMain(t, dir)
	overridePath := filepath.Join(dir, "override.yaml")
	initial := "# keep this comment\nkvmd:\n    auth:\n        # auth comment\n        enabled: false\n"
	if err := os.WriteFile(overridePath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runOverride(t, main, overridePath,
		"-s", "kvmd/auth/enabled=true", "kvmd/hid/type=ch9329")
	if code != 0 {
		t.Fatalf("override failed: code=%d stderr=%s", code, stderr)
	}

	data, err := os.ReadFile(overridePath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# keep this comment") || !strings.Contains(text, "# auth comment") {
		t.Fatalf("comments were not preserved:\n%s", text)
	}
	doc, err := config.LoadFile(overridePath)
	if err != nil {
		t.Fatal(err)
	}
	kvmd := doc["kvmd"].(map[string]any)
	auth := kvmd["auth"].(map[string]any)
	if auth["enabled"] != true {
		t.Fatalf("auth.enabled = %#v, want true", auth["enabled"])
	}
	hid := kvmd["hid"].(map[string]any)
	if hid["type"] != "ch9329" {
		t.Fatalf("hid.type = %#v, want ch9329", hid["type"])
	}
}

func TestOverrideInvalidValueDoesNotChangeFile(t *testing.T) {
	dir := t.TempDir()
	main := writeMain(t, dir)
	overridePath := filepath.Join(dir, "override.yaml")
	initial := "kvmd:\n    auth:\n        enabled: true\n"
	if err := os.WriteFile(overridePath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runOverride(t, main, overridePath, "-s", "kvmd/auth/enabled=maybe")
	if code == 0 {
		t.Fatal("invalid override must fail")
	}
	if !strings.Contains(stderr, "discarded") {
		t.Fatalf("unexpected error: %s", stderr)
	}
	data, err := os.ReadFile(overridePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != initial {
		t.Fatalf("override file was modified on validation error:\n%s", data)
	}
}

func TestBuildRaw(t *testing.T) {
	raw, err := buildRaw([]string{
		"kvmd/server/unix=/run/kvmd/test.sock",
		"kvmd/auth/enabled=true",
		"kvmd/streamer/desired_fps=30",
		"kvmd/info/name=hello world",
	})
	if err != nil {
		t.Fatal(err)
	}
	kvmd := raw["kvmd"].(map[string]any)
	server := kvmd["server"].(map[string]any)
	if server["unix"] != "/run/kvmd/test.sock" {
		t.Fatalf("server.unix = %#v", server["unix"])
	}
	auth := kvmd["auth"].(map[string]any)
	if auth["enabled"] != true {
		t.Fatalf("auth.enabled = %#v", auth["enabled"])
	}
	info := kvmd["info"].(map[string]any)
	if info["name"] != "hello world" {
		t.Fatalf("info.name = %#v", info["name"])
	}

	if _, err := buildRaw([]string{"=value"}); err == nil {
		t.Fatal("empty key must fail")
	}
	if _, err := buildRaw([]string{"kvmd/auth"}); err == nil {
		t.Fatal("missing value must fail")
	}
}
