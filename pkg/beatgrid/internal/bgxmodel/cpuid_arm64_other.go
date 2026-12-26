//go:build arm64 && !linux && !darwin

package bgxmodel

func detectARM64DotProd() bool { return false }
func hasHardwareDotProd() bool { return false }
