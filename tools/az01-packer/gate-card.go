//go:build ignore

// Fixture for gate-wayback.sh. Use the actual database encoder and healer.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/dbhealer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// The image under test may predate rating export. Prepare an actual edited
// stick with this checkout's writer and verify the number in the export itself.
func exportStars(stick string) {
	ctx := context.Background()
	_, err := bridge.ConvertAtMount(ctx, stick, bridge.MountOptions{Full: true, OnDemand: true})
	must(err)
	db, err := sql.Open("sqlite", filepath.Join(stick, "Engine Library", "Database2", "m.db"))
	must(err)
	_, err = db.Exec("UPDATE Track SET rating=80 WHERE pdbImportKey=1")
	must(err)
	must(db.Close())
	result, err := bridge.WriteBackCues(ctx, stick, bridge.WriteBackOptions{SkipPreparingCheck: true})
	must(err)
	lib, err := rekordbox.ReadPDB(filepath.Join(stick, "PIONEER", "rekordbox", "export.pdb"))
	must(err)
	for _, tr := range lib.Tracks {
		if tr.ID == 1 && tr.Rating == 4 && result.FilesUpdated > 0 {
			fmt.Printf("track 1 has four stars in export.pdb, %d files updated\n", result.FilesUpdated)
			return
		}
	}
	panic("missing four-star edit in export.pdb")
}

func main() {
	drive, work := os.Args[1], os.Args[2]
	exportStars(filepath.Join(work, "stick"))
	db, err := sql.Open("sqlite", filepath.Join(drive, "Engine Library", "Database2", "m.db"))
	must(err)
	// The gate's power-cut fixture only counts rows. Opening it in Engine
	// also requires a real library UUID, including in the playlist links.
	libraryID := uuid.NewString()
	_, err = db.Exec(testlibrary.OfflineStreamingMetadataDDL)
	must(err)
	_, err = db.Exec("UPDATE Information SET uuid=?,schemaVersionPatch=3,currentPlayedIndiciator=1", libraryID)
	must(err)
	_, err = db.Exec("UPDATE PlaylistEntity SET databaseUuid=?", libraryID)
	must(err)
	_, err = db.Exec("UPDATE Track SET originDatabaseUuid=?,path=substr(path,4)", libraryID)
	must(err)
	for id := 1; id <= 8; id++ {
		p, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 2, SampleRate: 44100}, &rekordbox.Analysis{
			Cues: []rekordbox.Cue{
				{TimeMS: 0, Name: "Main"},
				{HotCue: 1, TimeMS: uint32(100 * id), Name: "Start"},
				{HotCue: 2, TimeMS: 1000, EndMS: 1500, Loop: true, Name: "Repeat"},
			},
		})
		must(err)
		_, err = db.Exec("UPDATE Track SET rating=? WHERE id=?", (id%5+1)*20, id)
		must(err)
		_, err = db.Exec("UPDATE PerformanceData SET trackData=?,quickCues=?,loops=? WHERE trackId=?", p.TrackData, p.QuickCues, p.Loops, id)
		must(err)
		if id == 1 {
			must(os.WriteFile(filepath.Join(work, "cue.bin"), p.QuickCues, 0600))
		}
	}
	must(db.Close())
	r, err := dbhealer.HealMount(drive, 0)
	must(err)
	dbhealer.PublishMountSnapshot(context.Background(), drive, &r)
	dbhealer.NoteEjected(drive)
	fmt.Printf("healing and snapshot warnings %v\n", r.Warnings)
}
