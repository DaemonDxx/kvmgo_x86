package media

import (
	"bytes"
	"fmt"
)

// profileLevelID extracts the three SPS bytes used in the avc1 codec string.
func profileLevelID(annexB []byte) string {
	startCode := []byte{0, 0, 1}
	for {
		index := bytes.Index(annexB, startCode)
		if index < 0 {
			return ""
		}
		annexB = annexB[index+len(startCode):]
		if len(annexB) < 4 {
			return ""
		}
		if annexB[0]&0x1f == 7 {
			return fmt.Sprintf("%02X%02X%02X", annexB[1], annexB[2], annexB[3])
		}
	}
}
