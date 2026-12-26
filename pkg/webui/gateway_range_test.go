package webui

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// player is one player's gateway over a state directory that outlives it.
func player(t *testing.T, stateDir string) *Server {
	t.Helper()
	s := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: stateDir}, nil)
	t.Cleanup(s.Close)
	return s
}

func stopPlayer(t *testing.T, s *Server) {
	t.Helper()
	if err := s.tidal.flushTracks(true); err != nil {
		t.Fatal(err)
	}
	s.Close()
}

// listed are the numbers a gateway gives n songs of a service's list.
func listed(s *Server, name string, n int) []int64 {
	var tracks []providers.Track
	for i := range n {
		tracks = append(tracks, providers.Track{Provider: "deezer", ID: name + strconv.Itoa(i), Title: name + " " + strconv.Itoa(i), Artist: "D"})
	}
	var ids []int64
	for _, v := range s.tidal.trackItems("", false, tracks) {
		ids = append(ids, v.(map[string]any)["id"].(int64))
	}
	return ids
}

// The maintainer's two linked players and one stick, 2026-12-22: both counted from 1, so the Deezer row the first one had put on the stick
// under 57 played the second one's own song 57.
func TestTwoPlayersNeverShareANumber_513(t *testing.T) {
	floorLibrary(t)
	owner := map[int64]int{}
	for p := range 2 {
		s := player(t, t.TempDir())
		for _, list := range []string{"charts", "favourites", "search"} { // the same inputs on both
			for _, id := range listed(s, list, 300) {
				if other, taken := owner[id]; taken {
					t.Fatalf("number %d is a song of player %d and of player %d", id, other, p)
				}
				if owner[id] = p; id < idFirst || id > maxTrackID {
					t.Fatalf("number %d is in TIDAL's range or beyond Engine's", id)
				}
			}
		}
	}
}

// A deck updated from the numbers of earlier versions: its rows keep theirs, also after more starts, and new ones begin in the new range,
// whatever TIDAL numbers its library holds.
func TestNumbersOfEarlierVersionsKeepTheirSongs_513(t *testing.T) {
	floorLibrary(t, 57, 480000000) // a row of ours, and a track of TIDAL's own
	dir := t.TempDir()
	old := []savedRef{{ID: 57, Track: providers.Track{Provider: "deezer", ID: "charts0", Title: "charts 0", Artist: "D"}}, {ID: 480000321, Track: providers.Track{Provider: "beatport", ID: "9", Title: "Nine", Artist: "B"}}}
	writeGatewayFile(t, dir, 480000400, old)
	writeIDCopies(t, dir, `{"ceiling":480001024}`, `{"ceiling":480001024}`)
	var last int64
	for start := range 3 {
		s := player(t, dir)
		for _, r := range old {
			if ref, own := s.tidal.ownRow(r.ID); !own || ref.track.Title != r.Track.Title {
				t.Fatalf("start %d: number %d is now %q", start, r.ID, ref.track.Title)
			}
		}
		ids := listed(s, "charts", 3)
		if ids[0] != 57 {
			t.Fatalf("start %d: a known song got a new number %d", start, ids[0])
		}
		if start == 0 {
			last = ids[2]
		} else if ids[2] != last {
			t.Fatalf("start %d: a known song got a new number %d", start, ids[2])
		}
		next := listed(s, "start"+strconv.Itoa(start), 1)[0]
		if next < idFirst || next <= ids[2] || next-ids[2] > 1000 {
			t.Fatalf("start %d: number %d after %d", start, next, ids[2])
		}
		stopPlayer(t, s)
	}
}

func setRandom(t *testing.T, draw func(n int64) int64) *int {
	t.Helper()
	was, calls := idRandom, new(int)
	idRandom = func(n int64) int64 { *calls++; return draw(n) }
	t.Cleanup(func() { idRandom = was })
	return calls
}

// Rows of another player's in the library (played or imported from its drive) do not move this player's counter; rows of its own that its
// files do not know do (#335).
func TestAnotherPlayersNumbersMoveNothing_513(t *testing.T) {
	const ours = idFirst + 1_000_000
	for _, c := range []struct {
		name  string
		inUse []int64
		low   int64 // the first new number is above low, and by no more than within
		in    int64
		draws int
	}{
		{"nothing in use", nil, ours, 1, 0},
		{"below", []int64{57, 480000000, idFirst + 5, ours}, ours, 1, 0},
		{"another player's, far above", []int64{ours + 50_000_000, maxTrackID}, ours, 1, 0},
		{"our files are behind the library", []int64{ours + 700}, ours + 700, idJump + 1, 1},
		{"and another player's beside them", []int64{ours + 700, ours + 40_000_000}, ours + 40_000_000, idJump + 1, 1},
		{"no room above another player's", []int64{ours + 700, maxTrackID - 5}, ours + 700, maxTrackID, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			floorLibrary(t, c.inUse...)
			dir := t.TempDir()
			writeIDCopies(t, dir, fmt.Sprintf(`{"ceiling":%d}`, int64(ours)), fmt.Sprintf(`{"ceiling":%d}`, int64(ours)))
			calls := setRandom(t, func(n int64) int64 { return n / 2 })
			id := listed(player(t, dir), "new", 1)[0]
			if id <= c.low || id > c.low+c.in || id > maxTrackID || *calls != c.draws {
				t.Errorf("new number %d (our files say %d, %d draws), want one above %d", id, int64(ours), *calls, c.low)
			}
		})
	}
}

// The gateway's own files are lost and Engine's library is not there, or not filled yet, at the moment it is read: that is no proof that no
// number is in use. The numbers began at 1 then, and the library's rows played other songs once it was back.
func TestALibraryMissingForAMomentRepeatsNoNumber_513(t *testing.T) {
	for _, lib := range []string{"missing", "without its rows"} {
		t.Run(lib, func(t *testing.T) {
			dir := floorLibrary(t)
			if lib == "missing" {
				if err := os.Remove(filepath.Join(dir, "stm.db")); err != nil {
					t.Fatal(err)
				}
			}
			state := t.TempDir()
			writeRawGatewayFile(t, state, "{")
			for _, id := range listed(player(t, state), "new", 50) {
				if id <= 50 { // the rows of 50 played tracks, back a moment later
					t.Fatalf("number %d is a row of the library", id)
				}
			}
		})
	}
}

// After a Factory Reset nothing says which numbers were given out, and a drive still holds them: the player starts at another place.
func TestFactoryResetStartsElsewhere_513(t *testing.T) {
	floorLibrary(t)
	calls := setRandom(t, func(n int64) int64 { return n / 3 })
	before := listed(player(t, t.TempDir()), "a", 1)[0]
	if *calls != 1 {
		t.Fatalf("%d draws at the first start", *calls)
	}
	idRandom = func(n int64) int64 { return n / 2 }
	if after := listed(player(t, t.TempDir()), "b", 1)[0]; after == before {
		t.Fatalf("number %d again", after)
	}
	idRandom = func(n int64) int64 { return n - 1 } // the highest start leaves years of numbers
	if s := player(t, t.TempDir()); maxTrackID-listed(s, "c", 1)[0] < idRoom-1 {
		t.Fatal("no room above the start")
	}
}

// A start costs few numbers: what it reserves and does not use is lost.
func TestAStartWastesFewNumbers_513(t *testing.T) {
	floorLibrary(t)
	dir := t.TempDir()
	s := player(t, dir)
	first := listed(s, "a", 1)[0]
	stopPlayer(t, s)
	for range 10 {
		s = player(t, dir)
		listed(s, "x"+strconv.FormatInt(s.tidal.next, 10), 1)
		stopPlayer(t, s)
	}
	s = player(t, dir)
	if used := listed(s, "last", 1)[0] - first; used > 11*idBlock/8 {
		t.Errorf("11 starts used %d numbers", used)
	}
	if ids := listed(s, "long", 5000); ids[4999]-ids[0] != 4999 {
		t.Errorf("a long list has gaps: %d to %d", ids[0], ids[4999])
	}
}

// stick is a drive in this deck, with a library that holds rows as Engine keeps them.
func stick(t *testing.T, s *Server, rows ...[4]any) {
	t.Helper()
	if s.shadow == nil {
		s.shadow = newShadowState()
	}
	s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
	plugIn(t, s, "STICK", rows...)
}

// plugIn puts a drive called name where this deck's drives are, complete at once. While the server works, a drive comes and goes in there, as on
// a deck: the place itself is set once, and jobs in the background read it and what is in it.
func plugIn(t *testing.T, s *Server, name string, rows ...[4]any) {
	t.Helper()
	drive := filepath.Join(t.TempDir(), name)
	dir := filepath.Join(drive, "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track(id INTEGER PRIMARY KEY, uri TEXT, title TEXT, artist TEXT, length INTEGER)`); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO Track(uri, title, artist, length) VALUES(?, ?, ?, ?)`, fmt.Sprintf("streaming://TIDAL/Track/%d", r[0]), r[1], r[2], r[3]); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(db.Close(), os.Rename(drive, filepath.Join(s.shadow.mediaRoot, name))); err != nil {
		t.Fatal(err)
	}
}

func setScope(t *testing.T, s *Server, scope, lang string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.cfg.UIDir, "settings.conf"), []byte("lang="+lang+"\nsources=tidal,deezer\nscope="+scope+"\n"), 0o600); err != nil || s.scope() != scope {
		t.Fatalf("scope %q: %v", s.scope(), err)
	}
}

func loadPath(id int64) string {
	return "/v1/tracks/" + strconv.FormatInt(id, 10) + "/playbackinfopostpaywall?playbackmode=STREAM"
}

// A row of another player's plays its own song here when a library on this deck names it and a service here has it. Otherwise the deck says
// where it comes from. TIDAL is never asked for it by its number.
func TestAnotherPlayersRowPlaysItsSongOrSaysSo_513(t *testing.T) {
	const theirs, unknown, elsewhere = int64(idFirst + 77), int64(idFirst + 78), int64(idFirst + 79)
	setRandom(t, func(n int64) int64 { return n / 3 }) // a start just above theirs would make them rows of ours that are gone
	for _, open := range []string{"tidal", "deezer"} {
		for _, login := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s open, login %t", open, login), func(t *testing.T) {
				f, s, _ := tidalStems(t, login)
				stick(t, s, [4]any{theirs, "Song", "A", 200}, [4]any{unknown, "Nobody Has It", "Z", 200})
				setScope(t, s, open, "en")
				w := asEngine(s, loadPath(theirs), "")
				if login {
					if w.Code != http.StatusOK || !strings.Contains(asEngine(s, "/v1/tracks/"+strconv.FormatInt(theirs, 10), "").Body.String(), `"title":"Song"`) {
						t.Fatalf("a song TIDAL has: %d %s (%v)", w.Code, w.Body, f.calls)
					}
					if w := asEngine(s, "/v1/stream/"+strconv.FormatInt(theirs, 10)+".flac", ""); w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "fLaC") {
						t.Fatalf("its audio: %d", w.Code)
					}
					if title := s.tidal.streamedTitle("streaming://TIDAL/Track/" + strconv.FormatInt(theirs, 10)); title != "Song" {
						t.Errorf("the deck holds %q", title)
					}
				}
				for _, id := range []int64{unknown, elsewhere} { // elsewhere: on the other player's drive over Link, no library here has it
					for lang, says := range map[string]string{"en": "added on another player", "zh-Hans": "另一台播放器", "zh-Hant": "加入的", "es": "otro reproductor"} {
						setScope(t, s, open, lang)
						if w := asEngine(s, loadPath(id), ""); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), says) {
							t.Fatalf("%s: %d %s", lang, w.Code, w.Body)
						}
					}
				}
				for _, c := range f.calls {
					if strings.Contains(c, "/v1/tracks/19000000") {
						t.Errorf("TIDAL was asked for a number of ours: %s", c)
					}
				}
				// A Stems tap goes the same way.
				if id, status, _ := tapStems(s, "streaming://TIDAL/Track/"+strconv.FormatInt(theirs, 10), "Song", "A", "3:20"); (status == http.StatusOK) != login || login && id != theirs {
					t.Errorf("Stems: %d %d", id, status)
				}
				// Its number is not given out again, and moves no counter.
				s.tidal.mu.Lock()
				s.tidal.next, s.tidal.ceiling = theirs-1, theirs-1
				_, adopted := s.tidal.tracks[theirs]
				s.tidal.mu.Unlock()
				if id := listed(s, "new", 1)[0]; adopted && id == theirs {
					t.Error("another player's number was given to a song of ours")
				}
			})
		}
	}
}

// Rows saved with the numbers of earlier versions: on both players 57 is a song. When the library on the stick names another song than this
// player's 57, the row is the other player's. A row that this player shows on its screen now is its own.
func TestOldNumbersOfTwoPlayersAreToldApart_513(t *testing.T) {
	floorLibrary(t)
	for _, c := range []struct {
		name string
		row  [4]any
		own  bool
	}{
		{"another song", [4]any{57, "Deck A's Song", "Alice", 180}, false},
		{"our song", [4]any{57, "Deck B's Song", "Bob", 200}, true},
		{"our song, its title edited by the DJ", [4]any{57, "Deck B's Song - my edit", "Bob", 200}, true},
		{"a row of another number", [4]any{58, "Deck A's Song", "Alice", 180}, true},
	} {
		for _, login := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, login %t", c.name, login), func(t *testing.T) {
				dir := t.TempDir()
				ours := providers.Track{Provider: "deezer", ID: "7001", Title: "Deck B's Song", Artist: "Bob", DurationMS: 200000}
				writeGatewayFile(t, dir, 60, []savedRef{{ID: 57, Track: ours}})
				up := httptest.NewServer(&slotTidal{songs: map[int64]string{57: "TIDAL Song"}, token: "good"})
				t.Cleanup(up.Close)
				s := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: dir, TidalAPIURL: up.URL, TidalAuthURL: up.URL}, nil)
				t.Cleanup(s.Close)
				if login {
					if err := s.tidal.saveRealAuth(tidalAuth{AccessToken: "good", RefreshToken: "grant", CountryCode: "DE"}); err != nil {
						t.Fatal(err)
					}
				}
				stick(t, s, c.row)
				for _, open := range []string{"deezer", "tidal"} {
					setScope(t, s, open, "en")
					want := map[bool]string{true: "gateway", false: "403"}[c.own]
					if got := slotOwner(t, s, 57); got != want {
						t.Errorf("%s open: the load got %s, want %s", open, got, want)
					}
					if !login { // without a TIDAL login the UI asks for the Stems source by the number
						w := httptest.NewRecorder()
						s.tidal.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/enginex/stems/source?id=57", nil))
						if refused := w.Code == http.StatusForbidden; refused == c.own {
							t.Errorf("%s open: Stems: %d %s", open, w.Code, w.Body)
						}
					}
				}
				// Opened from its service here: now it is on the screen.
				if id := s.tidal.trackItems("", false, []providers.Track{ours})[0].(map[string]any)["id"].(int64); id != 57 {
					t.Fatalf("our song's number changed to %d", id)
				}
				if w := asEngine(s, "/v1/tracks/57", ""); !strings.Contains(w.Body.String(), "Deck B") {
					t.Errorf("our song, opened from its list: %d %s", w.Code, w.Body)
				}
			})
		}
	}
}

// Engine 5.4.0 takes a 403, 502 or 503 with a body on the first request of a load for a track, loads a number that is none and writes it
// over the DJ's row. No refusal of the gateway's or of TIDAL's may reach it there; the next request carries it.
func TestARefusedLoadNeverAnswersTheTrackInfoWithAnError_513(t *testing.T) {
	const theirs, linked, refused = int64(idFirst + 78), int64(idFirst + 79), int64(77640617)
	setRandom(t, func(n int64) int64 { return n / 3 }) // a start just above theirs would make them rows of ours that are gone
	for _, open := range []string{"tidal", "deezer"} {
		for _, c := range []struct {
			name  string
			login tidalAuth
			down  bool
			id    int64
			info  int    // of the first request
			title string // in it
			load  int    // of the next
		}{
			{"another player's row, no service has it", tidalAuth{}, false, theirs, 200, "Nobody Has It", 403},
			{"another player's row over Link", tidalAuth{}, false, linked, 404, "", 403},
			{"TIDAL is down, the row is known", tidalAuth{AccessToken: "good", RefreshToken: "grant", CountryCode: "DE"}, true, refused, 200, "Known", map[string]int{"tidal": 500, "deezer": 502}[open]},
			{"TIDAL is down, the row is not known", tidalAuth{AccessToken: "good", RefreshToken: "grant", CountryCode: "DE"}, true, refused + 1, 500, "", 500},
		} {
			t.Run(open+" open, "+c.name, func(t *testing.T) {
				f, s := slotServer(t, open, c.login)
				f.down = c.down
				stick(t, s, [4]any{theirs, "Nobody Has It", "", 200}, [4]any{refused, "Known", "T", 200})
				w := asEngine(s, "/v1/tracks/"+strconv.FormatInt(c.id, 10), "")
				var track struct {
					ID    int64
					Title string
				}
				json.Unmarshal(w.Body.Bytes(), &track)
				if w.Code != c.info || track.Title != c.title || c.info == 200 && track.ID != c.id || c.info == 500 && w.Body.Len() != 0 {
					t.Errorf("the track info: %d %s", w.Code, w.Body)
				}
				if w := asEngine(s, loadPath(c.id), ""); w.Code != c.load {
					t.Errorf("the load: %d %s, want %d", w.Code, w.Body, c.load)
				}
			})
		}
	}
	for code, want := range map[int]int{200: 200, 401: 401, 403: 404, 404: 404, 429: 500, 500: 500, 502: 500, 503: 500} {
		rec := httptest.NewRecorder()
		w := &trackInfoWriter{ResponseWriter: rec, row: func() any { return nil }}
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(code)
		w.Write([]byte(`{"status":1}`))
		if rec.Code != want || want == 500 && rec.Body.Len() != 0 || code == want && code != 500 && rec.Body.String() != `{"status":1}` {
			t.Errorf("%d became %d %q, want %d", code, rec.Code, rec.Body, want)
		}
	}
}

// An old number this player does not know, TIDAL signed in with another song there: the row's song is found by its name.
func TestAnotherPlayersOldRowIsFoundByItsName_513(t *testing.T) {
	f, s, _ := tidalStems(t, true)
	f.songs = map[string]string{"/v1/tracks/57": `{"id":57,"title":"TIDAL's 57","duration":90,"artists":[{"name":"T"}]}`}
	stick(t, s, [4]any{57, "Song", "A", 200})
	for _, open := range []string{"deezer", "tidal"} {
		setScope(t, s, open, "en")
		if w := asEngine(s, loadPath(57), ""); w.Code != http.StatusOK || strings.Contains(w.Body.String(), f.url) {
			t.Fatalf("%s: %d %s", open, w.Code, w.Body)
		}
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "/v1/tracks/57/") {
			t.Errorf("the other song's stream was asked for: %s", c)
		}
	}
	// Another drive, another player's 57: not the song found before.
	if err := os.RemoveAll(filepath.Join(s.shadow.mediaRoot, "STICK")); err != nil {
		t.Fatal(err)
	}
	plugIn(t, s, "OTHER", [4]any{57, "Third Song", "Carol", 100})
	if w := asEngine(s, "/v1/tracks/57", ""); !strings.Contains(w.Body.String(), "Third Song") {
		t.Errorf("the next drive's 57: %s", w.Body)
	}
	// TIDAL shows its own 57 now, and it plays.
	s.tidal.markTidalRows([]byte(`{"items":[{"id":57,"trackNumber":1,"audioQuality":"HIGH"}]}`), false)
	setScope(t, s, "tidal", "en")
	var track struct{ Title string }
	if w := asEngine(s, "/v1/tracks/57", ""); json.Unmarshal(w.Body.Bytes(), &track) != nil || track.Title != "TIDAL's 57" {
		t.Errorf("TIDAL's own: %s", w.Body)
	}
}
