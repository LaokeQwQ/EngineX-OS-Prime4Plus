package providers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"
)

// davTree is a WebDAV server with these folders; a name that ends in "/" is a folder.
// answer, when given, may refuse a folder or take its time.
func davTree(t *testing.T, tree map[string][]string, answer func(folder string) int) (*SelfHostedProvider, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		folder := strings.Trim(strings.TrimPrefix(r.URL.Path, "/dav"), "/")
		inside, ok := tree[folder]
		if r.Method != "PROPFIND" || !ok {
			http.NotFound(w, r)
			return
		}
		if answer != nil {
			if status := answer(folder); status != 0 {
				w.WriteHeader(status)
				return
			}
		}
		w.WriteHeader(http.StatusMultiStatus)
		fmt.Fprint(w, `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">`)
		row := func(name string) {
			href, kind := (&url.URL{Path: strings.ReplaceAll("/dav/"+folder+"/"+name, "//", "/")}).EscapedPath(), ""
			if name == "" || strings.HasSuffix(name, "/") {
				kind = "<D:collection/>"
			}
			fmt.Fprintf(w, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype>%s</D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, href, kind)
		}
		row("")
		for _, name := range inside {
			row(name)
		}
		fmt.Fprint(w, `</D:multistatus>`)
	}))
	t.Cleanup(srv.Close)
	p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL + "/dav/", Enabled: true}, srv.Client())
	t.Cleanup(func() { p.StopWalk(); davWalked(t, p) })
	return p, &asked
}

func davNames(t *testing.T, p *SelfHostedProvider) string {
	t.Helper()
	lists, err := p.Playlists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range lists {
		names = append(names, fmt.Sprintf("%s:%d", l.Title, l.Count))
	}
	return strings.Join(names, "|")
}

func davFound(t *testing.T, p *SelfHostedProvider, query string) string {
	t.Helper()
	tracks, err := p.Search(t.Context(), query)
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	var names []string
	for _, tr := range tracks {
		names = append(names, tr.Title)
	}
	return strings.Join(names, "|")
}

func davSet(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

var davMusic = map[string][]string{
	"":                          {"Techno/", "House/", "Later/", "intro.mp3"},
	"House":                     {"Mr. Fingers/", "Larry Heard/", "House.nfo"},
	"House/Mr. Fingers":         {"01 Can You Feel It.mp3", "Amnesia/"},
	"House/Mr. Fingers/Amnesia": {"Stars.flac"},
	"House/Larry Heard":         {"The Sun Can't Compare.mp3", "100% Pure.mp3"},
	"Techno":                    {norm.NFD.String("Schöner Morgen.mp3")},
	"Later":                     {},
}

// Music kept as Genre/Artist/Song on a WebDAV server: each genre was an empty playlist and
// nothing below it could be reached, while the same folders over SMB were all listed.
func TestWebDAVFoldersInFoldersAreLists(t *testing.T) {
	p, _ := davTree(t, davMusic, nil)
	want := "Root:1|Techno:1|House:0|House/Larry Heard:2|House/Mr. Fingers:1|House/Mr. Fingers/Amnesia:1|Later:0"
	if got := davNames(t, p); got != want {
		t.Errorf("playlists\n got %s\nwant %s", got, want)
	}
	lists, _ := p.Playlists(t.Context())
	for _, l := range lists {
		if l.Title == "House/Mr. Fingers" {
			tracks, err := p.Tracks(t.Context(), l.ID)
			if err != nil || len(tracks) != 1 || tracks[0].Title != "01 Can You Feel It" {
				t.Errorf("%s: %+v, %v", l.Title, tracks, err)
			}
			return
		}
	}
	t.Error("no list to open")
}

// A search knew only the songs of folders the DJ had opened since the start, and compared
// with the encoded address: "mr. fingers" was not in ".../Mr.%20Fingers/...".
func TestWebDAVSearchKnowsFoldersNobodyOpened(t *testing.T) {
	p, asked := davTree(t, davMusic, nil)
	for query, want := range map[string]string{
		"sun":              "The Sun Can't Compare",
		"mr. fingers":      "01 Can You Feel It|Stars",
		"fingers feel":     "01 Can You Feel It",
		"100% pure":        "100% Pure",
		"larry heard":      "100% Pure|The Sun Can't Compare",
		"schöner":          norm.NFD.String("Schöner Morgen"),
		"no such song":     "",
		"intro":            "intro",
		"larry heard feel": "",
	} {
		if got := davFound(t, p, query); got != want {
			t.Errorf("search %q: %q, want %q", query, got, want)
		}
	}
	if n := asked.Load(); n > 8 {
		t.Errorf("%d requests: the server is read once, not at every search", n)
	}
}

// Far away: the list does not wait for the last folder, stays as it is while the deck asks
// for its pages, and has every folder once the walk is over.
func TestWebDAVListDoesNotWaitForAFarServer(t *testing.T) {
	davSet(t, &davWalkWait, 50*time.Millisecond)
	open := make(chan struct{})
	p, _ := davTree(t, davMusic, func(folder string) int {
		if strings.Contains(folder, "/") {
			<-open
		}
		return 0
	})
	start := time.Now()
	first := davNames(t, p)
	if took := time.Since(start); took > time.Second {
		t.Errorf("the list took %v", took)
	}
	if want := "Root:1|Techno:1|House:0|Later:0"; first != want {
		t.Errorf("first look %s, want %s", first, want)
	}
	if _, err := p.Search(t.Context(), "sun"); err == nil {
		t.Error("a song of a folder not read yet: the search says it is not there")
	}
	if again := davNames(t, p); again != first {
		t.Errorf("the second page is of another list: %s", again)
	}
	close(open)
	p.davWalk.mu.Lock()
	running := p.davWalk.running
	p.davWalk.mu.Unlock()
	if running != nil {
		<-running
	}
	if got := davNames(t, p); !strings.Contains(got, "House/Mr. Fingers/Amnesia:1") {
		t.Errorf("after the walk: %s", got)
	}
	if got := davFound(t, p, "sun"); got == "" {
		t.Error("after the walk the search does not know the song")
	}
}

// A folder that failed is asked again soon; one the DJ's login may not read is left alone.
func TestWebDAVWalkAsksAgainWhatFailed(t *testing.T) {
	davSet(t, &davWalkRetry, 0)
	davSet(t, &davWalkPages, 0)
	var status atomic.Int32
	status.Store(503)
	p, asked := davTree(t, davMusic, func(folder string) int {
		if folder == "House/Larry Heard" {
			return int(status.Load())
		}
		return 0
	})
	if got := davNames(t, p); strings.Contains(got, "Larry") || !strings.Contains(got, "Mr. Fingers:1") {
		t.Errorf("one folder failed: %s", got)
	}
	status.Store(0)
	if got := davNames(t, p); !strings.Contains(got, "House/Larry Heard:2") {
		t.Errorf("the server is well again: %s", got)
	}

	status.Store(403)
	p, asked = davTree(t, davMusic, func(folder string) int {
		if folder == "House/Larry Heard" {
			return 403
		}
		return 0
	})
	davNames(t, p)
	before := asked.Load()
	davNames(t, p)
	if n := asked.Load() - before; n != 1 {
		t.Errorf("a closed folder: the second look sent %d requests, want 1", n)
	}
}

func TestStopWalkEndsTheWalk(t *testing.T) {
	davSet(t, &davWalkWait, 20*time.Millisecond)
	gone := make(chan struct{})
	p, _ := davTree(t, davMusic, func(folder string) int {
		if folder != "" {
			<-gone
		}
		return 0
	})
	t.Cleanup(func() { close(gone) })
	davNames(t, p)
	p.davWalk.mu.Lock()
	running := p.davWalk.running
	p.davWalk.mu.Unlock()
	p.StopWalk()
	select {
	case <-running:
	case <-time.After(2 * time.Second):
		t.Fatal("the walk goes on after the server was only tried")
	}
}

func TestWebDAVRefusalIsAStatus(t *testing.T) {
	p, _ := davTree(t, davMusic, func(string) int { return 401 })
	_, err := p.Playlists(t.Context())
	if want := (StatusError(401)); err == nil || !strings.Contains(err.Error(), "propfind HTTP 401") || !errors.Is(err, want) {
		t.Errorf("%v: the DJ is told to sign in again only for a StatusError", err)
	}
}
