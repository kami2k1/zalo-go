package inbox

import (
	"encoding/json"
	"strconv"
)

// The PC renderer applies scaleX(-1) before the clockwise rotation.
// A supplied zero is intentional and must suppress JPEG auto-rotation.
func photoOrientation(sources ...map[string]json.RawMessage) uint8 {
	for _, fields := range sources {
		rotation, err := strconv.Atoi(payloadText(fields, "rotation"))
		if err != nil || rotation%90 != 0 {
			continue
		}
		flip, _ := payloadBool(fields, "flip")
		turns := ((rotation/90)%4 + 4) % 4
		if flip {
			return [4]uint8{2, 7, 4, 5}[turns]
		}
		return [4]uint8{1, 6, 3, 8}[turns]
	}
	return 0
}
