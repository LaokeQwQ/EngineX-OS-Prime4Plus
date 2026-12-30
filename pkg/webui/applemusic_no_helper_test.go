package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// beatportWithSong is a Beatport login whose catalogue has one recording, already on the unit as beatport-12.flac.
func beatportWithSong(t *testing.T, dir, isrc string, asked *atomic.Int32) *providers.Beatport {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/catalog/search/" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		asked.Add(1)
		fmt.Fprintf(w, `{"tracks":[{"id":12,"name":"Song","artists":[{"name":"A"}],"length_ms":200000,"isrc":%q}]}`, isrc)
	}))
	t.Cleanup(srv.Close)
	writeTestFLAC(t, filepath.Join(dir, "beatport-12.flac"))
	b := &providers.Beatport{BaseURL: srv.URL}
	if err := b.SetToken(providers.BeatportToken{Access: "fixture"}); err != nil {
		t.Fatal(err)
	}
	return b
}

// #323: Apple Music (EngineX) played nothing without a download helper, which EngineX does not come with, and the first generation's Engine has no
// Apple Music of its own. Its tracks go the way of Spotify's now: the same recording from another service the owner is signed in to.
func TestAppleMusicWithoutHelperTakesAnotherService(t *testing.T) {
	track := providers.Track{ID: "34", Provider: "applemusic", Title: "Song", Artist: "A", ISRC: "FIXTURE", DurationMS: 200000}
	dir := t.TempDir()
	j := NewJobs(Pipeline{Deemix: &deemixclient.Client{DownloadDir: dir}, Catalog: noCatalog{}})
	defer j.Close()
	j.applemusic = func() *providers.AppleMusic { return &providers.AppleMusic{} }

	if _, _, err := j.acquire(context.Background(), "s", track, false, nil); err == nil || !strings.Contains(err.Error(), "sign in to Deezer") || !strings.Contains(err.Error(), "请在 设置") {
		t.Fatalf("nobody is signed in anywhere: the DJ has to be told what to do, got %v", err)
	}
	var asked atomic.Int32
	b := beatportWithSong(t, dir, "FIXTURE", &asked)
	j.beatport = func() *providers.Beatport { return b }
	got, dl, err := j.acquire(context.Background(), "s", track, false, nil)
	if err != nil || got.ID != "34" || got.Provider != "applemusic" || filepath.Base(dl.Path) != "applemusic-34.flac" || asked.Load() == 0 {
		t.Fatalf("%+v %+v %v", got, dl, err)
	}
	before := asked.Load()
	if _, dl, err = j.acquire(context.Background(), "s", track, false, nil); err != nil || filepath.Base(dl.Path) != "applemusic-34.flac" || asked.Load() != before {
		t.Fatalf("the second load asks again: %+v %v", dl, err)
	}

	// Another recording of the same name is not the track.
	other := t.TempDir()
	j2 := NewJobs(Pipeline{Deemix: &deemixclient.Client{DownloadDir: other}, Catalog: noCatalog{}})
	defer j2.Close()
	live := beatportWithSong(t, other, "ANOTHER", &asked)
	j2.beatport = func() *providers.Beatport { return live }
	if _, dl, err := j2.acquire(context.Background(), "s", track, false, nil); err == nil {
		t.Fatalf("took another recording: %+v", dl)
	}

	// With a helper nothing else is asked, also when the helper is away.
	away := &providers.AppleMusic{HelperURL: "http://127.0.0.1:1"}
	j3 := NewJobs(Pipeline{Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}, Catalog: noCatalog{}})
	defer j3.Close()
	j3.applemusic = func() *providers.AppleMusic { return away }
	j3.beatport = func() *providers.Beatport { t.Error("a helper is set up, and Beatport was asked"); return nil }
	if _, _, err := j3.acquire(context.Background(), "s", track, false, nil); err == nil || strings.Contains(err.Error(), "sign in to Deezer") {
		t.Fatalf("helper away: %v", err)
	}
}

// The same from the deck's side: the answer to a load comes at once under a name that says nothing about the format (#269), and the sound follows.
func TestAppleMusicLoadWithoutHelper(t *testing.T) {
	dir := t.TempDir()
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir}})
	t.Cleanup(j.Close)
	s := New(Config{AccessToken: "fixture-console", UIDir: t.TempDir(), StateDir: t.TempDir()}, j)
	t.Cleanup(s.Close)
	var asked atomic.Int32
	b := beatportWithSong(t, dir, "FIXTURE", &asked)
	j.beatport = func() *providers.Beatport { return b }
	am := &providers.AppleMusic{}
	s.mu.Lock()
	s.sessions["fixture-owner"] = &Session{ID: "fixture-owner", Provider: "applemusic", Ready: true, p: am, expires: time.Now().Add(time.Hour)}
	s.mu.Unlock()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	uiPost(t, srv.URL, "scope=applemusic")
	id := s.tidal.addTrack(trackRef{session: "fixture-owner", track: providers.Track{Provider: "applemusic", ID: "34", Title: "Song", Artist: "A", ISRC: "FIXTURE", DurationMS: 200000}})
	info := fmt.Sprintf("/v1/tracks/%d/playbackinfopostpaywall", id)
	address := spotifyManifest(t, tidalGet(t, srv.URL, info, http.StatusOK, nil), "audio/mpeg")
	if asked.Load() != 0 {
		t.Fatal("the answer waited for the search")
	}
	resp, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), "fLaC") || asked.Load() == 0 {
		t.Fatalf("HTTP %d, %d bytes, Beatport asked %d times", resp.StatusCode, len(body), asked.Load())
	}
	// Once it is on the unit, the answer names what it is.
	var again struct{ AudioQuality, Manifest string }
	if err := json.Unmarshal(tidalGet(t, srv.URL, info, http.StatusOK, nil), &again); err != nil || again.Manifest == "" {
		t.Fatalf("%+v %v", again, err)
	}
}
