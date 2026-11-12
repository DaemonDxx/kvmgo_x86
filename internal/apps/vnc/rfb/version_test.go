package rfb

import "testing"

func TestParseVersion(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		version Version
		wantErr bool
	}{
		{"3.3", "RFB 003.003\n", Version33, false},
		{"3.5 is 3.3", "RFB 003.005\n", Version33, false},
		{"3.7", "RFB 003.007\n", Version37, false},
		{"3.8", "RFB 003.008\n", Version38, false},
		{"3.6 unsupported", "RFB 003.006\n", VersionUnknown, true},
		{"3.9 unsupported", "RFB 003.009\n", VersionUnknown, true},
		{"bad prefix", "RFB 004.008\n", VersionUnknown, true},
		{"no newline", "RFB 003.008 ", VersionUnknown, true},
		{"short", "RFB 003.00\n", VersionUnknown, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			version, err := ParseVersion(test.text)
			if test.wantErr {
				if err == nil {
					t.Fatalf("ParseVersion(%q) unexpectedly succeeded", test.text)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseVersion(%q): %v", test.text, err)
			}
			if version != test.version {
				t.Fatalf("ParseVersion(%q) = %v, want %v", test.text, version, test.version)
			}
		})
	}
}

func TestVersionString(t *testing.T) {
	for version, want := range map[Version]string{
		Version33: "3.3",
		Version37: "3.7",
		Version38: "3.8",
	} {
		if got := version.String(); got != want {
			t.Fatalf("Version(%d).String() = %q, want %q", version, got, want)
		}
	}
}
