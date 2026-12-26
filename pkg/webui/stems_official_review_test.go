package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// officialRowID taps Stems on a row of Engine's own services and returns the gateway id it gets.
func officialRowID(t *testing.T, s *Server, uri string) string {
	t.Helper()
	w := httptest.NewRecorder()
	q := url.Values{"uri": {uri}, "title": {"Song"}, "artist": {"A"}, "length": {"3:20"}}
	s.tidal.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/enginex/stems/official?"+q.Encode(), nil))
	var v struct{ ID int64 }
	if json.Unmarshal(w.Body.Bytes(), &v) != nil || v.ID == 0 {
		t.Fatalf("official row not taken: %d %s", w.Code, w.Body)
	}
	return strconv.FormatInt(v.ID, 10)
}

// #513: an official row's Stems join the Stems list the DJ sees (and drops rows onto), not a list of a service no screen shows.
func TestOfficialStemsJoinTheShownStemsList_513(t *testing.T) {
	_, s, _ := tidalStems(t, true)
	id := officialRowID(t, s, "streaming://AppleMusic/Track/1440818588")
	w := httptest.NewRecorder()
	s.tidal.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/enginex/stems/source?id="+id, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("no file: %d %s", w.Code, w.Body)
	}
	if list := s.stemmed(s.scope()); len(list) != 1 || list[0].Track.ID != "applemusic-1440818588" {
		t.Fatalf("the Stems list of %q holds %+v; official list %+v", s.scope(), list, s.stemmed(officialProvider))
	}
}

// #513: an official row played from the Stems list after its cache file is gone says what the file really is.
func TestOfficialRowDeclaresTheCodecItServes_513(t *testing.T) {
	f, s, _ := tidalStems(t, true)
	f.codecs, f.media = "mp4a.40.2", "/mp4"
	id := officialRowID(t, s, "streaming://TIDAL/Track/6")
	w := httptest.NewRecorder()
	s.tidal.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/tracks/"+id+"/playbackinfopostpaywall", nil))
	var v struct{ Manifest string }
	if json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	raw, _ := base64.StdEncoding.DecodeString(v.Manifest)
	var m struct{ MimeType, Codecs string }
	if json.Unmarshal(raw, &m) != nil || m.MimeType != "audio/mp4" || m.Codecs == "flac" {
		t.Fatalf("an AAC file is declared as %s", raw)
	}
}

// #513: another service's recording is the track only within two seconds of the row's length.
func TestOfficialMatchStaysWithinTwoSeconds_513(t *testing.T) {
	_, s, _ := tidalStems(t, true)
	// The fake's "Song" by A lasts 201 s.
	for length, want := range map[int64]bool{199000: true, 203000: true, 197000: false, 205000: false} {
		_, dl, err := s.jobs.acquire(context.Background(), "", providers.Track{Provider: officialProvider,
			ID: "applemusic-" + strconv.FormatInt(length, 10), Title: "Song", Artist: "A", DurationMS: length}, false, nil)
		if (err == nil) != want {
			t.Errorf("row of %d ms: %+v %v, want match %v", length, dl, err, want)
		}
	}
}

// #513: an address in TIDAL's manifest is fetched only when it is an https address on the internet, never the deck or the LAN.
func TestOfficialTidalManifestNeverReachesTheDeckOrLAN_513(t *testing.T) {
	_, s, _ := tidalStems(t, true)
	var mu sync.Mutex
	var address string
	var asked []string
	answer := func(code int, body []byte) *http.Response {
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
	}
	s.cfg.TidalAPIURL = "" // TIDAL's real address
	s.cfg.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		manifest, _ := json.Marshal(map[string]any{"codecs": "flac", "encryptionType": "NONE", "urls": []string{address}})
		b, _ := json.Marshal(map[string]any{"assetPresentation": "FULL", "manifestMimeType": "application/vnd.tidal.bts", "manifest": base64.StdEncoding.EncodeToString(manifest)})
		return answer(http.StatusOK, b), nil
	})}
	s.jobs.p.Deemix.Media = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, r.URL.String())
		return answer(http.StatusNotFound, nil), nil
	})}
	save := func(a string) []string {
		address, asked = a, nil
		s.tidal.tidalSave(context.Background(), s.jobs.p.Deemix, "official-tidal-5", "5")
		return slices.Clone(asked)
	}
	for _, a := range []string{
		"http://127.0.0.1:8080/api/x", "https://127.0.0.1/x", "https://[::1]/x", "https://0.0.0.0/x", "https://192.168.1.1/x",
		"https://10.0.0.2/x", "https://169.254.1.1/x", "https://localhost/x", "https://localhost./x", "https://router/x",
		"https://deck.local/x", "https://127.1/x", "http://cdn.audio.tidal.com/x",
	} {
		if got := save(a); len(got) != 0 {
			t.Errorf("%s was fetched: %v", a, got)
		}
	}
	const cdn = "https://sp-pr-cf.audio.tidal.com/x.flac?token=1"
	if got := save(cdn); len(got) == 0 || !strings.HasPrefix(got[0], cdn) {
		t.Errorf("TIDAL's own media address was not fetched: %v", got)
	}
}
