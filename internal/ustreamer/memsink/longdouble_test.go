package memsink

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
)

type goldenVector struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Hex   string `json:"hex"`
}

func encodeX87Bytes(v float64) [16]byte {
	var out [16]byte
	encodeX87(out[:], v)
	return out
}

func TestX87Golden(t *testing.T) {
	raw, err := os.ReadFile("testdata/longdouble.json")
	if err != nil {
		t.Fatalf("read golden vectors: %v", err)
	}
	var vectors []goldenVector
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatalf("parse golden vectors: %v", err)
	}
	if len(vectors) == 0 {
		t.Fatal("no golden vectors")
	}

	for _, tc := range vectors {
		t.Run(tc.Name, func(t *testing.T) {
			value, err := strconv.ParseFloat(tc.Value, 64)
			if err != nil {
				t.Fatalf("parse %q: %v", tc.Value, err)
			}
			want, err := hex.DecodeString(tc.Hex)
			if err != nil || len(want) != 16 {
				t.Fatalf("bad golden hex %q: %v", tc.Hex, err)
			}

			got := encodeX87Bytes(value)
			if !bytes.Equal(got[:], want) {
				t.Fatalf("encode(%s) = %x, want %x", tc.Value, got, want)
			}
			for i := 10; i < 16; i++ {
				if got[i] != 0 {
					t.Fatalf("padding byte %d = %#x, want 0", i, got[i])
				}
			}

			back := decodeX87(want)
			if math.Float64bits(back) != math.Float64bits(value) {
				t.Fatalf("decode(%x) = %v (%#x), want %v (%#x)",
					want, back, math.Float64bits(back), value, math.Float64bits(value))
			}
		})
	}
}

func TestX87NaN(t *testing.T) {
	raw := encodeX87Bytes(math.NaN())
	if word := uint16(raw[8]) | uint16(raw[9])<<8; word&0x7FFF != 0x7FFF {
		t.Fatalf("NaN exponent = %#x", word&0x7FFF)
	}
	if !math.IsNaN(decodeX87(raw[:])) {
		t.Fatalf("decoded NaN is not NaN")
	}
}

func TestX87Padding(t *testing.T) {
	for _, value := range []float64{0, 1, -1, 1e-300, math.Inf(1), math.NaN()} {
		got := encodeX87Bytes(value)
		for i := 10; i < 16; i++ {
			if got[i] != 0 {
				t.Fatalf("value %v: padding byte %d = %#x", value, i, got[i])
			}
		}
	}
}
