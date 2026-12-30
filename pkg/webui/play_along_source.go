package webui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"os"
	"sync"
	"time"
)

// alongSource is a song's file while it is being downloaded, for one reader that begins at the start: a Read waits for what is not here.
// When the line cuts the download, it can begin anew: with the same file emptied, or with another one. The reader goes on where it was,
// after the new file has shown the same bytes up to there.
type alongSource struct {
	mu    sync.Mutex
	moved chan struct{} // closed when a download begins or all are over
	turn  int           // how often a download has begun
	size  int64         // of the whole file; 0: not known yet
	over  bool          // no download is on its way any more
	err   error         // and this is how the last one ended
	begun alongMark     // when the present download was heard of, and what was here then
	marks []alongMark   // the same at times of the last seconds
	file  *os.File      // opened when the download says it: at its end the file gets another name, and tags, in a file of its own
	cut   error         // why it did not get the rest
	most  int64         // how much of the song has ever been here, by whichever download
	grew  time.Time     // and since when
	// The reader's alone:
	at     int64
	sum    hash.Hash // of what it has had
	proved int       // the turn whose beginning is known to be the same
}

type alongMark struct {
	when time.Time
	here int64
}

var (
	errAlongOther = errors.New("the source sent another file than before")
	errAlongShort = errors.New("the song's file ended before its length")
)

// alongLook is how often a waiting reader looks whether the file has grown. A variable for tests.
var alongLook = 40 * time.Millisecond

func newAlongSource() *alongSource {
	return &alongSource{moved: make(chan struct{}), sum: sha256.New()}
}

func (a *alongSource) tellLocked() {
	close(a.moved)
	a.moved = make(chan struct{})
}

// comes is told by the download (Jobs.comes): its bytes go to the file at path from now on, size of them in the end.
func (a *alongSource) comes(path string, size int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.over {
		return
	}
	if a.size != 0 && a.size != size {
		a.err = errAlongOther
	}
	f, err := os.Open(path)
	if err != nil {
		return // it is whole already: whoever waits for the download gets it
	}
	if a.file != nil {
		_ = a.file.Close()
	}
	a.file, a.size, a.turn = f, size, a.turn+1
	a.begun, a.marks = alongMark{when: time.Now()}, nil
	if st, err := f.Stat(); err == nil {
		a.begun.here = st.Size()
	}
	a.tellLocked()
}

// look sees whether more of the song is here than ever before; when is the time of the last such byte. What a download brings once more does not
// count: with the memory full each try fills the room that the one before it has given back.
func (a *alongSource) look() (when time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.file != nil {
		if st, err := a.file.Stat(); err == nil && st.Size() > a.most {
			a.most, a.grew = st.Size(), time.Now()
		}
	}
	return a.grew
}

// failed is why the reader did not get the rest.
func (a *alongSource) failed() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cut
}

// end says that no download is on its way any more.
func (a *alongSource) end(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.over {
		a.over = true
		if a.err == nil {
			a.err = err
		}
		a.tellLocked()
	}
}

func (a *alongSource) close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.file != nil {
		_ = a.file.Close()
		a.file = nil
	}
}

// current is the file of the download that runs, and how much of it is there.
func (a *alongSource) current() (f *os.File, here, size int64, turn int, moved chan struct{}, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	moved, size, turn = a.moved, a.size, a.turn
	if errors.Is(a.err, errAlongOther) {
		return nil, 0, size, turn, moved, a.err
	}
	if a.file == nil {
		if a.over {
			return nil, 0, size, turn, moved, a.lastLocked()
		}
		return nil, 0, size, turn, moved, nil
	}
	st, err := a.file.Stat()
	if err != nil {
		return nil, 0, size, turn, moved, err
	}
	here = min(st.Size(), a.size)
	if now := time.Now(); len(a.marks) == 0 || now.Sub(a.marks[len(a.marks)-1].when) >= 100*time.Millisecond {
		a.marks = append(a.marks, alongMark{now, here})
		for len(a.marks) > 2 && now.Sub(a.marks[1].when) >= alongSpeedOver {
			a.marks = a.marks[1:]
		}
	}
	if a.over && here < a.size {
		return a.file, here, size, turn, moved, a.lastLocked()
	}
	return a.file, here, size, turn, moved, nil
}

func (a *alongSource) lastLocked() error {
	if a.err != nil {
		return a.err
	}
	return errAlongShort
}

// alongSpeedOver is the time over which the line's speed is measured.
const alongSpeedOver = 4 * time.Second

// speed is what the line brings at present, in bytes a second (0: not known yet), and how much is still missing. The slower of the last
// seconds and of the whole download counts.
func (a *alongSource) speed() (perSecond float64, missing int64) {
	_, here, size, _, _, _ := a.current()
	a.mu.Lock()
	defer a.mu.Unlock()
	if size == 0 || here <= a.begun.here || len(a.marks) == 0 {
		return 0, size - here
	}
	now := time.Now()
	all, last := now.Sub(a.begun.when).Seconds(), now.Sub(a.marks[0].when).Seconds()
	if all < 0.25 {
		return 0, size - here
	}
	perSecond = float64(here-a.begun.here) / all
	if last > 0.5 {
		perSecond = min(perSecond, float64(here-a.marks[0].here)/last)
	}
	return perSecond, size - here
}

// reader reads the song for the decoder, until ctx is over.
func (a *alongSource) reader(ctx context.Context) io.Reader { return alongReader{ctx, a} }

type alongReader struct {
	ctx context.Context
	a   *alongSource
}

func (r alongReader) Read(p []byte) (int, error) {
	n, err := r.next(p)
	if err != nil && err != io.EOF {
		r.a.mu.Lock()
		r.a.cut = err
		r.a.mu.Unlock()
	}
	return n, err
}

func (r alongReader) next(p []byte) (int, error) {
	a := r.a
	for {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
		f, here, size, turn, moved, err := a.current()
		if f != nil && here >= a.at && a.proved != turn {
			if a.proved != 0 && a.at > 0 {
				same, gone := a.sameUntilHere(f, turn)
				if gone {
					continue
				}
				if !same {
					return 0, errAlongOther
				}
			}
			a.proved = turn
		}
		if errors.Is(err, errAlongOther) {
			return 0, err
		}
		if size > 0 && a.at == size {
			return 0, io.EOF
		}
		if f != nil && here > a.at {
			n, e := f.ReadAt(p[:min(int64(len(p)), here-a.at)], a.at)
			if !a.stillAt(turn) { // it was emptied under the read
				continue
			}
			if n > 0 {
				a.sum.Write(p[:n])
				a.at += int64(n)
				return n, nil
			}
			if e != nil && e != io.EOF {
				return 0, e // the card or the memory, not the line
			}
		}
		if err != nil {
			return 0, err
		}
		if err := alongPause(r.ctx, moved, alongLook); err != nil {
			return 0, err
		}
	}
}

func (a *alongSource) stillAt(turn int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.turn == turn
}

// sameUntilHere compares what the reader has had with the beginning of the new file.
func (a *alongSource) sameUntilHere(f *os.File, turn int) (same, gone bool) {
	sum := sha256.New()
	n, err := io.Copy(sum, io.NewSectionReader(f, 0, a.at))
	if !a.stillAt(turn) {
		return false, true
	}
	return err == nil && n == a.at && bytes.Equal(sum.Sum(nil), a.sum.Sum(nil)), false
}

func alongPause(ctx context.Context, moved <-chan struct{}, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-moved:
	case <-t.C:
	}
	return nil
}
