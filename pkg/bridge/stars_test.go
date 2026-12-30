package bridge

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// starsExport writes the fixture's export with these stars for its five songs, as an export of `after` from now.
func starsExport(t *testing.T, mount string, stars [5]byte, after time.Duration) {
	t.Helper()
	pdb := testfixture.PDB()
	page := pdb[2*testfixture.PageSize : 3*testfixture.PageSize] // its table of songs
	for i, n := range stars {
		row := 40 + int(binary.LittleEndian.Uint16(page[testfixture.PageSize-6-2*i:]))
		if got := binary.LittleEndian.Uint32(page[row+72:]); got != uint32(i+1) {
			t.Fatalf("song %d of the fixture is not where it was: %d", i+1, got)
		}
		page[row+89] = n
	}
	const name = "PIONEER/rekordbox/export.pdb"
	testfixture.Write(t, mount, name, pdb)
	at := time.Now().Add(after)
	if err := os.Chtimes(filepath.Join(mount, name), at, at); err != nil {
		t.Fatal(err)
	}
}

// ratings is what Engine's rows hold, song 1 first, and that no row looks as if somebody had edited it.
func ratings(t *testing.T, mount string) (out []string) {
	t.Helper()
	for _, r := range query(t, mount, `SELECT rating,lastEditTime-pdbImportKey FROM Track ORDER BY pdbImportKey`) {
		if r[1] != "1700000000" {
			t.Errorf("a row has a new time of its last edit: %v", r)
		}
		out = append(out, r[0])
	}
	return out
}

func quietRows(t *testing.T, mount string) {
	t.Helper()
	db := openStickDB(t, mount)
	defer db.Close()
	if _, err := db.Exec(`UPDATE Track SET lastEditTime=1700000000+pdbImportKey`); err != nil {
		t.Fatal(err)
	}
}

// rate puts these numbers into the rows of the five songs.
func rate(t *testing.T, mount string, rows [5]int) {
	t.Helper()
	db := openStickDB(t, mount)
	defer db.Close()
	for i, n := range rows {
		if _, err := db.Exec(`UPDATE Track SET rating=? WHERE pdbImportKey=?`, n, i+1); err != nil {
			t.Fatal(err)
		}
	}
	quietRows(t, mount)
}

// The stars of a rekordbox stick that an earlier version imported (discussion 567): it wrote rekordbox's 1 to 5 into the rows, and Engine keeps the number,
// also when the song is loaded and played. The first insert makes them Engine's, without reading the exports; the DJ's own rating stays, also when
// it is no star at all; and the insert after it is the quick one again.
func TestStarsOfAnEarlierVersion(t *testing.T) {
	for _, onDemand := range []bool{true, false} {
		t.Run(fmt.Sprintf("onDemand=%v", onDemand), func(t *testing.T) { // without it the job still owes the songs their data: every insert reads the exports
			o := MountOptions{OnDemand: onDemand}
			mount := stick(t)
			starsExport(t, mount, [5]byte{3, 5, 1, 4, 0}, 0)
			mountNow(t, mount, o)
			quietRows(t, mount)
			if got := ratings(t, mount); !reflect.DeepEqual(got, []string{"60", "100", "20", "80", "0"}) {
				t.Fatalf("a new import: %v", got)
			}
			mountNow(t, mount, o)

			rate(t, mount, [5]int{3, 5, 0, 40, 0}) // two songs as the earlier version left them; of the next two the DJ took the star away and gave two
			out := captureLog(t)
			if res := mountNow(t, mount, o); res.Bypassed || onDemand && res.Updated != 2 {
				t.Errorf("two songs were written, and the insert says %+v", res)
			}
			want := []string{"60", "100", "0", "40", "0"}
			if got := ratings(t, mount); !reflect.DeepEqual(got, want) {
				t.Fatalf("after the first insert with this version: %v, want %v\n%s", got, want, out)
			}
			if onDemand && strings.Contains(out.String(), "mount read") || !strings.Contains(out.String(), "2 of 2 songs show the stars") {
				t.Fatalf("the exports are not to be read:\n%s", out)
			}
			out = captureLog(t)
			mountNow(t, mount, o)
			if got := ratings(t, mount); !reflect.DeepEqual(got, want) || onDemand && strings.Contains(out.String(), "mount snapshot") || strings.Contains(out.String(), "show the stars") {
				t.Fatalf("the next insert: %v, want %v, by the first line of the snapshot alone:\n%s", got, want, out)
			}
			starsExport(t, mount, [5]byte{4, 5, 2, 1, 0}, time.Hour) // rekordbox changes three of them, two of which the DJ changed too
			mountNow(t, mount, o)
			quietRows(t, mount)
			want = []string{"80", "100", "40", "20", "0"} // what rekordbox changed since is rekordbox's
			if got := ratings(t, mount); !reflect.DeepEqual(got, want) {
				t.Fatalf("after a new export: %v, want %v", got, want)
			}
		})
	}
}

// The first insert with this version is one after a new export: every row gets the stars the export has now.
func TestStarsOfAnEarlierVersionAfterANewExport(t *testing.T) {
	for _, onDemand := range []bool{true, false} {
		o := MountOptions{OnDemand: onDemand}
		mount := stick(t)
		starsExport(t, mount, [5]byte{3, 5, 1, 4, 2}, 0)
		mountNow(t, mount, o)
		rate(t, mount, [5]int{3, 5, 1, 40, 2})
		starsExport(t, mount, [5]byte{4, 2, 1, 5, 0}, time.Hour)
		mountNow(t, mount, o)
		quietRows(t, mount)
		// Song 4: the DJ gave it two stars, and rekordbox five since: rekordbox's.
		if got, want := ratings(t, mount), []string{"80", "40", "20", "100", "0"}; !reflect.DeepEqual(got, want) {
			t.Errorf("onDemand %v: %v, want %v", onDemand, got, want)
		}
	}
}

// An insert has little time. Whatever its clock allows, the stick is shown with what is done until then, and the next insert with time does the rest.
func TestStarsWaitForAnInsertWithTime(t *testing.T) {
	defer func() { windowNow = time.Now }()
	mount := stick(t)
	starsExport(t, mount, [5]byte{3, 5, 1, 4, 2}, 0)
	mountNow(t, mount, MountOptions{OnDemand: true})
	bare, all := []string{"3", "5", "1", "4", "2"}, []string{"60", "100", "20", "80", "40"}
	partly := 0
	for calls := 0; calls <= 14; calls++ {
		rate(t, mount, [5]int{3, 5, 1, 4, 2})
		n := 0
		windowNow = func() time.Time {
			if n++; n > calls {
				return time.Now().Add(time.Hour)
			}
			return time.Now()
		}
		mountNow(t, mount, MountOptions{OnDemand: true, Deadline: time.Now().Add(time.Minute)})
		done := 0
		for i, got := range ratings(t, mount) {
			if got == all[i] {
				done++
			} else if got != bare[i] {
				t.Fatalf("%d looks at the clock: song %d has %s", calls, i+1, got)
			}
		}
		if done > 0 && done < 5 {
			partly++
		}
		windowNow = time.Now
		mountNow(t, mount, MountOptions{OnDemand: true})
		if got := ratings(t, mount); !reflect.DeepEqual(got, all) {
			t.Fatalf("%d looks at the clock, then an insert with time: %v", calls, got)
		}
	}
	if partly == 0 {
		t.Error("no insert ended in the middle of the songs: this test tries nothing")
	}
}

// Power that goes away at any step of it: the next insert ends with the same rows as an undisturbed one. A row without a time of an edit gets none.
func TestStarsThroughAPowerCut(t *testing.T) {
	defer func(n int) { applyBatch = n }(applyBatch)
	applyBatch = 2 // three portions
	mount := stick(t)
	starsExport(t, mount, [5]byte{3, 5, 1, 4, 2}, 0)
	o := MountOptions{OnDemand: true}
	mountNow(t, mount, o)
	rate(t, mount, [5]int{3, 5, 1, 4, 2})
	db := openStickDB(t, mount)
	if _, err := db.Exec(`UPDATE Track SET lastEditTime=NULL WHERE pdbImportKey=5`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	base, stageDir := filepath.Dir(mount), os.Getenv(rbstate.StageEnv)
	var cuts []string
	cut = func(step string) {
		at := filepath.Join(base, fmt.Sprintf("cut-%d", len(cuts)))
		copyTree(t, mount, filepath.Join(at, "stick"))
		if _, err := os.Stat(stageDir); err == nil {
			copyTree(t, stageDir, filepath.Join(at, "stage"))
		}
		cuts = append(cuts, step)
	}
	defer func() { cut = func(string) {} }()
	mountNow(t, mount, o)
	cut = func(string) {}
	rows := func(mount string) [][]string {
		return query(t, mount, `SELECT rating,IFNULL(lastEditTime,'none') FROM Track ORDER BY pdbImportKey`)
	}
	want := [][]string{{"60", "1700000001"}, {"100", "1700000002"}, {"20", "1700000003"}, {"80", "1700000004"}, {"40", "none"}}
	if got := rows(mount); !reflect.DeepEqual(got, want) || len(cuts) < 9 {
		t.Fatalf("undisturbed: %v, want %v; cut at %v", got, want, cuts)
	}
	for i, step := range cuts {
		at := filepath.Join(base, fmt.Sprintf("cut-%d", i))
		t.Setenv(rbstate.StageEnv, filepath.Join(at, "stage"))
		again := filepath.Join(at, "stick")
		mountNow(t, again, o)
		if got := rows(again); !reflect.DeepEqual(got, want) {
			t.Errorf("cut %d (%s): %v, want %v", i, step, got, want)
		}
		if _, err := os.Stat(filepath.Join(dbDir(again), rbstate.SnapshotName+".next")); err == nil {
			t.Errorf("cut %d (%s): a next snapshot is left", i, step)
		}
	}
}
