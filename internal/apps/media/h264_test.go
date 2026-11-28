package media

import "testing"

func TestProfileLevelID(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "four byte start code",
			data: []byte{0, 0, 0, 1, 0x67, 0x64, 0x0C, 0x28},
			want: "640C28",
		},
		{
			name: "three byte start code",
			data: []byte{0, 0, 1, 0x67, 0x42, 0xE0, 0x1F},
			want: "42E01F",
		},
		{
			name: "sei before sps",
			data: []byte{
				0, 0, 0, 1, 0x06, 0x01, 0x02,
				0, 0, 0, 1, 0x67, 0x64, 0x00, 0x28,
			},
			want: "640028",
		},
		{
			name: "pps before sps",
			data: []byte{
				0, 0, 1, 0x68, 0xCE,
				0, 0, 1, 0x67, 0x4D, 0x00, 0x1F,
			},
			want: "4D001F",
		},
		{
			name: "no sps",
			data: []byte{0, 0, 1, 0x65, 0x88, 0x84},
			want: "",
		},
		{
			name: "truncated sps",
			data: []byte{0, 0, 1, 0x67, 0x64},
			want: "",
		},
		{
			name: "start code at end",
			data: []byte{0, 0, 1},
			want: "",
		},
		{
			name: "empty",
			data: nil,
			want: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := profileLevelID(test.data); got != test.want {
				t.Fatalf("profileLevelID(%x) = %q, want %q", test.data, got, test.want)
			}
		})
	}
}
