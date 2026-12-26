package history

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var epoch = time.Unix(1730000000, 0)

func config() Config { return Config{MinPlay: time.Second, MaxGap: time.Second, ByteBudget: 8192} }
func open(t *testing.T, dir, id string) *Store {
	t.Helper()
	s, err := Open(dir, id, config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
func private(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	return d
}
func event(deck int, gen uint64, ms int64, playing bool) Event {
	return Event{Deck: deck, Generation: gen, At: epoch.Add(time.Duration(ms) * time.Millisecond), Playing: playing, Artist: "Synthetic artist", Title: "Synthetic track"}
}
func obs(t *testing.T, s *Store, e Event, want bool) {
	t.Helper()
	got, err := s.Observe(e)
	if err != nil || got != want {
		t.Fatalf("deck %d generation %d at %v got %t, %v; want %t", e.Deck, e.Generation, e.At, got, err, want)
	}
}
func TestRemoteQualificationReloadAndReplay(t *testing.T) {
	s := open(t, private(t), "set-1")
	obs(t, s, event(1, 1, 0, true), false)
	obs(t, s, event(1, 1, 400, true), false)
	obs(t, s, event(1, 2, 600, true), false)  // same title, new load; old one never qualified
	obs(t, s, event(1, 1, 900, false), false) // displaced stop must not stop load 2
	obs(t, s, event(1, 2, 1300, true), false)
	obs(t, s, event(1, 2, 1250, true), false) // old timestamp
	obs(t, s, event(1, 2, 1650, false), true) // stopped just after threshold
	obs(t, s, event(1, 2, 1650, false), false)
	obs(t, s, event(1, 3, 2000, true), false)
	obs(t, s, event(1, 3, 10000, true), false) // lost contact: do not credit missing time
	obs(t, s, event(1, 3, 11000, true), true)
	obs(t, s, event(2, 1, 2000, true), false)
	obs(t, s, event(2, 1, 3000, true), true)
	rows, err := s.Snapshot("set-1")
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	if rows[0].Generation != 2 || rows[0].StartedMS != epoch.UnixMilli()+600 || rows[1].Deck != 2 || rows[2].StartedMS != epoch.UnixMilli()+10000 {
		t.Fatal(rows)
	}
	if rows[0].Media != "" {
		t.Fatal("synthesized filename")
	}
}
func TestRotationRecoveryAndBudget(t *testing.T) {
	d := private(t)
	s := open(t, d, "set-1")
	const entries = 60
	for gen := 1; gen <= entries; gen++ {
		e := event(1, uint64(gen), int64(gen*2000), true)
		e.Title = strings.Repeat("q", 180)
		obs(t, s, e, false)
		e.At = e.At.Add(time.Second)
		obs(t, s, e, true)
		st, err := os.Stat(filepath.Join(d, journal))
		if err != nil || st.Size()*2 > int64(config().ByteBudget) {
			t.Fatal(st, err)
		}
	}
	rows, _ := s.Snapshot("set-1")
	if len(rows) >= entries || len(rows) == 0 || rows[len(rows)-1].Generation != entries {
		t.Fatal(len(rows))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Model a power cut after staging but before publication. Staged bytes must never become history.
	if err := os.WriteFile(filepath.Join(d, stage), []byte("{partial"), 0600); err != nil {
		t.Fatal(err)
	}
	s = open(t, d, "set-1")
	if _, err := os.Stat(filepath.Join(d, stage)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	obs(t, s, event(1, 1, 999000, true), false)
	obs(t, s, event(1, 1, 1000000, true), false)
	got, _ := s.Snapshot("set-1")
	if len(got) != len(rows) || got[len(got)-1] != rows[len(rows)-1] {
		t.Fatal("different recovered log")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	next := open(t, d, "set-2")
	obs(t, next, event(1, 1, 0, true), false)
	obs(t, next, event(1, 1, 1000, true), true)
	old, _ := next.Snapshot("set-1")
	if len(old) == 0 {
		t.Fatal("new session erased old session")
	}
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(d, "set-1", config()); err == nil {
		t.Fatal("reopened finalized session")
	}
}
func TestPublishFailureKeepsPriorRecordsAndRetries(t *testing.T) {
	d := private(t)
	s := open(t, d, "set")
	obs(t, s, event(1, 1, 0, true), false)
	obs(t, s, event(1, 1, 1000, true), true)
	before, err := os.ReadFile(filepath.Join(d, journal))
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic staging failure at the filesystem API, not a test hook in the store.
	if err := os.Mkdir(filepath.Join(d, stage), 0700); err != nil {
		t.Fatal(err)
	}
	obs(t, s, event(1, 2, 2000, true), false)
	if ok, err := s.Observe(event(1, 2, 3000, true)); ok || err == nil {
		t.Fatal(ok, err)
	}
	after, err := os.ReadFile(filepath.Join(d, journal))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("old snapshot changed", err)
	}
	if err := os.Remove(filepath.Join(d, stage)); err != nil {
		t.Fatal(err)
	}
	obs(t, s, event(1, 2, 3000, true), true)
}
func TestPrivatePathsAndFailClosedRecovery(t *testing.T) {
	d := private(t)
	if _, err := Open(d, "../set", config()); err == nil {
		t.Fatal("unsafe session id")
	}
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(d, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(link, "set", config()); err == nil {
		t.Fatal("symlink directory accepted")
	}
	s := open(t, d, "set")
	if _, err := Open(d, "other", config()); err == nil {
		t.Fatal("two writers")
	}
	for _, m := range []string{"../song.wav", "https://host/song.wav", "C:\\outside.wav", "#EXTINF.wav", "x\na.wav", "x\x00.wav", ".hidden.wav", "track.txt"} {
		e := event(1, 1, 0, true)
		e.Media = m
		if _, err := s.Observe(e); err == nil {
			t.Errorf("unsafe media %q", m)
		}
	}
	for _, f := range []Event{event(0, 1, 0, true), event(5, 1, 0, true), event(1, 0, 0, true), {Deck: 1, Generation: 1, Playing: true}} {
		if _, err := s.Observe(f); err == nil {
			t.Error("accepted invalid event")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{stage, journal} {
		p := filepath.Join(d, target)
		if err := os.Symlink(outside, p); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(d, "set", config()); err == nil {
			t.Fatalf("%s symlink accepted", target)
		}
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "unchanged" {
		t.Fatal(b, err)
	}
	if err := os.WriteFile(filepath.Join(d, journal), []byte("truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(d, "set", config()); err == nil {
		t.Fatal("corruption removed silently")
	}
}
func TestSafeExports(t *testing.T) {
	s := open(t, private(t), "set")
	e := event(1, 1, 3000, true)
	e.Title = "=SUM(1,2)\r\n#EXTINF:0"
	e.Artist = "@ DJ \"hi\""
	obs(t, s, e, false)
	e.At = e.At.Add(time.Second)
	obs(t, s, e, true)
	e = event(1, 2, 5000, true)
	e.Media = "Mix 2.wav"
	obs(t, s, e, false)
	e.At = e.At.Add(time.Second)
	obs(t, s, e, true)
	export := func(f Format, r *Recording) string {
		t.Helper()
		var b bytes.Buffer
		if err := s.Export(&b, "set", f, r); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if lines := strings.Split(strings.TrimSpace(export(TXT, nil)), "\n"); len(lines) != 2 {
		t.Fatal(lines)
	}
	csvRows, err := csv.NewReader(strings.NewReader(export(CSV, nil))).ReadAll()
	if err != nil || len(csvRows) != 3 || csvRows[1][2] != "'@ DJ \"hi\"" || csvRows[1][3] != "'=SUM(1,2) #EXTINF:0" {
		t.Fatal(csvRows, err)
	}
	var p Play
	if err := json.Unmarshal([]byte(strings.Split(export(JSONL, nil), "\n")[0]), &p); err != nil || p.Title != "=SUM(1,2)\r\n#EXTINF:0" {
		t.Fatal(p, err)
	}
	if got := export(M3U8, nil); !strings.Contains(got, "# No local media:") || strings.Count(got, "\n#EXTINF:") != 1 || !strings.HasSuffix(got, "\nMix 2.wav\n") {
		t.Fatal(got)
	}
	cue := export(CUE, &Recording{"set.wav", epoch})
	if !strings.Contains(cue, "INDEX 01 00:03:00") || !strings.Contains(cue, "PERFORMER \"@ DJ 'hi'\"") {
		t.Fatal(cue)
	}
	for _, r := range []*Recording{nil, {"../set.wav", epoch}, {"set.wav", epoch.Add(time.Hour)}} {
		var b bytes.Buffer
		if s.Export(&b, "set", CUE, r) == nil || b.Len() != 0 {
			t.Fatal("invalid CUE partially written")
		}
	}
}

func TestSnapshotAllAndClear(t *testing.T) {
	s := open(t, private(t), "session")
	obs(t, s, event(1, 1, 0, true), false)
	obs(t, s, event(1, 1, 1000, true), true)
	all, err := s.SnapshotAll()
	if err != nil || len(all) != 1 {
		t.Fatalf("snapshot all: %v %v", all, err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	all, err = s.SnapshotAll()
	if err != nil || len(all) != 0 {
		t.Fatalf("snapshot after clear: %v %v", all, err)
	}
	obs(t, s, event(1, 1, 2000, true), false)
	obs(t, s, event(1, 1, 3000, true), true)
}
func TestRacingCloseAndWriters(t *testing.T) {
	s := open(t, private(t), "set")
	var wg sync.WaitGroup
	ready := make(chan struct{}, 4)
	proceed := make(chan struct{})
	for deck := 1; deck <= 4; deck++ {
		wg.Add(1)
		go func(d int) {
			defer wg.Done()
			for g := 1; g <= 30; g++ {
				if g == 2 {
					ready <- struct{}{}
					<-proceed
				}

				e := event(d, uint64(g), int64(3000*g), true)
				_, err := s.Observe(e)
				if errors.Is(err, ErrClosed) {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				e.At = e.At.Add(time.Second)
				if _, err := s.Observe(e); err != nil && !errors.Is(err, ErrClosed) {
					t.Error(err)
					return
				}
				var b bytes.Buffer
				if err := s.Export(&b, "set", CSV, nil); err != nil && !errors.Is(err, ErrClosed) {
					t.Error(err)
					return
				}
			}
		}(deck)
	}
	for i := 0; i < 4; i++ {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("writer stalled")
		}
	}
	rows, err := s.Snapshot("set")
	if err != nil || len(rows) != 4 {
		t.Fatal(rows, err)
	}
	close(proceed)
	for i := 0; i < 12; i++ {
		if _, err := s.Snapshot("set"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Observe(event(1, 1, 0, true)); !errors.Is(err, ErrClosed) {
		t.Fatal(fmt.Sprint(err))
	}
}

// Force process exit with a held directory flock and a torn, unpublished sibling.
// The recovery path must retain the committed file and dedup watermark, not
// promote the partial next generation. This is a process-crash test, not a
// physical loss-of-power claim.
func TestProcessExitRecovery(t *testing.T) {
	if os.Getenv("ENGINEX_HISTORY_CRASH_CHILD") == "yes" {
		d := os.Getenv("ENGINEX_HISTORY_TEST_DIR")
		s, err := Open(d, "set", config())
		if err != nil {
			t.Fatal(err)
		}
		obs(t, s, event(1, 1, 0, true), false)
		obs(t, s, event(1, 1, 1000, true), true)
		if err := os.WriteFile(filepath.Join(d, stage), []byte("{partial"), 0600); err != nil {
			t.Fatal(err)
		}
		os.Exit(37)
	}
	d := private(t)
	c := exec.Command(os.Args[0], "-test.run=^TestProcessExitRecovery$")
	c.Env = append(os.Environ(), "ENGINEX_HISTORY_CRASH_CHILD=yes", "ENGINEX_HISTORY_TEST_DIR="+d)
	out, err := c.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 37 {
		t.Fatalf("child: %v: %s", err, out)
	}
	s := open(t, d, "set")
	r, err := s.Snapshot("set")
	if err != nil || len(r) != 1 || r[0].Generation != 1 {
		t.Fatal(r, err)
	}
	obs(t, s, event(1, 1, 2000, true), false)
}
func TestBudgetRoundedBeforeAtomicReplacement(t *testing.T) {
	d := private(t)
	cfg := config()
	cfg.ByteBudget = 20001
	s, err := Open(d, "set", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.limit*2 > cfg.ByteBudget {
		t.Fatal("combined snapshots exceed budget")
	}
	for g := 1; g <= 200; g++ {
		e := event(1, uint64(g), int64(2000*g), true)
		e.Title = strings.Repeat("☀", 120)
		obs(t, s, e, false)
		e.At = e.At.Add(time.Second)
		obs(t, s, e, true)
	}
	st, err := os.Stat(filepath.Join(d, journal))
	if err != nil || st.Size() > int64(s.limit) {
		t.Fatal(st, err)
	}
}
