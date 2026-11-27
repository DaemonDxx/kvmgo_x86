//go:build linux

package swapfiles

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExchange(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.WriteFile(a, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", b); err != nil {
		t.Fatal(err)
	}
	beforeA, _ := os.Lstat(a)
	beforeB, _ := os.Lstat(b)
	if err := exchange(a, b); err != nil {
		t.Fatal(err)
	}
	afterA, _ := os.Lstat(a)
	afterB, _ := os.Lstat(b)
	if !os.SameFile(beforeA, afterB) || !os.SameFile(beforeB, afterA) {
		t.Fatal("inodes were not exchanged")
	}
	if err := exchange(a, filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing path succeeded")
	}
	final, _ := os.Lstat(a)
	if !os.SameFile(afterA, final) {
		t.Fatal("failed exchange changed path")
	}
}
