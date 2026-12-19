package webui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	q.bf = trackGainBackfill{state: "scanning", started: time.Now(), cancelScan: cancel}
	q.wg.Add(1)
	q.mu.Unlock()
	go func() {
		defer q.wg.Done()
		defer cancel()
		scan := func(t *resourceguard.Throttle) error {
			s.trackGainScan(ctx, t, q)
			return nil
		}
		if q.guard != nil {
			if err := q.guard().Run(ctx, scan); err != nil {
				q.scanFinished(err)
			}
		} else {
			_ = scan(nil)
		}
	}()
	return true
}

func (q *trackGainQueue) scanFinished(err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.bf.state != "scanning" {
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

// trackGainScan walks the mounted libraries and queues the tracks that have no valid reading.
func (s *Server) trackGainScan(ctx context.Context, t *resourceguard.Throttle, q *trackGainQueue) {
	var err error
	defer func() { q.scanFinished(err) }()
	scanErr := func(format string, a ...any) {
		q.mu.Lock()
		if len(q.bf.scanErrs) < trackGainMaxErrors {
			q.bf.scanErrs = append(q.bf.scanErrs, fmt.Sprintf(format, a...))
		}
		q.mu.Unlock()
	}
	var last time.Time
	pause := func() bool { // the same waiting as a job's: no stat() on a stick while a deck needs it
		if t != nil && t.Tick() != nil {
			return false
		}
		if q.busy != nil && time.Since(last) >= q.holdPoll {
			// Not preempted by a load's job: the scan only reads the library and stats files.
			if ok, _ := q.waitIdle(true, false); !ok {
				return false
			}
			last = time.Now()
		}
		return ctx.Err() == nil
	}
	for _, mdb := range streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot) {
		if !pause() {
			err = ctx.Err()
			return
		}
		uuid, rows, e := trackGainLibraryRows(ctx, mdb)
		if e != nil {
			if !errors.Is(e, errNoLibrary) {
				scanErr("%s: %v", mdb, e)
			}
			continue
		}
		q.mu.Lock()
		q.bf.libs++
		q.bf.rows += len(rows)
		q.mu.Unlock()
		idx, e := analyzer.LoadLoudnessIndex(uuid)
		if e != nil {
			scanErr("%s: sidecar: %v", uuid, e)
			continue
		}
		libDir := filepath.Dir(filepath.Dir(mdb))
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
			q.mu.Lock()
			q.bf.local++
			q.mu.Unlock()
			if en, ok := idx[r.id]; ok && en.ValidFor(fi) {
				q.mu.Lock()
				q.bf.have++
				q.mu.Unlock()
				continue
			}
			if q.enqueue(&trackGainJob{key: trackGainKey{uuid, r.id}, file: file, bulk: true, backfill: true}) {
				q.mu.Lock()
				q.bf.total++
				q.mu.Unlock()
			}
		}
	}
}

var errNoLibrary = errors.New("no library")

// trackGainLibraryRows reads, read only, the library's uuid and its Track rows that have a path. The database is
// closed again before anything is looked up on the volume.
func trackGainLibraryRows(ctx context.Context, mdb string) (string, []scanRow, error) {
	if st, err := os.Stat(mdb); err != nil || !st.Mode().IsRegular() {
		return "", nil, errNoLibrary
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(1000)")
	if err != nil {
		return "", nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var uuid string
	if err := db.QueryRowContext(ctx, "SELECT uuid FROM Information LIMIT 1").Scan(&uuid); err != nil || uuid == "" {
		return "", nil, errNoLibrary
	}
	rs, err := db.QueryContext(ctx, "SELECT id, path FROM Track WHERE path IS NOT NULL AND path != '' ORDER BY id")
	if err != nil {
		return "", nil, err
	}
	defer rs.Close()
	var rows []scanRow
	for rs.Next() {
		var r scanRow
		if rs.Scan(&r.id, &r.path) == nil && r.id > 0 {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].id < rows[j].id })
	return uuid, rows, rs.Err()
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
