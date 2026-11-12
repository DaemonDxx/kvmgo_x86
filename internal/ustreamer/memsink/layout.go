// Package memsink implements the client side of the ustreamer shared-memory
// frame sink (us_memsink_shared_s).
package memsink

import (
	"fmt"
	"strings"
)

// Shared memory ABI. ustreamer has changed the layout several times; the two
// versions supported here cover both current PiKVM builds (v8) and newer
// ustreamer releases (v11).
const (
	Magic   uint64 = 0xCAFEBABECAFEBABE
	Version uint32 = 11

	// VersionLegacy is the ABI used by ustreamer 6.56..6.66 and current PiKVM
	// images. It has no client_magic/wants block and a shorter shared header.
	VersionLegacy uint32 = 8

	// SharedSize is sizeof(us_memsink_shared_s): the data area starts here.
	SharedSize = 176
	// DataOffset is an alias for SharedSize.
	DataOffset = SharedSize

	// SharedSizeLegacy is sizeof(us_memsink_shared_s) for ABI v8.
	SharedSizeLegacy = 144
	// DataOffsetLegacy is the data area offset for ABI v8.
	DataOffsetLegacy = SharedSizeLegacy
)

// Field offsets inside us_memsink_shared_s (ABI v11).
const (
	OffsetMagic   = 0
	OffsetVersion = 8
	OffsetID      = 16
	OffsetUsed    = 24

	OffsetClientMagic  = 32
	OffsetLastClientTS = 48

	OffsetWantsWidth  = 64
	OffsetWantsHeight = 68
	OffsetWantsFormat = 72
	OffsetWantsFPS    = 76
	OffsetWantsKey    = 80

	OffsetWidth  = 84
	OffsetHeight = 88
	OffsetFormat = 92
	OffsetStride = 96
	OffsetOnline = 100
	OffsetKey    = 101
	OffsetGOP    = 104

	OffsetGrabBeginTS   = 112
	OffsetGrabEndTS     = 128
	OffsetEncodeBeginTS = 144
	OffsetEncodeEndTS   = 160
)

// Data area sizes chosen by the sink object suffix.
const (
	DataSizeJPEG = 4 * 1024 * 1024
	DataSizeH264 = 2 * 1024 * 1024
	DataSizeRaw  = 3840 * 2160 * 3
)

// DataSize returns the data area size for a sink object name. The suffix after
// the last ':' (or the last '.') selects the format, case-insensitively.
func DataSize(obj string) (int, error) {
	suffix := obj
	if i := strings.LastIndexByte(suffix, ':'); i >= 0 {
		suffix = suffix[i+1:]
	} else if i := strings.LastIndexByte(suffix, '.'); i >= 0 {
		suffix = suffix[i+1:]
	}
	switch strings.ToLower(suffix) {
	case "jpeg":
		return DataSizeJPEG, nil
	case "h264":
		return DataSizeH264, nil
	case "raw":
		return DataSizeRaw, nil
	}
	return 0, fmt.Errorf("invalid memsink object suffix: %q", obj)
}

// layout describes the fields of one us_memsink_shared_s ABI version.
type layout struct {
	version    uint32
	sharedSize int
	dataOffset int

	offsetMagic   int
	offsetVersion int
	offsetID      int
	offsetUsed    int

	offsetClientMagic  int // -1 for v8
	offsetLastClientTS int
	offsetKeyRequested int // -1 for v11
	offsetWantsKey     int // -1 for v8

	offsetWidth  int
	offsetHeight int
	offsetFormat int
	offsetStride int
	offsetOnline int
	offsetKey    int
	offsetGOP    int

	offsetGrabBeginTS   int
	offsetGrabEndTS     int
	offsetEncodeBeginTS int
	offsetEncodeEndTS   int
}

var layoutV8 = layout{
	version:    VersionLegacy,
	sharedSize: SharedSizeLegacy,
	dataOffset: DataOffsetLegacy,

	offsetMagic:   OffsetMagic,
	offsetVersion: OffsetVersion,
	offsetID:      OffsetID,
	offsetUsed:    OffsetUsed,

	offsetClientMagic:  -1,
	offsetLastClientTS: 32,
	offsetKeyRequested: 48,
	offsetWantsKey:     -1,

	offsetWidth:  52,
	offsetHeight: 56,
	offsetFormat: 60,
	offsetStride: 64,
	offsetOnline: 68,
	offsetKey:    69,
	offsetGOP:    72,

	offsetGrabBeginTS:   80,
	offsetGrabEndTS:     96,
	offsetEncodeBeginTS: 112,
	offsetEncodeEndTS:   128,
}

var layoutV11 = layout{
	version:    Version,
	sharedSize: SharedSize,
	dataOffset: DataOffset,

	offsetMagic:   OffsetMagic,
	offsetVersion: OffsetVersion,
	offsetID:      OffsetID,
	offsetUsed:    OffsetUsed,

	offsetClientMagic:  OffsetClientMagic,
	offsetLastClientTS: OffsetLastClientTS,
	offsetKeyRequested: -1,
	offsetWantsKey:     OffsetWantsKey,

	offsetWidth:  OffsetWidth,
	offsetHeight: OffsetHeight,
	offsetFormat: OffsetFormat,
	offsetStride: OffsetStride,
	offsetOnline: OffsetOnline,
	offsetKey:    OffsetKey,
	offsetGOP:    OffsetGOP,

	offsetGrabBeginTS:   OffsetGrabBeginTS,
	offsetGrabEndTS:     OffsetGrabEndTS,
	offsetEncodeBeginTS: OffsetEncodeBeginTS,
	offsetEncodeEndTS:   OffsetEncodeEndTS,
}

func layoutForVersion(version uint32) (layout, bool) {
	switch version {
	case VersionLegacy:
		return layoutV8, true
	case Version:
		return layoutV11, true
	default:
		return layout{}, false
	}
}

// layoutForFileSize infers the ABI from the shared-memory object size. This is
// needed before the server has written magic/version into a freshly created
// object: ftruncate() already sets the final size, and the two supported
// layouts have different header sizes.
func layoutForFileSize(fileSize, dataSize int) (layout, bool) {
	switch fileSize - dataSize {
	case SharedSizeLegacy:
		return layoutV8, true
	case SharedSize:
		return layoutV11, true
	default:
		return layout{}, false
	}
}
