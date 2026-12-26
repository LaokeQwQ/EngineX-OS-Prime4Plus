package webui

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// The gateway's table grows with every list the DJ opens (up to 40,000 rows, 17 MiB) and lives on over restarts. Writing it whole 3 s
// after each change took 1.3 s of CPU (6 s on a deck) and 125 MiB of memory at that size, on the processor and storage Engine runs on.
// So a change is appended to gateway-tracks.journal, and gateway-tracks.json is written whole only:
//   - by saveTracks, which every removal of rows uses (NAS reset, a server removed), and when stream-sync stops;
//   - when the file does not say what the journal's lines are read against (there is none, another NAS root or grid fix);
//   - when the journal has passed journalLimit and the deck is quiet, or has passed twice that;
//   - gatewayJournalIdle after the last change, once no deck plays or loads.
//
// gateway-tracks.json keeps its format, so an earlier version reads it and ignores "journal". That field names the journal that belongs
// to the file: a journal left behind by a power cut or by an earlier version's own write is never laid over a newer file. Both are
// synced before they count, as before: a cut loses at most the changes of the last trackSaveDelay, and the ID ceiling (gateway_ids.go)
// is not part of either.

// gatewayJournalMin is the journal size from which the file is written whole again (or half the file's size, when that is more).
var gatewayJournalMin int64 = 4 << 20

// gatewayJournalIdle is how long after the last change a quiet deck folds the journal into the file.
var gatewayJournalIdle = 2 * time.Minute

// gatewayLine is one line of the journal: the first names the file it belongs to, each other one holds one row as it is now.
type gatewayLine struct {
	Journal int64       `json:"journal,omitempty"`
	Track   *savedRef   `json:"t,omitempty"`
	List    *savedList  `json:"l,omitempty"`
	Album   *savedAlbum `json:"a,omitempty"`
}

// gatewayJournal is guarded by tidalGateway.mu; the two files are written under saveMu.
type gatewayJournal struct {
	tracks map[int64]struct{} // rows changed since the last write
	lists  map[string]struct{}
	albums map[int64]struct{}

	gen      int64  // "journal" of the file on disk; 0: a journal cannot be used with it
	root     string // its nasRoot and webdavGridFix
	gridFix  int
	size     int64 // bytes of the journal
	fileSize int64 // bytes of the file
	compact  bool  // rows left the table (eviction)
	idle     *time.Timer
}

func gatewayJournalPath(tracksPath string) string {
	return strings.TrimSuffix(tracksPath, ".json") + ".journal"
}

func (j *gatewayJournal) track(id int64) {
	if j.tracks == nil {
		j.tracks = map[int64]struct{}{}
	}
	j.tracks[id] = struct{}{}
}

func (j *gatewayJournal) list(id string) {
	if j.lists == nil {
		j.lists = map[string]struct{}{}
	}
	j.lists[id] = struct{}{}
}

func (j *gatewayJournal) album(id int64) {
	if j.albums == nil {
		j.albums = map[int64]struct{}{}
	}
	j.albums[id] = struct{}{}
}

// inStep reports whether the journal may be appended to. Caller holds g.mu.
func (g *tidalGateway) inStep() bool {
	j := &g.journal
	return j.gen != 0 && j.root == g.nasRoot && j.gridFix == g.webdavGridFix
}

// sameSavedRow reports whether a and b are written the same way, so that a list which is opened again writes nothing.
func sameSavedRow(a, b trackRef) bool {
	if a.session != b.session || a.guest != b.guest || a.file != b.file || a.drive != b.drive {
		return false
	}
	x, y := a.track, b.track
	if x.CoverURL != y.CoverURL { // a NAS may sign its cover address anew for every listing
		x, y = stripTrackAuth(x), stripTrackAuth(y)
	}
	x.ThumbURL, x.Preview, y.ThumbURL, y.Preview = "", "", "", "" // never written
	return reflect.DeepEqual(x, y)
}

// saveChanged is the save that follows a change: it appends the changed rows, or writes the file whole when the journal cannot take
// them (see the top of this file).
func (g *tidalGateway) saveChanged() {
	path := g.tracksPath()
	if path == "" {
		return
	}
	// While the file is written whole (6 s on a deck for a full table) no journal belongs to it. Ask after that: a DJ who browses on
	// would otherwise start the next whole write, and that one the next.
	g.saveMu.Lock()
	g.saveMu.Unlock() //nolint:staticcheck // only the wait
	g.mu.Lock()
	full := !g.inStep()
	j := &g.journal
	limit := max(gatewayJournalMin, j.fileSize/2)
	size, due := j.size, j.compact || j.size > limit
	g.mu.Unlock()
	if full || size > 2*limit || due && g.deckQuiet() {
		g.saveTracks()
		return
	}
	if err := g.appendChanged(path); err != nil {
		log.Printf("stream-sync: save gateway track IDs: %v", err)
	}
}

// deckQuiet reports whether a whole write disturbs nobody: no deck plays or loads and the DJ is not browsing.
func (g *tidalGateway) deckQuiet() bool {
	playing, loading := g.s.deckBusy("")
	return !playing && !loading && !g.s.uiBusy()
}

func (g *tidalGateway) appendChanged(path string) error {
	g.saveMu.Lock()
	defer g.saveMu.Unlock()
	g.mu.Lock()
	if g.savesClosed {
		g.mu.Unlock()
		return nil
	}
	g.saveTimer = nil // a later change arms a new one
	j := &g.journal
	if !g.inStep() { // a whole write is on its way, or failed
		g.scheduleSave()
		g.mu.Unlock()
		return nil
	}
	ids := make([]int64, 0, len(j.tracks))
	for id := range j.tracks {
		if _, ok := g.tracks[id]; ok {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b int64) int { return cmp.Compare(g.trackSeen[a], g.trackSeen[b]) })
	lines := make([]gatewayLine, 0, len(ids)+len(j.lists)+len(j.albums))
	for _, id := range ids {
		ref := g.tracks[id]
		lines = append(lines, gatewayLine{Track: &savedRef{id, stripTrackAuth(ref.track), ref.session, ref.guest, ref.file, ref.drive}})
	}
	for id := range j.lists {
		if ref, ok := g.lists[id]; ok {
			lines = append(lines, gatewayLine{List: &savedList{id, ref.session, ref.provider, ref.list, ref.guest}})
		}
	}
	for id := range j.albums {
		if ref, ok := g.albums[id]; ok {
			lines = append(lines, gatewayLine{Album: &savedAlbum{id, ref.session, ref.provider, ref.listID, ref.guest}})
		}
	}
	clear(j.tracks)
	clear(j.lists)
	clear(j.albums)
	gen, size := j.gen, j.size
	g.mu.Unlock()
	if len(lines) == 0 {
		return nil
	}
	var added int64
	err := retryAfterReap(customDirFromStatePath(path), func() (err error) {
		added, err = appendGatewayJournal(gatewayJournalPath(path), gen, size, lines)
		return err
	})
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		j.gen = 0 // the next change writes the file whole, which holds these rows too
		return err
	}
	j.size = size + added
	if j.idle == nil {
		j.idle = time.AfterFunc(gatewayJournalIdle, g.tidyJournal)
	} else {
		j.idle.Reset(gatewayJournalIdle)
	}
	return nil
}

// appendGatewayJournal adds lines to the journal of the file generation gen, which holds size bytes (0: it is begun anew), and syncs it.
func appendGatewayJournal(file string, gen, size int64, lines []gatewayLine) (int64, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if size == 0 {
		if err := enc.Encode(gatewayLine{Journal: gen}); err != nil {
			return 0, err
		}
	}
	for _, l := range lines {
		if err := enc.Encode(l); err != nil {
			return 0, err
		}
	}
	if st, err := os.Lstat(file); err == nil && !st.Mode().IsRegular() {
		return 0, errors.New("the gateway journal is not a file")
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if size == 0 {
		err = f.Truncate(0)
	} else if st, serr := f.Stat(); serr != nil {
		err = serr
	} else if st.Size() != size {
		err = errors.New("the gateway journal changed under us")
	}
	if err == nil {
		if _, err = f.WriteAt(buf.Bytes(), size); err == nil {
			err = f.Sync()
		}
		if err != nil {
			_ = f.Truncate(size) // no half a line stays behind, also for retryAfterReap's second try
		}
	}
	if err == nil {
		err = f.Close()
	}
	if err == nil && size == 0 {
		err = syncDir(filepath.Dir(file)) // the new name
	}
	return int64(buf.Len()), err
}

// tidyJournal folds the journal into the file when the deck is quiet.
func (g *tidalGateway) tidyJournal() {
	g.mu.Lock()
	j := &g.journal
	nothing := g.savesClosed || j.size == 0
	g.mu.Unlock()
	if nothing {
		return
	}
	if !g.deckQuiet() {
		g.mu.Lock()
		if !g.savesClosed && j.idle != nil {
			j.idle.Reset(gatewayJournalIdle)
		}
		g.mu.Unlock()
		return
	}
	g.saveTracks()
}

// gatewayRows are the rows of a journal file.
type gatewayRows struct {
	lines []gatewayLine
	gen   int64 // the file it belongs to
	size  int64 // its bytes; 0 when it is torn or unreadable, so that it is not appended to
}

// readGatewayJournal reads the journal. A line a power cut tore, and all after it, do not count.
func readGatewayJournal(file string) (out gatewayRows) {
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("stream-sync: gateway journal cannot be read (%T)", err)
		}
		return out
	}
	f, err := os.Open(file)
	if err != nil {
		log.Printf("stream-sync: gateway journal cannot be read (%T)", err)
		return out
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	var read int64
	for {
		b, err := r.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && len(b) == 0 {
				out.size = read
			} else {
				log.Printf("stream-sync: gateway journal ends in a torn line: ignored")
			}
			return out
		}
		var l gatewayLine
		if json.Unmarshal(b, &l) != nil {
			log.Printf("stream-sync: gateway journal holds a damaged line: it and what follows are ignored")
			return out
		}
		switch {
		case read == 0:
			if l.Journal == 0 {
				return out
			}
			out.gen = l.Journal
		case l.Track != nil || l.List != nil || l.Album != nil:
			out.lines = append(out.lines, l)
		}
		read += int64(len(b))
	}
}

// mergeGatewayJournal lays the journal's rows over the file's, as a whole write would have: a row there is the row, and it is the most
// recently used.
func mergeGatewayJournal(v *savedTracks, lines []gatewayLine) {
	if len(lines) == 0 {
		return
	}
	tracks, lists, albums := map[int64]savedRef{}, map[string]savedList{}, map[int64]savedAlbum{}
	var trackOrder []int64
	var listOrder []string
	var albumOrder []int64
	for _, l := range lines {
		switch {
		case l.Track != nil:
			tracks[l.Track.ID], trackOrder = *l.Track, append(trackOrder, l.Track.ID)
		case l.List != nil:
			lists[l.List.ID], listOrder = *l.List, append(listOrder, l.List.ID)
		case l.Album != nil:
			albums[l.Album.ID], albumOrder = *l.Album, append(albumOrder, l.Album.ID)
		}
	}
	v.Tracks = overlay(v.Tracks, tracks, trackOrder, func(r savedRef) int64 { return r.ID })
	v.Lists = overlay(v.Lists, lists, listOrder, func(r savedList) string { return r.ID })
	v.Albums = overlay(v.Albums, albums, albumOrder, func(r savedAlbum) int64 { return r.ID })
}

// overlay is base without the rows that newer holds, followed by newer's in the order each was last named in order.
func overlay[K comparable, R any](base []R, newer map[K]R, order []K, key func(R) K) []R {
	if len(newer) == 0 {
		return base
	}
	out := base[:0]
	for _, r := range base {
		if _, ok := newer[key(r)]; !ok {
			out = append(out, r)
		}
	}
	tail := make([]R, 0, len(newer))
	seen := make(map[K]bool, len(newer))
	for i := len(order) - 1; i >= 0; i-- {
		if k := order[i]; !seen[k] {
			seen[k] = true
			tail = append(tail, newer[k])
		}
	}
	slices.Reverse(tail)
	return append(out, tail...)
}

// tableSnapshot is the table as it was at one moment, to be written whole.
type tableSnapshot struct {
	next    int64
	tracks  []seenRow
	lists   []savedList // least recently used first
	albums  []savedAlbum
	root    string
	gridFix int
	gen     int64
}

type seenRow struct {
	seen, id int64
	ref      trackRef
}

// snapshotLocked copies the table. Caller holds g.mu.
func (g *tidalGateway) snapshotLocked() tableSnapshot {
	s := tableSnapshot{next: g.next, tracks: make([]seenRow, 0, len(g.tracks)), root: g.nasRoot, gridFix: g.webdavGridFix, gen: 1 + rand.Int64N(math.MaxInt64-1)}
	for id, ref := range g.tracks {
		s.tracks = append(s.tracks, seenRow{g.trackSeen[id], id, ref})
	}
	for id, ref := range g.lists {
		s.lists = append(s.lists, savedList{id, ref.session, ref.provider, ref.list, ref.guest})
	}
	slices.SortFunc(s.lists, func(a, b savedList) int { return cmp.Compare(g.listSeen[a.ID], g.listSeen[b.ID]) })
	for id, ref := range g.albums {
		s.albums = append(s.albums, savedAlbum{id, ref.session, ref.provider, ref.listID, ref.guest})
	}
	slices.SortFunc(s.albums, func(a, b savedAlbum) int { return cmp.Compare(g.albumSeen[a.ID], g.albumSeen[b.ID]) })
	return s
}

// encodeTable writes the bytes json.Marshal gives for the savedTracks of s, a row at a time: the whole text of a large table is never
// held in memory.
func encodeTable(w io.Writer, s tableSnapshot) error {
	b := bufio.NewWriterSize(w, 64<<10)
	var err error
	value := func(v any) {
		if err != nil {
			return
		}
		var text []byte
		if text, err = json.Marshal(v); err == nil {
			_, err = b.Write(text)
		}
	}
	text := func(t string) {
		if err == nil {
			_, err = b.WriteString(t)
		}
	}
	text(`{"next":`)
	value(s.next)
	text(`,"tracks":[`)
	for i, r := range s.tracks {
		if i > 0 {
			text(",")
		}
		value(savedRef{r.id, stripTrackAuth(r.ref.track), r.ref.session, r.ref.guest, r.ref.file, r.ref.drive})
	}
	text(`],"lists":`)
	if len(s.lists) == 0 {
		text("null")
	} else {
		for i, l := range s.lists {
			if i == 0 {
				text("[")
			} else {
				text(",")
			}
			value(l)
		}
		text("]")
	}
	for i, a := range s.albums {
		if i == 0 {
			text(`,"albums":[`)
		} else {
			text(",")
		}
		value(a)
	}
	if len(s.albums) > 0 {
		text("]")
	}
	if s.root != "" {
		text(`,"nasRoot":`)
		value(s.root)
	}
	if s.gridFix != 0 {
		text(`,"webdavGridFix":`)
		value(s.gridFix)
	}
	text(`,"journal":`)
	value(s.gen)
	text("}")
	if err != nil {
		return err
	}
	return b.Flush()
}

// writeTable writes s as the gateway file and returns its size. The write is atomic and synced, like providers.SaveJSON.
func writeTable(path string, s tableSnapshot) (int64, error) {
	if f := stateIO.Load(); f != nil && f.save != nil { // a test's storage
		var text bytes.Buffer
		if err := encodeTable(&text, s); err != nil {
			return 0, err
		}
		return int64(text.Len()), f.save(path, json.RawMessage(text.Bytes()))
	}
	var size int64
	err := retryAfterReap(customDirFromStatePath(path), func() (err error) {
		size, err = writeTableFile(path, s)
		return err
	})
	return size, err
}

func writeTableFile(path string, s tableSnapshot) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".credential-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(f.Name())
	err = f.Chmod(0o600)
	if err == nil {
		err = encodeTable(f, s)
	}
	if err == nil {
		err = f.Sync()
	}
	var size int64
	if st, serr := f.Stat(); err == nil {
		if serr != nil {
			err = serr
		} else {
			size = st.Size()
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	return size, os.Rename(f.Name(), path)
}
