package main

import (
	"reflect"
	"testing"
)

func TestDispatch(t *testing.T) {
	tests := []struct {
		prog     string
		args     []string
		command  string
		restArgs []string
	}{
		{"kvmd-htpasswd", []string{"list"}, "htpasswd", []string{"list"}},
		{"/usr/bin/kvmd-totp", []string{"show"}, "totp", []string{"show"}},
		{"kvmd", []string{"override", "-s", "kvmd/auth/enabled=true"}, "override", []string{"-s", "kvmd/auth/enabled=true"}},
		{"kvmd", []string{"--run"}, "", []string{"--run"}},
		{"kvmd", []string{"-M"}, "", []string{"-M"}},
		{"kvmd-vnc", nil, "vnc", nil},
		{"kvmd-media", []string{"--run"}, "media", []string{"--run"}},
		{"kvmd", []string{"media", "--run"}, "media", []string{"--run"}},
	}
	for _, test := range tests {
		command, rest := dispatch(test.prog, test.args)
		if command != test.command || !reflect.DeepEqual(rest, test.restArgs) {
			t.Fatalf("dispatch(%q, %v) = %q, %v; want %q, %v",
				test.prog, test.args, command, rest, test.command, test.restArgs)
		}
	}
}
