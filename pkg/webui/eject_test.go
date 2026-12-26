package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// ejectBench is a drive with songs and the mark the mount hook makes with each of Engine's tries to unmount it.
type ejectBench struct {
	media, drive string
	songs        []string
}

func newEjectBench(t *testing.T, songs int) *ejectBench {
	t.Helper()
	old := prolink.EjectingDir
	prolink.EjectingDir = t.TempDir()
	t.Cleanup(func() { prolink.EjectingDir = old })
	b := &ejectBench{media: t.TempDir()}
	b.drive = filepath.Join(b.media, "CARD")
	for i := range songs {
		p := filepath.Join(b.drive, "Music", string(rune('a'+i))+".wav")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("a song"), 0o600); err != nil {
			t.Fatal(err)
		}
		b.songs = append(b.songs, p)
	}
	return b
}

func (b *ejectBench) try(t *testing.T, ago time.Duration) {
	t.Helper()
	mark, at := prolink.EjectingMark(b.drive), time.Now().Add(-ago)
	if err := errors.Join(os.WriteFile(mark, nil, 0o600), os.Chtimes(mark, at, at)); err != nil {
		t.Fatal(err)
	}
}

// held is what this process has open on the drive.
func (b *ejectBench) held() (out []string) {
	fds, _ := os.ReadDir("/proc/self/fd")
	for _, fd := range fds {
		if l, _ := os.Readlink("/proc/self/fd/" + fd.Name()); strings.HasPrefix(l, b.drive+"/") {
			out = append(out, l)
		}
	}
	return out
}

func soon(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

// readSong is a decoder: the song is open until it is through, or until the ticker says stop.
func readSong(path string, tick func() error, ticks int, opened *atomic.Int32) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened.Add(1)
	for range ticks {
		time.Sleep(2 * time.Millisecond)
		if err := tick(); err != nil {
			return err
		}
	}
	return nil
}

type readingLibraryAnalyzer struct {
	retryLibraryAnalyzer
	opened atomic.Int32
	ticks  atomic.Int32
}

func (l *readingLibraryAnalyzer) PrepareExisting(ctx context.Context, path string, opts analyzer.Options) (*analyzer.PreparedAnalysis, error) {
	if err := readSong(path, opts.Ticker.Tick, int(l.ticks.Load()), &l.opened); err != nil {
		return nil, err
	}
	return l.retryLibraryAnalyzer.PrepareExisting(ctx, path, opts)
}

func (b *ejectBench) analyze(t *testing.T) (*Server, *readingLibraryAnalyzer, func() libraryAnalyzeStatus) {
	t.Helper()
	noOtherTestsDecks(t)
	fake := &readingLibraryAnalyzer{retryLibraryAnalyzer: retryLibraryAnalyzer{root: b.drive}}
	fake.ticks.Store(1 << 20)
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: fake})
	t.Cleanup(j.Close)
	s := New(Config{AccessToken: "test", StateDir: t.TempDir(), MediaRoot: b.media}, j)
	t.Cleanup(func() { s.Close() })
	w := httptest.NewRecorder()
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Join(b.drive, "Music")+`","force":true}`)))
	var queued libraryAnalyzeStatus
	if err := json.Unmarshal(w.Body.Bytes(), &queued); err != nil || w.Code != http.StatusAccepted {
		t.Fatal(w.Code, err, w.Body)
	}
	soon(t, "the first song is not read", func() bool { return fake.opened.Load() == 1 && len(b.held()) == 1 })
	return s, fake, func() libraryAnalyzeStatus {
		st, _ := s.libraryAnalysis.get(queued.ID)
		return st
	}
}

// Analyze over a folder or a list opens one song after the other: the drive was never free for the half minute Engine tries.
func TestLibraryAnalysisLetsGoOfADriveBeingEjected(t *testing.T) {
	b := newEjectBench(t, 3)
	_, fake, status := b.analyze(t)
	b.try(t, 0)
	soon(t, "the song is still open while Engine tries to unmount the drive", func() bool { return len(b.held()) == 0 })
	for range 20 { // and no other one is opened meanwhile
		b.try(t, 0)
		if h := b.held(); len(h) > 0 || fake.opened.Load() != 1 {
			t.Fatalf("opened again: %v, %d songs", h, fake.opened.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The drive has gone: the job ends and says why.
	if err := os.RemoveAll(b.drive); err != nil {
		t.Fatal(err)
	}
	b.try(t, time.Minute)
	soon(t, "the job does not end", func() bool { return status().State == "canceled" })
	if st := status(); st.Error != "the drive was ejected" || st.Current != "" {
		t.Fatalf("status %+v", st)
	}
}

// An Eject that failed or was given up leaves its mark behind: the job goes on, with the song it was at.
func TestLibraryAnalysisGoesOnWhenTheDriveStays(t *testing.T) {
	b := newEjectBench(t, 2)
	_, fake, status := b.analyze(t)
	b.try(t, 0)
	soon(t, "the song is still open", func() bool { return len(b.held()) == 0 })
	fake.ticks.Store(1)
	b.try(t, time.Minute)
	soon(t, "the job does not go on", func() bool { return status().State == "done" })
	if st := status(); st.Analyzed != 2 || len(st.Errors) != 0 || fake.opened.Load() != 3 {
		t.Fatalf("status %+v, %d reads", st, fake.opened.Load())
	}
}

// The loudness of a whole library is measured while the decks are quiet, and that is when a DJ ejects a drive.
func TestLoudnessLetsGoOfADriveBeingEjected(t *testing.T) {
	b := newEjectBench(t, 2)
	oldDir := analyzer.LoudnessDir
	analyzer.LoudnessDir = t.TempDir()
	t.Cleanup(func() { analyzer.LoudnessDir = oldDir })
	s := New(Config{AccessToken: "test", StateDir: t.TempDir(), MediaRoot: b.media}, nil)
	t.Cleanup(func() { s.Close() })
	q := s.trackGainQueue()
	var opened atomic.Int32
	var short atomic.Bool
	q.guard = func() *resourceguard.Guard { return resourceguard.New(resourceguard.Config{Disabled: true}) }
	q.busy = func(bool) (bool, string) { return false, "" }
	q.holdPoll, q.driveImport, q.prune = 2*time.Millisecond, nil, nil
	q.measure = func(path string, tk analyzer.Ticker) (analyzer.FileLoudness, error) {
		ticks := 1 << 20
		if short.Load() {
			ticks = 1
		}
		return analyzer.FileLoudness{LUFS: -10, PeakDB: -1, Stereo: true}, readSong(path, tk.Tick, ticks, &opened)
	}
	for i, song := range b.songs {
		q.enqueue(&trackGainJob{key: trackGainKey{tgLibUUID, int64(i + 1)}, file: song, bulk: true, backfill: true})
	}
	soon(t, "no song is read", func() bool { return len(b.held()) == 1 })
	b.try(t, 0)
	soon(t, "the song is still open while Engine tries to unmount the drive", func() bool { return len(b.held()) == 0 })
	for range 20 {
		b.try(t, 0)
		if h := b.held(); len(h) > 0 || opened.Load() != 1 {
			t.Fatalf("opened again: %v, %d songs", h, opened.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
	for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); { // and the page says so all the time, without a flicker
		if st := q.backfillStatus(); st.Paused != "drive ejecting" {
			t.Fatalf("status %+v", st)
		}
	}
	// A song that a DJ loads from another drive does not wait behind it.
	short.Store(true)
	other := filepath.Join(t.TempDir(), "loaded.wav")
	if err := os.WriteFile(other, []byte("a song"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.try(t, 0)
	q.enqueue(&trackGainJob{key: trackGainKey{tgLibUUID, 9}, file: other})
	soon(t, "the loaded song waits for the drive that is being ejected", func() bool {
		b.try(t, 0)
		_, ok := analyzer.LookupLoudnessEntry(tgLibUUID, 9)
		return ok
	})
	if _, one := analyzer.LookupLoudnessEntry(tgLibUUID, 1); one || opened.Load() != 2 {
		t.Fatalf("a song of the drive was read meanwhile (%d songs opened)", opened.Load())
	}
	b.try(t, time.Minute) // it stayed in
	soon(t, "the songs are not measured", func() bool {
		_, one := analyzer.LookupLoudnessEntry(tgLibUUID, 1)
		_, two := analyzer.LookupLoudnessEntry(tgLibUUID, 2)
		return one && two
	})
}

func TestDriveOf(t *testing.T) {
	s := &Server{cfg: Config{MediaRoot: "/media"}}
	for file, want := range map[string]string{
		"/media/CARD/Music/a.wav": "/media/CARD", "/media/CARD": "/media/CARD", "/media": "", "/data/music/a.wav": "", "/media/../data/a.wav": "", "a.wav": "",
	} {
		if got := s.driveOf(file); got != want {
			t.Errorf("driveOf(%q) = %q, want %q", file, got, want)
		}
	}
}
