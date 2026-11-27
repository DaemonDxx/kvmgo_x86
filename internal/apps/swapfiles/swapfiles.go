// Package swapfiles implements the atomic file exchange helper.
package swapfiles

import (
	"fmt"
	"os"
)

func Run(args []string) int {
	if len(args) != 2 {
		fmt.Fprintf(os.Stderr, "Usage: %s <file1> <file2>\n", os.Args[0])
		return 1
	}
	if err := exchange(args[0], args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", os.Args[0], err)
		return 1
	}
	return 0
}
