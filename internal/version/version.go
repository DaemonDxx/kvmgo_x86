// Package version holds the KVMD version string.
package version

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is the KVMD version being reimplemented.
const Version = "4.234"

// Parts returns the major and minor version components.
func Parts() (int, int, error) {
	parts := strings.Split(Version, ".")
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("invalid version %q", Version)
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, err
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, err
	}
	return major, minor, nil
}
