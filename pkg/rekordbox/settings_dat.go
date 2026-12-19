// Read-only reader for the four Pioneer rekordbox USB preference containers.
package rekordbox

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

const maxSettingsFile = 64 << 10
const settingHeader = 104

// Preference distinguishes a known false/zero value from an unknown or absent one.
type Preference[T any] struct {
	Value T
	Set   bool
}

type PlayerPreferences struct {
	OnAir             Preference[bool]
	Quantize          Preference[bool]
	JogIndicator      Preference[bool]
	SlipFlashing      Preference[bool]
	EjectLock         Preference[bool]
	Sync              Preference[bool]
	HotCueColor       Preference[bool]
	NeedleLock        Preference[bool]
	AutoCue           Preference[bool]
	MasterTempo       Preference[bool]
	LCDBrightness     Preference[int]
	AutoCueLevel      Preference[string]
	JogRingBrightness Preference[string]
	SlotIllumination  Preference[string]
	PlayMode          Preference[string]
	QuantizeBeats     Preference[string]
	HotCueAutoLoad    Preference[string]
	TimeMode          Preference[string]
	JogMode           Preference[string]
	TempoRange        Preference[string]
	PhaseMeter        Preference[string]
	Language          Preference[string]
	LanguageCode      byte // the on-disk enum, not a locale ID
}
type PlayerDisplayPreferences struct {
	VinylSpeedAdjust  Preference[string]
	JogDisplay        Preference[string]
	WaveformDivisions Preference[string]
	WaveformDisplay   Preference[string]
	BeatJumpBeats     Preference[string]
	PadBrightness     Preference[int]
	JogLCDBrightness  Preference[int]
}
type DevicePreferences struct {
	Overview         Preference[string]
	WaveformStyle    Preference[string]
	KeyDisplay       Preference[string]
	WaveformPosition Preference[string]
}
type MixerPreferences struct {
	FaderCurve          Preference[string]
	CrossfaderCurve     Preference[string]
	HeadphonesEQ        Preference[string]
	HeadphonesMode      Preference[string]
	TalkoverMode        Preference[string]
	MIDIButton          Preference[string]
	DisplayBrightness   Preference[string]
	LongFaderCurve      Preference[string]
	BeatFXQuantize      Preference[bool]
	MicLowCut           Preference[bool]
	TalkoverDB          Preference[int]
	MIDIChannel         Preference[int]
	IndicatorBrightness Preference[int]
}

// PioneerSettings collects the available files. Missing files leave nil pointers.
type PioneerSettings struct {
	Player        *PlayerPreferences
	PlayerDisplay *PlayerDisplayPreferences
	Device        *DevicePreferences
	Mixer         *MixerPreferences
}

type SettingFile struct {
	Brand, Software, Version, Filename string
	PioneerSettings                    // exactly one decoded family
}

type PioneerPreferenceHints struct {
	Quantize       Preference[bool]
	AutoCue        Preference[bool]
	BeatFXQuantize Preference[bool]
	WaveformStyle  Preference[string]
	HotCueAutoLoad Preference[string]
	TimeMode       Preference[string]
	TempoRange     Preference[string]
}

// EngineXPreferenceHints never writes a preference. In particular player Quantize
// and mixer Beat FX Quantize are different controls, even if both files exist.
func (s PioneerSettings) EngineXPreferenceHints() (h PioneerPreferenceHints) {
	if p := s.Player; p != nil {
		h.Quantize = p.Quantize
		h.AutoCue = p.AutoCue
		h.HotCueAutoLoad = p.HotCueAutoLoad
		h.TimeMode = p.TimeMode
		h.TempoRange = p.TempoRange
	}
	if p := s.Device; p != nil {
		h.WaveformStyle = p.WaveformStyle
	}
	if p := s.Mixer; p != nil {
		h.BeatFXQuantize = p.BeatFXQuantize
	}
	return h
}

func prefEnum(v, base byte, names ...string) Preference[string] {
	i := int(v) - int(base)
	if i < 0 || i >= len(names) || names[i] == "" {
		return Preference[string]{}
	}
	return Preference[string]{Value: names[i], Set: true}
}
func prefSwitch(b byte) Preference[bool] {
	if b != 0x80 && b != 0x81 {
		return Preference[bool]{}
	}
	return Preference[bool]{Value: b == 0x81, Set: true}
}
func prefNumber(v, base byte, first, count, step int) Preference[int] {
	i := int(v) - int(base)
	if i < 0 || i >= count {
		return Preference[int]{}
	}
	return Preference[int]{Value: first + step*i, Set: true}
}

func settingCRC(data []byte) uint16 {
	var c uint16
	for _, b := range data {
		c ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x1021
			} else {
				c <<= 1
			}
		}
	}
	return c
}

func settingText(p []byte) (string, bool) {
	end := len(p)
	if n := bytes.IndexByte(p, 0); n >= 0 {
		end = n
		for _, c := range p[n:] {
			if c != 0 {
				return "", false
			}
		}
	}
	for _, c := range p[:end] {
		if c < ' ' || c > '~' {
			return "", false
		}
	}
	return string(p[:end]), end > 0
}

// ParseSettingDAT verifies the length and CRC of the complete file before
// interpreting any fields. Extra payload bytes are ignored, but covered by CRC.
func ParseSettingDAT(data []byte) (*SettingFile, error) {
	return parseSettingFile(data, "")
}
func parseSettingFile(data []byte, expected string) (*SettingFile, error) {
	if len(data) < settingHeader+4 || len(data) > maxSettingsFile || binary.LittleEndian.Uint32(data) != 96 {
		return nil, errors.New("settings: invalid header or size")
	}
	n := binary.LittleEndian.Uint32(data[100:])
	if uint64(n) != uint64(len(data)-settingHeader-4) {
		return nil, errors.New("settings: invalid payload length")
	}
	b := data[settingHeader : len(data)-4]
	brand, ok := settingText(data[4:36])
	sw, ok2 := settingText(data[36:68])
	ver, ok3 := settingText(data[68:100])
	if !ok || !ok2 || !ok3 || sw != "rekordbox" {
		return nil, errors.New("settings: unsupported header strings")
	}
	f := &SettingFile{Brand: brand, Software: sw, Version: ver}
	checked := b
	switch brand {
	case "PIONEER DJ":
		if len(b) < 32 {
			return nil, errors.New("settings: short DEVSETTING")
		}
		f.Filename = "DEVSETTING.DAT"
	case "PioneerDJ":
		if len(b) < 52 {
			return nil, errors.New("settings: short DJMMYSETTING")
		}
		f.Filename = "DJMMYSETTING.DAT"
		checked = data[:len(data)-4]
	case "PIONEER":
		if len(b) < 40 {
			return nil, errors.New("settings: short player payload")
		}
		// Both players have identical brand, version and payload size. The
		// original player's eight-byte preamble is absent on MYSETTING2.
		if binary.LittleEndian.Uint32(b) == 0x12345678 {
			if binary.LittleEndian.Uint32(b[4:]) != 2 {
				return nil, errors.New("settings: unsupported player preamble")
			}
			f.Filename = "MYSETTING.DAT"
		} else if expected == "MYSETTING2.DAT" || b[0]&0x80 != 0 || b[1]&0x80 != 0 || b[2]&0x80 != 0 || b[3]&0x80 != 0 || b[4]&0x80 != 0 {
			f.Filename = "MYSETTING2.DAT"
		} else {
			return nil, errors.New("settings: ambiguous player payload")
		}
	default:
		return nil, errors.New("settings: unrecognized brand")
	}
	if expected != "" && f.Filename != expected {
		return nil, fmt.Errorf("settings: expected %s, found %s", expected, f.Filename)
	}
	if binary.LittleEndian.Uint16(data[len(data)-4:]) != settingCRC(checked) {
		return nil, errors.New("settings: checksum mismatch")
	}
	switch f.Filename {
	case "DEVSETTING.DAT":
		f.Device = &DevicePreferences{Overview: prefEnum(b[9], 1, "half", "full"),
			WaveformStyle:    prefEnum(b[10], 1, "blue", "", "rgb", "3band"),
			KeyDisplay:       prefEnum(b[12], 1, "classic", "alphanumeric"),
			WaveformPosition: prefEnum(b[13], 1, "center", "left")}
	case "MYSETTING.DAT":
		f.Player = &PlayerPreferences{
			OnAir:             prefSwitch(b[8]),
			LCDBrightness:     prefNumber(b[9], 0x81, 1, 5, 1),
			Quantize:          prefSwitch(b[10]),
			AutoCueLevel:      prefEnum(b[11], 0x80, "-36", "-42", "-48", "-54", "-60", "-66", "-72", "-78", "memory"),
			Language:          prefEnum(b[12], 0x81, "en", "fr", "de", "it", "nl", "es", "ru", "ko", "zh-Hans", "zh-Hant", "ja", "pt", "sv", "cs", "hu", "da", "el", "tr"),
			LanguageCode:      b[12],
			JogRingBrightness: prefEnum(b[14], 0x80, "off", "dark", "bright"),
			JogIndicator:      prefSwitch(b[15]),
			SlipFlashing:      prefSwitch(b[16]),
			SlotIllumination:  prefEnum(b[20], 0x80, "off", "dark", "bright"),
			EjectLock:         prefSwitch(b[21]),
			Sync:              prefSwitch(b[22]),
			PlayMode:          prefEnum(b[23], 0x80, "continue", "single"),
			QuantizeBeats:     prefEnum(b[24], 0x80, "1", "1/2", "1/4", "1/8"),
			HotCueAutoLoad:    prefEnum(b[25], 0x80, "off", "on", "rekordbox"),
			HotCueColor:       prefSwitch(b[26]),
			NeedleLock:        prefSwitch(b[29]),
			TimeMode:          prefEnum(b[32], 0x80, "elapsed", "remain"),
			JogMode:           prefEnum(b[33], 0x80, "cdj", "vinyl"),
			AutoCue:           prefSwitch(b[34]),
			MasterTempo:       prefSwitch(b[35]),
			TempoRange:        prefEnum(b[36], 0x80, "6", "10", "16", "wide"),
			PhaseMeter:        prefEnum(b[37], 0x80, "type1", "type2"),
		}
	case "MYSETTING2.DAT":
		f.PlayerDisplay = &PlayerDisplayPreferences{
			VinylSpeedAdjust:  prefEnum(b[0], 0x80, "touch-release", "touch", "release"),
			JogDisplay:        prefEnum(b[1], 0x80, "auto", "info", "simple", "artwork"),
			PadBrightness:     prefNumber(b[2], 0x81, 1, 4, 1),
			JogLCDBrightness:  prefNumber(b[3], 0x81, 1, 5, 1),
			WaveformDivisions: prefEnum(b[4], 0x80, "time-scale", "phrase"),
			WaveformDisplay:   prefEnum(b[10], 0x80, "waveform", "phase-meter"),
			BeatJumpBeats:     prefEnum(b[12], 0x80, "1/2", "1", "2", "4", "8", "16", "32", "64"),
		}
	case "DJMMYSETTING.DAT":
		f.Mixer = &MixerPreferences{
			FaderCurve:          prefEnum(b[12], 0x80, "steep-top", "linear", "steep-bottom"),
			CrossfaderCurve:     prefEnum(b[13], 0x80, "constant", "slow-cut", "fast-cut"),
			HeadphonesEQ:        prefEnum(b[14], 0x80, "post", "pre"),
			HeadphonesMode:      prefEnum(b[15], 0x80, "stereo", "mono-split"),
			BeatFXQuantize:      prefSwitch(b[16]),
			MicLowCut:           prefSwitch(b[17]),
			TalkoverMode:        prefEnum(b[18], 0x80, "advanced", "normal"),
			TalkoverDB:          prefNumber(b[19], 0x80, -24, 4, 6),
			MIDIChannel:         prefNumber(b[20], 0x80, 1, 16, 1),
			MIDIButton:          prefEnum(b[21], 0x80, "toggle", "trigger"),
			DisplayBrightness:   prefEnum(b[22], 0x80, "white", "1", "2", "3", "4", "5"),
			IndicatorBrightness: prefNumber(b[23], 0x80, 1, 3, 1),
			LongFaderCurve:      prefEnum(b[24], 0x80, "exponential", "smooth", "linear"),
		}
	}
	return f, nil
}

// ReadPioneerSettingsDir reads only the four fixed names from a PIONEER
// directory. No matching files is fine; a bad present file fails the operation.
func ReadPioneerSettingsDir(pioneerDir string) (*PioneerSettings, error) {
	dir, err := os.OpenRoot(pioneerDir)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var out PioneerSettings
	for _, name := range [...]string{"DEVSETTING.DAT", "MYSETTING.DAT", "MYSETTING2.DAT", "DJMMYSETTING.DAT"} {
		st, err := dir.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() || st.Size() > maxSettingsFile {
			return nil, fmt.Errorf("settings: %s not a small regular file", name)
		}
		f, err := dir.Open(name)
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || !os.SameFile(st, info) {
			f.Close()
			return nil, fmt.Errorf("settings: %s changed during open", name)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxSettingsFile+1))
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		p, err := parseSettingFile(data, name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		switch name {
		case "DEVSETTING.DAT":
			out.Device = p.Device
		case "DJMMYSETTING.DAT":
			out.Mixer = p.Mixer
		case "MYSETTING.DAT":
			out.Player = p.Player
		case "MYSETTING2.DAT":
			out.PlayerDisplay = p.PlayerDisplay
		}
	}
	return &out, nil
}
