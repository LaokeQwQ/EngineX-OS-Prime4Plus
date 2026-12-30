package webui

// The two optional parts of a settings copy (#205), each off until the DJ ticks it: the Layout Manager's saved views
// (views.json, #99) and the DJ's own presets of the MIDI Controller Mapper Mod (stock Engine has no MIDI mapping a DJ
// can save). Both leave the source through an allow-list and are checked again where they arrive.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/pkg/mods"
)

const (
	// A receiver that knows the two parts asks for them. An older one refuses a bundle with fields it does not
	// know, so it gets the bundle it always got; an older source ignores the header.
	copyExtrasHeader = "X-EngineX-Copy-Extras"
	copyExtrasValue  = "1, waveforms" // what a receiver takes: saved views and mappings; every waveform style (5.4.0.5-r8)

	copyMidiMod         = "midi-controller-mapper"
	copyMidiMaxPresets  = 16
	copyMidiMaxBytes    = 128 << 10 // all copied presets together; the Mapper reads no preset larger than this
	copyMidiFirstPreset = "pioneer-cdj-400"
)

var copyMidiURL = "http://127.0.0.1:17838/action" // the Mapper's helper; tests point it elsewhere

type copyViews map[string]map[string]any

// What a saved view holds (scViewSnapshot): Engine's layout settings by name, switches, and EngineX settings.
var (
	copyViewNames = []string{"deckStyle", "deckLayout", "deckCount", "waveformCount", "waveformOrientation"}
	copyViewBools = []string{"pads", "fx", "library", "albumArt"}
	copyViewPrefs = map[string]string{ // view key -> EngineX setting
		"scWave": "waveform", "scUIScale": "uiScale", "scTracklistWaveform": "tracklistWaveform", "scDualColumn": "browserDualColumn",
		"scCueCountdown": "cueCountdown", "scBeatJumpPads": "beatJumpPads", "scSwapLoopOrder": "swapLoopOrder",
	}
	// A setting name of Engine's: no dot, colon or @, so it cannot be a URL, an address or an account.
	copyViewName = lazyre.New(`^[A-Za-z0-9 +\-/&()_]{1,64}$`)
)

func copyViewValue(key string, v any) bool {
	text, isText := v.(string)
	_, isBool := v.(bool)
	switch {
	case slices.Contains(copyViewNames, key):
		return isText && copyViewName.MatchString(text)
	case slices.Contains(copyViewBools, key):
		return isBool
	case key == "scWave":
		return isText && slices.Contains(uiWaveforms, text)
	case key == "scUIScale":
		n, err := strconv.Atoi(text)
		return isText && err == nil && slices.Contains(uiUIScales, n)
	case copyViewPrefs[key] != "":
		return isBool
	}
	return false
}

// copyViewSupported: a key that does nothing on this model. board "" keeps everything.
func copyViewSupported(key, board string) bool {
	switch {
	case board == "":
		return true
	case key == "albumArt": // only the portrait screen shows the switch (PlanckGUI.views.isPortrait)
		return board == "SYSTEMONE"
	case key == "scBeatJumpPads": // part of a view on Mixstream alone (scViewSnapshot)
		return mixstreamBoards[board]
	case copyViewPrefs[key] != "":
		return copyUISupported(copyViewPrefs[key], board)
	}
	return true
}

// cleanCopyViews keeps what a view may carry on board; the second result names what was left out.
func cleanCopyViews(in copyViews, board string) (copyViews, []string) {
	out := copyViews{}
	left := map[string]bool{}
	for slot, snap := range in {
		if n, err := strconv.Atoi(slot); err != nil || n < 1 || n > 5 || slot != strconv.Itoa(n) {
			continue
		}
		kept := map[string]any{}
		for key, value := range snap {
			if copyViewValue(key, value) && copyViewSupported(key, board) {
				kept[key] = value
			} else if copyViewName.MatchString(key) {
				left[key] = true
			}
		}
		if len(kept) > 0 {
			out[slot] = kept
		}
	}
	if len(out) == 0 {
		out = nil
	}
	return out, slices.Sorted(maps.Keys(left))
}

func (s *Server) exportCopyViews() copyViews {
	s.uiMu.Lock()
	v := s.readViewsLocked()
	s.uiMu.Unlock()
	out, _ := cleanCopyViews(v.Views, imagePrefix(deviceCompatible()))
	return out
}

// planCopyViewsLocked returns views.json as a copy leaves it, nil when it stays as it is. A copied view replaces the
// same number; the others and the selected number stay. The selected view is applied over the settings at every
// Engine start, so where it keeps a copied setting and was not replaced, it takes the copied value: without that the
// old view put the old waveform style or UI Scale back. uiMu held.
func (s *Server) planCopyViewsLocked(next uiSettings, ui map[string]json.RawMessage, copied copyViews) ([]byte, error) {
	v := s.readViewsLocked()
	changed := false
	for slot, snap := range copied {
		v.Views[slot] = snap
		changed = true
	}
	active := strconv.Itoa(v.Active)
	if snap := v.Views[active]; snap != nil && copied[active] == nil && len(ui) > 0 {
		b, err := json.Marshal(next)
		if err != nil {
			return nil, err
		}
		var settings map[string]any
		if err := json.Unmarshal(b, &settings); err != nil {
			return nil, err
		}
		for key, setting := range copyViewPrefs {
			have, kept := snap[key]
			if !kept || ui[setting] == nil || !copyUISupported(setting, imagePrefix(deviceCompatible())) {
				continue
			}
			want := settings[setting]
			if n, ok := want.(float64); ok {
				want = strconv.FormatFloat(n, 'f', -1, 64)
			}
			if copyViewValue(key, want) && have != want {
				snap[key], changed = want, true
			}
		}
	}
	if !changed {
		return nil, nil
	}
	return v.file()
}

type copyMidi struct {
	Presets  map[string]json.RawMessage `json:"presets"` // by preset id
	Selected string                     `json:"selected,omitempty"`
}

// copyShape lists the keys of a preset that may leave the deck; nil is a value or a list of values, "*" any name.
// Free prose (description, vendor, the LED note) stays behind.
type copyShape map[string]copyShape

var copyPresetShape = copyShape{
	"id": nil, "name": nil, "version": nil, "model": nil, "midiChannel": nil, "malformedLimit": nil, "stormLimitPerSec": nil, "rateLimitHz": nil,
	"match": {"alsaClientPatterns": nil, "usbIds": nil},
	"jog": {"encoding": nil, "touchNote": nil, "scratchCc": nil, "pitchBendCc": nil, "centerValue": nil, "maxOffset": nil,
		"scratchSensitivitySecPerSec": nil, "pitchBendMaxAmount": nil, "modeDefault": nil},
	"tempoSlider": {"cc": nil, "encoding": nil, "invert": nil, "softTakeover": nil, "msbCc": nil, "lsbCc": nil, "pickupThreshold": nil, "neutralDeadband": nil},
	"controls":    {"*": {"type": nil, "number": nil, "label": nil, "action": nil, "encoding": nil, "deck": nil}},
}

var (
	copyPresetID = lazyre.New(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`) // the Mapper's own rule
	// A URL, e-mail or other account name, host name, IP address or key-like run.
	copyPrivateText = lazyre.New(`(?i)://|@|www\.|\b\d{1,3}(\.\d{1,3}){3}\b|[0-9a-f]{0,4}:[0-9a-f]{0,4}:[0-9a-f]|\b[a-z0-9-]+\.(com|net|org|io|de|me|app|dev|local|lan)\b|[a-z0-9]{32,}`)
)

var errCopyPrivate = errors.New("preset holds a web address, account or key")

// filterCopyJSON rewrites raw with only the keys of shape, in their own order (the Mapper reads controls in order).
func filterCopyJSON(raw json.RawMessage, shape copyShape) ([]byte, error) {
	if shape == nil {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		list, isList := v.([]any)
		if !isList {
			list = []any{v}
		}
		for _, item := range list {
			switch x := item.(type) {
			case map[string]any, []any:
				return nil, errors.New("unexpected preset value")
			case string:
				if copyPrivateText.MatchString(x) {
					return nil, errCopyPrivate
				}
			}
		}
		var out bytes.Buffer
		err := json.Compact(&out, raw)
		return out.Bytes(), err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil, errors.New("unexpected preset value")
	}
	out := []byte{'{'}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		if seen[key] { // one reader takes the last, another merges them: neither is what was checked
			return nil, errors.New("duplicate preset key")
		}
		seen[key] = true
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		sub, known := shape[key]
		if !known {
			if sub, known = shape["*"]; known && copyPrivateText.MatchString(key) {
				return nil, errCopyPrivate
			}
		}
		if !known {
			continue
		}
		cleaned, err := filterCopyJSON(value, sub)
		if err != nil {
			return nil, err
		}
		name, _ := json.Marshal(key)
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(append(append(out, name...), ':'), cleaned...)
	}
	return append(out, '}'), nil
}

// cleanCopyPreset returns what of one preset may travel. The Mapper validates it in full when it loads it.
func cleanCopyPreset(raw []byte) (string, json.RawMessage, bool) {
	if len(raw) > copyMidiMaxBytes || !json.Valid(raw) {
		return "", nil, false
	}
	out, err := filterCopyJSON(raw, copyPresetShape)
	if err != nil {
		return "", nil, false
	}
	var p struct {
		ID       string         `json:"id"`
		Name     string         `json:"name"`
		Jog      map[string]any `json:"jog"`
		Tempo    map[string]any `json:"tempoSlider"`
		Controls map[string]struct {
			Type   string `json:"type"`
			Number *int   `json:"number"`
			Action string `json:"action"`
		} `json:"controls"`
	}
	if json.Unmarshal(out, &p) != nil || !copyPresetID.MatchString(p.ID) || strings.Contains(p.ID, "..") ||
		strings.TrimSpace(p.Name) == "" || p.Jog == nil || p.Tempo == nil || len(p.Controls) == 0 || len(p.Controls) > 256 {
		return "", nil, false
	}
	for _, c := range p.Controls {
		if c.Type != "note" && c.Type != "cc" || c.Number == nil || *c.Number < 0 || *c.Number > 127 || c.Action == "" {
			return "", nil, false
		}
	}
	return p.ID, out, true
}

// copyMidiState is where the Mapper keeps its settings and the DJ's presets (start.sh, ENGINEX_MOD_STATE).
func (s *Server) copyMidiState() string {
	state := os.Getenv("ENGINEX_MOD_STATE")
	if state == "" {
		state = filepath.Join(filepath.Dir(s.uiDir()), "mods-state")
	}
	return filepath.Join(state, copyMidiMod)
}

type copyPresetFile struct {
	name, id string
	raw      []byte
}

// readCopyPresets lists a preset folder in the Mapper's order: of two files with one id, the later one counts.
func readCopyPresets(dir string) []copyPresetFile {
	entries, _ := os.ReadDir(dir)
	var files []copyPresetFile
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, copyMidiMaxBytes+1))
		f.Close()
		var head struct {
			ID string `json:"id"`
		}
		if err != nil || len(raw) > copyMidiMaxBytes || json.Unmarshal(raw, &head) != nil {
			continue
		}
		files = append(files, copyPresetFile{entry.Name(), head.ID, raw})
	}
	return files
}

// copyMidiModPresets reports whether the Mapper is installed, and the ids of the presets it ships (a user file cannot replace one).
func (s *Server) copyMidiModPresets() (bool, map[string]bool) {
	list, err := mods.NewManager(s.mediaRoot(), s.uiDir()).Discover()
	if err != nil {
		return false, nil
	}
	for _, mod := range list {
		if mod.ID == copyMidiMod && mod.Valid {
			shipped := map[string]bool{}
			for _, f := range readCopyPresets(filepath.Join(mod.Dir, "presets")) {
				shipped[f.id] = true
			}
			return true, shipped
		}
	}
	return false, nil
}

// limitCopyMidi keeps the presets that fit, by id, and the selection only when its preset is among them.
func limitCopyMidi(presets map[string]json.RawMessage, selected string) (*copyMidi, []string) {
	out := &copyMidi{Presets: map[string]json.RawMessage{}}
	var left []string
	size := 0
	for _, id := range slices.Sorted(maps.Keys(presets)) {
		if len(out.Presets) == copyMidiMaxPresets || size+len(presets[id]) > copyMidiMaxBytes {
			left = append(left, id)
			continue
		}
		out.Presets[id], size = presets[id], size+len(presets[id])
	}
	if len(out.Presets) == 0 {
		return nil, left
	}
	if out.Presets[selected] != nil {
		out.Selected = selected
	}
	return out, left
}

// exportCopyMidi is the DJ's own presets, nil when there is none. The selected preset goes along only when it is one
// of them: port, target deck and the Mod's switch belong to the deck.
func (s *Server) exportCopyMidi() *copyMidi {
	state := s.copyMidiState()
	_, shipped := s.copyMidiModPresets()
	presets := map[string]json.RawMessage{}
	for _, f := range readCopyPresets(filepath.Join(state, "presets")) {
		if id, cleaned, ok := cleanCopyPreset(f.raw); ok && !shipped[id] {
			presets[id] = cleaned
		}
	}
	var config struct {
		PresetID string `json:"presetId"`
	}
	if b, err := os.ReadFile(filepath.Join(state, "config.json")); err == nil {
		_ = json.Unmarshal(b, &config)
	}
	out, _ := limitCopyMidi(presets, config.PresetID)
	return out
}

type copyExtras struct {
	views        copyViews
	midi         *copyMidi
	skippedViews []string
	skippedMidi  []string
	noMapper     bool
}

// copyExtrasFor checks the two parts of a received bundle for this deck.
func (s *Server) copyExtrasFor(bundle copyBundle) copyExtras {
	var e copyExtras
	e.views, e.skippedViews = cleanCopyViews(bundle.Views, imagePrefix(deviceCompatible()))
	if bundle.Midi == nil || len(bundle.Midi.Presets) == 0 {
		return e
	}
	installed, shipped := s.copyMidiModPresets()
	if !installed {
		e.noMapper = true
		return e
	}
	presets := map[string]json.RawMessage{}
	for id, raw := range bundle.Midi.Presets {
		if got, cleaned, ok := cleanCopyPreset(raw); ok && got == id && !shipped[id] {
			presets[id] = cleaned
		} else if copyPresetID.MatchString(id) {
			e.skippedMidi = append(e.skippedMidi, id)
		}
	}
	midi, left := limitCopyMidi(presets, bundle.Midi.Selected)
	e.midi = midi
	e.skippedMidi = append(e.skippedMidi, left...)
	sort.Strings(e.skippedMidi)
	return e
}

// chosenCopyExtras is what the DJ ticked, of what this deck can take.
func (s *Server) chosenCopyExtras(bundle copyBundle, in copyControl) (copyViews, *copyMidi) {
	e := s.copyExtrasFor(bundle)
	if !in.IncludeViews {
		e.views = nil
	}
	if !in.IncludeMidi {
		e.midi = nil
	}
	return e.views, e.midi
}

// copyMidiTargets names the files a copy writes or removes: <id>.json, and any other file holding the same id.
func (s *Server) copyMidiTargets(m *copyMidi) []string {
	names := map[string]bool{}
	for id := range m.Presets {
		names[id+".json"] = true
	}
	for _, f := range readCopyPresets(filepath.Join(s.copyMidiState(), "presets")) {
		if m.Presets[f.id] != nil {
			names[f.name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// snapshotCopyExtras records what a copy is about to replace; a part it leaves alone is not recorded, so Undo leaves
// it alone too. views is the planned views.json.
func (s *Server) snapshotCopyExtras(snap *copyUndo, views []byte, midi *copyMidi) error {
	if views != nil {
		file, err := snapshotCopyFile(filepath.Join(s.uiDir(), viewsFile))
		if err != nil {
			return err
		}
		snap.Views = &file
	}
	if midi == nil {
		return nil
	}
	state := s.copyMidiState()
	snap.MidiPresets = map[string]copyFileSnapshot{}
	for _, name := range s.copyMidiTargets(midi) {
		file, err := snapshotCopyFile(filepath.Join(state, "presets", name))
		if err != nil {
			return err
		}
		snap.MidiPresets[name] = file
	}
	if midi.Selected != "" {
		file, err := snapshotCopyFile(filepath.Join(state, "config.json"))
		if err != nil {
			return err
		}
		snap.MidiConfig = &file
	}
	return nil
}

func (s *Server) applyCopyMidi(m *copyMidi) error {
	if m == nil {
		return nil
	}
	dir := filepath.Join(s.copyMidiState(), "presets")
	for _, name := range s.copyMidiTargets(m) {
		id := strings.TrimSuffix(name, ".json")
		file := copyFileSnapshot{} // another file with a copied id goes
		if raw := m.Presets[id]; raw != nil {
			file = copyFileSnapshot{Present: true, Mode: 0o644, Bytes: raw}
		}
		if err := restoreCopyFile(filepath.Join(dir, name), file); err != nil {
			return err
		}
	}
	return s.tellCopyMidiMapper(m.Selected)
}

// tellCopyMidiMapper has a running helper load the presets and take the selection (it keeps both in memory and would
// write its own back); a stopped one reads config.json at its next start.
func (s *Server) tellCopyMidiMapper(selected string) error {
	request := map[string]string{"action": "refresh_devices"}
	if selected != "" {
		request = map[string]string{"action": "configure", "presetId": selected}
	}
	b, _ := json.Marshal(request)
	client := &http.Client{Timeout: 2 * time.Second}
	if response, err := client.Post(copyMidiURL, "application/json", bytes.NewReader(b)); err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		response.Body.Close()
		if response.StatusCode == http.StatusOK {
			return nil
		}
	}
	if selected == "" {
		return nil
	}
	path := filepath.Join(s.copyMidiState(), "config.json")
	config := map[string]any{}
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &config) != nil {
		config = map[string]any{}
	}
	config["presetId"] = selected
	b, err := json.Marshal(config)
	if err != nil {
		return err
	}
	return restoreCopyFile(path, copyFileSnapshot{Present: true, Mode: 0o644, Bytes: b})
}

func (s *Server) restoreCopyExtras(snap copyUndo) error {
	var errs []error
	if snap.Views != nil {
		errs = append(errs, restoreCopyFile(filepath.Join(s.uiDir(), viewsFile), *snap.Views))
	}
	if snap.MidiPresets == nil {
		return errors.Join(errs...)
	}
	state := s.copyMidiState()
	for name, file := range snap.MidiPresets {
		if !plainName(name) || !strings.HasSuffix(name, ".json") {
			errs = append(errs, errors.New("invalid preset name in the undo snapshot"))
			continue
		}
		errs = append(errs, restoreCopyFile(filepath.Join(state, "presets", name), file))
	}
	selected := ""
	if snap.MidiConfig != nil {
		var config struct {
			PresetID string `json:"presetId"`
		}
		_ = json.Unmarshal(snap.MidiConfig.Bytes, &config)
		if selected = config.PresetID; selected == "" {
			selected = copyMidiFirstPreset
		}
	}
	errs = append(errs, s.tellCopyMidiMapper(selected))
	if snap.MidiConfig != nil { // after the helper wrote its own: the old bytes
		errs = append(errs, restoreCopyFile(filepath.Join(state, "config.json"), *snap.MidiConfig))
	}
	return errors.Join(errs...)
}
