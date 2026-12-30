package enginedb

// Traktor import for tracks EngineX serves from a NAS (#505 round 2). Engine plays such a track as a
// streamed row (uri streaming://TIDAL/Track/<gateway id>): in its streaming database stm.db, and,
// with a library selected, also in that library's m.db. The tag is read over the NAS by the caller
// (a bounded, read-only reader); the cues, loops and grid go into those rows under the drive rules
// (mergeTraktor). Engine keeps stm.db and the internal m.db open while it runs and takes no lock on
// them (a stream-sync UPDATE of stm.db once mixed two tracks' analyses), so a streamed row is never
// written from here: the import is queued in the library's enginex-pending.json and ApplyPending
// writes it before Engine opens the databases again, only when no other process has the file open.

import (
	"context"
	"database/sql"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
)

// STMFile is Engine's streaming database beside m.db in the internal library's Database2.
const STMFile = "stm.db"

// StreamingURIPrefix starts the uri of every gateway row (gateway ids are persisted, #335).
const StreamingURIPrefix = "streaming://TIDAL/Track/"

// More reasons for the report.
const (
	WhyNASUnreadable  = "nas-unreadable"  // the server did not give the file's start in time
	WhyNASUnreachable = "nas-unreachable" // several files in a row failed: the rest was not tried
)

// TraktorRemote is one NAS track Engine has rows for.
type TraktorRemote struct {
	URI  string // streaming://TIDAL/Track/<gateway id>
	Name string // the file on the server, for the report and the format hint
	// Open gives a bounded, read-only reader of the file's start; done releases it.
	Open func(ctx context.Context) (r io.ReaderAt, size int64, done func(), err error)
}

// TraktorStreamLib is a database that may hold streamed rows: Root holds "Engine Library", DB is
// "m.db" or STMFile.
type TraktorStreamLib struct {
	Root, DB string
}

// TraktorStreamOptions bound the network side.
type TraktorStreamOptions struct {
	TraktorOptions
	PerFile     time.Duration // the whole read of one file's start (default 8 s)
	MaxFailures int           // stop after this many unreadable files in a row (default 3)
}

func (l TraktorStreamLib) path() string {
	return filepath.Join(l.Root, "Engine Library", "Database2", l.DB)
}

func (l TraktorStreamLib) pendingDB() string {
	if l.DB == STMFile {
		return STMFile
	}
	return ""
}

type streamedRow struct {
	lib  TraktorStreamLib
	id   int64
	path string
}

// streamedRows lists the rows of libs whose uri is one of uris (read-only).
func streamedRows(ctx context.Context, libs []TraktorStreamLib, uris map[string]bool) (map[string][]streamedRow, error) {
	out := map[string][]streamedRow{}
	for _, l := range libs {
		p := l.path()
		if err := safeFile(p); err != nil {
			continue
		}
		if l.DB != STMFile && rekordboxLibrary(l.Root) {
			continue // the rekordbox import and its write-back own that library's rows
		}
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p}).String()+"?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)")
		if err != nil {
			continue
		}
		rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(path,''), uri FROM Track WHERE uri LIKE 'streaming://TIDAL/Track/%' ORDER BY id`)
		if err != nil {
			db.Close()
			continue // no Track table, or not a library
		}
		for rows.Next() {
			var r streamedRow
			var uri string
			if rows.Scan(&r.id, &r.path, &uri) != nil || !uris[uri] {
				continue
			}
			r.lib = l
			out[uri] = append(out[uri], r)
		}
		err = rows.Err()
		rows.Close()
		db.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ImportTraktorStreamed imports the Traktor data of NAS tracks into Engine's streamed rows of
// them in libs. Each file's start is read once (bounded by PerFile), and nothing is read for a
// track Engine has no row for. Rows are only ever queued (or previewed), never written here.
func ImportTraktorStreamed(ctx context.Context, libs []TraktorStreamLib, remotes []TraktorRemote, opts TraktorStreamOptions) (TraktorReport, error) {
	rep := TraktorReport{Tracks: []TraktorTrack{}}
	if opts.MaxListed <= 0 {
		opts.MaxListed = 500
	}
	if opts.PerFile <= 0 {
		opts.PerFile = 8 * time.Second
	}
	if opts.MaxFailures <= 0 {
		opts.MaxFailures = 3
	}
	if opts.Budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Budget)
		defer cancel()
	}
	add := func(t TraktorTrack) { rep.add(t, opts.MaxListed) }
	uris := map[string]bool{}
	for _, r := range remotes {
		if strings.HasPrefix(r.URI, StreamingURIPrefix) {
			uris[r.URI] = true
		}
	}
	rows, err := streamedRows(ctx, libs, uris)
	if err != nil {
		return rep, err
	}
	records := map[string]traktorRecordFile{}
	queued := map[string]map[string]string{} // root -> recordKey -> tag
	waiting := map[string][]PendingTraktor{} // root -> everything queued, of both programs
	for _, l := range libs {
		if _, ok := records[l.Root]; ok {
			continue
		}
		rec, err := readImportRecord(l.Root, opts.Source)
		if err != nil {
			return rep, err
		}
		records[l.Root] = rec
		q := map[string]string{}
		if pend, err := readPending(pendingPath(l.Root)); err == nil {
			waiting[l.Root] = pend.Traktor
			for _, e := range pend.Traktor {
				if e.Source == opts.Source {
					q[recordKey(e.DB, e.TrackID)] = e.Tag
				}
			}
		}
		queued[l.Root] = q
	}
	failures := 0
	for _, remote := range remotes {
		if ctx.Err() != nil {
			rep.Interrupted = true
			break
		}
		if !uris[remote.URI] {
			continue
		}
		rep.Checked++
		mine := rows[remote.URI]
		if len(mine) == 0 {
			rep.NotInEngine++ // Engine never made a row for it: counted, not read
			continue
		}
		line := TraktorTrack{Path: remote.Name}
		if failures >= opts.MaxFailures {
			line.Result, line.Why = TraktorSkipped, WhyNASUnreachable
			rep.Skipped++
			add(line)
			continue
		}
		job, why := readRemoteTraktorJob(ctx, remote, opts)
		if opts.Pace > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(opts.Pace):
			}
		}
		switch why {
		case WhyNASUnreadable:
			failures++
			line.Result, line.Why = TraktorSkipped, why
			rep.Skipped++
			add(line)
			continue
		case WhyNoTraktorData:
			failures = 0
			continue
		}
		failures = 0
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
		for _, row := range mine {
			rj := *job
			rj.cand = traktorCandidate{id: row.id, path: row.path}
			l := TraktorTrack{TrackID: row.id, Path: remote.Name + " (" + row.lib.DB + ")", Skipped: job.plan.Skipped, Offset: job.offsetText()}
			key := recordKey(row.lib.pendingDB(), row.id)
			gridOnly := false
			if r, ok := records[row.lib.Root].Tracks[key]; ok && r.Tag == job.tag && r.Path == remote.URI && !opts.Overwrite {
				if !r.GridPending || job.plan.Grid == nil {
					l.Result, l.Why = TraktorSkipped, WhyAlreadyImported
					rep.Skipped++
					add(l)
					continue
				}
				gridOnly = true
			}
			if tag, ok := queued[row.lib.Root][key]; ok && tag == job.tag && !opts.Overwrite {
				l.Result, l.Why = TraktorSkipped, WhyAlreadyQueued
				rep.Skipped++
				add(l)
				continue
			}
			rj.gridOnly = gridOnly
			p := rj.pendingForm(opts.Overwrite)
			p.DB, p.URI = row.lib.pendingDB(), remote.URI
			res, err := previewStreamed(ctx, row.lib, p, waiting[row.lib.Root])
			if err != nil {
				return rep, err
			}
			if res.why == WhyNothingNew && res.gridWaiting {
				res.why = WhyGridWaits
			}
			res.fill(&l, &rj)
			switch {
			case res.result != "":
				rep.Skipped++ // the row changed under us
			case res.changed && opts.DryRun:
				l.Result = TraktorWouldImport
				rep.Preview++
			case res.changed:
				if err := QueuePending(ctx, row.lib.Root, func(q *Pending) {
					out := q.Traktor[:0]
					for _, e := range q.Traktor {
						if e.TrackID != p.TrackID || e.DB != p.DB || e.Source != p.Source {
							out = append(out, e)
						}
					}
					q.Traktor = append(out, p)
				}); err != nil {
					return rep, err
				}
				l.Result = TraktorQueued
				rep.Queued++
			default:
				l.Result = TraktorSkipped
				if l.Why == "" {
					l.Why = WhyNothingNew
				}
				rep.Skipped++
				if !opts.DryRun {
					rec := TraktorRecord{Path: remote.URI, Tag: job.tag, Model: offsetengine.ModelVersion, Delta: job.delta, Grid: res.gridSHA, GridPending: res.gridWaiting, At: time.Now().UTC().Format(time.RFC3339)}
					if err := updateTraktorRecord(row.lib.Root, map[string]TraktorRecord{sourceKey(opts.Source, key): rec}); err != nil {
						return rep, err
					}
				}
			}
			add(l)
		}
	}
	return rep, nil
}

type streamedPreview struct {
	traktorApplied
	changed bool
}

// previewStreamed merges p with the row as it is now, read-only.
func previewStreamed(ctx context.Context, l TraktorStreamLib, p PendingTraktor, queued []PendingTraktor) (streamedPreview, error) {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: l.path()}).String()+"?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)")
	if err != nil {
		return streamedPreview{}, err
	}
	defer db.Close()
	row, err := readTraktorRow(ctx, db, p.TrackID)
	if err != nil {
		return streamedPreview{}, err
	}
	m := mergeTraktor(rowAfterQueued(row, queued, p), p)
	if m.err != nil {
		return streamedPreview{}, m.err
	}
	return streamedPreview{traktorApplied: m.applied, changed: m.changed()}, nil
}

// readRemoteTraktorJob reads one NAS file's start within PerFile.
func readRemoteTraktorJob(ctx context.Context, remote TraktorRemote, opts TraktorStreamOptions) (*traktorJob, string) {
	fctx, cancel := context.WithTimeout(ctx, opts.PerFile)
	defer cancel()
	r, size, done, err := remote.Open(fctx)
	if err != nil {
		return nil, WhyNASUnreadable
	}
	defer done()
	job, why := readTraktorJobFrom(r, size, remote.Name, traktorCandidate{}, opts.TraktorOptions)
	if fctx.Err() != nil && why != "" {
		return nil, WhyNASUnreadable // the deadline cut the read: not a verdict on the tag
	}
	return job, why
}
