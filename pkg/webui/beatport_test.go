package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

type noCatalog struct{}

func (noCatalog) ByISRC(context.Context, string) (providers.Track, error) {
	return providers.Track{}, errors.New("not in catalog")
}
func (noCatalog) Search(context.Context, string) ([]providers.Track, error) { return nil, nil }

// A minimal MP4: isMP4 only looks for the ftyp box.
var beatportAAC = append([]byte("\x00\x00\x00\x14ftypM4A \x00\x00\x00\x00M4A "), make([]byte, 64)...)

// fakeBeatportAPI serves track 501 as a 256k file (Professional without FLAC) and
// track 502 only as a stream (Essential). cdn counts audio transfers.
func fakeBeatportAPI(t *testing.T, cdn *int) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cdn/") {
			*cdn++
			w.Write(beatportAAC)
			return
		}
		if r.URL.Path == "/hls/502.m3u8" { // the CDN needs no login
			io.WriteString(w, "#EXTM3U\n#EXT-X-MAP:URI=\"/cdn/init.mp4\"\n#EXTINF:10,\n/cdn/s1.m4s\n#EXT-X-ENDLIST\n")
			return
		}
		if r.Header.Get("Authorization") != "Bearer a" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/my/playlists/":
			io.WriteString(w, `{"results":[{"id":11,"name":"Peak","track_count":1}]}`)
		case "/catalog/charts/":
			io.WriteString(w, `{"results":[{"id":7,"name":"Top","track_count":1}]}`)
		case "/my/playlists/11/tracks/":
			io.WriteString(w, `{"results":[{"track":{"id":501,"name":"Losing It","mix_name":"Original Mix","bpm":125,"key":{"camelot_number":8,"camelot_letter":"A"},"artists":[{"name":"Fisher"}],"length_ms":379000}}]}`)
		case "/catalog/tracks/501/download/":
			if r.URL.Query().Get("quality") != "high" {
				w.WriteHeader(403)
				return
			}
			io.WriteString(w, `{"location":"`+strings.Replace(srv.URL, "http://", "https://", 1)+`/cdn/501.256k.aac.mp4","stream_quality":".256k.aac.mp4"}`)
		case "/catalog/tracks/502/download/":
			w.WriteHeader(403)
		case "/catalog/tracks/502/stream/":
			io.WriteString(w, `{"stream_url":"`+srv.URL+`/hls/502.m3u8"}`)
		default:
			t.Errorf("unexpected %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The deck's QR code opens the phone page, a pasted token logs in, and Beatport's
// playlists and charts play through the deck's TIDAL browser.
func TestBeatportPhoneLoginBrowseAndPlay(t *testing.T) {
	cdn := 0
	api := fakeBeatportAPI(t, &cdn)
	// The file location is https; the test CDN is plain http on the same host.
	media := &http.Client{Transport: rewriteHTTPS{}}
	state := t.TempDir()
	jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir(), Media: media}})
	defer jobs.Close()
	ui := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: state, BeatportURL: api.URL}, jobs)
	srv := httptest.NewServer(ui)
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/enginex/login?provider=beatport", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	target, _ := url.Parse(ui.logins["beatport"].Target)
	page := srv.URL + target.Path + "?" + target.RawQuery
	resp, err = http.PostForm(page, url.Values{"token": {`{"access_token":"a","refresh_token":"r","expires_in":36000}`}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "Connected") {
		t.Fatalf("phone page: %s", body)
	}
	if !strings.Contains(string(tidalGet(t, srv.URL, "/v1/enginex/login?provider=beatport", 200, nil)), `"status":"done"`) {
		t.Fatal("deck login not done")
	}
	if info, err := os.Stat(filepath.Join(state, "beatport-owner.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info, err)
	}

	if resp, err = http.Post(srv.URL+"/v1/enginex/ui?scope=beatport", "", nil); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var lists tidalList
	tidalGet(t, srv.URL, "/v1/users/1/playlists", 200, &lists)
	var titles []string
	var peak string
	for _, raw := range lists.Items {
		var p tidalPlaylist
		json.Unmarshal(raw, &p)
		titles = append(titles, p.Title)
		if p.Title == "Peak" {
			peak = p.UUID
		}
	}
	if strings.Join(titles, "|") != "Peak|【榜单】Top" {
		t.Fatalf("titles %q", titles)
	}
	var items struct {
		Items []struct {
			ID        int64  `json:"id"`
			Title     string `json:"title"`
			Copyright string `json:"copyright"`
		} `json:"items"`
	}
	tidalGet(t, srv.URL, "/v1/playlists/"+peak+"/items", 200, &items)
	if len(items.Items) != 1 || items.Items[0].Title != "Losing It (Original Mix)" || items.Items[0].Copyright != "Beatport [125 BPM 8A]" {
		t.Fatalf("items %+v", items)
	}
	audio := tidalGet(t, srv.URL, "/v1/stream/"+strconv.FormatInt(items.Items[0].ID, 10)+".mp4", 200, nil)
	if string(audio) != string(beatportAAC) || cdn != 1 {
		t.Fatalf("stream: %d bytes, cdn=%d", len(audio), cdn)
	}
	// Lossless was asked for, but 256k is all there is: the file on disk stays.
	if dl, err := jobs.fromBeatport(context.Background(), providers.Track{ID: "501", Provider: "beatport"}); err != nil || filepath.Base(dl.Path) != "beatport-501.mp4" || cdn != 1 {
		t.Fatalf("%+v %v cdn=%d", dl, err, cdn)
	}

	// Essential: no file at any quality, so the stream is saved instead.
	dl, err := jobs.fromBeatport(context.Background(), providers.Track{ID: "502", Provider: "beatport"})
	if err != nil || filepath.Base(dl.Path) != "beatport-502.mp4" || cdn != 3 {
		t.Fatalf("%+v %v cdn=%d", dl, err, cdn)
	}
}

type rewriteHTTPS struct{}

func (rewriteHTTPS) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme = "http"
	return http.DefaultTransport.RoundTrip(r)
}

// A relay login hands the deck a token, which becomes the owner's Beatport login.
func TestRelayDeliversABeatportToken(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"status":"done","beatport":{"access_token":"a","refresh_token":"r"}}`)
	}))
	defer relay.Close()
	state := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: state, RelayURL: relay.URL}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/v1/enginex/login?provider=beatport", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !strings.HasPrefix(ui.logins["beatport"].Target, relay.URL+"/m/beatport?t=") {
		t.Fatalf("%+v", ui.logins["beatport"])
	}
	if !strings.Contains(string(tidalGet(t, srv.URL, "/v1/enginex/login?provider=beatport", 200, nil)), `"status":"done"`) {
		t.Fatal("relay login not collected")
	}
	if p := ui.ownerBeatport(); p == nil || p.Token().Refresh != "r" {
		t.Fatalf("%+v", p)
	}
}

// #451: linkBeatport validates the pasted/OAuth token in a single request instead
// of paginating every playlist (up to 40 pages) before saving.
func TestLinkBeatportDoesNotPaginateAllPlaylists(t *testing.T) {
	var listCalls, chartCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/my/playlists/":
			listCalls.Add(1)
			if r.URL.Query().Get("page") == "1" {
				io.WriteString(w, `{"results":[{"id":1,"name":"P1","track_count":1}],"next":"/my/playlists/?page=2","count":100}`)
				return
			}
			io.WriteString(w, `{"results":[{"id":2,"name":"P2","track_count":1}],"next":null,"count":100}`)
		case "/catalog/charts/":
			chartCalls.Add(1)
			io.WriteString(w, `{"results":[{"id":7,"name":"Chart","track_count":10}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ui := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), BeatportURL: srv.URL, HTTP: srv.Client()}, nil)
	defer ui.Close()
	if err := ui.linkBeatport(context.Background(), ui.beatport, "", "", "tok-fast"); err != nil {
		t.Fatalf("linkBeatport: %v", err)
	}
	if got := listCalls.Load(); got != 1 {
		t.Fatalf("linkBeatport called /my/playlists/ %d times, want 1 (#451)", got)
	}
	if got := chartCalls.Load(); got != 0 {
		t.Fatalf("linkBeatport called /catalog/charts/ %d times, want 0 (#451)", got)
	}
}

// #459: Beatport accounts with 0 personal playlists must not land in [Chart] rows
// under My Playlists; Beatport catalog lives under Featured and Genres, and a
// non-streaming account receives a clear HTTP 403 Tidal userMessage instead of 502.
func TestBeatportBrowseMappingAndNonStreamingMessage(t *testing.T) {
	bpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/my/playlists/":
			io.WriteString(w, `{"results":[]}`)
		case "/my/account/":
			io.WriteString(w, `{"id":1,"full_track_playback":false,"subscription":null}`)
		case "/catalog/charts/":
			if r.URL.Query().Get("genre_id") == "5" {
				io.WriteString(w, `{"results":[{"id":8,"name":"House Weekly","track_count":1}]}`)
				return
			}
			io.WriteString(w, `{"results":[{"id":7,"name":"Top Tech","track_count":1}]}`)
		case "/catalog/charts/7/tracks/":
			io.WriteString(w, `{"results":[{"id":503,"name":"Free Account Track","artists":[{"name":"DJ"}],"length_ms":180000}]}`)
		case "/catalog/playlists/":
			io.WriteString(w, `{"results":[{"id":99,"name":"Curated Techno","track_count":1}]}`)
		case "/catalog/playlists/99/tracks/":
			io.WriteString(w, `{"results":[{"id":504,"name":"Curated Cut","artists":[{"name":"Artist"}],"length_ms":200000}]}`)
		case "/catalog/genres/":
			io.WriteString(w, `{"results":[{"id":5,"name":"House"}]}`)
		case "/catalog/tracks/top/100/":
			io.WriteString(w, `{"results":[{"id":505,"name":"Top Global","artists":[{"name":"TopDJ"}],"length_ms":210000}]}`)
		case "/catalog/genres/5/top/100/":
			io.WriteString(w, `{"results":[{"id":506,"name":"Top House","artists":[{"name":"HouseDJ"}],"length_ms":215000}]}`)
		case "/catalog/tracks/503/download/", "/catalog/tracks/503/stream/":
			w.WriteHeader(http.StatusForbidden)
		default:
			t.Errorf("unexpected beatport request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer bpSrv.Close()

	jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer jobs.Close()
	ui := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir(), BeatportURL: bpSrv.URL, HTTP: bpSrv.Client()}, jobs)
	defer ui.Close()
	if err := ui.beatport.SetToken(providers.BeatportToken{Access: "free-tok"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ui)
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/enginex/ui?scope=beatport", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	// 1) My Playlists must not leak [Chart] items; non-streaming empty account shows subscription notice.
	var lists tidalList
	tidalGet(t, srv.URL, "/v1/users/1/playlists", 200, &lists)
	if len(lists.Items) != 1 {
		t.Fatalf("expected 1 notice row in empty Beatport My Playlists, got %d", len(lists.Items))
	}
	var notice tidalPlaylist
	json.Unmarshal(lists.Items[0], &notice)
	if strings.HasPrefix(notice.Title, "[Chart]") || !strings.Contains(strings.ToLower(notice.Title), "subscription") {
		t.Fatalf("unexpected empty Beatport My Playlists row: %q", notice.Title)
	}

	// 2) Featured exposes Charts, Curated Playlists, and Top 100 Tracks.
	var featured []map[string]any
	tidalGet(t, srv.URL, "/v1/featured", 200, &featured)
	if len(featured) != 3 || featured[0]["path"] != "charts" || featured[1]["path"] != "curated" || featured[2]["path"] != "top100" {
		t.Fatalf("featured = %+v", featured)
	}
	var featCharts tidalList
	tidalGet(t, srv.URL, "/v1/featured/charts/playlists", 200, &featCharts)
	if len(featCharts.Items) != 1 {
		t.Fatalf("featured charts = %d, want 1", len(featCharts.Items))
	}
	var chartPl tidalPlaylist
	json.Unmarshal(featCharts.Items[0], &chartPl)
	if chartPl.Title != "Top Tech" {
		t.Fatalf("chart title = %q, want Top Tech", chartPl.Title)
	}
	var chartTracks struct {
		Items []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"items"`
	}
	tidalGet(t, srv.URL, "/v1/playlists/"+chartPl.UUID+"/items", 200, &chartTracks)
	if len(chartTracks.Items) != 1 || chartTracks.Items[0].Title != "Free Account Track" {
		t.Fatalf("chart tracks = %+v", chartTracks)
	}

	// Curated playlists and Top 100 tracks work through Featured.
	var featCurated tidalList
	tidalGet(t, srv.URL, "/v1/featured/curated/playlists", 200, &featCurated)
	if len(featCurated.Items) != 1 {
		t.Fatalf("featured curated = %d, want 1", len(featCurated.Items))
	}
	var topTracks tidalList
	tidalGet(t, srv.URL, "/v1/featured/top100/tracks", 200, &topTracks)
	if len(topTracks.Items) != 1 {
		t.Fatalf("featured top100 = %d, want 1", len(topTracks.Items))
	}

	// 3) Genres expose Beatport genres with both genre charts and genre Top 100 tracks.
	var genres []map[string]any
	tidalGet(t, srv.URL, "/v1/genres", 200, &genres)
	if len(genres) != 1 || genres[0]["name"] != "House" || genres[0]["path"] != "5" {
		t.Fatalf("genres = %+v", genres)
	}
	var genreCharts tidalList
	tidalGet(t, srv.URL, "/v1/genres/5/playlists", 200, &genreCharts)
	if len(genreCharts.Items) != 1 {
		t.Fatalf("genre charts = %d, want 1", len(genreCharts.Items))
	}
	var genreTracks tidalList
	tidalGet(t, srv.URL, "/v1/genres/5/tracks", 200, &genreTracks)
	if len(genreTracks.Items) != 1 {
		t.Fatalf("genre tracks = %d, want 1", len(genreTracks.Items))
	}

	// 4) Attempting to play a track on a non-streaming Beatport account returns HTTP 403
	// with Tidal's native subStatus + userMessage (no session logout).
	r2, err := http.Get(srv.URL + "/v1/tracks/" + strconv.FormatInt(chartTracks.Items[0].ID, 10) + "/playbackinfopostpaywall")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r2.Body)
	r2.Body.Close()
	if r2.StatusCode != http.StatusForbidden {
		t.Fatalf("non-streaming Beatport playback status = %d, want 403; body=%s", r2.StatusCode, body)
	}
	var errResp map[string]any
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatalf("invalid 403 JSON %q: %v", body, err)
	}
	if errResp["subStatus"] != float64(5002) || !strings.Contains(strings.ToLower(errResp["userMessage"].(string)), "subscription") {
		t.Fatalf("unexpected 403 body: %s", body)
	}
}
