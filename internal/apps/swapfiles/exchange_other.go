//go:build !linux

package swapfiles

import "fmt"

func exchange(a, b string) error { return fmt.Errorf("atomic file exchange requires Linux renameat2") }
