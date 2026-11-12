package memsink

// LongDoubleBytes returns the platform C long double encoding of v.
func LongDoubleBytes(v float64) [16]byte {
	var out [16]byte
	EncodeLongDouble(out[:], v)
	return out
}
