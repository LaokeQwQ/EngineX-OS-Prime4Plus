package stemsproc

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// #576: a computer that naps in the middle of a list of songs. The deck made every song that found no computer itself, in basic
// quality; one log had nine of twelve songs like that.

type rig576 struct {
	t        *testing.T
	settings string
	a        *away
	there    atomic.Bool // the computer answers
	looks    atomic.Int32
	sessions atomic.Int32
	url      string
	atLook   func(n int32)
}

func newRig576(t *testing.T, settings string, list bool) *rig576 {
	exe, _ := os.Executable()
	t.Setenv("STEMS_TEST_WORKER", "1")
	dir := t.TempDir()
	r := &rig576{t: t, settings: filepath.Join(dir, "settings.conf")}
	r.set(settings)
	b := &stems.Backend{Worker: []string{exe}, Slot: make(chan struct{}, 1), Name: stems.Neural, Log: io.Discard}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/v1/engine" {
			r.sessions.Add(1)
		}
		b.ServeHTTP(w, q)
	}))
	t.Cleanup(s.Close)
	r.url = s.URL
	r.a = newAway(func(k string) string {
		if k == "ENGINEX_UI_SETTINGS" {
			return r.settings
		}
		return ""
	})
	r.a.list, r.a.told, r.a.every = filepath.Join(dir, "list"), filepath.Join(dir, "run", "away.json"), 5*time.Millisecond
	if list {
		r.mark(os.Getpid())
	}
	return r
}

// mark says that the service with this number makes a list.
func (r *rig576) mark(pid int) {
	if err := os.WriteFile(r.a.list, []byte(strconv.Itoa(pid)), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig576) set(settings string) {
	if err := os.WriteFile(r.settings, []byte(settings), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig576) find(context.Context) (stems.LANState, bool) {
	n := r.looks.Add(1)
	if r.atLook != nil {
		r.atLook(n)
	}
	st := stems.LANState{Endpoint: r.url, Hostname: "MacBook-Pro.local", Backend: stems.Neural}
	if !r.there.Load() {
		st.Backend = ""
		return st, false
	}
	return st, true
}

// song makes one and reports who made it.
func (r *rig576) song() (local bool, receipt stems.RenderReceipt) {
	r.t.Helper()
	in := engineInput(6)
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := runTargetWithReceipt(withAway(ctx, r.a), readStemsTarget(r.a.getenv), stems.Client{}, r.find, func(in io.Reader, out io.Writer) error {
		local = true
		return stems.LocalRender(in, out)
	}, strings.NewReader(in), &out, func(x stems.RenderReceipt) { receipt = x })
	if err != nil {
		r.t.Fatal(err)
	}
	checkSession(r.t, in, out.Bytes())
	return local, receipt
}

func (r *rig576) note() *stems.Away {
	old := stems.AwayNote
	stems.AwayNote = r.a.told
	defer func() { stems.AwayNote = old }()
	return stems.WaitsFor()
}

// The service crashed while it made a list: that list is gone, and nothing takes its mark away until the service runs again. A song that
// a DJ asks for meanwhile must not wait for twelve hours.
func TestAMarkOfAServiceThatEndedHoldsNothingUp(t *testing.T) {
	r := newRig576(t, "stems_target=lan\n", true)
	r.mark(1 << 30)
	if local, _ := r.song(); !local {
		t.Fatal("the computer is away, and the song was not made on the deck")
	}
	if r.a.more(awayAnySong) {
		t.Fatal("in the middle of a song it waits as for a list")
	}
	r.mark(os.Getpid())
	if !r.a.wouldWait() || !r.a.more(awayAnyList) {
		t.Fatal("the list of a service that runs does not wait")
	}
}

func TestASongOfAListWaitsForTheComputer(t *testing.T) {
	r := newRig576(t, "stems_target=lan\n", true)
	r.atLook = func(n int32) {
		if n == 3 {
			if a := r.note(); a == nil || a.Who != "MacBook-Pro" || time.Since(time.Unix(a.Since, 0)) > time.Minute {
				t.Errorf("the Web Console is told %+v", a)
			}
		}
		if n == 4 {
			r.there.Store(true)
		}
	}
	local, receipt := r.song()
	if local || r.sessions.Load() != 1 || receipt.Fallback || receipt.Engine != stems.Neural {
		t.Fatalf("made on the deck: %v, sessions %d, receipt %+v", local, r.sessions.Load(), receipt)
	}
	if r.note() != nil {
		t.Error("the note stays behind")
	}
}

func TestWhoDoesNotWait(t *testing.T) {
	for _, c := range []struct {
		name, settings string
		list, waits    bool
	}{
		{"a song that the DJ asked for on the deck", "stems_target=lan\n", false, false},
		{"a list that the deck may make as well", "stems_target=auto\nstems_quality=standard\n", true, false},
		{"a list in High quality, which only a computer makes", "stems_target=auto\nstems_quality=high\n", true, true},
		{"a list for the server", "stems_target=server\n", true, true},
		{"a list for the deck", "stems_target=local\nstems_quality=high\n", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig576(t, c.settings, c.list)
			// Whoever waits is freed by the DJ, who chooses the deck. Whoever does not is through by itself, or r.song says so after ten seconds.
			var waited atomic.Bool
			if c.waits {
				go func() {
					for end := time.Now().Add(5 * time.Second); r.note() == nil && time.Now().Before(end); time.Sleep(time.Millisecond) {
					}
					waited.Store(r.note() != nil)
					r.set("stems_target=local\n")
				}()
			}
			local, _ := r.song()
			if !local {
				t.Fatal("no computer was there, and yet the deck did not make it")
			}
			if waited.Load() != c.waits {
				t.Fatalf("waited %v, want %v", waited.Load(), c.waits)
			}
			if r.note() != nil {
				t.Error("the note stays behind")
			}
		})
	}
}

// How long a song waits that has begun on the computer.
func TestHowLongASongWaitsInTheMiddle(t *testing.T) {
	for _, c := range []struct {
		settings string
		list     bool
		most     time.Duration
	}{
		{"stems_target=lan\n", false, time.Minute},
		{"stems_target=lan\n", true, awayThisList},
		{"stems_target=auto\n", true, awayAnyList},
		{"stems_target=auto\nstems_quality=high\n", true, awayThisList},
		{"stems_target=local\n", true, 0},
	} {
		r := newRig576(t, c.settings, c.list)
		if c.most > 0 && !r.a.more(c.most-time.Second) {
			t.Errorf("%q, list %v: gives up before %v", c.settings, c.list, c.most)
		}
		if r.a.more(c.most) {
			t.Errorf("%q, list %v: still waits after %v", c.settings, c.list, c.most)
		}
	}
}

// Engine kills the helper of a song that is taken off its queue: its note says nothing any more.
func TestTheNoteOfAHelperThatIsGoneSaysNothing(t *testing.T) {
	r := newRig576(t, "stems_target=lan\n", true)
	os.MkdirAll(filepath.Dir(r.a.told), 0o755)
	os.WriteFile(r.a.told, []byte(`{"since":1,"who":"x","pid":4194304999}`), 0o644)
	if a := r.note(); a != nil {
		t.Fatalf("%+v", a)
	}
}
