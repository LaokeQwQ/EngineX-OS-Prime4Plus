package webui

// Browsing a rekordbox library's folders one level at a time (#434).
//
// Engine's streaming browser knows playlists and nothing else, so the deck shows the level of
// the library the DJ is in as one page of "playlists": its folders (the title starts with
// rbxFolderMark), the playlists it holds and, below the top, a row that goes back up (it starts
// with rbxUpMark). The UI mod sends the row a DJ opens to rbxNavigate and asks the browser to
// read the page again. Every row names the place it leads to as a whole path, so a tap moves to
// exactly what its row says and an out-of-date page can never leave the deck in a wrong place.

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	// rbxFolderMark starts the title of a row that opens a folder, rbxUpMark the one that
	// goes back up; the UI mod tells them from playlists by these.
	rbxFolderMark = "▸ "
	rbxUpMark     = "← "
	// rbxNavDepth bounds how deep a path grows: no library nests folders like this.
	rbxNavDepth = 32
)

// rbxLocation is where the browse is: a library (the computer's address, or a player's
// medium) and the folders opened inside it, outermost first. The zero value is the top, where
// every library shows its first level.
type rbxLocation struct {
	key  string
	path []uint32
}

func (l rbxLocation) in(folder uint32) rbxLocation {
	return rbxLocation{key: l.key, path: append(slices.Clone(l.path), folder)}
}

// up is the place above l: the library's own top has no row of its own, the top of all is
// where it goes.
func (l rbxLocation) up() rbxLocation {
	if len(l.path) <= 1 {
		return rbxLocation{}
	}
	return rbxLocation{key: l.key, path: slices.Clone(l.path[:len(l.path)-1])}
}

// rbxNavRow is a row of the page last sent that moves the browse: its place on the page, its
// title and where it leads.
type rbxNavRow struct {
	index  int
	title  string
	target rbxLocation
}

// rbxNavState is the browse's place and the rows of the page that was sent for it.
//
// A page is read while the browse can move: reading a level takes as long as the player or the
// computer needs, and a DJ can open a row, or choose the source again, in that time. gen counts
// those moves. A page read remembers the gen it started at and may record its rows only if the
// browse has not moved since, so a page that finished late (or that its client gave up on)
// never puts the browse back where it was.
type rbxNavState struct {
	mu   sync.Mutex
	loc  rbxLocation
	rows []rbxNavRow
	gen  uint64
	// rowsGen is the gen the rows were read at, resetGen the gen the last reset gave.
	rowsGen, resetGen uint64
}

// rbxPlace is where the browse is, and the count of moves to hand to setRbxPage with the page
// that is read for it.
func (g *tidalGateway) rbxPlace() (rbxLocation, uint64) {
	g.rbxNav.mu.Lock()
	defer g.rbxNav.mu.Unlock()
	return g.rbxNav.loc, g.rbxNav.gen
}

// resetRbxNavigation puts the browse back at the top: opening the source starts there.
func (g *tidalGateway) resetRbxNavigation() {
	g.rbxNav.mu.Lock()
	g.rbxNav.loc, g.rbxNav.rows = rbxLocation{}, nil
	g.rbxNav.gen++
	g.rbxNav.resetGen = g.rbxNav.gen
	g.rbxNav.mu.Unlock()
}

// setRbxPage records the rows of a page read for the place rbxPlace gave at gen. It reports
// whether they were kept: a page whose browse moved on meanwhile is dropped whole.
func (g *tidalGateway) setRbxPage(loc rbxLocation, rows []rbxNavRow, gen uint64) bool {
	g.rbxNav.mu.Lock()
	defer g.rbxNav.mu.Unlock()
	if g.rbxNav.gen != gen {
		return false
	}
	g.rbxNav.loc, g.rbxNav.rows, g.rbxNav.rowsGen = loc, rows, gen
	return true
}

// rbxNavList reports whether a rekordbox list id is a row that moves the browse and holds no
// tracks: a request for its tracks (a stale page, a client that does not know the rows) is a
// valid page with nothing in it.
func rbxNavList(list string) bool { return strings.HasPrefix(list, "nav:") }

func rbxNavFolderList(key string, folder uint32) string {
	return rbxListID(key, "nav:"+strconv.FormatUint(uint64(folder), 10))
}

func rbxNavUpList(key string, target uint32) string {
	return rbxListID(key, "nav:up:"+strconv.FormatUint(uint64(target), 10))
}

// rbxNavigateRequest is what the UI mod sends when a DJ opens a row: the row's place on the
// page and its title. The title is how a row is found again if the page shifted.
type rbxNavigateRequest struct {
	Index int    `json:"index"`
	Title string `json:"title"`
	// Page names the page the row was shown on: the number the answer to the client's last move
	// gave. A row of an older page is refused (a Back that was answered late would otherwise
	// match the Back of the page now shown). The first tap after a source open sends 0,
	// which names no page; a nonzero token belongs to the source session that issued it.
	Page uint64 `json:"page"`
}

// rbxNavigate moves the browse to where the row the DJ opened leads.
func (g *tidalGateway) rbxNavigate(w http.ResponseWriter, r *http.Request) {
	var req rbxNavigateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.Title == "" {
		fail(w, http.StatusBadRequest, errors.New("invalid rekordbox navigation"))
		return
	}
	if g.s.scope() != rekordboxScope {
		fail(w, http.StatusConflict, errors.New("rekordbox is not the source on show"))
		return
	}
	g.rbxNav.mu.Lock()
	defer g.rbxNav.mu.Unlock()
	if req.Page != 0 && (req.Page < g.rbxNav.resetGen || req.Page != g.rbxNav.rowsGen) {
		fail(w, http.StatusConflict, errors.New("rekordbox page is out of date"))
		return
	}
	found := -1
	for i, row := range g.rbxNav.rows {
		if row.index == req.Index && row.title == req.Title {
			found = i
			break
		}
	}
	if found < 0 { // the page shifted: the title alone, if it names one row
		for i, row := range g.rbxNav.rows {
			if row.title == req.Title {
				if found >= 0 {
					fail(w, http.StatusConflict, errors.New("rekordbox row is ambiguous"))
					return
				}
				found = i
			}
		}
	}
	if found < 0 {
		fail(w, http.StatusConflict, errors.New("rekordbox row is out of date"))
		return
	}
	target := g.rbxNav.rows[found].target
	// Until the next page is installed, both taps still refer to the same rows.
	// A duplicate must return the token for the pending page, not invalidate it.
	if g.rbxNav.rowsGen == g.rbxNav.gen || target.key != g.rbxNav.loc.key || !slices.Equal(target.path, g.rbxNav.loc.path) {
		g.rbxNav.loc = target
		g.rbxNav.gen++ // a page that is being read for the place left is out of date
	}
	respond(w, map[string]any{"ok": true, "page": g.rbxNav.gen})
}
