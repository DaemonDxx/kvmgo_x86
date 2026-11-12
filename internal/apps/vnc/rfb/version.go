// Package rfb implements the server side of the Remote Framebuffer protocol
// used by VNC. It is a Go port of kvmd/apps/vnc/rfb.
package rfb

import (
	"fmt"
	"strings"
)

// ServerVersion is the version banner sent by the server before the client
// announces its own protocol version.
const ServerVersion = "RFB 003.008\n"

// Version is the effective RFB protocol version. The bogus 3.5 is treated as
// 3.3, as required by the protocol and by the Python implementation.
type Version int

const (
	VersionUnknown Version = 0
	Version33      Version = 3
	Version37      Version = 7
	Version38      Version = 8
)

// String returns the protocol version in "3.x" form.
func (v Version) String() string {
	switch v {
	case Version33:
		return "3.3"
	case Version37:
		return "3.7"
	case Version38:
		return "3.8"
	default:
		return "unknown"
	}
}

// AtLeast reports whether v is newer than or equal to other.
func (v Version) AtLeast(other Version) bool { return v >= other }

// ParseVersion validates a 12-byte client version string and returns the
// effective protocol version. "RFB 003.005\n" is mapped to 3.3.
func ParseVersion(text string) (Version, error) {
	if len(text) != 12 ||
		!strings.HasPrefix(text, "RFB 003.00") ||
		!strings.HasSuffix(text, "\n") {
		return VersionUnknown, fmt.Errorf("invalid version response %q", text)
	}
	switch text[10] {
	case '3':
		return Version33, nil
	case '5':
		// Some clients wrongly report 3.5; it has to be interpreted as 3.3.
		return Version33, nil
	case '7':
		return Version37, nil
	case '8':
		return Version38, nil
	default:
		return VersionUnknown, fmt.Errorf("unsupported RFB version %q", text)
	}
}
