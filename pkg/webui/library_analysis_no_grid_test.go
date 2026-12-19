package webui

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rawStatus reads a finished library job's status as the Web Console does: plain JSON.
func (h *analyzerHarness) rawStatus(id string) map[string]any {
	h.t.Helper()
	resp, err := h.srv.Client().Get(h.srv.URL + libraryAnalyzeRoute + "/" + id)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var v map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		h.t.Fatal(err)
	}
	return v
}

// leftForPlayer is the job's count of tracks left for the player's own analysis (0 when the field is absent).
func leftForPlayer(v map[string]any) int {
	n, _ := v["left_for_player"].(float64)
	return int(n)
}

// #6: folder Analyze with BeatGridX selected. A track in which neither BeatGridX nor the DSP analyzer finds a beat
// is left unanalyzed (no BPM, no grid, no analyzed flag) and counted as left for the player's own analysis; it used
// to get an invented 120 BPM grid and the analyzed flag, so the deck never analyzed it. A normal track in the same
// job is still analyzed.
func TestFolderAnalyzeLeavesABeatlessTrackForThePlayer(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	// A track already in the library, never analyzed, with no beat in it.
	quiet := h.importTrack("Crate/quiet.wav", "Crate")
	writeSilentWAV(t, quiet, 12)
	if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0 WHERE path=?`, "../Crate/quiet.wav"); err != nil {
		t.Fatal(err)
	}
	keepQuiet := h.rowDigest("../Crate/quiet.wav")
	// A file the library does not know yet, with no beat in it, and a normal track.
	writeSilentWAV(t, filepath.Join(h.root, "Crate", "ambient.wav"), 12)
	writeBarredWAV(t, filepath.Join(h.root, "Crate", "barred.wav"), 24)

	st := h.run(map[string]any{"path": filepath.Join(h.root, "Crate")})
	raw := h.rawStatus(st.ID)
	if st.State != "done" || st.Total != 3 || st.Completed != 3 || st.Analyzed != 1 || len(st.Errors) != 0 || leftForPlayer(raw) != 2 {
		t.Fatalf("job: %+v left_for_player=%v; want 1 analyzed, 2 left for the player, no errors", st, raw["left_for_player"])
	}
	if h.rowDigest("../Crate/quiet.wav") != keepQuiet {
		t.Fatal("the beatless library track's row was written (BPM, grid or analyzed flag)")
	}
	if _, analyzed, bpm, ok := h.trackRow("../Crate/quiet.wav"); !ok || analyzed != 0 || bpm == 120 {
		t.Fatalf("beatless library track: row=%v analyzed=%d bpm=%.2f", ok, analyzed, bpm)
	}
	if _, analyzed, bpm, ok := h.trackRow("../Crate/ambient.wav"); ok && (analyzed != 0 || bpm != 0) {
		t.Fatalf("beatless new file was written: analyzed=%d bpm=%.2f", analyzed, bpm)
	}
	var grids int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM PerformanceData p JOIN Track t ON t.id=p.trackId WHERE t.path='../Crate/ambient.wav'`).Scan(&grids); err != nil || grids != 0 {
		t.Fatalf("beatless new file has %d PerformanceData row(s) (%v)", grids, err)
	}
	if _, analyzed, bpm, ok := h.trackRow("../Crate/barred.wav"); !ok || analyzed != 1 || math.Abs(bpm-128) > 0.2 {
		t.Fatalf("normal track: row=%v analyzed=%d bpm=%.2f; want analyzed at 128 BPM", ok, analyzed, bpm)
	}

	// The Web Console shows the count in all four languages (TestAnalysisEngineConsoleStringsInFourLanguages checks the strings).
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "t('analyzeLeftNote',st.left_for_player)") {
		t.Fatal("the console's analysis status does not show left_for_player")
	}
}

// #6: playlist Analyze with BeatGridX selected, the same rule: the beatless track's row is left exactly as it was
// and counted, the other never-analyzed track of the playlist is analyzed.
func TestPlaylistAnalyzeLeavesABeatlessTrackForThePlayer(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	h.importTrack("Set/new.wav", "Friday")
	quiet := h.importTrack("Set/quiet.wav", "Friday")
	writeSilentWAV(t, quiet, 12)
	for _, p := range []string{"new", "quiet"} {
		if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0 WHERE path=?`, "../Set/"+p+".wav"); err != nil {
			t.Fatal(err)
		}
	}
	keepQuiet := h.rowDigest("../Set/quiet.wav")

	st := h.run(map[string]any{"path": h.root, "playlist": "Friday"})
	raw := h.rawStatus(st.ID)
	if st.State != "done" || st.Total != 2 || st.Analyzed != 1 || len(st.Errors) != 0 || leftForPlayer(raw) != 1 {
		t.Fatalf("playlist job: %+v left_for_player=%v; want 1 analyzed, 1 left for the player", st, raw["left_for_player"])
	}
	if h.rowDigest("../Set/quiet.wav") != keepQuiet {
		t.Fatal("the beatless playlist track's row was written (BPM, grid or analyzed flag)")
	}
	if _, analyzed, _, ok := h.trackRow("../Set/new.wav"); !ok || analyzed != 1 {
		t.Fatalf("normal playlist track: row=%v analyzed=%d; want analyzed", ok, analyzed)
	}
}
