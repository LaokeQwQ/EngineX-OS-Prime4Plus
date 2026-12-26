package webui

// #580: the search finds the libraries of the rekordbox source. A player's stick is searched in the export the deck
// already holds, so a letter costs no request to the player (at most one look in ten seconds whether the export is
// still the same). A computer's collection is read once, in the background, when the source is opened or searched,
// and searched in memory; the read is put down for a load, a list, an analysis or a cover.

import (
	"context"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

var (
	rbxSearchAgain = 2 * time.Second  // the answer to a question asked this long ago still stands
	rbxSearchSeen  = 10 * time.Second // a player is asked again whether its export changed after this
	rbxSearchNone  = time.Minute      // an empty slot is left alone this long (opening the source looks at it at once)
	rbxSearchFresh = 2 * time.Minute  // a computer's collection is read again after this, at the next search
	rbxSearchWait  = 12 * time.Second // the first letters wait this long for a computer's titles
	rbxArtWaiters  atomic.Int32       // covers that wait for the computer's session
)

// rbxQuotes are written one way before a text is taken apart, rbxLetters after: letters that carry no mark to take off.
var (
	rbxQuotes  = strings.NewReplacer("’", "'", "‘", "'", "´", "'", "`", "'")
	rbxLetters = strings.NewReplacer("ø", "o", "æ", "ae", "œ", "oe", "đ", "d", "ł", "l", "ß", "ss", "ı", "i", "ħ", "h", "ŧ", "t")
)

// rbxFold is a text as the search compares it: without capitals and without the accents of Latin and Greek letters (and
// full-width and ligature forms written plainly). Marks of other scripts are letters' own and stay.
func rbxFold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	marked := false // the letter before takes accents
	for _, r := range norm.NFKD.String(rbxQuotes.Replace(s)) {
		if r >= 0x300 && r <= 0x36f && marked {
			continue
		}
		marked = r < unicode.MaxASCII && unicode.IsLetter(r) || r >= unicode.MaxASCII && unicode.In(r, unicode.Latin, unicode.Greek)
		b.WriteRune(unicode.ToLower(r))
	}
	return rbxLetters.Replace(b.String())
}

// rbxCatalog is what a search looks at: a library's rows and, row for row, their title, artist, album, label and genre
// folded. The fields are apart, so that no word is found across two of them.
type rbxCatalog struct {
	once sync.Once
	rows []prolink.RekordboxTrack
	text []string // begins with the folded title
}

func (c *rbxCatalog) fill(rows []prolink.RekordboxTrack) {
	c.rows, c.text = rows, make([]string, len(rows))
	for i, t := range rows {
		c.text[i] = rbxFold(t.Title) + "\x00" + rbxFold(t.Artist+"\x00"+t.Album+"\x00"+t.Label+"\x00"+t.Genre)
	}
}

// find appends the rows that have every word, in any order.
func (c *rbxCatalog) find(key string, words []string, hits []rbxHit) []rbxHit {
next:
	for i, text := range c.text {
		for _, w := range words {
			if !strings.Contains(text, w) {
				continue next
			}
		}
		title, _, _ := strings.Cut(text, "\x00")
		hits = append(hits, rbxHit{key: key, title: title, row: c.rows[i]})
	}
	return hits
}

// rbxHit is a track a search found, its library and its folded title.
type rbxHit struct {
	key, title string
	row        prolink.RekordboxTrack
}

// rbxSearchKept is the answer of the last search: Engine asks for six pages of it at once, for every letter.
type rbxSearchKept struct {
	sync.Mutex
	what       string
	at         time.Time
	hits       []rbxHit
	unreadable bool
}

// rbxMediaNone remembers the slots of a player that hold no export, so that a letter does not ask them again.
var rbxMediaNone = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

// rbxMediumCatalog is a player's medium as a search looks at it (nil: it has no export that can be read).
func rbxMediumCatalog(ctx context.Context, address string, slot byte) *rbxCatalog {
	key := rbxMediaKey(address, slot)
	rbxMediaLibs.Lock()
	lib := rbxMediaLibs.m[key]
	rbxMediaLibs.Unlock()
	if lib.lib == nil || time.Since(lib.seen) > rbxSearchSeen {
		rbxMediaNone.Lock()
		none := rbxMediaNone.at[key]
		rbxMediaNone.Unlock()
		if lib.lib == nil && time.Since(none) < rbxSearchNone {
			return nil
		}
		dial, cancel := context.WithTimeout(ctx, rbxProbeTime)
		defer cancel()
		switch link, err := openMedia(dial, net.ParseIP(address), slot); {
		case err == nil:
			lib = link.rbxMediaLib
		case lib.lib != nil: // not answered in time: the export that was read is what there is
		default:
			if ctx.Err() == nil {
				rbxMediaNone.Lock()
				if len(rbxMediaNone.at) > 32 {
					clear(rbxMediaNone.at)
				}
				rbxMediaNone.at[key] = time.Now()
				rbxMediaNone.Unlock()
			}
			return nil
		}
	}
	lib.search.once.Do(func() {
		m := &mediaLink{rbxMediaLib: lib}
		rows, _ := m.Tracks()
		lib.search.fill(rows)
	})
	return lib.search
}

// rbxComputerIndex is the computer's collection for the search, and the values that only some sort orders ask for.
type rbxComputerIndex struct {
	mu      sync.Mutex
	ip      string
	catalog *rbxCatalog // the newest read that has the names; nil until then
	named   chan struct{}
	started time.Time
	reading bool
	columns map[string]map[uint32]string // sort role -> values by track id, of this catalog
}

// rbxCatalogReader is a link that reads a collection piece by piece (a computer's).
type rbxCatalogReader interface {
	ReadCatalog(*prolink.RekordboxCatalog, func() bool) error
}

// rbxWanted is whether something else waits for the computer's one session: a list, a load, an analysis or a cover.
func rbxWanted() bool {
	rbxArtTurn.Lock()
	defer rbxArtTurn.Unlock()
	return rbxArtTurn.claims > 0 || rbxArtWaiters.Load() > 0
}

// rbxIndexStart reads the computer's collection in the background, unless that was done a short while ago. It returns
// what closes when the titles are there, or the read gave up.
func (g *tidalGateway) rbxIndexStart(ip string) <-chan struct{} {
	x := &g.rbxIndex
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.ip != ip {
		x.ip, x.catalog, x.columns, x.reading, x.started = ip, nil, nil, false, time.Time{}
	}
	if x.reading || x.catalog != nil && time.Since(x.started) < rbxSearchFresh {
		return x.named
	}
	x.reading, x.started, x.named = true, time.Now(), make(chan struct{})
	named := x.named
	if x.catalog != nil { // the one there is answers while it is read again
		named = make(chan struct{})
		close(named)
	}
	rbxAnalysisJobs.Add(1) // as the other work on a library's session, so that the tests wait for it
	go func(named chan struct{}) {
		defer rbxAnalysisJobs.Done()
		g.rbxIndexRead(ip, named)
	}(x.named)
	return named
}

func (g *tidalGateway) rbxIndexRead(ip string, named chan struct{}) {
	start, read, fails := time.Now(), &prolink.RekordboxCatalog{}, 0
	closed := false
	publish := func() {
		rows := slices.Clone(read.Tracks)
		c := &rbxCatalog{}
		c.once.Do(func() { c.fill(rows) })
		x := &g.rbxIndex
		x.mu.Lock()
		if x.ip == ip {
			x.catalog, x.columns = c, nil
		}
		x.mu.Unlock()
		if !closed {
			close(named)
			closed = true
		}
	}
	defer func() {
		x := &g.rbxIndex
		x.mu.Lock()
		if x.ip == ip {
			x.reading = false
			if !read.Done() {
				x.started = time.Time{} // read again at the next search
			}
		}
		x.mu.Unlock()
		if !closed {
			close(named)
		}
		log.Printf("stream-sync: rekordbox search index rows=%d whole=%v in=%s", len(read.Tracks), read.Done(), time.Since(start).Round(time.Millisecond))
	}()
	published := false
	for !read.Done() && fails < 4 {
		select {
		case <-g.s.closed:
			return
		default:
		}
		if !g.s.rekordboxAvailable(ip) || time.Since(start) > 5*time.Minute {
			return
		}
		if rbxWanted() || !rbxSession.TryLock() {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		link, err := g.s.rbxDial(ctx, ip)
		if err == nil {
			if l, ok := link.(rbxCatalogReader); ok {
				err = l.ReadCatalog(read, rbxWanted)
			} else {
				var rows []prolink.RekordboxTrack
				if rows, err = link.Tracks(); err == nil {
					read.Complete(rows)
				}
			}
			link.Close()
		}
		cancel()
		rbxSession.Unlock()
		if err != nil {
			fails++
			time.Sleep(200 * time.Millisecond)
		}
		if read.Named() && (!published || read.Done()) {
			publish()
			published = true
		}
	}
}

// rbxIndexNamed is the computer's collection for a search, waiting for its titles (nil: they could not be read).
func (g *tidalGateway) rbxIndexNamed(ctx context.Context, ip string) *rbxCatalog {
	select {
	case <-g.rbxIndexStart(ip):
	case <-ctx.Done():
	case <-time.After(rbxSearchWait):
	}
	g.rbxIndex.mu.Lock()
	defer g.rbxIndex.mu.Unlock()
	if g.rbxIndex.ip != ip {
		return nil
	}
	return g.rbxIndex.catalog
}

// rbxIndexColumn gives a computer's hits the value their sort order goes by, where the collection's read does not have
// it: the ratings, the comments and the dates, asked for once when a search is sorted by one.
func (g *tidalGateway) rbxIndexColumn(ctx context.Context, ip, role string, hits []rbxHit) {
	if role != "rating" && role != "comment" && role != "dateimported" {
		return
	}
	g.rbxIndex.mu.Lock()
	values := g.rbxIndex.columns[role]
	g.rbxIndex.mu.Unlock()
	if values == nil {
		var rows []prolink.RekordboxTrack
		for _, h := range hits {
			if h.key == ip {
				rows = append(rows, h.row)
			}
		}
		if len(rows) == 0 {
			return
		}
		release := rbxClaim()
		rbxSession.Lock()
		link, err := g.s.rbxDial(ctx, ip)
		if err == nil {
			if l, ok := link.(interface {
				Ratings(uint32, bool) (map[uint32]int, error)
			}); ok && role == "rating" {
				var stars map[uint32]int
				stars, err = l.Ratings(0, true)
				values = map[uint32]string{}
				for id, n := range stars {
					values[id] = strconv.Itoa(n)
				}
			}
			if l, ok := link.(rbxColumnLink); ok && role != "rating" {
				values, err = l.Column(0, true, rbxValueRoles[role])
			}
			link.Close()
		}
		rbxSession.Unlock()
		release()
		if err != nil || values == nil {
			return
		}
		g.rbxIndex.mu.Lock()
		if g.rbxIndex.ip == ip {
			if g.rbxIndex.columns == nil {
				g.rbxIndex.columns = map[string]map[uint32]string{}
			}
			g.rbxIndex.columns[role] = values
		}
		g.rbxIndex.mu.Unlock()
	}
	for i := range hits {
		if hits[i].key != ip {
			continue
		}
		v := values[hits[i].row.ID]
		switch role {
		case "rating":
			hits[i].row.Rating, _ = strconv.Atoi(v)
		case "comment":
			hits[i].row.Comment = v
		case "dateimported":
			hits[i].row.Added = v
		}
	}
}

// rbxSortHits orders what a search found as the sort menu says: without a choice by title, and rows with the same value
// stay in that order.
func rbxSortHits(hits []rbxHit, role, order string) []rbxHit {
	at := make([]int, len(hits))
	for i := range at {
		at[i] = i
	}
	slices.SortStableFunc(at, func(a, b int) int { return strings.Compare(hits[a].title, hits[b].title) })
	rows := make([]prolink.RekordboxTrack, len(hits))
	for n, i := range at {
		rows[n] = hits[i].row
		rows[n].ID = uint32(n) + 1 // libraries have the same numbers: the row's place in this order stands for it
	}
	rows = sortRbxRows("", 0, rows, role, order)
	sorted := make([]rbxHit, len(rows))
	for j, t := range rows {
		sorted[j] = hits[at[t.ID-1]]
	}
	return sorted
}

// rbxSearchPlayers are the players on the link that may have an export, and whether each was seen with one. Not
// rbxPlayers: that goes by a look at the media at most ten seconds old, which a unit that asks seldom does not have,
// and the first letter after a pause would find nothing of the player.
func (s *Server) rbxSearchPlayers() (out []prolink.Device, seen []bool) {
	s.uiMu.Lock()
	on := s.loadUI().ProlinkShare
	s.uiMu.Unlock()
	if !on {
		return nil, nil
	}
	for _, d := range s.mergedDevices() {
		name := strings.ToUpper(d.Name)
		if d.Number < 1 || d.Number > 6 || prolink.IsRekordbox(d) || !strings.HasPrefix(name, "CDJ") && !strings.HasPrefix(name, "XDJ") ||
			time.Since(d.LastSeen) > prolink.DeviceTimeout || net.ParseIP(d.Address) == nil ||
			slices.ContainsFunc(out, func(o prolink.Device) bool { return o.Address == d.Address }) {
			continue
		}
		rbxMediaReady(d.Address) // keeps the look going
		rbxMediaChecks.Lock()
		p := rbxMediaChecks.m[d.Address]
		out, seen = append(out, d), append(seen, p != nil && !p.seen.IsZero())
		rbxMediaChecks.Unlock()
	}
	slices.SortFunc(out, func(a, b prolink.Device) int { return int(a.Number) - int(b.Number) })
	return out, seen
}

// rbxSearchComputer is the address of the computer with rekordbox a search looks in: the one that is offered now, or
// the one whose collection was read and that is still on the link (the same lapse as for a player).
func (g *tidalGateway) rbxSearchComputer() string {
	if host := g.s.rekordboxHost(); host != nil {
		return host.IP
	}
	g.rbxIndex.mu.Lock()
	ip := g.rbxIndex.ip
	g.rbxIndex.mu.Unlock()
	for _, d := range g.s.mergedDevices() {
		if ip != "" && d.Address == ip && prolink.IsRekordbox(d) && time.Since(d.LastSeen) <= prolink.DeviceTimeout {
			return ip
		}
	}
	return ""
}

// rbxSearchHits is every track of the source's libraries that has the query's words, and whether a library that
// should have been searched could not be read. The answer of a moment ago is given again for the same question.
func (g *tidalGateway) rbxSearchHits(ctx context.Context, query, role, order string) (hits []rbxHit, unreadable bool) {
	words := strings.Fields(rbxFold(query))
	if len(words) == 0 {
		return nil, false
	}
	what := strings.Join(words, " ") + "\x00" + role + "\x00" + order
	k := &g.rbxFound
	k.Lock()
	defer k.Unlock()
	if k.what == what && time.Since(k.at) < rbxSearchAgain {
		return k.hits, k.unreadable
	}
	defer func() {
		if ctx.Err() == nil { // a search whose letters were overtaken may be cut short
			k.what, k.at, k.hits, k.unreadable = what, time.Now(), hits, unreadable
		}
	}()
	computer := g.rbxSearchComputer()
	if computer != "" {
		if c := g.rbxIndexNamed(ctx, computer); c != nil {
			hits = c.find(computer, words, hits)
		} else {
			unreadable = ctx.Err() == nil
		}
	}
	players, seen := g.s.rbxSearchPlayers()
	for i, d := range players {
		read := false
		for _, slot := range []byte{3, 2} {
			if c := rbxMediumCatalog(ctx, d.Address, slot); c != nil {
				hits, read = c.find(rbxMediaKey(d.Address, slot), words, hits), true
			}
		}
		unreadable = unreadable || seen[i] && !read && ctx.Err() == nil
	}
	if computer != "" {
		g.rbxIndexColumn(ctx, computer, role, hits)
	}
	return rbxSortHits(hits, role, order), unreadable
}

// rbxSearchPage registers the rows of one page of hits, like the rows of a list, so that they load like those. found
// is everything the search found, and first whether this is its first page: what the sort menu is told comes from them.
func (g *tidalGateway) rbxSearchPage(role string, hits, found []rbxHit, first bool) []any {
	items := make([]any, 0, len(hits))
	shown := make(map[int64]prolink.RekordboxTrack, len(hits))
	admitted := make([]trackRef, 0, len(hits))
	var computer []rbxPrefetchTarget
	ip := ""
	for _, h := range hits {
		_, slot := rbxMedia(h.key)
		ref := rbxTrackRef(h.key, slot, h.row)
		id := g.addTrack(ref)
		if id == 0 {
			continue
		}
		admitted = append(admitted, ref)
		shown[id] = h.row
		if slot == 0 {
			ip = h.key
			computer = append(computer, rbxPrefetchTarget{id: id, tid: h.row.ID})
		}
		items = append(items, g.rowJSON(id, ref.track))
	}
	g.prewarmArt(admitted)
	if first || len(shown) > 0 { // Engine asks for pages past the end too: they say nothing about the list
		medium := slices.ContainsFunc(found, func(h rbxHit) bool { _, slot := rbxMedia(h.key); return slot != 0 })
		g.rbxShown.note("search", false, medium, role, shown)
	}
	if len(computer) > 0 {
		g.rbxSearchPrefetch(ip, computer)
	}
	return items
}

// rbxSearchPrefetch reads the analysis of the first rows a computer's search shows, once the typing has stopped, so
// that a load from them is as quick as from a list.
func (g *tidalGateway) rbxSearchPrefetch(ip string, targets []rbxPrefetchTarget) {
	ctx := g.rbxBrowse.begin()
	g.rbxBrowse.enqueue(ctx, func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(1500 * time.Millisecond):
		}
		g.rbxPrefetch(ctx, ip, targets[:min(len(targets), 16)])
	})
}

// rbxSearch answers Engine's search while the rekordbox source is browsed. Engine asks for further pages of what it
// found; they come from the same hits.
func (g *tidalGateway) rbxSearch(w http.ResponseWriter, r *http.Request, query string) {
	role, order := g.streamSort(r)
	hits, unreadable := g.rbxSearchHits(r.Context(), query, role, order)
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		limit = 50
	}
	offset = max(0, min(offset, len(hits)))
	end := min(len(hits), offset+min(limit, 500))
	items := g.rbxSearchPage(role, hits[offset:end], hits, offset == 0)
	total := len(hits) - (end - offset - len(items))
	if len(hits) == 0 && unreadable && offset == 0 {
		items = g.trackItems("", false, []providers.Track{{Provider: listNoticeProvider, ID: "rekordbox-search", Title: g.s.rbxText("unreadable")}})
		total = len(items)
	}
	empty := map[string]any{"limit": 10, "offset": 0, "totalNumberOfItems": 0, "items": []any{}}
	respond(w, map[string]any{"tracks": map[string]any{"limit": limit, "offset": offset, "totalNumberOfItems": total, "items": items},
		"playlists": empty, "albums": empty, "artists": empty})
}
