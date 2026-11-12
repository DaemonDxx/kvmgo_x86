package registry

import (
	"strings"
	"testing"

	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/validators"
)

func TestOptions(t *testing.T) {
	options, err := Options("auth", "htpasswd")
	if err != nil {
		t.Fatalf("Options(htpasswd) error: %v", err)
	}
	if _, ok := options["file"]; !ok {
		t.Fatal("htpasswd options must contain file")
	}
	if options, err := Options("auth", "forbidden"); err != nil || len(options) != 0 {
		t.Fatalf("Options(forbidden) = %v, %v", options, err)
	}
	if _, err := Options("auth", "ldap"); err == nil {
		t.Fatal("ldap is not implemented yet and must error")
	}
	if _, err := Options("hid", "ch9329"); err == nil || !strings.Contains(err.Error(), "Unknown plugin") {
		t.Fatalf("wrong section error = %v", err)
	}
}

func TestNew(t *testing.T) {
	if plugin, err := New(nil, nil); err != nil || plugin.PluginName() != "htpasswd" {
		t.Fatalf("New(nil) = %v, %v", plugin, err)
	}
	section, err := config.Make(nil, nil, config.Scheme{
		"type": config.O("forbidden", validators.StrippedString),
	})
	if err != nil {
		t.Fatalf("Make() error: %v", err)
	}
	plugin, err := New(section, nil)
	if err != nil || plugin.PluginName() != "forbidden" {
		t.Fatalf("New(forbidden) = %v, %v", plugin, err)
	}
}
