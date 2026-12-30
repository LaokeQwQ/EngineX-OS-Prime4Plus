package bridge

import (
	"context"
	"database/sql"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// rollBack plays back the journal that a change which was cut off left beside the drive's library (the drive pulled, or the power
// gone, while it was written). Whoever opens the library for writing does that; a look that only reads cannot, and the mount window
// begins with one: the insertion failed with "attempt to write a readonly database" (on a unit until Engine had opened the library,
// which plays the journal back itself). A journal that begins with a zero is finished with.
//
// Engine takes no file locks, so nothing but this tells whether a journal has a live owner: it is played back only while the drive is
// one Engine has not been told of (the mount hook says so: unseen) and no program has the library open. Otherwise it is left.
func rollBack(ctx context.Context, dir string, unseen bool) {
	p := filepath.Join(dir, "m.db")
	for _, name := range []string{p, p + "-journal"} {
		if st, err := os.Lstat(name); err != nil || !st.Mode().IsRegular() {
			return // nothing to play back, or nothing that is written through a link
		}
	}
	f, err := os.Open(p + "-journal")
	if err != nil {
		return
	}
	var first [1]byte
	_, err = io.ReadFull(f, first[:])
	_ = f.Close()
	if err != nil || first[0] == 0 {
		return
	}
	if !unseen || enginedb.OpenElsewhere(p) != 0 {
		log.Printf("rb-bridge: a change to the drive's library was cut off; it is left as it is: Engine may have the library open")
		return
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p}).String()+"?mode=rw&_pragma=busy_timeout(1000)")
	if err != nil {
		return
	}
	defer db.Close()
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master").Scan(&n); err != nil {
		log.Printf("rb-bridge: the journal of a change that was cut off could not be played back: %v", err)
		return
	}
	log.Printf("rb-bridge: a change to the drive's library that was cut off is undone")
}
