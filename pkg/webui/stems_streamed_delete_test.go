package webui

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// #545, discussion 554: a held streamed song had no Delete Stems. Its Stems belong to the copy Engine imported: the deck is told that
// copy's library row for the streamed row, of every service, and whether a deck holds the song.
func TestStreamedSongsStemsRowIsNamed_545(t *testing.T) {
	data := t.TempDir()
	old := shadowDataRoot
	shadowDataRoot = data
	t.Cleanup(func() { shadowDataRoot = old })
	lib := internalLibrary()
	os.MkdirAll(filepath.Join(lib, "Database2"), 0o755)
	os.MkdirAll(filepath.Join(lib, "Stems"), 0o755)
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2/m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)`,
		`INSERT INTO Information VALUES (1, 'AAAA-1')`,
		`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, originTrackId INTEGER, originDatabaseUuid TEXT)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Config{AccessToken: smToken, UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	t.Cleanup(func() { s.Close() })
	numbers := map[string]string{}
	add := func(row int, scope string, tr providers.Track, stemmed bool) {
		t.Helper()
		p := filepath.Join(data, "enginex/Stream/Stems", tr.Provider+"-"+tr.ID, tr.Title+".flac")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(p), 0o644)
		if _, err := db.Exec(`INSERT INTO Track (id, path, filename) VALUES (?,?,?)`, row, p, filepath.Base(p)); err != nil {
			t.Fatal(err)
		}
		if stemmed {
			os.WriteFile(filepath.Join(lib, "Stems", strconv.Itoa(row)+" aaaa-1.stems"), []byte("stems"), 0o644)
		}
		if err := s.addStemmed(scope, stemmedTrack{Track: tr, Path: p}); err != nil {
			t.Fatal(err)
		}
		if tr.Provider != officialProvider {
			numbers[tr.Title] = strconv.FormatInt(s.tidal.addTrack(trackRef{track: tr}), 10)
		}
	}
	add(1, "tidal", providers.Track{Provider: officialProvider, ID: "tidal-77640617", Title: "Official", Artist: "A"}, true)
	add(2, "tidal", providers.Track{Provider: officialProvider, ID: "applemusic-5", Title: "Apple", Artist: "A"}, true)
	services := []string{"deezer", "soundcloud", "netease", "beatport", "applemusic"}
	for i, service := range services {
		add(10+i, service, providers.Track{Provider: service, ID: "900" + strconv.Itoa(i), Title: service + " song", Artist: "B"}, true)
	}
	add(20, "deezer", providers.Track{Provider: "deezer", ID: "4", Title: "No Stems yet", Artist: "B"}, false)
	unstemmed := strconv.FormatInt(s.tidal.addTrack(trackRef{track: providers.Track{Provider: "deezer", ID: "77", Title: "Never stemmed"}}), 10)
	// The same song under another login is another row.
	other := strconv.FormatInt(s.tidal.addTrack(trackRef{track: providers.Track{Provider: "deezer", ID: "9000", Title: "deezer song"}, session: "x"}), 10)

	srv := httptest.NewServer(s)
	defer srv.Close()
	type answer struct {
		TrackID int64  `json:"trackId"`
		UUID    string `json:"uuid"`
		OnDeck  bool   `json:"onDeck"`
	}
	ask := func(uri string, decks ...string) (int, answer) {
		t.Helper()
		q := url.Values{"uri": {uri}, "deck": decks}
		res, err := http.Get(srv.URL + "/v1/enginex/stems/streamed?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var a answer
		if res.StatusCode == 200 {
			if err := json.NewDecoder(res.Body).Decode(&a); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode, a
	}
	row := func(n string) string { return "streaming://TIDAL/Track/" + n }
	rows := map[string]int64{row("77640617"): 1, "streaming://AppleMusic/Track/5": 2, "streaming://Apple%20Music/Track/5": 2}
	for i, service := range services {
		rows[row(numbers[service+" song"])] = int64(10 + i)
	}
	rows[row(other)] = 10
	for uri, want := range rows {
		if code, a := ask(uri); code != 200 || a != (answer{TrackID: want, UUID: "aaaa-1"}) {
			t.Errorf("%s: %d %+v, want library row %d", uri, code, a, want)
		}
	}
	for _, uri := range []string{row(numbers["No Stems yet"]), row(unstemmed), row("5"), "streaming://Dropbox/Track/a.mp3", "file:///data/x.flac", ""} {
		if code, a := ask(uri); code != 404 {
			t.Errorf("%q has no Stems to delete: %d %+v", uri, code, a)
		}
	}
	for _, c := range []struct {
		uri  string
		deck []string
		want bool
	}{
		{row("77640617"), []string{row("5"), row("77640617")}, true},
		{row(numbers["deezer song"]), []string{row(numbers["deezer song"])}, true},
		{row(numbers["deezer song"]), []string{row(other)}, true}, // the same song from another row
		{row(numbers["deezer song"]), []string{row(numbers["netease song"]), row("77640617"), ""}, false},
		{"streaming://AppleMusic/Track/5", []string{"streaming://AppleMusic/Track/5"}, true},
	} {
		if code, a := ask(c.uri, c.deck...); code != 200 || a.OnDeck != c.want {
			t.Errorf("%s with decks %v: %d onDeck=%v, want %v", c.uri, c.deck, code, a.OnDeck, c.want)
		}
	}
	// The Stems are gone: nothing to delete any more.
	if err := os.Remove(filepath.Join(lib, "Stems", "1 aaaa-1.stems")); err != nil {
		t.Fatal(err)
	}
	if code, a := ask(row("77640617")); code != 404 {
		t.Errorf("after the Stems went: %d %+v", code, a)
	}
}

// A finished Delete takes the streamed song's copy out of its service's Stems list, which showed it as "Stems not ready" for good.
// Anything else the deck reports keeps it there.
func TestDeletedStemsLeaveTheServiceStemsList_545(t *testing.T) {
	for _, c := range []struct {
		name, action, status string
		removed, kept        bool
	}{
		{"deleted", "delete", "done", true, false},
		{"not done", "delete", "failed", false, true},
		{"skipped", "delete", "skipped", false, true},
		{"made anew", "recalculate", "done", true, true},
		{"reported done, the Stems still there", "delete", "done", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newSMRig(t)
			copyPath := filepath.Join(g.media, "SD_DJ", "Music", "Other.flac")
			song := providers.Track{Provider: "deezer", ID: "1", Title: "Other Song", Artist: "Someone"}
			rest := providers.Track{Provider: "deezer", ID: "2", Title: "Another", Artist: "Someone"}
			for _, e := range []struct {
				scope string
				t     stemmedTrack
			}{
				{"deezer", stemmedTrack{Track: song, Path: copyPath}},
				{"tidal", stemmedTrack{Track: song, Path: copyPath}},
				{"deezer", stemmedTrack{Track: rest, Path: filepath.Join(g.media, "USB_DJ", "Music", "Two.mp3")}},
			} {
				if err := g.s.addStemmed(e.scope, e.t); err != nil {
					t.Fatal(err)
				}
			}
			g.post(t, fmt.Sprintf(`{"action":%q,"items":[{"libraryUuid":%q,"trackId":1}]}`, c.action, smSDUUID))
			w := g.do(smReq("GET", "/v1/enginex/stems/requests/next", "", ""))
			var next struct {
				Request *smQueued `json:"request"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &next) != nil || next.Request == nil {
				t.Fatalf("next = %d %s", w.Code, w.Body.String())
			}
			if c.removed { // Engine's own removal, on the deck
				if err := os.Remove(filepath.Join(g.media, "SD_DJ", "Engine Library", "Stems", "1 "+smSDUUID+".stems")); err != nil {
					t.Fatal(err)
				}
			}
			if code := g.do(smReq("POST", "/v1/enginex/stems/requests/result", fmt.Sprintf(`{"id":%q,"status":%q}`, next.Request.ID, c.status), "")).Code; code != 200 {
				t.Fatalf("result = %d", code)
			}
			listed := func(scope string) (names []string) {
				for _, e := range g.s.stemmed(scope) {
					names = append(names, e.Track.ID)
				}
				return names
			}
			want := "[2] []"
			if c.kept {
				want = "[2 1] [1]"
			}
			if got := fmt.Sprint(listed("deezer"), listed("tidal")); got != want {
				t.Fatalf("Stems lists of deezer and tidal = %s, want %s", got, want)
			}
			if _, err := os.Stat(copyPath); err != nil {
				t.Fatalf("the copy's audio went: %v", err)
			}
		})
	}
}

func TestForgetStemmedPrefersExactPathOverHardLink(t *testing.T) {
	data := t.TempDir()
	oldRoot := shadowDataRoot
	shadowDataRoot = data
	t.Cleanup(func() { shadowDataRoot = oldRoot })

	lib := internalLibrary()
	if err := os.MkdirAll(filepath.Join(lib, "Database2"), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{
		`CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)`,
		`INSERT INTO Information VALUES (1, 'AAAA-1')`,
		`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}

	copyA := filepath.Join(data, "enginex", "Stream", "Stems", "deezer-1", "CopyA.flac")
	copyB := filepath.Join(data, "enginex", "Stream", "Stems", "deezer-2", "CopyB.flac")
	aliasB := filepath.Join(data, "enginex", "Stream", "Stems", "deezer-2", "AliasB.flac")
	if err := os.MkdirAll(filepath.Dir(copyA), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(copyB), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyA, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(copyA, copyB); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(copyB, aliasB); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id       int
		path     string
		filename string
	}{
		{1, copyA, "CopyA.flac"},
		{2, copyB, "CopyB.flac"},
		{3, aliasB, "AliasB.flac"},
	} {
		if _, err := db.Exec(`INSERT INTO Track (id, path, filename) VALUES (?, ?, ?)`, row.id, row.path, row.filename); err != nil {
			t.Fatal(err)
		}
	}

	s := New(Config{AccessToken: smToken, UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	t.Cleanup(func() { s.Close() })
	for _, entry := range []stemmedTrack{
		{Track: providers.Track{Provider: "deezer", ID: "1", Title: "Copy A", Artist: "A"}, Path: copyA},
		{Track: providers.Track{Provider: "deezer", ID: "2", Title: "Copy B", Artist: "A"}, Path: copyB},
	} {
		if err := s.addStemmed("deezer", entry); err != nil {
			t.Fatal(err)
		}
	}

	s.forgetStemmed(context.Background(), copyA)
	got := s.stemmed("deezer")
	if len(got) != 1 || got[0].Track.ID != "2" || got[0].Path != copyB {
		t.Fatalf("after exact-path removal: %+v, want only copy B", got)
	}
	s.forgetStemmed(context.Background(), aliasB)
	if got := s.stemmed("deezer"); len(got) != 0 {
		t.Fatalf("after inode fallback removal: %+v, want empty", got)
	}
}
