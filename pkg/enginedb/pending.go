package enginedb

// Library edits asked for while Engine has the drive open (inuse.go) wait in
// Database2/enginex-pending.json. engine-guardian applies them from the mount
// hook's private pre-mount, before Engine opens the library again.
//
// The queue is applied in portions (#505). A large Traktor import does not
// fit one transaction of an insertion on a slow card, and with one transaction for all of it no
// insertion got any further than the one before. Each portion is one transaction of m.db; only
// when it is safely on the drive is the queue shortened by it. A drive pulled out in between
// therefore has the old queue and finds a part of it applied already: every kind of edit gives
// the same rows when it is applied twice.

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

const PendingFile = "enginex-pending.json"

// PendingCue is one Hot Cue edit: label and colour always, the position only
// when given (milliseconds).
type PendingCue struct {
	TrackID    int64    `json:"trackId"`
	Index      int      `json:"index"`
	Label      string   `json:"label"`
	Color      string   `json:"color"`
	PositionMS *float64 `json:"positionMs,omitempty"`
}

// PendingTrackMetadata is a complete metadata edit for one Engine track.
// Empty strings are meaningful: they clear the corresponding field.
type PendingTrackMetadata struct {
	TrackID int64  `json:"trackId"`
	Genre   string `json:"genre"`
	Comment string `json:"comment"`
	Label   string `json:"label"`
}

type Pending struct {
	Relocate      []Move                 `json:"relocate,omitempty"`
	HotCues       []PendingCue           `json:"hotCues,omitempty"`
	TrackMetadata []PendingTrackMetadata `json:"trackMetadata,omitempty"`
	// BeatGrids are AI beatgrid repairs (beatgrid_repair.go): only the adjusted grid changes.
	BeatGrids []PendingBeatgrid `json:"beatGrids,omitempty"`
	// Traktor imports (traktor_import.go, #505) and Serato imports (serato_import.go, #591, Source
	// "serato"): merged with the row as it is when applied.
	Traktor []PendingTraktor `json:"traktor,omitempty"`
	// Last says why edits are still here after an insertion that should have applied them.
	Last *PendingNote `json:"last,omitempty"`
}

var pendingMu sync.Mutex

// statRelocate is injectable so transient filesystem errors can be tested even as root.
var statRelocate = os.Stat

func permanentStatError(err error) bool {
	return errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.ENAMETOOLONG) ||
		errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.ELOOP)
}

func pendingPath(root string) string {
	return filepath.Join(root, "Engine Library", "Database2", PendingFile)
}

func readPending(path string) (Pending, error) {
	var p Pending
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(b, &p)
}

func writePending(path string, p Pending) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".enginex-pending-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		_ = tmp.Close()
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	ok = true
	return syncPendingDir(path)
}

// QueuePending adds edits to the drive's queue. root holds "Engine Library".
func QueuePending(ctx context.Context, root string, add func(*Pending)) error {
	// The queue is read, changed and written back: under the volume's lock, or an edit queued
	// while another process applies the queue is lost with it.
	_, release, err := HoldForEdit(ctx, root)
	if err != nil {
		return err
	}
	defer release()
	pendingMu.Lock()
	defer pendingMu.Unlock()
	path := pendingPath(root)
	if err := safeFile(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	p, err := readPending(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("pending edits unreadable: %w", err)
	}
	add(&p)
	return writePending(path, p)
}

// PendingNote says why edits are still queued after an insertion. At is when that was first so.
type PendingNote struct {
	At      string `json:"at,omitempty"`
	Applied int    `json:"applied,omitempty"` // edits that insertion did apply
	Why     string `json:"why"`               // one of the Pending* keys
	Detail  string `json:"detail,omitempty"`  // an error's text, for the log and the report
}

// Why edits stay queued (stable keys for the Web Console).
const (
	PendingTime     = "time"      // the insertion's time ran out; the next one goes on there
	PendingInUse    = "in-use"    // another program has the library open
	PendingDamaged  = "damaged"   // the library failed its check
	PendingReadOnly = "read-only" // the drive cannot be written
	PendingNotReady = "not-ready" // the library's own check did not come to an end
	PendingBackup   = "backup"    // the safety copy these edits need first could not be made
	PendingNoTrack  = "no-track"  // the library has no such track any more
	PendingFailed   = "failed"    // the write failed
)

// PendingCounts is how many edits of each kind are queued.
type PendingCounts struct {
	Relocate      int `json:"relocate,omitempty"`
	HotCues       int `json:"hotCues,omitempty"`
	TrackMetadata int `json:"trackMetadata,omitempty"`
	BeatGrids     int `json:"beatGrids,omitempty"`
	Traktor       int `json:"traktor,omitempty"`
	Serato        int `json:"serato,omitempty"`
}

func (c PendingCounts) Total() int {
	return c.Relocate + c.HotCues + c.TrackMetadata + c.BeatGrids + c.Traktor + c.Serato
}

func (p Pending) counts() PendingCounts {
	c := PendingCounts{Relocate: len(p.Relocate), HotCues: len(p.HotCues), TrackMetadata: len(p.TrackMetadata), BeatGrids: len(p.BeatGrids)}
	for _, e := range p.Traktor {
		if e.Source == SourceSerato {
			c.Serato++
		} else {
			c.Traktor++
		}
	}
	return c
}

// PendingResult is what ApplyPendingEdits did.
type PendingResult struct {
	Applied int
	Left    PendingCounts
	Why     string // why some are left, one of the Pending* keys
	Detail  string
	// Done are the applied edits. A caller that puts an older copy of the library back afterwards
	// gives them to RequeuePending first.
	Done Pending
}

// HasPending reports whether edits are queued for the drive at root (one lstat).
func HasPending(root string) bool {
	_, err := os.Lstat(pendingPath(root))
	return err == nil
}

// ReadPendingState returns what is queued for the drive at root, and why it still is.
func ReadPendingState(root string) (PendingCounts, *PendingNote, error) {
	path := pendingPath(root)
	if err := safeFile(path); err != nil {
		return PendingCounts{}, nil, err
	}
	p, err := readPending(path)
	if errors.Is(err, os.ErrNotExist) {
		return PendingCounts{}, nil, nil
	}
	if err != nil {
		return PendingCounts{}, nil, fmt.Errorf("pending edits unreadable: %w", err)
	}
	return p.counts(), p.Last, nil
}

// DiscardPending throws the drive's queued edits away and says how many there were. The library
// is not touched: what was applied stays.
func DiscardPending(ctx context.Context, root string) (PendingCounts, error) {
	_, release, err := HoldForEdit(ctx, root)
	if err != nil {
		return PendingCounts{}, err
	}
	defer release()
	pendingMu.Lock()
	defer pendingMu.Unlock()
	path := pendingPath(root)
	if err := safeFile(path); err != nil {
		return PendingCounts{}, err
	}
	p, err := readPending(path)
	if errors.Is(err, os.ErrNotExist) {
		return PendingCounts{}, nil
	}
	// A queue that cannot be read can still be thrown away: it holds nothing that could be applied.
	if err := os.Remove(path); err != nil {
		return PendingCounts{}, err
	}
	return p.counts(), syncPendingDir(path)
}

// RequeuePending puts edits back in front of the queue: the library they were applied to is about
// to be replaced by an older copy of it.
func RequeuePending(ctx context.Context, root string, done Pending) error {
	if done.counts().Total() == 0 {
		return nil
	}
	return QueuePending(ctx, root, func(p *Pending) {
		p.Relocate = append(done.Relocate, p.Relocate...)
		p.HotCues = append(done.HotCues, p.HotCues...)
		p.TrackMetadata = append(done.TrackMetadata, p.TrackMetadata...)
		p.BeatGrids = append(done.BeatGrids, p.BeatGrids...)
		p.Traktor = append(done.Traktor, p.Traktor...)
	})
}

// NotePending writes into the queue why it was not applied, for the Web Console. The file is
// written only when the reason is a new one. Without a queue it does nothing.
func NotePending(ctx context.Context, root, why, detail string) error {
	if !HasPending(root) {
		return nil
	}
	_, release, err := HoldForEdit(ctx, root)
	if err != nil {
		return err
	}
	defer release()
	pendingMu.Lock()
	defer pendingMu.Unlock()
	path := pendingPath(root)
	if err := safeFile(path); err != nil {
		return err
	}
	p, err := readPending(path)
	if err != nil {
		return err
	}
	if p.Last != nil && p.Last.Why == why && p.Last.Detail == detail {
		return nil
	}
	p.Last = newPendingNote(0, why, detail)
	return writePending(path, p)
}

func newPendingNote(applied int, why, detail string) *PendingNote {
	return &PendingNote{At: time.Now().UTC().Format(time.RFC3339), Applied: applied, Why: why, Detail: detail}
}

// syncPendingDir makes the queue's rename or removal durable, so that a drive pulled out much later
// does not show edits again that Engine has worked on since.
func syncPendingDir(path string) error {
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// ErrLibraryDamaged: the library failed SQLite's own check.
var ErrLibraryDamaged = errors.New("the library is damaged")

// CheckLibrary reads the whole library of the drive at root: ErrLibraryDamaged when it is damaged,
// another error when that could not be found out.
func CheckLibrary(ctx context.Context, root string) error {
	ctx, release, err := HoldForEdit(ctx, root)
	if err != nil {
		return err
	}
	defer release()
	// For writing: a transaction that was cut off is rolled back before the library is judged.
	db, err := OpenLibraryRW(ctx, root, "_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	defer db.Close()
	var chk string
	rbstate.ReadAhead(ctx, filepath.Join(root, "Engine Library", "Database2", "m.db"))
	err = db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&chk)
	var code interface{ Code() int }
	if errors.As(err, &code) && (code.Code()&0xff == 11 || code.Code()&0xff == 26) { // SQLITE_CORRUPT, SQLITE_NOTADB
		return fmt.Errorf("%w: %v", ErrLibraryDamaged, err)
	}
	if err != nil {
		return err
	}
	if chk != "ok" {
		return fmt.Errorf("%w: %s", ErrLibraryDamaged, chk)
	}
	return nil
}

// ApplyPending is ApplyPendingEdits for a caller that only needs the number.
func ApplyPending(ctx context.Context, root string) (int, error) {
	r, err := ApplyPendingEdits(ctx, root)
	return r.Applied, err
}

var (
	// pendingPortion is how long a portion gathers edits before it is committed.
	pendingPortion = time.Second
	// pendingCommitted, in tests, runs after a portion's commit and before the queue is shortened.
	pendingCommitted func()
)

// The order of the phases. Relocations come last: a Traktor import names its row by the path it was
// queued with, and the copy of the whole library a relocation needs first must not use up the time
// of the edits that need none. Beat grid repairs need such a copy once.
const (
	phaseRows = iota
	phaseGrids
	phaseRelocate
	phaseStreams // Engine's streaming database, a file of its own
)

type pendingOutcome int

const (
	pendingApplied pendingOutcome = iota
	pendingDropped                // there is nothing to write any more
	pendingKept                   // stays in the queue
)

// pendingOp is one queued edit.
type pendingOp struct {
	phase int
	put   func(*Pending) // adds the edit to a queue
	apply func(ctx context.Context, tx *sql.Tx) (pendingOutcome, map[string]TraktorRecord, error)
}

type pendingRun struct {
	ctx          context.Context
	root, path   string
	dbPath       string
	ops          []pendingOp
	at           int         // ops before it are done with
	kept         []pendingOp // of those, the ones that stay queued
	res          PendingResult
	commit       time.Duration // the longest a portion took to commit and to shorten the queue
	total        time.Duration // the time there was at the start, 0: no limit
	portions     int
	changed      bool         // the queue is no longer what it was when it was read
	note         *PendingNote // the reason in the queue file
	hasCueTable  bool
	knowCueTable bool
}

// ApplyPendingEdits writes the queued edits into the library of the drive at root, as many as ctx's
// deadline allows, and takes them out of the queue. An edit whose track, file or audited state is
// gone is dropped; one the library cannot take now stays. It refuses while another process has the
// library open. An error ends the run; what was committed before it is out of the queue.
func ApplyPendingEdits(ctx context.Context, root string) (PendingResult, error) {
	if !HasPending(root) {
		return PendingResult{}, nil // nothing queued: a look takes no lock
	}
	ctx, release, err := HoldForEdit(ctx, root)
	if err != nil {
		return PendingResult{}, err
	}
	defer release()
	pendingMu.Lock()
	defer pendingMu.Unlock()
	r := &pendingRun{ctx: ctx, root: root, path: pendingPath(root), dbPath: filepath.Join(root, "Engine Library", "Database2", "m.db")}
	if err := safeFile(r.path); err != nil {
		return PendingResult{}, err
	}
	p, err := readPending(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return PendingResult{}, nil
	}
	if err != nil {
		return PendingResult{}, fmt.Errorf("pending edits unreadable: %w", err)
	}
	r.ops = r.plan(p)
	if len(r.ops) == 0 {
		return r.res, r.removeQueue()
	}
	r.note = p.Last
	if dl, ok := ctx.Deadline(); ok {
		r.total = max(time.Until(dl), 1)
	}
	if st, serr := os.Stat(r.dbPath); serr != nil || st.Size() == 0 {
		r.res.Why = PendingNotReady // no library yet: opening it would make an empty one
	} else if LibraryInUse(root) {
		r.res.Why = PendingInUse
		err = ErrLibraryInUse
	} else {
		err = r.run()
	}
	left := r.queue()
	r.res.Left = left.counts()
	if r.res.Left.Total() == 0 {
		r.res.Why, r.res.Detail = "", ""
		return r.res, err
	}
	if r.res.Why == "" {
		r.res.Why = PendingFailed
	}
	if err != nil && r.res.Detail == "" && !errors.Is(err, ErrLibraryInUse) {
		r.res.Detail = err.Error()
	}
	// The queue file already is what is left; after a run that got on its reason may be another one. A
	// run that changed nothing leaves the file as it is, and the reason to its caller (NotePending).
	if r.changed && (r.note == nil || r.note.Why != r.res.Why || r.note.Detail != r.res.Detail || r.note.Applied != r.res.Applied) {
		left.Last = newPendingNote(r.res.Applied, r.res.Why, r.res.Detail)
		if werr := writePending(r.path, left); werr != nil && err == nil {
			err = werr
		}
	}
	return r.res, err
}

// plan lists the queued edits in the order they are applied in.
func (r *pendingRun) plan(p Pending) []pendingOp {
	var ops []pendingOp
	add := func(phase int, put func(*Pending), apply func(context.Context, *sql.Tx) (pendingOutcome, map[string]TraktorRecord, error)) {
		ops = append(ops, pendingOp{phase, put, apply})
	}
	for _, c := range p.HotCues {
		add(phaseRows, func(q *Pending) { q.HotCues = append(q.HotCues, c) }, func(ctx context.Context, tx *sql.Tx) (pendingOutcome, map[string]TraktorRecord, error) {
			// A library without PerformanceData keeps its cues in the sidecar file alone: a queued
			// edit for it has nothing to write here, and an error would hold back the whole queue.
			if !r.knowCueTable {
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='PerformanceData' COLLATE NOCASE)`).Scan(&r.hasCueTable); err != nil {
					return 0, nil, err
				}
				r.knowCueTable = true
			}
			if !r.hasCueTable {
				return pendingDropped, nil, nil
			}
			err := SetQuickCue(ctx, tx, c.TrackID, c.Index, c.Label, c.Color, c.PositionMS)
			var invalid invalidQuickCue
			var unreadable unreadableQuickCue
			if errors.Is(err, sql.ErrNoRows) || errors.As(err, &invalid) {
				return pendingDropped, nil, nil // missing track or unusable cue, not a failed database operation
			}
			if errors.As(err, &unreadable) {
				return pendingKept, nil, err // recover the row or retry when its packed data is readable
			}
			return pendingApplied, nil, err
		})
	}
	for _, m := range p.TrackMetadata {
		add(phaseRows, func(q *Pending) { q.TrackMetadata = append(q.TrackMetadata, m) }, func(ctx context.Context, tx *sql.Tx) (pendingOutcome, map[string]TraktorRecord, error) {
			res, err := SetTrackMetadata(ctx, tx, m.TrackID, m.Genre, m.Comment, m.Label)
			if err != nil {
				return 0, nil, err
			}
			if k, _ := res.RowsAffected(); k != 1 {
				return pendingKept, nil, nil
			}
			return pendingApplied, nil, nil
		})
	}
	for _, e := range p.Traktor {
		phase := phaseRows
		if e.DB == STMFile {
			phase = phaseStreams
		}
		add(phase, func(q *Pending) { q.Traktor = append(q.Traktor, e) }, func(ctx context.Context, tx *sql.Tx) (pendingOutcome, map[string]TraktorRecord, error) {
			k, done, err := applyPendingTraktor(ctx, tx, []PendingTraktor{e}, time.Now())
			if err != nil || k == 0 {
				return pendingDropped, done, err
			}
			return pendingApplied, done, nil
		})
	}
	for _, g := range p.BeatGrids {
		add(phaseGrids, func(q *Pending) { q.BeatGrids = append(q.BeatGrids, g) }, func(ctx context.Context, tx *sql.Tx) (pendingOutcome, map[string]TraktorRecord, error) {
			var current []byte
			if err := tx.QueryRowContext(ctx, `SELECT beatData FROM PerformanceData WHERE trackId=?`, g.TrackID).Scan(&current); err == nil && TraktorGridImported(r.root, g.TrackID, current) {
				return pendingDropped, nil, nil // a grid the Traktor import wrote is the DJ's, like a rekordbox one
			}
			// A stale, locked, edited or imported row drops its repair; only a database error aborts.
			_, err := repairBeatgridTx(ctx, tx, g.TrackID, func(b []byte) bool { return BeatDataSHA256(b) == g.AuditedSHA256 }, g.Anchors)
			switch {
			case errors.Is(err, sql.ErrNoRows), errors.Is(err, ErrGridLocked), errors.Is(err, ErrGridImported), errors.Is(err, ErrGridChanged),
				errors.Is(err, ErrGridEdited), errors.Is(err, ErrGridUnreadable), errors.Is(err, ErrGridAnchors):
				return pendingDropped, nil, nil
			}
			return pendingApplied, nil, err
		})
	}
	for _, m := range p.Relocate {
		add(phaseRelocate, func(q *Pending) { q.Relocate = append(q.Relocate, m) }, func(ctx context.Context, tx *sql.Tx) (pendingOutcome, map[string]TraktorRecord, error) {
			newPath := filepath.Join(r.root, "Engine Library", filepath.FromSlash(m.NewPath))
			st, err := statRelocate(newPath)
			if err != nil {
				if permanentStatError(err) {
					return pendingDropped, nil, nil
				}
				return pendingKept, nil, err
			}
			if !st.Mode().IsRegular() {
				return pendingDropped, nil, nil
			}
			if m.OldPath != "" {
				oldPath := filepath.Join(r.root, "Engine Library", filepath.FromSlash(m.OldPath))
				if oldSt, oldErr := statRelocate(oldPath); oldErr == nil {
					if !os.SameFile(st, oldSt) {
						return pendingDropped, nil, nil
					}
				} else if !permanentStatError(oldErr) {
					return pendingKept, nil, oldErr
				}
			}
			if m.Tier == TierExact {
				var fileBytes sql.NullInt64
				err := tx.QueryRowContext(ctx, `SELECT fileBytes FROM Track WHERE id=? AND path=?`, m.ID, m.OldPath).Scan(&fileBytes)
				if errors.Is(err, sql.ErrNoRows) {
					return pendingDropped, nil, nil
				}
				if err != nil {
					return 0, nil, err
				}
				if fileBytes.Valid && fileBytes.Int64 > 0 && st.Size() != fileBytes.Int64 {
					return pendingDropped, nil, nil
				}
			}
			// OR IGNORE: Engine may have added a row for the new path meanwhile (Track's path is
			// unique). That move is dropped; an error would hold back the whole queue for good.
			res, err := tx.ExecContext(ctx, `UPDATE OR IGNORE Track SET path=?, filename=? WHERE id=? AND path=?`, m.NewPath, filepath.Base(m.NewPath), m.ID, m.OldPath)
			if err != nil {
				return 0, nil, err
			}
			if k, _ := res.RowsAffected(); k != 1 {
				return pendingDropped, nil, nil
			}
			return pendingApplied, nil, nil
		})
	}
	// The streaming database last, whatever the queue's order: the phases must be in one piece.
	var rows, streams []pendingOp
	for _, o := range ops {
		if o.phase == phaseStreams {
			streams = append(streams, o)
		} else {
			rows = append(rows, o)
		}
	}
	return append(rows, streams...)
}

// queue is what is still to be applied.
func (r *pendingRun) queue() Pending {
	var q Pending
	for _, o := range r.kept {
		o.put(&q)
	}
	for _, o := range r.ops[r.at:] {
		o.put(&q)
	}
	return q
}

func (r *pendingRun) keep(why, detail string, ops []pendingOp) {
	r.kept = append(r.kept, ops...)
	if r.res.Why == "" {
		r.res.Why, r.res.Detail = why, detail
	}
}

func (r *pendingRun) removeQueue() error {
	if err := os.Remove(r.path); err != nil {
		return err
	}
	return syncPendingDir(r.path)
}

// room reports whether the deadline leaves room to gather one more edit and still commit. What a
// commit takes is measured; the first one gets a third of the time, two seconds at most.
func (r *pendingRun) room() bool {
	if r.ctx.Err() != nil {
		return false
	}
	dl, ok := r.ctx.Deadline()
	if !ok {
		return true
	}
	reserve := r.commit * 3 / 2
	if r.portions == 0 {
		reserve = min(r.total/3, 2*time.Second)
	}
	return time.Until(dl) > reserve
}

// outOfTime reports whether err is the end of the run's time and not a fault.
func (r *pendingRun) outOfTime(err error) bool { return err != nil && r.ctx.Err() != nil }

func (r *pendingRun) run() error {
	// EXTRA also syncs the directory after the journal's removal, which is what commits. Without it a
	// drive pulled out just then could roll the portion back and already have the shorter queue.
	// The library of a drive can be too large for a check inside an insertion: a page that is damaged is to end the write, not to spread.
	const pragmas = "_pragma=busy_timeout(5000)&_pragma=synchronous(EXTRA)&_pragma=cell_size_check(1)"
	db, err := OpenLibraryRW(r.ctx, r.root, pragmas)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for r.at < len(r.ops) {
		phase, end := r.ops[r.at].phase, r.at+1
		for end < len(r.ops) && r.ops[end].phase == phase {
			end++
		}
		target, why, detail := db, "", ""
		switch phase {
		case phaseGrids:
			if _, err := os.Lstat(r.dbPath + BeatgridRepairBackupSuffix); errors.Is(err, os.ErrNotExist) {
				why, detail = r.backup(false, func() error { _, err := beatgridBackup(r.ctx, db, r.dbPath); return err })
			}
		case phaseRelocate:
			why, detail = r.backup(true, func() error { _, err := relocateBackup(r.ctx, db, r.dbPath); return err })
		case phaseStreams:
			p := filepath.Join(filepath.Dir(r.dbPath), STMFile)
			if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
				r.at, r.changed = end, true // no streaming database: nothing these rows could reach
				if err := r.saved(); err != nil {
					return err
				}
				continue
			}
			if err := safeFile(p); err != nil {
				why, detail = PendingFailed, err.Error()
			} else if OpenElsewhere(p) != 0 {
				why = PendingInUse
			} else if target, err = openLibraryFileRW(r.ctx, r.root, STMFile, pragmas); err != nil {
				why, detail = PendingFailed, err.Error()
			} else {
				defer target.Close()
				target.SetMaxOpenConns(1)
			}
		}
		if why != "" {
			r.keep(why, detail, r.ops[r.at:end])
			r.at = end
			continue
		}
		for r.at < end {
			if !r.room() {
				r.res.Why, r.res.Detail = PendingTime, ""
				return nil
			}
			if err := r.portion(target, end); err != nil {
				if r.outOfTime(err) {
					r.res.Why, r.res.Detail = PendingTime, ""
					return nil
				}
				if phase == phaseStreams {
					// A file of its own: its fault does not stop what follows, and is not the library's.
					log.Printf("enginedb: Traktor import of streamed rows kept for a retry: %v", err)
					r.keep(PendingFailed, err.Error(), r.ops[r.at:end])
					r.at = end
					break
				}
				r.res.Why, r.res.Detail = PendingFailed, err.Error()
				return err
			}
		}
	}
	return nil
}

// backup makes the copy of the library a phase needs before its first edit. It writes the whole
// library, so inside a short window it is not begun.
func (r *pendingRun) backup(smallAnyway bool, make func() error) (why, detail string) {
	if dl, ok := r.ctx.Deadline(); ok && time.Until(dl) < 5*time.Second {
		st, err := os.Stat(r.dbPath)
		if !smallAnyway || err != nil || st.Size() > 2<<20 {
			return PendingTime, ""
		}
	}
	if err := make(); err != nil {
		if r.outOfTime(err) {
			return PendingBackup, "the copy of the library did not fit the insertion's time"
		}
		return PendingBackup, err.Error()
	}
	return "", ""
}

// portion applies edits up to end in one transaction and shortens the queue by them.
func (r *pendingRun) portion(db *sql.DB, end int) error {
	start := time.Now()
	tx, err := db.BeginTx(r.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	records := map[string]TraktorRecord{}
	var applied, kept []pendingOp
	var keptWhy, keptDetail string
	i := r.at
	for ; i < end; i++ {
		if i > r.at && (time.Since(start) > pendingPortion || !r.room()) {
			break
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		out, rec, err := r.ops[i].apply(r.ctx, tx)
		if out == pendingKept {
			kept = append(kept, r.ops[i])
			if err != nil && keptWhy == "" {
				keptWhy, keptDetail = PendingFailed, err.Error()
			}
			continue
		}
		if err != nil {
			return err
		}
		for k, v := range rec {
			records[k] = v
		}
		switch out {
		case pendingApplied:
			applied = append(applied, r.ops[i])
		case pendingKept:
			kept = append(kept, r.ops[i])
		}
	}
	commit := time.Now()
	if err := tx.Commit(); err != nil {
		return err
	}
	if pendingCommitted != nil {
		pendingCommitted()
	}
	r.changed = r.changed || i-r.at > len(kept)
	r.at = i
	r.res.Applied += len(applied)
	for _, o := range applied {
		o.put(&r.res.Done)
	}
	if len(kept) > 0 {
		why := PendingNoTrack
		if keptWhy != "" {
			why = keptWhy
		}
		r.keep(why, keptDetail, kept)
	}
	if err := updateTraktorRecord(r.root, records); err != nil {
		log.Printf("enginedb: Traktor import record: %v", err)
	}
	err = r.saved()
	r.portions++
	r.commit = max(r.commit, time.Since(commit))
	return err
}

// saved writes the queue as it is left. Between two portions it says "time": that is the reason a
// drive pulled out now, or an insertion that is stopped, leaves edits behind.
func (r *pendingRun) saved() error {
	if !r.changed {
		return nil
	}
	left := r.queue()
	if left.counts().Total() == 0 {
		return r.removeQueue()
	}
	r.note = newPendingNote(r.res.Applied, PendingTime, "")
	left.Last = r.note
	return writePending(r.path, left)
}

// SetTrackMetadata writes a deck's genre, comment and label. Sync Manager in Engine DJ Desktop
// skips a track whose flag is not set (#521). A library without that column takes the three
// fields alone: failing there refused the edit and held back every other queued one.
func SetTrackMetadata(ctx context.Context, q sqlExecQuerier, trackID int64, genre, comment, label string) (sql.Result, error) {
	var flagged bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('Track') WHERE name='isMetadataOfPackedTrackChanged' COLLATE NOCASE)`).Scan(&flagged); err != nil {
		return nil, err
	}
	set := `genre=?, comment=?, label=?`
	if flagged {
		set += `, isMetadataOfPackedTrackChanged=1`
	}
	return q.ExecContext(ctx, `UPDATE Track SET `+set+` WHERE id=?`, genre, comment, label, trackID)
}

type sqlExecQuerier interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// QuickCueRate is the track's sample rate from PerformanceData.trackData, so
// cue positions (in samples) convert to and from milliseconds correctly for 48,
// 88.2 and 96 kHz files too. 44100 when it is unknown.
func QuickCueRate(ctx context.Context, q sqlExecQuerier, trackID int64) float64 {
	var blob []byte
	if q.QueryRowContext(ctx, `SELECT trackData FROM PerformanceData WHERE trackId=?`, trackID).Scan(&blob) != nil {
		return 44100
	}
	return quickCueRateFromBlob(blob)
}

func quickCueRateFromBlob(blob []byte) float64 {
	if len(blob) == 0 {
		return 44100
	}
	raw, err := QUncompress(blob, 4096)
	if err != nil || len(raw) < 8 {
		return 44100
	}
	rate := math.Float64frombits(binary.BigEndian.Uint64(raw))
	if math.IsNaN(rate) || rate < 8000 || rate > 384000 {
		return 44100
	}
	return rate
}

// An invalid edit or a track without a usable cue layout can be skipped
// during replay. Keep it distinct from read, write and compression errors.
type invalidQuickCue string

func (e invalidQuickCue) Error() string { return string(e) }

// unreadableQuickCue means the row's packed PerformanceData needs recovery or a retry.
type unreadableQuickCue string

func (e unreadableQuickCue) Error() string { return string(e) }

func isEmptyQtBlob(b []byte) bool {
	return len(b) == 0 || (len(b) >= 4 && len(b) <= 8 && binary.BigEndian.Uint32(b) == 0)
}

func quickCueRateChecked(blob []byte) (float64, bool) {
	if isEmptyQtBlob(blob) {
		return 44100, true
	}
	raw, err := QUncompress(blob, 4096)
	if err != nil || len(raw) < 8 {
		return 0, false
	}
	rate := math.Float64frombits(binary.BigEndian.Uint64(raw))
	if math.IsNaN(rate) || rate < 8000 || rate > 384000 {
		return 0, false
	}
	return rate, true
}

// SetQuickCue sets one of the 8 Hot Cues of a track in PerformanceData.quickCues:
// label and colour (#RRGGBB), and the position when posMS is not nil.
func SetQuickCue(ctx context.Context, q sqlExecQuerier, trackID int64, index int, label, color string, posMS *float64) error {
	if index < 0 || index > 7 {
		return invalidQuickCue("hot cue index out of range")
	}
	if posMS != nil && (math.IsNaN(*posMS) || math.IsInf(*posMS, 0) || *posMS < 0) {
		return invalidQuickCue("hot cue position must be a finite, non-negative time")
	}
	var hasColor bool
	var rgb uint64
	var err error
	if color != "" {
		if len(color) != 7 || color[0] != '#' {
			return invalidQuickCue("invalid colour")
		}
		rgb, err = strconv.ParseUint(color[1:], 16, 32)
		if err != nil {
			return invalidQuickCue("invalid colour")
		}
		hasColor = true
	}
	var blob, trackData []byte
	if posMS == nil {
		err = q.QueryRowContext(ctx, `SELECT quickCues FROM PerformanceData WHERE trackId=?`, trackID).Scan(&blob)
	} else {
		// Read the rate with the cue so a failed SQL read cannot silently
		// substitute 44.1 kHz when positioning a cue on another sample rate.
		err = q.QueryRowContext(ctx, `SELECT quickCues, trackData FROM PerformanceData WHERE trackId=?`, trackID).Scan(&blob, &trackData)
	}
	if err != nil {
		return err
	}
	raw, err := QUncompress(blob, 64<<10)
	if err != nil {
		if !isEmptyQtBlob(blob) {
			return unreadableQuickCue("unreadable hot cue data")
		}
		return invalidQuickCue("no hot cue data")
	}
	if len(raw) < 8 || binary.BigEndian.Uint64(raw) != 8 {
		return invalidQuickCue("no hot cue data")
	}
	var rate float64
	if posMS != nil {
		var ok bool
		rate, ok = quickCueRateChecked(trackData)
		if !ok {
			return unreadableQuickCue("unreadable trackData")
		}
	}
	out := append([]byte(nil), raw[:8]...)
	off := 8
	for i := 0; i < 8; i++ {
		if off >= len(raw) || off+1+int(raw[off])+12 > len(raw) {
			return invalidQuickCue("truncated hot cue data")
		}
		end := off + 1 + int(raw[off]) + 12
		if i != index {
			out = append(out, raw[off:end]...)
			off = end
			continue
		}
		pos := raw[end-12 : end-4]
		lbl := cueLabelText(label)
		out = append(out, byte(len(lbl)))
		out = append(out, lbl...)
		if posMS != nil {
			var b [8]byte
			binary.BigEndian.PutUint64(b[:], math.Float64bits(*posMS*rate/1000))
			pos = b[:]
		}
		out = append(out, pos...)
		if hasColor {
			out = append(out, 255, byte(rgb>>16), byte(rgb>>8), byte(rgb))
		} else {
			out = append(out, raw[end-4:end]...)
		}
		off = end
	}
	out = append(out, raw[off:]...)
	enc, err := QCompress(out)
	if err != nil {
		return err
	}
	res, err := q.ExecContext(ctx, `UPDATE PerformanceData SET quickCues=? WHERE trackId=?`, enc, trackID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("hot cue update for track %d affected %d rows", trackID, n)
	}
	return nil
}
