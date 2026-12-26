package prolink

// The unit's streaming songs as a medium of their own: the SD slot of our player. A player that has a USB stick and an SD card
// shows both on the link (S15b of Deep Symmetry's captures), so the lists stand beside any stick, a rekordbox one too, nothing
// about them is written to the DJ's stick, and they can change while a player looks at them: it asks for a list each time it
// opens one. The songs are files of a small tree made here, served over NFS as "/B/", an audio file while it still comes in.

import (
	"errors"
	"io"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Streams is where those songs come from.
type Streams interface {
	// Library is the songs and lists now: the same pointer until one of them changes, nil while there is nothing to offer.
	// A song's Path is its place in the tree ("/Contents/SoundCloud/Artist - Title.mp3").
	Library() *rekordbox.Library
	// Analysis is a song's grid, waveforms and cues on rekordbox's timeline of its file, nil while there are none. It may
	// wait that long for one that is being made.
	Analysis(id uint32, wait time.Duration) *rekordbox.Analysis
	// Cover is the picture with this artwork id, nil without one.
	Cover(id uint32) []byte
	// Opened says that a player looks at a list, or at the folders. It may take that long to get the songs of a list that nobody opened before.
	Opened(list uint32, wait time.Duration)
	// Loading says that a player takes a song: what it takes goes before everything else. It waits, no longer than that, until the kind
	// and the size of the file are known, and reports whether the song can be read. Its Path in Library is right from then on.
	Loading(id uint32, wait time.Duration) bool
	// Open is a song's audio. It answers at once, with the size the whole file will have, or ErrNotYet.
	Open(id uint32) (StreamAudio, error)
}

// StreamAudio is one song's audio file, all of it or as far as it has come in. One that is still coming can have two more methods: Held is
// called while a player says that it has the song loaded, and Err tells that the rest does not come.
type StreamAudio interface {
	Size() int64
	ModTime() time.Time
	// ReadAt waits up to that long for bytes that are not there yet; ErrNotYet when they do not come.
	ReadAt(p []byte, off int64, wait time.Duration) (int, error)
}

// ErrNotYet is the answer for audio that is still on its way.
var ErrNotYet = errors.New("prolink: this part of the song is not here yet")

// streamTree is the files and folders of one Library of Streams.
type streamTree struct {
	lib   *rekordbox.Library
	dirs  map[string][]string // folder -> names in it, sorted
	files map[string]streamNode
	at    time.Time
}

type streamNode struct {
	kind byte // 'a' audio, 'd' .DAT, 'e' .EXT, '2' .2EX, 'c' cover, 'p' export.pdb
	id   uint32
}

const streamPDB = "PIONEER/rekordbox/export.pdb"

func newStreamTree(lib *rekordbox.Library) *streamTree {
	n := len(lib.Tracks)
	t := &streamTree{lib: lib, dirs: make(map[string][]string, 3*n+8), files: make(map[string]streamNode, 6*n+8), at: time.Now()}
	t.dirs[""] = nil
	add := func(p string, n streamNode) {
		p = strings.TrimPrefix(path.Clean("/"+p), "/")
		if _, there := t.files[p]; p == "" || there {
			return
		}
		t.files[p] = n
		for p != "" {
			dir, name := path.Split(p)
			dir = strings.TrimSuffix(dir, "/")
			_, known := t.dirs[dir]
			t.dirs[dir] = append(t.dirs[dir], name)
			if known {
				return
			}
			p = dir
		}
	}
	add(streamPDB, streamNode{kind: 'p'})
	for _, tr := range lib.Tracks {
		add(tr.Path, streamNode{'a', tr.ID})
		if base := strings.TrimSuffix(tr.AnalysisPath, path.Ext(tr.AnalysisPath)); base != "" {
			add(base+".DAT", streamNode{'d', tr.ID})
			add(base+".EXT", streamNode{'e', tr.ID})
			add(base+".2EX", streamNode{'2', tr.ID})
		}
	}
	for id, p := range lib.Artwork {
		add(p, streamNode{'c', id})
		add(strings.TrimSuffix(p, path.Ext(p))+"_m"+path.Ext(p), streamNode{'c', id})
	}
	for dir := range t.dirs {
		sort.Strings(t.dirs[dir])
	}
	return t
}

// streamFiles serves a Streams as files. It is a Streams itself: the one the whole export works with.
type streamFiles struct {
	Streams
	mu   sync.Mutex
	tree *streamTree
	// open is the songs that players read, by the path in their handles: every READ of a load reads the same file, also after a better one
	// took its place or the DJ deleted the song. A new LOOKUP goes by the tree.
	open map[string]*openAudio
	// made is the files that were made here, by the same paths: a player reads one in pieces and gets the pieces of one file.
	made   map[string]*madeFile
	making map[any]*making
	sweep  *time.Timer // while there is something in open or made
}

type openAudio struct {
	StreamAudio
	id   uint32
	used time.Time
}

// madeFile is an analysis file, a cover or export.pdb.
type madeFile struct {
	b    []byte
	from any // what it was made from: the next LOOKUP makes it anew when that is another one
	at   time.Time
	used time.Time
}

// making is files that are being made, for all who want them at the same time.
type making struct {
	once  sync.Once
	files map[string][]byte
	err   error
}

const (
	streamMadeKept  = 30 * time.Second
	streamMadeBytes = 12 << 20
	// streamOpenKept is how long a song stays open after the last READ of it, or after the last status of a player that has it loaded: a
	// player that is paused reads nothing. NFS knows no close.
	streamOpenKept  = 2 * time.Minute
	streamOpenSweep = 20 * time.Second
)

// Library is the songs as they are now. The card does not go while a player still reads from it: it stays with the last songs there were,
// and a player that asks for one of those anew is told that it is gone.
func (f *streamFiles) Library() *rekordbox.Library {
	if lib := f.Streams.Library(); lib != nil {
		return lib
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tree != nil && len(f.open) > 0 {
		return f.tree.lib
	}
	return nil
}

// SongOf is the song in a file that one of our decks plays, where the Streams can tell.
func (f *streamFiles) SongOf(file string) uint32 {
	if of, ok := f.Streams.(interface{ SongOf(file string) uint32 }); ok {
		return of.SongOf(file)
	}
	return 0
}

func (f *streamFiles) current() *streamTree {
	lib := f.Library()
	if lib == nil {
		return nil
	}
	f.mu.Lock()
	t := f.tree
	f.mu.Unlock()
	if t != nil && t.lib == lib {
		return t
	}
	t = newStreamTree(lib) // some thousand songs take a while, and nobody waits for it at the lock
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tree == nil || f.tree.lib != lib {
		f.tree = t
	}
	return f.tree
}

type streamInfo struct {
	dir  bool
	size int64
	mod  time.Time
}

// lookup finds one name in a folder, whatever its case.
func (f *streamFiles) lookup(dir, name string) (string, bool) {
	t := f.current()
	if t == nil {
		return "", false
	}
	names, ok := t.dirs[dir]
	if !ok {
		return "", false
	}
	for _, exact := range []bool{true, false} {
		for _, n := range names {
			if n == name || !exact && strings.EqualFold(n, name) {
				return path.Join(dir, n), true
			}
		}
	}
	return "", false
}

// opened is the song behind a handle that a player has read from, whatever became of the song since; nil: nobody has it open.
func (f *streamFiles) opened(p string) StreamAudio {
	f.mu.Lock()
	defer f.mu.Unlock()
	if o := f.open[p]; o != nil {
		if gone, ok := o.StreamAudio.(interface{ Err() error }); ok && gone.Err() != nil { // it did not come whole; it is taken anew
			delete(f.open, p)
			closeAudio(o.StreamAudio)
			return nil
		}
		o.used = time.Now()
		return o.StreamAudio
	}
	return nil
}

func (f *streamFiles) audio(p string, id uint32) (StreamAudio, error) {
	if a := f.opened(p); a != nil {
		return a, nil
	}
	a, err := f.Open(id)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if o := f.open[p]; o != nil { // another request was quicker
		closeAudio(a)
		return o.StreamAudio, nil
	}
	if f.open == nil {
		f.open = map[string]*openAudio{}
	}
	f.open[p] = &openAudio{a, id, time.Now()}
	f.sweepLocked()
	return a, nil
}

func closeAudio(a StreamAudio) {
	if c, ok := a.(io.Closer); ok {
		c.Close()
	}
}

// loaded: a player says that it has this song of ours loaded.
func (f *streamFiles) loaded(id uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.open {
		if o.id == id {
			o.used = time.Now()
			if held, ok := o.StreamAudio.(interface{ Held() }); ok {
				held.Held()
			}
		}
	}
}

// sweepLocked sees to it that letGo comes. Caller holds f.mu.
func (f *streamFiles) sweepLocked() {
	if f.sweep == nil && len(f.open)+len(f.made) > 0 {
		f.sweep = time.AfterFunc(streamOpenSweep, f.letGo)
	}
}

// letGo closes what no player has any more.
func (f *streamFiles) letGo() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for p, o := range f.open {
		if time.Since(o.used) > streamOpenKept {
			delete(f.open, p)
			closeAudio(o.StreamAudio)
		}
	}
	for p, m := range f.made {
		if time.Since(m.used) > streamMadeKept {
			delete(f.made, p)
		}
	}
	f.sweep = nil
	f.sweepLocked()
}

// release lets go of every open song.
func (f *streamFiles) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.open {
		closeAudio(o.StreamAudio)
	}
	if f.open, f.made = nil, nil; f.sweep != nil {
		f.sweep.Stop()
		f.sweep = nil
	}
}

// madeBefore is a made file that players still read, nil without one. from, when it is given, is what it has to be made from.
func (f *streamFiles) madeBefore(p string, from any) *madeFile {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.made[p]
	if m == nil || from != nil && m.from != from {
		return nil
	}
	m.used = time.Now()
	return m
}

// build makes files that belong together, once for all who ask meanwhile, and without a lock: it takes a unit some tenths of a second.
func (f *streamFiles) build(p string, from any, files func() (map[string][]byte, error)) (*madeFile, error) {
	if m := f.madeBefore(p, from); m != nil {
		return m, nil
	}
	f.mu.Lock()
	m := f.making[from]
	if m == nil {
		if m = (&making{}); f.making == nil {
			f.making = map[any]*making{}
		}
		f.making[from] = m
	}
	f.mu.Unlock()
	m.once.Do(func() {
		m.files, m.err = files()
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.making, from)
		if f.made == nil {
			f.made = map[string]*madeFile{}
		}
		now, size := time.Now(), 0
		for p, b := range m.files {
			f.made[p] = &madeFile{b, from, now, now}
		}
		for _, k := range f.made {
			size += len(k.b)
		}
		for size > streamMadeBytes {
			oldest := ""
			for p, k := range f.made {
				if k.from != from && (oldest == "" || k.used.Before(f.made[oldest].used)) {
					oldest = p
				}
			}
			if oldest == "" {
				break
			}
			size -= len(f.made[oldest].b)
			delete(f.made, oldest)
		}
		f.sweepLocked()
	})
	if m.err != nil {
		return nil, m.err
	}
	now := time.Now()
	return &madeFile{m.files[p], from, now, now}, nil
}

// coverOf is what a picture is made from: the file of a song says it by its number.
type coverOf uint32

// file is what is made here: an analysis file, a cover, export.pdb. A player that reads one gets it from memory, whatever became better
// meanwhile; anew is a LOOKUP, which gets the newest one. With wait 0 nothing is made and nothing is read from a disk: that is asked where
// the READs of all songs that play stand in line. ErrNotYet says to ask again with some time.
func (f *streamFiles) file(t *streamTree, p string, n streamNode, anew bool, wait time.Duration) (*madeFile, error) {
	if !anew {
		if m := f.madeBefore(p, nil); m != nil {
			return m, nil
		}
	}
	if wait <= 0 {
		return nil, ErrNotYet
	}
	switch n.kind {
	case 'p':
		return f.build(p, t, func() (map[string][]byte, error) {
			b, err := buildPDB(t.lib.Tracks, t.lib.Playlists)
			return map[string][]byte{p: b}, err
		})
	case 'c':
		base := strings.TrimSuffix(strings.TrimSuffix(p, path.Ext(p)), "_m")
		return f.build(p, coverOf(n.id), func() (map[string][]byte, error) {
			b := f.Cover(n.id)
			if small, large := playerCover(b, false), playerCover(b, true); len(small) > 0 && len(large) > 0 {
				return map[string][]byte{base + path.Ext(p): small, base + "_m" + path.Ext(p): large}, nil
			}
			return nil, nil // it may come later: the next one who looks asks again
		})
	}
	a := f.Analysis(n.id, min(wait, streamAnalysisWait))
	if a == nil {
		return nil, ErrNotYet
	}
	return f.build(p, a, func() (map[string][]byte, error) {
		song := ""
		for _, tr := range t.lib.Tracks {
			if tr.ID == n.id {
				song = tr.Path
				break
			}
		}
		dat, ext, two, err := analysisFiles(song, a)
		base := strings.TrimSuffix(p, path.Ext(p))
		return map[string][]byte{base + ".DAT": dat, base + ".EXT": ext, base + ".2EX": two}, err
	})
}

// stat returns ErrNotYet for a file that is still being made and did not come within wait. anew: a player opens it.
func (f *streamFiles) stat(p string, anew bool, wait time.Duration) (streamInfo, uint32, error) {
	if a := f.opened(p); a != nil {
		return streamInfo{size: a.Size(), mod: a.ModTime()}, nfsOK, nil
	}
	t := f.current()
	if t == nil {
		return streamInfo{}, nfsStale, nil
	}
	if _, ok := t.dirs[p]; ok {
		return streamInfo{dir: true, mod: t.at}, nfsOK, nil
	}
	n, ok := t.files[p]
	if !ok {
		return streamInfo{}, nfsNoEnt, nil
	}
	if n.kind == 'a' {
		a, err := f.audio(p, n.id)
		if errors.Is(err, ErrNotYet) && wait > 0 && f.Loading(n.id, wait) {
			a, err = f.audio(p, n.id)
		}
		if errors.Is(err, ErrNotYet) {
			return streamInfo{}, nfsNoEnt, ErrNotYet
		}
		if err != nil {
			return streamInfo{}, nfsNoEnt, nil
		}
		return streamInfo{size: a.Size(), mod: a.ModTime()}, nfsOK, nil
	}
	m, err := f.file(t, p, n, anew, wait)
	if errors.Is(err, ErrNotYet) {
		return streamInfo{}, nfsNoEnt, ErrNotYet
	}
	if err != nil || len(m.b) == 0 {
		return streamInfo{}, nfsNoEnt, nil
	}
	return streamInfo{size: int64(len(m.b)), mod: m.at}, nfsOK, nil
}

// read returns ErrNotYet for what did not come within wait.
func (f *streamFiles) read(p string, off int64, count int, wait time.Duration) ([]byte, uint32, error) {
	a := f.opened(p)
	if a == nil {
		t := f.current()
		if t == nil {
			return nil, nfsStale, nil
		}
		n, ok := t.files[p]
		if !ok {
			return nil, nfsNoEnt, nil
		}
		if n.kind != 'a' {
			m, err := f.file(t, p, n, false, wait)
			if err != nil {
				return nil, nfsIO, err
			}
			from := min(off, int64(len(m.b)))
			return m.b[from:min(from+int64(count), int64(len(m.b)))], nfsOK, nil
		}
		var err error
		if a, err = f.audio(p, n.id); err != nil {
			return nil, nfsIO, nil
		}
	}
	if off >= a.Size() {
		return nil, nfsOK, nil
	}
	b := make([]byte, min(int64(count), a.Size()-off))
	got, err := a.ReadAt(b, off, wait)
	switch {
	case err == nil || errors.Is(err, io.EOF):
		return b[:got], nfsOK, nil
	case errors.Is(err, ErrNotYet):
		return nil, nfsIO, ErrNotYet
	}
	return nil, nfsIO, nil
}
