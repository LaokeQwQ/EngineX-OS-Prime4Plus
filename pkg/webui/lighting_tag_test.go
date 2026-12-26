package webui

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/lighting"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestLightingTagOnSourceAndPeerClock(t *testing.T) {
	root := t.TempDir()
	audio := filepath.Join(root, "USB", "Music", "track.wav")
	dir := filepath.Join(root, "USB", "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE Track (id INTEGER, path TEXT, comment TEXT); INSERT INTO Track VALUES (1,'../Music/track.wav','notes [licht:peak]')"); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(audio), 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(audio, nil, 0600); err != nil {
		t.Fatal(err)
	}
	sh := shadowState{mediaRoot: root, dataRoot: t.TempDir()}
	tag, _, _ := sh.readLightTag(audio)
	if tag != "peak" {
		t.Fatalf("library tag %q", tag)
	}
	decorated := filepath.Join(root, "USB (USB 1)", "Music", "track.wav")
	if got, _, _ := sh.readLightTag(decorated); got != tag {
		t.Fatalf("USB slot label: tag was %q, want %q", got, tag)
	}
	if err = os.Mkdir(filepath.Join(root, "USB (USB 1)"), 0755); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := sh.readLightTag(decorated); got != "" {
		t.Fatalf("different mounted volume picked up tag %q", got)
	}
	d := deckState{Deck: 1, Key: "track", LightTag: tag}
	now := time.Now()
	clock := carriedClockDeck(d, "peer", "peer:B:1", now, now)
	if clock.TrackKey != "track" || clock.LightTag != "peak" {
		t.Fatalf("peer: %+v", clock)
	}
	if oneLightTag("[licht:one] [licht:two]") != "" || oneLightTag("[licht:one] [licht:one]") != "one" {
		t.Fatal("ambiguous or repeated tags")
	}
}

// Both decks use the USB on the sender. For a track loaded over Engine Link
// the other player can send title, net and position but no file key or tag.
func TestPeerClockResolvesTrackFromSendersUSB(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	sh := s.shadow
	sh.mediaRoot = t.TempDir()
	root := filepath.Join(sh.mediaRoot, "DJ")
	for _, dir := range []string{"Music", "Engine Library/Database2"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	const name = " Selected Mix.mp3"
	file := filepath.Join(root, "Music", name)
	if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE Track(id INTEGER, path TEXT, comment TEXT); INSERT INTO Track VALUES(1, ?, '[licht:abc123]');", "../Music/"+name); err != nil {
		t.Fatal(err)
	}
	const track = "net://media-owner/DJ (USB 1)/Music/" + name
	pollClock := func(d deckState, age time.Duration) []clockDeck {
		t.Helper()
		now := time.Now()
		sh.mu.Lock()
		sh.own = []deckState{{Deck: 1, Link: "{Media-Owner}", Key: "left", LightTag: "left-tag"}}
		sh.ownAt = now
		d.Link = "{other-player}"
		sh.peerDecks = map[int]peerDeck{d.Deck: {deckState: d, at: now.Add(-age)}}
		sh.mu.Unlock()
		w := httptest.NewRecorder()
		s.deckClockGet(w, httptest.NewRequest("GET", "/v1/enginex/clock?lights=1", nil))
		var reply struct{ Decks []clockDeck }
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Decks[0].TrackKey != "left" || reply.Decks[0].LightTag != "left-tag" {
			t.Fatal(reply.Decks[0])
		}
		return reply.Decks[1:]
	}
	// The first poll of a track starts the lookup, the next one after it has the answer.
	readClock := func(d deckState, age time.Duration) []clockDeck {
		t.Helper()
		pollClock(d, age)
		sh.lightPending.Wait()
		return pollClock(d, age)
	}
	right := deckState{Deck: 2, Title: "Selected Mix", Net: track, PositionMS: 103839}
	c := readClock(right, 0)[0]
	if c.Source != "peer" || c.TrackKey == "" || c.LightTag != "abc123" || c.PositionMS != right.PositionMS || c.Deck != 2 {
		t.Fatalf("network-loaded track: %+v", c)
	}
	if next := readClock(right, 0)[0]; next.TrackKey != c.TrackKey {
		t.Fatal("unstable key")
	}
	right.Deck = 4
	if c := readClock(right, 0)[0]; c.Deck != 4 || c.LightTag != "abc123" {
		t.Fatalf("layer B: %+v", c)
	}
	if old := readClock(right, 3*time.Second); len(old) != 0 {
		t.Fatalf("stale: %+v", old)
	}
	right.Net = "net://unrelated/DJ (USB 1)/Music/" + name
	if c := readClock(right, 0)[0]; c.LightTag != "" || c.TrackKey != "" {
		t.Fatalf("foreign volume: %+v", c)
	}
	right.Net = track
	right.Key = "from-source"
	right.LightTag = "other-tag"
	if c := readClock(right, 0)[0]; c.LightTag != "other-tag" || c.TrackKey != "from-source" {
		t.Fatalf("source tag: %+v", c)
	}
	right.LightTag = ""
	if c := readClock(right, 0)[0]; c.LightTag != "abc123" || c.TrackKey != "from-source" {
		t.Fatalf("source key: %+v", c)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	right.Key = ""
	if c := readClock(right, 0)[0]; c.LightTag != "" || c.TrackKey != "" {
		t.Fatalf("missing recording: %+v", c)
	}
}

func TestLibraryMarkersFrom25000Recordings(t *testing.T) {
	root := t.TempDir()
	lib := filepath.Join(root, "DJ", "Engine Library", "Database2")
	if err := os.MkdirAll(lib, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE Track(id INTEGER PRIMARY KEY,path TEXT UNIQUE,comment TEXT);
		CREATE TABLE PerformanceData(trackId INTEGER PRIMARY KEY, trackData BLOB, quickCues BLOB, loops BLOB);
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<25000)
		INSERT INTO Track SELECT i,printf('../Music/%d.wav',i),'DJ notes [licht:core]' FROM n;`)
	if err != nil {
		t.Fatal(err)
	}
	for i, code := range []string{"F02", "P01"} {
		r, err := enginedb.EncodePerformance(rekordbox.Track{Duration: 120, SampleRate: 48000}, &rekordbox.Analysis{
			Cues: []rekordbox.Cue{
				{HotCue: 1, TimeMS: 12345, Name: "Drop [L:" + code + "]"},
				{HotCue: 2, TimeMS: 15000, Name: "DJ only"},
				{TimeMS: 20000, EndMS: 25000, Loop: true, Name: "Loop [L:S01]"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`INSERT INTO PerformanceData SELECT id,?,?,? FROM Track WHERE id%2=?`, r.TrackData, r.QuickCues, r.Loops, i); err != nil {
			t.Fatal(err)
		}
	}
	sh := shadowState{mediaRoot: root, dataRoot: t.TempDir()}
	for _, n := range []int{1, 128, 129, 24999, 25000} {
		key := strconv.Itoa(n)
		file := filepath.Join(root, "DJ", "Music", key+".wav")
		tag, got, settled := sh.readLightTag(file)
		if !settled {
			t.Fatalf("recording %d: not settled", n)
		}
		want := []lighting.Marker{{AtMS: 12345, Code: []string{"F02", "P01"}[n%2]}, {AtMS: 20000, Code: "S01"}}
		if tag != "core" || !slices.Equal(got, want) {
			t.Fatalf("recording %d: tag %q markers %+v", n, tag, got)
		}
		if n == 25000 {
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte{0}, 0600); err != nil {
				t.Fatal(err)
			}
			c := clockDeck{Deck: 4, TrackKey: "peer-supplied-key", LightTag: "core"}
			sh.peerClockLighting(&c, "net://owner/DJ/Music/"+key+".wav", "owner")
			sh.lightPending.Wait()
			sh.peerClockLighting(&c, "net://owner/DJ/Music/"+key+".wav", "owner")
			if !slices.Equal(c.LightCues, want) || c.TrackKey != "peer-supplied-key" {
				t.Fatal(c)
			}
			d := carriedClockDeck(deckState{Deck: 2, LightTag: tag, LightCues: got}, "peer", "peer:2", time.Now(), time.Now())
			if !slices.Equal(d.LightCues, want) {
				t.Fatal(d)
			}
		}
	}
}

// lightTestPlayer is a player whose USB drive holds one tagged track, and its TrackNetworkPath.
func lightTestPlayer(t *testing.T) (*Server, string) {
	t.Helper()
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	t.Cleanup(s.Close)
	s.shadow.mediaRoot, s.shadow.dataRoot = t.TempDir(), t.TempDir()
	lib := filepath.Join(s.shadow.mediaRoot, "DJ", "Engine Library", "Database2")
	music := filepath.Join(s.shadow.mediaRoot, "DJ", "Music")
	for _, dir := range []string{lib, music} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(music, "a.mp3"), []byte("ID3"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track(id INTEGER, path TEXT, comment TEXT); INSERT INTO Track VALUES(1,'../Music/a.mp3','[licht:peak]')`); err != nil {
		t.Fatal(err)
	}
	return s, "net://self/DJ/Music/a.mp3"
}

func lightPost(t *testing.T, s *Server, path, net string) {
	t.Helper()
	b, _ := json.Marshal([]map[string]any{{"deck": 1, "playing": true, "bpm": 120, "beat": 1, "net": net, "title": "A"}})
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", path, strings.NewReader(string(b)))
	r.RemoteAddr = "127.0.0.1:4001"
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("POST %s: %d %s", path, w.Code, w.Body)
	}
}

func lightLookups(sh *shadowState) (n int) {
	sh.lightPending.Wait()
	sh.lightMu.Lock()
	defer sh.lightMu.Unlock()
	for _, cache := range [][5]*lightLookup{sh.lightCache, sh.peerLightCache} {
		for _, e := range cache {
			if e != nil {
				n++
			}
		}
	}
	return n
}

// #361: a deck without the Maestro Mod does nothing for it. The PR looked every loaded track up in the
// drive's m.db inside the deck post, on every deck of every user.
func TestNoLightLookupUnlessTheMaestroHelperAsks(t *testing.T) {
	s, net := lightTestPlayer(t)
	sh := s.shadow
	get := func(path string) string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "127.0.0.1:4002"
		s.ServeHTTP(w, r)
		return w.Body.String()
	}
	for range 3 {
		lightPost(t, s, "/v1/enginex/clock", net)
		lightPost(t, s, "/v1/enginex/decks", net)
	}
	// DMX Studio reads the same clock and never wants tags.
	if body := get("/v1/enginex/clock"); strings.Contains(body, "lightTag") || strings.Contains(body, "peak") {
		t.Fatalf("tag without the Mod: %s", body)
	}
	if body := get("/peer/decks"); strings.Contains(body, "lightTag") {
		t.Fatalf("tag in the peer decks without the Mod: %s", body)
	}
	if n := lightLookups(sh); n != 0 || sh.lightsWanted() {
		t.Fatalf("%d lookups with nobody asking", n)
	}

	get("/v1/enginex/clock?lights=1")
	lightPost(t, s, "/v1/enginex/decks", net)
	if n := lightLookups(sh); n != 1 {
		t.Fatalf("%d lookups, want one", n)
	}
	lightPost(t, s, "/v1/enginex/decks", net)
	if body := get("/v1/enginex/clock?lights=1"); !strings.Contains(body, `"lightTag":"peak"`) {
		t.Fatalf("no tag for the Mod: %s", body)
	}
	// The Mod is off: the lease runs out and the posts go back to doing nothing.
	sh.lightOwnUntil.Store(1)
	lightPost(t, s, "/v1/enginex/decks", net)
	if body := get("/peer/decks"); strings.Contains(body, "lightTag") {
		t.Fatalf("tag after the lease: %s", body)
	}
}

// The clock-only layout posts no key: the lookup must also work from the network path alone, and must not
// change what the other readers of those decks see while nobody asks.
func TestDeckClockPostKeepsItsDecksWithoutTheMod(t *testing.T) {
	s, net := lightTestPlayer(t)
	lightPost(t, s, "/v1/enginex/clock", net)
	if d := s.shadow.clockDecks[0]; d.Key != "" || d.LightTag != "" || d.Title != "A" {
		t.Fatalf("clock deck changed without the Mod: %+v", d)
	}
	s.shadow.askLights(true)
	lightPost(t, s, "/v1/enginex/clock", net)
	s.shadow.lightPending.Wait()
	lightPost(t, s, "/v1/enginex/clock", net)
	if d := s.shadow.clockDecks[0]; d.Key == "" || d.LightTag != "peak" {
		t.Fatalf("clock deck without its tag: %+v", d)
	}
}

// The deck post carries the playhead: it returns while a lookup is still held up, and starts no second one.
func TestSlowLibraryDoesNotHoldTheDeckPost(t *testing.T) {
	s, net := lightTestPlayer(t)
	sh := s.shadow
	sh.askLights(true)
	block, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(sh.mediaRoot, "DJ", "Engine Library", "Database2", "m.db")}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer block.Close()
	conn, err := block.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	busy := false
	for range 4 {
		lightPost(t, s, "/v1/enginex/clock", net)
		sh.lightMu.Lock()
		if e := sh.lightCache[1]; e != nil && e.busy && !e.done {
			busy = true
		}
		sh.lightMu.Unlock()
	}
	if !busy {
		t.Fatal("the posts waited for the locked library")
	}
	sh.lightPending.Wait() // the lookup gives up while the library is still locked
	conn.ExecContext(t.Context(), "ROLLBACK")
	conn.Close()
	// A lookup that found nothing runs again after its pause, not on every post.
	sh.lightMu.Lock()
	e := sh.lightCache[1]
	if !e.done || e.tag != "" || time.Until(e.retry) < 3*time.Second {
		t.Fatalf("failed lookup: %+v", *e)
	}
	e.retry = time.Now().Add(-time.Second)
	sh.lightMu.Unlock()
	lightPost(t, s, "/v1/enginex/clock", net)
	sh.lightPending.Wait()
	if tag, _ := sh.lightTag(1, filepath.Join(sh.mediaRoot, "DJ", "Music", "a.mp3"), e.key); tag != "peak" {
		t.Fatalf("no tag after the retry: %+v", *e)
	}
}

// Only the player that runs the helper asks its peers. A peer that is asked reads its tags, but does not ask
// back: two players would otherwise keep each other asking after the Mod is off.
func TestPeerIsAskedForLightTagsAndDoesNotAskBack(t *testing.T) {
	b, net := lightTestPlayer(t)
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		b.ServeHTTP(w, r)
	}))
	defer srv.Close()
	a := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer a.Close()
	u, _ := url.Parse(srv.URL)
	a.shadow.mu.Lock()
	a.shadow.peerPort, _ = strconv.Atoi(u.Port())
	a.shadow.peers["127.0.0.1"] = time.Now()
	a.shadow.mu.Unlock()

	lightPost(t, b, "/v1/enginex/decks", net)
	a.shadowPollPeers()
	if len(queries) != 1 || queries[0] != "" || b.shadow.lightsWanted() {
		t.Fatalf("asked without the Mod: %q", queries)
	}
	a.shadow.askLights(true)
	a.shadowPollPeers()
	if len(queries) != 2 || queries[1] != "light=1" || !b.shadow.lightsWanted() || b.shadow.lightsAskedHere() {
		t.Fatalf("queries %q, peer wanted=%v asks=%v", queries, b.shadow.lightsWanted(), b.shadow.lightsAskedHere())
	}
	lightPost(t, b, "/v1/enginex/decks", net)
	b.shadow.lightPending.Wait()
	lightPost(t, b, "/v1/enginex/decks", net)
	a.shadowPollPeers()
	a.shadow.mu.Lock()
	tag := a.shadow.peerDecks[1].LightTag
	a.shadow.mu.Unlock()
	if tag != "peak" {
		t.Fatalf("the peer's tag is %q", tag)
	}
}

func TestLightingFileStaysOnItsDrive(t *testing.T) {
	root := t.TempDir()
	media := filepath.Join(root, "media")
	outside := filepath.Join(root, "x", "a.mp3")
	os.MkdirAll(media, 0o755)
	os.MkdirAll(filepath.Dir(outside), 0o755)
	os.WriteFile(outside, []byte("ID3"), 0o644)
	sh := shadowState{mediaRoot: media, dataRoot: t.TempDir()}
	in := media + "/.. (USB 1)/x/a.mp3"
	if got := sh.lightingFile(in); got != in {
		t.Fatalf("%q resolved to %q outside the drives", in, got)
	}
}
