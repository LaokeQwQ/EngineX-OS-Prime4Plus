package enginedb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestApplyPendingHotCueKeepsEditWhenPerfDataCorrupt(t *testing.T) {
	for _, field := range []string{"trackData", "quickCues"} {
		t.Run(field, func(t *testing.T) {
			ctx := context.Background()
			_, root, db := testlibrary.Create(t)
			p, err := EncodePerformance(rekordbox.Track{SampleRate: 48000, Duration: 30}, nil)
			if err != nil {
				db.Close()
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO Track(id,path) VALUES(1,'../song.wav')`); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?,quickCues=? WHERE trackId=1`, p.TrackData, p.QuickCues); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			posMS := 10000.0
			if err := QueuePending(ctx, root, func(q *Pending) {
				q.HotCues = []PendingCue{{TrackID: 1, Index: 0, Label: "mine", Color: "#123456", PositionMS: &posMS}}
			}); err != nil {
				t.Fatal(err)
			}
			db, err = sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE PerformanceData SET `+field+`=? WHERE trackId=1`, []byte{0, 0, 0, 9, 1}); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			res, err := ApplyPendingEdits(ctx, root)
			if err != nil || res.Applied != 0 || res.Left.HotCues != 1 || !HasPending(root) {
				t.Fatalf("corrupt %s: result=%+v err=%v pending=%v", field, res, err, HasPending(root))
			}
			db, err = sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE PerformanceData SET `+field+`=? WHERE trackId=1`, map[string][]byte{"trackData": p.TrackData, "quickCues": p.QuickCues}[field]); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			res, err = ApplyPendingEdits(ctx, root)
			if err != nil || res.Applied != 1 || res.Left.Total() != 0 || HasPending(root) {
				t.Fatalf("retry %s: result=%+v err=%v pending=%v", field, res, err, HasPending(root))
			}
			db, err = sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var cues []byte
			if err := db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=1`).Scan(&cues); err != nil {
				t.Fatal(err)
			}
			if got := cueSlotPos(t, cues, 0); got != 480000 {
				t.Fatalf("retry %s: cue=%v samples, want 480000", field, got)
			}
			_ = os.Remove(pendingPath(root))
		})
	}
}
