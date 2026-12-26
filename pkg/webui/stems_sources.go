package webui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const (
	// stemsSourcesMinGap is the least time between two background scan starts.
	stemsSourcesMinGap = 15 * time.Second
	// stemsSourcesMaxGap caps the wait after scans that keep failing.
	stemsSourcesMaxGap = 5 * time.Minute
	// stemsSourcesGapPerScanTime: a scan that took long (many libraries, a slow stick) is not started again sooner than
	// this many times its own duration, so a batch of renders cannot keep the deck's CPU busy with listing folders.
	stemsSourcesGapPerScanTime = 4
	// streamedStemsMinGap is the least time between two looks at which streamed rows have Stems. That is one short list and one folder, not
	// every library, so the icon comes a few seconds after a render.
	streamedStemsMinGap = 3 * time.Second
	// stemsSourcesScanTimeout bounds one background scan.
	stemsSourcesScanTimeout = 90 * time.Second
)

// errStemsScanIncomplete is what a scan returns when it listed rows but could not read every library (a busy m.db, a
// stick that went away mid-scan). Its rows are used, but the result is not recorded as final, so it is tried again.
var errStemsScanIncomplete = errors.New("a library could not be scanned")

// stemsSourceCache holds the per-track "which engine made these stems" labels
// the deck's lists poll. It is filled by a background scan and never by a
// request. The function fields are nil in production and set by tests.
type stemsSourceCache struct {
	mu        sync.Mutex
	version   int
	epoch     string // names this server process: a bare counter restarts at 1 after a restart and would look unchanged
	ready     bool
	libs      map[string]map[string]string // lower-case library UUID -> track id -> tag
	origins   map[string]map[string]string // lower-case library UUID -> track id -> "<origin track id> <origin library uuid>" (Desktop exports only)
	computer  map[string]map[string]bool   // lower-case library UUID -> track ids whose Stems a computer made as a whole file (#548), as the last scan found them
	internal  string                       // the internal library's UUID in libs
	builtSig  string                       // signature the cache was built from
	hasSig    bool
	scanning  bool
	lastStart time.Time
	started   bool
	lastTook  time.Duration // how long the last finished scan took
	fails     int           // scans in a row that failed or were incomplete

	// streams: title -> the streamed rows of that title whose Stems exist (streamedStems). It has its own signature and pace.
	streams     map[string][]streamedRow
	streamsSig  string
	streamsRead bool // streams is what streamsSig stands for
	streamsBusy bool
	streamsAt   time.Time

	// mem keeps what made a stem file once the render receipts that said so have rolled over. Only the one running
	// scan touches it (scans never overlap), so it needs no lock of its own.
	mem    *stemSourceMemory
	memDir string

	scan func(ctx context.Context) ([]stems.StemFileInfo, error)
	sig  func() string
	now  func() time.Time
	took func() time.Duration // test hook: how long the scan that just ended took (the real elapsed time when nil)

	rows    func(ctx context.Context) (map[string][]streamedRow, error)
	rowsSig func() string
}

// streamedRow is a streamed row whose Stems exist: its id (a gateway row's number, or "tidal-77640617" for a row of Engine's own services) and
// the internal library's track that has the Stems.
type streamedRow struct {
	id    string
	track int64
}

// newestStemFiles picks, for every (library, track), the one Stems file in use: rows that name one track unambiguously. When
// two files belong to one track the newest one is, whatever order the rows came in.
func newestStemFiles(files []stems.StemFileInfo) map[string]map[int64]stems.StemFileInfo {
	newest := map[string]map[int64]stems.StemFileInfo{}
	for _, f := range files {
		uuid := strings.ToLower(strings.TrimSpace(f.LibraryUUID))
		if uuid == "" || f.TrackID <= 0 || f.BlockedReason != "" {
			continue
		}
		if newest[uuid] == nil {
			newest[uuid] = map[int64]stems.StemFileInfo{}
		}
		if cur, ok := newest[uuid][f.TrackID]; ok && (cur.MTimeUnix > f.MTimeUnix || (cur.MTimeUnix == f.MTimeUnix && cur.Filename <= f.Filename)) {
			continue
		}
		newest[uuid][f.TrackID] = f
	}
	return newest
}

// stemsSourcesFromFiles builds the label map from a scan: only rows that name
// one track unambiguously and carry a known engine.
func stemsSourcesFromFiles(files []stems.StemFileInfo) map[string]map[string]string {
	out := map[string]map[string]string{}
	for uuid, tracks := range newestStemFiles(files) {
		for id, f := range tracks {
			tag := stems.SourceTag(f)
			if tag == "" {
				continue
			}
			if out[uuid] == nil {
				out[uuid] = map[string]string{}
			}
			out[uuid][strconv.FormatInt(id, 10)] = tag
		}
	}
	return out
}

// stemsOriginsFromFiles lists the tracks whose Stems file is named after another library and number (an export of Engine DJ
// Desktop): "<origin track id> <origin library uuid>". Engine names that track's render job after the file, so the deck
// compares a queue event with this identity as well as with the track's own. Tracks named after themselves are absent.
func stemsOriginsFromFiles(files []stems.StemFileInfo) map[string]map[string]string {
	out := map[string]map[string]string{}
	for uuid, tracks := range newestStemFiles(files) {
		for id, f := range tracks {
			oid, ouuid := stemFileOrigin(f)
			if oid <= 0 {
				continue
			}
			if out[uuid] == nil {
				out[uuid] = map[string]string{}
			}
			out[uuid][strconv.FormatInt(id, 10)] = strconv.FormatInt(oid, 10) + " " + ouuid
		}
	}
	return out
}

// stemsByComputer lists the tracks whose Stems a computer made as a whole file and that lie in our folder (stems_computers.go, #548). Engine looks a drive's
// Stems through when the drive comes in and learns of others only when it makes them itself, so its rows of these songs have no Stems icon until the drive
// is plugged in again, although a deck that loads one has its Stems. The screen shows the icon for them. Nothing stale may be in here: a label without a
// file does no harm, an icon would.
func stemsByComputer(files []stems.StemFileInfo) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for uuid, tracks := range newestStemFiles(files) {
		for id, f := range tracks {
			if !f.Ours || f.Target != stems.TargetComputer || f.SizeBytes <= 0 {
				continue
			}
			if out[uuid] == nil {
				out[uuid] = map[string]bool{}
			}
			out[uuid][strconv.FormatInt(id, 10)] = true
		}
	}
	return out
}

// stemsSourcesSignature is a cheap fingerprint of what a scan reads: for every
// library its root plus the mtime and size of its Stems directory entry, and
// the render-history file. Stat calls only.
func (s *Server) stemsSourcesSignature() string {
	var b strings.Builder
	stat := func(p string) {
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%d:%d;", fi.ModTime().UnixNano(), fi.Size())
		} else {
			b.WriteString("-;")
		}
	}
	for _, lib := range s.stemsLibraries() {
		b.WriteString(lib.LibRoot)
		b.WriteByte('|')
		stat(stems.Dir(lib.LibRoot, false))
		stat(stems.Dir(lib.LibRoot, true))
	}
	if dir := s.stemsStateDir(); dir != "" {
		b.WriteString("history|")
		stat(filepath.Join(dir, stems.RenderHistoryName))
		b.WriteString("rendered|")
		stat(filepath.Join(dir, stems.RenderedLogName))
	}
	return b.String()
}

// streamedStemsSignature is the same for streamedStems: the list of streamed tracks and the internal library's Stems folder, where they are.
func (s *Server) streamedStemsSignature() string {
	var b strings.Builder
	for _, p := range []string{s.stemsFile(), filepath.Join(internalLibrary(), "Stems")} {
		if fi, err := os.Stat(p); err == nil {
			fmt.Fprintf(&b, "%d:%d;", fi.ModTime().UnixNano(), fi.Size())
		} else {
			b.WriteString("-;")
		}
	}
	return b.String()
}

// streamedStems lists the streamed tracks whose Stems exist, by the title their rows show: a gateway row by its number, a row of Engine's own
// services by its track ID ("tidal-77640617"). Engine knows nothing of them, so without this a list did not tell which tracks have Stems
// until one was loaded (#513). NAS rows are left out: their numbers change with the NAS.
func (s *Server) streamedStems(ctx context.Context) (map[string][]streamedRow, error) {
	s.stemsMu.Lock()
	lists := s.loadStemmed()
	s.stemsMu.Unlock()
	tracks := map[string][]providers.Track{} // by file
	for _, list := range lists {
		for _, e := range list {
			if isNASTrack(e.Track.Provider, e.Track.ID) {
				continue
			}
			if st, err := statStemmedPath(e.Path); err == nil && st.Mode().IsRegular() {
				tracks[e.Path] = append(tracks[e.Path], e.Track)
			}
		}
	}
	if len(tracks) == 0 {
		return nil, nil
	}
	ids, err := internalTrackIDsSettled(ctx, slices.Collect(maps.Keys(tracks))...)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(filepath.Join(internalLibrary(), "Stems"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	done := map[string]bool{}
	for _, f := range files {
		if id, rest, ok := strings.Cut(f.Name(), " "); ok && strings.HasSuffix(rest, ".stems") {
			done[id] = true
		}
	}
	rows, ours := map[string][]streamedRow{}, map[string]int64{}
	add := func(title, id string, track int64) {
		title = strings.TrimSpace(title)
		rows[title] = append(rows[title], streamedRow{id, track})
	}
	for p, list := range tracks {
		id := ids[p]
		if id == 0 || !done[strconv.FormatInt(id, 10)] {
			continue
		}
		for _, t := range list {
			if t.Provider == officialProvider {
				add(t.Title, t.ID, id)
			} else {
				ours[trackKey(t)] = id
			}
		}
	}
	if g := s.tidal; g != nil && len(ours) > 0 {
		g.mu.Lock()
		for id, ref := range g.tracks {
			if track := ours[trackKey(ref.track)]; track != 0 {
				add(ref.track.Title, strconv.FormatInt(id, 10), track)
			}
		}
		g.mu.Unlock()
	}
	for _, list := range rows {
		slices.SortFunc(list, func(a, b streamedRow) int { return strings.Compare(a.id, b.id) })
	}
	return rows, nil
}

// stemsSourcesScanFn lists every library's Stems and applies the label memory. A library whose rows could not be tied
// to a database (its m.db was busy or unreadable) or that could not be scanned at all makes the result incomplete.
func (s *Server) stemsSourcesScanFn(ctx context.Context) ([]stems.StemFileInfo, error) {
	files, _, failed := s.scanAllStemFilesStatus(ctx)
	if err := ctx.Err(); err != nil {
		return files, err
	}
	// A file that names its origin track was looked up in the library's database: when the row still has no database
	// UUID, that database could not be read just now (Engine holds it busy, the stick is going away). A linked database
	// is blocked on purpose, and a file whose name names no track is never looked up.
	incomplete := failed || slices.ContainsFunc(files, func(f stems.StemFileInfo) bool {
		return f.OriginTrackID > 0 && strings.TrimSpace(f.LibraryUUID) == "" && f.BlockedReason == ""
	})
	if dir := s.stemsStateDir(); dir != "" {
		if mem := s.stemsSrc.memory(dir); mem.reconcile(files, !incomplete) {
			mem.save(dir)
		}
	}
	if incomplete {
		return files, errStemsScanIncomplete
	}
	return files, nil
}

// memory returns the label memory of dir, loading it the first time. Only the running scan calls it.
func (c *stemsSourceCache) memory(dir string) *stemSourceMemory {
	if c.mem == nil || c.memDir != dir {
		c.mem, c.memDir = loadStemSourceMemory(dir), dir
	}
	return c.mem
}

// gap is the wait before the next scan may start: the minimum, stretched by how long the last scan took, and doubled
// for every failed or incomplete scan in a row (a library that never becomes readable must not cost a full scan
// every 15 s).
func (c *stemsSourceCache) gap() time.Duration {
	g := max(stemsSourcesMinGap, c.lastTook*stemsSourcesGapPerScanTime)
	for i := 0; i < c.fails && g < stemsSourcesMaxGap; i++ {
		g *= 2
	}
	return min(g, stemsSourcesMaxGap)
}

// maybeScan starts one background scan when the signature changed (or no cache
// exists yet), none runs, and the gap since the last start has passed.
func (c *stemsSourceCache) maybeScan(sig string, now time.Time, run func(sig string, started time.Time)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.scanning || (c.hasSig && c.builtSig == sig) {
		return
	}
	if c.started && now.Sub(c.lastStart) < c.gap() {
		return
	}
	c.scanning, c.started, c.lastStart = true, true, now
	go run(sig, now)
}

// finish stores a completed scan. An error keeps the old cache and the old
// signature, so it is tried again. A scan that found nothing where there were
// labels (a stick pulled mid-scan, every Stems file deleted) keeps the old
// labels, which no row shows without Stems, but still records its signature:
// the next real change of the Stems folders brings a new scan, and a library
// without any Stems is not scanned again every 15 s for nothing.
// An incomplete scan replaces the labels of the libraries it did read, keeps those of the others and is not
// recorded as final, so the rest is read as soon as the gap allows.
func (c *stemsSourceCache) finish(sig string, files []stems.StemFileInfo, err error, took time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scanning = false
	c.lastTook = took
	partial := errors.Is(err, errStemsScanIncomplete)
	if err != nil && !partial {
		c.fails++
		return
	}
	next, nextOrigins, computer := stemsSourcesFromFiles(files), stemsOriginsFromFiles(files), stemsByComputer(files)
	if partial { // the libraries that were not read keep theirs
		for uuid, ids := range c.computer {
			if !slices.ContainsFunc(files, func(f stems.StemFileInfo) bool { return strings.EqualFold(strings.TrimSpace(f.LibraryUUID), uuid) }) {
				computer[uuid] = ids
			}
		}
	}
	if !maps.EqualFunc(c.computer, computer, maps.Equal[map[string]bool]) {
		c.computer = computer
		c.version++
	}
	for _, f := range files {
		if u := strings.ToLower(strings.TrimSpace(f.LibraryUUID)); u != "" && f.DriveKind == "internal" {
			c.internal = u
			break
		}
	}
	switch {
	case partial:
		next = mergeSourceMaps(c.libs, next, files)
		nextOrigins = mergeSourceMaps(c.origins, nextOrigins, files)
		c.builtSig, c.hasSig = "", false
		c.fails++
	case len(next) == 0 && len(c.libs) > 0:
		c.builtSig, c.hasSig = sig, true
		c.fails = 0
		return
	default:
		c.builtSig, c.hasSig = sig, true
		c.fails = 0
	}
	if !c.ready || !equalSourceMaps(c.libs, next) || !equalSourceMaps(c.origins, nextOrigins) {
		c.version++
	}
	c.libs, c.origins, c.ready = next, nextOrigins, true
}

// maybeStreams looks again at which streamed rows have Stems when their signature changed, one look at a time. After a failure (Engine holds
// its library) the rows known so far stay, and the next poll tries again.
func (c *stemsSourceCache) maybeStreams(sig string, now time.Time, read func(context.Context) (map[string][]streamedRow, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.streamsBusy || c.streamsRead && c.streamsSig == sig || !c.streamsAt.IsZero() && now.Sub(c.streamsAt) < streamedStemsMinGap {
		return
	}
	c.streamsBusy, c.streamsAt = true, now
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), stemsSourcesScanTimeout)
		defer cancel()
		rows, err := read(ctx)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.streamsBusy, c.streamsRead = false, err == nil
		if err != nil {
			return
		}
		c.streamsSig = sig
		if !maps.EqualFunc(c.streams, rows, slices.Equal[[]streamedRow]) {
			c.streams = rows
			c.version++
		}
	}()
}

// mergeSourceMaps overlays a partial scan's maps on the old ones: a library the scan read (any row names its UUID, even one
// without a usable label) is replaced, every other library keeps what it had.
func mergeSourceMaps(old, next map[string]map[string]string, files []stems.StemFileInfo) map[string]map[string]string {
	merged := maps.Clone(old)
	if merged == nil {
		merged = map[string]map[string]string{}
	}
	read := map[string]bool{}
	for _, f := range files {
		if u := strings.ToLower(strings.TrimSpace(f.LibraryUUID)); u != "" {
			read[u] = true
		}
	}
	for uuid := range read {
		delete(merged, uuid)
	}
	for uuid, m := range next {
		merged[uuid] = m
	}
	return merged
}

func equalSourceMaps(a, b map[string]map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || !maps.Equal(av, bv) {
			return false
		}
	}
	return true
}

func newStemsSourcesEpoch() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

// stemsSources serves GET /v1/enginex/stems/sources?since=N&epoch=E to the deck's QML.
// It never scans inline: it answers from the cache and kicks off a background
// refresh when the cheap signature says the stems may have changed. The deck
// sends the version and the epoch it holds: "unchanged" (an empty 204) needs both
// to match, so a server that restarted and reached the same version number with
// different labels is not mistaken for the old one. A caller that sends no epoch
// is compared by version alone.
func (s *Server) stemsSources(w http.ResponseWriter, r *http.Request) {
	if rejectCrossOrigin(w, r) {
		return
	}
	c := &s.stemsSrc
	sigFn, nowFn, scanFn, rowsFn, rowsSigFn := c.sig, c.now, c.scan, c.rows, c.rowsSig
	if sigFn == nil {
		sigFn = s.stemsSourcesSignature
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	if scanFn == nil {
		scanFn = s.stemsSourcesScanFn
	}
	if rowsFn == nil {
		rowsFn = s.streamedStems
	}
	if rowsSigFn == nil {
		rowsSigFn = s.streamedStemsSignature
	}
	c.maybeStreams(rowsSigFn(), nowFn(), rowsFn)
	c.maybeScan(sigFn(), nowFn(), func(sig string, _ time.Time) {
		ctx, cancel := context.WithTimeout(context.Background(), stemsSourcesScanTimeout)
		defer cancel()
		began := time.Now() // real time, not the test clock: the clock decides when to scan, this says what a scan costs
		files, err := scanFn(ctx)
		took := time.Since(began)
		if c.took != nil {
			took = c.took()
		}
		c.finish(sig, files, err, took)
	})

	c.mu.Lock()
	if c.epoch == "" {
		c.epoch = newStemsSourcesEpoch()
	}
	version, epoch, ready := c.version, c.epoch, c.ready
	libs, origins, computer := c.libs, c.origins, c.computer
	streams := map[string]map[string]string{} // title -> row id -> what made its Stems, as for the library's rows; "" while that is not known
	for title, rows := range c.streams {
		streams[title] = map[string]string{}
		for _, r := range rows {
			streams[title][r.id] = libs[c.internal][strconv.FormatInt(r.track, 10)]
		}
	}
	c.mu.Unlock() // the map is replaced, never mutated, so sharing it is safe
	q := r.URL.Query()
	if since, err := strconv.Atoi(q.Get("since")); err == nil && ready && since == version && (!q.Has("epoch") || q.Get("epoch") == epoch) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if libs == nil {
		libs = map[string]map[string]string{}
	}
	if origins == nil {
		origins = map[string]map[string]string{}
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, map[string]any{"version": version, "epoch": epoch, "ready": ready, "libraries": libs, "origins": origins, "streams": streams, "computer": computer})
}
