package midimapper

import (
	"math"
	"reflect"
	"testing"
)

func TestTemplatesAndSemanticSchema(t *testing.T) {
	f := testMapper(t)
	for _, id := range []string{"pioneer-cdj-400", "generic-decks-34", "generic-layer-b"} {
		p := f.presets[id]
		if p == nil {
			t.Fatal(id, f.presetErrors)
		}
		if _, e := validatePreset(p); e != nil {
			t.Fatal(e)
		}
		if id != "pioneer-cdj-400" && matchesPreset(midiDevice{ClientName: "Generic USB MIDI"}, p) {
			t.Fatal("generic template grabbed an unrelated device")
		}
	}
	if len(f.presetErrors) != 0 || f.presetID != "pioneer-cdj-400" {
		t.Fatal(f.presetErrors, f.presetID)
	}
	for _, spec := range []object{
		{"type": "cc", "number": 0, "action": "toggle_play"}, {"type": "note", "number": 1, "action": "browse_scroll"},
		{"type": "note", "number": 1, "action": "select_deck", "deck": 5}, {"type": "note", "number": 1, "action": "toggle_play", "typo": 5},
		{"type": "cc", "number": 1, "action": "browse_scroll", "encoding": "guess"},
	} {
		p := cloneObject(t, f.currentPreset())
		p["controls"] = object{"c": spec}
		if _, err := validatePreset(p); err == nil {
			t.Fatal(spec)
		}
	}
	for _, ts := range []object{{"cc": 32, "encoding": "cc14"}, {"cc": 15, "lsbCc": 31, "encoding": "cc14"}, {"encoding": "pitchbend14", "cc": 20}, {"encoding": "other"}, {"softTakeover": "false"}} {
		p := cloneObject(t, f.currentPreset())
		p["tempoSlider"] = ts
		if _, err := validatePreset(p); err == nil {
			t.Fatal(ts)
		}
	}
}
func TestRapidTargetChangesReleaseOnOrigin(t *testing.T) {
	f := testMapper(t)
	f.presetID = "generic-decks-34"
	f.enabled = true
	send := func(st, n, v int) { f.processMIDILocked([]int{st, n, v}, 3) }
	send(0x90, 37, 127)
	if b := poll(t, f, 3.01); b["targetDeck"] != 3 || values(b)["cueHold"] != true {
		t.Fatal(b)
	}
	send(0x90, 36, 127)
	send(0x90, 47, 127)
	send(0x90, 38, 127)
	send(0x90, 46, 127)
	send(0x90, 47, 127)
	send(0x90, 37, 0) // old note-off must not lift Cue on deck 4
	a := poll(t, f, 3.02)
	if a["targetDeck"] != 3 || !reflect.DeepEqual(a["actions"], []object{{"action": "toggle_play"}}) {
		t.Fatal(a)
	}
	b := poll(t, f, 3.03)
	if b["targetDeck"] != 3 || !reflect.DeepEqual(values(b), object{"cueHold": false}) {
		t.Fatal(b)
	}
	c := poll(t, f, 3.04)
	if c["targetDeck"] != 4 || !reflect.DeepEqual(c["actions"], []object{{"action": "loop_in"}}) {
		t.Fatal(c)
	}
	d := poll(t, f, 3.05)
	if d["targetDeck"] != 4 || values(d)["cueHold"] != nil || d["seq"] != int64(0) {
		t.Fatal(d)
	}
	for deck := 1; deck <= 4; deck++ {
		action(t, f, object{"action": "configure", "targetDeck": deck})
		if f.targetDeck != deck {
			t.Fatal(f.targetDeck)
		}
	}
}
func TestHandoffRejectsOldFaderFeedback(t *testing.T) {
	f := testMapper(t)
	f.enabled = true
	poll(t, f, 2)
	f.switchDeckLocked(4)
	f.processMIDILocked([]int{0xb0, 29, 64}, 2.1)
	if f.faderSeen {
		t.Fatal("fader processed before destination feedback")
	}
	if _, err := f.pollBridgeLocked(object{"speed": 0.15}, nil, nil, 2.2); err != nil {
		t.Fatal(err)
	}
	if !f.waitForDeckState || num(f.deckState, "speed", 0) != .5 {
		t.Fatal(f.deckState)
	}
	if _, err := f.pollBridgeLocked(object{"speed": 0.85}, nil, nil, 2.3); err != nil {
		t.Fatal(err)
	}
	if f.waitForDeckState || num(f.deckState, "speed", 0) != .85 {
		t.Fatal(f.deckState)
	}
	f.processMIDILocked([]int{0xb0, 29, 64}, 2.4)
	if f.pendingValues["speed"] != nil {
		t.Fatal("early fader pickup")
	}
}
func TestUnplugDiscardsPendingWorkAcrossTargets(t *testing.T) {
	f := testMapper(t)
	f.enabled = true
	f.connected = true
	f.connectedClient = 20
	f.connectedPort = 0
	f.processMIDILocked([]int{0x90, 1, 100}, 2)
	poll(t, f, 2.1)
	f.processMIDILocked([]int{0x90, 0, 100}, 2.2)
	f.switchDeckLocked(4)
	f.pendingValues["setPosNorm"] = .9
	f.pendingActions = append(f.pendingActions, object{"action": "toggle_play"})
	if !f.simulateDisconnectLocked(20, 0) {
		t.Fatal("unplug ignored")
	}
	if status(t, f)["safetyReleasePending"] != true {
		t.Fatal("panel could stop before safety release")
	}
	b := poll(t, f, 2.3)
	if b["enabled"] != false || b["targetDeck"] != 3 || !reflect.DeepEqual(values(b), releaseValues()) || len(b["actions"].([]object)) > 0 {
		t.Fatal(b)
	}
	if b = poll(t, f, 2.4); b["seq"] != int64(0) {
		t.Fatal(b)
	}
}
func TestSemanticTempoInputs(t *testing.T) {
	f := testMapper(t)
	f.presetID = "generic-decks-34"
	f.enabled = true
	ts := obj(f.currentPreset()["tempoSlider"])
	ts["softTakeover"] = false
	for _, word := range []int{0, 1, 8192, 16382, 16383} {
		f.dispatchSeqLocked(makeInput(14, 0, 20, word), 3)
		v := num(values(poll(t, f, 3.1)), "speed", -1)
		want := float64(word) / 16383
		if word == 8192 {
			want = .5
		}
		near(t, v, want, 0.00001)
	}
	p := f.currentPreset()
	p["midiChannel"] = "any"
	f.hasMSB = [16]bool{}
	f.processMIDILocked([]int{0xb0, 20, 64}, 4)
	f.processMIDILocked([]int{0xb1, 52, 0}, 4)
	if len(f.pendingValues) != 0 {
		t.Fatal("combined halves from different channels")
	}
	f.presetID = "generic-layer-b"
	obj(f.currentPreset()["tempoSlider"])["softTakeover"] = false
	for _, n := range []int{0, 8192, 16383} {
		f.dispatchSeqLocked(makeInput(13, 0, 0, n-8192), 5)
		v := num(values(poll(t, f, 5.1)), "speed", -1)
		want := float64(n) / 16383
		if n == 8192 {
			want = .5
		}
		near(t, v, want, 0.00001)
	}
	for _, n := range []int{0, 8192, 16383} {
		f.dispatchSeqLocked(makeInput(13, 1, 0, n-8192), 5)
		if len(f.pendingValues) != 0 {
			t.Fatal("wrong channel")
		}
	}
	f.dispatchSeqLocked(makeInput(14, 0, 16, 12000), 6)
	if len(f.pendingActions) != 0 {
		t.Fatal("typed 14-bit event triggered unrelated relative CC")
	}
	f.dispatchSeqLocked(makeInput(36, 0, 0, 0), 6)
	f.dispatchSeqLocked(inputEvent{Event: seqEvent{Type: 130}, Payload: []byte{0xf0, 0x7e, 0x7f, 0xf7}}, 6)
	if f.malformedCount != 0 {
		t.Fatal(f.malformedCount)
	}
	if f.processMIDILocked([]int{0x90, 37}, 6) || f.pendingValues["cueHold"] != nil {
		t.Fatal("short note accepted")
	}
}
func FuzzGeneratedPitchAndRelative(f *testing.F) {
	for _, v := range []uint16{0, 1, 8191, 8192, 16383, 65535} {
		f.Add(v, uint8(0))
	}
	f.Fuzz(func(t *testing.T, v uint16, ch uint8) {
		word := int(v & 0x3fff)
		c := int(ch & 15)
		raw := decodeSeqMIDI(makeInput(13, c, 0, word-8192))
		if len(raw) != 3 || raw[0] != 0xe0|c || raw[1]|raw[2]<<7 != word {
			t.Fatal(raw)
		}
		for _, enc := range []string{"relative_sign_magnitude", "relative_center_64", "relative_2s_complement"} {
			if d := decodeRelativeCC(word&127, enc, 64); math.Abs(float64(d)) > 64 {
				t.Fatal(enc, d)
			}
		}
	})
}
