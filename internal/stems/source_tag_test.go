package stems

import "testing"

func TestSourceTag(t *testing.T) {
	cases := []struct {
		name string
		info StemFileInfo
		want string
	}{
		{"htdemucs plain", StemFileInfo{Engine: EngineHTDemucs}, "htdemucs"},
		{"htdemucs same model", StemFileInfo{Engine: EngineHTDemucs, Model: "HTDemucs"}, "htdemucs"},
		{"htdemucs model suffix", StemFileInfo{Engine: EngineHTDemucs, Model: "htdemucs_ft"}, "htdemucs:htdemucs_ft"},
		{"htdemucs model cut", StemFileInfo{Engine: EngineHTDemucs, Model: "abcdefghijklmnopqrstuvwxyz0123456789"}, "htdemucs:abcdefghijklmnopqrstuvwx"},
		{"htdemucs model control chars", StemFileInfo{Engine: EngineHTDemucs, Model: "\x01ft\n"}, "htdemucs:ft"},
		{"alias demucs", StemFileInfo{Engine: "demucs"}, "htdemucs"},
		{"official", StemFileInfo{Engine: EngineOfficial}, "engine"},
		{"hpss", StemFileInfo{Engine: EngineHPSS}, "hpss"},
		{"fallback receipt", StemFileInfo{Engine: EngineHPSS, Fallback: true, Model: "stft"}, "hpss"},
		{"stock", StemFileInfo{Engine: EngineStock}, "stock"},
		{"desktop", StemFileInfo{Engine: EngineDesktop}, "desktop"},
		{"unknown engine", StemFileInfo{Engine: "mystery"}, ""},
		{"empty", StemFileInfo{}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SourceTag(c.info); got != c.want {
				t.Fatalf("SourceTag = %q, want %q", got, c.want)
			}
		})
	}
}
