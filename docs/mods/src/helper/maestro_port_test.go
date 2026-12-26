//go:build !officialhelper

package main

import "testing"

// The Maestro build and the official DMX Studio can be installed side by side.
func TestMaestroHasItsOwnPort(t *testing.T) {
	if port := ports["maestro-dmx-studio"]; port == 0 || port == ports["dmx-studio"] {
		t.Fatalf("maestro-dmx-studio needs its own port, got %d", port)
	}
	if features["maestro-dmx-studio"] == nil {
		t.Fatal("no feature for maestro-dmx-studio")
	}
}
