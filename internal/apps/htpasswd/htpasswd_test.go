package htpasswd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	authhtpasswd "github.com/pikvm/pikvmgo/internal/plugins/auth/htpasswd"
)

func writeConfig(t *testing.T, mainPath, htpasswdPath string) {
	t.Helper()
	content := fmt.Sprintf(`kvmd:
    hid:
        type: otg
    atx:
        type: disabled
    msd:
        type: disabled
    auth:
        internal:
            type: htpasswd
            file: %s
`, htpasswdPath)
	if err := os.WriteFile(mainPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func command(t *testing.T, main, stdin string, args ...string) (int, string, string) {
	t.Helper()
	base := []string{
		"--main-config", main,
		"--legacy-auth-config", filepath.Join(t.TempDir(), "missing-auth.yaml"),
		"--override-dir", filepath.Join(t.TempDir(), "missing.d"),
		"--override-config", filepath.Join(t.TempDir(), "missing.yaml"),
	}
	args = append(base, args...)
	var stdout, stderr bytes.Buffer
	code := run(args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestHtpasswdCommands(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "main.yaml")
	htpasswdPath := filepath.Join(dir, "htpasswd")
	writeConfig(t, main, htpasswdPath)

	code, _, stderr := command(t, main, "secret\n", "add", "-i", "alice", "-q")
	if code != 0 {
		t.Fatalf("add failed: code=%d stderr=%s", code, stderr)
	}
	ok, err := authhtpasswd.CheckPassword(htpasswdPath, "alice", "secret")
	if err != nil || !ok {
		t.Fatalf("added user does not authenticate: ok=%v err=%v", ok, err)
	}

	code, stdout, stderr := command(t, main, "", "list")
	if code != 0 || stdout != "alice\n" {
		t.Fatalf("list = %q, code=%d, stderr=%s", stdout, code, stderr)
	}

	code, _, stderr = command(t, main, "new-secret\n", "set", "-i", "alice")
	if code != 0 {
		t.Fatalf("set failed: code=%d stderr=%s", code, stderr)
	}
	ok, err = authhtpasswd.CheckPassword(htpasswdPath, "alice", "new-secret")
	if err != nil || !ok {
		t.Fatalf("changed password does not authenticate: ok=%v err=%v", ok, err)
	}

	code, _, stderr = command(t, main, "", "del", "alice")
	if code != 0 {
		t.Fatalf("del failed: code=%d stderr=%s", code, stderr)
	}
	ok, err = authhtpasswd.CheckPassword(htpasswdPath, "alice", "new-secret")
	if err != nil || ok {
		t.Fatalf("deleted user still authenticates: ok=%v err=%v", ok, err)
	}
}

func TestHtpasswdValidationAndErrors(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "main.yaml")
	writeConfig(t, main, filepath.Join(dir, "htpasswd"))

	if code, _, _ := command(t, main, "", "add", "-i", "Bad User"); code == 0 {
		t.Fatal("invalid user must fail")
	}
	if code, _, _ := command(t, main, "secret\n", "add", "-i", "bob"); code != 0 {
		t.Fatal("first add failed")
	}
	code, _, stderr := command(t, main, "secret\n", "add", "-i", "bob")
	if code == 0 {
		t.Fatal("duplicate user must fail")
	}
	if !strings.Contains(stderr, "already exists") {
		t.Fatalf("unexpected error: %s", stderr)
	}
}
