package webui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func randomBytes(n int, seed uint64) []byte {
	r, b := rand.New(rand.NewPCG(seed, 1)), []byte(nil)
	for len(b) < n {
		v := r.Uint64()
		b = append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24), byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56))
	}
	return b[:n]
}

type readEnd struct {
	b   []byte
	err error
}

// counted is a buffer that says how much is in it while it is being written.
type counted struct {
	bytes.Buffer
	n *atomic.Int64
}

func (c *counted) Write(b []byte) (int, error) {
	defer c.n.Add(int64(len(b)))
	return c.Buffer.Write(b)
}

// readsAlong reads a source as the decoder does, some hundred bytes at a time, and gives all of it at its end; had is how much it has so far.
func readsAlong(ctx context.Context, a *alongSource) (end <-chan readEnd, had *atomic.Int64) {
	out, had := make(chan readEnd, 1), new(atomic.Int64)
	go func() {
		got := counted{n: had}
		_, err := io.CopyBuffer(struct{ io.Writer }{&got}, a.reader(ctx), make([]byte, 700))
		out <- readEnd{got.Bytes(), err}
	}()
	return out, had
}

func writeAt(t *testing.T, f *os.File, b []byte, from, to int) {
	t.Helper()
	for at := from; at < to; at += 5000 {
		if _, err := f.WriteAt(b[at:min(at+5000, to)], int64(at)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
}

// What a download does with its file while somebody reads it along: at its end the file gets another name and its tags, a cut line empties it,
// and another try writes to another one. The reader gets the song's own bytes, once.
func TestAlongReaderGetsTheSongOnce(t *testing.T) {
	song := randomBytes(300_000, 1)
	size := int64(len(song))
	for name, download := range map[string]func(t *testing.T, a *alongSource, path string, f *os.File){
		"its name and tags at the end": func(t *testing.T, a *alongSource, path string, f *os.File) {
			writeAt(t, f, song, 0, len(song))
			final := path + ".mp3"
			if err := os.Rename(path, final); err != nil {
				t.Error(err)
			}
			tagged := append(bytes.Repeat([]byte("ID3 title"), 1000), song...) // as TagInPlace does it: a new file under the old name
			if err := os.WriteFile(final+".tmp", tagged, 0o644); err != nil {
				t.Error(err)
			}
			if err := os.Rename(final+".tmp", final); err != nil {
				t.Error(err)
			}
			a.end(nil)
		},
		"a cut line, the same file emptied": func(t *testing.T, a *alongSource, path string, f *os.File) {
			writeAt(t, f, song, 0, 200_000)
			time.Sleep(20 * time.Millisecond)
			if err := f.Truncate(0); err != nil {
				t.Error(err)
			}
			time.Sleep(20 * time.Millisecond)
			a.comes(path, size)
			writeAt(t, f, song, 0, len(song))
			a.end(nil)
		},
		"another try, another file": func(t *testing.T, a *alongSource, path string, f *os.File) {
			writeAt(t, f, song, 0, 200_000)
			time.Sleep(20 * time.Millisecond)
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
			g, err := os.Create(path + "-2")
			if err != nil {
				t.Error(err)
				return
			}
			defer g.Close()
			a.comes(path+"-2", size)
			writeAt(t, g, song, 0, len(song))
			a.end(nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "part")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			a := newAlongSource()
			defer a.close()
			got, had := readsAlong(t.Context(), a)
			a.comes(path, size)
			download(t, a, path, f)
			if g := <-got; g.err != nil || !bytes.Equal(g.b, song) || had.Load() != size || a.failed() != nil {
				t.Fatalf("%d of %d bytes, the same: %v, %v, %v", len(g.b), size, bytes.Equal(g.b, song[:min(len(song), len(g.b))]), g.err, a.failed())
			}
		})
	}
}

// What must never become part of a song: the bytes of another one, and an end that is none.
func TestAlongReaderTellsWhatIsNotTheSong(t *testing.T) {
	song, other := randomBytes(300_000, 1), randomBytes(300_000, 2)
	gone := errors.New("the line is gone")
	for name, c := range map[string]struct {
		next func(a *alongSource, path string, f *os.File)
		want error
	}{
		"other bytes": {func(a *alongSource, path string, f *os.File) {
			_ = f.Truncate(0)
			a.comes(path, int64(len(song)))
			_, _ = f.WriteAt(other, 0)
			a.end(nil)
		}, errAlongOther},
		"another length": {func(a *alongSource, path string, f *os.File) {
			a.comes(path, int64(len(song))+1)
			_, _ = f.WriteAt(append(song, 1), 0)
			a.end(nil)
		}, errAlongOther},
		"the line is gone":     {func(a *alongSource, path string, f *os.File) { a.end(gone) }, gone},
		"whole, says somebody": {func(a *alongSource, path string, f *os.File) { a.end(nil) }, errAlongShort},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "part")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			a := newAlongSource()
			defer a.close()
			got, had := readsAlong(t.Context(), a)
			a.comes(path, int64(len(song)))
			writeAt(t, f, song, 0, 100_000)
			for end := time.Now().Add(5 * time.Second); had.Load() < 100_000 && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
			c.next(a, path, f)
			if g := <-got; !errors.Is(g.err, c.want) || !bytes.Equal(g.b, song[:len(g.b)]) || !errors.Is(a.failed(), c.want) {
				t.Fatalf("%d bytes, %v, %v; want %v", len(g.b), g.err, a.failed(), c.want)
			}
		})
	}
	ctx, stop := context.WithCancel(t.Context())
	a := newAlongSource()
	got, _ := readsAlong(ctx, a)
	stop()
	if g := <-got; !errors.Is(g.err, context.Canceled) {
		t.Fatal("nobody wants it any more:", g.err)
	}
}

// The speed that decides when a deck can have the song counts what the line brings now, not what was here when somebody came to it.
func TestAlongSpeed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "part")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(900_000); err != nil { // fetched for the offline library for a while
		t.Fatal(err)
	}
	a := newAlongSource()
	defer a.close()
	a.comes(path, 1_000_000)
	if per, missing := a.speed(); per != 0 || missing != 100_000 {
		t.Fatal("at once:", per, missing)
	}
	start := time.Now()
	for i := range 8 {
		time.Sleep(50 * time.Millisecond)
		if err := f.Truncate(900_000 + 5000*int64(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	real := 40_000 / time.Since(start).Seconds()
	if per, missing := a.speed(); per < real*0.7 || per > real*1.3 || missing != 60_000 {
		t.Fatalf("%.0f bytes a second, %d missing; it brings %.0f", per, missing, real)
	}
	time.Sleep(1200 * time.Millisecond) // the line stands still
	if per, _ := a.speed(); per > real/2 {
		t.Fatalf("%.0f after a stop, before %.0f", per, real)
	}
}
