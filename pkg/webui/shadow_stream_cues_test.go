package webui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// A hot cue or a saved loop is no new analysis. The linked player shows cues and loops from the deck's posts; a new
// generation makes it put its copy on a new path and load it again, and for a streamed track, which has no grid
// generation of its own (its row is found by address, not by path), that happened with every hot cue the DJ set.
func TestShadowStreamedTrackKeepsItsGenerationWhenACueIsSet(t *testing.T) {
	dataRoot, mediaRoot := t.TempDir(), t.TempDir()
	sha := strings.Repeat("c", 40)
	const uri = "streaming://TIDAL/Track/390326842"
	audio := filepath.Join(dataRoot, "downloads", "TIDAL", sha+".mp3")
	if err := os.MkdirAll(filepath.Dir(audio), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(audio, bytes.Repeat([]byte("ID3 audio "), 20<<10), 0o600); err != nil {
		t.Fatal(err)
	}
	stm := filepath.Join(dataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2/stm.db")
	writeStreamLib(t, stm, sha, uri, 250, 2000)
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.shadow.dataRoot, s.shadow.mediaRoot = dataRoot, mediaRoot
	defer perfGenEveryNs.Store(perfGenEveryNs.Swap(0))
	d := deckState{Deck: 1, Key: "k1", Path: audio, Title: streamRowTitle, streamURI: uri, loadedAt: time.Now().Add(-2 * shadowStreamAnalysisWait)}
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{d}
	s.shadow.mu.Unlock()
	if gen := s.gridGen(context.Background(), audio); gen != "" {
		t.Fatalf("a streamed row has a grid generation now (%q): the receiver compares that one, and this test shows nothing", gen)
	}
	first := s.perfGen(context.Background(), d)
	if first == "" {
		t.Fatal("the deck post found no analysis")
	}
	edit := func(column, text string) {
		t.Helper()
		blob, err := enginedb.QCompress([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // the library file gets another time
		execLib(t, stm, `UPDATE PerformanceData SET `+column+` = ?`, blob)
	}
	encodes := s.shadow.deckEncodeCount.Load()
	for _, column := range []string{"quickCues", "loops"} {
		edit(column, "the DJ set one: "+column)
		if gen := s.perfGen(context.Background(), d); gen != first {
			t.Fatalf("%s changed: generation %q -> %q, the linked player loads its copy again", column, first, gen)
		}
	}
	if s.shadow.deckEncodeCount.Load() == encodes {
		t.Fatal("the edited rows were never read: nothing was compared")
	}
	time.Sleep(2 * time.Millisecond)
	writeStreamLib(t, stm, sha, uri, 900, 3000)
	if gen := s.perfGen(context.Background(), d); gen == first || gen == "" {
		t.Fatalf("another beat grid: generation %q, want a new one", gen)
	}
}
