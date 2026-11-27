package memsink

import "testing"

func TestSharedLayout(t *testing.T) {
	fields := []struct {
		name string
		off  int
		size int
	}{
		{"magic", OffsetMagic, 8},
		{"version", OffsetVersion, 4},
		{"id", OffsetID, 8},
		{"used", OffsetUsed, 8},
		{"client_magic", OffsetClientMagic, 8},
		{"last_client_ts", OffsetLastClientTS, 16},
		{"wants.width", OffsetWantsWidth, 4},
		{"wants.height", OffsetWantsHeight, 4},
		{"wants.format", OffsetWantsFormat, 4},
		{"wants.fps", OffsetWantsFPS, 4},
		{"wants.key", OffsetWantsKey, 1},
		{"width", OffsetWidth, 4},
		{"height", OffsetHeight, 4},
		{"format", OffsetFormat, 4},
		{"stride", OffsetStride, 4},
		{"online", OffsetOnline, 1},
		{"key", OffsetKey, 1},
		{"gop", OffsetGOP, 4},
		{"grab_begin_ts", OffsetGrabBeginTS, 16},
		{"grab_end_ts", OffsetGrabEndTS, 16},
		{"encode_begin_ts", OffsetEncodeBeginTS, 16},
		{"encode_end_ts", OffsetEncodeEndTS, 16},
	}
	wantOffsets := []int{
		0, 8, 16, 24, 32, 48,
		64, 68, 72, 76, 80,
		84, 88, 92, 96, 100, 101, 104,
		112, 128, 144, 160,
	}
	for i, f := range fields {
		if f.off != wantOffsets[i] {
			t.Fatalf("%s offset = %d, want %d", f.name, f.off, wantOffsets[i])
		}
		if i > 0 && f.off < fields[i-1].off+fields[i-1].size {
			t.Fatalf("%s overlaps with %s", f.name, fields[i-1].name)
		}
	}
	last := fields[len(fields)-1]
	if last.off+last.size != SharedSize {
		t.Fatalf("last field ends at %d, want %d", last.off+last.size, SharedSize)
	}
	if SharedSize != 176 || DataOffset != 176 {
		t.Fatalf("SharedSize/DataOffset = %d/%d, want 176/176", SharedSize, DataOffset)
	}
	if Magic != 0xCAFEBABECAFEBABE {
		t.Fatalf("Magic = %#x", Magic)
	}
	if Version != 11 {
		t.Fatalf("Version = %d", Version)
	}
}

func TestLayoutVersions(t *testing.T) {
	v7, ok := layoutForVersion(7)
	if !ok || v7.sharedSize != SharedSizeLegacy || v7.version != VersionLegacy || v7.versionAlt != VersionLegacy7 {
		t.Fatalf("layoutForVersion(7) = %+v, %v", v7, ok)
	}
	v8, ok := layoutForVersion(8)
	if !ok || v8.sharedSize != SharedSizeLegacy {
		t.Fatalf("layoutForVersion(8) = %+v, %v", v8, ok)
	}
	v11, ok := layoutForVersion(11)
	if !ok || v11.sharedSize != SharedSize {
		t.Fatalf("layoutForVersion(11) = %+v, %v", v11, ok)
	}
	for _, bad := range []uint32{0, 9, 10, 12} {
		if _, ok := layoutForVersion(bad); ok {
			t.Fatalf("layoutForVersion(%d) unexpectedly supported", bad)
		}
	}
}

func TestDataSize(t *testing.T) {
	tests := []struct {
		obj  string
		want int
		ok   bool
	}{
		{"kvmd::ustreamer::jpeg", DataSizeJPEG, true},
		{"kvmd::ustreamer::h264", DataSizeH264, true},
		{"kvmd::ustreamer::raw", DataSizeRaw, true},
		{"kvmd::ustreamer::JPEG", DataSizeJPEG, true},
		{"kvmd::ustreamer::H264", DataSizeH264, true},
		{"sink.jpeg", DataSizeJPEG, true},
		{"sink.H264", DataSizeH264, true},
		{"a.b:jpeg:h264", DataSizeH264, true},
		{"kvmd::ustreamer::jpeg:raw", DataSizeRaw, true},
		{"", 0, false},
		{"kvmd::ustreamer::png", 0, false},
		{"no-suffix", 0, false},
	}
	for _, test := range tests {
		got, err := DataSize(test.obj)
		if test.ok {
			if err != nil || got != test.want {
				t.Fatalf("DataSize(%q) = %d, %v; want %d", test.obj, got, err, test.want)
			}
		} else if err == nil {
			t.Fatalf("DataSize(%q) unexpectedly succeeded: %d", test.obj, got)
		}
	}

	if DataSizeRaw != 3840*2160*3 {
		t.Fatalf("DataSizeRaw = %d", DataSizeRaw)
	}
	if DataSizeJPEG != 4*1024*1024 || DataSizeH264 != 2*1024*1024 {
		t.Fatalf("unexpected jpeg/h264 sizes: %d/%d", DataSizeJPEG, DataSizeH264)
	}
}
