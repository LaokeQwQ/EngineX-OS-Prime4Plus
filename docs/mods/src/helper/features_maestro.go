//go:build maestrohelper

package main

import (
	dmxstudio "github.com/Cd1s/EngineX-OS/docs/mods/src/dmx-studio"
	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

var ports = map[string]int{"maestro-dmx-studio": 17841, "dmx-studio": 17834}
var features = map[string]func(modkit.Env) (modkit.Feature, error){
	"maestro-dmx-studio": dmxstudio.NewMaestro,
	"dmx-studio":         dmxstudio.New,
}
