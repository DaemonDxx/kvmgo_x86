package forbidden

import "testing"

func TestForbiddenAlwaysDenies(t *testing.T) {
	plugin := New()
	if plugin.PluginName() != "forbidden" {
		t.Fatalf("plugin name = %q", plugin.PluginName())
	}
	if plugin.Authorize("admin", "secret") {
		t.Fatal("forbidden plugin must deny all credentials")
	}
}
