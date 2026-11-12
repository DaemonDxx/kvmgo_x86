//go:build linux && arm64

package memsink

// EncodeLongDouble writes the C long double representation used by ustreamer
// on aarch64 Linux, where long double is IEEE 754 binary128.
func EncodeLongDouble(dst []byte, v float64) { encodeQuad(dst, v) }

// DecodeLongDouble reads the C long double representation used by ustreamer
// on aarch64 Linux.
func DecodeLongDouble(src []byte) float64 { return decodeQuad(src) }
