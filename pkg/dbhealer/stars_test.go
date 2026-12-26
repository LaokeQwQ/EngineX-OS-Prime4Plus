package dbhealer

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Songs of a rekordbox stick had no stars: the import wrote rekordbox's 1 to 5, and Engine counts 20 for each. The next mount makes them
// visible in the history, without a sign of an edit; a song the DJ rated on the unit and one that is not from rekordbox stay as they are;
// and the mount after it writes nothing. The library's own rows are left to pkg/bridge (TestStarsOfAnEarlierVersion there).
func TestStarsOfRekordboxSongsAreShownAfterTheNextMount(t *testing.T) {
	mount, hm := stockHistoryMount(t)
	dir := filepath.Dir(hm)
	for _, path := range []string{filepath.Join(dir, "m.db"), hm} {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		for id, v := range []struct{ rating, key any }{1: {3, 71}, 2: {5, 72}, 3: {1, 73}, 4: {60, 74}, 5: {0, 75}, 6: {nil, 76}, 7: {3, nil}, 8: {100, nil}} {
			if id == 0 {
				continue
			}
			id += 100 // the fixture has a song 1
			mustExec(t, db, "INSERT INTO Track(id,path,isAnalyzed,rating,pdbImportKey) VALUES(?,?,0,?,?)", id, fmt.Sprintf("Music/%d.mp3", id), v.rating, v.key)
			if path == hm { // a history without a session that names it would be cleaned away
				mustExec(t, db, "INSERT OR IGNORE INTO Historylist(id,title,startTime,timezone,isDeleted) VALUES(1,'An evening',1700000000,'UTC',0)")
				mustExec(t, db, "INSERT INTO HistorylistEntity(listId,trackId,startTime) VALUES(1,?,?)", id, 1700000000+id)
			}
		}
		mustExec(t, db, "UPDATE Track SET lastEditTime=id")
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	r, err := HealMountDataOnly(mount, 1)
	if err != nil {
		t.Fatalf("%+v %v", r, err)
	}
	want := []sql.NullInt64{1: {Int64: 60, Valid: true}, 2: {Int64: 100, Valid: true}, 3: {Int64: 20, Valid: true}, 4: {Int64: 60, Valid: true}, 5: {Int64: 0, Valid: true}, 6: {}, 7: {Int64: 3, Valid: true}, 8: {Int64: 100, Valid: true}}
	bare := []sql.NullInt64{1: {Int64: 3, Valid: true}, 2: {Int64: 5, Valid: true}, 3: {Int64: 1, Valid: true}, 4: {Int64: 60, Valid: true}, 5: {Int64: 0, Valid: true}, 6: {}, 7: {Int64: 3, Valid: true}, 8: {Int64: 100, Valid: true}}
	look := func(name string, want []sql.NullInt64) {
		t.Helper()
		healed, err := sql.Open("sqlite", filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer healed.Close()
		for id := 1; id < len(want); id++ {
			var rating sql.NullInt64
			var edited int64
			if err := healed.QueryRow("SELECT rating,lastEditTime FROM Track WHERE id=?", 100+id).Scan(&rating, &edited); err != nil {
				t.Fatal(name, id, err)
			}
			if rating != want[id] || edited != int64(100+id) {
				t.Errorf("%s, song %d: rating %v, last edit %d; want %v and %d", name, id, rating, edited, want[id], 100+id)
			}
		}
	}
	look("m.db", bare)
	look("hm.db", want)
	if r.Stars != 3 {
		t.Errorf("Stars = %d, want the 3 songs of the history", r.Stars)
	}
	before, _ := os.ReadFile(hm)
	if r, err = HealMountDataOnly(mount, 1); err != nil || r.Stars != 0 {
		t.Fatalf("the second mount: %+v %v", r, err)
	}
	if after, _ := os.ReadFile(hm); !bytes.Equal(before, after) {
		t.Error("the second mount wrote the history")
	}
}

// Finding out that a library has no such song asks its index and reads no song.
func TestStarsAreLookedForInTheIndex(t *testing.T) {
	db, _ := newLibrary(t)
	rows, err := db.Query("EXPLAIN QUERY PLAN SELECT EXISTS(SELECT 1 FROM main.Track WHERE rating BETWEEN 1 AND 5 AND IFNULL(pdbImportKey,0)<>0)")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var a, b, c int
		var s string
		if err := rows.Scan(&a, &b, &c, &s); err != nil {
			t.Fatal(err)
		}
		plan += s + "; "
	}
	if !bytes.Contains([]byte(plan), []byte("index_Track_rating")) {
		t.Fatalf("plan: %s", plan)
	}
}
