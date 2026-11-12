package memsink

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// encodeX87 writes v as an x87 80-bit extended-precision value into dst[0:16].
// Bytes 10..15 are padding and are written as zero. This is the Linux x86_64
// (and macOS x86_64) representation of C long double.
func encodeX87(dst []byte, v float64) {
	raw := math.Float64bits(v)
	sign := uint16(raw >> 63)
	exp := int((raw >> 52) & 0x7FF)
	frac := raw & ((uint64(1) << 52) - 1)

	var mant uint64
	var e uint16
	switch {
	case exp == 0 && frac == 0:
		// Signed zero.

	case exp == 0x7FF:
		e = 0x7FFF
		if frac == 0 {
			mant = uint64(1) << 63 // infinity
		} else {
			mant = uint64(1)<<63 | frac<<11 // NaN, keep the payload
		}

	case exp == 0:
		// Subnormal float64: normalize the fraction and use the smallest
		// representable exponent.
		k := 63 - bits.LeadingZeros64(frac)
		e = uint16(k + 15309) // (k - 1074) + 16383
		mant = uint64(1)<<63 | (frac&((uint64(1)<<uint(k))-1))<<uint(63-k)

	default:
		e = uint16(exp + 15360) // (exp - 1023) + 16383
		mant = uint64(1)<<63 | frac<<11
	}

	binary.LittleEndian.PutUint64(dst[0:8], mant)
	binary.LittleEndian.PutUint16(dst[8:10], sign<<15|e)
	for i := 10; i < 16; i++ {
		dst[i] = 0
	}
}

// decodeX87 reads an x87 80-bit extended-precision value from src.
func decodeX87(src []byte) float64 {
	mant := binary.LittleEndian.Uint64(src[0:8])
	word := binary.LittleEndian.Uint16(src[8:10])
	sign := word>>15 != 0
	e := int(word & 0x7FFF)

	var v float64
	switch {
	case e == 0x7FFF:
		if mant == uint64(1)<<63 {
			v = math.Inf(1)
		} else {
			v = math.NaN()
		}
	case e == 0:
		if mant != 0 {
			// x87 pseudo-denormal: the exponent is treated as 1 - bias.
			v = math.Ldexp(float64(mant), 1-16383-63)
		}
	default:
		v = math.Ldexp(float64(mant), e-16383-63)
	}
	if sign {
		v = -v
	}
	return v
}

// encodeQuad writes v as IEEE 754 binary128 (the Linux aarch64 representation
// of C long double): a 112-bit fraction followed by sign and 15-bit exponent.
func encodeQuad(dst []byte, v float64) {
	raw := math.Float64bits(v)
	sign := uint16(raw >> 63)
	exp := int((raw >> 52) & 0x7FF)
	frac := raw & ((uint64(1) << 52) - 1)

	var fracHi, fracLo uint64
	var e uint16
	switch {
	case exp == 0 && frac == 0:
		// Signed zero.

	case exp == 0x7FF:
		e = 0x7FFF
		if frac != 0 {
			fracHi = frac >> 4
			fracLo = frac << 60
		}

	case exp == 0:
		k := 63 - bits.LeadingZeros64(frac)
		e = uint16(k + 15309)
		remaining := frac & ((uint64(1) << uint(k)) - 1)
		// Fraction field = remaining << (112 - k), split into two words.
		if k <= 48 {
			fracHi = remaining << uint(48-k)
			fracLo = 0
		} else {
			fracHi = remaining >> uint(k-48)
			fracLo = remaining << uint(112-k)
		}

	default:
		e = uint16(exp + 15360)
		fracHi = frac >> 4
		fracLo = frac << 60
	}

	binary.LittleEndian.PutUint64(dst[0:8], fracLo)
	binary.LittleEndian.PutUint64(dst[8:16], fracHi|uint64(sign<<15|e)<<48)
}

// decodeQuad reads an IEEE 754 binary128 value from src.
func decodeQuad(src []byte) float64 {
	fracLo := binary.LittleEndian.Uint64(src[0:8])
	hi := binary.LittleEndian.Uint64(src[8:16])
	sign := hi>>63 != 0
	e := int((hi >> 48) & 0x7FFF)
	fracHi := hi & ((uint64(1) << 48) - 1)

	fraction := math.Ldexp(float64(fracHi), -48) + math.Ldexp(float64(fracLo), -112)
	var v float64
	switch {
	case e == 0x7FFF:
		if fracHi == 0 && fracLo == 0 {
			v = math.Inf(1)
		} else {
			v = math.NaN()
		}
	case e == 0:
		// x87-style pseudo-denormals do not exist here; binary128 has an
		// implicit integer bit.
		v = math.Ldexp(fraction, 1-16383)
	default:
		v = math.Ldexp(1+fraction, e-16383)
	}
	if sign {
		v = -v
	}
	return v
}
