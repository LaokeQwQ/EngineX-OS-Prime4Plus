package webui

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// tapStems is a Stems tap on a row: the UI asks for the row's gateway id, then for the file.
func tapStems(s *Server, uri, title, artist, length string) (id int64, status int, path string) {
	get := func(target string) (int, []byte) {
		w := httptest.NewRecorder()
		s.tidal.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		return w.Code, w.Body.Bytes()
	}
	status, body := get("/v1/enginex/stems/official?" + url.Values{"uri": {uri}, "title": {title}, "artist": {artist}, "length": {length}}.Encode())
	var row struct{ ID int64 }
	json.Unmarshal(body, &row)
	if status != http.StatusOK {
		return 0, status, ""
	}
	status, body = get("/v1/enginex/stems/source?id=" + strconv.FormatInt(row.ID, 10))
	var file struct{ Path string }
	json.Unmarshal(body, &file)
	return row.ID, status, file.Path
}

// #513: a playlist, History, the Prepare list or a search on the deck shows a TIDAL track of the DJ's own account and a row of an EngineX
// service alike, as streaming://TIDAL/Track/<number>, whatever service is open. The gateway tells them apart, never by the number alone.
func TestRowOfTheTidalSlotIsToldApart_513(t *testing.T) {
	for _, scope := range []string{"tidal", "deezer"} {
		t.Run(scope, func(t *testing.T) {
			f, s, dir := tidalStems(t, true)
			if err := os.WriteFile(filepath.Join(s.cfg.UIDir, "settings.conf"), []byte("sources=tidal,deezer\nscope="+scope+"\n"), 0o600); err != nil || s.scope() != scope {
				t.Fatalf("scope %q: %v", s.scope(), err)
			}
			f.songs = map[string]string{
				"/v1/tracks/77640617": `{"id":77640617,"title":"Song","duration":200,"artists":[{"name":"A"}]}`,
				"/v1/tracks/77640618": `{"id":77640618,"title":"Night","version":"Extended Mix","duration":200,"artists":[{"name":"A"},{"name":"B"}]}`,
			}
			// The DJ's own TIDAL track: from TIDAL, by its number.
			_, status, file := tapStems(s, "streaming://TIDAL/Track/77640617", "Song", "A", "3:20")
			if status != http.StatusOK || filepath.Base(file) != "A - Song.flac" {
				t.Fatalf("the DJ's TIDAL track: %d %q %v", status, file, f.calls)
			}
			if _, err := os.Stat(filepath.Join(dir, "official-tidal-77640617.flac")); err != nil {
				t.Fatal(err)
			}
			for _, title := range []string{"Night", "Night (Extended Mix)"} { // with or without the version, as the list shows it
				if id, status, _ := tapStems(s, "streaming://TIDAL/Track/77640618", title, "A, B", "3:20"); status != http.StatusOK || s.tidal.tracks[id].track.ID != "tidal-77640618" {
					t.Errorf("%q: %d %+v", title, status, s.tidal.tracks[id])
				}
			}
			// A Deezer row the gateway gave out, although TIDAL has another song by that number, and one the DJ renamed.
			own := s.tidal.addTrack(trackRef{track: providers.Track{Provider: "deezer", ID: "7001", Title: "Deezer Song", Artist: "D", DurationMS: 200000}})
			number := strconv.FormatInt(own, 10)
			f.songs["/v1/tracks/"+number] = `{"id":` + number + `,"title":"Another","duration":200,"artists":[{"name":"X"}]}`
			f.calls = nil
			for _, title := range []string{"Deezer Song", "My name for it"} {
				if id, _, _ := tapStems(s, "streaming://TIDAL/Track/"+number, title, "D", "3:20"); id != own {
					t.Errorf("%q became %+v", title, s.tidal.tracks[id])
				}
			}
			for _, c := range f.calls {
				if strings.HasPrefix(c, "/v1/tracks/"+number+"/") {
					t.Errorf("TIDAL's other song was asked for: %s", c)
				}
			}
			// A row the gateway forgot, while TIDAL has another song by its number: refused, nothing is fetched.
			f.songs["/v1/tracks/900"] = `{"id":900,"title":"Another","duration":200,"artists":[{"name":"X"}]}`
			f.calls = nil
			if id, status, _ := tapStems(s, "streaming://TIDAL/Track/900", "Forgotten", "D", "3:20"); status != http.StatusNotFound || id != 0 {
				t.Errorf("a forgotten row: %d %d", id, status)
			}
			if _, status, _ := tapStems(s, "streaming://TIDAL/Track/900", "Another", "X", "4:20"); status != http.StatusNotFound {
				t.Errorf("same title, another length: %d", status)
			}
			if len(f.calls) != 2 {
				t.Errorf("asked %v", f.calls)
			}
		})
	}
}

// #513: when TIDAL does not answer nothing is guessed, and without a TIDAL login nothing is asked by number.
func TestRowOfTheTidalSlotWithoutAnAnswer_513(t *testing.T) {
	f, s, _ := tidalStems(t, true)
	f.songs = map[string]string{"/v1/tracks/5": `not json`}
	if _, status, _ := tapStems(s, "streaming://TIDAL/Track/5", "Song", "A", "3:20"); status != http.StatusBadGateway {
		t.Errorf("no answer of TIDAL: %d", status)
	}
	f, s, dir := tidalStems(t, false)
	own := s.tidal.addTrack(trackRef{track: providers.Track{Provider: "deezer", ID: "7001", Title: "Deezer Song", Artist: "D", DurationMS: 200000}})
	if id, _, _ := tapStems(s, "streaming://TIDAL/Track/"+strconv.FormatInt(own, 10), "My name for it", "D", "3:20"); id != own {
		t.Errorf("the gateway's own row became %+v", s.tidal.tracks[id])
	}
	if id, _, _ := tapStems(s, "streaming://TIDAL/Track/77640617", "Song", "A", "3:20"); s.tidal.tracks[id].track.ID != "tidal-77640617" {
		t.Errorf("a track of Engine's TIDAL library became %+v", s.tidal.tracks[id])
	}
	if left, _ := os.ReadDir(dir); len(f.calls) != 0 || len(left) != 0 {
		t.Errorf("without a login: %v %v", f.calls, left)
	}
}

// #513, seen in the real Engine: a playlist on a stick, Deezer open, Stems made of its TIDAL track, and loading it said "Track not found".
// It loads from TIDAL, before its Stems and after (tidal_slot_test.go has every other case).
func TestToldTidalTrackLoadsWhileAnotherServiceIsOpen_513(t *testing.T) {
	f, s, _ := tidalStems(t, true)
	if err := os.WriteFile(filepath.Join(s.cfg.UIDir, "settings.conf"), []byte("sources=tidal,deezer\nscope=deezer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.songs = map[string]string{"/v1/tracks/77640617": `{"id":77640617,"title":"Song","duration":200,"artists":[{"name":"A"}]}`}
	engine := func(path string) *httptest.ResponseRecorder { // as Engine asks, over the deck's own address
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = "127.0.0.1:40000"
		w := httptest.NewRecorder()
		s.tidal.ServeHTTP(w, r)
		return w
	}
	const load = "/v1/tracks/77640617/playbackinfopostpaywall?playbackmode=STREAM&assetpresentation=FULL&audioquality=HIGH"
	var track struct {
		ID    int64
		Title string
	}
	loads := func(when string) {
		t.Helper()
		if w := engine("/v1/tracks/77640617"); json.Unmarshal(w.Body.Bytes(), &track) != nil || track.ID != 77640617 || track.Title != "Song" {
			t.Fatalf("%s: the track Engine asked for: %d %s", when, w.Code, w.Body)
		}
		var info struct{ Manifest string }
		w := engine(load)
		json.Unmarshal(w.Body.Bytes(), &info)
		raw, _ := base64.StdEncoding.DecodeString(info.Manifest)
		var m struct{ URLs []string }
		if json.Unmarshal(raw, &m) != nil || len(m.URLs) != 1 || m.URLs[0] != f.url+"/flac" {
			t.Fatalf("%s: the load: %d %s %s", when, w.Code, w.Body, raw)
		}
	}
	loads("without Stems")
	if _, status, _ := tapStems(s, "streaming://TIDAL/Track/77640617", "Song", "A", "3:20"); status != http.StatusOK {
		t.Fatalf("no Stems source: %d", status)
	}
	loads("with Stems")
	// The deck still finds the stemmed copy by the track's address, not as a row of the gateway's.
	if w := engine("/v1/enginex/stems/local?id=77640617"); w.Code != http.StatusNotFound || w.Header().Get(providerHeader) != "" {
		t.Errorf("named as a gateway row: %d %q", w.Code, w.Header().Get(providerHeader))
	}
	// A row of the gateway's own keeps its number.
	own := s.tidal.addTrack(trackRef{track: providers.Track{Provider: "deezer", ID: "7001", Title: "Deezer Song", Artist: "D", DurationMS: 200000}})
	s.tidal.addTrack(trackRef{track: providers.Track{Provider: officialProvider, ID: "tidal-" + strconv.FormatInt(own, 10), Title: "Another", Artist: "X"}})
	if w := engine("/v1/tracks/" + strconv.FormatInt(own, 10)); json.Unmarshal(w.Body.Bytes(), &track) != nil || track.Title != "Deezer Song" {
		t.Errorf("the gateway's own row: %s", w.Body)
	}
}
