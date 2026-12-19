package prolink_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestEngineBridgeReusedPathKeepsTrackIdentity(t *testing.T) {
	bridgeNoStreams(t)
	for _, owner := range []int{1, 2} {
		t.Run(fmt.Sprintf("owner%d", owner), func(t *testing.T) {
			mdb, root, db := testlibrary.Create(t)
			sync := func(generation int64) *rekordbox.Library {
				t.Helper()
				// Distinct even on filesystems with coarse mtimes.
				when := time.Unix(1700000000+generation*10, 0)
				if err := os.Chtimes(mdb, when, when); err != nil {
					t.Fatal(err)
				}
				if err := prolink.SyncEngineToPioneerExport(root); err != nil {
					t.Fatal(err)
				}
				bridgeWaitExportComplete(t, root)
				return bridgeReadLibrary(t, root)
			}
			if owner == 2 {
				// An older, previously pathless row can enter the export before the owner.
				bridgeExec(t, db, `INSERT INTO Track(id,title,path,filename,length) VALUES(1,'Replacement',NULL,'a.wav',4)`)
			}
			bridgeExec(t, db, `INSERT INTO Track(id,title,path,filename,length) VALUES(?,'Original','../Music/a.wav','a.wav',4)`, owner)
			beat, quick, loops, _ := bridgeEnginePerformance(t)
			bridgeExec(t, db, `UPDATE PerformanceData SET beatData=?,quickCues=?,loops=? WHERE trackId=?`, beat, quick, loops, owner)
			id := sync(1).Tracks[0].ID

			// Same library, distinct Engine IDs. The old path belongs to a different song now.
			bridgeExec(t, db, `UPDATE Track SET path='../Music/moved.wav', filename='moved.wav' WHERE id=?`, owner)
			if owner == 2 {
				bridgeExec(t, db, `UPDATE Track SET path='../Music/a.wav' WHERE id=1`)
			} else {
				bridgeExec(t, db, `INSERT INTO Track(id,title,path,filename,length) VALUES(2,'Replacement','../Music/a.wav','a.wav',4)`)
			}
			bridgeExec(t, db, `INSERT INTO Playlist(id,title,parentListId) VALUES(7,'Live',0)`)
			bridgeExec(t, db, `INSERT INTO PlaylistEntity(id,listId,trackId,nextEntityId) VALUES(1,7,?,2),(2,7,?,0)`, owner, 3-owner)
			var replacement uint32
			for _, generation := range []int64{2, 3} {
				lib := sync(generation)
				if len(lib.Tracks) != 2 || len(lib.Playlists) != 1 {
					t.Fatalf("exported %d of 2 tracks; playlists: %+v", len(lib.Tracks), lib.Playlists)
				}
				byPath := map[string]rekordbox.Track{}
				for _, tr := range lib.Tracks {
					byPath[tr.Path] = tr
				}
				moved, other := byPath["/Music/moved.wav"], byPath["/Music/a.wav"]
				if moved.ID != id || other.ID == 0 || other.ID == id || !slices.Equal(lib.Playlists[0].Tracks, []uint32{id, other.ID}) {
					t.Fatalf("owner %d, IDs %d/%d, order %v", id, moved.ID, other.ID, lib.Playlists[0].Tracks)
				}
				if generation == 3 && replacement != other.ID {
					t.Fatalf("replacement ID changed: %d -> %d", replacement, other.ID)
				}
				replacement = other.ID
				if len(bridgeReadAnalysis(t, root, moved.AnalysisPath).Cues) != 4 || len(bridgeReadAnalysis(t, root, other.AnalysisPath).Cues) != 0 {
					t.Fatal("analysis crossed between tracks")
				}
			}
		})
	}
}

func TestEngineBridgeRepairsCompletedAliasedCheckpoint(t *testing.T) {
	bridgeNoStreams(t)
	_, root, db := testlibrary.Create(t)
	bridgeExec(t, db, `INSERT INTO Track(id,title,path,filename,length) VALUES(1,'First','../a.wav','a.wav',4),(2,'Second','../b.wav','b.wav',4)`)
	if err := prolink.SyncEngineToPioneerExport(root); err != nil {
		t.Fatal(err)
	}
	bridgeWaitExportComplete(t, root)
	// An earlier exporter persisted a many-to-one mapping and marked it complete.
	path := filepath.Join(root, "PIONEER/rekordbox/.enginex-progress")
	type checkpoint struct {
		Stamp  string
		LastID uint32
		IDs    map[uint32]uint32
	}
	read := func() checkpoint {
		t.Helper()
		var got checkpoint
		b, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(b, &got) != nil || len(got.IDs) != 2 {
			t.Fatalf("bad checkpoint %v: %s", err, b)
		}
		return got
	}
	old := read()
	old.IDs[2] = old.IDs[1]
	b, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0644); err != nil {
		t.Fatal(err)
	}
	cursor := filepath.Join(filepath.Dir(path), ".enginex-cursor")
	if err := os.WriteFile(cursor, b, 0644); err != nil {
		t.Fatal(err)
	}
	if err := prolink.SyncEngineToPioneerExport(root); err != nil {
		t.Fatal(err)
	}
	bridgeWaitExportComplete(t, root)
	if now, err := os.ReadFile(cursor); (err != nil && !os.IsNotExist(err)) || string(now) == string(b) {
		t.Fatalf("stale cursor not discarded: %v", err)
	}
	fixed := read()
	if fixed.IDs[1] != 1 || fixed.IDs[2] == 0 || fixed.IDs[1] == fixed.IDs[2] || len(bridgeReadLibrary(t, root).Tracks) != 2 {
		t.Fatalf("still aliased: %v", fixed.IDs)
	}
}

func TestEngineBridgeStreamAndLocalIDsRemainDistinct(t *testing.T) {
	bridgeNoStreams(t)
	oldDB := prolink.InternalEngineDB
	t.Cleanup(func() { prolink.InternalEngineDB = oldDB })
	mdb, root, db := testlibrary.Create(t)
	prolink.InternalEngineDB = mdb
	dir := t.TempDir()
	prolink.StreamDirs = []string{dir}
	if err := os.WriteFile(filepath.Join(dir, "stream.mp3"), []byte("stream fixture"), 0644); err != nil {
		t.Fatal(err)
	}
	sync := func() *rekordbox.Library {
		t.Helper()
		if err := prolink.SyncEngineToPioneerExport(root); err != nil {
			t.Fatal(err)
		}
		bridgeWaitExportComplete(t, root)
		return bridgeReadLibrary(t, root)
	}
	stream := sync().Tracks[0]
	bridgeExec(t, db, `INSERT INTO Track(id,title,path,filename,length) VALUES(?,'Local','../local.wav','local.wav',4)`, stream.ID)
	when := time.Unix(1700000000, 0)
	if err := os.Chtimes(mdb, when, when); err != nil {
		t.Fatal(err)
	}
	lib := sync()
	if len(lib.Tracks) != 2 || lib.Tracks[0].ID != stream.ID || lib.Tracks[0].Path != stream.Path || lib.Tracks[1].Path != "/local.wav" {
		t.Fatalf("stream displaced: %+v", lib.Tracks)
	}
	pdb := filepath.Join(root, "PIONEER/rekordbox/export.pdb")
	before, err := os.Stat(pdb)
	if err != nil {
		t.Fatal(err)
	}
	sync()
	if after, err := os.Stat(pdb); err != nil || !os.SameFile(before, after) {
		t.Fatal("unchanged source rebuilt")
	}
}

// An old EngineX export may have no saved ID map. An unclaimed path
// should still recover its earlier export ID in that case.
func TestEngineBridgeUnownedLegacyPathKeepsID(t *testing.T) {
	bridgeNoStreams(t)
	mdb, root, db := testlibrary.Create(t)
	bridgeExec(t, db, `INSERT INTO Track(id,title,path,filename,length) VALUES(7,'Original','../Music/a.wav','a.wav',4)`)
	if err := prolink.SyncEngineToPioneerExport(root); err != nil {
		t.Fatal(err)
	}
	bridgeWaitExportComplete(t, root)
	old := bridgeReadLibrary(t, root).Tracks[0]
	if err := os.Remove(filepath.Join(root, "PIONEER/rekordbox/.enginex-progress")); err != nil {
		t.Fatal(err)
	}
	bridgeExec(t, db, `DELETE FROM Track WHERE id=7`)
	bridgeExec(t, db, `INSERT INTO Track(id,title,path,filename,length) VALUES(11,'Retitled','../Music/a.wav','a.wav',4)`)
	when := time.Unix(1700000000, 0)
	if err := os.Chtimes(mdb, when, when); err != nil {
		t.Fatal(err)
	}
	if err := prolink.SyncEngineToPioneerExport(root); err != nil {
		t.Fatal(err)
	}
	bridgeWaitExportComplete(t, root)
	got := bridgeReadLibrary(t, root).Tracks
	if len(got) != 1 || got[0].ID != old.ID || got[0].Title != "Retitled" {
		t.Fatalf("legacy ID %d not retained: %+v", old.ID, got)
	}
}
