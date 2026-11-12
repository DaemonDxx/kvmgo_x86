//go:build !linux || !arm64

package memsink

// EncodeLongDouble writes the C long double representation used by ustreamer
// on this platform. Non-arm64 Linux and all non-Linux builds use x87 80-bit
// extended precision.
func EncodeLongDouble(dst []byte, v float64) { encodeX87(dst, v) }

// DecodeLongDouble reads the C long double representation used by ustreamer
// on this platform.
func DecodeLongDouble(src []byte) float64 { return decodeX87(src) }
