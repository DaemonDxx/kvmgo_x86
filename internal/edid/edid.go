// Package edid reads and edits the 128/256-byte EDIDs supported by KVMD.
package edid

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/encoding/charmap"
)

var ErrNoBlock = errors.New("EDID block is missing")
var header = []byte{0, 255, 255, 255, 255, 255, 255, 0}

type Edid struct{ data []byte }

func Parse(raw []byte) (*Edid, error) {
	data := append([]byte(nil), raw...)
	if !bytes.HasPrefix(data, header) {
		text := strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, string(data))
		var err error
		data, err = hex.DecodeString(text)
		if err != nil {
			return nil, fmt.Errorf("invalid EDID hex: %w", err)
		}
	}
	if len(data) != 128 && len(data) != 256 {
		return nil, fmt.Errorf("invalid EDID length %d, expected 128 or 256", len(data))
	}
	if len(data) == 256 && (data[126] != 1 || data[128] != 2 || data[129] != 3) {
		return nil, fmt.Errorf("can't find CEA extension")
	}
	return &Edid{data: data}, nil
}

func (e *Edid) Binary() []byte {
	data := append([]byte(nil), e.data...)
	for start := 0; start < len(data); start += 128 {
		var sum byte
		for _, b := range data[start : start+127] {
			sum += b
		}
		data[start+127] = -sum
	}
	return data
}
func (e *Edid) Hex() []byte {
	data := e.Binary()
	var out strings.Builder
	for i := 0; i < len(data); i += 16 {
		fmt.Fprintf(&out, "%X\n", data[i:i+16])
	}
	return []byte(out.String())
}
func (e *Edid) Manufacturer() string {
	raw := binary.BigEndian.Uint16(e.data[8:10])
	return string([]byte{byte((raw>>10)&31) + 64, byte((raw>>5)&31) + 64, byte(raw&31) + 64})
}
func (e *Edid) SetManufacturer(value string) error {
	value = strings.ToUpper(value)
	if len(value) != 3 {
		return fmt.Errorf("Mfc ID must be 3 characters long")
	}
	var raw uint16
	for _, b := range []byte(value) {
		if b < 'A' || b > 'Z' {
			return fmt.Errorf("Mfc ID must contain only A-Z characters")
		}
		raw = raw<<5 | uint16(b-64)
	}
	binary.BigEndian.PutUint16(e.data[8:10], raw)
	return nil
}
func (e *Edid) Product() uint16     { return binary.LittleEndian.Uint16(e.data[10:12]) }
func (e *Edid) SetProduct(v uint16) { binary.LittleEndian.PutUint16(e.data[10:12], v) }
func (e *Edid) Serial() uint32      { return binary.LittleEndian.Uint32(e.data[12:16]) }
func (e *Edid) SetSerial(v uint32)  { binary.LittleEndian.PutUint32(e.data[12:16], v) }
func (e *Edid) textOffset(tag byte) (int, error) {
	for _, i := range []int{54, 72, 90, 108} {
		if e.data[i+3] == tag {
			return i + 5, nil
		}
	}
	return 0, fmt.Errorf("%w: DTD text %#x", ErrNoBlock, tag)
}
func (e *Edid) Text(tag byte) (string, error) {
	i, err := e.textOffset(tag)
	if err != nil {
		return "", err
	}
	data, err := charmap.CodePage437.NewDecoder().Bytes(e.data[i : i+13])
	return strings.TrimSpace(string(data)), err
}
func (e *Edid) SetText(tag byte, value string) error {
	i, err := e.textOffset(tag)
	if err != nil {
		return err
	}
	chars := []rune(value)
	if len(chars) > 13 {
		chars = chars[:13]
	}
	chars = append(chars, '\n')
	for len(chars) < 13 {
		chars = append(chars, ' ')
	}
	data, err := charmap.CodePage437.NewEncoder().String(string(chars[:13]))
	if err != nil {
		return err
	}
	copy(e.data[i:i+13], data)
	return nil
}

type ceaBlock struct {
	tag  byte
	data []byte
}

func (e *Edid) parseCEA() ([]ceaBlock, []byte, error) {
	if len(e.data) != 256 {
		return nil, nil, ErrNoBlock
	}
	offset := int(e.data[130])
	if offset == 0 {
		return nil, nil, nil
	}
	if offset < 4 || offset > 127 {
		return nil, nil, fmt.Errorf("invalid CEA DTD offset")
	}
	var blocks []ceaBlock
	for i := 132; i < 128+offset; {
		h := e.data[i]
		n := int(h & 31)
		tag := h >> 5
		if n == 0 || tag == 0 || i+1+n > 128+offset {
			return nil, nil, fmt.Errorf("invalid CEA data block")
		}
		blocks = append(blocks, ceaBlock{tag, e.data[i+1 : i+1+n]})
		i += n + 1
	}
	end := 128 + offset
	for end+18 < 255 && e.data[end] != 0 {
		end += 18
	}
	return blocks, e.data[128+offset : end], nil
}
func (e *Edid) Audio() (bool, error) {
	blocks, _, err := e.parseCEA()
	if err != nil {
		return false, err
	}
	var audio, speakers bool
	for _, b := range blocks {
		audio = audio || b.tag == 1
		speakers = speakers || b.tag == 4
	}
	return audio && speakers && e.data[131]&64 != 0, nil
}
func (e *Edid) SetAudio(enabled bool) error {
	blocks, dtd, err := e.parseCEA()
	if err != nil {
		return err
	}
	var packed []byte
	for _, b := range blocks {
		if b.tag != 1 && b.tag != 4 {
			packed = append(packed, b.tag<<5|byte(len(b.data)))
			packed = append(packed, b.data...)
		}
	}
	if enabled {
		packed = append(packed, 0x23, 9, 127, 7, 0x83, 1, 0, 0)
	}
	offset := len(packed) + 4
	raw := append(packed, dtd...)
	if len(raw) > 123 {
		return fmt.Errorf("too many CEA blocks or DTDs")
	}
	clear(e.data[132:255])
	copy(e.data[132:255], raw)
	e.data[130] = byte(offset)
	if len(raw) == 0 {
		e.data[130] = 0
	}
	e.data[131] &^= 64
	if enabled {
		e.data[131] |= 64
	}
	return nil
}
