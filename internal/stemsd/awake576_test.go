package stemsd

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

type sleeper struct{ held, let atomic.Int32 }

func (s *sleeper) awake(after time.Duration, log io.Writer) *awake {
	return &awake{after: after, log: log, hold: func() (func(), error) {
		s.held.Add(1)
		return func() { s.let.Add(1) }, nil
	}}
}

func (s *sleeper) is(t *testing.T, when string, held, let int32) {
	t.Helper()
	if s.held.Load() != held || s.let.Load() != let {
		t.Fatalf("%s: asked to stay awake %d times and let go %d times, want %d and %d", when, s.held.Load(), s.let.Load(), held, let)
	}
}

// #576: nobody touches the computer while a deck has it make Stems, so it went to sleep after a few minutes, in the middle of a song.
func TestTheComputerStaysAwakeWhileItMakesStems(t *testing.T) {
	var s sleeper
	var log bytes.Buffer
	a := s.awake(40*time.Millisecond, &log)
	s.is(t, "nothing to do", 0, 0)
	one := a.working()
	two := a.working() // two decks at once
	s.is(t, "two songs", 1, 0)
	one()
	one() // called twice it counts once
	time.Sleep(60 * time.Millisecond)
	s.is(t, "one of them is still in work", 1, 0)
	two()
	three := a.working() // the next song of the list comes before the time is over
	time.Sleep(60 * time.Millisecond)
	s.is(t, "the next song", 1, 0)
	three()
	for end := time.Now().Add(5 * time.Second); s.let.Load() == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	s.is(t, "a while after the last", 1, 1)
	four := a.working() // a list later that day
	s.is(t, "another list", 2, 1)
	a.close() // the program ends
	four()
	s.is(t, "closed", 2, 2)
	if n := strings.Count(log.String(), "\n"); n != 1 {
		t.Fatalf("%d lines in the log, want one: %s", n, log.String())
	}
}

func TestAComputerThatCannotBeKeptAwakeSaysSoOnce(t *testing.T) {
	var log bytes.Buffer
	a := &awake{after: time.Millisecond, log: &log, hold: func() (func(), error) { return nil, errors.New("not allowed") }}
	for range 3 {
		a.working()()
	}
	a.close()
	if got := log.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "not allowed") {
		t.Fatalf("log: %q", got)
	}
}

// The computer is told of a whole song from its first byte to its end, however that comes.
func TestTheBackendTellsWhenASongBeginsAndEnds(t *testing.T) {
	var now, all atomic.Int32
	b := &stems.Backend{Worker: []string{"/bin/sh", "-c", "exec cat"}, Slot: make(chan struct{}, 1), Name: stems.Neural,
		Working: func() func() { now.Add(1); all.Add(1); return func() { now.Add(-1) } }}
	s := httptest.NewServer(b)
	defer s.Close()
	r, w := io.Pipe()
	req, _ := http.NewRequest("POST", s.URL+"/v1/engine", r)
	req.Header.Set("X-Stems-Protocol", stems.Protocol)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if now.Load() != 1 {
		t.Fatalf("a song is in work, told %d", now.Load())
	}
	w.Close()
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	for end := time.Now().Add(5 * time.Second); now.Load() != 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	if now.Load() != 0 || all.Load() != 1 {
		t.Fatalf("after its end %d in work, %d in all", now.Load(), all.Load())
	}
	http.Get(s.URL + "/healthz") // a deck that only looks keeps nobody awake
	if all.Load() != 1 {
		t.Fatal("a look counts as a song")
	}
}

// systemd's way: a program that reads from us keeps the computer awake and ends with us; refused, the smaller request is made.
func TestLinuxAsksSystemd(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$@" >> "` + dir + `/asked"
case "$*" in *idle:sleep*) [ -e "` + dir + `/refuse" ] && exit 1 ;; esac
for a in "$@"; do last=$a; done
"$last"
echo ended >> "` + dir + `/asked"
`
	if err := os.WriteFile(filepath.Join(dir, "systemd-inhibit"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	asked := func() string { b, _ := os.ReadFile(filepath.Join(dir, "asked")); return string(b) }
	for _, refuse := range []bool{false, true} {
		os.Remove(filepath.Join(dir, "asked"))
		if refuse {
			os.WriteFile(filepath.Join(dir, "refuse"), nil, 0o644)
		}
		let, err := holdAwake()
		if err != nil {
			t.Fatal(err)
		}
		if got := asked(); strings.Contains(got, "ended") || refuse != strings.Contains(got, "--what=idle ") || !strings.Contains(got, "--what=idle:sleep ") {
			t.Fatalf("refused %v: %s", refuse, got)
		}
		let()
		if !strings.HasSuffix(asked(), "ended\n") {
			t.Fatalf("still holds: %s", asked())
		}
	}
	t.Setenv("PATH", t.TempDir()) // no systemd: nothing sends such a computer to sleep
	if let, err := holdAwake(); err != nil {
		t.Fatal(err)
	} else {
		let()
	}
	if _, err := exec.LookPath("systemd-inhibit"); err == nil {
		t.Fatal("the test found one")
	}
}
