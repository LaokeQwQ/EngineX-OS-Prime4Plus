package mods

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// A Mod may play sound into the headphones, and nowhere else (#534), once the DJ has allowed it for that Mod in the Web Console. It writes
// 48 kHz stereo, signed 16 bit, into a named pipe that is there only while it is allowed; the Engine hook (tools/ui-mod/mod_sound.h) plays it.
//
//	<dir>/<id>/pipe     the pipe. The folder comes and goes with it: a Mod that opens a pipe that is not there would otherwise make an ordinary
//	                    file, and fill the unit's memory with it
//	<dir>/.state/<id>   one word for the Mod: on, off (the DJ has not allowed it), none (this unit has no headphones)
//	<dir>/.list         "<level> <id>" per line, for the hook
//
// An EngineX from before this ignores the entry in mod.json.

const (
	soundDirOnUnit = "/run/enginex/mod-sound"
	maxSoundMods   = 4  // as many as the hook has room for (MS_MODS)
	soundLevels    = 10 // 3 dB a step; 10 is as loud as a song in the DJ's cue
)

// ModSound is what the DJ has set for a Mod that asks for the headphones.
type ModSound struct {
	On    bool `json:"on"`
	Level int  `json:"level"`
}

// headphoneBoards are the models with headphones: all but the players SC5000, SC5000M, SC6000 and SC6000M. The hook has the same list, with
// the output each has them on (mod_sound_boards).
var headphoneBoards = []string{"jp11", "jp11s", "jc11", "jc11s", "jc16", "nh08", "nh08s", "nh10", "jp20", "jp21", "jp24", "rmz2"}

// ErrNoHeadphones: the sound of a Mod cannot be switched on here.
var ErrNoHeadphones = errors.New("this unit has no headphones")

func soundDirFor(uiDir string) string {
	if testing.Testing() {
		return filepath.Join(uiDir, "mod-sound") // never the pipes of the machine the tests run on
	}
	return soundDirOnUnit
}

// SoundPipe is where the Mod writes, SoundWord what it can read to know why there is no pipe.
func (m *Manager) SoundPipe(id string) string { return filepath.Join(m.soundDir, id, "pipe") }
func (m *Manager) soundWord(id string) string { return filepath.Join(m.soundDir, ".state", id) }

// HasHeadphones reports whether this unit can play a Mod into its headphones.
func (m *Manager) HasHeadphones() bool { return slices.Contains(headphoneBoards, m.host().board) }

// parseHeadphoneSound reads "headphoneSound" of mod.json: true or false.
func parseHeadphoneSound(raw json.RawMessage) (bool, error) {
	if len(raw) == 0 {
		return false, nil
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, errors.New("headphoneSound must be true or false")
}

// level: what was stored, or the lowest one: the first time a Mod is heard it is quiet.
func (s ModSound) level() int { return min(max(s.Level, 1), soundLevels) }

// canSound: the Mod is in use and asks for the headphones. One that is switched off, not valid or set aside takes nobody's place.
func (mod Mod) canSound() bool {
	return mod.HeadphoneSound && mod.Enabled && mod.Valid && !mod.Quarantined
}

// soundMods are the Mods in use that the DJ has allowed, in the order of their IDs. Those a drive or a quarantine has taken away keep their setting.
func soundMods(list []Mod, state State) []Mod {
	var on []Mod
	for _, mod := range list {
		if s := state.Mods[mod.ID].Sound; s != nil && s.On && mod.canSound() {
			on = append(on, mod)
		}
	}
	slices.SortFunc(on, func(a, b Mod) int { return strings.Compare(a.ID, b.ID) })
	return on
}

// soundPlaces are those of them that play. More than the hook has room for come together when a Mod is switched on again that was allowed before: who has a
// pipe keeps it, so nobody falls silent for a Mod that comes later, and that one waits until a place is free. After a restart nobody has one, and the first
// by ID get them.
func (m *Manager) soundPlaces(on []Mod) []Mod {
	if len(on) <= maxSoundMods {
		return on
	}
	var has, waits []Mod
	for _, mod := range on {
		if m.hasSoundPipe(mod.ID) {
			has = append(has, mod)
		} else {
			waits = append(waits, mod)
		}
	}
	places := append(has, waits...)[:maxSoundMods]
	slices.SortFunc(places, func(a, b Mod) int { return strings.Compare(a.ID, b.ID) })
	return places
}

func (m *Manager) hasSoundPipe(id string) bool {
	st, err := os.Lstat(m.SoundPipe(id))
	return err == nil && st.Mode().Type() == os.ModeNamedPipe
}

// markSoundWaits tells the card which Mods are allowed and have no place.
func (m *Manager) markSoundWaits(list []Mod, state State) {
	on := soundMods(list, state)
	if len(on) <= maxSoundMods {
		return
	}
	places := m.soundPlaces(on)
	for i := range list {
		same := func(mod Mod) bool { return mod.ID == list[i].ID }
		list[i].SoundWaits = slices.ContainsFunc(on, same) && !slices.ContainsFunc(places, same)
	}
}

// SetModSound is the switch and the level on the Mod's card. level 0 leaves it as it is.
func (m *Manager) SetModSound(id string, on *bool, level int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if level < 0 || level > soundLevels {
		return fmt.Errorf("level must be 1 to %d", soundLevels)
	}
	list, err := m.discoverLocked()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(mod Mod) bool { return mod.ID == id })
	if i < 0 {
		return fmt.Errorf("mod %q not found", id)
	}
	if !list[i].HeadphoneSound {
		return fmt.Errorf("mod %q does not ask for the headphones", id)
	}
	state := m.loadStateLocked()
	ms := state.Mods[id]
	sound := ModSound{}
	if ms.Sound != nil {
		sound = *ms.Sound
	}
	was := sound.On
	if on != nil {
		sound.On = *on
	}
	if level > 0 {
		sound.Level = level
	}
	sound.Level = sound.level()
	if sound.On {
		if !m.HasHeadphones() {
			return ErrNoHeadphones
		}
		if !was && list[i].canSound() && len(soundMods(list, state)) >= maxSoundMods {
			return fmt.Errorf("at most %d Mods can play into the headphones", maxSoundMods)
		}
	}
	ms.Sound = &sound
	state.Mods[id] = ms
	if err := m.saveStateLocked(state); err != nil {
		return err
	}
	defer m.lockOverlay()() // engine-ui-guard's own run may still go by the state of before: ours comes after it
	return m.syncSoundLocked(list, state)
}

// syncSoundLocked makes the pipes, the words and the list agree with the Mods. It writes only what is different, and nothing at all on a unit
// where no Mod asks for the headphones.
func (m *Manager) syncSoundLocked(list []Mod, state State) error {
	asks := slices.ContainsFunc(list, func(mod Mod) bool { return mod.HeadphoneSound && mod.Valid })
	if _, err := os.Lstat(m.soundDir); !asks && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	phones := m.HasHeadphones()
	var on []Mod
	if phones && !m.isSafeModeQuarantinedState(state) {
		on = m.soundPlaces(soundMods(list, state))
	}
	if err := os.MkdirAll(filepath.Join(m.soundDir, ".state"), 0o755); err != nil {
		return err
	}
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	// What is no longer allowed goes from the list before its pipe goes, and a pipe is there before the list names it.
	have := map[string]bool{".state": true}
	var text strings.Builder
	for _, mod := range on {
		if err := makeSoundPipe(filepath.Join(m.soundDir, mod.ID)); err != nil {
			keep(err)
			continue
		}
		have[mod.ID] = true
		fmt.Fprintf(&text, "%d %s\n", state.Mods[mod.ID].Sound.level(), mod.ID)
	}
	keep(writeIfOther(filepath.Join(m.soundDir, ".list"), text.String()))
	words := map[string]bool{}
	for _, mod := range list {
		if !mod.HeadphoneSound || !mod.Valid || !mod.Enabled {
			continue
		}
		word := "off"
		if have[mod.ID] {
			word = "on"
		} else if !phones {
			word = "none"
		}
		words[mod.ID] = true
		keep(writeIfOther(m.soundWord(mod.ID), word+"\n"))
	}
	if entries, err := os.ReadDir(m.soundDir); err == nil {
		for _, e := range entries {
			if e.IsDir() && !have[e.Name()] {
				keep(os.RemoveAll(filepath.Join(m.soundDir, e.Name())))
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(m.soundDir, ".state")); err == nil {
		for _, e := range entries {
			if !words[e.Name()] {
				keep(os.Remove(filepath.Join(m.soundDir, ".state", e.Name())))
			}
		}
	}
	return first
}

// soundBeforeStart: a Mod's script finds the pipe and the word when it starts, not a moment later.
func (m *Manager) soundBeforeStart(mod Mod) {
	if !mod.HeadphoneSound {
		return
	}
	state := m.loadStateLocked()
	word := "off"
	if !m.HasHeadphones() {
		word = "none"
	} else if s := state.Mods[mod.ID].Sound; s != nil && s.On && !m.isSafeModeQuarantinedState(state) && m.soundPlaceFor(mod.ID) {
		if err := makeSoundPipe(filepath.Join(m.soundDir, mod.ID)); err == nil {
			word = "on"
		}
	}
	err := os.MkdirAll(filepath.Join(m.soundDir, ".state"), 0o755)
	if err == nil {
		err = writeIfOther(m.soundWord(mod.ID), word+"\n")
	}
	if err != nil {
		log.Printf("mods: %s: headphones: %v", mod.ID, err)
	}
}

// soundPlaceFor: this Mod has its pipe, or fewer than all places are taken.
func (m *Manager) soundPlaceFor(id string) bool {
	if m.hasSoundPipe(id) {
		return true
	}
	entries, err := os.ReadDir(m.soundDir)
	taken := 0
	for _, e := range entries {
		if e.IsDir() && m.hasSoundPipe(e.Name()) {
			taken++
		}
	}
	return taken < maxSoundMods && (err == nil || errors.Is(err, os.ErrNotExist))
}

// makeSoundPipe puts a folder with a pipe in place in one step, unless one is there.
func makeSoundPipe(dir string) error {
	if st, err := os.Lstat(filepath.Join(dir, "pipe")); err == nil && st.Mode().Type() == os.ModeNamedPipe {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dir), ".pipe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := syscall.Mkfifo(filepath.Join(stage, "pipe"), 0o600); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(stage, dir)
}

func writeIfOther(path, text string) error {
	if b, err := os.ReadFile(path); err == nil && string(b) == text {
		return nil
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// soundEnv is what a Mod that asks for the headphones finds in its environment.
func (m *Manager) soundEnv(mod Mod) []string {
	if !mod.HeadphoneSound {
		return nil
	}
	return []string{"ENGINEX_MOD_SOUND=" + m.SoundPipe(mod.ID), "ENGINEX_MOD_SOUND_STATE=" + m.soundWord(mod.ID), "ENGINEX_MOD_SOUND_RATE=" + strconv.Itoa(48000)}
}
