package enginedb

// Traktor import (#505): the hot cues, saved loops, beat grid and key that Traktor embedded in an
// MP3's ID3 tag go into the drive's own Engine library rows. The audio files are only read.
//
// The Serato import (#591, serato_import.go) is the same job, report, merge and queue with another
// reader: TraktorOptions.Source says which program's tags are read, and each program has a record
// file of its own, so that one import never counts as "already imported" for the other.
//
// Rules, the same ones the rekordbox import and the Web Console's Hot Cue editor follow:
//   - Positions are encoded by EncodePerformanceOnDemand, the rekordbox import's encoder, with the
//     Traktor-to-Engine offset of pkg/offsetengine as the start offset.
//   - Nothing Engine already holds is replaced unless Overwrite is set: a pad or loop slot that is
//     set stays; the beat grid is replaced only when it is Engine's own automatic grid (default and
//     adjusted grids equal, as the beat grid repair rules it), never when it is locked; the key and
//     the main cue only when the row has none.
//   - A library rb-bridge built from a rekordbox export is left alone (its cues and grids belong
//     to the rekordbox import and its write-back).
//   - While Engine has the library open nothing is written to m.db: the import waits in the
//     drive's pending edits and engine-guardian applies it before Engine opens the library again.
//   - The record Database2/enginex-traktor.json makes the import idempotent: a track whose tag
//     did not change is not imported again, so a pad the DJ cleared afterwards stays clear.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"github.com/Cd1s/EngineX-OS/pkg/serato"
	"github.com/Cd1s/EngineX-OS/pkg/traktor"
)

// TraktorImportFile is the drive's record of Traktor imports (in Database2, beside m.db).
const TraktorImportFile = "enginex-traktor.json"

// SeratoImportFile is the record of Serato imports, beside it.
const SeratoImportFile = "enginex-serato.json"

// SourceSerato is TraktorOptions.Source for the tags Serato writes; "" is Traktor.
const SourceSerato = "serato"

// ErrRekordboxLibrary: the drive's library was built by rb-bridge from a rekordbox export.
var ErrRekordboxLibrary = errors.New("this drive's library comes from a rekordbox export; the tag import leaves it alone")

// Report results and reasons (stable keys for the Web Console).
const (
	TraktorImported    = "imported"
	TraktorQueued      = "queued"       // waits for the next time Engine opens the library
	TraktorWouldImport = "would-import" // preview
	TraktorSkipped     = "skipped"

	WhyAlreadyImported = "already-imported"
	WhyAlreadyQueued   = "already-queued"
	WhyNoTraktorData   = "no-traktor-data"
	WhyTagDamaged      = "tag-damaged"
	WhyTimingUnknown   = "timing-unknown"
	WhyNothingToImport = "nothing-to-import"
	WhyNothingNew      = "engine-has-all"          // every slot, the grid and the key were already set in Engine
	WhyGridWaits       = "grid-waits-for-analysis" // the cues are in; the grid follows once Engine analysed the track
	WhyFileUnreadable  = "file-unreadable"
	WhyOutsideDrive    = "outside-drive"
	WhyRowChanged      = "row-changed" // Engine changed the row while it was being imported: try again
	WhyNotMP3          = "not-mp3"     // Serato data in a container whose timing is not measured
)

// TraktorOptions control one import.
type TraktorOptions struct {
	// Source is whose tags are read: "" Traktor, SourceSerato. SlotMode is Traktor's alone.
	Source string
	// Folder limits the import to tracks under this absolute folder on the drive ("" = all).
	Folder    string
	Overwrite bool // replace Engine's pads, loops, edited (not locked) grid, key and main cue
	DryRun    bool // report only
	SlotMode  traktor.SlotMode
	// Budget bounds the run; the report says Interrupted when it ran out. Zero is no limit.
	Budget time.Duration
	// Pace is a pause after each file read, so a long import leaves the drive to a playing deck.
	Pace time.Duration
	// MaxListed caps Tracks in the report (counts are always complete). Zero means 500.
	MaxListed int
	Now       func() time.Time
}

// TraktorTrack is one track's line in the report.
type TraktorTrack struct {
	TrackID int64          `json:"trackId"`
	Path    string         `json:"path"`
	Result  string         `json:"result"`
	Why     string         `json:"why,omitempty"`
	Detail  string         `json:"detail,omitempty"` // what exactly could not be read, for a report
	Pads    []string       `json:"pads,omitempty"`   // "A 30.732 s" for each pad written
	Loops   []string       `json:"loops,omitempty"`  // "C 64.000 s +8.000 s"
	Kept    []string       `json:"kept,omitempty"`   // what Engine already had and keeps ("pad B", "grid: locked")
	Grid    string         `json:"grid,omitempty"`   // "0.011 s @ 125.000 BPM"
	Key     string         `json:"key,omitempty"`
	Main    string         `json:"main,omitempty"`
	Skipped []traktor.Skip `json:"skippedMarkers,omitempty"`
	Offset  string         `json:"offset,omitempty"` // "-25.057 ms (inferred, mp3:Info:LAME)"
}

// TraktorReport is the result of ImportTraktor.
type TraktorReport struct {
	Checked     int  `json:"checked"`  // MP3 rows looked at
	WithTag     int  `json:"withTag"`  // rows whose file has Traktor data
	Imported    int  `json:"imported"` // written now
	Queued      int  `json:"queued"`   // written when Engine next opens the library
	Preview     int  `json:"preview"`  // would be written (DryRun)
	Skipped     int  `json:"skipped"`  // with Traktor data but nothing written
	Interrupted bool `json:"interrupted,omitempty"`
	// NotInEngine counts NAS tracks Engine has no row for yet (never played): play once, import again.
	NotInEngine int            `json:"notInEngine,omitempty"`
	Tracks      []TraktorTrack `json:"tracks"`
	More        int            `json:"more,omitempty"` // lines left out of Tracks
	// Left are the skipped tracks once more, with a limit of their own: in Tracks one song of 600 is
	// hard to find, and beyond its limit it is not there at all (#505).
	Left    []TraktorTrack `json:"left,omitempty"`
	Reasons map[string]int `json:"reasons,omitempty"` // how many tracks were left out for each reason
}

func (r *TraktorReport) add(t TraktorTrack, listed int) {
	if t.Why != "" {
		if r.Reasons == nil {
			r.Reasons = map[string]int{}
		}
		r.Reasons[t.Why]++
	}
	if t.Result == TraktorSkipped && len(r.Left) < listed {
		r.Left = append(r.Left, t)
	}
	if len(r.Tracks) < listed {
		r.Tracks = append(r.Tracks, t)
	} else {
		r.More++
	}
}

// TraktorRecord is one imported track in the record file.
type TraktorRecord struct {
	Path  string `json:"path"`
	Tag   string `json:"tag"`            // SHA-256 of the TRAKTOR4 frame content
	Model int    `json:"model"`          // offsetengine.ModelVersion of the offset used
	Delta int    `json:"delta"`          // samples taken off Traktor's positions
	Grid  string `json:"grid,omitempty"` // SHA-256 of the beatData the import wrote
	// GridPending: the tag has a grid that waited because Engine had not analysed the row yet. A
	// later run imports that grid alone once the row is analysed (never the cues again).
	GridPending bool   `json:"gridPending,omitempty"`
	At          string `json:"at"`
	Queued      bool   `json:"queued,omitempty"`
}

type traktorRecordFile struct {
	Version int                      `json:"version"`
	Tracks  map[string]TraktorRecord `json:"tracks"`
}

// PendingTraktor is a Traktor import queued while Engine had the library open. The blobs are
// what the tag encodes on its own; applying merges them with the row as it is then.
type PendingTraktor struct {
	TrackID   int64    `json:"trackId"`
	Path      string   `json:"path"`
	Tag       string   `json:"tag"`
	Delta     int      `json:"delta"`
	Rate      int      `json:"rate"` // the file's sample rate, which the blobs and positions use
	QuickCues []byte   `json:"quickCues,omitempty"`
	Loops     []byte   `json:"loops,omitempty"`
	GridMS    *float64 `json:"gridMs,omitempty"` // the grid anchor (a downbeat) on Traktor's timeline
	BPM       float64  `json:"bpm,omitempty"`
	Main      *float64 `json:"main,omitempty"` // samples on Engine's timeline
	Key       *int     `json:"key,omitempty"`
	Overwrite bool     `json:"overwrite,omitempty"`
	GridOnly  bool     `json:"gridOnly,omitempty"` // the cues were imported before; only the grid is left
	// Source is whose tags these are: "" Traktor, SourceSerato.
	Source string `json:"source,omitempty"`
	// DB is the database file of the row: "" for the library's m.db, STMFile for Engine's streaming
	// database (a streamed track's row, traktor_streamed.go). URI, when set, names the row instead
	// of Path: the row is used only while its uri is still this one.
	DB  string `json:"db,omitempty"`
	URI string `json:"uri,omitempty"`
}

var traktorRecordMu sync.Mutex

func importRecordPath(root, source string) string {
	name := TraktorImportFile
	if source == SourceSerato {
		name = SeratoImportFile
	}
	return filepath.Join(root, "Engine Library", "Database2", name)
}

func traktorRecordPath(root string) string { return importRecordPath(root, "") }

func readTraktorRecord(root string) (traktorRecordFile, error) { return readImportRecord(root, "") }

func readImportRecord(root, source string) (traktorRecordFile, error) {
	rec := traktorRecordFile{Version: 1, Tracks: map[string]TraktorRecord{}}
	p := importRecordPath(root, source)
	if err := safeFile(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return rec, nil
		}
		return rec, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return rec, nil
	}
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, fmt.Errorf("tag import record unreadable: %w", err)
	}
	if rec.Tracks == nil {
		rec.Tracks = map[string]TraktorRecord{}
	}
	return rec, nil
}

// recordKey names a row in the record: its id for the library's m.db, "stm:<id>" for Engine's
// streaming database (both live in the same Database2).
func recordKey(db string, id int64) string {
	if db == STMFile {
		return "stm:" + fmt.Sprint(id)
	}
	return fmt.Sprint(id)
}

// sourceKey marks a record line with its program, for a map that holds lines of both.
func sourceKey(source, key string) string {
	if source == SourceSerato {
		return SourceSerato + "/" + key
	}
	return key
}

// updateTraktorRecord writes record lines, each into the file of its program (sourceKey).
func updateTraktorRecord(root string, add map[string]TraktorRecord) error {
	traktor, serato := map[string]TraktorRecord{}, map[string]TraktorRecord{}
	for k, r := range add {
		if key, ok := strings.CutPrefix(k, SourceSerato+"/"); ok {
			serato[key] = r
		} else {
			traktor[k] = r
		}
	}
	return errors.Join(writeImportRecord(root, "", traktor), writeImportRecord(root, SourceSerato, serato))
}

func writeImportRecord(root, source string, add map[string]TraktorRecord) error {
	if len(add) == 0 {
		return nil
	}
	traktorRecordMu.Lock()
	defer traktorRecordMu.Unlock()
	rec, err := readImportRecord(root, source)
	if err != nil {
		return err
	}
	for k, r := range add {
		rec.Tracks[k] = r
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	p := importRecordPath(root, source)
	tmp, err := os.CreateTemp(filepath.Dir(p), ".enginex-traktor-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp.Name(), 0o644)
	return os.Rename(tmp.Name(), p)
}

// TraktorGridImported reports whether the row's beatData is the grid a Traktor import wrote. The
// beat grid repair leaves such a grid alone, like a rekordbox one.
func TraktorGridImported(root string, trackID int64, beatData []byte) bool {
	if len(beatData) == 0 {
		return false
	}
	rec, err := readTraktorRecord(root)
	if err != nil {
		return false
	}
	r, ok := rec.Tracks[fmt.Sprint(trackID)]
	return ok && r.Grid != "" && r.Grid == BeatDataSHA256(beatData)
}

// folderFilter says whether a track file lies in the chosen folder, as the drive's file system
// sees it. The row's spelling may differ from the listed one: HFS+ stores an umlaut in two parts
// and lists it as one, and HFS+, exFAT and FAT take "Music" and "music" for the same folder.
type folderFilter struct {
	root, folder string
	dir          *os.File // held open so that the folder keeps its identity during the import
	info         os.FileInfo
	seen         map[string]bool
}

func newFolderFilter(root, folder string) *folderFilter {
	f := &folderFilter{root: filepath.Clean(root), seen: map[string]bool{}}
	if folder == "" {
		return f
	}
	f.folder = filepath.Clean(folder)
	// O_NONBLOCK: a FIFO of that name must not block.
	if d, err := os.OpenFile(f.folder, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
		if st, err := d.Stat(); err == nil && st.IsDir() {
			f.dir, f.info = d, st
		} else {
			d.Close()
		}
	}
	return f
}

func (f *folderFilter) close() {
	if f.dir != nil {
		f.dir.Close()
	}
}

func (f *folderFilter) has(full string) bool {
	return f.folder == "" || within(f.folder, full) || f.info != nil && f.under(filepath.Dir(full))
}

// under reports whether dir, or one above it on this drive, is the chosen folder.
func (f *folderFilter) under(dir string) bool {
	if dir == f.root || !within(f.root, dir) {
		return false
	}
	is, ok := f.seen[dir]
	if !ok {
		st, err := os.Stat(dir)
		is = err == nil && os.SameFile(st, f.info) || f.under(filepath.Dir(dir))
		f.seen[dir] = is
	}
	return is
}

type traktorCandidate struct {
	id   int64
	path string
}

// rekordboxLibrary reports whether rb-bridge built the drive's library.
func rekordboxLibrary(root string) bool {
	_, err := os.Lstat(filepath.Join(root, "Engine Library", "Database2", ".rb-bridge-state.db"))
	return err == nil
}

// ImportTraktor imports the Traktor data of the MP3 rows of the library on the drive at root (the
// folder that holds "Engine Library").
func ImportTraktor(ctx context.Context, root string, opts TraktorOptions) (TraktorReport, error) {
	rep := TraktorReport{Tracks: []TraktorTrack{}}
	if opts.MaxListed <= 0 {
		opts.MaxListed = 500
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	if opts.Budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Budget)
		defer cancel()
	}
	dbPath := filepath.Join(root, "Engine Library", "Database2", "m.db")
	if err := safeFile(dbPath); err != nil {
		return rep, fmt.Errorf("no Engine library on this drive: %w", err)
	}
	if st, err := os.Stat(dbPath); err != nil || st.Size() == 0 {
		return rep, errors.New("no Engine library on this drive")
	}
	if rekordboxLibrary(root) {
		return rep, ErrRekordboxLibrary
	}
	cands, err := traktorCandidates(ctx, dbPath, opts.Source)
	if err != nil {
		return rep, err
	}
	folder := newFolderFilter(root, opts.Folder)
	defer folder.close()
	rec, err := readImportRecord(root, opts.Source)
	if err != nil {
		return rep, err
	}
	pend, err := readPending(pendingPath(root))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return rep, fmt.Errorf("pending edits unreadable: %w", err)
	}
	queuedTag := map[int64]string{}
	for _, q := range pend.Traktor {
		if q.DB == "" && q.Source == opts.Source {
			queuedTag[q.TrackID] = q.Tag
		}
	}
	add := func(t TraktorTrack) { rep.add(t, opts.MaxListed) }
	libDir := filepath.Join(root, "Engine Library")
	done := map[string]TraktorRecord{}
	for _, c := range cands {
		if ctx.Err() != nil {
			rep.Interrupted = true
			break
		}
		full := filepath.Clean(filepath.Join(libDir, filepath.FromSlash(c.path)))
		if !within(root, full) {
			continue // a row of another drive's file: not this drive's to import
		}
		if !folder.has(full) {
			continue
		}
		rep.Checked++
		line := TraktorTrack{TrackID: c.id, Path: c.path}
		job, why := readTraktorJob(full, c, opts)
		if opts.Pace > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(opts.Pace):
			}
		}
		if why == WhyNoTraktorData || why == WhyFileUnreadable && job == nil {
			continue // most files of a drive have no Traktor data: counted, not listed
		}
		if why != WhyFileUnreadable {
			rep.WithTag++
		}
		if why != "" {
			line.Result, line.Why = TraktorSkipped, why
			if job != nil {
				line.Skipped, line.Offset, line.Detail = job.plan.Skipped, job.offsetText(), job.detail
			}
			rep.Skipped++
			add(line)
			continue
		}
		line.Skipped, line.Offset = job.plan.Skipped, job.offsetText()
		gridOnly := false
		if r, ok := rec.Tracks[fmt.Sprint(c.id)]; ok && r.Path == c.path && r.Tag == job.tag && !opts.Overwrite {
			if !r.GridPending || job.plan.Grid == nil {
				line.Result, line.Why = TraktorSkipped, WhyAlreadyImported
				rep.Skipped++
				add(line)
				continue
			}
			gridOnly = true // the grid waited for Engine's analysis; the cues stay as the DJ left them
		}
		if tag, ok := queuedTag[c.id]; ok && tag == job.tag && !opts.Overwrite {
			line.Result, line.Why = TraktorSkipped, WhyAlreadyQueued
			rep.Skipped++
			add(line)
			continue
		}
		job.gridOnly = gridOnly
		res, err := applyTraktorJob(ctx, root, job, pend.Traktor, opts, now)
		if err != nil {
			return rep, err
		}
		if res.why == WhyNothingNew && res.gridWaiting {
			res.why = WhyGridWaits
		}
		res.fill(&line, job)
		switch {
		case res.result == TraktorImported:
			rep.Imported++
			done[sourceKey(opts.Source, recordKey("", c.id))] = TraktorRecord{Path: c.path, Tag: job.tag, Model: offsetengine.ModelVersion, Delta: job.delta, Grid: res.gridSHA, GridPending: res.gridWaiting, At: now().UTC().Format(time.RFC3339)}
		case res.result == TraktorQueued:
			rep.Queued++
		case res.result == TraktorWouldImport:
			rep.Preview++
		default:
			rep.Skipped++
			if (res.why == WhyNothingNew || res.why == WhyGridWaits) && !res.forecastChanged && !opts.DryRun {
				// Nothing to add now; recorded so a pad the DJ clears later is not filled again.
				done[sourceKey(opts.Source, recordKey("", c.id))] = TraktorRecord{Path: c.path, Tag: job.tag, Model: offsetengine.ModelVersion, Delta: job.delta, Grid: res.gridSHA, GridPending: res.gridWaiting, At: now().UTC().Format(time.RFC3339)}
			}
		}
		add(line)
	}
	if !opts.DryRun {
		// The per-song locks have been released. The record also belongs
		// only to the insertion that was scanned.
		if err := rbstate.CheckMount(ctx); err != nil {
			return rep, err
		}
		if err := updateTraktorRecord(root, done); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func traktorCandidates(ctx context.Context, dbPath, source string) ([]traktorCandidate, error) {
	u := url.URL{Scheme: "file", Path: dbPath}
	db, err := sql.Open("sqlite", u.String()+"?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	where := []string{`lower(path) LIKE '%.mp3'`}
	if source == SourceSerato { // the other containers Serato writes into are named in the report
		for _, ext := range serato.OtherExtensions {
			where = append(where, `lower(path) LIKE '%`+ext+`'`)
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT id, path FROM Track WHERE path IS NOT NULL AND (`+strings.Join(where, " OR ")+`) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []traktorCandidate
	for rows.Next() {
		var c traktorCandidate
		if err := rows.Scan(&c.id, &c.path); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// traktorJob is one track's tag, read and encoded, before it meets the library row.
type traktorJob struct {
	cand   traktorCandidate
	source string
	plan   traktor.Plan
	tag    string
	delta  int
	rate   int
	res    offsetengine.Result
	perf   Performance // the tag's own pads and loops on Engine's timeline (QuickCues, Loops)
	main   *float64    // samples
	key    *int
	// detail says what could not be read, when something could not.
	detail string
	// gridOnly: an earlier import wrote the cues and left the grid for Engine's analysis.
	gridOnly bool
}

func (j *traktorJob) offsetText() string {
	if j.rate <= 0 {
		return ""
	}
	return fmt.Sprintf("%.3f ms (%s, %s)", -float64(j.delta)*1000/float64(j.rate), j.res.Status, j.res.Class)
}

func splitMS(ms float64) (uint32, uint16) {
	whole := math.Floor(ms)
	us := math.Round((ms - whole) * 1000)
	if us >= 1000 {
		whole++
		us = 0
	}
	return uint32(whole), uint16(us)
}

// readTraktorJob reads the file at full (read-only) and encodes what its Traktor data asks for.
func readTraktorJob(full string, c traktorCandidate, opts TraktorOptions) (*traktorJob, string) {
	f, err := os.Open(full)
	if err != nil {
		return nil, WhyFileUnreadable
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, WhyFileUnreadable
	}
	return readTraktorJobFrom(f, st.Size(), full, c, opts)
}

// failReader remembers the first read its file refused.
type failReader struct {
	io.ReaderAt
	err error
}

func (r *failReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	if err != nil && r.err == nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

// readTraktorJobFrom is readTraktorJob on any reader: a local file, or the start of a NAS file
// (a bounded providers.HeadReader). name only gives the format hint.
func readTraktorJobFrom(f io.ReaderAt, size int64, name string, c traktorCandidate, opts TraktorOptions) (*traktorJob, string) {
	r := &failReader{ReaderAt: f}
	parse := parseTraktorJob
	if opts.Source == SourceSerato {
		parse = parseSeratoJob
	}
	j, why := parse(r, size, name, c, opts)
	if r.err == nil || why != WhyTagDamaged && why != WhyTimingUnknown {
		return j, why
	}
	// The drive or the server gave no data, which says nothing about the tag. The detail goes into the log: no file name.
	detail, pe := r.err.Error(), (*fs.PathError)(nil)
	if errors.As(r.err, &pe) {
		detail = pe.Err.Error()
	}
	return &traktorJob{cand: c, detail: detail}, WhyFileUnreadable
}

func parseTraktorJob(f io.ReaderAt, size int64, name string, c traktorCandidate, opts TraktorOptions) (*traktorJob, string) {
	meta, payload, err := traktor.ReadMP3(f, size)
	switch {
	case errors.Is(err, traktor.ErrNoTag):
		return nil, WhyNoTraktorData
	case err != nil:
		return &traktorJob{cand: c, detail: strings.TrimPrefix(err.Error(), "traktor: ")}, WhyTagDamaged
	}
	sum := sha256.Sum256(payload)
	j := &traktorJob{cand: c, tag: hex.EncodeToString(sum[:]), plan: traktor.MakePlan(meta, opts.SlotMode)}
	facts, err := offsetengine.ProbeReader(f, size, name)
	if err != nil {
		j.detail = err.Error()
		return j, WhyTimingUnknown
	}
	j.res = offsetengine.TraktorToEngine(facts)
	j.rate = facts.SampleRate
	if !j.res.OK || j.res.Delta < 0 || j.rate < 8000 || j.rate > 384000 {
		j.detail = j.res.Why
		return j, WhyTimingUnknown
	}
	j.delta = j.res.Delta
	if j.plan.Key != "" {
		if k, ok := EngineKey(j.plan.Key).(int); ok {
			j.key = &k
		}
	}
	var a rekordbox.Analysis
	for _, pc := range j.plan.Pads {
		if pc == nil {
			continue
		}
		a.Cues = append(a.Cues, traktorCue(*pc, uint32(pc.Pad+1)))
	}
	for _, pc := range j.plan.MemoryLoops {
		a.Cues = append(a.Cues, traktorCue(pc, 0))
	}
	t := rekordbox.Track{ID: uint32(c.id), Path: c.path, SampleRate: j.rate, StartOffsetSamples: j.delta}
	if j.plan.MainMS != nil {
		v := max(0, *j.plan.MainMS*float64(j.rate)/1000-float64(j.delta))
		j.main = &v
	}
	if len(a.Cues) == 0 && j.plan.Grid == nil && j.main == nil && j.key == nil {
		return j, WhyNothingToImport
	}
	if len(a.Cues) > 0 {
		// The sample count only bounds a loop end that falls inside the encoder delay.
		t.SampleCount = uint64(j.rate) * 3600
		perf, err := EncodePerformanceOnDemand(t, &a)
		if err == nil {
			err = exactTraktorPositions(&perf, j.plan, j.rate, j.delta)
		}
		if err != nil {
			j.detail = err.Error()
			return j, WhyTagDamaged
		}
		j.perf = perf
	}
	return j, ""
}

// traktorCue is a pad or loop as the rekordbox encoder takes it (whole milliseconds);
// exactTraktorPositions then puts back Traktor's sub-millisecond times.
func traktorCue(pc traktor.PadCue, hot uint32) rekordbox.Cue {
	c := rekordbox.Cue{HotCue: hot, TimeMS: uint32(math.Round(pc.StartMS)), Name: pc.Name, Loop: pc.Loop}
	if pc.Loop {
		c.EndMS = uint32(math.Round(pc.StartMS + pc.LengthMS))
	}
	return c
}

// exactTraktorPositions writes Traktor's exact times into the slots the rekordbox encoder laid out
// from whole milliseconds (the encoder and rekordbox.Cue stay as the rekordbox import has them).
// A hot cue or hot loop sits in its pad's slot; a loop without a button in the free loop slot the
// encoder gave it, found by its rounded start.
func exactTraktorPositions(perf *Performance, plan traktor.Plan, rate, delta int) error {
	at := func(ms float64) float64 { return max(0, ms*float64(rate)/1000-float64(delta)) }
	if perf.QuickCues != nil {
		raw, err := QUncompress(perf.QuickCues, 64<<10)
		if err != nil {
			return err
		}
		slots, _, ok := traktorQuickSlots(raw)
		if !ok {
			return errors.New("traktor import: encoded hot cues do not parse")
		}
		for i, pc := range plan.Pads {
			if pc == nil {
				continue
			}
			if _, set := quickCueSet(slots[i]); !set {
				return errors.New("traktor import: a pad the encoder left empty")
			}
			big.PutUint64(slots[i][len(slots[i])-12:], math.Float64bits(at(pc.StartMS)))
		}
		if perf.QuickCues, err = QCompress(raw); err != nil {
			return err
		}
	}
	if perf.Loops != nil {
		_, slots, ok := traktorLoopSlots(perf.Loops)
		if !ok {
			return errors.New("traktor import: encoded loops do not parse")
		}
		var free []traktor.PadCue
		free = append(free, plan.MemoryLoops...)
		for i := range slots {
			s, _, set := loopSet(slots[i])
			if !set {
				continue
			}
			var pc *traktor.PadCue
			if p := plan.Pads[i]; p != nil && p.Loop {
				pc = p
			} else {
				for k := range free {
					if math.Abs(at(math.Round(free[k].StartMS))-s) < 1 {
						pc = &free[k]
						free = append(free[:k:k], free[k+1:]...)
						break
					}
				}
			}
			if pc == nil {
				return errors.New("traktor import: an encoded loop matches no Traktor loop")
			}
			n := len(slots[i])
			little.PutUint64(slots[i][n-22:], math.Float64bits(at(pc.StartMS)))
			little.PutUint64(slots[i][n-14:], math.Float64bits(at(pc.StartMS+pc.LengthMS)))
		}
	}
	return nil
}

type traktorApplied struct {
	result, why     string
	pads, loops     []string
	kept            []string
	grid, key       string
	main            string
	gridSHA         string
	gridWaiting     bool // the tag's grid waits for Engine's first analysis of the row
	forecastChanged bool // an unapplied other-source edit makes this no-op temporary
	rate            float64
}

func (r traktorApplied) fill(line *TraktorTrack, j *traktorJob) {
	line.Result, line.Why = r.result, r.why
	line.Pads, line.Loops, line.Kept, line.Grid, line.Key, line.Main = r.pads, r.loops, r.kept, r.grid, r.key, r.main
}

// applyTraktorJob writes the job into the row, or queues it, or (DryRun) only reports it. queued is
// what waits already: an import of the other program is applied before this one, so it is counted.
func applyTraktorJob(ctx context.Context, root string, j *traktorJob, queued []PendingTraktor, opts TraktorOptions, now func() time.Time) (traktorApplied, error) {
	if !opts.DryRun && !LibraryInUse(root) {
		res, err := writeTraktorJob(ctx, root, j, opts)
		if !errors.Is(err, ErrLibraryInUse) {
			return res, err
		}
		// Engine opened the library meanwhile: queue it like any other edit.
	}
	{
		// Report against the row as it is now, read-only.
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(root, "Engine Library", "Database2", "m.db")}).String()+"?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)")
		if err != nil {
			return traktorApplied{}, err
		}
		defer db.Close()
		row, err := readTraktorRow(ctx, db, j.cand.id)
		if err != nil {
			return traktorApplied{}, err
		}
		forecast := rowAfterQueued(row, queued, j.pendingForm(opts.Overwrite))
		m := mergeTraktor(forecast, j.pendingForm(opts.Overwrite))
		if m.err != nil {
			return traktorApplied{}, m.err
		}
		res := m.applied
		res.forecastChanged = !bytes.Equal(row.quickCues, forecast.quickCues) || !bytes.Equal(row.loops, forecast.loops) || !bytes.Equal(row.beats, forecast.beats) || row.key != forecast.key
		if res.result != "" { // the row is not this file's any more: another reason than "nothing new", which would be noted as done
			return res, nil
		}
		if !m.changed() {
			res.result, res.why = TraktorSkipped, WhyNothingNew
			return res, nil
		}
		if opts.DryRun {
			res.result = TraktorWouldImport
			return res, nil
		}
		p := j.pendingForm(opts.Overwrite)
		err = QueuePending(ctx, root, func(q *Pending) {
			out := q.Traktor[:0]
			for _, e := range q.Traktor {
				if e.TrackID != p.TrackID || e.DB != p.DB || e.Source != p.Source {
					out = append(out, e)
				}
			}
			q.Traktor = append(out, p)
		})
		if err != nil {
			return traktorApplied{}, err
		}
		res.result = TraktorQueued
		return res, nil
	}
}

// writeTraktorJob writes the job into m.db under the volume's lock (Engine does not have it open).
func writeTraktorJob(ctx context.Context, root string, j *traktorJob, opts TraktorOptions) (traktorApplied, error) {
	held, release, err := HoldForEdit(ctx, root)
	if err != nil {
		return traktorApplied{}, err
	}
	defer release()
	if LibraryInUse(root) {
		return traktorApplied{}, ErrLibraryInUse
	}
	db, err := OpenLibraryRW(held, root, "_pragma=busy_timeout(5000)")
	if err != nil {
		return traktorApplied{}, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(held, nil)
	if err != nil {
		return traktorApplied{}, err
	}
	defer tx.Rollback()
	res, err := applyPendingTraktorTx(held, tx, j.pendingForm(opts.Overwrite))
	if err != nil {
		return res, err
	}
	if res.result == TraktorImported {
		if err := tx.Commit(); err != nil {
			return res, err
		}
	}
	return res, nil
}

func (j *traktorJob) pendingForm(overwrite bool) PendingTraktor {
	p := PendingTraktor{TrackID: j.cand.id, Path: j.cand.path, Tag: j.tag, Delta: j.delta, Rate: j.rate, Source: j.source,
		QuickCues: j.perf.QuickCues, Loops: j.perf.Loops, Main: j.main, Key: j.key, Overwrite: overwrite}
	if g := j.plan.Grid; g != nil {
		v := g.AnchorMS
		p.GridMS, p.BPM = &v, g.BPM
	}
	if j.gridOnly {
		p.QuickCues, p.Loops, p.Main, p.Key, p.GridOnly = nil, nil, nil, nil, true
	}
	return p
}

// traktorRow is the library row as the merge sees it.
type traktorRow struct {
	exists                        bool
	path, uri                     string
	quickCues, loops, beats, data []byte
	locked, analyzed              bool
	pdbKey, thirdParty            int64
	key                           sql.NullInt64
}

type traktorQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readTraktorRow(ctx context.Context, q traktorQuerier, id int64) (traktorRow, error) {
	var r traktorRow
	var hasPerf int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(t.path,''), COALESCE(t.uri,''), COALESCE(t.isBeatGridLocked,0), COALESCE(t.isAnalyzed,0), COALESCE(t.pdbImportKey,0), t.key,
		p.trackId IS NOT NULL, p.quickCues, p.loops, p.beatData, p.trackData, COALESCE(p.thirdPartySourceId,0)
		FROM Track t LEFT JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, id).
		Scan(&r.path, &r.uri, &r.locked, &r.analyzed, &r.pdbKey, &r.key, &hasPerf, &r.quickCues, &r.loops, &r.beats, &r.data, &r.thirdParty)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	r.exists = hasPerf != 0
	return r, nil
}

type traktorMerge struct {
	quickCues, loops, beats []byte // nil: unchanged
	key                     *int
	bpm                     float64
	applied                 traktorApplied
	err                     error
}

func (m traktorMerge) changed() bool {
	return m.quickCues != nil || m.loops != nil || m.beats != nil || m.key != nil
}

const padLetters = "ABCDEFGH"

// traktorQuickSlots splits uncompressed quickCues into its eight slots and the main cue tail.
func traktorQuickSlots(raw []byte) (slots [8][]byte, tail []byte, ok bool) {
	if len(raw) < 8 || big.Uint64(raw) != 8 {
		return slots, nil, false
	}
	off := 8
	for i := 0; i < 8; i++ {
		if off >= len(raw) || len(raw)-off-1 < int(raw[off])+12 {
			return slots, nil, false
		}
		end := off + 1 + int(raw[off]) + 12
		slots[i] = raw[off:end]
		off = end
	}
	return slots, raw[off:], len(raw)-off == 17
}

func quickCueSet(slot []byte) (float64, bool) {
	pos := math.Float64frombits(big.Uint64(slot[len(slot)-12:]))
	return pos, pos >= 0 && !math.IsNaN(pos)
}

// traktorLoopSlots splits a loops blob (stored uncompressed) into its header and eight slots.
func traktorLoopSlots(raw []byte) (head []byte, slots [8][]byte, ok bool) {
	if len(raw) < 8 || raw[0] != 8 {
		return nil, slots, false
	}
	off := 8
	for i := 0; i < 8; i++ {
		if off >= len(raw) || len(raw)-off-1 < int(raw[off])+22 {
			return nil, slots, false
		}
		end := off + 1 + int(raw[off]) + 22
		slots[i] = raw[off:end]
		off = end
	}
	return raw[:8], slots, off == len(raw)
}

func loopSet(slot []byte) (float64, float64, bool) {
	n := len(slot)
	start := math.Float64frombits(little.Uint64(slot[n-22:]))
	end := math.Float64frombits(little.Uint64(slot[n-14:]))
	return start, end, start >= 0 && end > start && slot[n-6] != 0 && slot[n-5] != 0
}

// mergeTraktor combines the tag's blobs with the row under the rules at the top of this file.
func mergeTraktor(row traktorRow, p PendingTraktor) traktorMerge {
	var m traktorMerge
	if p.URI != "" {
		// A streamed row: Engine may move its download, so the uri names it.
		if row.uri != p.URI {
			m.applied.result, m.applied.why = TraktorSkipped, WhyRowChanged
			return m
		}
	} else if row.path == "" || row.path != p.Path {
		m.applied.result, m.applied.why = TraktorSkipped, WhyRowChanged
		return m
	}
	rate := float64(p.Rate)
	if rate < 8000 || rate > 384000 {
		m.err = invalidQuickCue("traktor import: no sample rate")
		return m
	}
	if len(row.data) > 0 && quickCueRateFromBlob(row.data) != rate {
		// Engine decoded the file at another rate than its header says: positions would not match.
		m.applied.result, m.applied.why = TraktorSkipped, WhyRowChanged
		return m
	}
	m.applied.rate = rate
	// Hot cues and the main cue.
	if p.QuickCues != nil || p.Main != nil {
		var mine [8][]byte
		if p.QuickCues != nil {
			raw, err := QUncompress(p.QuickCues, 64<<10)
			if err != nil {
				m.err = err
				return m
			}
			var ok bool
			if mine, _, ok = traktorQuickSlots(raw); !ok {
				m.err = errors.New("traktor import: encoded hot cues do not parse")
				return m
			}
		}
		var cur [8][]byte
		var curTail []byte
		curOK := false
		if len(row.quickCues) > 0 {
			if raw, err := QUncompress(row.quickCues, 64<<10); err == nil {
				cur, curTail, curOK = traktorQuickSlots(raw)
			}
			if !curOK {
				m.applied.kept = append(m.applied.kept, "hot cues: unreadable in Engine, left alone")
			}
		}
		if len(row.quickCues) == 0 || curOK {
			if !curOK {
				for i := range cur {
					cur[i] = emptyQuickCueSlot()
				}
				curTail = emptyMainTail()
			}
			out := append([]byte(nil), make([]byte, 8)...)
			big.PutUint64(out, 8)
			changed := false
			for i := 0; i < 8; i++ {
				slot := cur[i]
				if mine[i] != nil {
					if pos, set := quickCueSet(mine[i]); set {
						if _, had := quickCueSet(cur[i]); had && bytes.Equal(cur[i], mine[i]) {
							// this very cue is there already
						} else if had && !p.Overwrite {
							m.applied.kept = append(m.applied.kept, "pad "+padLetters[i:i+1])
						} else {
							slot, changed = mine[i], true
							m.applied.pads = append(m.applied.pads, fmt.Sprintf("%c %.3f s", padLetters[i], pos/rate))
						}
					}
				}
				out = append(out, slot...)
			}
			tail := curTail
			if p.Main != nil {
				curMain := math.Float64frombits(big.Uint64(curTail))
				mineTail := make([]byte, 17)
				big.PutUint64(mineTail, math.Float64bits(*p.Main))
				mineTail[8] = 1
				big.PutUint64(mineTail[9:], math.Float64bits(*p.Main))
				if bytes.Equal(curTail, mineTail) {
					// there already
				} else if curMain >= 0 && !p.Overwrite {
					m.applied.kept = append(m.applied.kept, "main cue")
				} else {
					tail, changed = mineTail, true
					m.applied.main = fmt.Sprintf("%.3f s", *p.Main/rate)
				}
			}
			out = append(out, tail...)
			if changed {
				enc, err := QCompress(out)
				if err != nil {
					m.err = err
					return m
				}
				m.quickCues = enc
			}
		}
	}
	// Saved loops.
	if p.Loops != nil {
		_, mine, ok := traktorLoopSlots(p.Loops)
		if !ok {
			m.err = errors.New("traktor import: encoded loops do not parse")
			return m
		}
		head, cur, curOK := traktorLoopSlots(row.loops)
		if len(row.loops) > 0 && !curOK {
			m.applied.kept = append(m.applied.kept, "loops: unreadable in Engine, left alone")
		} else {
			if !curOK {
				head = append([]byte{8}, make([]byte, 7)...)
				for i := range cur {
					cur[i] = emptyLoopSlot()
				}
			}
			out := append([]byte(nil), head...)
			changed := false
			for i := 0; i < 8; i++ {
				slot := cur[i]
				if s, e, set := loopSet(mine[i]); set {
					if _, _, had := loopSet(cur[i]); had && bytes.Equal(cur[i], mine[i]) {
						// this very loop is there already
					} else if had && !p.Overwrite {
						m.applied.kept = append(m.applied.kept, "loop "+padLetters[i:i+1])
					} else {
						slot, changed = mine[i], true
						m.applied.loops = append(m.applied.loops, fmt.Sprintf("%c %.3f s +%.3f s", padLetters[i], s/rate, (e-s)/rate))
					}
				}
				out = append(out, slot...)
			}
			if changed {
				m.loops = out
			}
		}
	}
	// Beat grid: only into an analysed row, never over a locked or rekordbox grid; over Engine's
	// automatic grid by default, over an edited one only with Overwrite.
	if p.GridMS != nil {
		why := ""
		raw, rerr := QUncompress(row.beats, 8<<20)
		def, adj, gridOK := beatGrids(raw)
		trackRaw, terr := QUncompress(row.data, 4096)
		switch {
		case row.locked:
			why = "grid: locked"
		case row.pdbKey != 0 || row.thirdParty != 0:
			why = "grid: rekordbox"
		// Engine leaves isAnalyzed=0 on analysed rows of its streaming database: a grid that
		// parses with its trackData is the analysis there.
		case !(row.analyzed || p.DB == STMFile) || len(row.beats) == 0 || rerr != nil || !gridOK || terr != nil || len(trackRaw) < 16:
			why = "grid: track not analysed yet"
		case !bytes.Equal(def, adj) && !p.Overwrite:
			why = "grid: edited on the deck"
		}
		if why != "" {
			m.applied.kept = append(m.applied.kept, why)
			m.applied.gridWaiting = why == "grid: track not analysed yet"
		} else {
			// The rekordbox import's single-anchor encoder, on the row's own length.
			samples := float64(big.Uint64(trackRaw[8:]))
			b0 := rekordbox.Beat{Number: 1, BPM: p.BPM}
			b0.TimeMS, b0.SubUS = splitMS(*p.GridMS)
			enc, err := encodeSingleBeatGrid(b0, p.BPM, p.Rate, samples, float64(p.Delta))
			switch {
			case err != nil || enc == nil:
				m.applied.kept = append(m.applied.kept, "grid: does not fit this track")
			case bytes.Equal(enc, row.beats):
				// Already written, and still the DJ's: an entry applied twice (the drive was pulled out
				// between the two) must not forget in the record whose grid it is.
				m.applied.gridSHA = BeatDataSHA256(enc)
			default:
				m.beats, m.bpm = enc, p.BPM
				m.applied.grid = fmt.Sprintf("%.3f s @ %.6f BPM", (*p.GridMS*rate/1000-float64(p.Delta))/rate, p.BPM)
				m.applied.gridSHA = BeatDataSHA256(enc)
			}
		}
	}
	if p.Key != nil {
		if row.key.Valid && !p.Overwrite {
			if int(row.key.Int64) != *p.Key {
				m.applied.kept = append(m.applied.kept, "key")
			}
		} else if !row.key.Valid || int(row.key.Int64) != *p.Key {
			k := *p.Key
			m.key = &k
			m.applied.key = fmt.Sprint(k)
		}
	}
	sort.Strings(m.applied.kept)
	return m
}

func emptyQuickCueSlot() []byte {
	b := []byte{0}
	b = big.AppendUint64(b, math.Float64bits(-1))
	return append(b, 0, 0, 0, 0)
}

func emptyMainTail() []byte {
	b := big.AppendUint64(nil, math.Float64bits(-1))
	b = append(b, 0)
	return big.AppendUint64(b, math.Float64bits(-1))
}

func emptyLoopSlot() []byte {
	b := []byte{0}
	b = little.AppendUint64(b, math.Float64bits(-1))
	b = little.AppendUint64(b, math.Float64bits(-1))
	return append(b, make([]byte, 6)...)
}

// rowAfterQueued is the row as it will be when p is applied: after the other program's imports that
// wait for the same row. An earlier import of the same program is replaced by p and does not count.
func rowAfterQueued(row traktorRow, queued []PendingTraktor, p PendingTraktor) traktorRow {
	for _, q := range queued {
		if q.TrackID != p.TrackID || q.DB != p.DB || q.Source == p.Source {
			continue
		}
		m := mergeTraktor(row, q)
		if m.err != nil {
			continue
		}
		if m.quickCues != nil {
			row.quickCues = m.quickCues
		}
		if m.loops != nil {
			row.loops = m.loops
		}
		if m.beats != nil {
			row.beats = m.beats
		}
		if m.key != nil {
			row.key = sql.NullInt64{Int64: int64(*m.key), Valid: true}
		}
	}
	return row
}

// applyPendingTraktorTx merges p into the row in tx with compare-and-swap updates.
func applyPendingTraktorTx(ctx context.Context, tx sqlExecQuerier, p PendingTraktor) (traktorApplied, error) {
	row, err := readTraktorRow(ctx, tx, p.TrackID)
	if err != nil {
		return traktorApplied{}, err
	}
	m := mergeTraktor(row, p)
	if m.err != nil {
		// A fault of this entry, not of the database: it must not hold back the queue behind it.
		return m.applied, invalidQuickCue(m.err.Error())
	}
	res := m.applied
	if res.result != "" {
		return res, nil
	}
	if !m.changed() {
		res.result, res.why = TraktorSkipped, WhyNothingNew
		return res, nil
	}
	if !row.exists {
		if _, err := tx.ExecContext(ctx, `INSERT INTO PerformanceData(trackId) VALUES(?)`, p.TrackID); err != nil {
			return res, err
		}
	}
	set, args := []string{}, []any{}
	if m.quickCues != nil {
		set, args = append(set, "quickCues=?"), append(args, m.quickCues)
	}
	if m.loops != nil {
		set, args = append(set, "loops=?"), append(args, m.loops)
	}
	if m.beats != nil {
		set, args = append(set, "beatData=?"), append(args, m.beats)
	}
	if len(set) > 0 {
		args = append(args, p.TrackID, row.quickCues, row.loops, row.beats)
		r, err := tx.ExecContext(ctx, `UPDATE PerformanceData SET `+strings.Join(set, ",")+` WHERE trackId=? AND quickCues IS ? AND loops IS ? AND beatData IS ?`, args...)
		if err != nil {
			return res, err
		}
		if n, _ := r.RowsAffected(); n != 1 {
			res.result, res.why = TraktorSkipped, WhyRowChanged
			return res, nil
		}
	}
	if m.beats != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE Track SET bpmAnalyzed=? WHERE id=?`, m.bpm, p.TrackID); err != nil {
			return res, err
		}
	}
	if m.key != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE Track SET key=? WHERE id=?`, *m.key, p.TrackID); err != nil {
			return res, err
		}
	}
	res.result = TraktorImported
	return res, nil
}

// applyPendingTraktor replays queued Traktor imports in ApplyPending's transaction and returns the
// record lines for those that were written.
func applyPendingTraktor(ctx context.Context, tx sqlExecQuerier, queued []PendingTraktor, now time.Time) (int, map[string]TraktorRecord, error) {
	n := 0
	done := map[string]TraktorRecord{}
	for _, p := range queued {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		res, err := applyPendingTraktorTx(ctx, tx, p)
		if err != nil {
			var invalid invalidQuickCue
			if errors.As(err, &invalid) {
				continue
			}
			return 0, nil, err
		}
		if res.result == TraktorImported || res.why == WhyNothingNew {
			if res.result == TraktorImported {
				n++
			}
			id := p.Path
			if p.URI != "" {
				id = p.URI // a streamed row is known by its uri
			}
			done[sourceKey(p.Source, recordKey(p.DB, p.TrackID))] = TraktorRecord{Path: id, Tag: p.Tag, Model: offsetengine.ModelVersion, Delta: p.Delta, Grid: res.gridSHA, GridPending: res.gridWaiting, At: now.UTC().Format(time.RFC3339)}
		}
	}
	return n, done, nil
}
