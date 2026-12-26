package enginedb

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestApplyPendingHotCueWriteFailureKeepsQueue(t *testing.T) {
	for _, failure := range []string{"ABORT, 'fixture write failed'", "IGNORE"} {
		t.Run(failure, func(t *testing.T) {
			ctx := context.Background()
			_, root, db := testlibrary.Create(t)
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := db.Exec(q, args...); err != nil {
					t.Fatal(err)
				}
			}
			p, err := EncodePerformance(rekordbox.Track{SampleRate: 48000, Duration: 30}, nil)
			if err != nil {
				t.Fatal(err)
			}
			exec(`INSERT INTO Track(id,path) VALUES(1,'../A.wav'),(2,'../B.wav'),(3,'../NoCues.wav')`)
			exec(`UPDATE PerformanceData SET quickCues=?,trackData=? WHERE trackId IN (1,2)`, p.QuickCues, p.TrackData)
			read := func(id int) []byte {
				t.Helper()
				var b []byte
				if err := db.QueryRow("SELECT quickCues FROM PerformanceData WHERE trackId=?", id).Scan(&b); err != nil {
					t.Fatal(err)
				}
				return b
			}
			posMS := 1000.0
			if err = QueuePending(ctx, root, func(q *Pending) {
				for _, id := range []int64{1, 3, 99, 2} { // no cue data and a missing track still skip
					q.HotCues = append(q.HotCues, PendingCue{TrackID: id, Index: 0, Label: "Drop", Color: "#ABCDEF", PositionMS: &posMS})
				}
			}); err != nil {
				t.Fatal(err)
			}
			queued, err := os.ReadFile(pendingPath(root))
			if err != nil {
				t.Fatal(err)
			}
			// Fail only the second valid update. SQLite can still commit the first.
			exec(`CREATE TRIGGER fail_cue BEFORE UPDATE OF quickCues ON PerformanceData
				WHEN NEW.trackId=2 BEGIN SELECT RAISE(` + failure + `); END`)
			n, err := ApplyPending(ctx, root)
			left, readErr := os.ReadFile(pendingPath(root))
			unchanged := bytes.Equal(read(1), p.QuickCues) && bytes.Equal(read(2), p.QuickCues)
			if err == nil || n != 0 || readErr != nil || !bytes.Equal(left, queued) || !unchanged {
				t.Fatalf("failed batch: applied=%d err=%v queueIntact=%t bothRowsUnchanged=%t", n, err, bytes.Equal(left, queued), unchanged)
			}
			exec("DROP TRIGGER fail_cue")
			n, err = ApplyPending(ctx, root)
			if err != nil || n != 2 {
				t.Fatalf("retry: applied=%d err=%v", n, err)
			}
			for _, id := range []int{1, 2} {
				if got := cueSlotPos(t, read(id), 0); got != 48000 {
					t.Fatalf("track %d: got %v samples", id, got)
				}
			}
			if _, err := os.Stat(pendingPath(root)); !os.IsNotExist(err) {
				t.Fatalf("queue not consumed: %v", err)
			}
		})
	}
}
