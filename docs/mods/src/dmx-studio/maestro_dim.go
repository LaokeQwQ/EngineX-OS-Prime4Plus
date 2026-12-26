//go:build !officialhelper

package dmxstudio

import (
	"encoding/binary"
	"math"
)

type dimState struct {
	Global int `json:"global"` // last level sent over live OSC
}

// oscFloat encodes an OSC message with one float32 argument.
func oscFloat(address string, value float32) []byte {
	packet := oscString(nil, address)
	packet = oscString(packet, ",f")
	return binary.BigEndian.AppendUint32(packet, math.Float32bits(value))
}
