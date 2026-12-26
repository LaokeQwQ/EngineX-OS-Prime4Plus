package webui

// The lists of the DJ's streaming services and servers on a CDJ, with the songs that are not on the unit. A song is fetched when the CDJ
// takes it, before everything else, and the CDJ reads it while it still comes in: how long it will be is known from the first moment. Its
// waveform and grid need the whole song, so they are there a little after it, and the first songs of a list that is opened are fetched
// ahead. Only sources that hand out plain files of the DJ's own account or server are here (openSource): the songs of the others appear
// when they are on the unit.

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

const (
	cdjListsMost  = 60               // of one source
	cdjListSongs  = 5000             // of one list
	cdjSongsMost  = 5000             // of all lists, beyond that those that nobody has opened lately are asked for anew when somebody opens them
	cdjListsAgain = 10 * time.Minute // the songs of a list
	cdjNamesAgain = 2 * time.Minute  // which lists there are
	cdjNoneAgain  = 20 * time.Second // whether there is a source by now: the DJ signs in or adds a server beside the CDJ
	cdjListWait   = 20 * time.Second // the longest a service has for its answer
	cdjFetchAhead = 3                // songs of an opened list, one after the other
	cdjFetchAgain = 30 * time.Second // a song that could not be fetched is not asked for again before that
	cdjStalled    = 10 * time.Second // without a new byte the CDJ is told that it cannot read on
	cdjFetchMost  = 2                // songs that come in at once, for all players together
	cdjLetGo      = 30 * time.Second // a song on its way ends when no player took it, read it or said that it has it loaded for that long
	cdjPutBack    = 3 * time.Second  // the same when another one waits for its place; a player says what it has loaded five times a second
)

// cdjRemote is where a song is that is not on the unit.
type cdjRemote struct {
	track   providers.Track
	session string
	shelf   string
}

// cdjSource is one service or server.
type cdjSource struct {
	id, name string
	session  string
	lists    func(context.Context) ([]providers.Playlist, error)
	tracks   func(context.Context, string) ([]providers.Track, error)
}

// cdjList is one list of a source. Its songs are asked for when a player opens it.
type cdjList struct {
	from    *cdjSource
	id      string
	name    string
	key     string
	tracks  []providers.Track
	ids     []uint32 // of tracks, 0 for one that is not offered
	loaded  time.Time
	opened  time.Time
	loading chan struct{} // closed when the answer is there, nil: nobody asks
}

type cdjLists struct {
	all     []*cdjList // under cdjStreams.mu, like everything here
	next    time.Time  // when the sources are asked again
	reading bool
	paths   map[uint32]cdjHere   // songs that were fetched and are no part of the Offline Library
	fetches map[uint32]*cdjFetch // on their way
	refused map[uint32]time.Time
	turns   int      // how many have their turn: fetches, and those of before that were ended and are not over yet
	near    []uint32 // to be fetched ahead: the first songs of the list that a player looks at
	ahead   bool     // somebody does
	watched bool     // watchFetches is there
}

// cdjSources are the sources now. It can ask a service for a new token.
func (s *Server) cdjSources() []*cdjSource {
	var out []*cdjSource
	g := s.tidal
	if g == nil || s.jobs == nil {
		return nil
	}
	for _, name := range []string{"soundcloud", "netease"} {
		if s.scopeOff(name) {
			continue
		}
		for _, v := range g.sourcesFor(name) {
			if v.Provider != name || v.Guest || !openSource(name) {
				continue
			}
			out = append(out, &cdjSource{id: name, name: offlineServiceDefs[slices.IndexFunc(offlineServiceDefs, func(d offlineServiceDef) bool { return d.ID == name })].Name, session: v.ID,
				lists: func(ctx context.Context) ([]providers.Playlist, error) { return g.browseLists(ctx, v) },
				tracks: func(ctx context.Context, id string) ([]providers.Track, error) {
					return g.browseTracks(ctx, v.Provider, v.ID, v.p, id)
				}})
			break
		}
	}
	for _, k := range serverKinds {
		for _, e := range s.servers(k) {
			p := s.serverProvider(e)
			out = append(out, &cdjSource{id: "server-" + e.ID, name: e.Name, session: e.Scope(), lists: p.Playlists, tracks: func(ctx context.Context, id string) ([]providers.Track, error) {
				tracks, err := p.PlaylistTracks(ctx, id)
				if e.qualified() {
					tracks = serverTracksOf(e, tracks)
				}
				return tracks, err
			}})
		}
	}
	return out
}

// scopeOff reports a service that the DJ took off the list of Sources.
func (s *Server) scopeOff(name string) bool {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return !slices.Contains(s.loadUI().Sources, name)
}

// readLists asks the sources for their lists, in the background and only while a player is on the link.
func (c *cdjStreams) readLists() {
	defer c.wg.Done()
	var all []*cdjList
	failed := map[string]bool{}
	sources := c.sources()
	for _, src := range sources {
		ctx, cancel := context.WithTimeout(c.ctx, cdjListWait)
		lists, err := src.lists(ctx)
		cancel()
		if err != nil && len(lists) == 0 {
			failed[src.id] = true
			log.Printf("stream-sync: cdj: the lists of a source did not come: %v", linkErrText(err))
			continue
		}
		for _, p := range lists[:min(len(lists), cdjListsMost)] {
			all = append(all, &cdjList{from: src, id: p.ID, name: p.Title, key: offlinePlaylistKey(src.id, p.ID)})
		}
	}
	defer c.rebuild()
	c.mu.Lock()
	defer c.mu.Unlock()
	old := map[string]*cdjList{}
	for _, l := range c.lists.all {
		old[l.key] = l
	}
	for i, l := range all {
		if was := old[l.key]; was != nil {
			was.from, was.name = l.from, l.name
			all[i] = was
		}
	}
	for _, l := range c.lists.all { // a source that does not answer now keeps what it had
		if failed[l.from.id] && slices.ContainsFunc(sources, func(s *cdjSource) bool { return s.id == l.from.id }) {
			all = append(all, l)
		}
	}
	c.lists.all, c.lists.next, c.lists.reading = all, time.Now().Add(cdjNamesAgain), false
	if len(failed) > 0 || len(sources) == 0 {
		c.lists.next = time.Now().Add(cdjNoneAgain)
	}
}

// wantLists starts readLists when it is time. Caller holds c.mu.
func (c *cdjStreams) wantListsLocked(now time.Time) {
	if c.lists.reading || now.Before(c.lists.next) || c.ctx.Err() != nil || c.s.prolinkExport == nil || !c.s.prolinkExport.HasPlayers() {
		return
	}
	c.lists.reading = true
	c.wg.Add(1)
	go c.readLists()
}

// readList asks for the songs of one list. What it had stays when the source does not answer.
func (c *cdjStreams) readList(l *cdjList) {
	defer c.wg.Done()
	ctx, cancel := context.WithTimeout(c.ctx, cdjListWait)
	defer cancel()
	tracks, err := l.from.tracks(ctx, l.id)
	tracks = tracks[:min(len(tracks), cdjListSongs)]
	here := map[string]cdjHere{}
	if c.s.jobs != nil {
		gen := c.s.jobs.NASGen()
		for _, t := range tracks {
			if h, ok := c.hereOf(c.s.jobs.FileAt(t, gen)); ok {
				here[offlineTrackKey(t.Provider, t.ID)] = h
			}
		}
	}
	ids := make([]uint32, len(tracks))
	for part := 0; part < len(tracks); part += 250 {
		c.mu.Lock()
		for i, t := range tracks[part:min(part+250, len(tracks))] {
			if t.ID != "" && !t.PreviewOnly && openSource(t.Provider) {
				ids[part+i] = c.idOf(offlineTrackKey(t.Provider, t.ID))
			}
		}
		c.mu.Unlock()
	}
	c.mu.Lock()
	if err == nil || len(tracks) > 0 {
		l.tracks, l.ids, l.loaded = tracks, ids, time.Now()
	} else {
		log.Printf("stream-sync: cdj: the songs of a list did not come: %v", linkErrText(err))
	}
	for key, h := range here {
		c.lists.keepPath(c.idOf(key), h)
	}
	c.lists.dropLocked(l, time.Now())
	c.mu.Unlock()
	c.rebuild()
	c.mu.Lock()
	close(l.loading)
	l.loading = nil
	c.mu.Unlock()
}

// dropLocked lets go of the songs of lists that nobody has opened for a while when there are too many. Caller holds c.mu.
func (l *cdjLists) dropLocked(but *cdjList, now time.Time) {
	n := 0
	for _, v := range l.all {
		n += len(v.tracks)
	}
	for n > cdjSongsMost {
		var oldest *cdjList
		for _, v := range l.all {
			if v != but && len(v.tracks) > 0 && now.Sub(v.opened) > cdjListsAgain && (oldest == nil || v.opened.Before(oldest.opened)) {
				oldest = v
			}
		}
		if oldest == nil {
			return
		}
		n -= len(oldest.tracks)
		oldest.tracks, oldest.ids, oldest.loaded = nil, nil, time.Time{}
	}
}

// cdjHere is the file of a song as it was found.
type cdjHere struct {
	path string
	size int64
	mod  time.Time
	ext  string // as a player gets it, like long and pieces: kindOf
	long int64

	pieces bool
}

func (c *cdjStreams) hereOf(path string) (cdjHere, bool) {
	if path == "" {
		return cdjHere{}, false
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return cdjHere{}, false
	}
	h := cdjHere{path: path, size: st.Size(), mod: st.ModTime()}
	h.ext, h.long, h.pieces = c.kindOf(path, st)
	return h, h.ext != ""
}

func (l *cdjLists) keepPath(id uint32, h cdjHere) {
	if l.paths == nil {
		l.paths = map[uint32]cdjHere{}
	}
	l.paths[id] = h
}

// shelve puts the lists on the shelves of their sources, and their songs on the card.
func (p *cdjPlan) shelve(shelves *[]cdjShelf, add func(*cdjSong, rekordbox.Track)) {
	for _, list := range p.lists {
		if len(list.tracks) == 0 && !list.loaded.IsZero() {
			continue // it is empty
		}
		i := slices.IndexFunc(*shelves, func(s cdjShelf) bool { return s.id == list.from.id })
		if i < 0 {
			i = len(*shelves)
			*shelves = append(*shelves, cdjShelf{id: list.from.id, name: list.from.name})
		}
		shelf := &(*shelves)[i]
		shown := cdjShown{key: list.key, name: list.name}
		for i, t := range list.tracks {
			id := list.ids[i]
			if id == 0 {
				continue
			}
			shown.tracks = append(shown.tracks, id)
			if p.local.songs[id] != nil {
				continue // on the unit
			}
			song := &cdjSong{id: id, title: t.Title, artist: offlineTrackArtist(t), seconds: float64(t.DurationMS) / 1000, remote: &cdjRemote{track: t, session: list.from.session, shelf: list.from.id}}
			ext, size := ".mp3", int64(0)
			if h := p.paths[id]; h.path != "" {
				song.path, song.size, song.mod, song.pieces = h.path, h.size, h.mod, h.pieces
				ext, size = h.ext, h.long
			} else if f, ok := p.coming[id]; ok {
				ext, size = f.ext, f.size
			}
			row := cdjTrack(id, list.from.id, song.artist, song.title, ext)
			row.Album, row.BPM, row.Key, row.Duration, row.FileSize = t.Album, t.BPM, cdjKey(t.Key), song.seconds, size
			add(song, row)
		}
		if at := slices.IndexFunc(shelf.lists, func(s cdjShown) bool { return s.key == list.key }); at < 0 {
			shelf.lists = append(shelf.lists, shown)
		} else if !list.loaded.IsZero() {
			shelf.lists[at] = shown
		}
	}
}

// Opened: a player looks at a list. A list whose songs are not known yet gets them, within wait if it can, and what the player is likely
// to load is fetched and prepared.
func (c *cdjStreams) Opened(list uint32, wait time.Duration) {
	c.Library()
	c.mu.Lock()
	var loading chan struct{}
	for _, l := range c.lists.all {
		if c.ids["list "+l.key] != list {
			continue
		}
		l.opened = time.Now()
		if l.loading == nil && time.Since(l.loaded) > cdjListsAgain && c.ctx.Err() == nil {
			l.loading = make(chan struct{})
			c.wg.Add(1)
			go c.readList(l)
		}
		if l.loaded.IsZero() {
			loading = l.loading
		}
	}
	c.mu.Unlock()
	if loading != nil {
		t := time.NewTimer(wait)
		select {
		case <-loading:
		case <-t.C:
		case <-c.ctx.Done():
		}
		t.Stop()
	}
	c.mu.Lock()
	var tracks []uint32 // none for a folder: the list that was open is not any more
	if c.lib != nil {
		for _, p := range c.lib.Playlists {
			if p.ID == list && !p.Folder {
				tracks = p.Tracks
			}
		}
	}
	c.lists.near = nil
	for _, id := range tracks {
		if song := c.songs[id]; song != nil && song.path == "" && len(c.lists.near) < cdjFetchAhead && !c.noAhead {
			c.lists.near = append(c.lists.near, id)
		}
	}
	start := len(c.lists.near) > 0 && !c.lists.ahead && c.ctx.Err() == nil
	if start {
		c.lists.ahead = true
		c.wg.Add(1)
	}
	c.dealLocked()
	c.mu.Unlock()
	if start {
		go c.fetchAhead()
	}
	for i := min(cdjAhead, len(tracks)) - 1; i >= 0; i-- { // the last one asked for goes first
		c.prepare(tracks[i], false)
	}
}

// fetchAhead fetches the first songs of the list that a player looks at, one after the other.
func (c *cdjStreams) fetchAhead() {
	defer c.wg.Done()
	left := map[uint32]bool{} // it cannot be had
	for {
		c.mu.Lock()
		i := slices.IndexFunc(c.lists.near, func(id uint32) bool {
			song := c.songs[id]
			return song != nil && song.path == "" && !left[id] && time.Since(c.lists.refused[id]) >= cdjFetchAgain
		})
		if i < 0 || c.ctx.Err() != nil || !c.players() {
			c.lists.ahead = false
			c.mu.Unlock()
			return
		}
		id := c.lists.near[i]
		c.mu.Unlock()
		f := c.fetch(id, true)
		if f == nil {
			left[id] = true
			continue
		}
		<-f.done // it ends with the service
	}
}

func (s *Server) cdjPlayers() bool { return s.prolinkExport != nil && s.prolinkExport.HasPlayers() }

// Loading: a player takes this song now. It waits until the song can be read, no longer than wait, and reports whether it can.
func (c *cdjStreams) Loading(id uint32, wait time.Duration) bool {
	song := c.song(id)
	if song == nil {
		return false
	}
	if song.path != "" {
		c.prepare(id, true)
		return true
	}
	f := c.fetch(id, false)
	if f == nil { // it cannot be had, or has become whole just now
		if song = c.song(id); song == nil || song.path == "" {
			return false
		}
		c.prepare(id, true)
		return true
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-f.begun:
	case <-t.C:
	case <-c.ctx.Done():
	}
	f.mu.Lock()
	can, over := (f.file != nil || f.over) && f.err == nil, f.over
	f.mu.Unlock()
	if !can && over { // what was read along was not the whole song, but another try brought it
		song = c.song(id)
		can = song != nil && song.path != ""
	}
	return can
}

// Open is the song's own file, or what of it has come in.
func (c *cdjStreams) Open(id uint32) (prolink.StreamAudio, error) {
	song := c.song(id)
	if song == nil {
		return nil, os.ErrNotExist
	}
	if song.path == "" {
		if f := c.fetch(id, false); f != nil {
			if a, err := f.open(); !errors.Is(err, errWhole) {
				return a, err
			}
		}
		if song = c.song(id); song == nil || song.path == "" { // it has not become whole just now: it cannot be had
			return nil, os.ErrNotExist
		}
	}
	f, err := os.Open(song.path)
	if errors.Is(err, os.ErrNotExist) && song.remote != nil { // it went to make room, and is fetched anew
		c.mu.Lock()
		if c.lists.paths[id].path == song.path {
			delete(c.lists.paths, id)
		}
		c.mu.Unlock()
		c.rebuild()
		if f := c.fetch(id, false); f != nil {
			if a, err := f.open(); !errors.Is(err, errWhole) {
				return a, err
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if c.s.jobs != nil && c.s.jobs.p.Deemix != nil {
		c.s.jobs.p.Deemix.MarkUsed(song.path) // what trims the downloads takes it last; it does not take a file that is open at all
	}
	return cdjFileOf(f, song.pieces)
}

// coming reports a song that is on its way.
func (l *cdjLists) coming(c *cdjStreams, id uint32) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return l.fetches[id] != nil
}

// cdjFetch is a song that is on its way to the unit. The file it is written to is read along: it grows from its start, and stays what it is
// when the finished song gets its name, its cover and its tags.
type cdjFetch struct {
	begun, done chan struct{}
	turn        chan struct{} // closed when it may begin
	ctx         context.Context
	stop        context.CancelFunc
	wanted      atomic.Int64 // when a player took it, read from it or said that it has it loaded, in ns

	// Under cdjStreams.mu:
	ahead  bool // no player has asked for it by itself
	turned bool // turn is closed
	ext    string
	size   int64

	mu    sync.Mutex
	path  string // of file
	file  *os.File
	total int64
	users int
	over  bool // the download ended, err says how
	err   error
	once  sync.Once
}

var (
	errNotAudio = errors.New("not a file that a player reads")
	errWhole    = errors.New("the song is whole, and is where the songs on the unit are")
)

func (f *cdjFetch) want() { f.wanted.Store(time.Now().UnixNano()) }

func (f *cdjFetch) quiet() time.Duration { return time.Since(time.Unix(0, f.wanted.Load())) }

// fetch is the song on its way, started when it is not; nil when it cannot be had now. ahead: no player has asked for it by itself.
func (c *cdjStreams) fetch(id uint32, ahead bool) *cdjFetch {
	c.mu.Lock()
	defer c.mu.Unlock()
	song := c.songs[id]
	if f := c.lists.fetches[id]; f != nil && f.ctx.Err() == nil {
		if !ahead {
			f.want()
			if f.ahead {
				f.ahead = false
				if song != nil && song.remote != nil {
					c.s.jobs.RaiseOpen(song.remote.track)
				}
				c.dealLocked()
			}
		}
		return f
	}
	if song == nil || song.path != "" || song.remote == nil || c.s.jobs == nil || c.ctx.Err() != nil || time.Since(c.lists.refused[id]) < cdjFetchAgain {
		return nil
	}
	f := &cdjFetch{begun: make(chan struct{}), done: make(chan struct{}), turn: make(chan struct{}), ahead: ahead}
	f.ctx, f.stop = context.WithCancel(c.ctx)
	f.want()
	if c.lists.fetches == nil {
		c.lists.fetches, c.lists.refused = map[uint32]*cdjFetch{}, map[uint32]time.Time{}
	}
	if !c.lists.watched {
		c.lists.watched = true
		c.wg.Add(1)
		go c.watchFetches()
	}
	c.lists.fetches[id] = f
	c.dealLocked()
	c.wg.Add(1)
	go c.fetchSong(id, song.remote, f)
	return f
}

// watchFetches looks every second whether somebody still wants the songs that are on their way.
func (c *cdjStreams) watchFetches() {
	defer c.wg.Done()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
		}
		c.mu.Lock()
		if len(c.lists.fetches) == 0 {
			c.lists.watched = false
			c.mu.Unlock()
			return
		}
		c.dealLocked()
		c.mu.Unlock()
	}
}

// dealLocked says which songs come in now, cdjFetchMost at once. One that a player takes goes before one that is fetched ahead: that comes
// alone, and begins anew afterwards. A song that nobody wants any more ends, sooner when another one waits for its place. Caller holds c.mu.
func (c *cdjStreams) dealLocked() {
	var next, ahead, still *cdjFetch // the one taken last, the one that is fetched ahead, the one that nobody has read from for the longest time
	taken, places := false, 0
	for id, f := range c.lists.fetches {
		if f.ctx.Err() != nil {
			continue
		}
		if f.ahead {
			if !slices.Contains(c.lists.near, id) || !c.players() {
				f.stop()
			} else {
				ahead = f
			}
			continue
		}
		letGo := c.letGo
		if f.ext == "" { // it cannot be read along: whoever took it was told that it cannot be loaded yet, and takes it again
			letGo *= 4
		}
		if f.quiet() > letGo {
			f.stop()
			continue
		}
		taken = true
		if !f.turned {
			if next == nil || f.wanted.Load() > next.wanted.Load() {
				next = f
			}
			continue
		}
		places++
		if still == nil || f.wanted.Load() < still.wanted.Load() {
			still = f
		}
	}
	if taken && ahead != nil && ahead.turned {
		ahead.stop()
	}
	if next == nil && !taken {
		next = ahead
	}
	if next == nil || next.turned {
		return
	}
	if c.lists.turns >= cdjFetchMost || next == ahead && c.lists.turns > 0 {
		if places >= cdjFetchMost && still.quiet() > c.putBack { // otherwise a place is about to be free
			still.stop()
		}
		return
	}
	c.lists.turns++
	next.turned = true
	close(next.turn)
}

func (c *cdjStreams) fetchSong(id uint32, from *cdjRemote, f *cdjFetch) {
	defer c.wg.Done()
	defer f.stop()
	select {
	case <-f.turn:
	case <-f.ctx.Done():
	}
	path, err := "", f.ctx.Err()
	if err == nil {
		c.mu.Lock()
		ctx := f.ctx
		if !f.ahead {
			ctx = forDeck(ctx)
		}
		c.mu.Unlock()
		path, err = c.s.jobs.FetchOpen(ctx, from.session, from.track, c.s.jobs.NASGen(), func(path string, size int64) { c.comes(f, path, size) })
	}
	var here cdjHere
	if err == nil {
		var ok bool
		if here, ok = c.hereOf(path); !ok || !cdjIsSound(path) {
			err = errNotAudio
		}
	}
	if err == nil { // the song is on the unit before it is no more on its way: whoever asks finds one of the two
		c.mu.Lock()
		c.lists.keepPath(id, here)
		c.looked = time.Time{} // the Offline Library knows it now
		c.mu.Unlock()
		c.rebuild()
	}
	f.end(err)
	f.once.Do(func() { close(f.begun) })
	c.mu.Lock()
	if err != nil && f.ctx.Err() == nil {
		log.Printf("stream-sync: cdj: a song did not come from its source (%s): %v", from.track.Provider, linkErrText(err))
		if len(c.lists.refused) > 1000 {
			clear(c.lists.refused)
		}
		c.lists.refused[id] = time.Now()
	}
	if c.lists.fetches[id] == f {
		delete(c.lists.fetches, id)
	}
	if f.turned {
		c.lists.turns--
	}
	ahead := f.ahead
	c.dealLocked()
	close(c.changed)
	c.changed = make(chan struct{})
	c.mu.Unlock()
	close(f.done)
	if err == nil {
		c.prepare(id, !ahead)
	}
}

// end is the end of the download. It can have brought the song at another try, after the file that is read along: that one is not whole then,
// and its readers take the song anew.
func (f *cdjFetch) end(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.over, f.err = true, cmp.Or(err, f.err)
	if f.err == nil && f.file != nil {
		if st, err := f.file.Stat(); err != nil || st.Size() < f.total {
			f.err = cmp.Or(err, io.ErrUnexpectedEOF)
		}
	}
	f.releaseLocked(0)
}

// comes takes the file that the song is written to: size bytes in the end. A song of which only the end says what is in it (an MP4 in pieces)
// is not read along; a player gets it when it is whole.
func (c *cdjStreams) comes(f *cdjFetch, path string, size int64) {
	f.mu.Lock()
	if f.over { // it was let go of, and the download goes on for one of our decks
		f.mu.Unlock()
		return
	}
	c.wg.Add(1) // fetchSong is there until over
	defer c.wg.Done()
	known := f.file != nil
	if known && (size != f.total || path != f.path) { // it begins anew, and is another one
		f.err = errNotAudio
	}
	f.mu.Unlock()
	if known {
		return
	}
	file, err := os.Open(path)
	if err != nil {
		return
	}
	look := func() bool {
		head := make([]byte, 12)
		if n, _ := file.ReadAt(head, 0); n < len(head) {
			return false
		}
		ext := cdjKind(head)
		if ext == ".m4a" {
			st, err := file.Stat()
			if err != nil {
				return false
			}
			pieces, known := deemixclient.MP4InPieces(file, st.Size())
			if pieces {
				file.Close()
			}
			if pieces || !known {
				return pieces
			}
		}
		c.mu.Lock()
		f.ext, f.size = ext, size
		c.mu.Unlock()
		if ext != "" {
			c.rebuild() // its name and length are on the card before the player asks for them
		}
		f.mu.Lock()
		switch {
		case f.file != nil || f.over: // the whole song was quicker than the look at its first bytes
			file.Close()
		case ext == "":
			f.err = errNotAudio
			file.Close()
		default:
			f.path, f.file, f.total, f.users = path, file, size, f.users+1
		}
		f.mu.Unlock()
		f.once.Do(func() { close(f.begun) })
		return true
	}
	if look() {
		return
	}
	c.wg.Add(1) // the download goes on while its first bytes are waited for
	go func() {
		defer c.wg.Done()
		for {
			select {
			case <-f.done:
				if !look() {
					file.Close()
				}
				return
			case <-c.ctx.Done():
				file.Close()
				return
			case <-time.After(5 * time.Millisecond):
				if look() {
					return
				}
			}
		}
	}()
}

func cdjIsSound(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 12)
	_, err = io.ReadFull(f, head)
	return err == nil && cdjKind(head) != ""
}

// cdjKind is the kind of a file from its first bytes, "" for one that no player reads.
func cdjKind(head []byte) string {
	switch b := string(head); {
	case strings.HasPrefix(b, "fLaC"):
		return ".flac"
	case strings.HasPrefix(b, "RIFF"):
		return ".wav"
	case strings.HasPrefix(b, "FORM"):
		return ".aiff"
	case b[4:8] == "ftyp":
		return ".m4a"
	case strings.HasPrefix(b, "ID3"), head[0] == 0xff && head[1]&0xe6 == 0xe2: // layer III
		return ".mp3"
	}
	return ""
}

// releaseLocked lets go of the file when the download and every player are done with it. Caller holds f.mu.
func (f *cdjFetch) releaseLocked(player int) {
	if player > 0 {
		f.users--
	} else if f.file != nil {
		f.users-- // the download's own share
	}
	if f.users <= 0 && f.file != nil && f.over {
		f.file.Close()
		f.file = nil
	}
}

func (f *cdjFetch) open() (prolink.StreamAudio, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.err != nil:
		return nil, f.err
	case f.over && f.file == nil:
		return nil, errWhole
	case f.file == nil:
		return nil, prolink.ErrNotYet
	}
	f.users++
	return &cdjComing{f: f, file: f.file, total: f.total, at: time.Now()}, nil
}

// cdjComing is a song that a player reads while it comes in.
type cdjComing struct {
	f     *cdjFetch
	file  *os.File
	total int64
	at    time.Time
	once  sync.Once
}

// Held and Err: see prolink.StreamAudio.
func (a *cdjComing) Held() { a.f.want() }
func (a *cdjComing) Err() error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	return a.f.err
}

func (a *cdjComing) Size() int64        { return a.total }
func (a *cdjComing) ModTime() time.Time { return a.at }
func (a *cdjComing) Close() error {
	a.once.Do(func() {
		a.f.mu.Lock()
		defer a.f.mu.Unlock()
		a.f.releaseLocked(1)
	})
	return nil
}

func (a *cdjComing) ReadAt(p []byte, off int64, wait time.Duration) (int, error) {
	if off >= a.total {
		return 0, io.EOF
	}
	need := min(off+int64(len(p)), a.total)
	until := time.Now().Add(wait)
	for {
		a.f.want()
		st, err := a.file.Stat()
		if err != nil {
			return 0, err
		}
		if st.Size() >= need {
			n, err := a.file.ReadAt(p[:need-off], off)
			if err != io.EOF || int64(n) == need-off {
				return n, err
			}
			// The line was cut, and the download has just emptied the file to begin again: this piece comes once more.
		}
		a.f.mu.Lock()
		over, bad := a.f.over, a.f.err
		a.f.mu.Unlock()
		if over || bad != nil {
			return 0, cmp.Or(bad, io.ErrUnexpectedEOF)
		}
		if time.Since(st.ModTime()) > cdjStalled {
			return 0, prolink.ErrNotYet
		}
		if time.Now().After(until) {
			return 0, prolink.ErrNotYet
		}
		time.Sleep(5 * time.Millisecond)
	}
}
