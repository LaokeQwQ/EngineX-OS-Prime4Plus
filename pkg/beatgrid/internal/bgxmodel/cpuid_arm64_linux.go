//go:build arm64 && linux

package bgxmodel

import (
	"encoding/binary"
	"os"
)

// detectARM64DotProd keeps ARMv8.2 SDOT opt-in via BGX_ENABLE_SDOT=1 because W8A32 PTQ
// models (such as stage-3b D128) drift under dynamic per-row A8W8 activation quantization.
// SDOT remains compiled and tested for Stage 4 A8W8-QAT weights.
func detectARM64DotProd() bool {
	if os.Getenv("BGX_DISABLE_SDOT") == "1" || os.Getenv("BGX_ENABLE_SDOT") != "1" {
		return false
	}
	return hasHardwareDotProd()
}

func hasHardwareDotProd() bool {
	raw, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return false
	}
	const (
		atNull       = 0
		atHwcap      = 16
		hwcapASIMDDP = 1 << 20
	)
	for i := 0; i+16 <= len(raw); i += 16 {
		tag := binary.LittleEndian.Uint64(raw[i : i+8])
		val := binary.LittleEndian.Uint64(raw[i+8 : i+16])
		if tag == atNull {
			break
		}
		if tag == atHwcap {
			return (val & hwcapASIMDDP) != 0
		}
	}
	return false
}
