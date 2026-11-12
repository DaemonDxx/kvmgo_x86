package config

import (
	"strings"
	"testing"
)

func passthrough(value any) (any, error) { return value, nil }

func dumpTestScheme() Scheme {
	return Scheme{
		"kvmd": Scheme{
			"server": Scheme{
				"unix_mode": O(0o660, passthrough).H(HintOct),
			},
			"otg": Scheme{
				"vendor_id":      O(0x1D6B, passthrough).H(HintHex),
				"product_id":     O(0x0104, passthrough).H(HintHex),
				"device_version": O(-1, passthrough).H(HintHex),
			},
			"gpio": Scheme{
				"view": Scheme{
					"table": O([]any{}, passthrough).H(HintInlinedItems),
				},
			},
		},
	}
}

func TestDumpHintedValues(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"server": map[string]any{"unix_mode": 0o600},
			"otg": map[string]any{
				"vendor_id":      0x1234,
				"device_version": -1,
			},
			"gpio": map[string]any{
				"view": map[string]any{
					"table": []any{
						map[string]any{"label": "A", "items": []any{"x", "y"}},
					},
				},
			},
		},
	}
	cfg, err := Make(main, nil, dumpTestScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	out, err := Dump(cfg, false)
	if err != nil {
		t.Fatalf("Dump() error: %v", err)
	}
	t.Log(out)

	for _, want := range []string{
		"unix_mode: 0o600",
		"vendor_id: 0x1234",
		"product_id: 0x104",
		"device_version: -1",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("dump has no %q:\n%s", want, out)
		}
	}

	var tableLine string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "table:") {
			tableLine = line
			break
		}
	}
	if tableLine == "" {
		t.Fatalf("dump has no table:\n%s", out)
	}
	for _, want := range []string{"{", "[", "label", "A"} {
		if !strings.Contains(tableLine, want) {
			t.Fatalf("table is not inlined (%q):\n%s", tableLine, out)
		}
	}
	if strings.Contains(out, "table:\n") {
		t.Fatalf("table was rendered as a block:\n%s", out)
	}
}

func TestDumpOnlyChangedHints(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"server": map[string]any{"unix_mode": 0o600},
			"otg":    map[string]any{"vendor_id": 0x1234},
		},
	}
	cfg, err := Make(main, nil, dumpTestScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	out, err := Dump(cfg, true)
	if err != nil {
		t.Fatalf("Dump() error: %v", err)
	}
	for _, want := range []string{"unix_mode: 0o600", "vendor_id: 0x1234"} {
		if !strings.Contains(out, want) {
			t.Fatalf("changed dump has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "product_id") {
		t.Fatalf("unchanged product_id is present:\n%s", out)
	}
}
