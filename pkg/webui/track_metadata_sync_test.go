package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// syncState is what Engine DJ Desktop's Sync Manager was seen to go by for a track on a drive (#521).
type syncState struct {
	genre, comment, label, title string
	rating                       int
	metadata, performance        sql.NullBool
	edited                       sql.NullInt64
}

func readSyncState(t *testing.T, db *sql.DB, id int64) (s syncState) {
	t.Helper()
	if err := db.QueryRow(`SELECT genre,comment,label,title,rating,isMetadataOfPackedTrackChanged,isPerfomanceDataOfPackedTrackChanged,lastEditTime FROM Track WHERE id=?`, id).
		Scan(&s.genre, &s.comment, &s.label, &s.title, &s.rating, &s.metadata, &s.performance, &s.edited); err != nil {
		t.Fatal(err)
	}
	return s
}

// #521: on Engine's own schema, an edit marks its track, and only its track, for Sync Manager,
// whether it is written at once or queued while Engine has the library open.
func TestTrackMetadataEditMarksOnlyThatTrackForDesktopSync(t *testing.T) {
	for _, queued := range []bool{false, true} {
		name := "written at once"
		if queued {
			name = "queued while Engine has the library"
		}
		t.Run(name, func(t *testing.T) {
			_, root, db := testlibrary.Create(t)
			// Two tracks as Desktop exported them, and one row Engine made itself, whose flags are NULL.
			if _, err := db.Exec(`INSERT INTO Track(id,path,filename,title,rating,genre,comment,label,isMetadataOfPackedTrackChanged,isPerfomanceDataOfPackedTrackChanged) VALUES
				(1,'../Music/a.mp3','a.mp3','A',80,'Old','Old comment','Old label',0,0),
				(2,'../Music/b.mp3','b.mp3','B',60,'Old','Old comment','Old label',0,0),
				(3,'../Music/c.mp3','c.mp3','C',40,'Old','Old comment','Old label',NULL,NULL);
				UPDATE Track SET lastEditTime=1000`); err != nil {
				t.Fatal(err)
			}
			s := New(Config{MediaRoot: filepath.Dir(root), UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
			save := func(id int64, comment string) {
				t.Helper()
				if queued {
					// The queue the handler fills while Engine runs, then the flush at the next mount.
					if err := enginedb.QueuePending(context.Background(), root, func(p *enginedb.Pending) {
						p.TrackMetadata = append(p.TrackMetadata, enginedb.PendingTrackMetadata{TrackID: id, Genre: "Old", Comment: comment, Label: "Old label"})
					}); err != nil {
						t.Fatal(err)
					}
					if n, err := enginedb.ApplyPending(context.Background(), root); err != nil || n != 1 {
						t.Fatalf("ApplyPending: n=%d err=%v", n, err)
					}
					return
				}
				body, _ := json.Marshal(map[string]any{"drive": filepath.Base(root), "trackId": id, "genre": "Old", "comment": comment, "label": "Old label"})
				req := httptest.NewRequest(http.MethodPost, "/v1/enginex/track-metadata", bytes.NewReader(body))
				req.RemoteAddr = "127.0.0.1:43210"
				rec := httptest.NewRecorder()
				s.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK || bytes.Contains(rec.Body.Bytes(), []byte(`"pending":true`)) {
					t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
				}
			}
			marked := func(id int64, comment, title string, rating int) {
				t.Helper()
				got := readSyncState(t, db, id)
				if got.comment != comment || got.title != title || got.rating != rating {
					t.Fatalf("track %d = %+v", id, got)
				}
				if !got.metadata.Valid || !got.metadata.Bool {
					t.Fatalf("track %d is not marked for Sync Manager: %+v", id, got)
				}
				if got.performance.Bool {
					t.Fatalf("track %d: a text edit marked its performance data", id)
				}
				if got.edited.Int64 <= 1000 {
					t.Fatalf("track %d: lastEditTime=%d, Engine's trigger did not run", id, got.edited.Int64)
				}
			}

			untouched := readSyncState(t, db, 2)
			save(1, "Warm-up")
			marked(1, "Warm-up", "A", 80)
			save(3, "Closer")
			marked(3, "Closer", "C", 40)
			if got := readSyncState(t, db, 2); got != untouched {
				t.Fatalf("a track nobody edited changed: %+v, want %+v", got, untouched)
			}

			// After a sync Desktop clears the flag. Saving the same text again marks the track again,
			// which is also how an edit saved before this fix gets to Desktop.
			if _, err := db.Exec(`UPDATE Track SET isMetadataOfPackedTrackChanged=0, lastEditTime=1000 WHERE id=1`); err != nil {
				t.Fatal(err)
			}
			save(1, "Warm-up")
			marked(1, "Warm-up", "A", 80)
		})
	}
}
