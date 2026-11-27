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
		},
	}
	override := map[string]any{
		"kvmd": map[string]any{
			"server": map[string]any{"unix_mode": 0o640},
			"otg":    map[string]any{"vendor_id": 0x2222},
			"gpio": map[string]any{
				"view": map[string]any{
					"table": []any{
						map[string]any{"label": "A", "items": []any{"x", "y"}},
					},
				},
			},
		},
	}
	cfg, err := Make(main, override, dumpTestScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	out, err := Dump(cfg, false)
	if err != nil {
		t.Fatalf("Dump() error: %v", err)
	}
	t.Log(out)

	for _, want := range []string{
		"unix_mode: 0o640",
		"vendor_id: 0x2222",
		"product_id: 0x104",
		"device_version: -1",
		"### Default: 0o600",
		"### Default: 0x1234",
		"### Default: []",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("dump has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "product_id: 0x104 ### Default") {
		t.Fatalf("unchanged product_id got a default comment:\n%s", out)
	}

	// Python's INLINED_ITEMS keeps the sequence block-style and only inlines
	// its items, so the table must not be a single flow line.
	if strings.Contains(out, "table: [") {
		t.Fatalf("table is rendered as a single flow line:\n%s", out)
	}
	if !strings.Contains(out, "- {") || !strings.Contains(out, "label: A") {
		t.Fatalf("table items are not inlined:\n%s", out)
	}
}

func TestDumpOnlyChangedHints(t *testing.T) {
	main := map[string]any{
		"kvmd": map[string]any{
			"server": map[string]any{"unix_mode": 0o600},
			"otg": map[string]any{
				"vendor_id":      0x1234,
				"device_version": 42,
			},
		},
	}
	override := map[string]any{
		"kvmd": map[string]any{
			"server": map[string]any{"unix_mode": 0o640},
			"otg":    map[string]any{"product_id": 0x9999},
		},
	}
	cfg, err := Make(main, override, dumpTestScheme())
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	out, err := Dump(cfg, true)
	if err != nil {
		t.Fatalf("Dump() error: %v", err)
	}

	// Values coming from main.yaml are defaults, so only override values are
	// shown (Python dumper compares against option.default).
	for _, want := range []string{"unix_mode: 0o640", "product_id: 0x9999"} {
		if !strings.Contains(out, want) {
			t.Fatalf("changed dump has no %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"vendor_id", "device_version"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("main-only %q is present in the changed dump:\n%s", unwanted, out)
		}
	}
}
