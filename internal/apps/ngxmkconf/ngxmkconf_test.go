package ngxmkconf

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMakoCompatibility(t *testing.T) {
	if out, err := exec.Command("python3", "-c", "import mako").CombinedOutput(); err != nil {
		t.Skipf("Python 3 with Mako is required: %v %s", err, out)
	}

	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.yaml")
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(contents)
	}
	write(mainPath, `kvmd:
  hid: {type: ch9329}
  atx: {type: disabled}
  msd: {type: disabled}
nginx:
  http: {ipv4: 127.0.0.1, ipv6: '::1', port: 8080}
  https: {ipv4: 127.0.0.2, ipv6: '::2'}
`)
	overridePath := filepath.Join(dir, "override.yaml")
	args := []string{"--main-config", mainPath, "--legacy-auth-config", filepath.Join(dir, "auth.yaml"),
		"--override-dir", filepath.Join(dir, "override.d"), "--override-config", overridePath}
	output := filepath.Join(dir, "nginx.conf")
	stock := filepath.Join("..", "..", "..", "third_party", "pikvm-v4.234", "configs", "nginx", "nginx.conf.mako")

	for _, tc := range []struct {
		name     string
		enabled  bool
		port     int
		redirect string
	}{
		{"http", false, 443, ""},
		{"https", true, 443, "https://$host$request_uri"},
		{"https-custom-port", true, 8443, "https://$host:8443$request_uri"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(overridePath, fmt.Sprintf("nginx:\n  https: {enabled: %t, port: %d}\n", tc.enabled, tc.port))
			var stdout, stderr bytes.Buffer
			if code := run(append(args, stock, output, "--print"), nil, &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, &stderr)
			}
			contents := read(output)
			if stdout.String() != contents+"\n" || !strings.Contains(contents, "listen 127.0.0.1:8080;") {
				t.Fatal("unexpected HTTP listener or --print output")
			}
			if strings.Contains(contents, "return 301") != tc.enabled {
				t.Fatal("unexpected redirect state")
			}
			if tc.enabled && (!strings.Contains(contents, "return 301 "+tc.redirect+";") ||
				!strings.Contains(contents, fmt.Sprintf("listen 127.0.0.2:%d ssl;", tc.port))) {
				t.Fatal("unexpected HTTPS listener or redirect URL")
			}
		})
	}

	custom := filepath.Join(dir, "custom.mako")
	write(custom, "<%! import math %>\n<% suffix = input() %>\n% for port in (http_port, https_port):\n${port}:${int(math.sqrt(81))}:${suffix}\n% endfor\n")
	target := filepath.Join(dir, "target.conf")
	write(target, "previous config")
	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, output); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run(append(args, custom, output), strings.NewReader("test\n"), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	want := "\n\n8080:9:test\n8443:9:test\n"
	if got := read(output); got != want || read(target) != "previous config" || stdout.Len() != 0 {
		t.Fatalf("unexpected custom render %q or output side effects", got)
	}

	write(custom, "${1/0}")
	if code := run(append(args, custom, output), nil, &stdout, &stderr); code == 0 ||
		!strings.Contains(stderr.String(), "ZeroDivisionError") || read(output) != want {
		t.Fatal("a render error did not preserve the previous config or report the failure")
	}
}
