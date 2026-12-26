package webui

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// slotTidal is TIDAL's API and login for Engine's loads: the songs it has by number, and the one list it gives.
type slotTidal struct {
	mu     sync.Mutex
	songs  map[int64]string
	list   string
	token  string // the access token that is still good
	grants map[string]string
	asked  []string
	down   bool
}

func (f *slotTidal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	if f.down {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if r.URL.Path == "/v1/oauth2/token" {
		r.ParseForm()
		next := f.grants[r.Form.Get("refresh_token")]
		if next == "" {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"status":400,"error":"invalid_grant"}`)
			return
		}
		f.token = next
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"next-grant","expires_in":3600}`, next)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"status":401,"subStatus":11003,"userMessage":"The token has expired."}`)
		return
	}
	if r.URL.Path == "/v1/playlists/mine/items" {
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			io.WriteString(z, f.list)
			z.Close()
			return
		}
		io.WriteString(w, f.list)
		return
	}
	m := regexp.MustCompile(`^/v1/tracks/(\d+)(/.*)?$`).FindStringSubmatch(r.URL.Path)
	var id int64
	if m != nil {
		id, _ = strconv.ParseInt(m[1], 10, 64)
	}
	title := f.songs[id]
	switch {
	case title == "":
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"status":404,"subStatus":2001,"userMessage":"Track not found"}`)
	case m[2] == "":
		fmt.Fprintf(w, `{"id":%d,"title":%q,"duration":200,"artists":[{"name":"T"}]}`, id, title)
	case m[2] == "/streamurl":
		fmt.Fprintf(w, `{"url":"https://media.tidal.example/%d.flac","trackId":%d}`, id, id)
	default:
		manifest := fmt.Sprintf(`{"mimeType":"audio/flac","codecs":"flac","encryptionType":"NONE","urls":["https://media.tidal.example/%d.flac"]}`, id)
		fmt.Fprintf(w, `{"trackId":%d,"manifestMimeType":"application/vnd.tidal.bts","manifest":%q}`, id, base64.StdEncoding.EncodeToString([]byte(manifest)))
	}
}

func (f *slotTidal) saw(path string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.asked {
		if strings.HasPrefix(p, path) {
			n++
		}
	}
	return n
}

func slotServer(t *testing.T, open string, login tidalAuth) (*slotTidal, *Server) {
	t.Helper()
	f := &slotTidal{songs: map[int64]string{}, token: "good", grants: map[string]string{"grant": "renewed"}}
	up := httptest.NewServer(f)
	t.Cleanup(up.Close)
	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("lang=en\nsources=tidal,deezer\nscope="+open+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: t.TempDir(), TidalAPIURL: up.URL, TidalAuthURL: up.URL}, nil)
	t.Cleanup(s.Close)
	if s.shadow == nil {
		s.shadow = newShadowState()
	}
	s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
	if login != (tidalAuth{}) {
		if err := s.tidal.saveRealAuth(login); err != nil {
			t.Fatal(err)
		}
	}
	return f, s
}

// asEngine is a request of Engine's, over the deck's own address and with the bearer it got from the gateway.
func asEngine(s *Server, path, encoding string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("Authorization", "Bearer enginex")
	if encoding != "" {
		r.Header.Set("Accept-Encoding", encoding)
	}
	w := httptest.NewRecorder()
	s.tidal.ServeHTTP(w, r)
	return w
}

// slotOwner is whose track every address of a load gives: "gateway", "tidal", or the status when nobody plays it.
func slotOwner(t *testing.T, s *Server, id int64) string {
	t.Helper()
	base, got := "/v1/tracks/"+strconv.FormatInt(id, 10), ""
	for _, endpoint := range []string{"/playbackinfopostpaywall?playbackmode=STREAM", "/playbackinfopostpaywall/v4?playbackmode=STREAM", "/streamurl", ""} {
		w := asEngine(s, base+endpoint, "")
		var v struct{ Title, Manifest, URL string }
		json.Unmarshal(w.Body.Bytes(), &v)
		raw, _ := base64.StdEncoding.DecodeString(v.Manifest)
		owner := strconv.Itoa(w.Code)
		switch text := v.Title + string(raw) + v.URL; {
		case w.Code != http.StatusOK:
		case strings.Contains(text, "Deezer Song") || strings.Contains(text, "Deck B's Song") || strings.Contains(text, "/v1/stream/"+strconv.FormatInt(id, 10)+"."):
			owner = "gateway"
		case strings.Contains(text, "TIDAL Song") || strings.Contains(text, "media.tidal.example/"+strconv.FormatInt(id, 10)+"."):
			owner = "tidal"
		}
		if refused, _ := strconv.Atoi(got); endpoint == "" && refused >= 400 && refused != http.StatusUnauthorized {
			// The track info carries no refusal (trackInfoWriter): the row as the library has it, or nothing.
			if owner == "tidal" || w.Code != http.StatusOK && w.Code != http.StatusNotFound && w.Code != http.StatusInternalServerError {
				t.Errorf("a refused load (%s) answers its track info with %d %s", got, w.Code, w.Body)
			}
			continue
		}
		if got != "" && owner != got {
			t.Errorf("one load, two owners: %s says %s, before it was %s", endpoint, owner, got)
		}
		got = owner
	}
	return got
}

// #513: a playlist, History, the Prepare list and a search on the deck keep TIDAL's own tracks and the rows of every EngineX service under
// streaming://TIDAL/Track/<number>, and Engine loads them by the number alone whatever service is open. The song on the deck must be the
// row's, and everything the deck asks about the load must agree.
func TestLoadGetsItsRowsSongWhateverServiceIsOpen_513(t *testing.T) {
	const tidalOnly, nobodys = int64(77640617), int64(77640618)
	for _, open := range []string{"tidal", "deezer"} {
		for _, login := range []bool{true, false} {
			for _, c := range []struct {
				name, want, wantSignedOut string
				both                      []string // who listed the number both have, in this order
				id                        int64
			}{
				{name: "the gateway's number, where TIDAL has a song it never listed", want: "gateway", wantSignedOut: "gateway", both: []string{"gateway"}},
				{name: "both listed it, TIDAL last", want: "tidal", wantSignedOut: "gateway", both: []string{"gateway", "tidal"}},
				{name: "both listed it, the gateway last", want: "gateway", wantSignedOut: "gateway", both: []string{"gateway", "tidal", "gateway"}},
				{name: "TIDAL's number", want: "tidal", id: tidalOnly},
				{name: "nobody's number", want: "404", id: nobodys},
			} {
				t.Run(fmt.Sprintf("%s open, login %t, %s", open, login, c.name), func(t *testing.T) {
					f, s := slotServer(t, "tidal", tidalAuth{AccessToken: "good", RefreshToken: "grant", CountryCode: "DE"})
					id := c.id
					for i, who := range c.both {
						if who == "gateway" {
							id = s.tidal.trackItems("", false, []providers.Track{{Provider: "deezer", ID: "7001", Title: "Deezer Song", Artist: "D", DurationMS: 200000}})[0].(map[string]any)["id"].(int64)
							continue
						}
						f.list = fmt.Sprintf(`{"limit":50,"items":[{"type":"track","item":{"id":%d,"title":"TIDAL Song","trackNumber":1,"audioQuality":"LOSSLESS"}}]}`, id)
						if w := asEngine(s, "/v1/playlists/mine/items?limit=50", []string{"", "gzip, deflate"}[i%2]); w.Code != http.StatusOK {
							t.Fatalf("TIDAL's list: %d %s", w.Code, w.Body)
						}
					}
					f.songs[tidalOnly] = "TIDAL Song"
					if len(c.both) > 0 {
						f.songs[id] = "TIDAL Song"
					}
					if err := os.WriteFile(filepath.Join(s.cfg.UIDir, "settings.conf"), []byte("lang=en\nsources=tidal,deezer\nscope="+open+"\n"), 0o600); err != nil || s.scope() != open {
						t.Fatalf("scope %q: %v", s.scope(), err)
					}
					want := c.want
					if !login {
						if err := s.tidal.clearRealAuth(); err != nil {
							t.Fatal(err)
						}
						if want = c.wantSignedOut; want == "" { // as before: TIDAL's own answer with TIDAL open, else the gateway knows no such track
							want = map[string]string{"tidal": "401", "deezer": "404"}[open]
						}
					}
					if got := slotOwner(t, s, id); got != want {
						t.Fatalf("the load got %s, want %s (TIDAL was asked %v)", got, want, f.asked)
					}
					// The deck's own questions about the load follow it: its service and stemmed copy, its title, its file.
					w := httptest.NewRecorder()
					s.tidal.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/enginex/stems/local?id="+strconv.FormatInt(id, 10), nil))
					title := s.tidal.streamedTitle("streaming://TIDAL/Track/" + strconv.FormatInt(id, 10))
					_, provider, _, known := s.tidal.streamedMeta("streaming://TIDAL/Track/" + strconv.FormatInt(id, 10))
					whose := map[bool]string{true: "tidal"}[login]
					if want == "gateway" {
						whose = "own"
					}
					if own := want == "gateway"; own != (w.Header().Get(providerHeader) == "deezer") || w.Header().Get("X-Enginex-Load") != whose ||
						own != (title == "Deezer Song") || own != known || own != (provider == "deezer") {
						t.Errorf("the deck was told: service %q, load %q, title %q, provider %q", w.Header().Get(providerHeader), w.Header().Get("X-Enginex-Load"), title, provider)
					}
				})
			}
		}
	}
}

// A list opened after the load says nothing about the track the deck holds.
func TestListOpenedAfterALoadLeavesTheDeckAlone_513(t *testing.T) {
	f, s := slotServer(t, "tidal", tidalAuth{AccessToken: "good", RefreshToken: "grant"})
	row := providers.Track{Provider: "deezer", ID: "7001", Title: "Deezer Song", Artist: "D", DurationMS: 200000}
	id := s.tidal.addTrack(trackRef{track: row})
	f.songs[id] = "TIDAL Song"
	uri := "streaming://TIDAL/Track/" + strconv.FormatInt(id, 10)
	if got := slotOwner(t, s, id); got != "gateway" {
		t.Fatal(got)
	}
	f.list = fmt.Sprintf(`{"items":[{"id":%d,"title":"TIDAL Song","trackNumber":1,"audioQuality":"LOSSLESS"}]}`, id)
	asEngine(s, "/v1/playlists/mine/items", "")
	if title := s.tidal.streamedTitle(uri); title != "Deezer Song" {
		t.Errorf("the deck holds the Deezer song, now called %q", title)
	}
	s.shadow.streamFiles[uri] = streamTrack{path: "/the/deezer/file.flac"}
	if got := slotOwner(t, s, id); got != "tidal" {
		t.Fatalf("the row TIDAL listed: %s", got)
	}
	if _, kept := s.shadow.streamFiles[uri]; kept || s.tidal.streamedTitle(uri) != "" {
		t.Error("the deck holds TIDAL's song now, and still has the other one's file or title")
	}
	s.tidal.trackItems("", false, []providers.Track{row})
	if title := s.tidal.streamedTitle(uri); title != "" {
		t.Errorf("the deck holds TIDAL's song, now called %q", title)
	}
}

// The numbers of the gateways of two players are not the same. A drive written on the other player has its rows under numbers this gateway
// never gave out, and TIDAL has another song there: the row's own song plays (gateway_range_test.go), never TIDAL's.
func TestLoadOfAnotherPlayersRowIsNotTidalsSong_513(t *testing.T) {
	for _, open := range []string{"deezer", "tidal"} {
		t.Run(open, func(t *testing.T) { loadsAnotherPlayersRow(t, open) })
	}
}

func loadsAnotherPlayersRow(t *testing.T, open string) {
	f, s := slotServer(t, open, tidalAuth{AccessToken: "good", RefreshToken: "grant", CountryCode: "DE"})
	f.songs = map[int64]string{400000001: "TIDAL Song", 400000002: "TIDAL Song", 400000003: "TIDAL Song", 400000004: "TIDAL Song", 400000005: "TIDAL Song"}
	dir := filepath.Join(s.shadow.mediaRoot, "STICK", "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE Track(id INTEGER PRIMARY KEY, uri TEXT, title TEXT, artist TEXT, length INTEGER);
		INSERT INTO Track(uri, title, artist, length) VALUES
			('streaming://TIDAL/Track/400000001', 'Deezer Song', 'D', 200),
			('streaming://TIDAL/Track/400000002', 'TIDAL Song', 'T', 201),
			('streaming://TIDAL/Track/400000003', 'TIDAL Song', 'T', NULL),
			('streaming://TIDAL/Track/400000005', 'TIDAL Song', 'T, under another name since', 300),
			('streaming://TIDAL/Track/400000006', 'Another Deezer Song', 'D', 200)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	owners := map[int64]string{400000001: "gateway", 400000002: "tidal", 400000003: "tidal", 400000004: "tidal"}
	if open == "tidal" {
		owners[400000005] = "tidal" // TIDAL has changed it since: with TIDAL open it still plays, as on a stock deck
	}
	for id, want := range owners {
		if got := slotOwner(t, s, id); got != want {
			t.Errorf("%d: %s, want %s", id, got, want)
		}
	}
	if n := f.saw("/v1/tracks/400000001/"); n != 0 {
		t.Errorf("TIDAL's stream of the other song was asked for %d times", n)
	}
	// TIDAL does not say what it has there: no guess.
	f.mu.Lock()
	f.down = true
	f.mu.Unlock()
	if got := slotOwner(t, s, 400000006); got != map[string]string{"deezer": "502", "tidal": "500"}[open] { // TIDAL's own answer with TIDAL open
		t.Errorf("without an answer from TIDAL: %s", got)
	}
}

// With another service open a refused TIDAL load must not sign Engine out of the slot, which that service uses too (#336 S10, #224), and
// the Engine DJ profile's login, which has no refresh grant, stays as it is until TIDAL is opened.
func TestRefusedTidalLoadSignsNothingOut_513(t *testing.T) {
	const load = "/v1/tracks/77640617/playbackinfopostpaywall?playbackmode=STREAM"
	for _, c := range []struct {
		name  string
		login tidalAuth
		want  int
		kept  bool
	}{
		{"an expired token is renewed", tidalAuth{AccessToken: "old", RefreshToken: "grant"}, http.StatusOK, true},
		{"only the grant is stored", tidalAuth{RefreshToken: "grant"}, http.StatusOK, true},
		{"a revoked grant", tidalAuth{AccessToken: "old", RefreshToken: "revoked"}, http.StatusForbidden, false},
		{"only a revoked grant is stored", tidalAuth{RefreshToken: "revoked"}, http.StatusForbidden, false},
		{"the Engine DJ profile's login has expired", tidalAuth{AccessToken: "profile"}, http.StatusForbidden, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, s := slotServer(t, "deezer", c.login)
			f.songs[77640617] = "TIDAL Song"
			w := asEngine(s, load, "")
			if w.Code != c.want {
				t.Fatalf("%d %s, want %d", w.Code, w.Body, c.want)
			}
			if c.want == http.StatusForbidden && !strings.Contains(w.Body.String(), `"userMessage":"TIDAL needs a new sign-in`) {
				t.Errorf("the deck shows %s", w.Body)
			}
			if s.tidal.hasRealAuth() != c.kept {
				t.Errorf("the login is stored: %t", !c.kept)
			}
			if w := asEngine(s, "/v1/sessions", ""); w.Code != http.StatusOK { // the open service's own session
				t.Errorf("Engine's session: %d", w.Code)
			}
		})
	}
	f, s := slotServer(t, "deezer", tidalAuth{AccessToken: "good", RefreshToken: "grant"})
	if w := asEngine(s, load, ""); w.Code != http.StatusNotFound || f.saw("/v1/tracks/77640617") != 1 {
		t.Errorf("a track TIDAL does not have: %d %s", w.Code, w.Body)
	}
}

// Only tracks count in a list of TIDAL's: albums, artists and videos have numbers of their own. The list reaches Engine as it came.
func TestTidalListIsReadAlong_513(t *testing.T) {
	f, s := slotServer(t, "tidal", tidalAuth{AccessToken: "good", RefreshToken: "grant"})
	var ids []int64
	for i := range 6 {
		ids = append(ids, s.tidal.addTrack(trackRef{track: providers.Track{Provider: "deezer", ID: strconv.Itoa(i + 1), Title: "Deezer Song"}}))
	}
	f.list = fmt.Sprintf(`{"items":[{"id":%d,"title":"An Album","numberOfTracks":9,"audioQuality":"LOSSLESS"},{"id":%d,"name":"An Artist"},
		{"type":"video","item":{"id":%d,"title":"A Video","trackNumber":1,"album":null}},{"uuid":"x","id":"not a number"},{"id":%d,"title":"A Track","trackNumber":2,"audioQuality":"HIGH","album":{"id":%d}}],
		"tracks":{"items":[{"id":%d,"title":"A Hit","trackNumber":1,"audioQuality":"HIGH"},{"id":77640617,"title":"Another","trackNumber":1,"audioQuality":"HIGH"}]}}`,
		ids[0], ids[1], ids[2], ids[3], ids[0], ids[4])
	for _, encoding := range []string{"", "gzip, deflate"} {
		clear(s.tidal.tidalRows)
		w := asEngine(s, "/v1/playlists/mine/items", encoding)
		got := w.Body.Bytes()
		if encoding != "" {
			z, err := gzip.NewReader(bytes.NewReader(got))
			if err != nil {
				t.Fatal(err)
			}
			got, _ = io.ReadAll(z)
		}
		if string(got) != f.list {
			t.Errorf("%q: the list was changed", encoding)
		}
		for i, id := range ids {
			if _, own := s.tidal.ownRow(id); own != (i != 3 && i != 4) {
				t.Errorf("%q: row %d is the gateway's: %t", encoding, i, own)
			}
		}
		if len(s.tidal.tidalRows) != 2 {
			t.Errorf("%q: %d numbers kept", encoding, len(s.tidal.tidalRows))
		}
	}
	// A list too long to read along, or one cut short, still passes.
	big := &listReader{ReadCloser: io.NopCloser(bytes.NewReader(make([]byte, maxListBytes+100))), done: func([]byte) { t.Error("read") }}
	if n, err := io.Copy(io.Discard, big); n != maxListBytes+100 || err != nil || big.seen != nil {
		t.Errorf("%d %v", n, err)
	}
	s.tidal.markTidalRows([]byte(`{"items":[`), false)
	s.tidal.markTidalRows([]byte("\x1f\x8b"), true)
}
