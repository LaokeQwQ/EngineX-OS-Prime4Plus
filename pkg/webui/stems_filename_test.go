package webui

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStemsFileNamePortableComponents(t *testing.T) {
	got := stemsFileName("Cafe\u0301: DJ", "Mix*1?|#%", ".flac")
	if !strings.HasPrefix(got, "Café") || strings.ContainsAny(got, `/\:*?"<>|#%`) {
		t.Errorf("not a portable name: %q", got)
	}
	if got := stemsFileName("", "CON", ".mp3"); !strings.HasPrefix(got, "_CON") {
		t.Errorf("reserved base %q", got)
	}
	const ext = ".flac.analysis"
	if got := stemsFileName("", "AUX."+strings.Repeat("音", 100), ext); !strings.HasPrefix(got, "_AUX.") || len(got+ext) > 255 || !utf8.ValidString(got) {
		t.Errorf("invalid reserved long name %q", got)
	}
}
