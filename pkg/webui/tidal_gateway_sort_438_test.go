package webui

// #438: the sort menu's choice never reached a streaming list. Engine's TIDAL client puts
// order=INDEX (playlist items) or order=NAME / order=DATE (liked tracks) and orderDirection=ASC on
// every list request; they are TIDAL's own paging order (the code of Engine 5.0.4, 5.3.0 and 5.4.0
// builds countryCode, order, orderDirection, limit and offset, with these fixed values). The gateway
// read "INDEX" as a sort role, so it skipped the choice made in the menu and sorted nothing.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// engineListQuery is what Engine 5.4.0 sends for a playlist's tracks.
const engineListQuery = "?countryCode=US&order=INDEX&orderDirection=ASC&limit=100&offset=0"

func sort438Tracks() []providers.Track {
	return []providers.Track{
		{ID: "t1", Title: "Charlie", Artist: "Zed", BPM: 130, Key: "8B", DurationMS: 300000, Rating: 5},
		{ID: "t2", Title: "Alpha", Artist: "Yan", BPM: 120, Key: "1A", DurationMS: 200000, Rating: 1},
		{ID: "t3", Title: "Bravo", Artist: "Xan", BPM: 0, Key: "", DurationMS: 100000, Rating: 3},
		{ID: "t4", Title: "Delta", Artist: "Wen", BPM: 125, Key: "12B", DurationMS: 250000, Rating: 4},
	}
}

// sort438Deck is a gateway with one streaming playlist of sort438Tracks.
func sort438Deck(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()
	ui := New(Config{AccessToken: "test-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	t.Cleanup(srv.Close)
	ui.sessions["mock"] = &Session{ID: "mock", Provider: "netease", Ready: true, p: sortMockProvider{tracks: sort438Tracks()},
		tracks: map[string]providers.Track{}, expires: time.Now().Add(time.Hour)}
	const uuid = "11111111-2222-3333-4444-555555555555"
	ui.tidal.lists[uuid] = playlistRef{session: "mock", provider: "netease", list: providers.Playlist{ID: "sort-list", Title: "Sort Playlist"}}
	return ui, srv, uuid
}

func sort438Choose(t *testing.T, ui *Server, role, order string) {
	t.Helper()
	ui.uiMu.Lock()
	defer ui.uiMu.Unlock()
	v := ui.loadUI()
	v.StreamSortRole, v.StreamSortOrder = role, order
	if err := ui.saveUI(v); err != nil {
		t.Fatal(err)
	}
}

func sort438Titles(t *testing.T, base, path string) []string {
	t.Helper()
	var list tidalList
	tidalGet(t, base, path, 200, &list)
	var titles []string
	for _, raw := range list.Items {
		var it struct {
			Item struct {
				Title string `json:"title"`
			} `json:"item"`
		}
		if err := json.Unmarshal(raw, &it); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, it.Item.Title)
	}
	return titles
}

func TestStreamingListsFollowTheSortMenuOnEngineRequests(t *testing.T) {
	ui, srv, uuid := sort438Deck(t)
	orig := []string{"Charlie", "Alpha", "Bravo", "Delta"}
	for _, c := range []struct {
		role, order string
		want        []string
	}{
		{"default", "asc", orig},
		{"default", "desc", orig}, // the list's own order has no direction
		{"dateImported", "desc", orig},
		{"bpm", "asc", []string{"Alpha", "Delta", "Charlie", "Bravo"}}, // a track without a tempo is last either way
		{"bpm", "desc", []string{"Charlie", "Delta", "Alpha", "Bravo"}},
		{"key", "asc", []string{"Alpha", "Charlie", "Delta", "Bravo"}},
		{"key", "desc", []string{"Delta", "Charlie", "Alpha", "Bravo"}},
		{"song", "asc", []string{"Alpha", "Bravo", "Charlie", "Delta"}},
		{"song", "desc", []string{"Delta", "Charlie", "Bravo", "Alpha"}},
		{"artist", "asc", []string{"Delta", "Bravo", "Alpha", "Charlie"}},
		{"artist", "desc", []string{"Charlie", "Alpha", "Bravo", "Delta"}},
		{"length", "asc", []string{"Bravo", "Alpha", "Delta", "Charlie"}},
		{"length", "desc", []string{"Charlie", "Delta", "Alpha", "Bravo"}},
		{"rating", "asc", []string{"Alpha", "Bravo", "Delta", "Charlie"}},
		{"rating", "desc", []string{"Charlie", "Delta", "Bravo", "Alpha"}},
	} {
		sort438Choose(t, ui, c.role, c.order)
		// Both routes Engine reads a playlist from, with the query Engine sends.
		for _, route := range []string{"/items", "/tracks"} {
			if got := sort438Titles(t, srv.URL, "/v1/playlists/"+uuid+route+engineListQuery); !slices.Equal(got, c.want) {
				t.Errorf("menu %s %s via %s: %v, want %v", c.role, c.order, route, got, c.want)
			}
		}
	}
	// The liked-tracks form of the same request: NAME / DATE order, and no sort named.
	sort438Choose(t, ui, "bpm", "desc")
	for _, order := range []string{"INDEX", "NAME", "DATE", "index"} {
		got := sort438Titles(t, srv.URL, "/v1/playlists/"+uuid+"/items?countryCode=US&orderDirection=ASC&limit=100&offset=0&order="+order)
		if want := []string{"Charlie", "Delta", "Alpha", "Bravo"}; !slices.Equal(got, want) {
			t.Errorf("order=%s hid the menu's choice: %v", order, got)
		}
	}
}

// A request that names its sort still wins over the menu, as before.
func TestExplicitSortOnARequestWinsOverTheMenu(t *testing.T) {
	ui, srv, uuid := sort438Deck(t)
	sort438Choose(t, ui, "song", "asc")
	for path, want := range map[string][]string{
		"?sort=bpm&order=desc":                   {"Charlie", "Delta", "Alpha", "Bravo"},
		"?sort=bpm&order=asc&orderDirection=ASC": {"Alpha", "Delta", "Charlie", "Bravo"},
		"?order=bpm":                             {"Alpha", "Delta", "Charlie", "Bravo"},
		"?sort=default":                          {"Charlie", "Alpha", "Bravo", "Delta"},
	} {
		if got := sort438Titles(t, srv.URL, "/v1/playlists/"+uuid+"/items"+path); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}

func TestStreamSortRequestReadsOnlyRealSortNames(t *testing.T) {
	for _, c := range []struct {
		query, uiRole, uiOrder string
		role, order            string
	}{
		{"order=INDEX&orderDirection=ASC", "bpm", "desc", "bpm", "desc"},
		{"order=NAME&orderDirection=ASC", "key", "asc", "key", "asc"},
		{"order=DATE&orderDirection=ASC", "default", "desc", "default", "desc"},
		{"", "", "", "default", "asc"},
		{"", "rating", "", "rating", "asc"},
		{"sort=BPM", "key", "desc", "bpm", "asc"}, // an explicit role does not borrow the menu's direction
		{"sort=bpm&order=DESC", "key", "asc", "bpm", "desc"},
		{"sort=default", "key", "desc", "default", "desc"},
		{"order=duration", "song", "asc", "duration", "asc"},
		{"order=playOrder", "song", "desc", "playorder", "asc"},
		{"order=desc", "bpm", "asc", "bpm", "desc"},
	} {
		q, _ := url.ParseQuery(c.query)
		if role, order := streamSortRequest(q, c.uiRole, c.uiOrder); role != c.role || order != c.order {
			t.Errorf("%q with menu %s/%s: %s %s, want %s %s", c.query, c.uiRole, c.uiOrder, role, order, c.role, c.order)
		}
	}
}

// The menu posts its choice as JSON; every role it can offer is accepted, and what a One Library menu
// calls its fields is understood. The deck's QML swallows an error, so a refusal is a silent failure.
func TestMenuPostAcceptsEveryRoleAndItsAliases(t *testing.T) {
	ui, srv, uuid := sort438Deck(t)
	post := func(body string) int {
		resp, err := http.Post(srv.URL+"/v1/enginex/ui", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for role, stored := range map[string]string{
		"song": "song", "bpm": "bpm", "artist": "artist", "key": "key", "rating": "rating", "length": "length",
		"dateImported": "dateImported", "default": "default", "playOrder": "default",
		"title": "song", "duration": "length", "dateAdded": "dateImported", "BPM": "bpm", "Key": "key",
		"genre": "genre", "comment": "comment", "year": "year", // a linked player's lists sort by these (#579)
	} {
		if code := post(`{"streamSortRole":"` + role + `","streamSortOrder":"desc"}`); code != 200 {
			t.Fatalf("role %q: HTTP %d", role, code)
		}
		ui.uiMu.Lock()
		got := ui.loadUI()
		ui.uiMu.Unlock()
		if got.StreamSortRole != stored || got.StreamSortOrder != "desc" {
			t.Fatalf("role %q stored as %q/%q, want %q/desc", role, got.StreamSortRole, got.StreamSortOrder, stored)
		}
	}
	if code := post(`{"streamSortRole":"mood"}`); code != 400 {
		t.Fatalf("an unknown role was accepted: HTTP %d", code)
	}
	if code := post(`{"streamSortOrder":"sideways"}`); code != 400 {
		t.Fatalf("an unknown order was accepted: HTTP %d", code)
	}
	// The posted choice is what the next list request uses.
	if code := post(`{"streamSortRole":"bpm","streamSortOrder":"desc"}`); code != 200 {
		t.Fatal(code)
	}
	if got, want := sort438Titles(t, srv.URL, "/v1/playlists/"+uuid+"/items"+engineListQuery), []string{"Charlie", "Delta", "Alpha", "Bravo"}; !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	// And so does a settings.conf written by an older build with another spelling.
	if r, ok := canonicalStreamSortRole(" Title "); !ok || r != "song" {
		t.Fatalf("%q %v", r, ok)
	}
	if _, ok := canonicalStreamSortRole("mood"); ok {
		t.Fatal("mood is not a streaming sort")
	}
}

// Liked tracks and an album are lists the sort menu offers too.
func TestLikedTracksAndAlbumsFollowTheSortMenu(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("scope=spotify\nstream_sort_role=bpm\nstream_sort_order=desc\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.sessions["owner"] = &Session{ID: "owner", Provider: "spotify", Ready: true, p: sortMockProvider{tracks: sort438Tracks()},
		tracks: map[string]providers.Track{}, expires: time.Now().Add(time.Hour)}
	get := func(path string) []string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "127.0.0.1:1234"
		s.tidal.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		var page struct {
			Items []struct {
				Title string `json:"title"`
			} `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, it := range page.Items {
			titles = append(titles, it.Title)
		}
		return titles
	}
	want := []string{"Charlie", "Delta", "Alpha", "Bravo"}
	if got := get("/v1/users/1/favorites/tracks" + engineListQuery + "&order=DATE"); !slices.Equal(got, want) {
		t.Fatalf("liked tracks: %v, want %v", got, want)
	}
	// Rating needs the library's stars only when it is the sort: the provider's own are kept.
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("scope=spotify\nstream_sort_role=rating\nstream_sort_order=asc\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, want := get("/v1/users/1/favorites/tracks"+engineListQuery), []string{"Alpha", "Bravo", "Delta", "Charlie"}; !slices.Equal(got, want) {
		t.Fatalf("liked tracks by rating: %v, want %v", got, want)
	}
	// "default" leaves a list as the service gave it.
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("scope=spotify\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, want := get("/v1/users/1/favorites/tracks"+engineListQuery), []string{"Charlie", "Alpha", "Bravo", "Delta"}; !slices.Equal(got, want) {
		t.Fatalf("liked tracks by default: %v, want %v", got, want)
	}
}

// sortProviderTracks is sortStreamingTracks for a plain slice, in place.
func TestSortProviderTracksSortsInPlace(t *testing.T) {
	tracks := sort438Tracks()
	sortProviderTracks(tracks, "bpm", "asc")
	var ids []string
	for _, tr := range tracks {
		ids = append(ids, tr.ID)
	}
	if !slices.Equal(ids, []string{"t2", "t4", "t1", "t3"}) {
		t.Fatalf("%v", ids)
	}
	sortProviderTracks(tracks, "default", "desc")
	if tracks[0].ID != "t2" {
		t.Fatal("the default order must leave the list alone")
	}
}

// #438 review: a row with a key but no tempo must still carry its key to the list columns.
func TestLabelWithBPMCarriesAKeyWithoutATempo(t *testing.T) {
	for _, c := range []struct {
		name string
		t    providers.Track
		want string
	}{
		{"both", providers.Track{Provider: "deezer", BPM: 128, Key: "8A"}, "Deezer [128 BPM 8A]"},
		{"bpm only", providers.Track{Provider: "deezer", BPM: 127.5}, "Deezer [128 BPM]"},
		{"key only", providers.Track{Provider: "deezer", Key: "8A"}, "Deezer [8A]"},
		{"neither", providers.Track{Provider: "deezer"}, "Deezer"},
	} {
		if got := labelWithBPM(c.t); got != c.want {
			t.Errorf("%s: label = %q, want %q", c.name, got, c.want)
		}
	}
}
