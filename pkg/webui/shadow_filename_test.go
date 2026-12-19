package webui

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDisplayFileNameReservesAnalysisSuffix(t *testing.T) {
	for _, title := range []string{strings.Repeat("曲", 100), strings.Repeat("🎧", 100) + ".FLAC"} {
		name := displayFileName("歌手", title, ".flac")
		if !strings.HasPrefix(name, "歌手 - ") || !strings.HasSuffix(strings.ToLower(name), ".flac") || !utf8.ValidString(name) || len(name+".perf.regrid.run") > 255 {
			t.Errorf("shadow name %d bytes leaves insufficient room for sidecars or lost artist/extension", len(name))
		}
	}
}
