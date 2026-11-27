package edid

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestPythonParity(t *testing.T) {
	raw, err := os.ReadFile("testdata/python.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name            string
		Audio           bool
		Input, Expected string
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name+map[bool]string{true: "/audio", false: "/silent"}[tc.Audio], func(t *testing.T) {
			e, err := Parse([]byte(tc.Input))
			if err != nil {
				t.Fatal(err)
			}
			if err = e.SetManufacturer("ABC"); err != nil {
				t.Fatal(err)
			}
			e.SetProduct(65535)
			e.SetSerial(4294967295)
			if err = e.SetText(0xfc, "Go EDID"); err != nil {
				t.Fatal(err)
			}
			if err = e.SetText(0xff, "test"); err != nil && !errors.Is(err, ErrNoBlock) {
				t.Fatal(err)
			}
			if err = e.SetAudio(tc.Audio); err != nil && !errors.Is(err, ErrNoBlock) {
				t.Fatal(err)
			}
			if string(e.Hex()) != tc.Expected {
				t.Fatalf("different from Python\ngot %s\nwant %s", e.Hex(), tc.Expected)
			}
			decoded, err := Parse(e.Binary())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(decoded.Hex(), e.Hex()) {
				t.Fatal("binary round trip differs")
			}
		})
	}
}

func TestShortEDIDAndChecksumZero(t *testing.T) {
	raw := make([]byte, 128)
	copy(raw, header)
	e, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.SetAudio(true); !errors.Is(err, ErrNoBlock) {
		t.Fatal(err)
	}
	data := e.Binary()
	var sum byte
	for _, b := range data {
		sum += b
	}
	if sum != 0 {
		t.Fatal("invalid checksum")
	}
	raw[8] = 6 // Header sums to 250, so the checksum should be exactly zero.
	e, _ = Parse(raw)
	if e.Binary()[127] != 0 {
		t.Fatal("zero checksum was not encoded")
	}
}
