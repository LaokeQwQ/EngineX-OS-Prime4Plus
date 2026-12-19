package bridge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A transient audio read failure must not make a missing cue look synced
// on eject. The deck made no further edit before the track was readable.
func TestWriteBackRetriesCueAfterAudioRecovery(t *testing.T) {
	ctx := context.Background()
	m, _ := issue381Stick(t, 2, false, time.Unix(1700000100, 0))
	mountNow(t, m, MountOptions{Full: true, Publish: true})
	issue381StageTracks(t, m, 1, 2)
	mountNow(t, m, MountOptions{Full: true, Publish: true})
	var session CueSession
	pass := func(eject bool) WriteBackResult {
		t.Helper()
		out, err := WriteBackCues(ctx, m, WriteBackOptions{Session: &session, OnEject: eject})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	tr := trackOf(t, snapshot(t, m), issue381TrackRel(1))
	other := trackOf(t, snapshot(t, m), issue381TrackRel(2))
	issue381WriteDeckEditToDB(t, m, tr.EngineID, 1200, "Drop", 0)
	issue381WriteDeckEditToDB(t, m, other.EngineID, 980, "Other", 0)
	db := openStickDB(t, m)
	if _, err := db.Exec("UPDATE Track SET lastEditTime=? WHERE id=?", tr.Edit+43, tr.EngineID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE Track SET lastEditTime=? WHERE id=?", other.Edit+47, other.EngineID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(m, issue381TrackRel(1))
	if err := os.Rename(audio, audio+".offline"); err != nil {
		t.Fatal(err)
	}
	if got := pass(false); got.FilesUpdated != 2 || got.TracksRead != 2 || got.TracksChanged != 1 || got.Changes[0].EngineID != other.EngineID {
		t.Fatalf("unexpected first pass %+v", got)
	}
	a, err := rekordbox.ReadAnalysis(filepath.Join(m, issue381ANLZRel(2, "EXT")))
	if err != nil || len(a.Cues) != 1 || a.Cues[0].TimeMS != 980 {
		t.Fatalf("healthy track was not exported: %v, %v", a, err)
	}
	skipped := trackOf(t, snapshot(t, m), issue381TrackRel(1))
	if skipped.Edit != tr.Edit || !bytes.Equal(skipped.Synced, tr.Synced) || !bytes.Equal(skipped.Written, tr.Written) {
		t.Errorf("advanced past an unexported cue: Edit %d -> %d", tr.Edit, skipped.Edit)
	}
	if _, _, clean := session.cleanScan(); clean {
		t.Error("watcher would mark eject clean before writing the cue")
	}
	if err := os.Rename(audio+".offline", audio); err != nil {
		t.Fatal(err)
	}
	if got := pass(true); got.TracksChanged != 1 || got.FilesUpdated != 2 {
		t.Errorf("recovered pass: %+v", got)
	}
	for _, ext := range []string{"DAT", "EXT"} {
		a, err := rekordbox.ReadAnalysis(filepath.Join(m, issue381ANLZRel(1, ext)))
		if err != nil {
			t.Fatal(err)
		}
		if len(a.Cues) != 1 || a.Cues[0].TimeMS != 1200 {
			t.Errorf("%s: expected 1200 ms after recovery, got %+v", ext, a.Cues)
		}
	}
	if got := pass(true); got.FilesUpdated != 0 || got.TracksRead != 0 {
		t.Fatalf("not settled: %+v", got)
	}
}
