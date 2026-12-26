//go:build !maestrohelper

package main

import (
	cpuram "github.com/Cd1s/EngineX-OS/docs/mods/src/cpu-ram-monitor"
	dmxstudio "github.com/Cd1s/EngineX-OS/docs/mods/src/dmx-studio"
	joglogo "github.com/Cd1s/EngineX-OS/docs/mods/src/jog-logo-studio"
	midimapper "github.com/Cd1s/EngineX-OS/docs/mods/src/midi-controller-mapper"
	clubmode "github.com/Cd1s/EngineX-OS/docs/mods/src/minimal-club-mode"
	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
	sampler "github.com/Cd1s/EngineX-OS/docs/mods/src/sampler-pad-studio"
	sequencer "github.com/Cd1s/EngineX-OS/docs/mods/src/sampler-sequencer"
	usb4ch "github.com/Cd1s/EngineX-OS/docs/mods/src/usb-4ch-mixer"
)

var features = map[string]func(modkit.Env) (modkit.Feature, error){
	"dmx-studio":             dmxstudio.New,
	"jog-logo-studio":        joglogo.New,
	"sampler-pad-studio":     sampler.New,
	"sampler-sequencer":      sequencer.New,
	"minimal-club-mode":      clubmode.New,
	"midi-controller-mapper": midimapper.New,
	"cpu-ram-monitor":        cpuram.New,
	"usb-4ch-mixer":          usb4ch.New,
}

var ports = map[string]int{
	"dmx-studio":             17834,
	"jog-logo-studio":        17835,
	"sampler-pad-studio":     17836,
	"minimal-club-mode":      17837,
	"midi-controller-mapper": 17838,
	"sampler-sequencer":      17839,
	"cpu-ram-monitor":        17840,
	"usb-4ch-mixer":          17844,
}
