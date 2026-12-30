package rbstate

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
)

// readAheadMax is the largest library ReadAhead takes into the page cache in any case: beyond it the pages read
// first could be gone again before they are used, on a deck that needs its memory for itself. A larger one is read
// when it is less than half of the memory that is free now (memFree).
const readAheadMax = 192 << 20

var memInfo = "/proc/meminfo"

// memFree is what the kernel says can be used without swapping, in bytes; 0 when it does not say.
func memFree() int64 {
	b, err := os.ReadFile(memInfo)
	if err != nil {
		return 0
	}
	_, rest, ok := strings.Cut(string(b), "MemAvailable:")
	f := strings.Fields(rest)
	if !ok || len(f) < 2 || f[1] != "kB" {
		return 0
	}
	kb, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil || kb < 0 || kb > 1<<40 {
		return 0
	}
	return kb << 10
}

// ReadAhead reads the file at path once from its start to its end, so that what follows finds its
// pages in the page cache. It is for SQLite's own check of a library, which visits every page, table
// by table: on a card with a few milliseconds a request that was a request for each page, and a
// library of 5,000 songs did not get through it in an insertion (#505). In order it is the same
// bytes in requests of many pages. An error or the end of ctx only ends it early; whole says that it came to the end of the file.
func ReadAhead(ctx context.Context, path string) (whole bool) {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > readAheadMax && st.Size() > memFree()/2 {
		return false
	}
	buf := make([]byte, 1<<20)
	for ctx.Err() == nil {
		if _, err := io.ReadFull(f, buf); err != nil {
			return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		}
	}
	return false
}
