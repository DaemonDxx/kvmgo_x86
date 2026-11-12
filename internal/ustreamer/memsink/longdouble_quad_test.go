package memsink

import (
	"bytes"
	"encoding/hex"
	"math"
	"testing"
)

func encodeQuadBytes(v float64) [16]byte {
	var out [16]byte
	encodeQuad(out[:], v)
	return out
}

func TestQuadVectors(t *testing.T) {
	tests := []struct {
		name  string
		value float64
		hex   string
	}{
		{"zero", 0, "00000000000000000000000000000000"},
		{"negative_zero", math.Copysign(0, -1), "00000000000000000000000000000080"},
		{"one", 1, "0000000000000000000000000000ff3f"},
		{"one_and_half", 1.5, "0000000000000000000000000080ff3f"},
		{"negative", -2.75, "000000000000000000000000006000c0"},
		{"fractional", 123456.789, "00000000000000906ce7fbc940e20f40"},
		{"denormal_min", 5e-324, "0000000000000000000000000000cd3b"},
		{"positive_inf", math.Inf(1), "0000000000000000000000000000ff7f"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			want, err := hex.DecodeString(tc.hex)
			if err != nil || len(want) != 16 {
				t.Fatalf("bad hex %q: %v", tc.hex, err)
			}
			got := encodeQuadBytes(tc.value)
			if !bytes.Equal(got[:], want) {
				t.Fatalf("encodeQuad(%v) = %x, want %x", tc.value, got, want)
			}
			back := decodeQuad(want)
			if math.Float64bits(back) != math.Float64bits(tc.value) {
				t.Fatalf("decodeQuad(%x) = %v (%#x), want %v (%#x)",
					want, back, math.Float64bits(back), tc.value, math.Float64bits(tc.value))
			}
		})
	}
}

func TestQuadRoundTrip(t *testing.T) {
	values := []float64{
		0, 1, -1, 0.1, 1.5, 123456.789, 1e9, 1e-300, 1.7976931348623157e308,
		math.Inf(1), math.Inf(-1),
	}
	for _, value := range values {
		encoded := encodeQuadBytes(value)
		back := decodeQuad(encoded[:])
		if math.Float64bits(back) != math.Float64bits(value) {
			t.Fatalf("round trip %v = %v", value, back)
		}
	}
	encodedNaN := encodeQuadBytes(math.NaN())
	if !math.IsNaN(decodeQuad(encodedNaN[:])) {
		t.Fatal("NaN round trip failed")
	}
}
