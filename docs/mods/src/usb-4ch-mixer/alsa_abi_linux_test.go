//go:build linux

package usb4ch

import (
	"testing"
	"unsafe"
)

func TestALSAPcmUAPISizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		if got := unsafe.Sizeof(sndPcmHwParams{}); got != 604 {
			t.Fatalf("32-bit sndPcmHwParams size = %d, want 604", got)
		}
		if got := unsafe.Sizeof(sndPcmSwParams{}); got != 104 {
			t.Fatalf("32-bit sndPcmSwParams size = %d, want 104", got)
		}
		if got := unsafe.Sizeof(sndXferi{}); got != 12 {
			t.Fatalf("32-bit sndXferi size = %d, want 12", got)
		}
		if ioctlPcmHwParams != 0xc25c4111 || ioctlPcmSwParams != 0xc0684113 || ioctlPcmWritei != 0x400c4150 {
			t.Fatalf("32-bit ioctls mismatch: hw=0x%x sw=0x%x writei=0x%x", ioctlPcmHwParams, ioctlPcmSwParams, ioctlPcmWritei)
		}
	} else {
		if got := unsafe.Sizeof(sndPcmHwParams{}); got != 608 {
			t.Fatalf("64-bit sndPcmHwParams size = %d, want 608", got)
		}
		if got := unsafe.Sizeof(sndPcmSwParams{}); got != 136 {
			t.Fatalf("64-bit sndPcmSwParams size = %d, want 136", got)
		}
		if got := unsafe.Sizeof(sndXferi{}); got != 24 {
			t.Fatalf("64-bit sndXferi size = %d, want 24", got)
		}
		if ioctlPcmHwParams != 0xc2604111 || ioctlPcmSwParams != 0xc0884113 || ioctlPcmWritei != 0x40184150 {
			t.Fatalf("64-bit ioctls mismatch: hw=0x%x sw=0x%x writei=0x%x", ioctlPcmHwParams, ioctlPcmSwParams, ioctlPcmWritei)
		}
	}
	if got := unsafe.Sizeof(tap4Header{}); got != tap4HeaderBytes {
		t.Fatalf("tap4Header size = %d, want %d", got, tap4HeaderBytes)
	}
}
