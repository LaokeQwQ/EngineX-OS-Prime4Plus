package webui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/internal/testsongs"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// #548: all computers of the network make the Stems of a list at the same time.

func init() {
	if len(os.Args) == 3 && os.Args[1] == "song-program" { // a computer's program, see testsongs
		pace, _ := strconv.ParseFloat(os.Args[2], 64)
		testsongs.Program(os.Stdin, os.Stdout, pace)
		os.Exit(0)
	}
}

type testComputer struct {
	name string
	srv  *httptest.Server
	b    *stems.Backend
	up   atomic.Bool
	got  atomic.Int32 // songs that were sent to it
	mu   sync.Mutex
	last []byte // the last of them
}

type farmRig struct {
	*oldRig
	music     string
	moved     atomic.Bool            // another drive is in the place of this one
	playing   atomic.Bool            // a deck plays
	unit      atomic.Pointer[Server] // g.s, for the stand-in of the unit's screen: a test may start the service again
	mu        sync.Mutex
	computers []*testComputer
}

func farmTime[T any](t *testing.T, v *T, now T) {
	old := *v
	*v = now
	t.Cleanup(func() { *v = old })
}

// newFarmRig is a drive with these songs without Stems (testsongs.Song says what becomes of each), and no computer yet.
func newFarmRig(t *testing.T, songs ...string) *farmRig {
	t.Helper()
	farmTime(t, &stemsComputersTick, 20*time.Millisecond)
	farmTime(t, &stemsComputersLook, 100*time.Millisecond)
	farmTime(t, &stemsBusyPause, 50*time.Millisecond)
	farmTime(t, &stemsLockedPause, 10*time.Millisecond)
	g := &farmRig{oldRig: newOldRig(t)}
	farmTime(t, &findSongComputers, g.find)
	g.s.stemsMgr.mountStamp = func(root string) string {
		if g.moved.Load() {
			return "another drive"
		}
		return stemsMountInstance(root) + " vol=" + stemsVolumeID(mountDevices()[filepath.Clean(root)])
	}
	g.music = filepath.Join(g.media, "USB_DJ", "Music")
	g.exec(`ALTER TABLE Track ADD COLUMN length INTEGER`)
	for i, words := range songs {
		g.addSong(100+i, words, 200<<10)
	}
	g.set("stemsComputers=all")
	// The unit's screen: it tells what the decks do while it is asked to, once a second at least.
	g.unit.Store(g.s)
	over, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			if s := g.unit.Load(); s.deckClockWanted(time.Now()) {
				s.noteDeckPriority([]deckState{{Deck: 1, Playing: g.playing.Load()}}, time.Now())
			}
			select {
			case <-over:
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { close(over); <-done; g.unit.Load().Close() }) // the service ends before the times above are set back
	return g
}

func (g *farmRig) addSong(id int, words string, size int) {
	g.t.Helper()
	seconds := 30.0
	for _, w := range strings.Fields(words) {
		fmt.Sscanf(w, "seconds=%f", &seconds)
	}
	name := fmt.Sprintf("S%d.mp3", id)
	if err := os.WriteFile(filepath.Join(g.music, name), testsongs.Song(words, size), 0o644); err != nil {
		g.t.Fatal(err)
	}
	g.exec(fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid, length) VALUES (%d, '../Music/%s', '%s', 'Song %d', 'X', '', NULL, NULL, %d)`, id, name, name, id, int(seconds)))
}

func (g *farmRig) set(q string) {
	g.t.Helper()
	if w := g.do(smReq("POST", "/api/ui?"+q, "", "")); w.Code != 200 {
		g.t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
	}
}

func (g *farmRig) find(ctx context.Context, _ []string, timeout time.Duration) (out []stems.SongComputer) {
	g.mu.Lock()
	all := slices.Clone(g.computers)
	g.mu.Unlock()
	for _, c := range all {
		if !c.up.Load() {
			continue
		}
		if x, ok := stems.LookAtSongComputer(ctx, c.srv.URL, 5*time.Second); ok {
			x.Name = c.name
			out = append(out, x)
		}
	}
	return out
}

// computer comes into the network; pace: how much slower than the songs say it is.
func (g *farmRig) computer(name string, pace float64, qualities ...string) *testComputer {
	g.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		g.t.Fatal(err)
	}
	if qualities == nil {
		qualities = []string{stems.QualityStandard}
	}
	c := &testComputer{name: name, b: &stems.Backend{Name: stems.Neural, Slot: make(chan struct{}, 1), Log: io.Discard, Qualities: qualities, Worker: []string{exe}}}
	c.b.OfferSongs([]string{exe, "song-program", fmt.Sprint(pace)})
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == stems.SongPath {
			c.got.Add(1)
			var b bytes.Buffer
			r.Body = struct {
				io.Reader
				io.Closer
			}{io.TeeReader(r.Body, &b), r.Body}
			defer func() { c.mu.Lock(); c.last = b.Bytes(); c.mu.Unlock() }()
		}
		c.b.ServeHTTP(w, r)
	}))
	c.up.Store(true)
	g.mu.Lock()
	g.computers = append(g.computers, c)
	g.mu.Unlock()
	g.t.Cleanup(func() { c.srv.CloseClientConnections(); c.srv.Close(); c.b.Close() })
	return c
}

// dies: from one moment to the next nobody answers there.
func (c *testComputer) dies() {
	c.up.Store(false)
	c.srv.Listener.Close()
	c.srv.CloseClientConnections()
}

func (g *farmRig) ask() {
	g.t.Helper()
	l := g.none("")
	var ids []int64
	for _, f := range l.Files {
		if f.Renderable {
			ids = append(ids, f.TrackID)
		}
	}
	if why := g.firsts(l, ids...); len(why) != 0 {
		g.t.Fatal("refused:", why)
	}
}

type farmState struct {
	Requests []struct {
		ID, Title, Status, Reason, Computer string
		TrackID                             int64 `json:"trackId"`
	}
	Computers []stemsComputerRow
	Progress  *stemsProgress
	WaitsFor  *struct {
		Who   string
		Since int64
	} `json:"waitsFor"`
}

func (g *farmRig) state() farmState {
	g.t.Helper()
	w := g.do(smReq("GET", "/api/stems/requests", "", ""))
	var v farmState
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		g.t.Fatal(err)
	}
	for _, q := range v.Requests { // whoever has a song is named from the first moment
		if q.Status == "running" && q.Computer != "" && !slices.ContainsFunc(v.Computers, func(c stemsComputerRow) bool {
			return c.Name == q.Computer && slices.ContainsFunc(c.Songs, func(r stemsSongRow) bool { return r.Title == q.Title })
		}) {
			g.t.Errorf("%s has %q, and the console does not say so: %+v", q.Computer, q.Title, v.Computers)
		}
	}
	return v
}

func (v farmState) of(id int64) string {
	for _, q := range slices.Backward(v.Requests) {
		if q.TrackID == id {
			return strings.TrimSpace(q.Status + " " + q.Reason)
		}
	}
	return "not there"
}

// wait looks at the list until ok says yes; the state it ended with.
func (g *farmRig) wait(what string, ok func(farmState) bool) farmState {
	g.t.Helper()
	end := time.Now().Add(30 * time.Second)
	for {
		v := g.state()
		if ok(v) {
			return v
		}
		if time.Now().After(end) {
			g.t.Fatalf("%s: %+v", what, v)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (g *farmRig) over() farmState {
	g.t.Helper()
	return g.wait("the list ends", func(v farmState) bool {
		for _, q := range v.Requests {
			if q.Status == "pending" || q.Status == "running" {
				return false
			}
		}
		return true
	})
}

func (g *farmRig) stems(id int) string { return fmt.Sprintf("%d %s.stems", id, smUSBUUID) }

func (g *farmRig) good(id int, seconds float64) bool {
	b, err := os.ReadFile(filepath.Join(g.ours, g.stems(id)))
	return err == nil && bytes.Equal(b, testsongs.Stems(int64(seconds*44100), 44100))
}

// clean: nothing is left of a file that was not finished, and no program of ours has a file of the drive open.
func (g *farmRig) clean() {
	g.t.Helper()
	entries, _ := os.ReadDir(g.ours)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".part") {
			g.t.Errorf("left behind: %s", e.Name())
		}
	}
	fds, _ := os.ReadDir("/proc/self/fd")
	for _, fd := range fds {
		if to, err := os.Readlink("/proc/self/fd/" + fd.Name()); err == nil && strings.HasPrefix(to, g.media) && !strings.Contains(to, ".db") {
			g.t.Errorf("still open: %s", to)
		}
	}
}

func songList(n int, words string) (out []string) {
	for range n {
		out = append(out, words)
	}
	return out
}

func TestAListIsSharedByAllComputers_548(t *testing.T) {
	g := newFarmRig(t, songList(12, "seconds=30 pace=40ms")...)
	quick, middle, slow := g.computer("quick", 0.5), g.computer("middle", 1), g.computer("slow", 3)
	g.ask()
	both := 0
	seen := g.wait("two songs each", func(v farmState) bool {
		both = 0
		for _, c := range v.Computers {
			if len(c.Songs) == 2 && c.State == "works" {
				both++
			}
		}
		return both == 3 || v.of(111) == "done made"
	})
	if both != 3 {
		t.Errorf("no computer had one song and one ahead: %+v", seen.Computers)
	}
	if q := g.next("?left=0"); q != nil {
		t.Errorf("Engine gets %d, which a computer has", q.TrackID)
	}
	if p := g.state().Progress; p == nil || p.Done+p.Left != 12 {
		t.Errorf("progress %+v", p)
	}
	v := g.over()
	for i := range 12 {
		if v.of(int64(100+i)) != "done made" || !g.good(100+i, 30) {
			t.Errorf("song %d: %s, file good: %v", 100+i, v.of(int64(100+i)), g.good(100+i, 30))
		}
	}
	if quick.got.Load() < middle.got.Load() || middle.got.Load() < slow.got.Load() || slow.got.Load() == 0 {
		t.Errorf("songs given: quick %d, middle %d, slow %d", quick.got.Load(), middle.got.Load(), slow.got.Load())
	}
	g.clean()
	// The Stems Manager knows what made them, and lists none of the songs as one without Stems.
	files := g.files(t, "?drive=USB_DJ")
	if f := files["USB_DJ/"+g.stems(100)]; f.Engine != "htdemucs" || f.TrackID != 100 {
		t.Errorf("listed as %+v", f)
	}
	same(t, "without Stems", g.none("").String(), "")
	g.wait("the work ends", func(farmState) bool {
		g.s.stemsMgr.mu.Lock()
		defer g.s.stemsMgr.mu.Unlock()
		return !g.s.stemsMgr.computers.runs
	})
}

// The choice of today: Engine makes one song after the other, and no computer is asked.
func TestOneSongAtATimeStaysAsItWas_548(t *testing.T) {
	g := newFarmRig(t, songList(2, "seconds=10")...)
	c := g.computer("Mac", 1)
	g.set("stemsComputers=one")
	g.ask()
	if q := g.next("?left=0"); q == nil || q.TrackID != 100 && q.TrackID != 101 {
		t.Fatalf("Engine gets %+v", q)
	}
	time.Sleep(100 * time.Millisecond)
	if v := g.state(); c.got.Load() != 0 || v.Computers != nil {
		t.Errorf("a computer was asked: %+v", v.Computers)
	}
	// "On Deck" says that the unit makes its Stems itself, whatever stands beside it.
	g2 := newFarmRig(t, "seconds=10")
	c2 := g2.computer("Mac", 1)
	g2.set("stemsTarget=local")
	g2.ask()
	if q := g2.next("?left=0"); q == nil || c2.got.Load() != 0 {
		t.Errorf("On Deck: Engine gets %+v, a computer got %d", q, c2.got.Load())
	}
}

func TestAComputerThatDropsOutGivesItsSongsBack_548(t *testing.T) {
	g := newFarmRig(t, songList(6, "seconds=60 pace=60ms")...)
	dies, stays := g.computer("dies", 1), g.computer("stays", 1)
	g.ask()
	g.wait("both work", func(v farmState) bool { return dies.got.Load() == 2 && stays.got.Load() == 2 })
	dies.dies()
	v := g.wait("it is said", func(v farmState) bool {
		return slices.ContainsFunc(v.Computers, func(c stemsComputerRow) bool { return c.Name == "dies" && c.State == "away" })
	})
	if v.WaitsFor != nil {
		t.Errorf("the list waits although a computer is there: %+v", v.WaitsFor)
	}
	v = g.over()
	for i := range 6 {
		if v.of(int64(100+i)) != "done made" || !g.good(100+i, 60) {
			t.Errorf("song %d: %s", 100+i, v.of(int64(100+i)))
		}
	}
	g.clean()
}

// Without such a computer the list goes the way of today; one that comes later joins in.
// Its cable is pulled: one song breaks off, the other one would still wait for a long time. It comes back as soon as nobody answers there.
func TestAComputerWithoutItsCableKeepsNoSong_548(t *testing.T) {
	g := newFarmRig(t, "seconds=600 pace=60ms", "seconds=600 pace=60ms")
	c := g.computer("Mac", 1)
	g.ask()
	g.wait("it has both", func(v farmState) bool { return c.got.Load() == 2 })
	c.up.Store(false)
	st := &g.s.stemsMgr
	st.mu.Lock()
	st.computers.list[0].here = false
	st.mu.Unlock()
	g.wait("both come back", func(v farmState) bool { return v.of(100) == "pending" && v.of(101) == "pending" })
	g.computer("PC", 1)
	g.wait("another one has them", func(v farmState) bool { return v.of(100) == "running" && v.of(101) == "running" })
}

func TestAComputerThatComesLaterJoinsIn_548(t *testing.T) {
	g := newFarmRig(t, songList(4, "seconds=20 pace=10ms")...)
	g.ask()
	var q *smQueued
	for range 100 {
		if q = g.next("?left=0"); q != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if q == nil {
		t.Fatal("Engine gets nothing, and there is no computer")
	}
	g.computer("late", 1)
	g.wait("the others are made", func(v farmState) bool {
		n := 0
		for _, r := range v.Requests {
			if r.Status == "done" && r.Computer == "late" {
				n++
			}
		}
		return n == 3
	})
	if g.state().of(q.TrackID) != "running" {
		t.Error("the song Engine has was given to a computer, too:", g.state().of(q.TrackID))
	}
	g.report(q, "done", "render_queued")
	g.clean()
}

// All computers are gone: the list waits, says for whom, and goes on.
func TestTheListWaitsForItsComputer_548(t *testing.T) {
	g := newFarmRig(t, songList(3, "seconds=60 pace=60ms")...)
	c := g.computer("Mac", 1)
	g.ask()
	g.wait("it works", func(v farmState) bool { return c.got.Load() == 2 })
	c.dies()
	v := g.wait("the list waits", func(v farmState) bool { return v.WaitsFor != nil })
	if v.WaitsFor.Who != "Mac" || time.Now().Unix()-v.WaitsFor.Since > 5 {
		t.Errorf("%+v", v.WaitsFor)
	}
	if q := g.next("?left=0"); q != nil {
		t.Errorf("Engine gets %d while the list waits for the computer", q.TrackID)
	}
	g.computer("Mac", 1) // its service has another number now
	v = g.over()
	if len(v.Requests) != 3 || v.of(100) != "done made" || v.of(102) != "done made" {
		t.Errorf("%+v", v.Requests)
	}
	// After a night without it Engine gets the list.
	farmTime(t, &stemsComputersAway, 0)
	c2 := stemsComputers{runs: true, asked: true, alone: time.Now().Add(-time.Second), last: "Mac"}
	if c2.keeps(stemsRequest{Status: "pending", Action: stemsActionRender}, time.Now()) {
		t.Error("the list waits for ever")
	}
}

func TestAComputerThatAnswersRubbishIsLeftOut_548(t *testing.T) {
	g := newFarmRig(t, songList(8, "seconds=30 pace=5ms")...)
	good := g.computer("good", 1)
	rubbish := &testComputer{name: "rubbish"}
	ability := stems.SongAbility{Protocol: 1, ID: "rubbish", AtOnce: 1, Ahead: 1, Qualities: []string{"standard"}}
	rubbish.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != stems.SongPath {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "backend": "htdemucs", "songs": ability})
			return
		}
		rubbish.got.Add(1)
		sum := sha256.New()
		io.Copy(sum, r.Body)
		w.Header().Set(stems.SongHeader, "1")
		b := testsongs.StemsWith(30*44100, 44100, "somebody's file ", 160)
		w.Write([]byte{'D', byte(len(b) >> 24), byte(len(b) >> 16), byte(len(b) >> 8), byte(len(b))})
		w.Write(b)
		end := fmt.Sprintf(`{"size":%d,"frames":%d,"rate":44100,"model":"htdemucs","sha256":"%x"}`, len(b), 30*44100, sum.Sum(nil))
		w.Write([]byte{'E', 0, 0, 0, byte(len(end))})
		io.WriteString(w, end)
	}))
	rubbish.up.Store(true)
	t.Cleanup(rubbish.srv.Close)
	g.mu.Lock()
	g.computers = append(g.computers, rubbish)
	g.mu.Unlock()
	g.ask()
	said := false
	v := g.wait("the list is through", func(v farmState) bool {
		said = said || slices.ContainsFunc(v.Computers, func(c stemsComputerRow) bool {
			return c.Name == "rubbish" && c.State == "rests" && strings.Contains(c.Why, "without our mark")
		})
		for i := range 8 {
			if s := v.of(int64(100 + i)); s != "done made" && !g.isEngines(int64(100+i)) {
				return false
			}
		}
		return true
	})
	for i := range 8 {
		if v.of(int64(100+i)) == "done made" && !g.good(100+i, 30) {
			t.Errorf("song %d has the rubbish for Stems", 100+i)
		}
	}
	if n := rubbish.got.Load(); n > 6 {
		t.Errorf("it got %d songs", n)
	}
	for i := range 8 { // one that it has spoiled goes to the good one, not to it again, and so not to Engine
		if s := v.of(int64(100 + i)); s != "done made" {
			t.Errorf("song %d: %s", 100+i, s)
		}
	}
	if !said && rubbish.got.Load() >= 3 {
		t.Error("the page does not say so")
	}
	if good.got.Load() < 6 {
		t.Errorf("the good one got %d", good.got.Load())
	}
	g.clean()
}

func (g *farmRig) isEngines(id int64) bool {
	g.s.stemsMgr.mu.Lock()
	defer g.s.stemsMgr.mu.Unlock()
	return slices.ContainsFunc(g.s.stemsMgr.reqs, func(q stemsRequest) bool { return q.TrackID == id && q.engine && q.Status == "pending" })
}

// What nobody can make this way goes to Engine, while the computers make the others: a mono file, one that every computer fails with, a kind of file they do
// not know, one that is far too long, and a song of the unit's own memory.
func TestWhatOnlyEngineCanMakeGoesToEngine_548(t *testing.T) {
	g := newFarmRig(t, "seconds=20 no=mono", "seconds=20 fail=broken", "seconds=20 pace=20ms", "seconds=9000", "seconds=20 pace=20ms")
	if os.Rename(filepath.Join(g.music, "S104.mp3"), filepath.Join(g.music, "S104.wma")) != nil {
		t.Fatal("setup")
	}
	g.exec(`UPDATE Track SET path = '../Music/S104.wma', filename = 'S104.wma' WHERE id = 104`)
	const ownUUID = "0e7b9267-0000-4910-b9dd-7657c74d3ef3" // and one of the unit's own memory
	own := t.TempDir()
	smDrive(t, own, "data", ownUUID, `INSERT INTO Track(id, path, filename, title, artist, album) VALUES (500, '../Music/Own.mp3', 'Own.mp3', 'Own', 'X', '')`)
	g.s.cfg.DataRoot = filepath.Join(own, "data")
	c := g.computer("Mac", 1)
	l := g.none("")
	if why := g.firsts(l, 100, 101, 102, 103, 104); len(why) != 0 {
		t.Fatal("refused:", why)
	}
	for _, f := range l.Files {
		if f.TrackID == 500 {
			g.post(t, fmt.Sprintf(`{"action":"render","items":[{"libraryUuid":%q,"trackId":500,"token":%q}]}`, ownUUID, f.Token))
		}
	}
	g.wait("the good one is made", func(v farmState) bool { return v.of(102) == "done made" })
	g.wait("the others are Engine's", func(farmState) bool {
		return g.isEngines(100) && g.isEngines(101) && g.isEngines(103) && g.isEngines(104) && g.isEngines(500)
	})
	var got []int64
	for range 5 {
		q := g.next("?left=0")
		if q == nil {
			break
		}
		got = append(got, q.TrackID)
		g.report(q, "failed", "not_taken")
	}
	slices.Sort(got)
	if !slices.Equal(got, []int64{100, 101, 103, 104, 500}) {
		t.Errorf("Engine gets %v", got)
	}
	if n := c.got.Load(); n != 4 { // 100, 102, and 101 twice
		t.Errorf("the computer got %d songs", n)
	}
	g.clean()
}

func TestRecalculateKeepsTheOldStemsUntilTheNewOnesAreThere_548(t *testing.T) {
	g := newFarmRig(t)
	for id, name := range map[int]string{1: "One.flac", 2: "Two.mp3"} {
		words := map[int]string{1: "seconds=60 pace=40ms", 2: "seconds=60 fail=broken"}[id]
		if err := os.WriteFile(filepath.Join(g.music, name), testsongs.Song(words, 5000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := g.computer("Mac", 1)
	g.recalc("recalculate", 1, 2)
	g.wait("it is being made", func(v farmState) bool { return c.got.Load() > 0 })
	g.stands("library", smDeckStem, "stem-"+smDeckStem)
	g.wait("the first is made", func(v farmState) bool { return v.of(1) == "done made" && g.isEngines(2) })
	v := g.state() // taken anew: the one the wait gives back is a moment older than what isEngines saw
	g.stands("library", smDeckStem, "")
	if !g.good(1, 60) {
		t.Error("the new ones are not there")
	}
	if v.of(2) != "pending" {
		t.Error("the one that failed:", v.of(2))
	}
	g.stands("library", smOwnStem, "stem-"+smOwnStem)
	g.clean()
	// Made again: ours replaces ours.
	if err := os.WriteFile(filepath.Join(g.music, "One.flac"), testsongs.Song("seconds=20", 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	g.recalc("recalculate", 1)
	g.wait("made again", func(v farmState) bool { return v.of(1) == "done made" && g.good(1, 20) })
	g.clean()
}

func TestTroubleWithTheDrive_548(t *testing.T) {
	start := func(t *testing.T, pace string) (*farmRig, *testComputer) { // eight times pace is what a busy host has for the trouble to come in time
		g := newFarmRig(t, songList(3, "seconds=60 pace="+pace)...)
		c := g.computer("Mac", 1)
		g.ask()
		g.wait("one is being made", func(v farmState) bool {
			return slices.ContainsFunc(v.Computers, func(c stemsComputerRow) bool { // whichever of the two came first
				return len(c.Songs) == 2 && slices.ContainsFunc(c.Songs, func(r stemsSongRow) bool { return r.Percent > 0 && r.Percent < 100 })
			})
		})
		return g, c
	}
	t.Run("pulled", func(t *testing.T) {
		g, _ := start(t, "400ms")
		if err := os.Rename(filepath.Join(g.media, "USB_DJ"), filepath.Join(t.TempDir(), "gone")); err != nil {
			t.Fatal(err)
		}
		v := g.over()
		for i := range 3 {
			same(t, "song", v.of(int64(100+i)), "failed drive_gone")
		}
		g.clean()
	})
	t.Run("full", func(t *testing.T) {
		g, _ := start(t, "400ms")
		farmTime(t, &stemsFreeSpaceOf, func(string) (int64, int64, bool, error) { return stemsKeepFree + 1000, 1 << 40, false, nil })
		v := g.over()
		n := 0
		for i := range 3 {
			switch v.of(int64(100 + i)) {
			case "failed drive_full":
				n++
			case "done made":
			default:
				t.Error(v.of(int64(100 + i)))
			}
		}
		if n == 0 {
			t.Error("nobody noticed")
		}
		g.clean()
	})
	t.Run("full in the middle of a file", func(t *testing.T) {
		g, _ := start(t, "400ms")
		farmTime(t, &stemsSyncRange, func(*os.File, int64, int64) error { return syscall.ENOSPC })
		v := g.over()
		for i := range 3 {
			same(t, "song", v.of(int64(100+i)), "failed drive_full")
		}
		g.clean()
	})
	t.Run("another drive in its place", func(t *testing.T) {
		g, _ := start(t, "400ms")
		g.moved.Store(true)
		v := g.over()
		for i := range 3 {
			same(t, "song", v.of(int64(100+i)), "failed changed")
		}
		if entries, _ := os.ReadDir(g.ours); len(entries) > 0 {
			t.Errorf("written to the other drive: %v", entries)
		}
	})
	t.Run("ejected", func(t *testing.T) {
		farmTime(t, &prolink.EjectingDir, t.TempDir())
		g, _ := start(t, "100ms")
		mark := prolink.EjectingMark(filepath.Join(g.media, "USB_DJ"))
		if err := os.WriteFile(mark, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
		g.clean() // an open file would keep the drive from going
		// The Eject failed (another program had a file open): the list goes on.
		if v := g.over(); v.of(100) != "done made" || v.of(102) != "done made" {
			t.Errorf("%+v", v.Requests)
		}
	})
}

// Another part of us writes on the drive (rb-bridge that converts a stick, or writes cues back): the finished file waits, and the page says that it is made.
func TestAFinishedFileWaitsForWhoeverWritesOnTheDrive_548(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the lock is the unit's")
	}
	g := newFarmRig(t, "seconds=30 pace=20ms")
	var synced atomic.Int32
	farmTime(t, &stemsSyncFile, func(f *os.File) error {
		synced.Add(1)
		return f.Sync()
	})
	g.computer("Mac", 1)
	unlock, err := rbstate.LockVolume(filepath.Join(g.media, "USB_DJ"), 0)
	if err != nil {
		t.Fatal(err)
	}
	g.ask()
	saves := func(v farmState) bool {
		return len(v.Computers) == 1 && len(v.Computers[0].Songs) == 1 && v.Computers[0].Songs[0].State == "saves"
	}
	g.wait("it is made", saves)
	time.Sleep(200 * time.Millisecond)
	if files, _ := os.ReadDir(g.ours); len(files) > 0 || !saves(g.state()) {
		t.Errorf("written meanwhile: %v, %+v", files, g.state().Computers)
	}
	unlock()
	if v := g.over(); v.of(100) != "done made" || !g.good(100, 30) || synced.Load() != 1 {
		t.Errorf("%+v, on the drive before it got its name: %d", v.Requests, synced.Load())
	}
}

func TestWhatChangedMeanwhileIsNotOverwritten_548(t *testing.T) {
	g := newFarmRig(t, "seconds=60 pace=60ms", "seconds=60 pace=60ms")
	c := g.computer("Mac", 1)
	g.ask()
	g.wait("both are there", func(v farmState) bool {
		return c.got.Load() == 2 && !slices.ContainsFunc(v.Computers, func(c stemsComputerRow) bool {
			return slices.ContainsFunc(c.Songs, func(r stemsSongRow) bool { return r.State == "sends" })
		})
	})
	// Engine makes one of them meanwhile (the DJ asked for it on the screen), and the other song is replaced.
	if os.WriteFile(filepath.Join(g.usb, g.stems(100)), []byte("Engine's"), 0o644) != nil || os.WriteFile(filepath.Join(g.music, "S101.mp3"), []byte("another song"), 0o644) != nil {
		t.Fatal("setup")
	}
	v := g.over()
	same(t, "made by Engine", v.of(100), "done has_stems")
	same(t, "another file", v.of(101), "failed changed")
	g.stands("library", g.stems(100), "Engine's")
	if entries, _ := os.ReadDir(g.ours); len(entries) > 0 {
		t.Errorf("written: %v", entries)
	}
}

// Nothing but songs of the drive leaves the unit, whatever the library on a stick says.
func TestNothingButTheDrivesSongsLeavesTheUnit_548(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.mp3")
	if err := os.WriteFile(secret, []byte("a password"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := newFarmRig(t, "seconds=10")
	c := g.computer("Mac", 1)
	if os.Symlink(secret, filepath.Join(g.music, "link.mp3")) != nil {
		t.Fatal("setup")
	}
	rel, _ := filepath.Rel(g.lib, secret)
	g.exec(fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, length) VALUES (200, '../Music/link.mp3', 'link.mp3', 'Link', 'X', '', 10), (201, '%s', 'secret.mp3', 'Outside', 'X', '', 10)`, rel))
	g.ask()
	v := g.wait("the good one", func(v farmState) bool {
		return v.of(100) == "done made" && v.of(200) != "pending" && v.of(200) != "running" && v.of(201) != "pending" && v.of(201) != "running"
	})
	if !strings.HasPrefix(v.of(200), "failed") || !strings.HasPrefix(v.of(201), "failed") && v.of(201) != "not there" {
		t.Errorf("link: %s, outside: %s", v.of(200), v.of(201))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := c.got.Load(); n > 3 || bytes.Contains(c.last, []byte("password")) {
		t.Errorf("the computer got %d songs, the last one %q", n, c.last[:min(len(c.last), 40)])
	}
}

func TestHighStemsOnlyFromComputersThatHaveHigh_548(t *testing.T) {
	g := newFarmRig(t, songList(6, "seconds=30 pace=10ms")...)
	low, high := g.computer("low", 1), g.computer("high", 1, stems.QualityStandard, stems.QualityHigh)
	g.set("stemsQuality=high")
	g.ask()
	v := g.wait("it is said", func(v farmState) bool { return len(v.Computers) == 2 && high.got.Load() > 0 })
	for _, c := range v.Computers {
		if c.Name == "low" && c.State != "other" {
			t.Errorf("%+v", c)
		}
	}
	g.over()
	if low.got.Load() != 0 || high.got.Load() != 6 {
		t.Errorf("low got %d, high %d", low.got.Load(), high.got.Load())
	}
	b, _ := os.ReadFile(filepath.Join(g.ours, "made.tsv"))
	if strings.Count(string(b), "\thtdemucs_ft\t") != 6 {
		t.Errorf("made.tsv: %s", b)
	}
	// None has it: Standard ones are better than none, as with one computer.
	high.dies()
	g.addSong(300, "seconds=10", 100)
	g.ask()
	g.over()
	if low.got.Load() != 1 {
		t.Error("nobody makes the song in Standard")
	}
}

// At the end of a list the quick computer does not wait for the slowest one.
func TestTheQuickOneTakesTheLastSongs_548(t *testing.T) {
	g := newFarmRig(t, songList(6, "seconds=70 pace=30ms")...)
	quick, slow := g.computer("quick", 1), g.computer("slow", 60) // 18 s for a song
	start := time.Now()
	g.ask()
	v := g.over()
	for i := range 6 {
		same(t, "song", v.of(int64(100+i)), "done made")
	}
	if d := time.Since(start); d > 15*time.Second || slow.got.Load() == 0 || quick.got.Load() < 6 {
		t.Errorf("%v; quick got %d, slow %d", d, quick.got.Load(), slow.got.Load())
	}
	g.clean()
}

func TestTheDJChangesHisMindInTheMiddle_548(t *testing.T) {
	g := newFarmRig(t, songList(4, "seconds=70 pace=50ms")...)
	c := g.computer("Mac", 1)
	g.ask()
	g.wait("it works", func(v farmState) bool { return c.got.Load() == 2 })
	g.set("stemsComputers=one")
	g.wait("the songs are back", func(v farmState) bool { return !strings.HasPrefix(v.of(100), "running") && v.Computers == nil })
	if q := g.next("?left=0"); q == nil {
		t.Error("Engine gets nothing")
	} else {
		g.report(q, "failed", "deck_unknown")
	}
	g.clean()
	g.set("stemsComputers=all")
	time.Sleep(20 * time.Millisecond)
	g.s.stemsMgr.mu.Lock()
	for i := range g.s.stemsMgr.reqs {
		g.s.stemsMgr.reqs[i].notBefore = time.Time{}
	}
	g.s.stemsMgr.mu.Unlock()
	g.over()
	for i := range 4 {
		if !g.good(100+i, 70) {
			t.Error("not made:", 100+i)
		}
	}
}

func TestTheUnitGoesOffInTheMiddle_548(t *testing.T) {
	g := newFarmRig(t, songList(4, "seconds=300 pace=50ms")...)
	c := g.computer("Mac", 1)
	g.ask()
	g.wait("it works", func(v farmState) bool { return c.got.Load() == 2 })
	start := time.Now()
	g.s.Close()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("it took %v to end", d)
	}
	g.clean()
}

// What a unit leaves that lost its power in the middle of a file goes the next time.
func TestUnfinishedFilesAreSweptAway_548(t *testing.T) {
	g := newFarmRig(t, "seconds=20")
	old := filepath.Join(g.ours, strings.TrimSuffix(g.stems(5), ".stems")+".3.stems.part")
	write := func() {
		if os.MkdirAll(g.ours, 0o755) != nil || os.WriteFile(old, []byte("half"), 0o644) != nil {
			t.Fatal("setup")
		}
	}
	write()
	if q := g.next("?left=0"); q != nil {
		t.Fatal(q)
	}
	if _, err := os.Lstat(old); err == nil {
		t.Error("still there after a look at the drives")
	}
	write()
	g.computer("Mac", 1)
	g.ask()
	g.over()
	g.clean()
}

// A deck that plays or loads: the drive is Engine's first.
func TestTheDriveIsReadWithCareWhileADeckPlays_548(t *testing.T) {
	g := newFarmRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, over := g.s.newStemsDisk(ctx)
	defer func() { cancel(); <-over }()
	decks := func(s deckState) {
		a := &g.s.libraryAnalysis.activity
		a.Lock()
		a.at, a.decks = time.Now(), []deckState{s}
		a.Unlock()
	}
	name := filepath.Join(g.music, "big.mp3")
	if err := os.WriteFile(name, make([]byte, 700<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	pin := &stemsPin{TrackPath: name, Drive: filepath.Join(g.media, "USB_DJ")}
	pin.AudioSize, pin.AudioMTime, pin.AudioCTime = stemsAudioStamp(name)
	for what, change := range map[string]func(*stemsPin){"size": func(p *stemsPin) { p.AudioSize++ }, "time": func(p *stemsPin) { p.AudioMTime-- }} {
		other := *pin
		change(&other)
		if src, err := d.openStemsSource(ctx, &other); err != stemsWhyError(stemsWhyChanged) { // it was replaced since it was looked at
			t.Errorf("a song of another %s is read: %v %v", what, src, err)
		}
	}
	read := func() (pieces int, took time.Duration) {
		src, err := d.openStemsSource(ctx, pin)
		if err != nil {
			t.Fatal(err)
		}
		src.moved = func() { pieces++ }
		start := time.Now()
		if n, err := io.Copy(io.Discard, src); err != nil || n != 700<<10 {
			t.Fatal(n, err)
		}
		return pieces, time.Since(start)
	}
	os.Remove(filepath.Join(os.TempDir(), fmt.Sprintf("enginex-rb-priority-test-%d", os.Getpid()), "rb-deck-activity.json")) // of the test before
	if n, _ := read(); n != 11 {
		t.Errorf("nobody knows what the decks do: %d pieces", n)
	}
	decks(deckState{})
	if n, took := read(); n != 2 || took > time.Second {
		t.Errorf("nothing plays: %d pieces, %v", n, took)
	}
	decks(deckState{Playing: true})
	if n, took := read(); n != 11 || took < 150*time.Millisecond {
		t.Errorf("a deck plays: %d pieces, %v", n, took)
	}
	decks(deckState{SongLoading: true})
	time.AfterFunc(700*time.Millisecond, func() { decks(deckState{}) })
	if _, took := read(); took < 600*time.Millisecond {
		t.Errorf("a deck loads: read after %v", took)
	}
	// A slow piece is followed by a long rest: the drive belongs to Engine two thirds of the time.
	decks(deckState{Playing: true})
	start := time.Now()
	for range 3 {
		d.do(ctx, 100, func() error { time.Sleep(50 * time.Millisecond); return nil })
	}
	if took := time.Since(start); took < 350*time.Millisecond { // 50 and 100, twice, and 50
		t.Errorf("three slow pieces in %v", took)
	}
}

// The time for the list: what the computers could do, or what the last songs show when the drive is slower than they are.
func TestTheTimeForTheList_548(t *testing.T) {
	now := time.Now()
	st := stemsManagerState{}
	x := &stemsComputer{SongComputer: stems.SongComputer{SongAbility: stems.SongAbility{AtOnce: 1}}, here: true, pace: 0.1}
	st.computers.runs, st.computers.list = true, []*stemsComputer{x}
	for i := range 10 {
		st.reqs = append(st.reqs, stemsRequest{ID: strconv.Itoa(i), Action: stemsActionRender, Status: "pending", seconds: 60})
	}
	if n := st.secondsLeft(now); n != 60 {
		t.Errorf("ten songs of 6 s: %d s", n)
	}
	for i := range 5 {
		if n := st.secondsLeft(now); n != 60 {
			t.Errorf("after %d songs that took their time: %d s", i, n)
		}
		st.computers.ended = append(st.computers.ended, now.Add(time.Duration(i-4)*20*time.Second))
	}
	if n := st.secondsLeft(now); n != 200 {
		t.Errorf("one song every 20 s, ten left: %d s", n)
	}
}

// A drive that does not answer any more: the service ends all the same.
func TestTheServiceEndsWithADriveThatHangs_548(t *testing.T) {
	farmTime(t, &stemsCloseWait, 300*time.Millisecond)
	s := &Server{closed: make(chan struct{})}
	s.stemsMgr.computers.wg.Add(1)
	start := time.Now()
	s.closeStemsComputers()
	if took := time.Since(start); took < 200*time.Millisecond || took > 5*time.Second {
		t.Errorf("it ended after %v", took)
	}
}

// An Eject ends reading and writing at the next piece: an open file would keep the drive from going. And only songs are read, whatever a row names.
func TestAnEjectEndsReadingAndWriting_548(t *testing.T) {
	farmTime(t, &prolink.EjectingDir, t.TempDir())
	g := newFarmRig(t, "seconds=30")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, over := g.s.newStemsDisk(ctx)
	defer func() { cancel(); <-over }()
	drive := filepath.Join(g.media, "USB_DJ")
	pin := func(name string) *stemsPin {
		p := &stemsPin{TrackPath: filepath.Join(g.music, name), Drive: drive}
		p.AudioSize, p.AudioMTime, p.AudioCTime = stemsAudioStamp(p.TrackPath)
		return p
	}
	if err := os.WriteFile(filepath.Join(g.music, "big.mp3"), make([]byte, 700<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := d.openStemsSource(ctx, pin("big.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := src.Read(make([]byte, stemsPieceFree)); n == 0 || err != nil {
		t.Fatal(n, err)
	}
	part := &stemsPart{d: d, ctx: ctx, lib: g.lib, mount: drive, path: filepath.Join(g.ours, "x.1"+stemsPartSuffix)}
	if err := os.WriteFile(prolink.EjectingMark(drive), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := io.Copy(io.Discard, src); !errors.Is(err, errStemsEject) {
		t.Errorf("read on: %d bytes, %v", n, err)
	}
	src.close()
	if _, err := part.Write(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if err := part.finish(); !errors.Is(err, errStemsEject) {
		t.Errorf("written: %v", err)
	}
	part.end()
	g.clean()
	if err := errors.Join(os.WriteFile(filepath.Join(g.music, "secret.txt"), []byte("no song"), 0o644), os.Symlink("secret.txt", filepath.Join(g.music, "link.mp3"))); err != nil {
		t.Fatal(err)
	}
	if _, err := d.openStemsSource(ctx, pin("link.mp3")); err != stemsWhyError(stemsWhyAudioUnreadable) {
		t.Errorf("no song, and it is read: %v", err)
	}
}

// The unit's screen tells what the decks do only while it is asked to, and a list asks. (The first version did not: with two decks playing, it read and
// wrote as if the unit had nothing to do.)
func TestAListAsksWhatTheDecksDo_548(t *testing.T) {
	g := newFarmRig(t, songList(4, "seconds=60 pace=60ms")...)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, over := g.s.newStemsDisk(ctx)
	defer func() { cancel(); <-over }()
	asked := func() bool {
		var v struct{ DeckClock bool }
		w := g.do(smReq("GET", "/api/ui", "", ""))
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v.DeckClock
	}
	piece := func(want int, what string) {
		t.Helper()
		for end := time.Now().Add(4 * time.Second); d.piece() != want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Errorf("%s: pieces of %d", what, d.piece())
				return
			}
		}
	}
	if asked() {
		t.Error("the screen is asked without a list")
	}
	g.playing.Store(true)
	studio := g.computer("studio", 1)
	g.ask()
	g.wait("a song is made", func(v farmState) bool { return v.of(100) == "running" })
	if !asked() {
		t.Error("the screen is not asked while a list runs")
	}
	piece(stemsPiecePlay, "a deck plays")
	g.playing.Store(false)
	piece(stemsPieceFree, "nothing plays")
	g.over()
	g.wait("the screen is left alone again", func(farmState) bool { return !asked() })
	g.addSong(110, "seconds=60 pace=60ms", 200<<10)
	g.ask()
	g.wait("another song is made", func(v farmState) bool { return v.of(110) == "running" })
	studio.dies()
	g.wait("the list only waits for its computer", func(v farmState) bool { return v.WaitsFor != nil && !asked() })
}

// The service is started again in the middle of the list: the songs, what was made and the page's list are the same.
func TestTheListOutlivesTheService_548(t *testing.T) {
	g := newFarmRig(t, append(songList(5, "seconds=60 pace=60ms"), "seconds=20 no=mono")...)
	c := g.computer("Mac", 1)
	g.ask()
	before := g.wait("one is made", func(v farmState) bool { return v.of(100) == "done made" && c.got.Load() >= 3 })
	epoch := g.listMeta(t).Epoch
	ui := g.s.cfg.UIDir
	g.s.Close()
	g.clean()
	made := g.good(100, 60)
	again := func(change func()) {
		if change != nil {
			change()
		}
		g.s = New(Config{AccessToken: smToken, MediaRoot: g.media, StateDir: g.smRig.state, UIDir: ui}, nil)
		g.unit.Store(g.s)
		g.t.Cleanup(g.s.Close)
	}
	again(nil)
	v := g.state()
	if !made || len(v.Requests) != len(before.Requests) || v.of(100) != "done made" || g.listMeta(t).Epoch != epoch || epoch == "" {
		t.Fatalf("after the start: %+v", v)
	}
	g.wait("all are made", func(v farmState) bool {
		for i := range 5 {
			if v.of(int64(100+i)) != "done made" {
				return false
			}
		}
		return g.isEngines(105)
	})
	if q := g.next("?left=0"); q == nil || q.TrackID != 105 {
		t.Errorf("Engine gets %+v", q)
	} else {
		g.report(q, "failed", "not_taken")
	}
	g.clean()
	g.wait("nothing is kept any more", func(farmState) bool { _, err := os.Lstat(stemsListKept()); return err != nil })
	// With Engine alone a list ends with the service, as ever.
	g.addSong(300, "seconds=600 pace=60ms", 100)
	g.ask()
	g.wait("it is kept", func(farmState) bool { _, err := os.Lstat(stemsListKept()); return err == nil })
	g.s.Close()
	again(func() {
		b, _ := os.ReadFile(filepath.Join(ui, "settings.conf"))
		os.WriteFile(filepath.Join(ui, "settings.conf"), bytes.Replace(b, []byte("stems_computers=all\n"), nil, 1), 0o644)
	})
	if v := g.state(); len(v.Requests) != 0 {
		t.Errorf("%+v", v.Requests)
	}
}

// Engine does not look for new Stems on a drive that is in, so the unit's screens are told which songs have some: while the file is there, and no longer.
func TestTheScreenIsToldWhatTheComputersMade_548(t *testing.T) {
	g := newFarmRig(t, "seconds=10", "seconds=10")
	g.computer("Mac", 1)
	now := time.Now()
	g.s.stemsSrc.now = func() time.Time { now = now.Add(time.Minute); return now }
	type answer struct {
		Version  int
		Ready    bool
		Computer map[string]map[string]bool
	}
	get := func() (v answer) {
		if w := g.do(smReq("GET", "/v1/enginex/stems/sources?since=0", "", "")); json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Body.String())
		}
		return v
	}
	told := func() answer {
		t.Helper()
		for range 200 {
			v := get()
			g.s.stemsSrc.mu.Lock()
			idle := !g.s.stemsSrc.scanning && g.s.stemsSrc.hasSig && g.s.stemsSrc.builtSig == g.s.stemsSourcesSignature()
			g.s.stemsSrc.mu.Unlock()
			if v.Ready && idle {
				return get()
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("no scan ends")
		return answer{}
	}
	if v := told(); len(v.Computer) != 0 {
		t.Errorf("before: %+v", v.Computer)
	}
	first := told().Version
	g.ask()
	g.over()
	v := told()
	if m := v.Computer[smUSBUUID]; len(v.Computer) != 1 || len(m) != 2 || !m["100"] || !m["101"] || v.Version == first {
		t.Errorf("made: version %d after %d, %+v", v.Version, first, v.Computer)
	}
	if err := os.Remove(filepath.Join(g.ours, g.stems(100))); err != nil {
		t.Fatal(err)
	}
	if v = told(); len(v.Computer[smUSBUUID]) != 1 || v.Computer[smUSBUUID]["100"] {
		t.Errorf("one deleted: %+v", v.Computer)
	}
	// All Stems of all drives are gone. The labels stay as they were (no row shows one without Stems), an icon must not.
	for _, dir := range []string{g.ours, g.usb, filepath.Join(g.media, "SD_DJ", "Engine Library", "Stems")} {
		os.RemoveAll(dir)
	}
	if v = told(); len(v.Computer) != 0 {
		t.Errorf("none left: %+v", v.Computer)
	}
}
