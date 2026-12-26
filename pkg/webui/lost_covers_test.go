package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"image"
	"image/jpeg"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Cd1s/EngineX-OS/pkg/dbhealer"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// mp3WithCover is an MP3 file whose tag has a picture of this size.
func mp3WithCover(t *testing.T, side int) []byte {
	t.Helper()
	var pic bytes.Buffer
	if err := jpeg.Encode(&pic, image.NewGray(image.Rect(0, 0, side, side)), nil); err != nil {
		t.Fatal(err)
	}
	body := append([]byte("\x00image/jpeg\x00\x03\x00"), pic.Bytes()...)
	frame := append([]byte("APIC"), binary.BigEndian.AppendUint32(nil, uint32(len(body)))...)
	frame = append(append(frame, 0, 0), body...)
	n := len(frame)
	tag := append([]byte("ID3\x03\x00\x00"), byte(n>>21&0x7f), byte(n>>14&0x7f), byte(n>>7&0x7f), byte(n&0x7f))
	return append(append(tag, frame...), bytes.Repeat([]byte{0xff, 0xfb, 0x90, 0x64}, 256)...)
}

// tdDrive is a second drive beside the card, without a library.
func tdDrive(t *testing.T, f *tdFix) string {
	t.Helper()
	dir := filepath.Join(f.media, "BROKEN", "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// #584: the pictures of songs that lost their cover are made while nobody needs the drive, and each song is looked at once.
func TestLostCoversPass_584(t *testing.T) {
	f := newTdFix(t, 3)
	a := f.deck(t, "A")
	mdb := filepath.Join(f.vol, "Engine Library", "Database2", "m.db")
	db, err := sql.Open("sqlite", mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE AlbumArt(id INTEGER PRIMARY KEY, hash TEXT, albumArt BLOB)`, `INSERT INTO AlbumArt(id) VALUES(1)`,
		`ALTER TABLE Track ADD COLUMN albumArtId INTEGER`, `ALTER TABLE Track ADD COLUMN streamingSource TEXT`,
		`UPDATE Track SET albumArtId=1, path='../'||'Engine Library/'||path`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(f.files[2], mp3WithCover(t, 700), 0o644); err != nil {
		t.Fatal(err)
	}
	list, aside := filepath.Join(filepath.Dir(mdb), ".enginex-lost-covers"), filepath.Join(f.vol, "Engine Library", ".enginex-covers")
	pass := func(why string, want int) {
		t.Helper()
		a.s.lostCoversPass(context.Background())
		pics, _ := os.ReadDir(aside)
		if _, err := os.Stat(list); len(pics) != want || (err == nil) != (want > 0) {
			t.Fatalf("%s: %d pictures, list: %v", why, len(pics), err)
		}
	}
	setPlay := func(state int) {
		trackGainState.Lock()
		defer trackGainState.Unlock()
		trackGainSetPlayLocked(0, state)
	}

	setPlay(trackGainPlaying)
	pass("a deck plays", 0)
	tgResetState()
	mark := prolink.EjectingMark(f.vol)
	if err := os.WriteFile(mark, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	pass("the DJ ejects the drive", 0)
	if err := os.Remove(mark); err != nil {
		t.Fatal(err)
	}
	statfs := loudnessDriveStatfs
	t.Cleanup(func() { loudnessDriveStatfs = statfs })
	loudnessDriveStatfs = func(p string, st *unix.Statfs_t) error {
		err := unix.Statfs(p, st)
		st.Flags |= unix.ST_RDONLY
		return err
	}
	pass("the drive is write-protected", 0)
	loudnessDriveStatfs = func(p string, st *unix.Statfs_t) error {
		err := unix.Statfs(p, st)
		st.Bavail, st.Bsize = lostCoverSpare/2, 1
		return err
	}
	pass("the drive is full", 0)
	loudnessDriveStatfs = statfs
	pass("nobody needs the drive", 1)

	// The library did not change: not even the list is read again. It changed: nothing new is found, nothing is written.
	if err := os.Remove(f.files[1]); err != nil {
		t.Fatal(err)
	}
	before := fileSigOf(list)
	pass("once more", 1)
	if _, err := db.Exec(`UPDATE Track SET filename='x' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	pass("the library changed", 1)
	if fileSigOf(list) != before {
		t.Fatal("the list was written again")
	}
	// A mount put the song back to be looked at again: that changed the list and not the library.
	if err := os.WriteFile(list, []byte(`{"uuid":"`+tdUUID+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(aside); err != nil {
		t.Fatal(err)
	}
	pass("a mount changed the list", 1)

	// A library that cannot be read is said once.
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	if err := os.WriteFile(filepath.Join(tdDrive(t, f), "m.db"), []byte("this is no library"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.s.lostCoversPass(context.Background())
	a.s.lostCoversPass(context.Background())
	if n := strings.Count(said.String(), "looking for lost covers"); n != 1 {
		t.Fatalf("said %d times: %s", n, &said)
	}
	n, more, err := dbhealer.FindLostCovers(context.Background(), f.vol, func(context.Context, string) ([]byte, error) {
		t.Error("a song is opened a second time")
		return nil, os.ErrNotExist
	}, func() error { return nil })
	if n != 0 || more || err != nil {
		t.Fatalf("%d, %v, %v", n, more, err)
	}
}
