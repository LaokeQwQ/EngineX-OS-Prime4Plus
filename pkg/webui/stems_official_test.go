package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func TestOfficialTrackID_513(t *testing.T) {
	for uri, want := range map[string]string{
		"streaming://TIDAL/Track/77640617":         "tidal-77640617",
		"streaming://AppleMusic/Track/1440818588":  "applemusic-1440818588",
		"streaming://AppleMusic/Track/i.AbC123":    "applemusic-i.AbC123",
		"streaming://Amazon Music/Track/B08XYZ":    "amazonmusic-B08XYZ",
		"streaming://Amazon%20Music/Track/B08XYZ":  "amazonmusic-B08XYZ",
		"streaming://SoundCloud/Track/5":           "soundcloud-5",
		"streaming://TIDAL/Track/":                 "",
		"streaming://TIDAL/Track/../../etc/passwd": "",
		"streaming://TIDAL/Album/5":                "",
		"file:///media/USB/a.mp3":                  "",
		"":                                         "",
	} {
		if got, ok := officialTrackID(uri); got != want || ok != (want != "") {
			t.Errorf("%q -> %q %v, want %q", uri, got, ok, want)
		}
	}
	for s, want := range map[string]int64{"3:45": 225000, "1:02:03": 3723000, "200": 200000, "": 0, "--:--": 0, "-1:00": 0} {
		if got := rowLengthMS(s); got != want {
			t.Errorf("length %q = %d, want %d", s, got, want)
		}
	}
}

// An official row takes a gateway id of its own, its audio comes from a service the DJ is signed in to, and loading the official
// track finds the stemmed copy again. The same number at another service, or as a gateway row, is another track.
func TestOfficialStreamingRowGetsStemsFromASignedInService_513(t *testing.T) {
	var flac bytes.Buffer
	if err := testaudio.FLAC(&flac, testaudio.Song(4)); err != nil {
		t.Fatal(err)
	}
	var searched, downloaded []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/catalog/us/search":
			searched = append(searched, r.URL.Query().Get("term"))
			w.Write([]byte(`{"results":{"songs":{"data":[
				{"id":"33","type":"songs","attributes":{"name":"Song (Live)","artistName":"A","durationInMillis":200500}},
				{"id":"34","type":"songs","attributes":{"name":"Song","artistName":"A","durationInMillis":200500}}]}}}`))
		case "/v1/download":
			var body bytes.Buffer
			body.ReadFrom(r.Body)
			downloaded = append(downloaded, body.String()+r.URL.RawQuery)
			w.Write([]byte(`{"file":"/audio"}`))
		case "/audio":
			w.Write(flac.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	am := &providers.AppleMusic{BaseURL: srv.URL, HelperURL: srv.URL, OwnerPath: filepath.Join(dir, "owner.json")}
	if err := providers.SaveJSON(am.OwnerPath, providers.AppleMusicOwner{DevToken: "fixture", Storefront: "us"}); err != nil {
		t.Fatal(err)
	}
	if err := am.Load(); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}, NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}}))
	defer s.Close()
	s.jobs.applemusic = func() *providers.AppleMusic { return am }
	get := func(path string, q url.Values) (int, map[string]any) {
		w := httptest.NewRecorder()
		s.tidal.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?"+q.Encode(), nil))
		var v map[string]any
		json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v
	}
	ask := func(uri, title, artist, length string) (int, string) {
		code, v := get("/v1/enginex/stems/official", url.Values{"uri": {uri}, "title": {title}, "artist": {artist}, "length": {length}})
		id, _ := v["id"].(float64)
		return code, strconv.FormatInt(int64(id), 10)
	}
	const tidal = "streaming://TIDAL/Track/77640617"
	code, id := ask(tidal, "Song", "A", "3:20")
	if code != http.StatusOK || id == "0" {
		t.Fatalf("official row not taken: %d %s", code, id)
	}
	if _, again := ask(tidal, "Song", "A", "3:20"); again != id {
		t.Fatalf("a second tap got another id: %s, %s", id, again)
	}
	if code, _ := get("/v1/enginex/stems/local", url.Values{"uri": {tidal}}); code != http.StatusNotFound {
		t.Fatalf("a copy before any Stems: %d", code)
	}
	code, v := get("/v1/enginex/stems/source", url.Values{"id": {id}})
	path, _ := v["path"].(string)
	if code != http.StatusOK || filepath.Base(path) != "A - Song.flac" {
		t.Fatalf("no file for the official track: %d %v", code, v)
	}
	if len(searched) != 1 || len(downloaded) != 1 || !strings.Contains(downloaded[0], "34") || strings.Contains(downloaded[0], "33") {
		t.Fatalf("matched %v, downloaded %v; want song 34 once", searched, downloaded)
	}
	if _, err := os.Stat(filepath.Join(dir, "official-tidal-77640617.flac")); err != nil {
		t.Fatalf("the match is not kept under the official track's name: %v", err)
	}
	if code, v := get("/v1/enginex/stems/local", url.Values{"uri": {tidal}}); code != http.StatusOK || v["path"] != path {
		t.Fatalf("loading the official track does not find its copy: %d %v", code, v)
	}
	for _, other := range []string{"streaming://AppleMusic/Track/77640617", "streaming://TIDAL/Track/7764061", "file:///x"} {
		if code, _ := get("/v1/enginex/stems/local", url.Values{"uri": {other}}); code != http.StatusNotFound {
			t.Errorf("%s got the copy of another track", other)
		}
	}
	// Another version or length is not the same recording: no file instead of a wrong one.
	for i, c := range [][3]string{{"Song (Extended Mix)", "A", "6:40"}, {"Song", "A", "4:10"}, {"Song", "Somebody Else", "3:20"}} {
		_, id := ask("streaming://TIDAL/Track/9"+strconv.Itoa(i), c[0], c[1], c[2])
		if code, v := get("/v1/enginex/stems/source", url.Values{"id": {id}}); code == http.StatusOK {
			t.Errorf("%v was given %v", c, v)
		}
	}
	// Apple Music's own number needs no search: the DJ's helper plays that very track.
	searched, downloaded = nil, nil
	_, id = ask("streaming://AppleMusic/Track/55", "Anything", "B", "3:20")
	if code, _ := get("/v1/enginex/stems/source", url.Values{"id": {id}}); code != http.StatusOK || len(searched) != 0 || len(downloaded) != 1 || !strings.Contains(downloaded[0], "55") {
		t.Fatalf("the same service was not used by id: %d %v %v", code, searched, downloaded)
	}
	for _, bad := range [][2]string{{"", "Song"}, {"file:///x", "Song"}, {tidal, ""}} {
		if code, _ := ask(bad[0], bad[1], "A", "3:20"); code != http.StatusBadRequest {
			t.Errorf("%v accepted: %d", bad, code)
		}
	}
}

// With no service signed in the answer is an error the row can show, and nothing is fetched.
func TestOfficialStreamingRowWithoutAService_513(t *testing.T) {
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer j.Close()
	_, dl, err := j.acquire(context.Background(), "", providers.Track{Provider: officialProvider, ID: "tidal-5", Title: "Song", Artist: "A", DurationMS: 200000}, false, nil)
	if err == nil || dl != nil || !strings.Contains(err.Error(), "Settings > Services") {
		t.Fatalf("got %+v, %v", dl, err)
	}
}
