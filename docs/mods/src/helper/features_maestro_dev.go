//go:build !officialhelper && !maestrohelper

package main

import dmxstudio "github.com/Cd1s/EngineX-OS/docs/mods/src/dmx-studio"

func init() {
	ports["maestro-dmx-studio"] = 17841
	features["maestro-dmx-studio"] = dmxstudio.NewMaestro
}
