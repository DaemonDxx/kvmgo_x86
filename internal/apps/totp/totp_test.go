package totp

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTOTPConfig(t *testing.T, secretPath string) string {
	t.Helper()
	dir := t.TempDir()
	main := filepath.Join(dir, "main.yaml")
	content := fmt.Sprintf(`kvmd:
    hid:
        type: otg
    atx:
        type: disabled
    msd:
        type: disabled
    auth:
        totp:
            secret:
                file: %s
`, secretPath)
	if err := os.WriteFile(main, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return main
}

func runTOTP(t *testing.T, main string, args ...string) (int, string, string) {
	t.Helper()
	base := []string{
		"--main-config", main,
		"--legacy-auth-config", filepath.Join(t.TempDir(), "missing-auth.yaml"),
		"--override-dir", filepath.Join(t.TempDir(), "missing.d"),
		"--override-config", filepath.Join(t.TempDir(), "missing.yaml"),
	}
	args = append(base, args...)
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestTOTPCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "totp.secret")
	main := writeTOTPConfig(t, path)

	code, stdout, stderr := runTOTP(t, main, "init", "-n", "pve")
	if code != 0 {
		t.Fatalf("init failed: code=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "Secret: ") || !strings.Contains(stdout, "URI: otpauth://totp/") {
		t.Fatalf("unexpected init output:\n%s", stdout)
	}
	secret, err := readSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(secret) != 32 {
		t.Fatalf("secret length = %d, want 32", len(secret))
	}

	code, stdout, stderr = runTOTP(t, main, "show", "-n", "pve")
	if code != 0 {
		t.Fatalf("show failed: code=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, secret) {
		t.Fatalf("show output does not contain the secret:\n%s", stdout)
	}

	code, stdout, stderr = runTOTP(t, main, "del")
	if code != 0 {
		t.Fatalf("del failed: code=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "TOTP is disabled now") {
		t.Fatalf("unexpected del output: %q", stdout)
	}
	secret, err = readSecret(path)
	if err != nil || secret != "" {
		t.Fatalf("secret after del = %q, err=%v", secret, err)
	}
}

func TestTOTPInitExistingSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "totp.secret")
	if err := os.WriteFile(path, []byte("EXISTINGSECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	main := writeTOTPConfig(t, path)

	if code, _, _ := runTOTP(t, main, "init"); code == 0 {
		t.Fatal("init without --force must fail when a secret exists")
	}
	if code, _, stderr := runTOTP(t, main, "init", "-f"); code != 0 {
		t.Fatalf("init --force failed: %s", stderr)
	}
}
