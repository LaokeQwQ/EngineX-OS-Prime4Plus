package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// playlistTitles is the page of the playlists request as the deck shows it, in order.
func (e *rbxEnv) playlistTitles(t *testing.T) []string {
	t.Helper()
	var lists tidalList
	tidalGet(t, e.base, "/v1/users/1/playlists", 200, &lists)
	var got []string
	for _, raw := range lists.Items {
		var p tidalPlaylist
		json.Unmarshal(raw, &p)
		got = append(got, p.Title)
	}
	return got
}

func (e *rbxEnv) navigate(t *testing.T, index int, title string) (int, string) {
	t.Helper()
	return e.navigateOn(t, index, title, 0)
}

// navigateOn is navigate for a client that names the page its row came from (0 does not).
func (e *rbxEnv) navigateOn(t *testing.T, index int, title string, page uint64) (int, string) {
	t.Helper()
	req := map[string]any{"index": index, "title": title}
	if page != 0 {
		req["page"] = page
	}
	body, _ := json.Marshal(req)
	resp, err := http.Post(e.base+"/v1/enginex/rekordbox/nav", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// open does what the deck does when a DJ opens a row: it reads the page, finds the row there
// and tells the gateway.
func (e *rbxEnv) open(t *testing.T, title string) {
	t.Helper()
	at := slices.Index(e.playlistTitles(t), title)
	if at < 0 {
		t.Fatalf("no row %q on the page %v", title, e.playlistTitles(t))
	}
	if status, out := e.navigate(t, at, title); status != 200 {
		t.Fatalf("opening %q: %d %s", title, status, out)
	}
}

// rbxTreeLink is a library six levels deep, which counts the level of each read.
//
//	Tracks
//	Root Set                  (a playlist at the top)
//	▸ Clubs
//	    Warm up
//	    ▸ 2026
//	        Opening
//	        ▸ Summer
//	            ▸ Beach
//	                ▸ Sunset
//	                    Final
type rbxTreeLink struct {
	fakeRbxLink
	read *rbxTreeReads
}

type rbxTreeReads struct {
	sync.Mutex
	folders []uint32
}

func (l rbxTreeLink) Playlists(folder uint32) ([]prolink.RekordboxItem, error) {
	l.read.Lock()
	l.read.folders = append(l.read.folders, folder)
	l.read.Unlock()
	dir := func(id uint32, name string) prolink.RekordboxItem {
		return prolink.RekordboxItem{ID: id, Kind: prolink.RekordboxFolder, Label: name}
	}
	list := func(id uint32, name string) prolink.RekordboxItem {
		return prolink.RekordboxItem{ID: id, Kind: prolink.RekordboxPlaylist, Label: name}
	}
	switch folder {
	case 0:
		return []prolink.RekordboxItem{dir(1, "Clubs"), list(20, "Root Set"), list(25, "▸ Mine")}, nil
	case 1:
		return []prolink.RekordboxItem{list(21, "Warm up"), dir(2, "2026")}, nil
	case 2:
		return []prolink.RekordboxItem{list(22, "Opening"), dir(3, "Summer")}, nil
	case 3:
		return []prolink.RekordboxItem{dir(4, "Beach"), dir(3, "Summer")}, nil // a folder listing itself
	case 4:
		return []prolink.RekordboxItem{dir(5, "Sunset")}, nil
	case 5:
		return []prolink.RekordboxItem{list(24, "Final")}, nil
	}
	return nil, nil
}

func (l rbxTreeLink) PlaylistTracks(id uint32) ([]prolink.RekordboxTrack, error) {
	return []prolink.RekordboxTrack{{ID: id, Title: "In " + strconv.Itoa(int(id))}}, nil
}

func newTreeEnv(t *testing.T) (*rbxEnv, *rbxTreeReads) {
	e := newRbxEnv(t, nil)
	reads := &rbxTreeReads{}
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) { return rbxTreeLink{read: reads}, nil }
	return e, reads
}

// #434: browsing a library whose playlists sit in folders took a long time before the first row
// showed (every folder, four levels down, was read first) and then listed "A / B / C" names
// that Engine cuts off. The top is now one read and shows one level.
func TestRekordboxTopIsOneLevelAndOneRead(t *testing.T) {
	e, reads := newTreeEnv(t)
	got := e.playlistTitles(t)
	// A playlist that is named like a folder row is not one; a space comes before its name.
	if want := "Tracks|▸ Clubs|Root Set| ▸ Mine"; strings.Join(got, "|") != want {
		t.Fatalf("top: %v, want %v", got, want)
	}
	if !slices.Equal(reads.folders, []uint32{0}) {
		t.Fatalf("folders read for the top: %v", reads.folders)
	}
	for _, title := range got {
		if strings.Contains(title, " / ") {
			t.Fatalf("%q is a path", title)
		}
	}
	// Reading the page again changes nothing and still reads one level.
	e.playlistTitles(t)
	if !slices.Equal(reads.folders, []uint32{0, 0}) {
		t.Fatalf("folders read: %v", reads.folders)
	}
}

func TestRekordboxFoldersOpenOneLevelAtATimeToAnyDepth(t *testing.T) {
	e, reads := newTreeEnv(t)
	for _, step := range []struct {
		open string
		want string
	}{
		{"▸ Clubs", "← Back|Warm up|▸ 2026"},
		{"▸ 2026", "← Back|Opening|▸ Summer"},
		{"▸ Summer", "← Back|▸ Beach"}, // the folder that lists itself is not a row
		{"▸ Beach", "← Back|▸ Sunset"},
		{"▸ Sunset", "← Back|Final"},
	} {
		e.open(t, step.open)
		if got := e.playlistTitles(t); strings.Join(got, "|") != step.want {
			t.Fatalf("after %q: %v, want %v", step.open, got, step.want)
		}
	}
	// Each level was read when the page showed it, and nothing below it was.
	if want := []uint32{0, 1, 1, 2, 2, 3, 3, 4, 4, 5}; !slices.Equal(reads.folders, want) {
		t.Fatalf("folders read: %v, want %v", reads.folders, want)
	}
	// The playlist at the bottom has its tracks, under its own name.
	if _, names := e.trackIDs(t, "Final"); strings.Join(names, "|") != "In 24" {
		t.Fatalf("Final: %v", names)
	}
	// Back climbs one level at a time and ends at the top.
	for _, want := range []string{"← Back|▸ Sunset", "← Back|▸ Beach", "← Back|Opening|▸ Summer", "← Back|Warm up|▸ 2026", "Tracks|▸ Clubs|Root Set| ▸ Mine"} {
		e.open(t, "← Back")
		if got := e.playlistTitles(t); strings.Join(got, "|") != want {
			t.Fatalf("after Back: %v, want %v", got, want)
		}
	}
}

// A row only ever leads where it says, so a DJ who taps a row of a page that is not the
// current one never ends up somewhere else.
func TestRekordboxNavigationOfAStalePageIsRefusedOrHarmless(t *testing.T) {
	e, _ := newTreeEnv(t)
	e.playlistTitles(t)
	if status, _ := e.navigate(t, 1, "▸ Nowhere"); status != 409 {
		t.Fatalf("a row that is not on the page: %d", status)
	}
	if status, _ := e.navigate(t, 0, ""); status != 400 {
		t.Fatalf("a request without a title: %d", status)
	}
	if status, _ := e.navigate(t, 0, "Tracks"); status != 409 {
		t.Fatalf("a playlist is not a row that moves the browse: %d", status)
	}
	// A row that moved on the page is found by its title.
	if status, out := e.navigate(t, 9, "▸ Clubs"); status != 200 {
		t.Fatalf("shifted row: %d %s", status, out)
	}
	if got := e.playlistTitles(t); got[0] != "← Back" {
		t.Fatalf("not inside Clubs: %v", got)
	}
	// The same tap twice (a double press) goes to the same place, not one level further.
	if status, _ := e.navigate(t, 0, "← Back"); status != 200 {
		t.Fatalf("back: %d", status)
	}
	if status, _ := e.navigate(t, 0, "← Back"); status != 200 {
		t.Fatalf("a second tap of the same row: %d", status)
	}
	if got := e.playlistTitles(t); got[0] != "Tracks" {
		t.Fatalf("not at the top: %v", got)
	}
	// A folder's own tracks request, from a client that does not know it, is an empty page.
	var lists tidalList
	tidalGet(t, e.base, "/v1/users/1/playlists", 200, &lists)
	var folder tidalPlaylist
	json.Unmarshal(lists.Items[1], &folder)
	var rows tidalList
	tidalGet(t, e.base, "/v1/playlists/"+folder.UUID+"/tracks", 200, &rows)
	if len(rows.Items) != 0 {
		t.Fatalf("a folder holds %d tracks", len(rows.Items))
	}
}

// Choosing the source again opens it at the top, whatever folder the DJ was in.
func TestRekordboxSourceOpensAtTheTopAgain(t *testing.T) {
	e, _ := newTreeEnv(t)
	e.open(t, "▸ Clubs")
	if got := e.playlistTitles(t); got[0] != "← Back" {
		t.Fatalf("not inside Clubs: %v", got)
	}
	resp, err := http.Post(e.base+"/v1/enginex/ui?scope=rekordbox", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := e.playlistTitles(t); got[0] != "Tracks" {
		t.Fatalf("the source did not open at the top (%d): %v", resp.StatusCode, got)
	}
}

// rbxHold is a read of a level that waits until the test lets it go: the page it belongs to is
// in flight while the browse moves.
type rbxHold struct {
	armed   atomic.Bool
	entered chan struct{}
	release chan struct{}
}

// rbxHoldLink holds the first read after the hold is armed, then answers as rbxTreeLink does.
type rbxHoldLink struct {
	rbxTreeLink
	hold *rbxHold
}

func (l rbxHoldLink) Playlists(folder uint32) ([]prolink.RekordboxItem, error) {
	if l.hold.armed.CompareAndSwap(true, false) {
		l.hold.entered <- struct{}{}
		<-l.hold.release
	}
	return l.rbxTreeLink.Playlists(folder)
}

func newHoldEnv(t *testing.T) (*rbxEnv, *rbxHold) {
	e, reads := newTreeEnv(t)
	hold := &rbxHold{entered: make(chan struct{}, 1), release: make(chan struct{})}
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) {
		return rbxHoldLink{rbxTreeLink{read: reads}, hold}, nil
	}
	return e, hold
}

// startPage asks for the page and returns once its read is held, with a way to wait for the
// answer.
func (e *rbxEnv) startPage(t *testing.T, hold *rbxHold) (wait func()) {
	t.Helper()
	hold.armed.Store(true)
	done := make(chan error, 1)
	go func() {
		resp, err := http.Get(e.base + "/v1/users/1/playlists")
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		done <- err
	}()
	<-hold.entered
	return func() {
		t.Helper()
		close(hold.release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// #434 review: a page is read slowly (a player's medium, a big library) while the DJ can open a
// row. The page that finishes late must not put the browse back where the DJ just left.
func TestRekordboxLatePageCannotUndoANewerNavigation(t *testing.T) {
	e, hold := newHoldEnv(t)
	e.playlistTitles(t) // the top, and the rows a DJ can open
	before, genBefore := e.s.tidal.rbxPlace()
	wait := e.startPage(t, hold) // a second read of the top, held in its read
	if status, out := e.navigate(t, 1, "▸ Clubs"); status != 200 {
		t.Fatalf("opening Clubs while a page is being read: %d %s", status, out)
	}
	wait()
	loc, gen := e.s.tidal.rbxPlace()
	if len(loc.path) != 1 || loc.path[0] != 1 || gen == genBefore || len(before.path) != 0 {
		t.Fatalf("the late page of the top moved the browse: %+v (gen %d, was %d)", loc, gen, genBefore)
	}
	if got := e.playlistTitles(t); strings.Join(got, "|") != "← Back|Warm up|▸ 2026" {
		t.Fatalf("not inside Clubs after the late page: %v", got)
	}
}

// Choosing the source again opens it at the top; a page of the folder the DJ was in that is
// still being read must not bring the folder back.
func TestRekordboxLatePageCannotUndoAReset(t *testing.T) {
	e, hold := newHoldEnv(t)
	e.open(t, "▸ Clubs")
	wait := e.startPage(t, hold) // the page of Clubs, held in its read
	e.s.tidal.resetRbxNavigation()
	wait()
	if loc, _ := e.s.tidal.rbxPlace(); loc.key != "" || len(loc.path) != 0 {
		t.Fatalf("the late page of Clubs undid the reset: %+v", loc)
	}
	if got := e.playlistTitles(t); got[0] != "Tracks" {
		t.Fatalf("the source did not stay at the top: %v", got)
	}
}

// A client that gave up leaves a page that may be cut short (its dial failed with the request);
// it must not replace the rows of the page the deck still shows, so the DJ's next tap lands.
func TestRekordboxCanceledPageKeepsTheRowsOfTheShownPage(t *testing.T) {
	e, _ := newTreeEnv(t)
	e.playlistTitles(t)
	g := e.s.tidal
	g.rbxNav.mu.Lock()
	rows := slices.Clone(g.rbxNav.rows)
	g.rbxNav.mu.Unlock()
	if len(rows) == 0 {
		t.Fatal("the top has a folder row")
	}
	e.open(t, "▸ Clubs") // browse is in Clubs; the rows are still those of the top page
	dialRekordbox = func(ctx context.Context, _ net.IP, _ byte) (rbxLink, error) { return nil, ctx.Err() }
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/v1/users/1/playlists", nil).WithContext(ctx)
	cancel()
	g.rbxPlaylistsPage(httptest.NewRecorder(), req)
	g.rbxNav.mu.Lock()
	after, loc := slices.Clone(g.rbxNav.rows), g.rbxNav.loc
	g.rbxNav.mu.Unlock()
	if !reflect.DeepEqual(after, rows) {
		t.Fatalf("a canceled page replaced the rows: %+v, want %+v", after, rows)
	}
	if len(loc.path) != 1 || loc.path[0] != 1 {
		t.Fatalf("a canceled page moved the browse: %+v", loc)
	}
}

// The moves of the browse and the pages read for it, all at once, leave a place that is one of
// the places a DJ asked for (run with -race).
func TestRekordboxNavigationStateIsRaceFree(t *testing.T) {
	e, _ := newTreeEnv(t)
	e.playlistTitles(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); e.s.tidal.resetRbxNavigation() }()
		go func() {
			defer wg.Done()
			resp, err := http.Get(e.base + "/v1/users/1/playlists")
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}()
		go func() {
			defer wg.Done()
			body, _ := json.Marshal(map[string]any{"index": 1, "title": "▸ Clubs"})
			resp, err := http.Post(e.base+"/v1/enginex/rekordbox/nav", "application/json", bytes.NewReader(body))
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	loc, _ := e.s.tidal.rbxPlace()
	if !(loc.key == "" && len(loc.path) == 0) && !(len(loc.path) == 1 && loc.path[0] == 1) {
		t.Fatalf("a place nobody asked for: %+v", loc)
	}
}

// #434 review (E1): a Back that was issued from a nested page but answered after the DJ's first
// Back already moved the browse and the parent page was read again carries the same index and
// title as the parent's own Back. It must be refused, not take the browse up a second level.
func TestRekordboxDelayedBackOfAnOlderPageIsRefused(t *testing.T) {
	e, _ := newTreeEnv(t)
	e.open(t, "▸ Clubs")
	e.open(t, "▸ 2026") // inside 2026: "← Back|Opening|▸ Summer"
	if got := e.playlistTitles(t); strings.Join(got, "|") != "← Back|Opening|▸ Summer" {
		t.Fatalf("not inside 2026: %v", got)
	}
	var nav struct{ Page uint64 }
	// The client names the page it was shown: the answer to its last move.
	status, out := e.navigateOn(t, 0, "← Back", 0)
	if status != 200 {
		t.Fatalf("back: %d %s", status, out)
	}
	json.Unmarshal([]byte(out), &nav)
	if nav.Page == 0 {
		t.Fatalf("the answer names no page: %s", out)
	}
	stale := nav.Page - 1 // the page the first Back was issued from
	if got := e.playlistTitles(t); strings.Join(got, "|") != "← Back|Warm up|▸ 2026" {
		t.Fatalf("not inside Clubs: %v", got)
	}
	if status, _ := e.navigateOn(t, 0, "← Back", stale); status != 409 {
		t.Fatalf("a Back of an older page: %d", status)
	}
	if got := e.playlistTitles(t); strings.Join(got, "|") != "← Back|Warm up|▸ 2026" {
		t.Fatalf("the late Back moved the browse: %v", got)
	}
	// The page the client was shown is answered, and so is a client that names none.
	if status, _ := e.navigateOn(t, 0, "← Back", nav.Page); status != 200 {
		t.Fatalf("a Back of the shown page: %d", status)
	}
	if got := e.playlistTitles(t); got[0] != "Tracks" {
		t.Fatalf("not at the top: %v", got)
	}
}

// Reopening rejects a pre-reset page number without locking out a fresh root tap.
func TestRekordboxPageNumberFromBeforeAResetIsNotHeldAgainstANewPage(t *testing.T) {
	e, _ := newTreeEnv(t)
	e.playlistTitles(t)
	oldPage := navigateRekordboxPage(t, e, 1, "▸ Clubs", 0)
	e.s.tidal.resetRbxNavigation()
	e.playlistTitles(t)
	if status, out := e.navigateOn(t, 1, "▸ Clubs", oldPage); status != http.StatusConflict {
		t.Fatalf("an old page number after a reset: %d %s", status, out)
	}
	navigateRekordboxPage(t, e, 1, "▸ Clubs", 0)
	if got := strings.Join(e.playlistTitles(t), "|"); got != "← Back|Warm up|▸ 2026" {
		t.Fatalf("fresh root tap did not enter Clubs: %s", got)
	}
}

// The HTTP client may see either answer to a double Back, depending on which
// tap reaches the gateway first. Both must name the page installed next.
func TestRekordboxDuplicateBackSharesNextPage(t *testing.T) {
	for _, order := range []struct {
		name   string
		first  int
		second int
	}{
		{"earlier tap handled first", 0, 1},
		{"later tap handled first", 1, 0},
	} {
		t.Run(order.name, func(t *testing.T) {
			e, _ := newTreeEnv(t)
			e.open(t, "▸ Clubs")
			e.playlistTitles(t)
			childPage := navigateRekordboxPage(t, e, 2, "▸ 2026", 0)
			if got := e.playlistTitles(t); strings.Join(got, "|") != "← Back|Opening|▸ Summer" {
				t.Fatalf("not inside 2026: %v", got)
			}
			// Refreshing the current page does not invalidate its token.
			e.playlistTitles(t)
			var answers [2]uint64
			answers[order.first] = navigateRekordboxPage(t, e, 0, "← Back", childPage)
			answers[order.second] = navigateRekordboxPage(t, e, 0, "← Back", childPage)
			if got := e.playlistTitles(t); strings.Join(got, "|") != "← Back|Warm up|▸ 2026" {
				t.Fatalf("double Back moved more than one level: %v", got)
			}
			// The QML uses the answer to tap 1, even if the server saw it first.
			navigateRekordboxPage(t, e, 0, "← Back", answers[1])
			if answers[0] != answers[1] {
				t.Fatalf("same-page duplicate returned different tokens: %v", answers)
			}
			if got := e.playlistTitles(t); len(got) == 0 || got[0] != "Tracks" {
				t.Fatalf("deliberate Back did not reach the top: %v", got)
			}
		})
	}
}

func navigateRekordboxPage(t *testing.T, e *rbxEnv, i int, title string, page uint64) uint64 {
	t.Helper()
	status, out := e.navigateOn(t, i, title, page)
	if status != http.StatusOK {
		t.Fatalf("navigate %q with page %d: %d %s", title, page, status, out)
	}
	var nav struct{ Page uint64 }
	if err := json.Unmarshal([]byte(out), &nav); err != nil || nav.Page == 0 {
		t.Fatalf("navigate %q: expected a page token, got %q (%v)", title, out, err)
	}
	return nav.Page
}

// Reopen through the UI endpoint, show a new nested page with the same Back,
// and deliver the saved Back from before the reset.
func TestRekordboxDelayedBackAcrossResetIsRefused(t *testing.T) {
	e, _ := newTreeEnv(t)
	e.playlistTitles(t)
	oldClubsPage := navigateRekordboxPage(t, e, 1, "▸ Clubs", 0)
	e.playlistTitles(t)
	oldChildPage := navigateRekordboxPage(t, e, 2, "▸ 2026", oldClubsPage)
	e.playlistTitles(t)

	resp, err := http.Post(e.base+"/v1/enginex/ui?scope=rekordbox", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reopening rekordbox: %d", resp.StatusCode)
	}
	if got := e.playlistTitles(t); len(got) == 0 || got[0] != "Tracks" {
		t.Fatalf("the source did not reopen at the top: %v", got)
	}
	clubsPage := navigateRekordboxPage(t, e, 1, "▸ Clubs", 0)
	e.playlistTitles(t)
	childPage := navigateRekordboxPage(t, e, 2, "▸ 2026", clubsPage)
	const child = "← Back|Opening|▸ Summer"
	if got := strings.Join(e.playlistTitles(t), "|"); got != child {
		t.Fatalf("not inside the new 2026 page: %s", got)
	}
	if status, body := e.navigateOn(t, 0, "← Back", oldChildPage); status != http.StatusConflict {
		t.Errorf("old-session Back: got %d %s, want 409", status, body)
	}
	if got := strings.Join(e.playlistTitles(t), "|"); got != child {
		t.Fatalf("old-session Back moved the new browse to: %s", got)
	}
	navigateRekordboxPage(t, e, 0, "← Back", childPage)
	if got := strings.Join(e.playlistTitles(t), "|"); got != "← Back|Warm up|▸ 2026" {
		t.Fatalf("fresh Back did not return one level: %s", got)
	}
}
