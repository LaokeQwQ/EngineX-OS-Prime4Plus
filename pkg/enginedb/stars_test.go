package enginedb

import (
	"context"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// rekordbox writes the number of the stars, 0 to 5; Engine keeps 0 to 100 and shows a star for each 20 (Kadokss, discussion 567: no stars on
// an SC6000 from a rekordbox stick). A new row, a row that the import of an earlier version wrote, and the DJ's own rating.
func TestTheStarsOfRekordboxAreEnginesOwn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	rows := []TrackRow{}
	for stars := 0; stars <= 5; stars++ {
		rows = append(rows, TrackRow{Rel: "Contents/" + string(rune('a'+stars)) + ".mp3", Track: rekordbox.Track{ID: uint32(10 + stars), Title: "Song", Rating: stars}})
	}
	ids, _, _, err := BuildLibrary(ctx, dir, "", rows[:3], nil) // the way of a new library
	if err != nil {
		t.Fatal(err)
	}
	lib, err := OpenLibrary(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	batch := func(do func(b *Batch) error) {
		t.Helper()
		b, err := lib.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = do(b); err != nil {
			b.Rollback()
			t.Fatal(err)
		}
		if err = b.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	batch(func(b *Batch) error { // and that of songs that are added
		more, _, err := b.InsertTracks(ctx, rows[3:])
		ids = append(ids, more...)
		return err
	})
	rating := func(i int) (n int) {
		t.Helper()
		if err := lib.db.QueryRowContext(ctx, "SELECT rating FROM Track WHERE id=?", ids[i]).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for stars := range rows {
		if got := rating(stars); got != 20*stars {
			t.Errorf("%d stars are %d in Engine's row, want %d", stars, got, 20*stars)
		}
	}
	for _, c := range []struct {
		what             string
		row, before, now int // the row's rating, the export's stars at the last import and today
		want             int
	}{
		{"written by an earlier version, unchanged", 3, 3, 3, 60},
		{"written by an earlier version, another rating in rekordbox", 3, 3, 4, 80},
		{"written by this version, another rating in rekordbox", 60, 3, 4, 80},
		{"written by this version, unchanged", 60, 3, 3, 60},
		{"rated on the unit, the export unchanged", 100, 3, 3, 100},
		{"the stars taken away on the unit, the export unchanged", 0, 3, 3, 0},
		{"rated on the unit, another rating in rekordbox too", 100, 3, 4, 80},
		{"the stars taken away on the unit, another rating in rekordbox", 0, 3, 4, 80},
		{"no stars before, some now", 0, 0, 5, 100},
		{"the stars taken away in rekordbox", 40, 2, 0, 0},
		{"a library taken over, nobody knows the last import", 2, -1, 2, 40},
	} {
		if _, err := lib.db.ExecContext(ctx, "UPDATE Track SET rating=? WHERE id=?", c.row, ids[0]); err != nil {
			t.Fatal(err)
		}
		r := rows[0]
		r.Track.Rating = c.now
		need, _, err := lib.TrackUpdatePlan(ctx, ids[0], r, c.before, nil)
		if err != nil || need != (c.row != c.want) {
			t.Errorf("%s: a write is planned: %v, %v", c.what, need, err)
		}
		batch(func(b *Batch) error { _, err := b.UpdateTrack(ctx, ids[0], r, c.before); return err })
		if got := rating(0); got != c.want {
			t.Errorf("%s: %d, want %d", c.what, got, c.want)
		}
	}
}
