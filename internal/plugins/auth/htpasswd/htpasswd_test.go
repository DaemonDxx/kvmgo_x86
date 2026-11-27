package htpasswd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
)

func TestVerifyPasswordCryptSchemes(t *testing.T) {
	tests := []struct {
		name   string
		hash   string
		passwd string
	}{
		{
			name:   "sha512-crypt",
			hash:   "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1",
			passwd: "Hello world!",
		},
		{
			name:   "sha256-crypt",
			hash:   "$5$saltstring$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5",
			passwd: "Hello world!",
		},
		{
			name:   "apr1-md5",
			hash:   "$apr1$12345678$/DpfgRGBHG8N0cbkmw0Fk/",
			passwd: "Lorem ipsum dolor sit amet",
		},
		{
			name:   "md5-crypt",
			hash:   "$1$12345678$Suzx8CrBlkNJwVHHHv5tZ.",
			passwd: "Lorem ipsum dolor sit amet",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if !VerifyPassword(test.hash, test.passwd) {
				t.Fatalf("VerifyPassword(%q, %q) = false, want true", test.hash, test.passwd)
			}
			if VerifyPassword(test.hash, test.passwd+"x") {
				t.Fatalf("VerifyPassword(%q, wrong) = true, want false", test.hash)
			}
		})
	}
}

func TestVerifyPasswordLDAPSalted(t *testing.T) {
	hash := FormatSSHA512("hunter2", []byte("salt1234"))
	if !VerifyPassword(hash, "hunter2") {
		t.Fatal("SSHA512 password should verify")
	}
	if VerifyPassword(hash, "hunter3") {
		t.Fatal("wrong SSHA512 password should not verify")
	}

	hash256 := FormatSSHA256("hunter2", []byte("salt"))
	if !VerifyPassword(hash256, "hunter2") {
		t.Fatal("SSHA256 password should verify")
	}
	if VerifyPassword("{SSHA512}not-base64!", "hunter2") {
		t.Fatal("malformed hash should not verify")
	}
}

func TestVerifyPasswordPlaintext(t *testing.T) {
	// passlib's htpasswd context falls back to the "plaintext" scheme.
	if !VerifyPassword("foo", "foo") {
		t.Fatal("plaintext password should verify")
	}
	if VerifyPassword("foo", "bar") {
		t.Fatal("wrong plaintext password should not verify")
	}
	if !VerifyPassword("", "") {
		t.Fatal("empty plaintext password should verify (passlib behavior)")
	}
	// Legacy DES-crypt hashes are not supported and must not match literally.
	if VerifyPassword("abJnggxhB/yWI", "password") {
		t.Fatal("DES-crypt hash must not verify")
	}
}

func TestCheckPasswordFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "htpasswd")
	content := "# comment\n\nadmin:" + FormatSSHA512("secret", []byte("abcdefgh")) + "\n" +
		"other:$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	if ok, err := CheckPassword(path, "admin", "secret"); err != nil || !ok {
		t.Fatalf("admin check = %v, %v", ok, err)
	}
	if ok, err := CheckPassword(path, "admin", "wrong"); err != nil || ok {
		t.Fatalf("admin wrong check = %v, %v", ok, err)
	}
	if ok, err := CheckPassword(path, "other", "Hello world!"); err != nil || !ok {
		t.Fatalf("other check = %v, %v", ok, err)
	}
	if ok, err := CheckPassword(path, "missing", "secret"); err != nil || ok {
		t.Fatalf("missing check = %v, %v", ok, err)
	}
	if _, err := CheckPassword(filepath.Join(dir, "missing"), "admin", "secret"); err == nil {
		t.Fatal("missing file should return an error")
	}
}

func TestPluginOptionsDefault(t *testing.T) {
	option, ok := PluginOptions()["file"].(config.Option)
	if !ok {
		t.Fatal("file option must be config.Option")
	}
	if option.Default != "/etc/kvmd/htpasswd" {
		t.Fatalf("file default = %v", option.Default)
	}
}
