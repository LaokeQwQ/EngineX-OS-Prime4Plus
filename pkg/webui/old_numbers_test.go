package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

var (
	twinOwn    = providers.Track{Provider: "deezer", ID: "7001", Title: "Deck B's Song", Artist: "Bob", DurationMS: 200000}
	twinTheirs = providers.Track{Title: "Deck A's Song", Artist: "Alice", DurationMS: 180000}
)

// twinPlayer is a player updated from an earlier version: 57 is a song of its own, and a stick in it has another player's 57.
func twinPlayer(t *testing.T, state string, open string) *Server {
	t.Helper()
	floorLibrary(t)
	if state == "" {
		state = t.TempDir()
		writeGatewayFile(t, state, 60, []savedRef{{ID: 57, Track: twinOwn}, {ID: 58, Track: providers.Track{Provider: "deezer", ID: "7002", Title: "No Twin", Artist: "Bob", DurationMS: 200000}}})
	}
	up := httptest.NewServer(&slotTidal{songs: map[int64]string{57: "TIDAL Song"}, token: "good"})
	t.Cleanup(up.Close)
	s := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: state, TidalAPIURL: up.URL, TidalAuthURL: up.URL}, nil)
	t.Cleanup(s.Close)
	stick(t, s, [4]any{57, twinTheirs.Title, twinTheirs.Artist, 180}, [4]any{58, "No Twin", "Bob", 200})
	setScope(t, s, open, "en")
	return s
}

// uiReady is what the UI pack posts when it starts, and at every load.
func uiReady(t *testing.T, s *Server) {
	t.Helper()
	packPost(t, s, "/v1/enginex/analyzer/deck-state", `{"deck":1,"state":"unloaded","file":"","seq":1}`)
}

func packPost(t *testing.T, s *Server, path, body string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:40000"
	w := httptest.NewRecorder()
	s.tidal.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Errorf("%s: %d %s", path, w.Code, w.Body)
	}
}

func tellRow(t *testing.T, s *Server, id int64, row providers.Track) {
	t.Helper()
	q := url.Values{"uri": {streamingTrackURI + strconv.FormatInt(id, 10)}, "title": {row.Title}, "artist": {row.Artist}, "length": {fmt.Sprintf("%02d:%02d", row.DurationMS/60000, row.DurationMS/1000%60)}}
	packPost(t, s, "/v1/enginex/load-row?"+q.Encode(), "")
}

// engineLoads is a load as Engine 5.4.0 makes it: the track info, then the audio of the number in it. It is the number the row has from
// then on, the title and the file asked for, or the status.
func engineLoads(t *testing.T, s *Server, id int64) (int64, string) {
	t.Helper()
	var v struct {
		ID    int64
		Title string
	}
	w := asEngine(s, "/v1/tracks/"+strconv.FormatInt(id, 10), "")
	if w.Code == http.StatusOK {
		json.Unmarshal(w.Body.Bytes(), &v)
		id = v.ID
	}
	if w := asEngine(s, loadPath(id), ""); w.Code != http.StatusOK {
		return id, strconv.Itoa(w.Code)
	}
	return id, v.Title
}

// The day after the update, on two linked players or with one stick in both: the DJ loads a row of this player's own that has the number of
// another song on the stick. r3 played it, and it was refused. The other player's row must not play this player's song.
func TestOwnOldRowPlaysBesideAnotherPlayersTwin_513(t *testing.T) {
	for _, open := range []string{"deezer", "tidal"} {
		for _, late := range []time.Duration{-50 * time.Millisecond, 200 * time.Millisecond} { // when the UI says the row, after Engine's request
			t.Run(fmt.Sprintf("%s open, told after %v", open, late), func(t *testing.T) {
				s := twinPlayer(t, "", open)
				uiReady(t, s)
				load := func(row providers.Track) (int64, string) {
					if late < 0 {
						tellRow(t, s, 57, row)
						time.Sleep(-late)
					} else {
						told := make(chan struct{})
						time.AfterFunc(late, func() { tellRow(t, s, 57, row); close(told) })
						defer func() { <-told }()
					}
					start := time.Now()
					id, got := engineLoads(t, s, 57)
					if took := time.Since(start); took > toldWait {
						t.Errorf("the load waited %v", took)
					}
					return id, got
				}
				edited := twinOwn
				edited.Title += " - my edit"
				var number int64
				for i, step := range []struct {
					row  providers.Track
					want string
				}{{twinOwn, twinOwn.Title}, {twinTheirs, "403"}, {edited, twinOwn.Title}, {twinTheirs, "403"}} {
					id, got := load(step.row)
					if got != step.want {
						t.Fatalf("load %d, of %q: %s, want %s", i, step.row.Title, got, step.want)
					}
					if step.want == "403" {
						continue
					}
					// Engine keeps a stream's file under its number and plays it for every row that has it: the old number must stay out of it.
					if id < idFirst || number != 0 && id != number {
						t.Fatalf("load %d: Engine keeps the song under number %d, before it was %d", i, id, number)
					}
					number = id
					if title := s.tidal.streamedTitle(streamingTrackURI + strconv.FormatInt(id, 10)); title != twinOwn.Title {
						t.Errorf("the deck holds %q", title)
					}
				}
				if id := s.tidal.trackItems("", false, []providers.Track{twinOwn})[0].(map[string]any)["id"].(int64); id != number {
					t.Errorf("the song's list has it under %d, its row under %d", id, number)
				}
			})
		}
	}
}

// Both rows at once on two decks, whichever is first: each load gets the song of its own row.
func TestTwinsOnTwoDecksAtOnce_513(t *testing.T) {
	for _, rows := range [][]providers.Track{{twinOwn, twinTheirs}, {twinTheirs, twinOwn}} {
		t.Run(rows[0].Title+" first", func(t *testing.T) {
			s := twinPlayer(t, "", "deezer")
			uiReady(t, s)
			var wg sync.WaitGroup
			got := make([]string, 2)
			for i := range rows {
				wg.Go(func() { _, got[i] = engineLoads(t, s, 57) })
				for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) { // until it waits
					s.tidal.loadRows.mu.Lock()
					n := len(s.tidal.loadRows.waiting[57])
					s.tidal.loadRows.mu.Unlock()
					if n > i {
						break
					}
				}
			}
			for _, row := range rows {
				tellRow(t, s, 57, row)
			}
			wg.Wait()
			want := []string{twinOwn.Title, "403"}
			if rows[0].Title != twinOwn.Title {
				slices.Reverse(want)
			}
			if !slices.Equal(got, want) {
				t.Errorf("the decks got %q, want %q", got, want)
			}
		})
	}
}

// No word from the UI: a stock screen says nothing and costs no wait; a pack that stays silent costs one, once per load. What the deck
// has listed itself is its own, anything else is refused with the notice, as before.
func TestATwinNobodyTellsOf_513(t *testing.T) {
	for _, pack := range []bool{false, true} {
		for _, listed := range []bool{false, true} {
			t.Run(fmt.Sprintf("UI pack %t, listed %t", pack, listed), func(t *testing.T) {
				was := toldWait
				toldWait = 400 * time.Millisecond
				t.Cleanup(func() { toldWait = was })
				s := twinPlayer(t, "", "deezer")
				if pack {
					uiReady(t, s)
				}
				want := "403"
				if listed {
					want = twinOwn.Title
					s.tidal.trackItems("", false, []providers.Track{twinOwn})
				}
				start := time.Now()
				_, got := engineLoads(t, s, 57)
				if took := time.Since(start); got != want || pack != (took >= toldWait) || took > 2*toldWait {
					t.Errorf("%s after %v, want %s", got, took, want)
				}
			})
		}
	}
}

// The word came after the load gave up. Engine asks for a refused load again a second later, and that one plays.
func TestATwinToldTooLatePlaysWhenEngineAsksAgain_513(t *testing.T) {
	was := toldWait
	toldWait = 100 * time.Millisecond
	t.Cleanup(func() { toldWait = was })
	s := twinPlayer(t, "", "deezer")
	uiReady(t, s)
	if _, got := engineLoads(t, s, 57); got != "403" {
		t.Fatal(got)
	}
	tellRow(t, s, 57, twinOwn)
	time.Sleep(toldSoon + 50*time.Millisecond)
	if _, got := engineLoads(t, s, 57); got != twinOwn.Title {
		t.Fatal(got)
	}
	// A refused one is refused again, sooner; and a word never lasts for a load much later.
	tellRow(t, s, 57, twinTheirs)
	for range 3 {
		if _, got := engineLoads(t, s, 57); got != "403" {
			t.Fatal(got)
		}
	}
}

// Another song of this player's artist under the number, beside a third one: it neither plays this player's song nor gets its number.
func TestATwinOfTheSameArtistIsNotThisPlayersSong_513(t *testing.T) {
	s := twinPlayer(t, "", "deezer")
	uiReady(t, s)
	other := providers.Track{Title: "Another Song", Artist: "Bob", DurationMS: 312000}
	tellRow(t, s, 57, other)
	if id, got := engineLoads(t, s, 57); id != 57 || got != "403" {
		t.Errorf("%d %s", id, got)
	}
}

// A number that is one song here costs no wait and keeps its number, told or not.
func TestANumberWithoutATwinNeverWaits_513(t *testing.T) {
	s := twinPlayer(t, "", "deezer")
	uiReady(t, s)
	start := time.Now()
	for range 5 {
		if id, got := engineLoads(t, s, 58); id != 58 || got != "No Twin" {
			t.Fatalf("%d %s", id, got)
		}
	}
	if took := time.Since(start); took > toldWait/2 {
		t.Errorf("5 loads took %v", took)
	}
}

// The new number of a song lasts: its row has it on the drive now, and the old one still plays after a restart.
func TestTheNewNumberOfATwinLasts_513(t *testing.T) {
	state := t.TempDir()
	writeGatewayFile(t, state, 60, []savedRef{{ID: 57, Track: twinOwn}})
	s := twinPlayer(t, state, "deezer")
	uiReady(t, s)
	tellRow(t, s, 57, twinOwn)
	number, got := engineLoads(t, s, 57)
	if got != twinOwn.Title || number < idFirst {
		t.Fatalf("%d %s", number, got)
	}
	tellRow(t, s, 57, twinOwn) // another row with the old number, loaded last
	engineLoads(t, s, 57)
	s.tidal.lookup(httptest.NewRecorder(), "57")
	stopPlayer(t, s)
	s = twinPlayer(t, state, "deezer")
	if id, got := engineLoads(t, s, number); id != number || got != twinOwn.Title {
		t.Errorf("after a restart its row %d is %d, %s", number, id, got)
	}
	if id := s.tidal.trackItems("", false, []providers.Track{twinOwn})[0].(map[string]any)["id"].(int64); id != number {
		t.Errorf("after a restart its list has it under %d, not %d", id, number)
	}
}

// A refused load stays refused for as long as Engine asks for it again, with or without its first request, also when the song under the
// number is one that this deck has listed. Once Engine has let go of it, the number is this player's again.
func TestARefusedTwinStaysRefusedWhileEngineAsks_513(t *testing.T) {
	was, wasLate := toldWait, toldLate
	toldWait, toldLate = 100*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { toldWait, toldLate = was, wasLate })
	for _, from := range []string{"the first request", "the audio only"} {
		t.Run(from, func(t *testing.T) {
			s := twinPlayer(t, "", "deezer")
			uiReady(t, s)
			s.tidal.trackItems("", false, []providers.Track{twinOwn})
			tellRow(t, s, 57, twinTheirs)
			if _, got := engineLoads(t, s, 57); got != "403" {
				t.Fatal(got)
			}
			for begin := time.Now(); time.Since(begin) < 3*toldLate; time.Sleep(toldLate / 4) {
				id, got := int64(57), ""
				if from == "the audio only" {
					got = strconv.Itoa(asEngine(s, loadPath(57), "").Code)
				} else {
					id, got = engineLoads(t, s, 57)
				}
				if id != 57 || got != "403" {
					t.Fatalf("%v after the press the other player's row is %q under number %d", time.Since(begin), got, id)
				}
			}
			time.Sleep(toldLate + 100*time.Millisecond)
			if _, own, err := s.tidal.settleRow(t.Context(), 57, false, false); !own || err != nil {
				t.Errorf("this player's own row is refused long after the other one: %v", err)
			}
		})
	}
}

// A row of this player's own that the DJ renamed is still its own, as with r3: a file's title is its name and it has no artist, so changing
// the title is enough to share neither. The length tells it, when both are known.
func TestARenamedOldRowIsStillThisPlayers_513(t *testing.T) {
	const old = 157
	files := providers.Track{Provider: "deezer", ID: "7003", Title: "03 - bob - deck b (master)", DurationMS: 200400}
	cloud := providers.Track{Provider: "deezer", ID: "7004", Title: "Bob - Deck B (Free DL)", Artist: "Some Label", DurationMS: 200400}
	noLength := files
	noLength.DurationMS = 0
	mine, theirs := [4]any{old, "Deck B", "Bob", 200}, [4]any{old, "Deck A", "Alice", 180}
	for name, v := range map[string]struct {
		own    providers.Track
		rows   [][4]any
		load   int  // the row that is loaded
		plays  bool // this player's song; if not, it is refused
		number bool // under a number of its own
	}{
		"a file with a new title":              {files, [][4]any{{old, "Deck B", "", 200}}, 0, true, false},
		"a file with a new title and artist":   {files, [][4]any{mine}, 0, true, false},
		"a track with a new title and artist":  {cloud, [][4]any{mine}, 0, true, false},
		"a second off":                         {files, [][4]any{{old, "Deck B", "Bob", 201}}, 0, true, false},
		"beside another player's":              {files, [][4]any{mine, theirs}, 0, true, true},
		"the other player's beside it":         {files, [][4]any{mine, theirs}, 1, false, false},
		"another player's, two seconds longer": {files, [][4]any{{old, "Deck A", "Alice", 202}}, 0, false, false},
		"a row without a length":               {files, [][4]any{{old, "Deck A", "Alice", 0}}, 0, false, false},
		"a song without a length":              {noLength, [][4]any{{old, "Deck A", "Alice", 0}}, 0, false, false},
	} {
		for _, listed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, listed %t", name, listed), func(t *testing.T) {
				state := t.TempDir()
				writeGatewayFile(t, state, 160, []savedRef{{ID: old, Track: v.own}})
				s := twinPlayer(t, state, "deezer")
				uiReady(t, s)
				if listed {
					s.tidal.trackItems("", false, []providers.Track{v.own})
				}
				stick(t, s, v.rows...)
				row := v.rows[v.load]
				tellRow(t, s, old, providers.Track{Title: row[1].(string), Artist: row[2].(string), DurationMS: int64(row[3].(int)) * 1000})
				want := "403"
				if v.plays {
					want = v.own.Title
				}
				if id, got := engineLoads(t, s, old); got != want || v.number != (id >= idFirst) {
					t.Errorf("%d %q, want %q", id, got, want)
				}
			})
		}
	}
}
