package dbhealer

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A drive with a normal library (5,700 songs) took the whole time an insertion has, every time: the head of each cover file was read
// again, and the packed values of each song were unpacked and judged again. What was done by then was lost, for all of it is one
// transaction, and so the library's upkeep never came to its end, nor the verified copy behind it.
//
// checked is the memory of what was found in order. An entry says that this content needs nothing: of a song the values themselves are
// in it, of a cover file its name, size and time. A song with new cues or a new cover is another entry, and is looked at. It is kept
// when the time runs out as well, so that the next insertion begins where this one ended. Without the file, or with one that is
// damaged, everything is looked at, as before.
const (
	checkedFile  = ".enginex-checked"    // in Database2
	checkedHead  = "EngineX checked 1\n" // another number when a check looks for more than it did: the old memory says nothing about that
	checkedLeast = 256                   // of so few songs and covers no file is made: they are looked at in no time
	checkedMost  = 1 << 19
	// One of so many covers is looked at at every insertion although it is known: its file can have been damaged without a new time.
	coverRound = 64
	// And of the covers that are nowhere one of so many: the DJ can have put them there.
	noCoverRound = 8

	checkedCounts = 16 // the bytes of from and behind in the file
)

// The DJ waits for the drive while its songs and covers are looked at. After so long a mount leaves the rest of them to the next one,
// which knows what this one found in order. Without a limit the first insertions of a large library took all the time there is.
var (
	songsShare  = 3 * time.Second
	coversShare = 2 * time.Second
)

type checked struct {
	root, uuid string
	known      []uint64 // sorted, from the file
	fine       []uint64 // found in order now
	left       bool     // a step ended at its share of the time
	turn       uint64   // of this insertion, for due
	// The songs are looked at in the order of their numbers. Those of a very large library take several insertions: from is the last song
	// that was looked at, 0 when the next insertion begins at the first one, and next what it will be once this one's changes are written.
	from, next, was int64 // was: what the file says
	// behind: the last insertion ended before the covers and the history had their turn. This one leaves the songs out.
	behind bool
}

// checkedTurn picks the turn of an insertion; a test sets it.
var checkedTurn = rand.Uint64

func checkedPath(root string) string {
	return filepath.Join(root, "Engine Library", "Database2", checkedFile)
}

// readChecked reads the memory of the library uuid on root. Another library's says nothing.
func readChecked(root, uuid string) *checked {
	c := &checked{root: root, uuid: uuid, turn: checkedTurn()}
	if !validCursorUUID(uuid) {
		return c
	}
	p := checkedPath(root)
	head := []byte(checkedHead + uuid + "\n")
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() < int64(len(head)+checkedCounts) || st.Size() > int64(len(head)+checkedCounts+8*checkedMost) {
		return c
	}
	b, err := os.ReadFile(p)
	if err != nil || !bytes.HasPrefix(b, head) || (len(b)-len(head))%8 != 0 {
		return c
	}
	b = b[len(head):]
	c.from, c.behind = int64(binary.LittleEndian.Uint64(b)), b[8] != 0
	c.next, c.was, b = c.from, c.from, b[checkedCounts:]
	c.known = make([]uint64, 0, len(b)/8)
	for ; len(b) > 0; b = b[8:] {
		c.known = append(c.known, binary.LittleEndian.Uint64(b))
	}
	slices.Sort(c.known)
	return c
}

// checkedInRound reports whether a multi-insertion song scan is still underway.
func checkedInRound(root, uuid string) bool {
	c := readChecked(root, uuid)
	return c.from > 0 || c.behind
}

// knows says whether this content was found in order before, and keeps that for the next time.
func (c *checked) knows(key uint64) bool {
	if c == nil {
		return false
	}
	if _, ok := slices.BinarySearch(c.known, key); !ok {
		return false
	}
	c.fine = append(c.fine, key)
	return true
}

// due says whether something known is looked at all the same this time, as one of round.
func (c *checked) due(key, round uint64) bool {
	return c == nil || key%round == c.turn%round
}

func (c *checked) good(key uint64) {
	if c != nil {
		c.fine = append(c.fine, key)
	}
}

// save writes the memory. ended: every step had its turn. whole: and every song and cover was seen; what was not is gone then.
func (c *checked) save(ended, whole bool) {
	if c == nil || !validCursorUUID(c.uuid) {
		return
	}
	was := c.behind
	c.behind = !ended
	whole = whole && !c.left
	slices.Sort(c.fine)
	all := c.fine
	if !whole {
		all = append(slices.Clone(c.fine), c.known...)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	if len(all) > checkedMost {
		all = slices.Compact(slices.Clone(c.fine))
	}
	if slices.Equal(all, c.known) && c.from == c.was && c.behind == was {
		return // as nearly always: nothing is written to the drive
	}
	// A small cache can be skipped, but it must still carry unfinished scan progress.
	if len(all) < checkedLeast && c.from == 0 && !c.behind {
		if len(c.known) > 0 || c.was != 0 || was {
			_ = os.Remove(checkedPath(c.root))
			c.known, c.fine, c.was = nil, nil, 0
		}
		return
	}
	b := append(make([]byte, 0, len(checkedHead)+len(c.uuid)+1+checkedCounts+8*len(all)), checkedHead+c.uuid+"\n"...)
	b = binary.LittleEndian.AppendUint64(b, uint64(c.from))
	behind := uint64(0)
	if c.behind {
		behind = 1
	}
	b = binary.LittleEndian.AppendUint64(b, behind)
	for _, k := range all {
		b = binary.LittleEndian.AppendUint64(b, k)
	}
	writeCursorFile(checkedPath(c.root), string(b))
	c.known, c.fine, c.was = all, nil, c.from
}

// songKey is the content of a song that healPerformance judges.
func songKey(analyzed bool, parts ...[]byte) uint64 {
	h := md5.New()
	head := make([]byte, 2, 2+4*len(parts))
	head[0] = 's'
	if analyzed {
		head[1] = 1
	}
	for _, p := range parts {
		head = binary.LittleEndian.AppendUint32(head, uint32(len(p)))
	}
	_, _ = h.Write(head)
	for _, p := range parts {
		_, _ = h.Write(p)
	}
	var sum [md5.Size]byte
	return binary.LittleEndian.Uint64(h.Sum(sum[:0]))
}

// coverKey is a cover file as its folder shows it.
func coverKey(name string, st os.FileInfo) uint64 {
	h := md5.New()
	var n [17]byte
	n[0] = 'c'
	binary.LittleEndian.PutUint64(n[1:], uint64(st.Size()))
	binary.LittleEndian.PutUint64(n[9:], uint64(st.ModTime().UnixNano()))
	_, _ = h.Write(n[:])
	_, _ = io.WriteString(h, name)
	var sum [md5.Size]byte
	return binary.LittleEndian.Uint64(h.Sum(sum[:0]))
}

// blobCoverKey is a cover that stands in the library itself.
func blobCoverKey(m artworkBlobMeta) uint64 {
	h := md5.New()
	var n [17]byte
	n[0] = 'b'
	binary.LittleEndian.PutUint64(n[1:], uint64(m.id))
	binary.LittleEndian.PutUint64(n[9:], uint64(m.size))
	_, _ = h.Write(n[:])
	_, _ = fmt.Fprint(h, m.hash)
	var got [md5.Size]byte
	return binary.LittleEndian.Uint64(h.Sum(got[:0]))
}

// noCoverKey is a cover that the library names, and that is neither on the drive nor in one of its songs. To find that out songs are
// opened, up to all that have this cover.
func noCoverKey(row int64, sum []byte) uint64 {
	h := md5.New()
	var n [9]byte
	n[0] = 'n'
	binary.LittleEndian.PutUint64(n[1:], uint64(row))
	_, _ = h.Write(n[:])
	_, _ = h.Write(sum)
	var got [md5.Size]byte
	return binary.LittleEndian.Uint64(h.Sum(got[:0]))
}

// tried is a note of work on the whole library that takes too long for every insertion, its check or its verified copy: the next Left ones
// leave it out, unless there is more time for it, or less to do.
type tried struct {
	Size int64 `json:"size"` // of the library
	MS   int64 `json:"ms"`   // the time there had been for it
	Left int   `json:"left"`
	Cut  bool  `json:"cut,omitempty"` // it did not come to its end, so nothing came of it
}

const (
	leaveCut    = 7 // so many insertions after one whose time ended such work
	leaveSlow   = 3 // after one that came to its end and took longer than slowFrom
	leaveBacked = 1 // at the most of a library that has a verified copy: should it be damaged, that copy can take its place
)

// slowFrom is how long an insertion may read the whole library and go through its songs before the next ones leave that out. A normal
// library of 6,000 songs takes half of it.
var slowFrom = 5 * time.Second

func readTried(p string) (t tried, ok bool) {
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 256 {
		return t, false
	}
	b, err := os.ReadFile(p)
	return t, err == nil && json.Unmarshal(b, &t) == nil && t.Size > 0 && t.MS > 0
}

func (t tried) write(p string) {
	if b, err := json.Marshal(t); err == nil {
		writeCursorFile(p, string(b))
	}
}

// leaveOut says whether the work that p keeps the note of is left out at this insertion, and counts it.
func leaveOut(p string, size int64, left time.Duration) (t tried, out bool) {
	t, ok := readTried(p)
	if !ok || t.Left <= 0 || size < t.Size/10*9 || t.Cut && left > time.Duration(t.MS)*time.Millisecond*3/2 {
		return t, false
	}
	t.Left--
	t.write(p)
	return t, true
}

// checkTriedPath is the note of the check of the whole library, copyTriedPath that of its verified copy.
func checkTriedPath(root string) string {
	return filepath.Join(root, "Engine Library", "Database2", ".enginex-check-tried")
}

func copyTriedPath(root string) string { return filepath.Join(snapshotDir(root), "copy.tried") }

type checkedCtx struct{}

// withChecked hands the memory of the library that is being looked at down to the steps.
func withChecked(ctx context.Context, c *checked) context.Context {
	return context.WithValue(ctx, checkedCtx{}, c)
}

func checkedOf(ctx context.Context) *checked {
	c, _ := ctx.Value(checkedCtx{}).(*checked)
	return c
}
