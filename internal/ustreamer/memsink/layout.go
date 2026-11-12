// Package memsink implements the client side of the ustreamer shared-memory
// frame sink (us_memsink_shared_s).
package memsink

import (
	"fmt"
	"strings"
)

// Shared memory ABI. The layout is fixed for Linux x86_64 and aarch64 and
// matches ustreamer's src/libs/memsinksh.h (version 11).
const (
	Magic   uint64 = 0xCAFEBABECAFEBABE
	Version uint32 = 11

	// SharedSize is sizeof(us_memsink_shared_s): the data area starts here.
	SharedSize = 176
	// DataOffset is an alias for SharedSize.
	DataOffset = SharedSize
)

// Field offsets inside us_memsink_shared_s.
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
