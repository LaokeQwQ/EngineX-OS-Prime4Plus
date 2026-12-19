//go:build arm64 && darwin

package bgxmodel

import (
	"os"
	"syscall"
)

// detectARM64DotProd keeps ARMv8.2 SDOT opt-in via BGX_ENABLE_SDOT=1 for W8A32 PTQ models.
func detectARM64DotProd() bool {
	if os.Getenv("BGX_DISABLE_SDOT") == "1" || os.Getenv("BGX_ENABLE_SDOT") != "1" {
		return false
	}
	return hasHardwareDotProd()
}

func hasHardwareDotProd() bool {
	v, err := syscall.SysctlUint32("hw.optional.arm.FEAT_DotProd")
	return err == nil && v == 1
}
