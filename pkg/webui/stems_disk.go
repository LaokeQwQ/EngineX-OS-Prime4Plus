package webui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// Computers that make the Stems of whole songs (stems_computers.go, #548) need each song's file from the drive and give a file of about a third of its
// size back, while the DJ may be playing from that very drive. stemsDisk does all of that reading and writing: one piece at a time, however many computers
// there are, on a thread of its own with a low priority. While a deck loads it stands still. While one plays, or somebody works on the screen, the pieces
// are small and it rests after each one, longer after a slow one: the drive is there for Engine at least two thirds of the time. (Measured with two decks
// that played from a stick with 20 MB/s reading, 6 MB/s writing and stops of 300 ms, and a third one that loaded: Engine never waited longer than 41 ms
// for a read, as without a list, and with a rest of four times and 1 MB/s it was no better. At full speed it waited over 50 ms 51 times in 150 s.)

const (
	stemsPieceFree = 512 << 10
	stemsPiecePlay = 64 << 10
)

var (
	stemsDiskRest    = 2                     // while a deck plays: so many times as long as the piece took
	stemsDiskMost    = 4.0 * (1 << 20)       // and at most so many bytes in a second
	stemsDiskPoll    = 50 * time.Millisecond // while a deck loads
	stemsLockedPause = time.Second           // while another part of us writes on the drive
	stemsLockedMost  = 15 * time.Minute      // so long at most
	stemsSyncRange   = syncStemsRange        // tests count
	stemsSyncFile    = (*os.File).Sync
	stemsInUsePause  = 500 * time.Millisecond // while Engine still reads the old Stems of a song
)

var (
	errStemsEject = errors.New("the drive is being ejected")
	errSongRead   = errors.New("the song cannot be read")
)

type stemsDisk struct {
	s    *Server
	work chan func()
	// writes: one finished file after the other goes to a drive, so that none lies in pieces between the others.
	writes chan struct{}
}

// newStemsDisk runs until ctx ends; over is closed then.
func (s *Server) newStemsDisk(ctx context.Context) (d *stemsDisk, over chan struct{}) {
	d, over = &stemsDisk{s: s, work: make(chan func()), writes: make(chan struct{}, 1)}, make(chan struct{})
	serve := func(*resourceguard.Throttle) error {
		for {
			select {
			case f := <-d.work:
				f()
			case <-ctx.Done():
				return nil
			}
		}
	}
	go func() {
		defer close(over)
		if err := resourceguard.New(resourceguard.MountConfig()).Run(ctx, serve); err != nil && ctx.Err() == nil {
			_ = serve(nil)
		}
	}()
	return d, over
}

// careful reports whether the DJ may notice what we do to a drive: a deck plays or loads, somebody works on the screen, or nobody knows what the decks do.
func (d *stemsDisk) careful() bool {
	playing, loading := d.s.deckBusy("")
	return playing || loading || !d.s.decksKnown() || d.s.uiBusy()
}

func (d *stemsDisk) piece() int {
	if d.careful() {
		return stemsPiecePlay
	}
	return stemsPieceFree
}

// do has one piece of work done when no deck loads, and rests afterwards.
func (d *stemsDisk) do(ctx context.Context, bytes int, f func() error) error {
	done := make(chan error, 1)
	job := func() {
		for {
			if ctx.Err() != nil {
				done <- ctx.Err()
				return
			}
			if _, loading := d.s.deckBusy(""); !loading {
				break
			}
			time.Sleep(stemsDiskPoll)
		}
		began := time.Now()
		err := f()
		took := time.Since(began)
		done <- err
		if d.careful() {
			time.Sleep(min(max(took*time.Duration(stemsDiskRest), time.Duration(float64(bytes)/stemsDiskMost*float64(time.Second))), 5*time.Second))
		}
	}
	select {
	case d.work <- job:
		return <-done
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stemsSource is a song's file on its way to a computer. It is closed as soon as it is read: an open file keeps a drive from being ejected.
type stemsSource struct {
	d      *stemsDisk
	ctx    context.Context
	f      *os.File
	mount  string
	marked bool // the mark of an Eject that failed stays
	size   int64
	at     int64
	buf    []byte
	left   []byte
	moved  func() // told that something came
}

// openStemsSource opens the file of a pinned song: that very file, a plain one, on its own drive. A library's row may name any place; nothing but a song
// of that drive ever leaves the unit.
func (d *stemsDisk) openStemsSource(ctx context.Context, p *stemsPin) (*stemsSource, error) {
	bad := func(err error) (*stemsSource, error) { return nil, fmt.Errorf("%w: %w", errSongRead, err) }
	real, err := filepath.EvalSymlinks(p.TrackPath)
	if err != nil {
		return bad(err)
	}
	root, err := filepath.EvalSymlinks(p.Drive)
	if err != nil {
		return bad(err)
	}
	if rel, err := filepath.Rel(root, real); err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, stemsWhyError(stemsWhyAudioUnreadable)
	}
	if _, ok := stems.SongKind(real); !ok {
		return nil, stemsWhyError(stemsWhyAudioUnreadable)
	}
	f, err := os.OpenFile(real, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return bad(err)
	}
	fi, err := f.Stat()
	if err == nil && (!fi.Mode().IsRegular() || fi.Size() != p.AudioSize || fi.ModTime().UnixMilli() != p.AudioMTime || stemsFileCTime(fi) != p.AudioCTime) {
		err = stemsWhyError(stemsWhyChanged)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &stemsSource{d: d, ctx: ctx, f: f, mount: p.Drive, marked: previewEjecting(p.Drive), size: fi.Size()}, nil
}

func (r *stemsSource) Read(p []byte) (int, error) {
	if len(r.left) == 0 {
		if r.f == nil {
			return 0, io.EOF
		}
		n := int(min(int64(r.d.piece()), r.size-r.at))
		if cap(r.buf) < n {
			r.buf = make([]byte, n)
		}
		r.buf = r.buf[:n]
		err := r.d.do(r.ctx, n, func() error {
			if !r.marked && previewEjecting(r.mount) {
				return errStemsEject
			}
			_, err := r.f.ReadAt(r.buf, r.at)
			dropStemsCache(r.f, r.at, int64(n)) // the unit has better use for its memory
			return err
		})
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return 0, fmt.Errorf("%w: %w", errSongRead, err)
		}
		r.left, r.at = r.buf, r.at+int64(n)
		if r.moved != nil {
			r.moved()
		}
		if r.at >= r.size {
			r.close()
		}
	}
	n := copy(p, r.left)
	r.left = r.left[n:]
	return n, nil
}

func (r *stemsSource) close() {
	if r.f != nil {
		r.f.Close()
		r.f = nil
	}
}

// stemsPart is a finished Stems file on its way to its drive, under a name that nobody takes for Stems until it is whole.
type stemsPart struct {
	d      *stemsDisk
	ctx    context.Context
	lib    string // the library's folder
	mount  string
	marked bool
	path   string
	f      *os.File
	buf    []byte
	at     int64
	turn   bool
	moved  func() // told that it goes on, or only waits for its turn
	comes  func() // told once, when the first of it is there
}

// stemsPartSuffix ends the name of such a file. drive_stems.py removes what a stop left behind, as sweepStemsParts does.
const stemsPartSuffix = ".stems.part"

func (w *stemsPart) Write(p []byte) (int, error) {
	n := len(p)
	if w.comes != nil {
		w.comes()
		w.comes = nil
	}
	for len(p) > 0 {
		size := w.d.piece()
		k := min(len(p), max(size-len(w.buf), 0))
		w.buf, p = append(w.buf, p[:k]...), p[k:]
		if len(w.buf) >= size {
			if err := w.flush(); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

func (w *stemsPart) flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	for !w.turn {
		w.moves()
		select {
		case w.d.writes <- struct{}{}:
			w.turn = true
		case <-time.After(5 * time.Second):
		case <-w.ctx.Done():
			return w.ctx.Err()
		}
	}
	err := w.locked(len(w.buf), func() error {
		if w.f == nil {
			if err := stemsOurFolder(w.lib); err != nil {
				return err
			}
			f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
			if err != nil {
				return err
			}
			w.f = f
		}
		if _, err := w.f.Write(w.buf); err != nil {
			return err
		}
		// On its way to the drive now, not all of it at the end: that would keep the drive busy for seconds in one go.
		return stemsSyncRange(w.f, w.at, int64(len(w.buf)))
	})
	w.at += int64(len(w.buf))
	w.buf = w.buf[:0]
	return err
}

func (w *stemsPart) moves() {
	if w.moved != nil {
		w.moved()
	}
}

// locked does a piece of work on the drive while no other part of us writes there (rb-bridge that converts a stick or writes cues back).
func (w *stemsPart) locked(bytes int, f func() error) error {
	for began := time.Now(); ; {
		w.moves()
		err := w.d.do(w.ctx, bytes, func() error {
			if !w.marked && previewEjecting(w.mount) {
				return errStemsEject
			}
			unlock, err := rbstate.LockVolume(w.mount, 0)
			if err != nil {
				return err
			}
			defer unlock()
			return f()
		})
		if !errors.Is(err, rbstate.ErrLocked) || time.Since(began) > stemsLockedMost {
			return err
		}
		select {
		case <-time.After(stemsLockedPause):
		case <-w.ctx.Done():
			return w.ctx.Err()
		}
	}
}

// finish has all of the file on the drive, not only on its way there.
func (w *stemsPart) finish() error {
	if err := w.flush(); err != nil {
		return err
	}
	if w.f == nil {
		return errors.New("an empty file")
	}
	return w.locked(0, func() error {
		err := errors.Join(stemsSyncFile(w.f), w.f.Close())
		w.f = nil
		return err
	})
}

// end lets the next file onto the drive, and removes this one unless it has its name by now.
func (w *stemsPart) end() {
	if w.f != nil {
		w.f.Close()
		w.f = nil
	}
	if w.turn {
		if err := os.Remove(w.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("stems manager: %q not removed: %v", w.path, err)
		}
		<-w.d.writes
		w.turn = false
	}
}

// stemsOurFolder makes a library's folder for EngineX' own Stems (stems.OursDir). A link in its place is not followed: only this drive is written to.
func stemsOurFolder(lib string) error {
	dir := stems.Dir(lib, true)
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Mkdir(d, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
			return errors.New(d + " is not a folder")
		}
	}
	return stems.VerifyStemsDir(lib, dir)
}

// sweepStemsParts removes what a unit left that was switched off, or lost the drive, while it wrote. mine are the files being written.
func sweepStemsParts(lib string, mine func(path string) bool) {
	dir := stems.Dir(lib, true)
	if stems.VerifyStemsDir(lib, dir) != nil {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if p := filepath.Join(dir, e.Name()); strings.HasSuffix(e.Name(), stemsPartSuffix) && e.Type().IsRegular() && !mine(p) {
			os.Remove(p)
		}
	}
}

// syncStemsFolder has a folder's names on the drive. Not every file system can.
func syncStemsFolder(dir string) {
	if f, err := os.Open(dir); err == nil {
		_ = f.Sync()
		f.Close()
	}
}
