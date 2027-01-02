package webui

// Settings copies carry an explicit subset, never a uiStatus response or the
// original settings file. New settings remain private until added here.
import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

var copyUIBools = []string{
	"engineLighting", "soundSwitchQuickAccess", "autoAnalyze", "masterLimiter", "autoGain", "aiBeatgrid", "analyzePlaylist", "outputEq", "outputEqBooth",
	"fourDeckWaveform", "pairedView", "prolinkWaveform", "upfaderEcho",
	"browserDualColumn", "tracklistWaveform", "tapWaveformToPreview", "playlistButtons", "cueCountdown", "swapLoopOrder",
	"stemsEqMode", "eqModeBadges", "showStemsSource", "hotCueParameterStems", "stemsFx", "beatJumpPads", "fineTempoMode", "sdHighSpeed", "rollHideTriplets", "customPadsSplit",
	"autoMix", "autoMixSync", "autoMixReturn",
	"keyShiftPads", "autoGc", "autoSched",
}

var copyUIEnums = map[string][]string{
	"fanMode": uiFanModes, "perfProfile": uiPerfProfiles, "githubMirror": uiGitHubMirrors,
	"language": uiLanguages, "keyboardLayout": []string{"en_US", "ru_RU", "he_IL"}, "waveform": uiWaveforms, "shadowMode": uiShadowModes,
	"quality":        uiQualities,
	"spotifySource":  uiSpotifySources,
	"stemsTarget":    uiStemsTargets,
	"stemsQuality":   uiStemsQualities,
	"streamSortRole": uiStreamSortRoles, "streamSortOrder": uiStreamSortOrders,
	"pioneerFx": uiPioneerFxModes, "colorFxEngine": uiColorFxEngines, "colorFxSlot": uiColorFxSlots, "fxTimeMode": uiFxTimeModes, "reverbOffTail": uiReverbOffTails,
	"jogNudgeCurve": uiJogNudgeCurves, "jogNudgeMax": uiJogNudgeMaxes, "srcMode": uiSrcModes, "trackSound": uiTrackSounds,
	"pioneerFxFilter": uiPioneerFxOverrides, "pioneerFxEcho": uiPioneerFxOverrides, "pioneerFxWash": uiPioneerFxOverrides,
	"pioneerFxNoise": uiPioneerFxOverrides, "pioneerFxReverb": uiPioneerFxOverrides,
	"deckBarAction": uiDeckBarActions, "trackGain": uiTrackGains, "micFx": uiMicFXTypes, "micFxBeats": uiMicFXBeats, "micFx2": uiMicFX2Types, "micEchoBeats": uiMicEchoBeats,
	"stemsEqPast": uiStemsEqPasts, "stemsHome": uiStemsHomes, "stemsComputers": uiStemsComputers, "autoMixBars": uiAutoMixBars, "autoMixReturnBars": uiAutoMixReturnBars, "autoMixStyle": uiAutoMixStyles, "autoMixRange": uiAutoMixRanges,
}

// copyUILists are the fixed-length string lists: exactly count entries, each one of choices.
var copyUILists = map[string]struct {
	count   int
	choices []string
}{
	"mixstreamFx":  {len(uiMixstreamFxDefaults), uiMixstreamFxChoices},
	"padModeSlots": {len(uiPadModeSlotDefaults), uiPadModeSlotChoices},
	"customPads":   {len(uiCustomPadDefaults), uiCustomPadJobs},
	"colorFxSlots": {len(uiColorFxSlotStyleDefaults), uiColorFxSlotStyles},
}

var copyUINumbers = map[string]func(float64) bool{
	"keyShiftCue":    func(n float64) bool { return n == float64(int(n)) && n >= 0 && n <= 8 },
	"playhead":       validPlayhead,
	"bpmDecimals":    func(n float64) bool { return n == 1 || n == 2 },
	"syncGuardPct":   func(n float64) bool { return n == float64(int(n)) && slices.Contains(uiSyncGuardPcts, int(n)) },
	"ledBrightness":  func(n float64) bool { return n == float64(int(n)) && n >= 20 && n <= 100 },
	"uiScale":        func(n float64) bool { return n == float64(int(n)) && slices.Contains(uiUIScales, int(n)) },
	"outputEqLow":    func(n float64) bool { return n == float64(int(n)) && validOutputEQ(int(n)) },
	"outputEqMid":    func(n float64) bool { return n == float64(int(n)) && validOutputEQ(int(n)) },
	"outputEqHigh":   func(n float64) bool { return n == float64(int(n)) && validOutputEQ(int(n)) },
	"micFxAmount":    func(n float64) bool { return n == float64(int(n)) && n >= 0 && n <= 100 },
	"micFx2Amount":   func(n float64) bool { return n == float64(int(n)) && n >= 0 && n <= 100 },
	"fxTimeMs":       func(n float64) bool { return n == float64(int(n)) && n >= 10 && n <= 4000 },
	"fineTempoRange": func(n float64) bool { return n == float64(int(n)) && slices.Contains(uiFineTempoRanges, int(n)) },
}

// PRIME 4+ preferences shared by settings copies and settings.conf backups.
// Only the Mix/Gig switches belong here, never the local performance journal.
func copyPerformanceKey(key string) bool {
	switch key {
	case "rollShiftLayer", "keyPlayHold", "keyPlayScale", "keyPlayGlide", "keyPlayVocal",
		"buildCurve", "buildSpace", "wordPitch", "wordDecay", "relayLatch",
		"streamStemsAuto", "mixMemory", "gigMemory", "dropGuide", "vocalRadar",
		"guideA", "guideB", "guideCueA", "guideCueB", "radarBars":
		return true
	}
	return false
}

func copyUIAllowed(key string) bool {
	_, list := copyUILists[key]
	return copyPerformanceKey(key) || slices.Contains(copyUIBools, key) || copyUIEnums[key] != nil || copyUINumbers[key] != nil || list
}

func copyUIExport(v uiSettings) map[string]json.RawMessage {
	b, _ := json.Marshal(v)
	var all map[string]json.RawMessage
	_ = json.Unmarshal(b, &all)
	for key := range all {
		if !copyUIAllowed(key) {
			delete(all, key)
		}
	}
	// A list that was never set (nil) is absent, not null: the destination keeps its own.
	for key := range copyUILists {
		if string(all[key]) == "null" {
			delete(all, key)
		}
	}
	for key := range copyUIEnums {
		if string(all[key]) == `""` {
			delete(all, key)
		}
	}
	// An uninitialized snapshot can lack a scale or a valid deck number.
	// Omit those values instead of breaking an otherwise usable old copy.
	for _, p := range v.performanceSettings() {
		if !p.assign(p.value()) {
			delete(all, p.name)
		}
	}
	if string(all["fineTempoRange"]) == "0" {
		delete(all, "fineTempoRange")
	}
	if string(all["fxTimeMs"]) == "0" {
		delete(all, "fxTimeMs")
	}
	return all
}

// copyUIForOthers is copyUIExport for another player or a stick. What this model has no use for stays behind: the DJ never
// sees it here, and on another model it would take effect (an old upfader_echo=1 of a PRIME 4 G2 armed Fader Echo on a
// PRIME 4). So does 48 kHz Direct (#464): 5.4.0.4 refuses the whole copy over a value it does not know, and nobody should
// get an output mode that no real unit has run without choosing it. The deck's own undo keeps using copyUIExport.
func copyUIForOthers(v uiSettings) map[string]json.RawMessage {
	return copyUIForBoard(v, imagePrefix(deviceCompatible()))
}

// copyUIForBoard is that for the settings of a unit of the model board.
func copyUIForBoard(v uiSettings, board string) map[string]json.RawMessage {
	all := copyUIExport(v)
	// Accept the old four-slot matrix for imports and Undo, but send only the current per-sweep settings.
	delete(all, "colorFxSlots")
	for key := range all {
		if (board != "" || copyUIPrime4PlusOnly(key)) && !copyUISupported(key, board) {
			delete(all, key)
		}
	}
	if v.SrcMode == "direct" {
		delete(all, "srcMode")
	}
	// Older versions refuse a whole copy over a key they do not know, so Mic 2's keys travel only where they say something:
	// "Same as Mic 1" is what a copy without them means (copyUIMerge), and an amount counts only with an effect of its own.
	if v.MicFX2 != "reverb" && v.MicFX2 != "echo" {
		delete(all, "micFx2Amount")
		if v.MicFX2 != "off" {
			delete(all, "micFx2")
		}
	}
	if v.MicEchoBeats == "off" { // the same for #547
		delete(all, "micEchoBeats")
	}
	for key, usual := range map[string]bool{"autoMix": !v.AutoMix, "autoMixSync": v.AutoMixSync, "autoMixBars": v.AutoMixBars == "4", "autoMixReturn": v.AutoMixReturn, "autoMixReturnBars": v.AutoMixReturnBars == "16", "autoMixStyle": v.AutoMixStyle == "fade", "autoMixRange": v.AutoMixRange == "deck"} { // and for #578
		if usual {
			delete(all, key)
		}
	}
	if v.StemsEqPast != "only" { // and for #541
		delete(all, "stemsEqPast")
	}
	if v.TrackSound != "stock" { // and for Track Sound (#464)
		delete(all, "trackSound")
	}
	if v.StemsHome != "enginex" { // and for #545
		delete(all, "stemsHome")
	}
	if v.StemsComputers != stemsComputersAll { // and for #548
		delete(all, "stemsComputers")
	}
	if !v.PlaylistButtons { // r10 does not know this post-r10 setting; its default must stay absent
		delete(all, "playlistButtons")
	}
	if v.ShowStemsSource { // and for #594
		delete(all, "showStemsSource")
	}
	if !slices.Contains(v.PadModeSlots, "CUSTOM") { // and for #573: the pads say nothing while no button has the mode
		delete(all, "customPads")
		delete(all, "customPadsSplit")
	}
	return all
}

// olderWaveform is the waveform style that versions before 5.4.0.5-r8 show for style: Blue (discussion 567) is Denon there.
func olderWaveform(style string) string {
	if style == "blue" {
		return "denon"
	}
	return style
}

// copyWaveform is the style in ui and what an older version can take in its place, "" where that is the same.
func copyWaveform(ui map[string]json.RawMessage) (style, older string) {
	if json.Unmarshal(ui["waveform"], &style) != nil || olderWaveform(style) == style {
		return style, ""
	}
	return style, olderWaveform(style)
}

// Fork-only controls must not travel from an unidentified source or take effect on another model.
func copyUIPrime4PlusOnly(key string) bool {
	switch key {
	case "fanMode", "perfProfile", "autoGc", "autoSched", "githubMirror", "keyShiftPads", "keyShiftCue", "colorFxSlots":
		return true
	}
	return copyPerformanceKey(key)
}

func copyUISupported(key, board string) bool {
	if copyUIPrime4PlusOnly(key) {
		return board == "PRIME4PLUS"
	}
	c := boardCapabilities(board)
	switch key {
	case "upfaderEcho":
		return c.Mixer && !c.FaderFXKeys
	case "pioneerFx", "colorFxEngine", "colorFxSlot", "fxTimeMode", "fxTimeMs", "reverbOffTail",
		"pioneerFxFilter", "pioneerFxEcho", "pioneerFxWash", "pioneerFxNoise", "pioneerFxReverb":
		return c.Mixer
	case "stemsEqMode", "stemsEqPast", "eqModeBadges":
		return c.StemsEq
	case "playlistButtons":
		return !az04Boards[board] // #601: PRIME 4 G2 and SYSTEM ONE have the buttons themselves
	case "hotCueParameterStems":
		return c.ParameterButtons
	case "stemsFx":
		return c.StemsFX
	case "beatJumpPads":
		return true // Mixstream's on-screen bank; every other board's Shift + LOOP pad mode
	case "fineTempoMode", "fineTempoRange":
		return c.BeatJumpPads
	case "pairedView", "jogNudgeCurve", "jogNudgeMax", "srcMode":
		return playerBoards[board]
	case "fourDeckWaveform", "shadowMode":
		return c.FourDeck
	case "sdHighSpeed":
		return c.SDHighSpeed
	case "outputEq", "outputEqLow", "outputEqMid", "outputEqHigh":
		return c.OutputEQ
	case "outputEqBooth":
		return c.OutputEQBooth
	case "micFx", "micFxAmount", "micFxBeats":
		return c.MicFX
	case "micFx2", "micFx2Amount":
		return c.MicFX2
	case "micEchoBeats":
		return c.MicEchoBeats
	case "trackGain":
		if board == "" {
			return deviceCapabilities(deviceCompatible()).TrackGain
		}
		return c.TrackGain
	case "stemsTarget", "stemsQuality":
		return c.RemoteStems
	}
	return true
}

// Validate the untrusted payload before merging. The enum/range rules are the
// same ones used by uiUpdate; destination-only fields never enter the merge.
func copyUIMerge(current uiSettings, values map[string]json.RawMessage, board string) (uiSettings, []string, error) {
	b, _ := json.Marshal(current)
	var merged map[string]json.RawMessage
	_ = json.Unmarshal(b, &merged)
	var skipped []string
	// A typed scratch field rejects strings for numbers and numbers for
	// booleans. assign also enforces the deck's enums and discrete ranges.
	var checked uiSettings
	performance := checked.performanceSettings()
	for key, raw := range values {
		if !copyUIAllowed(key) {
			return current, nil, fmt.Errorf("setting is not transferable: %s", key)
		}
		valid := false
		if copyPerformanceKey(key) {
			for _, p := range performance {
				if p.name == key {
					valid = strings.TrimSpace(string(raw)) != "null" && json.Unmarshal(raw, p.field) == nil && p.assign(p.value())
					break
				}
			}
		} else if slices.Contains(copyUIBools, key) {
			var v any
			if json.Unmarshal(raw, &v) == nil {
				_, valid = v.(bool)
			}
		} else if enums := copyUIEnums[key]; enums != nil {
			var v string
			choices := enums
			if key == "keyboardLayout" && len(current.KeyboardLayouts) > 0 {
				choices = current.KeyboardLayouts
			}
			valid = json.Unmarshal(raw, &v) == nil && slices.Contains(choices, v)
		} else if list, ok := copyUILists[key]; ok {
			var v []string
			valid = json.Unmarshal(raw, &v) == nil && len(v) == list.count
			for _, entry := range v {
				valid = valid && slices.Contains(list.choices, entry)
			}
		} else {
			var v any
			if json.Unmarshal(raw, &v) == nil {
				if n, ok := v.(float64); ok {
					valid = copyUINumbers[key](n)
				}
			}
		}
		if !valid {
			return current, nil, fmt.Errorf("invalid setting: %s", key)
		}
		if !copyUISupported(key, board) {
			skipped = append(skipped, key)
			continue
		}
		if key == "colorFxEngine" { // Accept old exports, but never restore the retired switch.
			continue
		}
		merged[key] = raw
	}
	// A copy with Mic FX and no setting for Mic 2 comes from a deck whose Mic 2 goes along with Mic 1: one that says nothing
	// because that is the default, or one older than the setting.
	if _, ok := values["micFx2"]; !ok && values["micFx"] != nil && copyUISupported("micFx2", board) {
		merged["micFx2"] = json.RawMessage(`"same"`)
	}
	// Every version that has Stems EQ Mode sends it, so without this key the other deck's knobs make their part louder.
	if _, ok := values["stemsEqPast"]; !ok && values["stemsEqMode"] != nil && copyUISupported("stemsEqPast", board) {
		merged["stemsEqPast"] = json.RawMessage(`"louder"`)
	}
	// Every version sends Auto-Gain.
	if _, ok := values["trackSound"]; !ok && values["autoGain"] != nil {
		merged["trackSound"] = json.RawMessage(`"clean"`)
	}
	for key, usual := range map[string]string{"autoMix": "false", "autoMixSync": "true", "autoMixBars": `"4"`, "autoMixReturn": "true", "autoMixReturnBars": `"16"`, "autoMixStyle": `"fade"`, "autoMixRange": `"deck"`} { // #578: the same
		if _, ok := values[key]; !ok && values["autoGain"] != nil {
			merged[key] = json.RawMessage(usual)
		}
	}
	if _, ok := values["showStemsSource"]; !ok && values["autoGain"] != nil { // #594: the same
		merged["showStemsSource"] = json.RawMessage("true")
	}
	if _, ok := values["stemsHome"]; !ok && values["stemsTarget"] != nil { // #545: every deck that makes Stems its own way sends stemsTarget
		merged["stemsHome"] = json.RawMessage(`"library"`)
	}
	if _, ok := values["stemsComputers"]; !ok && values["stemsTarget"] != nil { // #548: the same
		merged["stemsComputers"] = json.RawMessage(`"one"`)
	}
	b, _ = json.Marshal(merged)
	var result uiSettings
	if err := json.Unmarshal(b, &result); err != nil {
		return current, nil, err
	}
	result.PairedView = false
	if board == "PRIME4PLUS" {
		// Either side can be copied alone, or both sides swapped in one import.
		// Validate the final pair, not an intermediate map iteration.
		if (values["guideA"] != nil || values["guideB"] != nil) &&
			(result.GuideA == result.GuideB || result.GuideA < 1 || result.GuideA > 4 || result.GuideB < 1 || result.GuideB > 4) {
			return current, nil, errors.New("invalid performance deck pair")
		}
		// Only a per-sweep choice in this copy outranks an old four-button matrix;
		// the destination might already have per-sweep selected.
		explicitSweep := values["colorFxSlot"] != nil && result.ColorFxSlot == "per_sweep"
		if values["colorFxSlots"] != nil && !explicitSweep && !slices.Equal(result.ColorFxSlots, uiColorFxSlotStyleDefaults) {
			result.setLegacyColorFxSlots(result.ColorFxSlots)
		}
		result.ColorFxSlots = result.legacyColorFxSlots()
	}
	sort.Strings(skipped)
	return result, skipped, nil
}

// Snapshots are local-only. Preserve bytes, permissions and absence rather than
// reserializing a parsed configuration when rolling back or undoing a copy.
type copyFileSnapshot struct {
	Present bool        `json:"present"`
	Mode    os.FileMode `json:"mode"`
	Bytes   []byte      `json:"bytes"`
}

func snapshotCopyFile(path string) (copyFileSnapshot, error) {
	i, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return copyFileSnapshot{}, nil
	}
	if err != nil {
		return copyFileSnapshot{}, err
	}
	if !i.Mode().IsRegular() || i.Size() > 1<<20 {
		return copyFileSnapshot{}, errors.New("settings snapshot requires a regular file under 1 MiB")
	}
	b, err := os.ReadFile(path)
	return copyFileSnapshot{Present: true, Mode: i.Mode().Perm(), Bytes: b}, err
}

func restoreCopyFile(path string, snap copyFileSnapshot) error {
	if !snap.Present {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return retryAfterReap(customDirFromStatePath(path), func() error {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(path), ".settings-copy-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if err = f.Chmod(snap.Mode); err == nil {
			_, err = f.Write(snap.Bytes)
		}
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		return os.Rename(f.Name(), path)
	})
}
