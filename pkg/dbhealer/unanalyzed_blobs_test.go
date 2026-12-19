package dbhealer

import "testing"

func TestHealPerformanceSkipsNullBlobsForUnanalyzedTracksPrimeParity(t *testing.T) {
	db, _ := newLibrary(t)
	mustExec(t, db, "INSERT INTO Track(id,path,isAnalyzed) VALUES(1,'Music/unanalyzed.mp3',0)")
	r, err := Heal(db)
	if err != nil {
		t.Fatalf("Heal: %v", err)
	}
	if r.ReanalysisPending != 0 || r.Waveforms != 0 {
		t.Fatalf("unanalyzed track flagged for reanalysis: %+v", r)
	}

	// Once marked analyzed, these same missing fields must still be reported.
	mustExec(t, db, "UPDATE Track SET isAnalyzed=1 WHERE id=1")
	r, err = Heal(db)
	if err != nil || r.ReanalysisPending < 2 || r.Waveforms != 1 {
		t.Fatalf("missing data on analyzed track: %+v, err=%v", r, err)
	}
}
