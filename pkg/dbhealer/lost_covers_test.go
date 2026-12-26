package dbhealer

import (
	"bytes"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// #584: the official Engine can save a new song without its cover. The row then points to the empty cover, as that of a song
// without one, and the song never got its cover back. It is looked for in the background and written at the next mount.
func TestLostCoversComeBackFromTheSongs_584(t *testing.T) {
	_, mount, db := testlibrary.Create(t)
	music := filepath.Join(mount, "Music")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	const songs = 150 // more than two pages
	cover := map[string][]byte{"3.mp3": s11JPEG(t, 300, 300, 85, false), "70.mp3": s11PNG(t, 1500, 1500, 255, false), "149.mp3": s11JPEG(t, 300, 300, 85, false)}
	cover["150.mp3"] = []byte("no picture at all")
	mustExec(t, db, `INSERT INTO AlbumArt(id,hash,albumArt) VALUES(1,NULL,NULL),(2,NULL,NULL)`)
	kept := sha1.Sum([]byte("a cover Engine kept"))
	mustExec(t, db, `INSERT INTO AlbumArt(id,hash,albumArt) VALUES(3,?,NULL)`, kept[:])
	if err := os.MkdirAll(filepath.Dir(s11ArtFile(mount, kept[:])), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s11ArtFile(mount, kept[:]), s11JPEG(t, 256, 256, 85, false), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= songs; i++ {
		art := 1 + i%2 // Engine leaves either of the two empty ones
		if i == 5 {
			art = 3
		}
		mustExec(t, db, fmt.Sprintf(`INSERT INTO Track(id,path,albumArtId,isAnalyzed) VALUES(%d,'../Music/%d.mp3',%d,1)`, i, i, art))
		if i != 9 { // a song whose file is gone
			if err := os.WriteFile(filepath.Join(music, fmt.Sprintf("%d.mp3", i)), []byte("audio"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	mustExec(t, db, `INSERT INTO Track(id,path,albumArtId,streamingSource) VALUES(400,'streaming://TIDAL/Track/7',1,'TIDAL')`)
	db.Close()
	opened := map[string]int{}
	busy := errors.New("a deck plays")
	stop := func() bool { return false } // a deck wants the drive
	find := func() (int, bool, error) {
		return FindLostCovers(context.Background(), mount, func(_ context.Context, p string) ([]byte, error) {
			opened[filepath.Base(p)]++
			if c, ok := cover[filepath.Base(p)]; ok {
				return c, nil
			}
			return nil, os.ErrNotExist
		}, func() error {
			if stop() {
				return busy
			}
			return nil
		})
	}
	heal := func() Report {
		t.Helper()
		r, err := HealMountWithOptions(context.Background(), mount, MountOptions{DataOnly: true, ExtractEmbeddedArtwork: func(p string) ([]byte, error) {
			t.Errorf("the mount opened %s", p)
			return nil, os.ErrNotExist
		}})
		if err != nil || !r.Healthy {
			t.Fatalf("%+v, %v", r, err)
		}
		return r
	}
	library := func() []byte {
		b, err := os.ReadFile(filepath.Join(mount, "Engine Library", "Database2", "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	arts := func() (out map[int]int, rows int) {
		t.Helper()
		check, err := Open(filepath.Join(mount, "Engine Library", "Database2", "m.db"), true)
		if err != nil {
			t.Fatal(err)
		}
		defer check.Close()
		out = map[int]int{}
		q, err := check.Query(`SELECT id, albumArtId FROM Track`)
		if err != nil {
			t.Fatal(err)
		}
		defer q.Close()
		for q.Next() {
			var id int
			var art sql.NullInt64
			if err := q.Scan(&id, &art); err != nil {
				t.Fatal(err)
			}
			out[id] = int(art.Int64)
		}
		if err := check.QueryRow(`SELECT count(*) FROM AlbumArt`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return out, rows
	}

	// Nothing was looked for yet: a mount does nothing.
	if r := heal(); r.ArtworkReconciled != 0 {
		t.Fatalf("%+v", r)
	}
	// A deck starts in between, twice: once between two songs, once while the picture of song 70 is read.
	before := library()
	stop = func() bool { return len(opened) == 40 }
	if n, more, err := find(); n != 1 || !more || err != busy {
		t.Fatalf("%d, %v, %v", n, more, err)
	}
	stop = func() bool { return opened["70.mp3"] == 1 }
	if n, more, err := find(); n != 0 || !more || err != busy || opened["70.mp3"] != 1 {
		t.Fatalf("%d, %v, %v, song 70 opened %d times", n, more, err, opened["70.mp3"])
	}
	stop = func() bool { return false }
	if n, more, err := find(); n != 2 || more || err != nil {
		t.Fatalf("%d, %v, %v", n, more, err)
	}
	for i := 1; i <= songs; i++ {
		want := 1
		if i == 70 {
			want = 2 // it was interrupted
		} else if i == 5 || i == 9 {
			want = 0 // it has its cover; its file is gone
		}
		if n := opened[fmt.Sprintf("%d.mp3", i)]; n != want {
			t.Fatalf("song %d was opened %d times, want %d", i, n, want)
		}
	}
	if !bytes.Equal(before, library()) {
		t.Fatal("the background work wrote into the library")
	}
	// No time at the mount: nothing is lost, the next one goes on.
	old := lostCoverTime
	lostCoverTime = 0
	heal()
	lostCoverTime = old
	if got, _ := arts(); got[3] > 3 {
		t.Fatalf("no time, but song 3 got %d", got[3])
	}
	if r := heal(); r.ArtworkReconciled != 3 {
		t.Fatalf("%d covers came back, want 3 (%+v)", r.ArtworkReconciled, r)
	}
	if _, err := os.Stat(filepath.Join(mount, "Engine Library", lostCoverDir)); !os.IsNotExist(err) {
		t.Fatalf("the folder of the pictures is left: %v", err)
	}
	got, rows := arts()
	if rows != 5 || got[3] != got[149] || got[3] <= 3 || got[70] <= 3 || got[70] == got[3] {
		t.Fatalf("covers of 3, 70, 149: %d %d %d, %d rows (two songs of one album share theirs)", got[3], got[70], got[149], rows)
	}
	for i := 1; i <= songs; i++ {
		if want := 1 + i%2; i != 3 && i != 70 && i != 149 && i != 5 && got[i] != want {
			t.Fatalf("song %d without a cover: %d, was %d", i, got[i], want)
		}
	}
	if got[5] != 3 || got[400] != 1 {
		t.Fatalf("a song with its cover %d, a streamed one %d", got[5], got[400])
	}
	var sum []byte
	check, err := Open(filepath.Join(mount, "Engine Library", "Database2", "m.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	err = check.QueryRow(`SELECT hash FROM AlbumArt WHERE id=?`, got[3]).Scan(&sum)
	check.Close()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(s11ArtFile(mount, sum))
	if err != nil {
		t.Fatal(err)
	}
	if c, kind, err := image.DecodeConfig(bytes.NewReader(b)); err != nil || kind != "jpeg" || c.Width != 256 || c.Height != 256 || sha1.Sum(b) != [sha1.Size]byte(sum) {
		t.Fatalf("the picture of song 3: %s %dx%d, %v", kind, c.Width, c.Height, err)
	}

	// Every song is opened once.
	clear(opened)
	if n, more, err := find(); n != 0 || more || err != nil || len(opened) != 0 {
		t.Fatalf("%d, %v, %v, opened again: %v", n, more, err, opened)
	}
	heal()

	// A new song, a song that lost the cover it was given, and one that had its own when the others were looked at are found.
	// The DJ gives song 70 a cover before the mount: his stays.
	change := func(q string) {
		t.Helper()
		w, err := sql.Open("sqlite", filepath.Join(mount, "Engine Library", "Database2", "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, w, q)
		w.Close()
	}
	change(`INSERT INTO Track(id,path,albumArtId,isAnalyzed) VALUES(500,'../Music/500.mp3',1,1); UPDATE Track SET albumArtId=1 WHERE id IN (3,5,70)`)
	cover["500.mp3"], cover["5.mp3"] = cover["3.mp3"], cover["3.mp3"]
	if err := os.WriteFile(filepath.Join(music, "500.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n, more, err := find(); n != 4 || more || err != nil || len(opened) != 4 {
		t.Fatalf("%d, %v, %v; opened %v", n, more, err, opened)
	}
	change(`UPDATE Track SET albumArtId=3, title='the DJ named it' WHERE id=70`)
	if r := heal(); r.ArtworkReconciled != 3 {
		t.Fatalf("%+v", r)
	}
	if again, _ := arts(); again[500] != got[3] || again[3] != got[3] || again[5] != got[3] || again[70] != 3 {
		t.Fatalf("songs 500, 3, 5, 70: %d %d %d %d", again[500], again[3], again[5], again[70])
	}

	// A list of another library, or a damaged one, is not used.
	for _, l := range []string{`{"uuid":"00000000-0000-0000-0000-000000000000","covers":[{"track":9,"path":"../Music/9.mp3","hash":"` + hex.EncodeToString(sum) + `"}]}`, `{"uuid`} {
		if err := os.WriteFile(lostCoverPath(mount), []byte(l), 0o644); err != nil {
			t.Fatal(err)
		}
		if r := heal(); r.ArtworkReconciled != 0 {
			t.Fatalf("%s: %+v", l, r)
		}
	}
}

// lostCoverDrive is a drive with songs that all point to the empty cover, each with a picture of its own put aside.
func lostCoverDrive(t testing.TB, mount string, db *sql.DB, songs int) {
	t.Helper()
	music := filepath.Join(mount, "Music")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO AlbumArt(id,hash,albumArt) VALUES(1,NULL,NULL)`); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= songs; i++ {
		if err := os.WriteFile(filepath.Join(music, fmt.Sprintf("%d.mp3", i)), []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO Track(id,path,albumArtId,isAnalyzed) VALUES(?,?,1,1)`, i, fmt.Sprintf("../Music/%d.mp3", i)); err != nil {
			t.Fatal(err)
		}
	}
}

func lostCoverPicture(t testing.TB, n int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = byte(n * (i%200 + 1))
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// #584, third reader: what can happen to the pictures and the songs between the background work and the mount.
func TestLostCoversBetweenThePassAndTheMount_584(t *testing.T) {
	_, mount, db := testlibrary.Create(t)
	lostCoverDrive(t, mount, db, 6)
	db.Close()
	song := func(n int) string { return filepath.Join(mount, "Music", fmt.Sprintf("%d.mp3", n)) }
	was := time.Now().Add(-time.Hour)
	for i := 1; i <= 6; i++ {
		if err := os.Chtimes(song(i), was, was); err != nil {
			t.Fatal(err)
		}
	}
	opened := map[string]int{}
	find := func() int {
		t.Helper()
		n, more, err := FindLostCovers(context.Background(), mount, func(_ context.Context, p string) ([]byte, error) {
			opened[filepath.Base(p)]++
			var n int
			fmt.Sscanf(filepath.Base(p), "%d.mp3", &n)
			return lostCoverPicture(t, n), nil
		}, func() error { return nil })
		if more || err != nil {
			t.Fatalf("%v, %v", more, err)
		}
		return n
	}
	heal := func() int {
		t.Helper()
		r, err := HealMountWithOptions(context.Background(), mount, MountOptions{DataOnly: true})
		if err != nil || !r.Healthy {
			t.Fatalf("%+v, %v", r, err)
		}
		return r.ArtworkReconciled
	}
	with := func() (out []int) {
		t.Helper()
		db, err := Open(filepath.Join(mount, "Engine Library", "Database2", "m.db"), true)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query(`SELECT t.id FROM Track t JOIN AlbumArt a ON a.id=t.albumArtId WHERE length(a.hash)=20 ORDER BY t.id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out = append(out, id)
		}
		return out
	}
	sums := make([][]byte, 7)
	for i := range sums {
		sum := sha1.Sum(lostCoverPicture(t, i))
		sums[i] = sum[:]
	}
	aside := func(n int) string {
		return filepath.Join(mount, "Engine Library", lostCoverDir, artworkFileName(sums[n]))
	}
	write := func(file string, b []byte) {
		t.Helper()
		if err := os.WriteFile(file, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if n := find(); n != 6 {
		t.Fatalf("%d pictures", n)
	}
	write(aside(2), lostCoverPicture(t, 77))     // another whole picture under the name of this one
	write(aside(3), lostCoverPicture(t, 3)[:90]) // half of it
	write(song(4), []byte("another song"))       // of another size
	if err := os.Chtimes(song(4), was, was); err != nil {
		t.Fatal(err)
	}
	write(song(5), []byte("AUDIO")) // of the same size
	// The picture of song 6 cannot be moved: something else has its place in Artwork.
	inTheWay := s11ArtFile(mount, sums[6])
	if err := os.MkdirAll(filepath.Join(inTheWay, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if n := heal(); n != 1 || !slices.Equal(with(), []int{1}) {
		t.Fatalf("%d covers given, songs %v have one", n, with())
	}
	for i := 2; i <= 5; i++ {
		if _, err := os.Stat(s11ArtFile(mount, sums[i])); !os.IsNotExist(err) {
			t.Fatalf("a picture for song %d is in Artwork: %v", i, err)
		}
	}
	// All but song 6 are looked at again and get what their files have now.
	clear(opened)
	if n := find(); n != 4 || len(opened) != 4 || opened["6.mp3"] != 0 {
		t.Fatalf("%d pictures, opened %v", n, opened)
	}
	if n := heal(); n != 4 || !slices.Equal(with(), []int{1, 2, 3, 4, 5}) {
		t.Fatalf("%d covers given, songs %v have one", n, with())
	}
	// The way is free before the third mount: the picture that waited is used, the song is not opened.
	if err := os.RemoveAll(inTheWay); err != nil {
		t.Fatal(err)
	}
	clear(opened)
	if n := find() + len(opened); n != 0 {
		t.Fatalf("opened %v", opened)
	}
	if n := heal(); n != 1 || len(with()) != 6 {
		t.Fatalf("%d covers given, songs %v have one", n, with())
	}

	// One that can never be moved is given up after three mounts, and does not come back.
	w, err := sql.Open("sqlite", filepath.Join(mount, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, w, `UPDATE Track SET albumArtId=1 WHERE id=6`)
	w.Close()
	if n := find(); n != 1 {
		t.Fatalf("%d pictures", n)
	}
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(inTheWay, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range lostCoverTries {
		if !LostCoversWait(mount) {
			t.Fatalf("given up after %d mounts", i)
		}
		heal()
	}
	if LostCoversWait(mount) {
		t.Fatal("still in the list")
	}
	if _, err := os.Stat(filepath.Dir(aside(6))); !os.IsNotExist(err) {
		t.Fatalf("the pictures are left: %v", err)
	}
	clear(opened)
	if n := find() + len(opened); n != 0 {
		t.Fatalf("opened again: %v", opened)
	}
}
