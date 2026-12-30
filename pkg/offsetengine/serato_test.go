package offsetengine

import "testing"

// Serato counts from the first MPEG frame and trims nothing (#591): a time moves by what Engine trims.
func TestSeratoToEngine(t *testing.T) {
	lame := func(tag string, rate int) Facts {
		return Facts{Format: "mp3", SampleRate: rate, Tag: tag, F: 1152, Family: "LAME", D: 576, DelayField: true}
	}
	for name, c := range map[string]struct {
		facts Facts
		delta int
		ok    bool
	}{
		"LAME CBR":                  {lame("Info", 44100), 1152 + 576 + 529, true},
		"LAME VBR":                  {lame("Xing", 44100), 2257, true},
		"LAME 48 kHz":               {lame("Info", 48000), 2400, true}, // 50 ms, the earlier of the two rules that fit; at 44.1 kHz the samples are
		"a bare frame at 48 kHz":    {Facts{Format: "mp3", SampleRate: 48000, Tag: "Xing", F: 1152}, 1152, true},
		"a bare Xing frame":         {Facts{Format: "mp3", SampleRate: 44100, Tag: "Xing", F: 1152}, 1152, true},
		"no header":                 {Facts{Format: "mp3", SampleRate: 44100}, 0, true},
		"22.05 kHz is not measured": {Facts{Format: "mp3", SampleRate: 22050, Tag: "Info", F: 576, Family: "LAME", D: 576, DelayField: true}, 0, false},
		"32 kHz is not measured":    {lame("Info", 32000), 0, false},
		"VBRI is not measured":      {Facts{Format: "mp3", SampleRate: 44100, Tag: "VBRI", F: 1152}, 0, false},
		"junk in front":             {Facts{Format: "mp3", SampleRate: 44100, JunkTag: "Info", F: 1152}, 0, false},
		"not an MP3":                {Facts{Format: "flac", SampleRate: 44100}, 0, false},
	} {
		r := SeratoToEngine(c.facts)
		if r.OK != c.ok || r.OK && (r.Delta != c.delta || r.Status != Inferred) || !r.OK && r.Why == "" {
			t.Errorf("%s: %+v", name, r)
		}
	}
}
