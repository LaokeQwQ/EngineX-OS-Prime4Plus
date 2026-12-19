package webui

import (
	"testing"
)

// Engine 5.4.0 writes pdbImportKey=0 on every row it adds itself; only a rekordbox-converted row has a
// positive key. Folder and playlist Analyze must analyze the first kind of row (a track the DJ loaded or
// added on the deck and Engine has not analyzed) and leave the second alone. The row guard of the
// analyzer socket has the same rule (analyzer_row_guard_test.go).
func TestFolderAndPlaylistAnalyzeTreatPdbImportKeyZeroAsAnEngineRow(t *testing.T) {
	h := newAnalyzerHarness(t)
	for _, name := range []string{"zero", "null", "rekordbox"} {
		h.importTrack("Set/"+name+".wav", "Mix")
	}
	reset := func() {
		t.Helper()
		if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0, pdbImportKey=CASE WHEN path LIKE '%zero.wav' THEN 0 WHEN path LIKE '%rekordbox.wav' THEN 7 ELSE NULL END`); err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.Exec(`DELETE FROM PerformanceData`); err != nil {
			t.Fatal(err)
		}
	}
	analyzed := func(name string) int {
		var n int
		h.db.QueryRow(`SELECT COALESCE(isAnalyzed,0) FROM Track WHERE path=?`, "../Set/"+name+".wav").Scan(&n)
		return n
	}
	check := func(what string, st libraryAnalyzeStatus) {
		t.Helper()
		if st.State != "done" || st.Analyzed != 2 || st.Skipped != 1 {
			t.Fatalf("%s job: %+v; want the two Engine-owned rows analyzed and the rekordbox row skipped", what, st)
		}
		if analyzed("zero") != 1 || analyzed("null") != 1 || analyzed("rekordbox") != 0 {
			t.Fatalf("%s: isAnalyzed zero=%d null=%d rekordbox=%d; want 1 1 0", what, analyzed("zero"), analyzed("null"), analyzed("rekordbox"))
		}
	}
	for _, mode := range []string{"engine", "beatgridx"} {
		h.setAnalysisEngine(mode)
		reset()
		check(mode+" folder", h.run(map[string]any{"path": h.root + "/Set"}))
		reset()
		check(mode+" playlist", h.run(map[string]any{"path": h.root, "playlist": "Mix"}))
	}
}
