package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// fakeTidal is TIDAL's API, its token issuer and its media host in one server.
type fakeTidal struct {
	mu       sync.Mutex
	calls    []string // "path?query auth"
	token    string   // the access token that is still good
	mime     string
	encrypt  string
	presents string
	codecs   string
	media    string // path of the audio
	url      string
	flac     []byte
	songs    map[string]string // "/v1/tracks/<number>" -> the track
}

func (f *fakeTidal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
	switch {
	case r.URL.Path == "/v1/oauth2/token":
		f.token = "renewed"
		fmt.Fprint(w, `{"access_token":"renewed","refresh_token":"grant-2","expires_in":3600}`)
	case r.URL.Path == "/flac":
		http.ServeContent(w, r, "a.flac", time.Time{}, bytes.NewReader(f.flac))
	case r.URL.Path == "/mp4":
		w.Write([]byte("\x00\x00\x00\x18ftypmp42 audio"))
	case r.Header.Get("Authorization") != "Bearer "+f.token:
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"status":401,"subStatus":11003}`)
	case r.URL.Path == "/v1/search":
		fmt.Fprint(w, `{"tracks":{"items":[
			{"id":70,"title":"Song","version":"Extended Mix","duration":200,"artists":[{"name":"A"}]},
			{"id":71,"title":"Song","version":null,"duration":201,"artists":[{"name":"A"},{"name":"B"}]}]}}`)
	case strings.HasSuffix(r.URL.Path, "/playbackinfopostpaywall"):
		manifest, _ := json.Marshal(map[string]any{"mimeType": "audio/flac", "codecs": f.codecs, "encryptionType": f.encrypt, "urls": []string{f.url + f.media}})
		json.NewEncoder(w).Encode(map[string]any{"assetPresentation": f.presents, "manifestMimeType": f.mime, "manifest": base64.StdEncoding.EncodeToString(manifest)})
	case f.songs[r.URL.Path] != "":
		fmt.Fprint(w, f.songs[r.URL.Path])
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func tidalStems(t *testing.T, signedIn bool) (*fakeTidal, *Server, string) {
	t.Helper()
	var flac bytes.Buffer
	if err := testaudio.FLAC(&flac, testaudio.Song(4)); err != nil {
		t.Fatal(err)
	}
	f := &fakeTidal{token: "good", mime: "application/vnd.tidal.bts", encrypt: "NONE", presents: "FULL", codecs: "flac", media: "/flac", flac: flac.Bytes()}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	dir := t.TempDir()
	s := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir(), TidalAPIURL: srv.URL, TidalAuthURL: srv.URL, SoundCloudURL: srv.URL},
		NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}}))
	t.Cleanup(s.Close)
	if signedIn {
		if err := s.tidal.saveRealAuth(tidalAuth{AccessToken: "good", RefreshToken: "grant-1", CountryCode: "DE"}); err != nil {
			t.Fatal(err)
		}
	}
	return f, s, dir
}

func (f *fakeTidal) stems(s *Server, id string) (*deemixclient.Download, error) {
	_, dl, err := s.jobs.acquire(context.Background(), "", providers.Track{Provider: officialProvider, ID: id, Title: "Song", Artist: "A", DurationMS: 200000}, false, nil)
	return dl, err
}

// #513: a DJ whose only sign-in is TIDAL on the deck gets the audio from TIDAL itself, by the track's own number.
func TestOfficialTidalRowUsesTidalsOwnStream_513(t *testing.T) {
	f, s, dir := tidalStems(t, true)
	dl, err := f.stems(s, "tidal-77640617")
	if err != nil {
		t.Fatal(err)
	}
	if dl.Path != filepath.Join(dir, "official-tidal-77640617.flac") {
		t.Fatalf("saved as %s", dl.Path)
	}
	if got, _ := os.ReadFile(dl.Path); len(got) < len(f.flac)/2 {
		t.Fatalf("%d bytes saved of %d", len(got), len(f.flac))
	}
	if !strings.HasPrefix(f.calls[0], "/v1/tracks/77640617/playbackinfopostpaywall?") || !strings.HasSuffix(f.calls[0], " Bearer good") ||
		!strings.Contains(f.calls[0], "playbackmode=STREAM") || !strings.Contains(f.calls[0], "audioquality=LOSSLESS") || !strings.Contains(f.calls[0], "sessionid=") || !strings.Contains(f.calls[0], "countryCode=DE") {
		t.Fatalf("asked %q", f.calls[0])
	}
	for _, c := range f.calls[1:] {
		if !strings.HasPrefix(c, "/flac ") || strings.Contains(c, "Bearer") {
			t.Fatalf("the media host got %q", c) // the login goes to TIDAL's API only, and nothing is searched
		}
	}
	// A second tap uses the file.
	n := len(f.calls)
	if _, err := f.stems(s, "tidal-77640617"); err != nil || len(f.calls) != n {
		t.Fatalf("fetched again: %v %v", err, f.calls[n:])
	}
	// AAC, and the quality and session Engine itself last asked with.
	req := httptest.NewRequest(http.MethodGet, "/v1/tracks/5/playbackinfopostpaywall?playbackmode=STREAM&audioquality=HIGH&sessionid=engine", nil)
	s.tidal.notePlay(req, req.URL.Path)
	req = httptest.NewRequest(http.MethodGet, "/v1/tracks/5/playbackinfopostpaywall/v4?playbackmode=OFFLINE&audioquality=LOW", nil)
	s.tidal.notePlay(req, req.URL.Path)
	f.codecs, f.media = "mp4a.40.2", "/mp4"
	if dl, err = f.stems(s, "tidal-6"); err != nil || filepath.Base(dl.Path) != "official-tidal-6.mp4" {
		t.Fatalf("AAC: %+v %v", dl, err)
	}
	if c := f.calls[n]; !strings.Contains(c, "audioquality=HIGH") || !strings.Contains(c, "sessionid=engine") || !strings.Contains(c, "assetpresentation=FULL") || !strings.Contains(c, "playbackmode=STREAM") {
		t.Fatalf("asked %q", c)
	}
}

func TestOfficialTidalRenewsAnExpiredLoginOnce_513(t *testing.T) {
	f, s, _ := tidalStems(t, true)
	f.token = "other"
	if _, err := f.stems(s, "tidal-5"); err != nil {
		t.Fatal(err)
	}
	if a := s.tidal.realAuth(); a.AccessToken != "renewed" || a.RefreshToken != "grant-2" {
		t.Fatalf("the renewed login is not stored: %+v", a)
	}
	if n := len(slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool { return !strings.HasPrefix(c, "/v1/oauth2/token") })); n != 1 {
		t.Fatalf("%d renewals", n)
	}
}

// An encrypted stream, a preview and a stream that is not a plain file are left alone: nothing of them is fetched.
func TestOfficialTidalLeavesProtectedStreamsAlone_513(t *testing.T) {
	for name, set := range map[string]func(*fakeTidal){
		"encrypted": func(f *fakeTidal) { f.encrypt = "CENC_CENC" },
		"old AES":   func(f *fakeTidal) { f.encrypt = "OLD_AES" },
		"preview":   func(f *fakeTidal) { f.presents = "PREVIEW" },
		"DASH":      func(f *fakeTidal) { f.mime = "application/dash+xml" },
	} {
		f, s, dir := tidalStems(t, true)
		set(f)
		dl, err := f.stems(s, "tidal-5")
		if err == nil || !strings.Contains(err.Error(), "Settings > Services") {
			t.Errorf("%s: %+v %v", name, dl, err)
		}
		// The deck's notice names the real reason by these words (scStemStream in build_packs.py).
		if says := err != nil && strings.Contains(err.Error(), "TIDAL sends this track encrypted"); says != (f.encrypt != "NONE") {
			t.Errorf("%s: %v", name, err)
		}
		if len(f.calls) != 1 {
			t.Errorf("%s: %v", name, f.calls)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("%s left %v", name, left)
		}
	}
	f, s, _ := tidalStems(t, false)
	if _, err := f.stems(s, "tidal-5"); err == nil || len(f.calls) != 0 {
		t.Errorf("without a TIDAL login: %v %v", err, f.calls)
	}
}

// A row of a service that hands no audio over (Apple Music) is found on TIDAL, in the same version.
func TestOfficialAppleMusicRowIsFoundOnTidal_513(t *testing.T) {
	f, s, dir := tidalStems(t, true)
	dl, err := f.stems(s, "applemusic-1440818588")
	if err != nil {
		t.Fatal(err)
	}
	if dl.Path != filepath.Join(dir, "official-applemusic-1440818588.flac") {
		t.Fatalf("saved as %s", dl.Path)
	}
	if !strings.HasPrefix(f.calls[0], "/v1/search?") || !strings.Contains(f.calls[0], "countryCode=DE") || !strings.HasPrefix(f.calls[1], "/v1/tracks/71/") {
		t.Fatalf("asked %v", f.calls)
	}
}

// SoundCloud's public tracks play without a login, so an official SoundCloud row needs none either; a Go+ preview is no file.
func TestOfficialSoundCloudRowNeedsNoSignIn_513(t *testing.T) {
	_, s, dir := tidalStems(t, false)
	const id = "0123456789abcdefABCDEF0123456789"
	policy := "ALLOW"
	flac := new(bytes.Buffer)
	if err := testaudio.FLAC(flac, testaudio.Song(4)); err != nil {
		t.Fatal(err)
	}
	var sc *httptest.Server
	sc = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			fmt.Fprint(w, `<script src="`+sc.URL+`/assets/app.js"></script>`)
		case r.URL.Path == "/assets/app.js":
			fmt.Fprint(w, `client_id:"`+id+`"`)
		case r.URL.Path == "/audio":
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(flac.Bytes()))
		case r.URL.Query().Get("client_id") != id:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/tracks/5":
			fmt.Fprintf(w, `{"id":5,"policy":%q,"downloadable":true,"has_downloads_left":true,"media":{"transcodings":[
				{"url":"%s/stream","format":{"protocol":"progressive","mime_type":"audio/mpeg"}}]}}`, policy, sc.URL)
		case r.URL.Path == "/tracks/5/download":
			fmt.Fprintf(w, `{"redirectUri":"%s/audio"}`, sc.URL)
		case r.URL.Path == "/stream":
			fmt.Fprintf(w, `{"url":"%s/audio"}`, sc.URL)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer sc.Close()
	s.cfg.SoundCloudURL = sc.URL
	policy = "SNIP"
	if dl, err := (&fakeTidal{}).stems(s, "soundcloud-5"); err == nil {
		t.Fatalf("a preview became %+v", dl)
	}
	policy = "ALLOW"
	dl, err := (&fakeTidal{}).stems(s, "soundcloud-5")
	if err != nil || dl.Path != filepath.Join(dir, "official-soundcloud-5.flac") {
		t.Fatalf("%+v %v", dl, err)
	}
}
