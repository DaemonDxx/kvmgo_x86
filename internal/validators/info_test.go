package validators

import "testing"

func TestInfoFields(t *testing.T) {
	variants := []string{"system", "auth", "meta", "hw"}
	parsed, err := InfoFields(variants)("system, AUTH\thw")
	if err != nil {
		t.Fatalf("InfoFields() error: %v", err)
	}
	items := parsed.([]any)
	if len(items) != 3 {
		t.Fatalf("InfoFields() returned %d items: %#v", len(items), items)
	}
	want := map[string]bool{"system": true, "auth": true, "hw": true}
	for _, item := range items {
		if !want[item.(string)] {
			t.Fatalf("unexpected item %q", item)
		}
	}

	if _, err := InfoFields(variants)("system,health"); err == nil {
		t.Fatal("InfoFields() must reject a field outside the variants")
	}
	empty, err := InfoFields(variants)("")
	if err != nil {
		t.Fatalf("InfoFields() rejected an empty list: %v", err)
	}
	if items := empty.([]any); len(items) != 0 {
		t.Fatalf("InfoFields(\"\") = %#v, want an empty list", items)
	}
}
