package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The lists of the DJ's own TIDAL account follow the sort menu as far as TIDAL can order them (#579, #438): before, Engine's fixed
// order=INDEX went through whatever was chosen.
func TestTidalSortsTheListsOfOnesOwnAccount(t *testing.T) {
	const list = "/v1/playlists/11111111-2222-3333-4444-555555555555/items"
	var mu sync.Mutex
	var asked []string
	refuse := false
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		q := r.URL.Query()
		asked = append(asked, strings.TrimPrefix(r.URL.Path, "/v1/")+" "+q.Get("order")+" "+q.Get("orderDirection")+" "+q.Get("limit")+" "+q.Get("offset"))
		w.Header().Set("Content-Type", "application/json")
		if refuse && q.Get("order") != "INDEX" {
			w.WriteHeader(http.StatusBadRequest)
		}
		io.WriteString(w, `{"limit":100,"offset":0,"totalNumberOfItems":0,"items":[]}`)
	}))
	defer up.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tidal-auth.json"), []byte(ruleOld), 0o600); err != nil {
		t.Fatal(err)
	}
	_, app := ruleGateway(t, dir, up)
	get := func(path, order string) (int, []string) {
		t.Helper()
		mu.Lock()
		asked = nil
		mu.Unlock()
		r, _ := http.NewRequest("GET", app.URL+path+"?countryCode=US&order="+order+"&orderDirection=ASC&limit=100&offset=200", nil)
		r.Header.Set("Authorization", "Bearer fixture-access")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		mu.Lock()
		defer mu.Unlock()
		return resp.StatusCode, slices.Clone(asked)
	}
	short := strings.TrimPrefix(list, "/v1/")
	for _, c := range []struct{ role, order, path, engine, want string }{
		{"song", "asc", list, "INDEX", short + " NAME ASC 100 200"},
		{"song", "desc", list, "INDEX", short + " NAME DESC 100 200"},
		{"artist", "asc", list, "INDEX", short + " ARTIST ASC 100 200"},
		{"length", "desc", list, "INDEX", short + " LENGTH DESC 100 200"},
		{"dateImported", "desc", list, "INDEX", short + " DATE DESC 100 200"},
		{"default", "asc", list, "INDEX", short + " INDEX ASC 100 200"},
		{"default", "desc", list, "INDEX", short + " INDEX DESC 100 200"},
		{"bpm", "desc", list, "INDEX", short + " INDEX ASC 100 200"}, // TIDAL has no such order: the playlist's own
		{"song", "desc", "/v1/users/7/favorites/tracks", "DATE", "users/7/favorites/tracks NAME DESC 100 200"},
		{"default", "desc", "/v1/users/7/favorites/tracks", "DATE", "users/7/favorites/tracks DATE ASC 100 200"},
		{"song", "desc", "/v1/users/7/playlists", "NAME", "users/7/playlists NAME ASC 100 200"}, // no list of songs
	} {
		uiPost(t, app.URL, url.Values{"streamSortRole": {c.role}, "streamSortOrder": {c.order}}.Encode())
		if code, got := get(c.path, c.engine); code != 200 || !slices.Equal(got, []string{c.want}) {
			t.Errorf("%s %s: %d, asked %q, want %q", c.role, c.order, code, got, c.want)
		}
	}
	// An order TIDAL would not take: the list comes all the same, as Engine asked for it.
	mu.Lock()
	refuse = true
	mu.Unlock()
	uiPost(t, app.URL, "streamSortRole=artist&streamSortOrder=desc")
	if code, got := get(list, "INDEX"); code != 200 || !slices.Equal(got, []string{short + " ARTIST DESC 100 200", short + " INDEX ASC 100 200"}) {
		t.Errorf("refused: %d %q", code, got)
	}
}
