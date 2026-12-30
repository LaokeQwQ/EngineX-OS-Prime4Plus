package webui

// The unit's streaming songs for the CDJs on the link, each a complete rekordbox track: title, artist, key, tempo, cover, beat grid, cues
// and all kinds of waveforms (prolink.Streams, the SD slot of our player). What Engine has analysed is taken from its library; what it has
// not is made here, one song at a time and only while a CDJ is on the link: the scrolling waveform from the audio, then grid and key
// with BeatGridX. A CDJ asks for all of it anew at each load, so what has become ready is there without a new start.

import (
	"cmp"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

const (
	cdjMadeDir     = ".cdj"          // beside the songs: what was made here
	cdjMadeMost    = 400             // songs; 50 KB for five minutes of music
	cdjMadeFree    = 256 << 20       // nothing is kept there when less than that is free
	cdjLookEvery   = 2 * time.Second // how often a CDJ's questions make us look whether the songs changed
	cdjRowAgain    = 3 * time.Second // Engine may have analysed the song meanwhile
	cdjKept        = 8               // analyses in memory
	cdjAhead       = 12              // songs of an opened list that are prepared first
	cdjWaveSeconds = 2 * 3600
	cdjWayOut      = time.Second            // how long Turn Off or an update waits for a card that does not answer
	cdjCoverWait   = 400 * time.Millisecond // a player asks for the covers of a list one after the other; a late one is there the next time
)

// cdjPlays are the kinds of files that every player of the last ten years plays. Ogg and Opus are not among them. Our downloads call AAC .mp4
// (kindOf).
var cdjPlays = map[string]bool{".mp3": true, ".flac": true, ".wav": true, ".m4a": true, ".aif": true, ".aiff": true}

type cdjSong struct {
	id            uint32
	title, artist string
	path          string // "": it is not on the unit, and remote says where it is
	size          int64
	mod           time.Time
	seconds       float64
	gwIDs         []int64
	pieces        bool // the file is no plain one, and a player gets it as deemixclient.PlainMP4
	remote        *cdjRemote
}

// cdjAAC is what an .mp4 is to a player. A player knows it as .m4a.
type cdjAAC struct {
	of, mod int64 // the file as it was when it was read
	size    int64 // that a player gets, 0: it does not play it
	pieces  bool
}

// cdjShelf is a service or server on the card: its songs on the unit, and its lists.
type cdjShelf struct {
	id, name string
	here     []uint32
	lists    []cdjShown
}

type cdjShown struct {
	key, name string
	tracks    []uint32
}

// cdjLocal is what is on the unit.
type cdjLocal struct {
	songs   map[uint32]*cdjSong
	tracks  []rekordbox.Track
	recent  []uint32 // the last one that came first
	shelves []cdjShelf
}

// cdjMade is what was made here for one file.
type cdjMade struct {
	Size, Mod int64
	Bins      []byte // low, mid, high; PerSecond of them, on Engine's timeline
	PerSecond float64
	Perf      []byte // rbstate.EncodePerf, empty until BeatGridX is done
	Done      bool   // nothing more to make
	BPM       float64
	Key       string
	Seconds   float64
}

// cdjFacts are the few things of a cdjMade that the lists and the work need, for every song.
type cdjFacts struct {
	size, mod  int64
	bpm        float64
	key        string
	seconds    float64
	wave, done bool
}

type cdjAnalysis struct {
	*rekordbox.Analysis
	sum      uint64 // of what it was made from
	complete bool   // grid and fine waveform
	at, used time.Time
}

// cdjStreams' lock is asked for with every packet a CDJ gets, so nothing is read from a disk and nothing is made while it is held.
type cdjStreams struct {
	s    *Server
	ctx  context.Context
	open atomic.Bool // New is done: the exporter runs before that and asks at once

	building sync.Mutex // rebuild; taken before mu

	mu      sync.Mutex
	ids     map[string]uint32 // "service:id" -> track id, for good
	owner   map[uint32]string
	songs   map[uint32]*cdjSong
	lib     *rekordbox.Library
	byFile  map[string]uint32
	local   cdjLocal
	sources func() []*cdjSource // cdjSources; tests put others in its place
	noAhead bool                // tests only
	players func() bool         // whether a CDJ is on the link
	letGo   time.Duration       // cdjLetGo
	putBack time.Duration       // cdjPutBack
	lists   cdjLists            // of the services and servers, also of songs that are not on the unit
	stamp   string
	looked  time.Time
	looking bool
	kept    map[uint32]*cdjAnalysis
	made    map[uint32]*cdjMade // the last few, and those that could not be written
	order   []uint32            // of made, oldest first
	facts   map[uint32]cdjFacts
	aac     map[string]cdjAAC
	keeps   int      // how often something was made; what was read from the disk before that is old
	found   int      // how often a tempo or a key was found that a list did not have
	want    []uint32 // to be prepared, the next one last
	failed  map[uint32]time.Time
	active  uint32
	stop    context.CancelFunc // of the song that is being prepared
	running bool
	changed chan struct{} // closed and made anew when an analysis got better
	wg      sync.WaitGroup
}

func newCDJStreams(s *Server) *cdjStreams {
	ctx, cancel := context.WithCancel(context.Background())
	c := &cdjStreams{s: s, ctx: ctx, ids: map[string]uint32{}, owner: map[uint32]string{}, kept: map[uint32]*cdjAnalysis{},
		made: map[uint32]*cdjMade{}, facts: map[uint32]cdjFacts{}, aac: map[string]cdjAAC{}, failed: map[uint32]time.Time{}, sources: s.cdjSources, changed: make(chan struct{}),
		players: s.cdjPlayers, letGo: cdjLetGo, putBack: cdjPutBack}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		<-s.closed
		cancel()
	}()
	return c
}

// close waits for what is being done here, which ends some milliseconds after the service is told to. Where a card does not answer it never
// does, and the process ends without it.
func (c *cdjStreams) close() {
	done := make(chan struct{})
	go func() { c.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(cdjWayOut):
	}
}

// begin is New's last word. Everything here that reads the Server (the stores, the gateway, the jobs) comes after it: without a first look
// there is no song, and without a song nobody gets a cover, an analysis or a file.
func (c *cdjStreams) begin() { c.open.Store(true) }

// idOf is a song's track id, or a list's: the same after a restart and whatever else comes and goes, unlike a number handed out in turn. A
// CDJ remembers songs by it, and asks for the list on its screen by it again when it scrolls.
// Caller holds c.mu.
func (c *cdjStreams) idOf(key string) uint32 {
	if id := c.ids[key]; id != 0 {
		return id
	}
	h := fnv.New32a()
	_, _ = io.WriteString(h, key)
	id := h.Sum32() & 0x0fffffff
	for id == 0 || c.owner[id] != "" {
		id = (id + 1) & 0x0fffffff
	}
	c.ids[key], c.owner[id] = id, key
	return id
}

// stampOf changes when a song came or went, or its name or tempo became known.
func (c *cdjStreams) stampOf() string {
	h := fnv.New64a()
	dir := c.s.offlineStreamDir()
	c.mu.Lock()
	fmt.Fprintln(h, c.found)
	c.mu.Unlock()
	for _, p := range []string{dir, filepath.Join(dir, sourcesFile), c.s.offlineIndexPath(), filepath.Join(offlineEngineDBDir(), "stm.db"), filepath.Join(offlineEngineDBDir(), "stm.db-wal")} {
		if st, err := os.Stat(p); err == nil {
			fmt.Fprintf(h, "%s %d %d\n", p, st.Size(), st.ModTime().UnixNano())
		}
	}
	// The folder's time moves in the steps of the kernel's clock, 4 to 10 ms: a song that goes in the step in which the last one
	// came would stay in the list, so they are counted as well.
	if f, err := os.Open(dir); err == nil {
		names, _ := f.Readdirnames(-1)
		f.Close()
		slices.Sort(names)
		for _, name := range names {
			if !strings.HasPrefix(name, ".part-") {
				fmt.Fprintln(h, name)
			}
		}
	}
	return fmt.Sprintf("%x", h.Sum64())
}

// Library is the songs and lists as they were a moment ago. It never waits: the exporter asks while it holds up its packets.
func (c *cdjStreams) Library() *rekordbox.Library {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := time.Now(); c.open.Load() && !c.looking && now.Sub(c.looked) >= cdjLookEvery && c.ctx.Err() == nil {
		c.looked, c.looking = now, true
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			c.look()
		}()
	}
	if c.open.Load() {
		c.wantListsLocked(time.Now())
	}
	return c.lib
}

func (c *cdjStreams) look() {
	stamp := c.stampOf()
	c.mu.Lock()
	if stamp == c.stamp {
		c.looking = false
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	snap := c.s.scanOfflineLibrary()
	gw := c.s.loadOfflineGatewayMeta()
	c.s.offline.mu.Lock()
	store := c.s.loadOfflineStoreLocked()
	c.s.offline.mu.Unlock()

	here, ids := cdjLocal{songs: map[uint32]*cdjSong{}}, map[string]uint32{}
	for _, svc := range offlineServiceDefs {
		shelf := cdjShelf{id: svc.ID, name: svc.Name}
		for _, tv := range snap.ByService[svc.ID] {
			st, err := os.Stat(tv.Path)
			if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
				continue
			}
			ext, size, pieces := c.kindOf(tv.Path, st)
			if ext == "" {
				continue
			}
			key := offlineTrackKey(tv.Service, tv.ID)
			c.mu.Lock()
			id := c.idOf(key)
			c.mu.Unlock()
			ids[key] = id
			if here.songs[id] != nil {
				continue
			}
			song := &cdjSong{id: id, title: tv.Title, artist: tv.Artist, path: tv.Path, size: st.Size(), mod: st.ModTime(), seconds: float64(tv.Duration), gwIDs: gw[key].GWIDs, pieces: pieces}
			here.songs[id] = song
			t := cdjTrack(id, svc.ID, tv.Artist, tv.Title, ext)
			t.Album, t.BPM, t.Key, t.Duration, t.FileSize = tv.Album, tv.BPM, cdjKey(tv.Key), song.seconds, size
			if f, ok := c.factsOf(song); ok && song.seconds == 0 { // read here, where nobody waits for the disk
				song.seconds, t.Duration = f.seconds, f.seconds
			}
			here.tracks = append(here.tracks, t)
			shelf.here = append(shelf.here, id)
		}
		if len(shelf.here) == 0 {
			continue
		}
		var lists []offlinePlaylistRec
		for _, pl := range store.Playlists {
			if pl.Service == svc.ID {
				lists = append(lists, pl)
			}
		}
		slices.SortFunc(lists, func(a, b offlinePlaylistRec) int {
			return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
		})
		names := map[string]string{}
		for _, v := range snap.Playlists[svc.ID] {
			names[v.ID] = v.Name
		}
		for _, pl := range lists {
			shown := cdjShown{key: offlinePlaylistKey(pl.Service, pl.ID), name: cmp.Or(names[pl.ID], pl.Name, pl.ID)}
			for _, tid := range pl.TrackIDs {
				if id := ids[offlineTrackKey(pl.Service, tid)]; id != 0 {
					shown.tracks = append(shown.tracks, id)
				}
			}
			if len(shown.tracks) > 0 {
				shelf.lists = append(shelf.lists, shown)
			}
		}
		here.shelves = append(here.shelves, shelf)
	}
	for id := range here.songs {
		here.recent = append(here.recent, id)
	}
	slices.SortFunc(here.recent, func(a, b uint32) int {
		return cmp.Or(here.songs[b].mod.Compare(here.songs[a].mod), cmp.Compare(a, b))
	})
	c.mu.Lock()
	paths := maps.Clone(c.lists.paths)
	c.mu.Unlock()
	for id, was := range paths { // songs of the lists: a file can go, or become another one
		if now, ok := c.hereOf(was.path); ok {
			_, _ = c.factsOf(&cdjSong{id: id, path: now.path, size: now.size, mod: now.mod})
			paths[id] = now
		} else {
			paths[id] = cdjHere{}
		}
	}
	c.mu.Lock()
	c.local = here
	for id, now := range paths {
		if now.path == "" {
			delete(c.lists.paths, id)
		} else {
			c.lists.paths[id] = now
		}
	}
	c.mu.Unlock()
	c.rebuild()
	c.mu.Lock()
	c.looking, c.stamp = false, stamp
	c.mu.Unlock()
}

// cdjTrack is a song's row, with the places of its files on the card.
func cdjTrack(id uint32, shelf, artist, title, ext string) rekordbox.Track {
	hex := fmt.Sprintf("%08x", id)
	return rekordbox.Track{ID: id, Title: title, Artist: artist, Path: "/Contents/" + shelf + "/" + hex + "/" + cdjFileName(artist, title) + ext,
		AnalysisPath: "/PIONEER/USBANLZ/P" + hex[:3] + "/" + hex + "/ANLZ0000.DAT", ArtworkPath: "/PIONEER/Artwork/" + hex[:3] + "/" + hex + ".jpg"}
}

// cdjPlan is what the card is made from, as it was at one moment.
type cdjPlan struct {
	local  cdjLocal
	lists  []cdjList // copies
	paths  map[uint32]cdjHere
	coming map[uint32]cdjKindSize // songs on their way
	facts  map[uint32]cdjFacts
	before map[uint32]*cdjSong
}

type cdjKindSize struct {
	ext  string
	size int64
}

// rebuild makes the card from what is on the unit and what the services' lists have beside it. With some thousand songs that takes a unit a
// tenth of a second, and every packet to a CDJ asks for the card: so it is made beside the lock and then put in the place of the old one.
// What the caller has changed before is in it.
func (c *cdjStreams) rebuild() {
	c.building.Lock()
	defer c.building.Unlock()
	c.mu.Lock()
	p := cdjPlan{local: c.local, paths: maps.Clone(c.lists.paths), coming: map[uint32]cdjKindSize{}, facts: maps.Clone(c.facts), before: c.songs}
	for _, l := range c.lists.all {
		p.lists = append(p.lists, *l)
	}
	for id, f := range c.lists.fetches {
		if f.ext != "" {
			p.coming[id] = cdjKindSize{f.ext, f.size}
		}
	}
	c.mu.Unlock()

	lib, songs, byFile := &rekordbox.Library{Artwork: map[uint32]string{}}, map[uint32]*cdjSong{}, map[string]uint32{}
	var other []uint32 // songs that have another file now
	add := func(song *cdjSong, t rekordbox.Track) {
		if songs[song.id] != nil {
			return
		}
		songs[song.id] = song
		if song.path != "" {
			byFile[song.path] = song.id
			if old := p.before[song.id]; old != nil && old.path != "" && (old.size != song.size || !old.mod.Equal(song.mod)) {
				other = append(other, song.id)
			}
			if f := p.facts[song.id]; f.size == song.size && f.mod == song.mod.UnixNano() {
				t.BPM, t.Key = cmp.Or(t.BPM, f.bpm), cmp.Or(t.Key, f.key)
				t.Duration = cmp.Or(t.Duration, f.seconds)
			}
		}
		lib.Artwork[t.ID] = t.ArtworkPath
		lib.Tracks = append(lib.Tracks, t)
	}
	for _, t := range p.local.tracks {
		add(p.local.songs[t.ID], t)
	}
	shelves := slices.Clone(p.local.shelves)
	for i := range shelves {
		shelves[i].lists = slices.Clone(shelves[i].lists)
	}
	p.shelve(&shelves, add)
	list := func(key string, parent uint32, name string, folder bool, tracks []uint32) uint32 {
		c.mu.Lock()
		id := c.idOf("list " + key)
		c.mu.Unlock()
		lib.Playlists = append(lib.Playlists, rekordbox.Playlist{ID: id, ParentID: parent, SortOrder: uint32(len(lib.Playlists) + 1), Name: name, Folder: folder, Tracks: tracks})
		return id
	}
	if len(p.local.recent) > 0 {
		list("all", 0, "All songs on this unit", false, p.local.recent)
	}
	for _, shelf := range shelves {
		if len(shelf.lists) == 0 {
			list("here "+shelf.id, 0, shelf.name, false, shelf.here)
			continue
		}
		folder := list("folder "+shelf.id, 0, shelf.name, true, nil)
		if len(shelf.here) > 0 {
			list("here "+shelf.id, folder, "All on this unit", false, shelf.here)
		}
		for _, l := range shelf.lists {
			list(l.key, folder, l.name, false, l.tracks)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range other {
		delete(c.kept, id)
		delete(c.failed, id)
	}
	c.songs, c.byFile = songs, byFile
	c.lib = nil
	if len(lib.Playlists) > 0 {
		c.lib = lib
	}
	for id := range c.kept {
		if songs[id] == nil {
			delete(c.kept, id)
		}
	}
}

// kindOf is what a player gets for a file: its kind, "" for one that it does not play, how long it is, and whether it is put together from
// pieces. An .mp4 is read for that, once.
func (c *cdjStreams) kindOf(path string, st os.FileInfo) (ext string, size int64, pieces bool) {
	ext = strings.ToLower(filepath.Ext(path))
	if ext != ".mp4" {
		if !cdjPlays[ext] {
			return "", 0, false
		}
		return ext, st.Size(), false
	}
	c.mu.Lock()
	a, ok := c.aac[path]
	c.mu.Unlock()
	if !ok || a.of != st.Size() || a.mod != st.ModTime().UnixNano() {
		a = cdjAAC{of: st.Size(), mod: st.ModTime().UnixNano()}
		if f, err := os.Open(path); err == nil {
			plain, err := deemixclient.NewPlainMP4(f, st.Size())
			f.Close()
			switch {
			case err != nil:
				log.Printf("stream-sync: cdj: an AAC song is not offered to the CDJs: %v", linkErrText(err))
			case plain != nil:
				a.size, a.pieces = plain.Size(), true
			default:
				a.size = st.Size()
			}
		}
		c.mu.Lock()
		if len(c.aac) > 5000 {
			clear(c.aac)
		}
		c.aac[path] = a
		c.mu.Unlock()
	}
	if a.size == 0 {
		return "", 0, false
	}
	return ".m4a", a.size, a.pieces
}

// cdjKey is a key as the CDJs sort and colour it, whatever way a service writes it.
func cdjKey(key string) string {
	if n, mode, ok := enginedb.Camelot(key); ok && strings.TrimSpace(key) != "" {
		return fmt.Sprintf("%d%c", n, mode)
	}
	return ""
}

func cdjFileName(artist, title string) string {
	name := strings.TrimSpace(title)
	if artist = strings.TrimSpace(artist); artist != "" {
		name = artist + " - " + name
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
		if b.Len() >= 100 {
			break
		}
	}
	return cmp.Or(strings.Trim(b.String(), ". "), "Song")
}

// SongOf is the song in a file that one of our decks plays, 0 when it is none of these.
func (c *cdjStreams) SongOf(file string) uint32 {
	if file == "" || c.Library() == nil {
		return 0
	}
	real := file
	if p, err := filepath.EvalSymlinks(file); err == nil {
		real = p
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return cmp.Or(c.byFile[file], c.byFile[real])
}

func (c *cdjStreams) song(id uint32) *cdjSong {
	c.Library()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.songs[id]
}

// Cover is the picture in the file, else the one its service has.
func (c *cdjStreams) Cover(id uint32) []byte {
	song := c.song(id)
	if song == nil {
		return nil
	}
	if song.path != "" {
		if b, err := enginedb.ExtractEmbeddedArtwork(song.path); err == nil && len(b) > 0 {
			return b
		}
	}
	g := c.s.tidal
	if g == nil {
		return nil
	}
	address := ""
	if song.remote != nil {
		address = thumbURL(song.remote.track)
	}
	if address == "" {
		g.mu.Lock()
		address = cmp.Or(g.artURLs[artKey("", song.title, song.artist)], g.artURLs[artKey("", song.title, "")])
		g.mu.Unlock()
	}
	return g.artSoon(c.ctx, address, cdjCoverWait)
}

type cdjFile struct {
	f    *os.File
	r    io.ReaderAt // f, or the plain file that is made of it
	size int64
	mod  time.Time
}

// cdjFileOf is a song's whole file as a player gets it. It closes f when that cannot be.
func cdjFileOf(f *os.File, pieces bool) (*cdjFile, error) {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, cmp.Or(err, os.ErrInvalid)
	}
	file := &cdjFile{f, f, st.Size(), st.ModTime()}
	if pieces {
		plain, err := deemixclient.NewPlainMP4(f, st.Size())
		if err != nil {
			f.Close()
			return nil, err
		}
		if plain != nil {
			file.r, file.size = plain, plain.Size()
		}
	}
	return file, nil
}

func (a *cdjFile) Size() int64        { return a.size }
func (a *cdjFile) ModTime() time.Time { return a.mod }
func (a *cdjFile) Close() error       { return a.f.Close() }
func (a *cdjFile) ReadAt(p []byte, off int64, _ time.Duration) (int, error) {
	return a.r.ReadAt(p, off)
}

// Analysis is what is known of the song now. While something is still being made it waits that long for it.
func (c *cdjStreams) Analysis(id uint32, wait time.Duration) *rekordbox.Analysis {
	until := time.Now().Add(wait)
	for {
		song := c.song(id)
		if song == nil {
			return nil
		}
		c.mu.Lock()
		changed := c.changed
		c.mu.Unlock()
		if song.path != "" {
			if a := c.analysisOf(song); a != nil && a.complete || c.nothingMore(song) {
				break
			}
			c.prepare(id, wait > 0)
		} else if !c.lists.coming(c, id) {
			return nil // it is not on its way either
		}
		left := time.Until(until)
		if left <= 0 {
			break
		}
		t := time.NewTimer(left)
		select {
		case <-changed:
		case <-t.C:
		case <-c.ctx.Done():
		}
		t.Stop()
		if c.ctx.Err() != nil {
			break
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.kept[id]; a != nil && a.Analysis != nil {
		return a.Analysis
	}
	return nil
}

// nothingMore reports a song of which no more can be had here.
func (c *cdjStreams) nothingMore(song *cdjSong) bool {
	c.mu.Lock()
	at := c.failed[song.id]
	c.mu.Unlock()
	if !at.IsZero() && time.Since(at) < 10*time.Minute {
		return true
	}
	f, ok := c.factsOf(song)
	return ok && f.done
}

// analysisOf is the song's analysis from what there is: Engine's own first, because the DJ sees that one on the unit, ours for the rest.
func (c *cdjStreams) analysisOf(song *cdjSong) *cdjAnalysis {
	now := time.Now()
	c.mu.Lock()
	a := c.kept[song.id]
	if a != nil && (a.complete && now.Sub(a.at) < 10*cdjRowAgain || now.Sub(a.at) < cdjRowAgain/10) {
		a.used = now
		c.mu.Unlock()
		return a
	}
	c.mu.Unlock()
	m := c.madeOf(song)

	var perf offlinePerfBlobs
	var ok bool
	if perf, ok = lookupOfflinePerfData(song.gwIDs, song.path, song.title, song.artist); !ok && m != nil && len(m.Perf) > 0 {
		if p, err := rbstate.DecodePerf(m.Perf); err == nil {
			perf, ok = offlinePerfBlobs{TrackData: p.TrackData, Overview: p.Overview, Beats: p.Beats, QuickCues: p.QuickCues, Loops: p.Loops}, true
		}
	}
	h := fnv.New64a()
	for _, b := range [][]byte{perf.Overview, perf.Beats, perf.QuickCues, perf.Loops} {
		fmt.Fprintf(h, "%d:", len(b))
		_, _ = h.Write(b)
	}
	if m != nil {
		fmt.Fprintf(h, "%d %d %d", len(m.Bins), m.Size, m.Mod)
	}
	sum := h.Sum64()
	c.mu.Lock()
	if a := c.kept[song.id]; a != nil && a.sum == sum { // the same thing keeps its address: the exporter knows its answers by it
		a.at, a.used = now, now
		c.mu.Unlock()
		return a
	}
	c.mu.Unlock()
	if !ok && (m == nil || len(m.Bins) == 0) {
		return nil
	}
	seconds := song.seconds
	if m != nil && m.Seconds > 0 {
		seconds = m.Seconds
	}
	file := song.path // for what a player hears before Engine's first moment
	if song.pieces {
		file = "" // nothing: both begin with the first packet
	}
	made := prolink.EngineAnalysis(perf.Beats, perf.QuickCues, perf.Loops, perf.Overview, file, seconds)
	if m != nil && len(m.Bins) > 0 {
		made = prolink.WithDetail(made, m.Bins, m.PerSecond, file)
	}
	made.DurationMS = uint32(max(0, seconds) * 1000)
	a = &cdjAnalysis{Analysis: made, sum: sum, complete: ok && m != nil && len(m.Bins) > 0, at: now, used: now}
	c.mu.Lock()
	defer c.mu.Unlock()
	if b := c.kept[song.id]; b != nil && b.sum == sum {
		return b
	}
	c.kept[song.id] = a
	for len(c.kept) > cdjKept {
		oldest := uint32(0)
		for id, k := range c.kept {
			if oldest == 0 || k.used.Before(c.kept[oldest].used) {
				oldest = id
			}
		}
		delete(c.kept, oldest)
	}
	return a
}

func (c *cdjStreams) madePath(id uint32) string {
	return filepath.Join(c.s.offlineStreamDir(), cdjMadeDir, fmt.Sprintf("%08x", id))
}

// madeOf is what was made for the song's file as it is now, nil without any.
func (c *cdjStreams) madeOf(song *cdjSong) *cdjMade {
	c.mu.Lock()
	m := c.made[song.id]
	for m == nil {
		keeps := c.keeps
		c.mu.Unlock()
		read := cdjReadMade(c.madePath(song.id))
		c.mu.Lock()
		if m = c.made[song.id]; m != nil {
			break // it was made or read meanwhile
		}
		if keeps != c.keeps {
			continue // and perhaps made and forgotten again
		}
		if read == nil {
			c.facts[song.id] = cdjFacts{} // no such file; it is made here and nowhere else
			break
		}
		m = read
		c.rememberLocked(song.id, m)
	}
	c.mu.Unlock()
	if m == nil || m.Size != song.size || m.Mod != song.mod.UnixNano() { // the file is another one: a cover was written into it, or it came anew
		return nil
	}
	return m
}

func cdjReadMade(name string) *cdjMade {
	f, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	m := &cdjMade{}
	if gob.NewDecoder(io.LimitReader(f, 8<<20)).Decode(m) != nil {
		return nil
	}
	return m
}

// factsOf is what is known of the song's file as it is now.
func (c *cdjStreams) factsOf(song *cdjSong) (cdjFacts, bool) {
	c.mu.Lock()
	f, ok := c.facts[song.id]
	c.mu.Unlock()
	if !ok {
		c.madeOf(song)
		c.mu.Lock()
		f = c.facts[song.id]
		c.mu.Unlock()
	}
	return f, f.size == song.size && f.mod == song.mod.UnixNano()
}

func (c *cdjStreams) rememberLocked(id uint32, m *cdjMade) {
	c.facts[id] = cdjFacts{size: m.Size, mod: m.Mod, bpm: m.BPM, key: m.Key, seconds: m.Seconds, wave: len(m.Bins) > 0, done: m.Done}
	if c.made[id] == nil {
		c.order = append(c.order, id)
		for len(c.order) > 2*cdjKept {
			delete(c.made, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.made[id] = m
}

// keep stores what was made and tells who waits for it. A worker that a card held up beyond the end of the service (close) writes nothing any
// more: the unit has let go of its cards by then.
func (c *cdjStreams) keep(song *cdjSong, m *cdjMade) {
	if c.ctx.Err() != nil {
		return
	}
	dir := filepath.Dir(c.madePath(song.id))
	if free, _, ro, err := freeSpace(c.s.offlineStreamDir()); err == nil && !ro && free > cdjMadeFree && os.MkdirAll(dir, 0o700) == nil {
		if err := cdjWriteMade(dir, c.madePath(song.id), m); err != nil {
			log.Printf("stream-sync: cdj: a song's waveform was not kept: %v", linkErrText(err))
		}
		c.prune(dir)
	}
	c.mu.Lock()
	if m.BPM > 0 || m.Key != "" {
		c.found++
	}
	c.keeps++
	c.rememberLocked(song.id, m)
	if a := c.kept[song.id]; a != nil {
		a.at = time.Time{}
	}
	close(c.changed)
	c.changed = make(chan struct{})
	c.mu.Unlock()
}

func cdjWriteMade(dir, name string, m *cdjMade) error {
	f, err := os.CreateTemp(dir, ".new-*")
	if err != nil {
		return err
	}
	err = errors.Join(gob.NewEncoder(f).Encode(m), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// prune lets go of what belongs to songs that are gone, and of the oldest beyond cdjMadeMost.
func (c *cdjStreams) prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type old struct {
		name string
		mod  time.Time
	}
	var have []old
	c.mu.Lock()
	songs := c.songs
	c.mu.Unlock()
	for _, e := range entries {
		var id uint32
		n, _ := fmt.Sscanf(e.Name(), "%08x", &id)
		info, err := e.Info()
		if err != nil {
			continue
		}
		if n != 1 || songs[id] == nil {
			if time.Since(info.ModTime()) > time.Minute {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
			continue
		}
		have = append(have, old{e.Name(), info.ModTime()})
	}
	slices.SortFunc(have, func(a, b old) int { return a.mod.Compare(b.mod) })
	for len(have) > cdjMadeMost {
		_ = os.Remove(filepath.Join(dir, have[0].name))
		have = have[1:]
	}
}

// prepare puts a song at the front of what is to be made. now: a player waits for it, so another song that is being made stands back.
func (c *cdjStreams) prepare(id uint32, now bool) {
	song := c.song(id)
	if song == nil || song.path == "" || c.nothingMore(song) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == id || c.ctx.Err() != nil {
		return
	}
	c.want = append(slices.DeleteFunc(c.want, func(v uint32) bool { return v == id }), id)
	if len(c.want) > 64 {
		c.want = c.want[len(c.want)-64:]
	}
	if now && c.active != 0 && c.stop != nil {
		c.want = slices.Insert(c.want, len(c.want)-1, c.active) // and is the next one after it
		c.stop()
	}
	if !c.running {
		c.running = true
		c.wg.Add(1)
		go c.work()
	}
}

// work makes what is missing, one song after the other: all of it for those a player asked for or is shown, then the waveform alone, which
// takes a few seconds, for the others while a player is on the link. Grid and key take a unit half a minute for a song.
func (c *cdjStreams) work() {
	defer c.wg.Done()
	for {
		c.mu.Lock()
		var song *cdjSong
		for song == nil && len(c.want) > 0 {
			id := c.want[len(c.want)-1]
			c.want = c.want[:len(c.want)-1]
			song = c.songs[id]
		}
		ahead := song == nil
		if ahead && c.s.prolinkExport != nil && c.s.prolinkExport.HasPlayers() && c.lib != nil {
			for _, id := range c.local.recent {
				v, f := c.songs[id], c.facts[id] // look has asked for the facts of each
				if v != nil && c.failed[id].IsZero() && (!f.wave || f.size != v.size || f.mod != v.mod.UnixNano()) {
					song = v
					break
				}
			}
		}
		if song == nil || c.ctx.Err() != nil {
			c.running, c.active, c.stop = false, 0, nil
			c.mu.Unlock()
			return
		}
		ctx, stop := context.WithCancel(c.ctx)
		c.active, c.stop = song.id, stop
		c.mu.Unlock()
		var err error
		if ahead {
			err = waitEngineIdle(ctx, time.Time{}) // Engine's own analysis of what the DJ loads goes first
		}
		if err == nil {
			err = c.make(ctx, song, !ahead)
		}
		put := ctx.Err() != nil
		stop()
		c.mu.Lock()
		c.active, c.stop = 0, nil
		if err != nil && !put {
			if len(c.failed) > 1000 {
				clear(c.failed)
			}
			c.failed[song.id] = time.Now()
			close(c.changed)
			c.changed = make(chan struct{})
			log.Printf("stream-sync: cdj: a song on the unit was not analysed for the CDJs: %v", linkErrText(err))
		}
		c.mu.Unlock()
	}
}

// make makes what the song has not: the fine waveform from its audio, then, when Engine never analysed it, grid, tempo and key.
func (c *cdjStreams) make(ctx context.Context, song *cdjSong, all bool) error {
	was := c.madeOf(song)
	m := cdjMade{Size: song.size, Mod: song.mod.UnixNano()}
	if was != nil {
		m = *was
	}
	run := func(f func(t *resourceguard.Throttle) error) error {
		if c.s.jobs == nil || c.s.jobs.p.Guard == nil {
			return f(nil)
		}
		return c.s.jobs.p.Guard.Run(ctx, f)
	}
	if len(m.Bins) == 0 {
		err := run(func(t *resourceguard.Throttle) error {
			env, err := analyzer.ShadowWaveformFile(song.path, [3]float64{}, cdjTicker(ctx, t))
			if err != nil {
				return err
			}
			if env.SampleRate <= 0 || env.SamplesPerBin <= 0 || len(env.Bands) == 0 {
				return errors.New("no sound in it")
			}
			m.PerSecond = float64(env.SampleRate) / env.SamplesPerBin
			m.Bins = env.Bands
			m.Seconds = float64(len(env.Bands)/3) / m.PerSecond
			return nil
		})
		if err != nil {
			return err
		}
		if m.Seconds > cdjWaveSeconds {
			m.Done = true
		}
		c.keep(song, &m)
	}
	if m.Done {
		return nil
	}
	if _, ok := lookupOfflinePerfData(song.gwIDs, song.path, song.title, song.artist); ok {
		m.Done = true // Engine's own analysis counts, also when the DJ corrects it later
		c.keep(song, &m)
		return nil
	}
	if c.s.jobs == nil || !all {
		return nil
	}
	next := m
	err := run(func(t *resourceguard.Throttle) error {
		_, res, err := c.s.jobs.analyzeFileFormats(song.path, t, true, true, false, false, 90, nil)
		if err != nil {
			return err
		}
		track, overview, beats, err := analyzer.PerformanceBlobs(res)
		if err != nil {
			return err
		}
		if len(res.Beatgrid) == 0 {
			beats = nil
		}
		next.Perf = rbstate.EncodePerf(rbstate.Perf{TrackData: track, Overview: overview, Beats: beats})
		next.BPM, next.Key, next.Seconds = res.BPM, res.Key.Camelot, res.Duration
		return nil
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil { // the waveform stays; a song without a grid is one on a CDJ too
		m.Done = true
		c.keep(song, &m)
		return nil
	}
	next.Done = true
	c.keep(song, &next)
	return nil
}

type cdjTick struct {
	ctx context.Context
	t   *resourceguard.Throttle
}

func (c cdjTick) Tick() error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if c.t != nil {
		return c.t.Tick()
	}
	return nil
}

func cdjTicker(ctx context.Context, t *resourceguard.Throttle) analyzer.Ticker {
	return cdjTick{ctx, t}
}

// linkErrText is an error without the name of the file it happened to: these lines go into the log that a DJ sends.
func linkErrText(err error) string {
	var p *os.PathError
	if errors.As(err, &p) {
		return p.Err.Error()
	}
	return err.Error()
}
