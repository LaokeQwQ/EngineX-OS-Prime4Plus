package webui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// Backfill of the loudness sidecar (Track Gain on Load):
//
//	POST   /v1/enginex/trackgain/backfill   (and /api/trackgain/backfill, behind the console login)
//	GET    the same: the run's state
//	DELETE the same: stop it (what is queued is dropped, the track being read finishes)
//
// It queues every local track of the mounted libraries (internal, SD, USB) that has no valid reading in the sidecar.
// The scan and the measurements run on the same background thread and queue as a load's measurement, behind it, and
// wait while a deck loads, plays, is previewed or scratched (trackGainBusy): a backfill can run through a whole set
// without taking anything from the decks. It writes the sidecar only, never m.db.

type trackGainBackfillStatus struct {
	State     string                   `json:"state"` // idle, scanning, running, done, canceled
	Queued    int                      `json:"queued"`
	Total     int                      `json:"total"`
	Done      int                      `json:"done"`
	Skipped   int                      `json:"skipped"` // had a reading by the time their turn came
	Failed    int                      `json:"failed"`
	Have      int                      `json:"have"`   // already had a valid reading when the scan met them
	Tracks    int                      `json:"tracks"` // library rows the scan looked at
	Local     int                      `json:"local"`  // of those, rows with a local audio file
	Libraries int                      `json:"libraries"`
	Current   string                   `json:"current,omitempty"` // the track being read
	Paused    string                   `json:"paused,omitempty"`  // why the current track waits: "deck playing", "deck loading"
	Progress  float64                  `json:"progress"`
	Errors    []trackGainBackfillError `json:"errors,omitempty"`
	ScanError []string                 `json:"scanErrors,omitempty"`
}

func (q *trackGainQueue) backfillStatus() trackGainBackfillStatus {
	q.mu.Lock()
	defer q.mu.Unlock()
	b := &q.bf
	st := trackGainBackfillStatus{State: b.state, Total: b.total, Done: b.done, Skipped: b.skipped, Failed: b.failed, Have: b.have,
		Tracks: b.rows, Local: b.local, Libraries: b.libs, Errors: append([]trackGainBackfillError(nil), b.errs...), ScanError: append([]string(nil), b.scanErrs...)}
	if st.State == "" {
		st.State = "idle"
	}
	for _, j := range q.queued {
		if j.backfill && !q.runningLocked(j) {
			st.Queued++
		}
	}
	if sl := q.slot; sl.job != nil {
		st.Current = filepath.Base(sl.job.file)
		st.Paused = sl.paused
	}
	if b.total > 0 {
		st.Progress = float64(b.done+b.skipped+b.failed) / float64(b.total)
	} else if st.State == "done" {
		st.Progress = 1
	}
	return st
}

// startBackfill begins a run unless one is going on. It reports whether it began one.
func (s *Server) startBackfill(q *trackGainQueue) bool {
	q.mu.Lock()
	if q.closed || q.bf.state == "scanning" || q.bf.state == "running" {
		q.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(q.ctx)
	q.bfSeq++
	run := q.bfSeq
	q.bf = trackGainBackfill{run: run, state: "scanning", started: time.Now(), cancelScan: cancel}
	q.wg.Add(1)
	q.mu.Unlock()
	go func() {
		defer q.wg.Done()
		defer cancel()
		scan := func(t *resourceguard.Throttle) error {
			s.trackGainScan(ctx, t, q, run)
			return nil
		}
		if q.guard != nil {
			if err := q.guard().Run(ctx, scan); err != nil {
				q.scanFinished(run, err)
			}
		} else {
			_ = scan(nil)
		}
	}()
	return true
}

func (q *trackGainQueue) scanFinished(run uint64, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.bf.run != run || q.bf.state != "scanning" {
		return
	}
	if err != nil {
		q.bf.state = "canceled"
		if !errors.Is(err, context.Canceled) {
			q.bf.scanErrs = append(q.bf.scanErrs, err.Error())
		}
		return
	}
	q.bf.state = "running"
	q.finishRunLocked()
}

// stopBackfill drops what the run still has queued. The track being read finishes.
func (q *trackGainQueue) stopBackfill() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.bf.state != "scanning" && q.bf.state != "running" {
		return
	}
	if q.bf.cancelScan != nil {
		q.bf.cancelScan()
	}
	keep := func(list []*trackGainJob) []*trackGainJob {
		out := list[:0]
		for _, j := range list {
			if j.backfill {
				delete(q.queued, j.key)
			} else {
				out = append(out, j)
			}
		}
		return out
	}
	q.bulk, q.urgent = keep(q.bulk), keep(q.urgent)
	q.bf.state = "canceled"
}

// scanRow is one Track row the scan read.
type scanRow struct {
	id   int64
	path string
}

// scanPause gives a walk over a library its waiting, the same as a job's: no stat() on a stick while a deck needs it. It is
// called before each step and says whether to go on.
func (q *trackGainQueue) scanPause(ctx context.Context, t *resourceguard.Throttle) func() bool {
	var last time.Time
	return func() bool {
		if t != nil && t.Tick() != nil {
			return false
		}
		if q.busy != nil && time.Since(last) >= q.holdPoll {
			// Not preempted by a load's job: the walk only reads the library and stats files.
			if ok, _ := q.waitIdle(nil, "", false); !ok {
				return false
			}
			last = time.Now()
		}
		return ctx.Err() == nil
	}
}

// trackGainScan walks the mounted libraries and queues the tracks that have no valid reading.
func (s *Server) trackGainScan(ctx context.Context, t *resourceguard.Throttle, q *trackGainQueue, run uint64) {
	var err error
	defer func() { q.scanFinished(run, err) }()
	scanErr := func(format string, a ...any) {
		q.mu.Lock()
		if q.bf.run == run && len(q.bf.scanErrs) < trackGainMaxErrors {
			q.bf.scanErrs = append(q.bf.scanErrs, fmt.Sprintf(format, a...))
		}
		q.mu.Unlock()
	}
	pause := q.scanPause(ctx, t)
	// Every Track id of each library, for dropping the readings of tracks that left it once the scan is through.
	libs := streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot)
	present := trackGainPresent(libs)
	first := trackGainSnapshot{}
	incomplete := len(libs) >= streamLibMax // a full list may leave a drive out
	for _, mdb := range libs {
		if !pause() {
			err = ctx.Err()
			return
		}
		lib, rows, e := readTrackGainLib(ctx, mdb)
		if e != nil {
			if !errors.Is(e, errNoLibrary) {
				scanErr("%s: %v", mdb, e)
			}
			// A library that was there when the scan listed it and cannot be read now (unplugged before its turn,
			// damaged, locked) may hold the only copy of some rows: nothing is dropped this time.
			if present[mdb] || !errors.Is(e, errNoLibrary) || errors.Is(e, errLibraryUnreadable) {
				incomplete = true
			}
			continue
		}
		if lib.ids == nil {
			incomplete = true
		}
		first[mdb] = lib
		uuid := lib.uuid
		q.mu.Lock()
		if q.bf.run == run {
			q.bf.libs++
			q.bf.rows += len(rows)
		}
		q.mu.Unlock()
		// A drive library first hands over the readings its drive copy has (made on another deck, or before a reset).
		s.loudnessDriveSync(ctx, mdb, loudnessDriveImport)
		idx, e := analyzer.LoadLoudnessIndex(uuid)
		if e != nil {
			scanErr("%s: sidecar: %v", uuid, e)
			continue
		}
		libDir := filepath.Dir(filepath.Dir(mdb))
		songs, have, other := 0, 0, 0 // for the log: other: a reading of the same number, but for a file of another size or time
		for _, r := range rows {
			if !pause() {
				err = ctx.Err()
				return
			}
			file := s.trackGainTrackFile(libDir, r.path)
			if file == "" {
				continue
			}
			fi, e := os.Stat(file)
			if e != nil {
				continue
			}
			songs++
			q.mu.Lock()
			if q.bf.run == run {
				q.bf.local++
			}
			q.mu.Unlock()
			en, ok := idx[r.id]
			if ok && trackGainValidFor(en, fi, file) {
				have++
				q.mu.Lock()
				if q.bf.run == run {
					q.bf.have++
				}
				q.mu.Unlock()
				continue
			}
			if ok {
				other++
			}
			if ctx.Err() != nil {
				err = ctx.Err()
				return
			}
			if q.enqueue(&trackGainJob{key: trackGainKey{uuid, r.id}, file: file, bulk: true, backfill: true, mdb: mdb}) {
				q.mu.Lock()
				if q.bf.run == run {
					q.bf.total++
				}
				q.mu.Unlock()
			}
		}
		log.Printf("track-gain: library %s (%s): %d songs, %d have a reading, %d more a reading of another version of the file", uuid, filepath.Base(loudnessDriveRoot(mdb)), songs, have, other)
	}
	if incomplete {
		return
	}
	if !pause() { // the second read touches the drives too
		err = ctx.Err()
		return
	}
	s.trackGainPruneVerified(ctx, first, "")
}

var errNoLibrary = errors.New("no library")

// errLibraryUnreadable: the file is there but its uuid could not be read (damaged, or locked past the timeout). The
// backfill passes over it as before; nothing is dropped from any sidecar while one is (it may hold a copy's rows).
var errLibraryUnreadable = fmt.Errorf("%w: unreadable", errNoLibrary)

// trackGainLib is one library as read for a prune: its uuid, its Track ids (nil: a row could not be read) and the
// m.db file it came from (a stick pulled and another plugged in at the same path is another file).
type trackGainLib struct {
	uuid string
	ids  []int64
	seq  int64 // Track's AUTOINCREMENT high-water mark (sqlite_sequence): no row older than the read has a higher id
	file os.FileInfo
}

// trackGainSnapshot is every library read, by m.db path.
type trackGainSnapshot map[string]trackGainLib

// trackGainPresent says which listed m.db files exist now.
func trackGainPresent(libs []string) map[string]bool {
	present := map[string]bool{}
	for _, mdb := range libs {
		if st, err := os.Stat(mdb); err == nil && st.Mode().IsRegular() {
			present[mdb] = true
		}
	}
	return present
}

// readTrackGainLib reads one library for a prune (and its rows for the backfill), with the identity of its file.
func readTrackGainLib(ctx context.Context, mdb string) (trackGainLib, []scanRow, error) {
	before, err := os.Stat(mdb)
	if err != nil || !before.Mode().IsRegular() {
		return trackGainLib{}, nil, errNoLibrary
	}
	uuid, rows, ids, seq, err := trackGainLibraryRows(ctx, mdb)
	if err != nil {
		return trackGainLib{}, nil, err
	}
	after, err := os.Stat(mdb)
	if err != nil || !os.SameFile(before, after) {
		return trackGainLib{}, nil, errLibraryUnreadable // replaced while it was read
	}
	if readTrackGainLibHook != nil {
		readTrackGainLibHook(mdb)
	}
	return trackGainLib{uuid: uuid, ids: ids, seq: seq, file: after}, rows, nil
}

// readTrackGainLibHook is called after each library read for a prune (tests).
var readTrackGainLibHook func(mdb string)

// readTrackGainLibs reads every library listed now. ok is false when one that is there cannot be read completely, or
// the list is full (it may leave a drive out).
func (s *Server) readTrackGainLibs(ctx context.Context) (trackGainSnapshot, bool) {
	libs := streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot)
	if len(libs) >= streamLibMax {
		return nil, false
	}
	present := trackGainPresent(libs)
	snap := trackGainSnapshot{}
	for _, mdb := range libs {
		lib, _, err := readTrackGainLib(ctx, mdb)
		if err != nil {
			if present[mdb] || !errors.Is(err, errNoLibrary) || errors.Is(err, errLibraryUnreadable) {
				return nil, false
			}
			continue
		}
		if lib.ids == nil {
			return nil, false
		}
		snap[mdb] = lib
	}
	return snap, true
}

// trackGainKeepSets compares two complete reads of the mounted libraries and gives, for each library uuid (or only
// the one named), what its loudness readings must keep: a track id in either read, or above the highest id the
// library had given out by either read (Track's AUTOINCREMENT mark, else the highest id read): Engine never reuses an
// id, so a row made after the reads is newer, while a missing id at or below the mark is a deleted track. ok is false
// when the two reads do not cover the same copies (a stick pulled, plugged in or replaced in between): then nothing
// may be dropped.
func trackGainKeepSets(first, second trackGainSnapshot, only string) (map[string]func(int64) bool, bool) {
	if len(first) != len(second) {
		return nil, false
	}
	type set struct {
		ids map[int64]bool
		max int64
	}
	sets := map[string]*set{}
	for mdb, a := range first {
		b, ok := second[mdb]
		if !ok || a.uuid != b.uuid || a.ids == nil || b.ids == nil || a.file == nil || b.file == nil || !os.SameFile(a.file, b.file) {
			return nil, false
		}
		if only != "" && a.uuid != only {
			continue
		}
		st := sets[a.uuid]
		if st == nil {
			st = &set{ids: map[int64]bool{}}
			sets[a.uuid] = st
		}
		st.max = max(st.max, a.seq, b.seq)
		for _, ids := range [][]int64{a.ids, b.ids} {
			for _, id := range ids {
				st.ids[id] = true
				st.max = max(st.max, id)
			}
		}
	}
	keep := map[string]func(int64) bool{}
	for uuid, st := range sets {
		if len(st.ids) == 0 {
			continue // a library without a single track keeps what it had
		}
		keep[uuid] = func(id int64) bool { return st.ids[id] || id > st.max }
	}
	return keep, true
}

// trackGainPruneVerified drops, from the loudness sidecar of each library of first (or only the one named), the
// readings of tracks no longer in it (#504). first is a complete read of every mounted library; right before the
// prune every library is read again, and nothing is dropped unless that read is complete and finds the same copies
// (same paths, uuids and m.db files). A reading stays while its id is in either read or newer than the library's
// AUTOINCREMENT mark at both reads. The
// sidecars of libraries that are not mounted are never touched: their drive may only be unplugged.
func (s *Server) trackGainPruneVerified(ctx context.Context, first trackGainSnapshot, only string) {
	second, ok := s.readTrackGainLibs(ctx)
	if !ok {
		return
	}
	keep, ok := trackGainKeepSets(first, second, only)
	if !ok {
		log.Printf("track-gain: the mounted libraries changed during the read; no loudness reading dropped")
		return
	}
	for uuid, live := range keep {
		n, err := analyzer.PruneLoudness(uuid, live)
		if err != nil {
			log.Printf("track-gain: loudness sidecar %s: %v", uuid, err)
			continue // the drive copies follow the deck's: a failed prune drops nothing from them either
		} else if n > 0 {
			log.Printf("track-gain: dropped the readings of %d tracks no longer in library %s", n, uuid)
		}
		s.loudnessDrivePrune(ctx, second, uuid, live)
	}
}

// trackGainPruneLibrary drops the readings of library uuid's tracks that left it, reading every mounted library twice
// (trackGainPruneVerified). Nothing is dropped when no copy is mounted or a library cannot be read.
func (s *Server) trackGainPruneLibrary(ctx context.Context, uuid string) {
	first, ok := s.readTrackGainLibs(ctx)
	if !ok {
		return
	}
	s.trackGainPruneVerified(ctx, first, uuid)
}

// trackGainLibraryRows reads the library's UUID, Track paths, all Track IDs (nil if incomplete), and its
// AUTOINCREMENT mark using one read-only connection. The database is closed before other work on the volume.
func trackGainLibraryRows(ctx context.Context, mdb string) (string, []scanRow, []int64, int64, error) {
	if st, err := os.Stat(mdb); err != nil || !st.Mode().IsRegular() {
		return "", nil, nil, 0, errNoLibrary
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(1000)")
	if err != nil {
		return "", nil, nil, 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var uuid sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT uuid FROM Information LIMIT 1").Scan(&uuid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil, nil, 0, errNoLibrary
		}
		return "", nil, nil, 0, errLibraryUnreadable
	}
	if !uuid.Valid || uuid.String == "" {
		return "", nil, nil, 0, errNoLibrary
	}
	rs, err := db.QueryContext(ctx, "SELECT id, path FROM Track ORDER BY id")
	if err != nil {
		return uuid.String, nil, nil, 0, err
	}
	var rows []scanRow
	ids := []int64{}
	for rs.Next() {
		var id int64
		var path sql.NullString
		if rs.Scan(&id, &path) != nil {
			ids = nil // skipped as before, but the id list is no longer complete
			continue
		}
		if id <= 0 {
			continue
		}
		if ids != nil {
			ids = append(ids, id)
		}
		if path.Valid && path.String != "" {
			rows = append(rows, scanRow{id: id, path: path.String})
		}
	}
	rsErr := rs.Err()
	_ = rs.Close() // Release the single connection before reading the sequence.
	if rsErr != nil {
		return uuid.String, nil, nil, 0, rsErr
	}
	// If the library has no AUTOINCREMENT record, its highest observed ID stands in for it.
	var seq sql.NullInt64
	var trackSeq int64
	if db.QueryRowContext(ctx, "SELECT seq FROM sqlite_sequence WHERE name = 'Track'").Scan(&seq) == nil && seq.Valid {
		trackSeq = seq.Int64
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
	return uuid.String, rows, ids, trackSeq, nil
}

func (s *Server) trackGainBackfillPost(w http.ResponseWriter, r *http.Request) {
	if trackGainRefuse(w) {
		return
	}
	if PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		fail(w, http.StatusConflict, errPerfModeBlocked)
		return
	}
	q := s.trackGainQueue()
	started := s.startBackfill(q)
	code := http.StatusOK // already running: nothing new began
	if started {
		code = http.StatusAccepted
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(q.backfillStatus())
}

func (s *Server) trackGainBackfillGet(w http.ResponseWriter, r *http.Request) {
	if trackGainRefuse(w) {
		return
	}
	respond(w, s.trackGainQueue().backfillStatus())
}

func (s *Server) trackGainBackfillDelete(w http.ResponseWriter, r *http.Request) {
	if trackGainRefuse(w) {
		return
	}
	q := s.trackGainQueue()
	q.stopBackfill()
	respond(w, q.backfillStatus())
}

// trackGainBackfillActive says whether a backfill scans or measures now. It does not make the queue.
func (s *Server) trackGainBackfillActive() bool {
	s.trackGainQMu.Lock()
	q := s.trackGainQ
	s.trackGainQMu.Unlock()
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.bf.state == "scanning" || q.bf.state == "running"
}
