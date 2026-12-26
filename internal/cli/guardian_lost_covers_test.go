package cli

import (
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/jpeg"
	"os"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/dbhealer"
)

// #584: no mount repair sees the internal library. The covers its songs lost are written when Engine starts, as queued edits are.
func TestGuardianGivesBackLostCoversOfTheInternalLibrary_584(t *testing.T) {
	q := newQueue505(t, t.TempDir(), 5, 0)
	db, err := sql.Open("sqlite", q.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range []string{`INSERT INTO AlbumArt(id,hash,albumArt) VALUES(1,NULL,NULL)`, `UPDATE Track SET albumArtId=1`} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	var pic bytes.Buffer
	if err := jpeg.Encode(&pic, image.NewGray(image.Rect(0, 0, 600, 600)), nil); err != nil {
		t.Fatal(err)
	}
	n, more, err := dbhealer.FindLostCovers(context.Background(), q.mount, func(_ context.Context, p string) ([]byte, error) {
		if strings.HasSuffix(p, "3.mp3") {
			return pic.Bytes(), nil
		}
		return nil, os.ErrNotExist
	}, func() error { return nil })
	if n != 1 || more || err != nil {
		t.Fatalf("%d, %v, %v", n, more, err)
	}
	start := func() string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := Guardian([]string{"--heal-mount", q.mount, "--normalize-reserve", "--timeout", "10s", "--ui-dir", t.TempDir()}, &out, &errOut); code != 0 {
			t.Fatalf("guardian exited %d: %s", code, &errOut)
		}
		return errOut.String()
	}
	if said := start(); !strings.Contains(said, "lost covers: given back=1") {
		t.Fatalf("said %q", said)
	}
	var songs, first int
	if err := db.QueryRow(`SELECT count(*), min(t.id) FROM Track t JOIN AlbumArt a ON a.id=t.albumArtId WHERE length(a.hash)=20`).Scan(&songs, &first); err != nil || songs != 1 || first != 3 {
		t.Fatalf("%d songs have a cover, the first is %d, %v", songs, first, err)
	}
	if said := start(); strings.Contains(said, "lost covers") {
		t.Fatalf("the next start: %q", said)
	}
}
