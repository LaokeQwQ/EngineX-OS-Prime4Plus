package webui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// The loudness-only queue of Track Gain on Load.
//
// Engine analyses a track on its own, so EngineX's library analysis skips it and no sidecar line exists for it. The
// load of such a track is answered with the estimate from its overview, and its file goes here: one job at a time,
// deduplicated by library row, on the resourceguard thread stream-sync uses for every background job (CPU 3,
// SCHED_IDLE, nice 19, idle I/O, a 10 ms pause for every 40 ms of work) and so behind Engine's audio and UI. Nothing is
// written to Engine's m.db: the result is one line of the loudness sidecar (analyzer.RecordFileLoudness).
//
// One worker. It runs on the guard's CPU (the background slice's CPU 3) and never runs two jobs at once; no other
// thread or process measures anything, and the avdec child of a job inherits the worker's CPU, SCHED_IDLE and nice.
//
// Two lists. A job from a load (urgent) goes before the backfill's (bulk): the DJ is waiting for that track. Both
// give way while a deck is loading a track (its file I/O comes first); bulk jobs also give way while any deck plays,
// is previewed or scratched (stream-sync's picture of the decks: the tick's play state, rb-deck-activity, and the
// Files view's X-EngineX-Batch). A job waits before it opens its file. If the activity starts while it reads, the
// decoder's next poll (Throttle.SetHold, within one read of a few thousand samples) ends the read, the file is
// closed and the job goes back to the front of its list to start again when the decks are quiet: a paused job never
// keeps a file open on a stick the DJ may want to eject.

type trackGainJob struct {
	key      trackGainKey
	file     string
	bulk     bool   // waits in the bulk list; a load that asks for the same row moves it to the urgent one
	backfill bool   // counted in the backfill's run
	check    bool   // a reading that was found by the file alone does not do (track_gain_refind.go)
	mdb      string // the library the backfill found it in
}

// errTrackGainYield ends a read that a deck's activity interrupts.
var errTrackGainYield = errors.New("track gain: a deck needs the disk")

// trackGainQueueSeams are what a test replaces.
type trackGainQueueSeams struct {
	guard   func() *resourceguard.Guard
	measure func(path string, t analyzer.Ticker) (analyzer.FileLoudness, error)
	// busy says whether a job must wait now, and why. Called at most every holdPoll while a job runs.
	busy func(bulk bool) (bool, string)
	// leaving says whether the DJ ejects the drive the file lies on, in this moment.
	leaving func(file string) bool
	// done is told of each measured (or already valid) reading, urgent or bulk.
	done func(job *trackGainJob, l *analyzer.TrackLoudness)
	// jobFailed is told of each job that ended without a reading (the file is gone, unreadable, or gave nothing before).
	jobFailed func(job *trackGainJob, err error)
	// prune drops the readings of a library's tracks that left it (#504). Run once per library and process, after
	// the first reading written for it, on the worker while the decks leave it alone.
	prune func(ctx context.Context, uuid string)
	// driveImport takes the readings of a library's drive copy that the deck lacks (track_gain_drive.go) and returns
	// how many it took. Asked before a track is measured: a reading another deck made is not measured again.
	driveImport func(ctx context.Context, uuid string) int
	// refind is asked before a track is measured for an older reading of its file (track_gain_refind.go); what it gives is
	// told what came out.
	refind   func(job *trackGainJob, st analyzer.FileStamp) func(analyzer.FileLoudness)
	holdPoll time.Duration
}

type trackGainBackfillError struct {
	Track   string `json:"track"`
	Message string `json:"message"`
}

type trackGainQueue struct {
	trackGainQueueSeams
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	urgent []*trackGainJob
	bulk   []*trackGainJob
	queued map[trackGainKey]*trackGainJob // waiting or running
	slot   trackGainSlot
	worker bool // the worker goroutine exists
	closed bool
	failed map[trackGainFailKey]bool // readings that gave nothing for this version of the file
	pruned map[string]bool           // libraries whose sidecar was pruned by this process
	// Totals since the process started.
	measured, failedTotal int
	// The backfill's own run (POST .../backfill): counters reset when a new run starts.
	bfSeq uint64
	bf    trackGainBackfill
}

// trackGainSlot is what the worker is doing.
type trackGainSlot struct {
	job    *trackGainJob
	paused string // why the job waits, "" when it does not
}

type trackGainFailKey struct {
	key   trackGainKey
	stamp analyzer.FileStamp
}

type trackGainBackfill struct {
	run     uint64
	state   string // "", scanning, running, done, canceled
	started time.Time
	// Found by the scan, and what has become of them.
	libs, rows, local int
	have              int // tracks that already had a valid reading
	total             int // tracks queued by this run
	done, skipped     int
	failed            int
	errs              []trackGainBackfillError
	scanErrs          []string
	cancelScan        context.CancelFunc
	pulled            bool // a drive was taken out before its songs were through
}

const trackGainMaxErrors = 50

func newTrackGainQueue(seams trackGainQueueSeams) *trackGainQueue {
	ctx, cancel := context.WithCancel(context.Background())
	if seams.measure == nil {
		seams.measure = analyzer.MeasureFileLoudness
	}
	if seams.holdPoll <= 0 {
		seams.holdPoll = 250 * time.Millisecond
	}
	return &trackGainQueue{trackGainQueueSeams: seams, ctx: ctx, cancel: cancel, queued: map[trackGainKey]*trackGainJob{}, failed: map[trackGainFailKey]bool{}, pruned: map[string]bool{}}
}

// trackGainQueue returns the server's queue, made on first use.
func (s *Server) trackGainQueue() *trackGainQueue {
	s.trackGainQMu.Lock()
	defer s.trackGainQMu.Unlock()
	if s.trackGainQ == nil {
		s.trackGainQ = newTrackGainQueue(trackGainQueueSeams{
			guard: func() *resourceguard.Guard {
				if s.jobs != nil && s.jobs.p.Guard != nil {
					return s.jobs.p.Guard
				}
				return resourceguard.New(resourceguard.DefaultConfig())
			},
			busy:        s.trackGainBusy,
			leaving:     s.onEjectingDrive,
			done:        s.trackGainJobDone,
			jobFailed:   s.trackGainJobFailed,
			prune:       s.trackGainPruneLibrary,
			driveImport: s.loudnessDriveImportUUID,
			refind:      s.trackGainRefind,
		})
	}
	return s.trackGainQ
}

func (q *trackGainQueue) close() {
	q.mu.Lock()
	q.closed = true
	if q.bf.cancelScan != nil {
		q.bf.cancelScan()
	}
	q.mu.Unlock()
	q.cancel()
	q.wg.Wait()
}

// enqueue adds a job unless the row is already waiting or running. A load asking for a row that waits in the bulk
// list moves it to the front. It reports whether the job was added.
func (q *trackGainQueue) enqueue(job *trackGainJob) bool {
	if job == nil || job.key.uuid == "" || job.key.id <= 0 || job.file == "" {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if cur, ok := q.queued[job.key]; ok {
		cur.check = cur.check || job.check
		if cur.bulk && !job.bulk {
			if !q.runningLocked(cur) {
				for i, b := range q.bulk {
					if b == cur {
						q.bulk = append(q.bulk[:i], q.bulk[i+1:]...)
						break
					}
				}
				q.urgent = append(q.urgent, cur)
			}
			cur.bulk = false
		}
		return false
	}
	q.queued[job.key] = job
	if job.bulk {
		q.bulk = append(q.bulk, job)
	} else {
		q.urgent = append(q.urgent, job)
	}
	if !q.worker {
		q.worker = true
		q.wg.Add(1)
		go q.run()
	}
	return true
}

// runningLocked says whether the worker holds the job.
func (q *trackGainQueue) runningLocked(job *trackGainJob) bool {
	return q.slot.job == job
}

// has says whether the row's job is waiting or running.
func (q *trackGainQueue) has(key trackGainKey) bool {
	if key.uuid == "" || key.id <= 0 {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.queued[key]
	return ok
}

// next takes the job the worker runs now: a load's first, then the backfill's.
func (q *trackGainQueue) next() *trackGainJob {
	q.mu.Lock()
	defer q.mu.Unlock()
	var job *trackGainJob
	switch {
	case q.closed || q.ctx.Err() != nil:
	case len(q.urgent) > 0:
		job, q.urgent = q.urgent[0], q.urgent[1:]
	case len(q.bulk) > 0:
		job, q.bulk = q.bulk[0], q.bulk[1:]
	}
	if job == nil {
		q.slot = trackGainSlot{}
		q.worker = false
		q.finishRunLocked()
		return nil
	}
	q.slot = trackGainSlot{job: job}
	return job
}

// finishRunLocked closes the backfill's run once nothing is left of it.
func (q *trackGainQueue) finishRunLocked() {
	if q.bf.state != "running" {
		return
	}
	for _, j := range q.queued {
		if j.backfill {
			return
		}
	}
	if q.bf.state = "done"; q.bf.pulled {
		q.bf.state = "canceled"
	}
}

// drivePulled ends the backfill of a library whose drive was taken out, with one line in the log: each of its songs had one, thousands of them (discussion 554).
func (q *trackGainQueue) drivePulled(job *trackGainJob) bool {
	if !job.backfill || job.mdb == "" {
		return false
	}
	if _, err := os.Stat(job.mdb); err == nil {
		return false // only this song is missing
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	n, rest := 1, q.bulk[:0]
	for _, j := range q.bulk {
		if j.mdb == job.mdb {
			delete(q.queued, j.key)
			n++
		} else {
			rest = append(rest, j)
		}
	}
	q.bulk, q.bf.pulled = rest, true
	q.bf.total -= n
	log.Printf("track-gain: %s was taken out: %d songs of the run are left unmeasured", filepath.Base(loudnessDriveRoot(job.mdb)), n)
	return true
}

func (q *trackGainQueue) run() {
	defer q.wg.Done()
	loop := func(t *resourceguard.Throttle) error {
		for {
			job := q.next()
			if job == nil {
				return nil
			}
			if !q.process(t, job) {
				continue // back in its list
			}
			q.mu.Lock()
			delete(q.queued, job.key)
			q.mu.Unlock()
		}
	}
	var err error
	if q.guard != nil {
		err = q.guard().Run(q.ctx, loop)
	} else {
		err = loop(nil)
	}
	if err != nil {
		q.mu.Lock()
		q.slot = trackGainSlot{}
		q.worker = false
		q.mu.Unlock()
	}
}

// urgentWaiting says whether a load's job waits behind the running one.
func (q *trackGainQueue) urgentWaiting() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.urgent) > 0
}

// isBulk reports whether job is one of the backfill's now: a load of the same song makes it urgent while it waits.
func (q *trackGainQueue) isBulk(job *trackGainJob) bool {
	if job == nil {
		return true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return job.bulk
}

// waitIdle blocks until no deck needs the disk for a job (bulk: one of the backfill's), and until the drive its file lies
// on is not being ejected. ok is false when the queue is closing; preempted is true when a preemptible job stopped waiting
// because a load's job came in (that one must not wait behind a backfill that waits).
func (q *trackGainQueue) waitIdle(job *trackGainJob, file string, preemptible bool) (ok, preempted bool) {
	for {
		bulk := q.isBulk(job)
		wait, why := false, ""
		if q.busy != nil {
			wait, why = q.busy(bulk)
		}
		if !wait && file != "" && q.leaving != nil && q.leaving(file) { // Engine tries to unmount the drive: not one file of it is opened
			wait, why = true, "drive ejecting"
		}
		q.setPaused(why)
		if !wait {
			return q.ctx.Err() == nil, false
		}
		if preemptible && bulk && q.urgentWaiting() {
			q.setPaused("")
			return true, true
		}
		select {
		case <-q.ctx.Done():
			return false, false
		case <-time.After(q.holdPoll):
		}
	}
}

// hold is the Throttle's hold function of one job: when a deck needs the disk, or a load's job is waiting behind a
// bulk one, it ends the read.
func (q *trackGainQueue) hold(job *trackGainJob) func(context.Context) error {
	var last time.Time
	return func(ctx context.Context) error {
		if time.Since(last) < q.holdPoll {
			return nil
		}
		last = time.Now()
		bulk := q.isBulk(job)
		if bulk && q.urgentWaiting() || q.leaving != nil && q.leaving(job.file) {
			return errTrackGainYield
		}
		if q.busy != nil {
			if wait, _ := q.busy(bulk); wait {
				return errTrackGainYield
			}
		}
		return nil
	}
}

func (q *trackGainQueue) setPaused(why string) {
	q.mu.Lock()
	q.slot.paused = why
	q.mu.Unlock()
}

// requeue puts a job that yielded back at the front of its list.
func (q *trackGainQueue) requeue(job *trackGainJob) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if job.bulk {
		q.bulk = append([]*trackGainJob{job}, q.bulk...)
	} else {
		q.urgent = append([]*trackGainJob{job}, q.urgent...)
	}
}

// process measures one job. A reading that is already valid for the file is not measured again. It reports false
// when the job yielded to a deck and went back to its list.
func (q *trackGainQueue) process(t *resourceguard.Throttle, job *trackGainJob) bool {
	name := filepath.Base(job.file)
	finish := func(counter *int, err error) {
		if err != nil && q.jobFailed != nil && q.ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			q.jobFailed(job, err) // before the queue's lock: the callback takes the deck state's
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		if job.backfill && q.bf.state != "" {
			*counter++
			if err != nil && len(q.bf.errs) < trackGainMaxErrors {
				q.bf.errs = append(q.bf.errs, trackGainBackfillError{Track: fmt.Sprintf("%s/%d %s", job.key.uuid, job.key.id, name), Message: err.Error()})
			}
		}
		if err != nil {
			q.failedTotal++
		}
	}
	ok, preempted := q.waitIdle(job, job.file, true)
	if preempted {
		q.requeue(job)
		return false
	}
	if !ok {
		return true
	}
	fi, err := os.Stat(job.file)
	if err != nil {
		if q.drivePulled(job) {
			return true
		}
		log.Printf("track-gain: loudness %s/%d: %v", job.key.uuid, job.key.id, err)
		finish(&q.bf.failed, err)
		return true
	}
	stamp := analyzer.StampOf(fi)
	have := func() (analyzer.LoudnessEntry, bool) {
		q.mu.Lock()
		check, bulk := job.check, job.bulk
		q.mu.Unlock()
		e, ok := analyzer.LookupLoudnessEntry(job.key.uuid, job.key.id)
		return e, ok && trackGainValidFor(e, fi, job.file) && !(e.Guess && (check || !bulk))
	}
	was, ok := have()
	if ok {
		if q.done != nil {
			q.done(job, &was.TrackLoudness) // measured by another job or a library analysis meanwhile
		}
		finish(&q.bf.skipped, nil)
		return true
	}
	if q.driveImport != nil && q.driveImport(q.ctx, job.key.uuid) > 0 {
		if e, ok := have(); ok {
			log.Printf("track-gain: loudness %s/%d %s: %.2f LUFS from the drive copy", job.key.uuid, job.key.id, name, e.LUFS)
			if q.done != nil {
				q.done(job, &e.TrackLoudness) // measured on another deck: its reading came with the drive
			}
			finish(&q.bf.skipped, nil)
			return true
		}
	}
	q.mu.Lock()
	known := q.failed[trackGainFailKey{job.key, stamp}]
	q.mu.Unlock()
	if known {
		finish(&q.bf.failed, errors.New("no loudness reading (measured before)"))
		return true
	}
	var ticker analyzer.Ticker
	if t != nil {
		t.SetHold(q.hold(job))
		ticker = t
	}
	var again func(analyzer.FileLoudness)
	if q.refind != nil {
		again = q.refind(job, stamp)
	}
	started := time.Now()
	fl, err := q.measure(job.file, ticker)
	if errors.Is(err, errTrackGainYield) && q.ctx.Err() == nil {
		q.requeue(job)
		return false
	}
	if err == nil {
		// The file must be the one that was measured.
		if fi2, e2 := os.Stat(job.file); e2 != nil || analyzer.StampOf(fi2) != stamp {
			err = errors.New("the file changed while it was read")
		}
	}
	if err == nil {
		err = analyzer.RecordFileLoudness(job.key.uuid, job.key.id, fl, stamp)
	}
	if err != nil {
		if q.drivePulled(job) {
			return true
		}
		if q.ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			log.Printf("track-gain: loudness %s/%d %s: %v", job.key.uuid, job.key.id, name, err)
			if _, gone := os.Stat(job.file); gone == nil { // a card pulled meanwhile says nothing about the song
				q.mu.Lock()
				q.failed[trackGainFailKey{job.key, stamp}] = true
				q.mu.Unlock()
			}
		}
		finish(&q.bf.failed, err)
		return true
	}
	log.Printf("track-gain: loudness %s/%d %s: %.2f LUFS peak %.2f dBFS stereo=%v in %s", job.key.uuid, job.key.id, name, fl.LUFS, fl.PeakDB, fl.Stereo, time.Since(started).Round(time.Millisecond))
	if was.Guess && was.Stamp == stamp && !analyzer.SameSound(was.TrackLoudness, analyzer.TrackLoudness{LUFS: fl.LUFS, PeakDB: max(fl.PeakDB, -200)}) {
		log.Printf("track-gain: loudness %s/%d %s: the reading found by its file was another song's: %.2f LUFS", job.key.uuid, job.key.id, name, was.LUFS)
	}
	q.mu.Lock()
	q.measured++
	q.mu.Unlock()
	finish(&q.bf.done, nil)
	if again != nil {
		again(fl)
	}
	if q.done != nil {
		q.done(job, &analyzer.TrackLoudness{LUFS: math.Round(fl.LUFS*100) / 100, PeakDB: math.Round(max(fl.PeakDB, -200)*100) / 100, PeakKnown: true, Source: analyzer.LoudnessBS1770})
	}
	q.pruneOnce(job.key.uuid)
	return true
}

// pruneOnce drops the readings of library uuid's tracks that left it, the first time this process writes a reading
// for the library while no deck plays or loads (a deck that does puts it off to the next reading).
func (q *trackGainQueue) pruneOnce(uuid string) {
	if q.prune == nil || q.ctx.Err() != nil {
		return
	}
	if q.busy != nil {
		if wait, _ := q.busy(true); wait {
			return
		}
	}
	q.mu.Lock()
	done := q.pruned[uuid]
	q.pruned[uuid] = true
	q.mu.Unlock()
	if !done {
		q.prune(q.ctx, uuid)
	}
}

// trackGainBusy is the queue's idea of "a deck needs the disk and the CPU now": the tick's states (loading blocks
// every job, playing blocks the bulk ones) and stream-sync's other sources of deck activity.
func (s *Server) trackGainBusy(bulk bool) (bool, string) {
	st := &trackGainState
	st.Lock()
	for ch := 0; ch < 4; ch++ {
		play, fresh := trackGainDeckStateLocked(ch)
		if !fresh {
			continue
		}
		if play == trackGainLoading {
			st.Unlock()
			return true, "deck loading"
		}
		if play == trackGainPlaying && bulk {
			st.Unlock()
			return true, "deck playing"
		}
	}
	st.Unlock()
	playing, loading := s.deckBusy("")
	switch {
	case loading:
		return true, "deck loading"
	case s.uiBusy():
		return true, "ui browsing"
	case playing && bulk:
		return true, "deck playing"
	}
	return false, ""
}

// trackGainJobDone takes a finished reading. Every deck that still holds the track and is stopped gets it in its feed
// record, so the hook works the gain out again; a deck that plays keeps the gain it has (the next load reads the
// sidecar).
func (s *Server) trackGainJobDone(job *trackGainJob, l *analyzer.TrackLoudness) {
	st := &trackGainState
	st.Lock()
	defer st.Unlock()
	for ch := 0; ch < 4; ch++ {
		if st.key[ch] != job.key {
			continue
		}
		if cur := st.loud[ch]; cur != nil && cur.Source == analyzer.LoudnessBS1770 && cur.LUFS == l.LUFS && cur.PeakKnown && (!l.PeakKnown || cur.PeakDB == l.PeakDB) {
			continue // already what the deck has
		}
		if !trackGainSettledLocked(ch) {
			log.Printf("track-gain: deck=%d %s/%d measured %.2f LUFS; the deck is not stopped: its gain stays, the next load uses the reading", ch+1, job.key.uuid, job.key.id, l.LUFS)
			st.held[ch], st.measure[ch] = l, trackGainMeasureHeld
			continue
		}
		st.loud[ch], st.held[ch], st.measure[ch] = l, nil, trackGainMeasureNone
		if err := trackGainFeedWriteLocked(ch, l, st.line[ch]); err != nil {
			log.Printf("track-gain: deck=%d feed: %v", ch+1, err)
			continue
		}
		log.Printf("track-gain: deck=%d %s/%d measured %.2f LUFS peak %.2f dBFS: feed updated", ch+1, job.key.uuid, job.key.id, l.LUFS, l.PeakDB)
	}
}

// trackGainJobFailed takes the news that a job ended without a reading: every deck that waits for it keeps its estimate,
// and its badge says that no measurement will come.
func (s *Server) trackGainJobFailed(job *trackGainJob, err error) {
	st := &trackGainState
	st.Lock()
	defer st.Unlock()
	for ch := 0; ch < 4; ch++ {
		if st.key[ch] == job.key && st.measure[ch] == trackGainMeasureQueued {
			st.measure[ch] = trackGainMeasureFailed
		}
	}
}
