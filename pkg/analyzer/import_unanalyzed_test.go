package analyzer

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// An unanalyzed import describes the file and links it, once. What Engine, the DJ or rekordbox put in the row stays.
func TestUnanalyzedImportKeepsWhatTheRowHas(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	l, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	file := filepath.Join(root, "a.wav")
	if err := os.WriteFile(file, testaudio.WAV(testaudio.Song(8)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, res, err := MeasureFile(file, nil)
	if err != nil || res.Duration < 7.9 || res.Duration > 8.1 || len(res.Beatgrid) != 0 || !res.LoudnessOK {
		t.Fatalf("%+v %v", res, err)
	}
	in := Import{Path: file, Title: "A", Artist: "B", Comment: "c", Playlist: "P", Result: res, Unanalyzed: true}
	id, err := l.Import(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, set, title string
		analyzed         int
	}{
		{"as filed", "isAnalyzed=isAnalyzed", "A", 0},
		{"locked grid, not analyzed", "bpm=130,bpmAnalyzed=130.5,key=7,isBeatGridLocked=1,title='mine'", "A", 0},
		{"analyzed by Engine", "isAnalyzed=1,title='mine'", "mine", 1},
	} {
		if _, err := db.Exec("UPDATE Track SET "+c.set+" WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE PerformanceData SET beatData=? WHERE trackId=?", []byte(c.name), id); err != nil {
			t.Fatal(err)
		}
		row := func(cols string) (s string) {
			if err := db.QueryRow("SELECT "+cols+" FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?", id).Scan(&s); err != nil {
				t.Fatal(err)
			}
			return
		}
		const grid = "quote(t.bpm)||quote(t.bpmAnalyzed)||quote(t.key)||quote(p.beatData)||quote(p.trackData)||quote(p.overviewWaveFormData)"
		before := row(grid)
		again, err := l.Import(context.Background(), in)
		if err != nil || again != id {
			t.Fatalf("%s: %d, %v", c.name, again, err)
		}
		if after := row(grid); after != before {
			t.Errorf("%s: analysis changed\n%s\n%s", c.name, before, after)
		}
		if got := row("t.title"); got != c.title {
			t.Errorf("%s: title %q", c.name, got)
		}
		if got := row("t.isAnalyzed"); got != map[int]string{0: "0", 1: "1"}[c.analyzed] {
			t.Errorf("%s: isAnalyzed %s", c.name, got)
		}
	}
	var links int
	if err := db.QueryRow("SELECT count(*) FROM PlaylistEntity WHERE trackId=?", id).Scan(&links); err != nil || links != 1 {
		t.Fatalf("%d playlist entries, %v", links, err)
	}
}
