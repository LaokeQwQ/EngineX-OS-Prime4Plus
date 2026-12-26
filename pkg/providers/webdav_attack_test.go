package providers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// davWalked waits until no walk is running.
func davWalked(t *testing.T, p *SelfHostedProvider) {
	t.Helper()
	p.davWalk.mu.Lock()
	running := p.davWalk.running
	p.davWalk.mu.Unlock()
	if running == nil {
		return
	}
	select {
	case <-running:
	case <-time.After(10 * time.Second):
		t.Fatal("the walk does not end")
	}
}

// davAnswers is a WebDAV server that answers a folder with hrefs of its choosing; nil is a
// folder it fails on.
func davAnswers(t *testing.T, inside func(folder string) []string, get http.HandlerFunc) (*SelfHostedProvider, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			get(w, r)
			return
		}
		io.Copy(io.Discard, r.Body) // only then does a client that hangs up end r.Context()
		asked.Add(1)
		hrefs := inside(r.URL.Path)
		if r.Context().Err() != nil {
			return
		}
		if hrefs == nil {
			w.WriteHeader(500)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		fmt.Fprint(w, `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">`)
		for _, href := range hrefs {
			kind := ""
			if strings.HasSuffix(href, "/") {
				kind = "<D:collection/>"
			}
			fmt.Fprintf(w, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype>%s</D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, href, kind)
		}
		fmt.Fprint(w, `</D:multistatus>`)
	}))
	t.Cleanup(srv.Close)
	p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL + "/dav/", Enabled: true}, srv.Client())
	t.Cleanup(func() { p.StopWalk(); davWalked(t, p) })
	return p, &asked
}

// A server that lists the folder above, and itself in other spellings, beside what is in a
// folder: each folder is there once, under its own name, and is read once.
func TestWebDAVFolderThatListsItsParent(t *testing.T) {
	p, asked := davAnswers(t, func(folder string) []string {
		switch folder {
		case "/dav/":
			return []string{"/dav/", "/dav/House/", "/dav/Techno/"}
		case "/dav/House/":
			return []string{"/dav/", "/dav/House", "/dav/House/", "/dav/Techno/", "/dav/House/Deep/", "/dav/House/De%65p/", "/dav/House/a.mp3"}
		case "/dav/House/Deep/":
			return []string{"/dav/House/", "/dav/House/Deep/", "/dav/House/Deep/b.mp3"}
		}
		return []string{folder, folder + "c.mp3"}
	}, nil)
	if got, want := davNames(t, p), "Root:0|House:1|House/Deep:1|Techno:1"; got != want {
		t.Errorf("playlists\n got %s\nwant %s", got, want)
	}
	if n := asked.Load(); n != 4 {
		t.Errorf("%d requests for 4 folders", n)
	}
}

// A folder that leads back to one above it has no end: the walk has.
func TestWebDAVFoldersWithoutAnEnd(t *testing.T) {
	p, asked := davAnswers(t, func(folder string) []string {
		out := []string{folder, folder + "song.mp3"}
		for i := range 10 {
			out = append(out, fmt.Sprintf("%sloop%d/", folder, i))
		}
		return out
	}, nil)
	lists, err := p.Playlists(t.Context())
	davWalked(t, p)
	if n := asked.Load(); err != nil || len(lists) == 0 || n > davWalkFolders+1 {
		t.Errorf("%d lists after %d requests, %v", len(lists), n, err)
	}
	if lists, _ = p.Playlists(t.Context()); len(lists) != davWalkFolders+1 {
		t.Errorf("%d lists, want the %d folders that are read, and the root", len(lists), davWalkFolders)
	}
}

// Five thousand folders on the first level: all are in the list, not all are read ahead,
// and the next look asks for none of them again.
func TestWebDAVThousandsOfFolders(t *testing.T) {
	p, asked := davAnswers(t, func(folder string) []string {
		if folder != "/dav/" {
			return []string{folder, folder + "song.mp3"}
		}
		out := []string{folder}
		for i := range 5000 {
			out = append(out, fmt.Sprintf("/dav/%04d/", i))
		}
		return out
	}, nil)
	if lists, err := p.Playlists(t.Context()); err != nil || len(lists) != 5001 {
		t.Fatalf("%d lists, %v", len(lists), err)
	}
	davWalked(t, p)
	n := asked.Load()
	start := time.Now()
	lists, _ := p.Playlists(t.Context())
	if len(lists) != 5001 || n > davWalkFolders+1 || asked.Load() != n+1 {
		t.Errorf("%d lists; %d requests, then %d", len(lists), n, asked.Load()-n)
	}
	t.Logf("the second look took %v", time.Since(start))
}

// More songs than are kept for the search: every folder is still in the list with its own
// number of songs (folders after the limit were not shown at all), and the memory is bounded.
func TestWebDAVMoreSongsThanAreKept(t *testing.T) {
	const each = 8000
	p, _ := davAnswers(t, func(folder string) []string {
		switch folder {
		case "/dav/":
			return []string{folder, folder + "Music/"}
		case "/dav/Music/":
			return []string{folder, folder + "A/", folder + "B/", folder + "C/", folder + "D/"}
		}
		out := []string{folder}
		for i := range each {
			out = append(out, fmt.Sprintf("%sSome%%20Artist%%20-%%20A%%20Song%%20with%%20a%%20Name%%20(Extended%%20Mix)%%20%05d.mp3", folder, i))
		}
		return out
	}, nil)
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := heap()
	if _, err := p.Playlists(t.Context()); err != nil {
		t.Fatal(err)
	}
	davWalked(t, p)
	if got, want := davNames(t, p), "Root:0|Music:0|Music/A:8000|Music/B:8000|Music/C:8000|Music/D:8000"; got != want {
		t.Errorf("playlists\n got %s\nwant %s", got, want)
	}
	known := 0
	p.davWalk.mu.Lock()
	for _, f := range p.davWalk.found {
		known += len(f.songs)
	}
	p.davWalk.mu.Unlock()
	used := int64(heap()) - int64(before)
	start := time.Now()
	tracks, _ := p.Search(t.Context(), "extended mix")
	t.Logf("%d songs known, %d KB; a search that finds them all: %v", known, used>>10, time.Since(start))
	if known != davWalkSongs || used > 12<<20 {
		t.Errorf("%d songs known, want %d, in %d KB", known, davWalkSongs, used>>10)
	}
	if len(tracks) != davSearchMost {
		t.Errorf("the search gives %d rows, want %d", len(tracks), davSearchMost)
	}
}

// A server that counts requests: the walk stops at its first "too many", goes on later where
// it was, and asks for no folder twice. It went on through all of them, again and again.
func TestWebDAVTooManyRequests(t *testing.T) {
	davSet(t, &davWalkRetry, 0)
	davSet(t, &davWalkPages, 0)
	tree := map[string][]string{"": nil}
	for i := range 60 {
		name := fmt.Sprintf("%02d", i)
		tree[""] = append(tree[""], name+"/")
		tree[name] = []string{"song.mp3"}
	}
	var left, refused, read atomic.Int32
	p, _ := davTree(t, tree, func(folder string) int {
		if folder == "" {
			return 0
		}
		if left.Add(-1) < 0 {
			refused.Add(1)
			return 429
		}
		read.Add(1)
		return 0
	})
	for look := 1; look <= 4; look++ {
		left.Store(20)
		refused.Store(0)
		davNames(t, p)
		davWalked(t, p)
		if n := refused.Load(); n > davWalkAtOnce {
			t.Errorf("look %d: %d requests after the server said there were too many", look, n)
		}
	}
	// A few answers were on their way when the walk let go of them.
	if n := read.Load(); n > 60+4*davWalkAtOnce {
		t.Errorf("%d folders read, there are 60", n)
	}
	if got := davNames(t, p); strings.Count(got, ":1") != 60 {
		t.Errorf("after four looks: %s", got)
	}
}

// The login stops being good half way through a later walk, or the Wi-Fi's own page answers:
// what was known stays, and the server is not asked 500 times with a wrong password (it may
// lock the DJ out). The folders were taken for closed ones and disappeared for five minutes.
func TestWebDAVLoginRefusedHalfWay(t *testing.T) {
	for _, status := range []int{401, 200} { // 200 without a list is a web page
		davSet(t, &davWalkReuse, 0)
		davSet(t, &davWalkPages, 0)
		tree := map[string][]string{"": nil}
		for i := range 60 {
			name := fmt.Sprintf("%02d", i)
			tree[""] = append(tree[""], name+"/")
			tree[name] = []string{"In/"}
			tree[name+"/In"] = []string{"song.mp3"}
		}
		var bad atomic.Bool
		var rootLeft atomic.Int32
		p, asked := davTree(t, tree, func(folder string) int {
			if !bad.Load() || folder == "" && rootLeft.Add(-1) >= 0 {
				return 0
			}
			return status
		})
		davNames(t, p)
		davWalked(t, p)
		want := davNames(t, p)
		davWalked(t, p)
		if strings.Count(want, "/In:1") != 60 {
			t.Fatalf("before: %s", want)
		}
		rootLeft.Store(1) // the list itself still comes
		bad.Store(true)
		before := asked.Load()
		davNames(t, p)
		davWalked(t, p)
		if n := asked.Load() - before; n > 2*(davWalkFailed+davWalkAtOnce)+1 {
			t.Errorf("%d: %d requests with a login that is refused", status, n)
		}
		rootLeft.Store(1)
		if got := davNames(t, p); got != want {
			t.Errorf("%d: what was known is gone: %s", status, got)
		}
		if got := davFound(t, p, "05 song"); got != "song" {
			t.Errorf("%d: the search finds %q", status, got)
		}
	}
}

// Some servers answer 401 for one folder this login may not read: it alone is left out.
func TestWebDAVPrivateFolder(t *testing.T) {
	p, asked := davTree(t, davMusic, func(folder string) int {
		if folder == "House/Larry Heard" {
			return 401
		}
		return 0
	})
	if got := davNames(t, p); strings.Contains(got, "Larry") || !strings.Contains(got, "Mr. Fingers/Amnesia:1") {
		t.Errorf("one private folder: %s", got)
	}
	before := asked.Load()
	davNames(t, p)
	if n := asked.Load() - before; n != 1 {
		t.Errorf("the next look sent %d requests, want 1", n)
	}
}

// Folders that never answer: the list does not wait for them, the others are read, and the
// walk ends.
func TestWebDAVFoldersThatHang(t *testing.T) {
	davSet(t, &davWalkWait, 50*time.Millisecond)
	tree := map[string][]string{"": nil}
	for i := range 30 {
		name := fmt.Sprintf("%02d", i)
		tree[""] = append(tree[""], name+"/")
		tree[name] = []string{"song.mp3"}
	}
	gone := make(chan struct{})
	p, _ := davTree(t, tree, func(folder string) int {
		if folder != "" && folder < "06" {
			<-gone
		}
		return 0
	})
	t.Cleanup(func() { close(gone) })
	p.client.Timeout = 300 * time.Millisecond
	start := time.Now()
	davNames(t, p)
	if took := time.Since(start); took > 250*time.Millisecond {
		t.Errorf("the list took %v", took)
	}
	davWalked(t, p)
	if got := davNames(t, p); strings.Count(got, ":1") != 24 {
		t.Errorf("the folders that do answer: %s", got)
	}
}

// One folder is broken for good, after everything was known: it keeps its songs, and what is
// new in the others is found (nothing new ever was). Folders that are gone are forgotten.
func TestWebDAVOneBrokenFolderHidesNothingNew(t *testing.T) {
	davSet(t, &davWalkReuse, 0)
	davSet(t, &davWalkRetry, 0)
	davSet(t, &davWalkPages, 0)
	songs := []string{"/dav/House/old.mp3"}
	var step atomic.Int32
	p, _ := davAnswers(t, func(folder string) []string {
		switch folder {
		case "/dav/":
			return []string{"/dav/House/", "/dav/Broken/"}
		case "/dav/Broken/":
			if step.Load() == 1 {
				return nil
			}
			return []string{"/dav/Broken/dear.mp3"}
		}
		if step.Load() == 1 {
			return append(songs, "/dav/House/new.mp3")
		}
		return songs
	}, nil)
	look := func() string {
		davNames(t, p)
		davWalked(t, p)
		var all []string
		for _, tr := range p.filenameSearch("mp3") {
			all = append(all, tr.Title)
		}
		return strings.Join(all, "|")
	}
	if got := look(); got != "dear|old" {
		t.Fatalf("at first %q", got)
	}
	step.Store(1)
	if got := look(); got != "dear|new|old" {
		t.Errorf("one folder is broken: the search knows %q", got)
	}
	step.Store(2)
	if got := look(); got != "dear|old" {
		t.Errorf("well again, and a song was taken away: %q", got)
	}
}

// The DJ loads a song from the server the walk is reading: the walk lets go of its requests,
// sends none while the song comes, and goes on by itself afterwards.
func TestWebDAVALoadGoesFirst(t *testing.T) {
	davSet(t, &davWalkWait, 20*time.Millisecond)
	var loading atomic.Bool
	var meanwhile, open atomic.Int32
	slow := make(chan struct{})
	song := bytes.Repeat([]byte("ID3 a song "), 1000)
	started, finish := make(chan struct{}), make(chan struct{})
	var p *SelfHostedProvider
	p, _ = davAnswers(t, func(folder string) []string {
		if folder == "/dav/" {
			out := []string{"/dav/first.mp3"}
			for i := range 40 {
				out = append(out, fmt.Sprintf("/dav/%02d/", i))
			}
			return out
		}
		if loading.Load() {
			meanwhile.Add(1)
		}
		open.Add(1)
		defer open.Add(-1)
		select {
		case <-slow: // until the load is over
		case <-time.After(3 * time.Second):
		}
		return []string{folder + "song.mp3"}
	}, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-finish
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write(song)
	})
	davNames(t, p)
	for range 100 {
		if open.Load() == davWalkAtOnce {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	go func() {
		_, err := p.DownloadTrack(ctx, "/dav/first.mp3", t.TempDir())
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal("the load ended before it began: ", err)
	}
	loading.Store(true)
	close(slow)
	time.Sleep(200 * time.Millisecond)
	if n := meanwhile.Load(); n != 0 {
		t.Errorf("%d folders were asked for while the song was loading", n)
	}
	loading.Store(false)
	close(finish)
	if err := <-done; err != nil {
		t.Errorf("the load: %v", err)
	}
	davWalked(t, p)
	if got := davNames(t, p); strings.Count(got, ":1") != 41 {
		t.Errorf("after the load the walk did not go on: %s", got)
	}
}

// Stopped while it waits for a load: it ends at once.
func TestWebDAVStoppedDuringALoad(t *testing.T) {
	davSet(t, &davWalkWait, 20*time.Millisecond)
	p, _ := davTree(t, davMusic, nil)
	done := p.davWalk.load()
	davNames(t, p)
	p.StopWalk()
	davWalked(t, p)
	done()
	p.davWalk.load()()
}

// The address of the server is no name of a song, songs named so come before songs in
// folders named so, and a search during the first walk says that there may be more.
func TestWebDAVSearchNames(t *testing.T) {
	p, _ := davAnswers(t, func(folder string) []string {
		switch folder {
		case "/dav/":
			return []string{"/dav/House/", "/dav/Pop/"}
		case "/dav/House/":
			return []string{"/dav/House/a.mp3", "/dav/House/b.mp3"}
		}
		return []string{"/dav/Pop/Zebra%20House.mp3", "/dav/Pop/David.mp3"}
	}, nil)
	davNames(t, p)
	davWalked(t, p)
	for query, want := range map[string]string{"dav": "David", "house": "Zebra House|a|b", "pop zebra": "Zebra House"} {
		if got := davFound(t, p, query); got != want {
			t.Errorf("search %q: %q, want %q", query, got, want)
		}
	}
	davSet(t, &davWalkWait, 100*time.Millisecond)
	open := make(chan struct{})
	p, _ = davTree(t, davMusic, func(folder string) int {
		if folder == "House/Larry Heard" {
			<-open
		}
		return 0
	})
	t.Cleanup(func() { close(open) })
	tracks, err := p.Search(t.Context(), "mp3")
	if len(tracks) == 0 || err == nil {
		t.Errorf("a folder is still being read: %d songs, error %v; the answer is kept as if it were whole", len(tracks), err)
	}
}
