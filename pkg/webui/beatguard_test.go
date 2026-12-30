package webui

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb/enginedbtest"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// What the web service reads from a library row, with every damaged form of one field: no panic, no long work, and whatever
// it answers the console has to be JSON.
func TestDamagedFieldsInTheWebService(t *testing.T) {
	good, err := enginedb.EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 4}, &rekordbox.Analysis{
		Beats:     []rekordbox.Beat{{TimeMS: 0, BPM: 120, Number: 1}, {TimeMS: 500, BPM: 120, Number: 2}, {TimeMS: 1000, BPM: 120, Number: 3}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{20, 40, 60, 80, 100, 120}}},
		Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 500, Name: "drop"}, {TimeMS: 1000}, {HotCue: 2, TimeMS: 1500, EndMS: 2500, Loop: true, Name: "loop"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track(id INTEGER PRIMARY KEY, bpm REAL, bpmAnalyzed REAL);
		CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY, trackData BLOB, overviewWaveFormData BLOB, beatData BLOB, quickCues BLOB, loops BLOB)`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// The good row is read at all: without it the loop below would prove nothing.
	// (one statement a call: with two in one, the arguments of the second are not the ones written)
	insert := func(id int64, r enginedb.Performance) {
		if _, err := db.Exec("INSERT INTO Track VALUES(?,120,120)", id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO PerformanceData VALUES(?,?,?,?,?,?)", id, r.TrackData, r.Overview, r.Beats, r.QuickCues, r.Loops); err != nil {
			t.Fatal(err)
		}
	}
	insert(1000, good)
	if slots, ok := readHotCuesFromDB(path, 1000); !ok || slots[0].Label != "drop" {
		t.Fatalf("the good row's hot cues: %v %+v", ok, slots)
	}
	if _, ok := autoMixRow(ctx, db, 1000); !ok {
		t.Fatal("the good row is not read for Auto Mix")
	}
	for i, f := range enginedbtest.All(good) {
		id, r := int64(i+1), f.Row
		insert(id, r)
		t.Run(f.Column+"/"+f.Name, func(t *testing.T) {
			start := time.Now()
			if slots, ok := readHotCuesFromDB(path, id); ok {
				if _, err := json.Marshal(slots); err != nil {
					t.Errorf("hot cues for the console: %v", err)
				}
			}
			autoMixRow(ctx, db, id)
			_, _ = libraryLightCues(ctx, db, id)
			overviewLoudness(ctx, db, id)
			if b, err := perfFromBlobs(0, r.TrackData, r.Beats, r.Overview); err == nil && len(b) > 32<<20 {
				t.Errorf("%d bytes for a linked player", len(b))
			}
			_, _, _, _ = encodePerfPair(0, r)
			_, _ = encodeShadowAnalysis(r)
			linkWrittenDigestNoMain(r.Beats, r.QuickCues, r.Loops)
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("took %v", took)
			}
		})
	}
}
