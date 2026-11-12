package vnc

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestMakeDESKey(t *testing.T) {
	tests := []struct {
		passwd string
		want   string
	}{
		{"admin", "8626b69676000000"},
		{"password", "0e86ceceeef64e26"},
		{"", "0000000000000000"},
	}
	for _, test := range tests {
		key := makeDESKey([]byte(test.passwd))
		if got := hex.EncodeToString(key[:]); got != test.want {
			t.Fatalf("makeDESKey(%q) = %s, want %s", test.passwd, got, test.want)
		}
	}
}

func TestEncryptChallengeGolden(t *testing.T) {
	challenge := make([]byte, 16)
	for i := range challenge {
		challenge[i] = byte(i)
	}
	want := "bf9f5ba1fe6211a838130c8776399dca"
	got := hex.EncodeToString(encryptChallenge(challenge, []byte("admin")))
	if got != want {
		t.Fatalf("encryptChallenge = %s, want %s", got, want)
	}
}

func TestCheckVNCAuth(t *testing.T) {
	challenge := []byte("0123456789abcdef")
	response := encryptChallenge(challenge, []byte("secret"))
	passwords := [][]byte{[]byte("wrong"), []byte("secret")}
	if !checkVNCAuth(passwords, challenge, response) {
		t.Fatal("checkVNCAuth rejected a valid password")
	}
	if checkVNCAuth(passwords, challenge, []byte("0123456789abcdef")) {
		t.Fatal("checkVNCAuth accepted an invalid response")
	}
	if checkVNCAuth(passwords, []byte("short"), response) {
		t.Fatal("checkVNCAuth accepted a short challenge")
	}
}

func TestReadVNCPasswords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vncpasswd")
	content := "# comment\n\nadmin\nlegacy -> old note\n  spaced  \n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	passwords, err := readVNCPasswords(path)
	if err != nil {
		t.Fatalf("readVNCPasswords: %v", err)
	}
	want := []string{"admin", "legacy", "  spaced  "}
	if len(passwords) != len(want) {
		t.Fatalf("passwords = %q", passwords)
	}
	for i := range want {
		if string(passwords[i]) != want[i] {
			t.Fatalf("passwords = %q, want %q", passwords, want)
		}
	}
}

func TestVNCAuthFunc(t *testing.T) {
	check, err := vncAuthFunc(false, "/nonexistent")
	if err != nil || check != nil {
		t.Fatalf("disabled VNCAuth = %v, %v", check, err)
	}

	path := filepath.Join(t.TempDir(), "vncpasswd")
	if err := os.WriteFile(path, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check, err = vncAuthFunc(true, path)
	if err != nil {
		t.Fatalf("vncAuthFunc: %v", err)
	}
	if check == nil {
		t.Fatal("VNCAuth callback is nil")
	}
	challenge := []byte("0123456789abcdef")
	response := encryptChallenge(challenge, []byte("secret"))
	allow, err := check(challenge, response)
	if err != nil || !allow {
		t.Fatalf("VNCAuth check = %v, %v", allow, err)
	}
	allow, err = check(challenge, []byte("fedcba9876543210"))
	if err != nil || allow {
		t.Fatalf("VNCAuth wrong password = %v, %v", allow, err)
	}
}
