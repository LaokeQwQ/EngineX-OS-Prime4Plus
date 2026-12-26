package webui

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// BenchmarkAnalyzerFirstLoadRowGuard times the row guard of one first-load request (track_id 0, as the deck's hook
// sends it) on 10,000-track libraries: open the library read-only, find the track's row, check it, close. That is the
// part of a deck load the R3 row-identity fix changed, so running this on the old and on the new code gives the
// added cost per request. ENGINEX_BENCH_COLD=1 drops m.db from the page cache before every request (Linux), so each
// one reads the library from the disk, as a first load from a drive does.
func BenchmarkAnalyzerFirstLoadRowGuard(b *testing.B) {
	const tracks = 10000
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	data := filepath.Join(root, "data")
	old := shadowDataRoot
	shadowDataRoot = data
	b.Cleanup(func() { shadowDataRoot = old })

	usb := filepath.Join(root, "media", "USB")
	internalEngine := filepath.Join(data, "AppDataUser", "AIR Music Technology", "Engine")
	usbLib := filepath.Join(usb, "Engine Library")
	internalLib := filepath.Join(internalEngine, "Engine Library")
	benchLibrary(b, usb, tracks-3, func(i int) string { // reserve three USB rows for the timed cases
		switch i % 20 {
		case 0:
			return fmt.Sprintf("Music/Crate %03d/Artist %d - Title %d.mp3", i%300, i, i)
		case 1:
			return filepath.Join(usb, fmt.Sprintf("Music/Crate %03d/Artist %d - Title %d.flac", i%300, i, i))
		}
		return fmt.Sprintf("../Music/Crate %03d/Artist %d - Title %d.mp3", i%300, i, i)
	})
	benchLibrary(b, internalEngine, tracks-1, func(i int) string { // reserve one download row
		if i%2 == 0 {
			return fmt.Sprintf("../../../../../data/downloads/TIDAL/%040x", i)
		}
		return fmt.Sprintf("../../../data/downloads/Beatport/%040x.m4a", i)
	})

	write := func(p string) string {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
		return p
	}
	usbDB, internalDB := benchOpen(b, usbLib), benchOpen(b, internalLib)
	insert := func(db *sql.DB, path string) {
		if _, err := db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey) VALUES(?,?,'x',0,1,0,0)`, path, filepath.Base(path)); err != nil {
			b.Fatal(err)
		}
	}
	dl := filepath.Join(data, "downloads", "TIDAL")
	cases := []struct {
		name, lib, file, row string
		db                   *sql.DB
	}{
		{"usb/new track", usbLib, write(filepath.Join(usb, "Music", "new", "new.wav")), "", nil},
		{"usb/row ../Music", usbLib, write(filepath.Join(usb, "Music", "bench", "a.wav")), "../Music/bench/a.wav", usbDB},
		{"usb/row Music", usbLib, write(filepath.Join(usb, "Music", "bench", "b.wav")), "Music/bench/b.wav", usbDB},
		{"usb/row absolute", usbLib, write(filepath.Join(usb, "Music", "bench", "c.wav")), filepath.Join(usb, "Music", "bench", "c.wav"), usbDB},
		{"internal/new download", internalLib, write(filepath.Join(dl, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.flac")), "", nil},
		{"internal/download row, bare hash", internalLib, write(filepath.Join(dl, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.flac")), "../../../../../data/downloads/TIDAL/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", internalDB},
	}
	for _, c := range cases {
		if c.db != nil {
			insert(c.db, c.row)
		}
	}
	for _, db := range []*sql.DB{usbDB, internalDB} {
		var count int
		if err := db.QueryRow("SELECT count(*) FROM Track").Scan(&count); err != nil {
			b.Fatal(err)
		}
		if count != tracks {
			b.Fatalf("fixture has %d tracks, want %d", count, tracks)
		}
	}
	cold := os.Getenv("ENGINEX_BENCH_COLD") == "1"
	s := &Server{}
	roots := []string{root}
	ctx := context.Background()
	for _, c := range cases {
		req := analyzerTrackRequest{Library: c.lib, Path: c.file, Source: "engine-load"}
		mdb := filepath.Join(c.lib, "Database2", "m.db")
		if code, msg := s.checkAnalyzerRow(ctx, req, c.file, roots); code != 0 {
			b.Fatalf("%s: %d %s", c.name, code, msg)
		}
		b.Run(c.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if cold {
					b.StopTimer()
					dropPageCache(b, mdb)
					b.StartTimer()
				}
				if code, msg := s.checkAnalyzerRow(ctx, req, c.file, roots); code != 0 {
					b.Fatalf("%d %s", code, msg)
				}
			}
		})
	}
}

func TestAnalyzerRowGuardBenchmarkLibrary(t *testing.T) {
	volume := t.TempDir()
	benchLibrary(t, volume, 10, func(i int) string { return fmt.Sprintf("Music/bench-%d.wav", i) })
	db := benchOpen(t, filepath.Join(volume, "Engine Library"))
	var rows, populated int
	if err := db.QueryRow(`SELECT count(*), count(p.beatData) FROM Track t
		LEFT JOIN PerformanceData p ON p.trackId=t.id`).Scan(&rows, &populated); err != nil {
		t.Fatal(err)
	}
	if rows != 10 || populated != 2 { // ExportDrive seeds eight tracks.
		t.Fatalf("got %d tracks and %d populated grids, want 10 and 2", rows, populated)
	}
}

// benchLibrary fills the exported library to n tracks, adding about 6 KB of performance data per new track.
func benchLibrary(b testing.TB, volume string, n int, path func(int) string) {
	b.Helper()
	testlibrary.ExportDrive(b, volume)
	db := benchOpen(b, filepath.Join(volume, "Engine Library"))
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	defer tx.Rollback()
	var seeded int
	if err := tx.QueryRow("SELECT count(*) FROM Track").Scan(&seeded); err != nil {
		b.Fatal(err)
	}
	track, err := tx.Prepare(`INSERT INTO Track(path,filename,title,artist,isAnalyzed,isAvailable,isBeatGridLocked,pdbImportKey,fileType,length,bpmAnalyzed)
		VALUES(?,?,?,?,1,1,0,0,'mp3',300,128)`)
	if err != nil {
		b.Fatal(err)
	}
	// The captured schema creates the PerformanceData row on each Track insert.
	perf, err := tx.Prepare(`UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=? WHERE trackId=?`)
	if err != nil {
		b.Fatal(err)
	}
	blob := func(size, seed int) []byte {
		out := make([]byte, size)
		for i := range out {
			out[i] = byte(i*31 + seed)
		}
		return out
	}
	for i := 0; i < n-seeded; i++ {
		p := path(i)
		res, err := track.Exec(p, filepath.Base(p), fmt.Sprintf("Title %d", i), fmt.Sprintf("Artist %d", i%700))
		if err != nil {
			b.Fatal(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			b.Fatal(err)
		}
		if _, err := perf.Exec(blob(68, i), blob(4096, i), blob(1200, i), blob(400, i), blob(300, i), id); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
}

func benchOpen(b testing.TB, lib string) *sql.DB {
	b.Helper()
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2", "m.db"))
	if err != nil {
		b.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	b.Cleanup(func() { db.Close() })
	return db
}
