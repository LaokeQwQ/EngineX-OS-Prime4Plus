//go:build !linux

package dmxstudio

import "errors"

// The decks run Linux; this stub only lets the package build and test on a development machine.
func openALSAMIDISink() (midiSink, error) {
	return nil, errors.New("MIDI clock out needs the ALSA sequencer (Linux)")
}
