//go:build unix

package webui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A shadow display may search other volumes for a copy, but that guess
// cannot establish which audio should be mixed on a live deck.
func TestLiveStemsOnlyUsesTheReportedVolume(t *testing.T) {
	data, media := t.TempDir(), t.TempDir()
	s := &Server{cfg: Config{DataRoot: data, MediaRoot: media}, shadow: &shadowState{dataRoot: data, mediaRoot: media}}
	const rel = "Music/set.wav"
	other := filepath.Join(media, "B", rel)
	cache := filepath.Join(data, "inMusicTempFiles", "abc_other.wav")
	writeSilentWAV(t, other, 1)
	writeSilentWAV(t, cache, 1)

	check := func(d deckState, want string) {
		t.Helper()
		got := s.resolveDeckAudioPath(d)
		if got != want {
			t.Errorf("source %q, pre-resolved %q: got %q; want %q", d.Net, d.Path, got, want)
		}
		if got != "" {
			if _, err := s.resolveLiveStemsTrack(context.Background(), 1, got); err != nil {
				t.Fatalf("fixture %q would not open: %v", got, err)
			}
		}
	}
	for _, np := range []string{"net://unit/A/" + rel, "net://unit/A/Music/other.wav"} {
		// /clock has only Net. /decks carries the shadow resolver's candidate.
		candidate := resolveNetPathFile(np, data, media, true)
		if candidate == "" {
			t.Fatal("fixture did not exercise the shadow fallback")
		}
		check(deckState{Net: np}, "")
		check(deckState{Net: np, rawNet: np, Path: candidate}, "")
	}
	// Preserve the named file, a directly identified cache file, and
	// a non-network source. A display suffix alone cannot prove a mount.
	wanted := filepath.Join(media, "A", rel)
	writeSilentWAV(t, wanted, 1)
	check(deckState{Net: "net://unit/A/" + rel}, wanted)
	check(deckState{Net: "net://unit/A (USB 3)/" + rel}, "")
	check(deckState{Net: "net://unit/A (SD)/" + rel}, "")
	check(deckState{Net: "net://unit/(Unknown)/inMusicTempFiles/abc_other.wav"}, cache)
	check(deckState{Path: other}, other)
	// A literal label wins over a display alias, even if the requested file
	// is absent on that drive. Don't trim arbitrary parentheses in a name.
	check(deckState{Net: "net://unit/A (Live)/" + rel}, "")
	if err := os.Mkdir(filepath.Join(media, "A (USB 3)"), 0755); err != nil {
		t.Fatal(err)
	}
	check(deckState{Net: "net://unit/A (USB 3)/" + rel}, "")
	direct := filepath.Join(media, "A (USB 3)", rel)
	writeSilentWAV(t, direct, 1)
	check(deckState{Net: "net://unit/A (USB 3)/" + rel}, direct)
}
