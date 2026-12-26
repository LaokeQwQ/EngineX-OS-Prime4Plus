package rbstate

import (
	"context"
	"io"
	"os"
)

// readAheadMax is the largest library ReadAhead takes into the page cache: beyond it the pages read
// first could be gone again before they are used, on a deck that needs its memory for itself.
const readAheadMax = 192 << 20

// ReadAhead reads the file at path once from its start to its end, so that what follows finds its
// pages in the page cache. It is for SQLite's own check of a library, which visits every page, table
// by table: on a card with a few milliseconds a request that was a request for each page, and a
// library of 5,000 songs did not get through it in an insertion (#505). In order it is the same
// bytes in requests of many pages. An error or the end of ctx only ends it early.
func ReadAhead(ctx context.Context, path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > readAheadMax {
		return
	}
	buf := make([]byte, 1<<20)
	for ctx.Err() == nil {
		if _, err := io.ReadFull(f, buf); err != nil {
			return
		}
	}
}
