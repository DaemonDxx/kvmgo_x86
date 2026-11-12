package rfb

import (
	"fmt"
	"sort"
)

// Pseudo-encoding and encoding identifiers used by the PiKVM VNC server.
const (
	// EncodingResize is the DesktopSize pseudo-encoding.
	EncodingResize int32 = -223
	// EncodingRename is the DesktopName pseudo-encoding.
	EncodingRename int32 = -307
	// EncodingLEDs is the QEMU LED State pseudo-encoding.
	EncodingLEDs int32 = -261
	// EncodingExtKeys is the QEMU Extended Key Events pseudo-encoding.
	EncodingExtKeys int32 = -258
	// EncodingExtMouse is the ExtendedMouseButtons pseudo-encoding.
	EncodingExtMouse int32 = -316
	// EncodingContUpdates is the ContinuousUpdates pseudo-encoding.
	EncodingContUpdates int32 = -313

	// EncodingTight is used for Tight-JPEG rectangles.
	EncodingTight int32 = 7
	// EncodingJPEG is the plain JPEG encoding.
	EncodingJPEG int32 = 21
	// EncodingH264 is the Open H.264 encoding.
	EncodingH264 int32 = 50
)

// JPEGQualityLevels maps the JPEG Quality Level pseudo-encodings to the
// quality value passed to ustreamer. The mapping matches the Python server.
var JPEGQualityLevels = map[int32]int{
	-32: 10,
	-31: 20,
	-30: 30,
	-29: 40,
	-28: 50,
	-27: 60,
	-26: 70,
	-25: 80,
	-24: 90,
	-23: 100,
}

// ClientEncodings is the parsed SetEncodings list. Only the features used by
// the PiKVM VNC server are tracked.
type ClientEncodings struct {
	Encodings []int32

	HasResize      bool
	HasRename      bool
	HasLEDs        bool
	HasExtKeys     bool
	HasExtMouse    bool
	HasContUpdates bool
	HasTight       bool
	HasJPEG        bool
	HasH264        bool
	JPEGQuality    int
}

// NewClientEncodings parses a SetEncodings list.
func NewClientEncodings(encodings []int32) ClientEncodings {
	out := ClientEncodings{Encodings: append([]int32(nil), encodings...)}
	bestQuality := int32(0)
	foundQuality := false
	for _, encoding := range encodings {
		switch encoding {
		case EncodingResize:
			out.HasResize = true
		case EncodingRename:
			out.HasRename = true
		case EncodingLEDs:
			out.HasLEDs = true
		case EncodingExtKeys:
			out.HasExtKeys = true
		case EncodingExtMouse:
			out.HasExtMouse = true
		case EncodingContUpdates:
			out.HasContUpdates = true
		case EncodingTight:
			out.HasTight = true
		case EncodingJPEG:
			out.HasJPEG = true
		case EncodingH264:
			out.HasH264 = true
		default:
			if _, ok := JPEGQualityLevels[encoding]; ok {
				if !foundQuality || encoding > bestQuality {
					bestQuality = encoding
					foundQuality = true
				}
			}
		}
	}
	// Tight and plain JPEG both use the client's quality level. The Python
	// server only emits Tight, but the Go server also supports encoding 21.
	if (out.HasTight || out.HasJPEG) && foundQuality {
		out.JPEGQuality = JPEGQualityLevels[bestQuality]
	}
	return out
}

// Validate enforces the PiKVM policy: a client must support Tight or JPEG and
// must advertise a JPEG quality level. allowRaw is reserved for diagnostics
// and unit tests.
func (e ClientEncodings) Validate(allowRaw bool) error {
	if len(e.Encodings) == 0 {
		return fmt.Errorf("the client did not send SetEncodings")
	}
	if allowRaw {
		return nil
	}
	if !e.HasTight && !e.HasJPEG {
		return fmt.Errorf("[Tight-]JPEG is not supported by client")
	}
	if e.JPEGQuality == 0 {
		return fmt.Errorf("JPEG quality control is not supported by client")
	}
	return nil
}

// Summary returns a stable human-readable feature list for logs.
func (e ClientEncodings) Summary() []string {
	sorted := append([]int32(nil), e.Encodings...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	out := []string{fmt.Sprintf("encodings -- %v", sorted)}
	out = append(out,
		fmt.Sprintf("has_resize [%v] -- %t", e.HasResize, e.HasResize),
		fmt.Sprintf("has_rename [%v] -- %t", e.HasRename, e.HasRename),
		fmt.Sprintf("has_leds [%v] -- %t", e.HasLEDs, e.HasLEDs),
		fmt.Sprintf("has_ext_keys [%v] -- %t", e.HasExtKeys, e.HasExtKeys),
		fmt.Sprintf("has_ext_mouse [%v] -- %t", e.HasExtMouse, e.HasExtMouse),
		fmt.Sprintf("has_cont_updates [%v] -- %t", e.HasContUpdates, e.HasContUpdates),
		fmt.Sprintf("has_tight [%v] -- %t", e.HasTight, e.HasTight),
		fmt.Sprintf("has_jpeg [%v] -- %t", e.HasJPEG, e.HasJPEG),
		fmt.Sprintf("has_h264 [%v] -- %t", e.HasH264, e.HasH264),
		fmt.Sprintf("jpeg_quality -- %d", e.JPEGQuality),
	)
	return out
}
