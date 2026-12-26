package rekordbox

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Construct our own bodies, including non-default values. This separate
// long-division implementation deliberately does not call the reader's CRC.
func testSettingCRC(p []byte) uint16 {
	var r uint32
	for _, x := range p {
		for bit := 7; bit >= 0; bit-- {
			r = r<<1 | uint32(x>>bit&1)
			if r&0x10000 != 0 {
				r ^= 0x11021
			}
		}
	}
	for i := 0; i < 16; i++ {
		r <<= 1
		if r&0x10000 != 0 {
			r ^= 0x11021
		}
	}
	return uint16(r)
}

func settingFixture(n string, ext int, edit func([]byte)) []byte {
	brand := "PIONEER"
	size := 40
	switch n {
	case "DEVSETTING.DAT":
		brand = "PIONEER DJ"
		size = 32
	case "DJMMYSETTING.DAT":
		brand = "PioneerDJ"
		size = 52
	}
	p := make([]byte, 104+size+ext+4)
	binary.LittleEndian.PutUint32(p, 96)
	copy(p[4:36], brand)
	copy(p[36:68], "rekordbox")
	copy(p[68:100], "0.001")
	binary.LittleEndian.PutUint32(p[100:104], uint32(size+ext))
	b := p[104 : len(p)-4]
	switch n {
	case "MYSETTING.DAT":
		binary.LittleEndian.PutUint32(b, 0x12345678)
		b[4] = 2
		b[8] = 0x81
		b[9] = 0x85
		b[10] = 0x80
		b[11] = 0x88
		b[12] = 0x82
		b[14] = 0x82
		b[15] = 0x81
		b[16] = 0x80
		b[20] = 0x81
		b[21] = 0x81
		b[22] = 0x81
		b[23] = 0x80
		b[24] = 0x82
		b[25] = 0x82
		b[26] = 0x80
		b[29] = 0x81
		b[32] = 0x81
		b[33] = 0x80
		b[34] = 0x81
		b[35] = 0x81
		b[36] = 0x83
		b[37] = 0x81
	case "MYSETTING2.DAT":
		copy(b, []byte{0x82, 0x83, 0x84, 0x85, 0x81})
		b[10] = 0x81
		b[12] = 0x87
	case "DEVSETTING.DAT":
		b[9] = 2
		b[10] = 4
		b[12] = 2
		b[13] = 2
	case "DJMMYSETTING.DAT":
		copy(b[12:], []byte{0x81, 0x82, 0x81, 0x81, 0x81, 0x80, 0x80, 0x82, 0x8f, 0x81, 0x80, 0x82, 0x82})
	}
	if edit != nil {
		edit(b)
	}
	covered := b
	if n == "DJMMYSETTING.DAT" {
		covered = p[:len(p)-4]
	}
	binary.LittleEndian.PutUint16(p[len(p)-4:], testSettingCRC(covered))
	return p
}

func knownSetting[T comparable](t *testing.T, got Preference[T], want T) {
	t.Helper()
	if !got.Set || got.Value != want {
		t.Fatalf("%+v, want present %v", got, want)
	}
}
func TestPioneerSettingDAT(t *testing.T) {
	if got := settingCRC([]byte("123456789")); got != 0x31c3 {
		t.Fatalf("CRC vector: %04x", got)
	}
	for _, name := range []string{"MYSETTING.DAT", "MYSETTING2.DAT", "DEVSETTING.DAT", "DJMMYSETTING.DAT"} {
		t.Run(name, func(t *testing.T) {
			for _, ext := range []int{0, 16} {
				p := settingFixture(name, ext, nil)
				before := bytes.Clone(p)
				f, err := ParseSettingDAT(p)
				if err != nil || f.Filename != name || !bytes.Equal(before, p) {
					t.Fatalf("%+v / %v", f, err)
				}
				switch name {
				case "MYSETTING.DAT":
					v := f.Player
					knownSetting(t, v.OnAir, true)
					knownSetting(t, v.LCDBrightness, 5)
					knownSetting(t, v.AutoCueLevel, "memory")
					knownSetting(t, v.JogRingBrightness, "bright")
					knownSetting(t, v.JogIndicator, true)
					knownSetting(t, v.SlipFlashing, false)
					knownSetting(t, v.SlotIllumination, "dark")
					knownSetting(t, v.EjectLock, true)
					knownSetting(t, v.Sync, true)
					knownSetting(t, v.PlayMode, "continue")
					knownSetting(t, v.QuantizeBeats, "1/4")
					knownSetting(t, v.HotCueAutoLoad, "rekordbox")
					knownSetting(t, v.HotCueColor, false)
					knownSetting(t, v.NeedleLock, true)
					knownSetting(t, v.TimeMode, "remain")
					knownSetting(t, v.JogMode, "cdj")
					knownSetting(t, v.MasterTempo, true)
					knownSetting(t, v.PhaseMeter, "type2")
					knownSetting(t, v.Language, "fr")
					if v.LanguageCode != 0x82 {
						t.Fatal(v.LanguageCode)
					}
				case "MYSETTING2.DAT":
					v := f.PlayerDisplay
					knownSetting(t, v.VinylSpeedAdjust, "release")
					knownSetting(t, v.JogDisplay, "artwork")
					knownSetting(t, v.PadBrightness, 4)
					knownSetting(t, v.JogLCDBrightness, 5)
					knownSetting(t, v.WaveformDivisions, "phrase")
					knownSetting(t, v.WaveformDisplay, "phase-meter")
					knownSetting(t, v.BeatJumpBeats, "64")
					if f.EngineXPreferenceHints().WaveformStyle.Set {
						t.Fatal("display mode is not waveform color")
					}
				case "DEVSETTING.DAT":
					v := f.Device
					knownSetting(t, v.Overview, "full")
					knownSetting(t, v.KeyDisplay, "alphanumeric")
					knownSetting(t, v.WaveformPosition, "left")
					knownSetting(t, v.WaveformStyle, "3band")
				case "DJMMYSETTING.DAT":
					v := f.Mixer
					knownSetting(t, v.FaderCurve, "linear")
					knownSetting(t, v.CrossfaderCurve, "fast-cut")
					knownSetting(t, v.HeadphonesEQ, "pre")
					knownSetting(t, v.HeadphonesMode, "mono-split")
					knownSetting(t, v.BeatFXQuantize, true)
					knownSetting(t, v.MicLowCut, false)
					knownSetting(t, v.TalkoverMode, "advanced")
					knownSetting(t, v.TalkoverDB, -12)
					knownSetting(t, v.MIDIChannel, 16)
					knownSetting(t, v.MIDIButton, "trigger")
					knownSetting(t, v.DisplayBrightness, "white")
					knownSetting(t, v.IndicatorBrightness, 3)
					knownSetting(t, v.LongFaderCurve, "linear")
				}
			}
		})
	}
}

func TestPioneerSettingDirAndHints(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadPioneerSettingsDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"MYSETTING.DAT", "MYSETTING2.DAT", "DEVSETTING.DAT", "DJMMYSETTING.DAT"} {
		if err := os.WriteFile(filepath.Join(dir, name), settingFixture(name, 0, nil), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := ReadPioneerSettingsDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := s.EngineXPreferenceHints()
	knownSetting(t, h.Quantize, false)
	knownSetting(t, h.BeatFXQuantize, true)
	knownSetting(t, h.AutoCue, true)
	knownSetting(t, h.TempoRange, "wide")
	knownSetting(t, h.HotCueAutoLoad, "rekordbox")
	knownSetting(t, h.WaveformStyle, "3band")
	knownSetting(t, h.TimeMode, "remain")
	for _, b := range []byte{0, 2, 5, 0xff} {
		f, e := ParseSettingDAT(settingFixture("DEVSETTING.DAT", 0, func(p []byte) { p[10] = b }))
		if e != nil || f.EngineXPreferenceHints().WaveformStyle.Set {
			t.Fatalf("%x: %+v, %v", b, f, e)
		}
	}
	for val, want := range map[byte]string{1: "blue", 3: "rgb", 4: "3band"} {
		f, e := ParseSettingDAT(settingFixture("DEVSETTING.DAT", 0, func(p []byte) { p[10] = val }))
		if e != nil {
			t.Fatal(e)
		}
		knownSetting(t, f.EngineXPreferenceHints().WaveformStyle, want)
	}
	f, e := ParseSettingDAT(settingFixture("MYSETTING.DAT", 0, func(p []byte) { p[10] = 0; p[25] = 0xfe; p[32] = 0xff; p[34] = 0; p[36] = 0xff }))
	if e != nil || !reflect.DeepEqual(f.EngineXPreferenceHints(), PioneerPreferenceHints{}) {
		t.Fatalf("unknown enums: %+v %v", f, e)
	}
	if err := os.WriteFile(filepath.Join(dir, "MYSETTING.DAT"), settingFixture("MYSETTING2.DAT", 0, nil), 0600); err != nil {
		t.Fatal(err)
	}
	if got, e := ReadPioneerSettingsDir(dir); e == nil || got != nil {
		t.Fatal("wrong filename accepted")
	}
}

func TestPioneerSettingInvalid(t *testing.T) {
	for _, name := range []string{"DEVSETTING.DAT", "MYSETTING.DAT", "MYSETTING2.DAT", "DJMMYSETTING.DAT"} {
		p := settingFixture(name, 0, nil)
		for i := 0; i < len(p); i++ {
			if _, err := ParseSettingDAT(p[:i]); err == nil {
				t.Fatalf("%s prefix %d accepted", name, i)
			}
		}
		for _, off := range []int{0, 4, 36, 100, 104, len(p) - 4} {
			q := bytes.Clone(p)
			q[off] ^= 1
			if _, e := ParseSettingDAT(q); e == nil {
				t.Fatalf("%s corrupt at %d accepted", name, off)
			}
		}
		q := bytes.Clone(p)
		q[68] = '1'
		_, err := ParseSettingDAT(q)
		if (err != nil) != (name == "DJMMYSETTING.DAT") {
			t.Fatalf("%s: wrong CRC header coverage: %v", name, err)
		}
	}
}

func FuzzParseSettingDAT(f *testing.F) {
	for _, n := range []string{"DEVSETTING.DAT", "MYSETTING.DAT", "MYSETTING2.DAT", "DJMMYSETTING.DAT"} {
		f.Add(settingFixture(n, 0, nil))
	}
	f.Add([]byte("settings"))
	f.Fuzz(func(t *testing.T, p []byte) {
		s, e := ParseSettingDAT(p)
		if (e == nil) != (s != nil) {
			t.Fatal("result/error disagree")
		}
		if e == nil {
			count := 0
			for _, yes := range []bool{s.Player != nil, s.PlayerDisplay != nil, s.Device != nil, s.Mixer != nil} {
				if yes {
					count++
				}
			}
			if count != 1 {
				t.Fatal("ambiguous setting kind")
			}
			_ = s.EngineXPreferenceHints()
		}
	})
}
