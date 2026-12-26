package stems

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// BlockedHasStems: the song was looked up as one without Stems and has them (#549).
const BlockedHasStems = "has_stems"

// OldDir holds the Stems of songs that are being recalculated, relative to the library's folder, and OldOurs is behind the name of one
// that came from OursDir (pkg/webui stems_old.go).
const (
	OldDir  = ".enginex/stems-old"
	OldOurs = ".enginex"
)

// missingPage is how many rows of Track one read takes. Each read ends its hold on the database: Engine, which has to wait for a reader
// before it can write, never waits for the whole list of a big library.
const missingPage = 500

// MissingQuery limits TracksWithoutStems.
type MissingQuery struct {
	// Only looks these tracks up and nothing else; one that has Stems is returned too, as BlockedHasStems.
	Only []int64
	// Match leaves out the tracks it says no to; nil takes all.
	Match func(TrackMeta) bool
	// Limit is how many rows are returned at most, the first ones by artist and title; 0 returns all.
	Limit int
}

// TracksWithoutStems lists the songs of a library that have no Stems file in either place, and says how many there are. A song that is
// streamed has no file of its own and is left out; so is one whose Stems are being made again. Each row carries the name Engine gives
// the Stems of that song: its origin's number and library when it has one (a song exported by Engine DJ Desktop), else its own.
// m.db is opened strictly read-only. A library without a database has no songs; one that is a link to another library is not listed.
func TracksWithoutStems(ctx context.Context, opts ScanOptions, q MissingQuery) ([]StemFileInfo, int, error) {
	mdb := filepath.Join(opts.LibraryRoot, "Database2", "m.db")
	if fi, err := os.Lstat(mdb); errors.Is(err, fs.ErrNotExist) || LibraryDatabaseLinked(opts.LibraryRoot) {
		return nil, 0, nil
	} else if err != nil {
		return nil, 0, err
	} else if !fi.Mode().IsRegular() {
		return nil, 0, errors.New("m.db is not a file")
	}
	if !slices.Contains(sql.Drivers(), "sqlite") {
		return nil, 0, errors.New("no sqlite driver")
	}
	made, err := stemNames(opts.LibraryRoot)
	if err != nil {
		return nil, 0, err
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var u sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT uuid FROM Information LIMIT 1`).Scan(&u); err != nil {
		return nil, 0, err
	}
	uuid := strings.ToLower(strings.TrimSpace(u.String))
	if uuid == "" {
		return nil, 0, errors.New("m.db has no UUID")
	}
	streamed := "''"
	var has int
	for _, col := range []string{"streamingSource", "uri"} {
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('Track') WHERE name = ?`, col).Scan(&has); err != nil {
			return nil, 0, err
		}
		if has > 0 {
			streamed += " || IFNULL(" + col + ", '')"
		}
	}
	length := "0"
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('Track') WHERE name = 'length'`).Scan(&has); err != nil {
		return nil, 0, err
	} else if has > 0 {
		length = "CAST(IFNULL(length, 0) AS INTEGER)"
	}
	const cols = `SELECT id, IFNULL(originTrackId, 0), IFNULL(originDatabaseUuid, ''), IFNULL(title, ''), IFNULL(artist, ''), IFNULL(album, ''),
		IFNULL(path, ''), IFNULL(filename, ''), `
	var out []StemFileInfo
	total := 0
	order := func(a, b StemFileInfo) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Artist+a.Title), strings.ToLower(b.Artist+b.Title)), cmp.Compare(a.TrackID, b.TrackID))
	}
	// read runs one query to its end and returns how many rows it had and the last number.
	read := func(query string, args ...any) (n int, last int64, err error) {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return 0, 0, err
		}
		defer rows.Close()
		for rows.Next() {
			var tm TrackMeta
			var path, filename, stream string
			if err := rows.Scan(&tm.TrackID, &tm.OriginTrackID, &tm.OriginDatabaseUUID, &tm.Title, &tm.Artist, &tm.Album, &path, &filename, &tm.Seconds, &stream); err != nil {
				return n, last, err
			}
			n, last = n+1, tm.TrackID
			if stream != "" || strings.TrimSpace(path) == "" || tm.TrackID <= 0 {
				continue
			}
			tm.OriginDatabaseUUID = strings.TrimSpace(tm.OriginDatabaseUUID)
			id, lib := tm.TrackID, uuid
			if tm.OriginTrackID > 0 && tm.OriginDatabaseUUID != "" {
				id, lib = tm.OriginTrackID, tm.OriginDatabaseUUID
			}
			name := fmt.Sprintf("%d %s.stems", id, lib)
			if !IsSafeStemFilename(name) {
				continue
			}
			there := made[strings.ToLower(name)] || made[fmt.Sprintf("%d %s.stems", tm.TrackID, uuid)]
			if there && q.Only == nil {
				continue
			}
			tm.Title, tm.Artist, tm.Album = strings.TrimSpace(tm.Title), strings.TrimSpace(tm.Artist), strings.TrimSpace(tm.Album)
			tm.TrackPath = resolveDBTrackPath(opts.LibraryRoot, opts.DriveRoot, path, filename)
			if q.Match != nil && !q.Match(tm) {
				continue
			}
			total++
			f := StemFileInfo{Drive: opts.DriveName, DriveKind: opts.DriveKind, LibraryRoot: opts.LibraryRoot, Filename: name, NoStems: true,
				OriginTrackID: id, OriginDatabaseUUID: lib, TrackOriginID: tm.OriginTrackID, TrackOriginUUID: strings.ToLower(tm.OriginDatabaseUUID),
				TrackID: tm.TrackID, Title: tm.Title, Artist: tm.Artist, Album: tm.Album, TrackPath: tm.TrackPath,
				Resolved: true, Renderable: true, LibraryUUID: uuid, Seconds: tm.Seconds}
			if there {
				f.Renderable, f.BlockedReason, f.NoStems = false, BlockedHasStems, false
			}
			if out = append(out, f); q.Limit > 0 && len(out) >= 2*q.Limit {
				slices.SortFunc(out, order)
				out = out[:q.Limit]
			}
		}
		return n, last, rows.Err()
	}
	if q.Only != nil {
		for chunk := range slices.Chunk(q.Only, dbQueryChunkSize) {
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			if _, _, err := read(cols+length+", "+streamed+` FROM Track WHERE id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...); err != nil {
				return nil, 0, err
			}
		}
	} else {
		var top sql.NullInt64
		if opts.Progress != nil {
			_ = db.QueryRowContext(ctx, `SELECT MAX(id) FROM Track`).Scan(&top)
		}
		for last := int64(0); ; {
			n, to, err := read(cols+length+", "+streamed+` FROM Track WHERE id > ? ORDER BY id LIMIT ?`, last, missingPage)
			if err != nil {
				return nil, 0, err
			}
			if n < missingPage {
				break
			}
			if last = to; opts.Progress != nil {
				opts.Progress(int(last), int(top.Int64))
			}
		}
	}
	slices.SortFunc(out, order)
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, total, nil
}

// stemNames are the names, lower-cased, of a library's Stems files: Engine's, ours, and those that wait for new ones. Something else in
// the place of our folders is the same as no folder. An empty file (a unit that went off while it wrote) counts as there: the Stems
// Manager lists it with its size, and to ask a FAT drive for the size of every file takes seconds.
func stemNames(libRoot string) (map[string]bool, error) {
	out := map[string]bool{}
	for i, dir := range []string{Dir(libRoot, false), Dir(libRoot, true), filepath.Join(libRoot, filepath.FromSlash(OldDir))} {
		if i == 1 && errors.Is(VerifyStemsDir(libRoot, dir), fs.ErrNotExist) {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && (i == 0 || !errors.Is(err, syscall.ENOTDIR)) {
			return nil, err
		}
		for _, e := range entries {
			if name := strings.TrimSuffix(e.Name(), OldOurs); e.Type().IsRegular() && IsSafeStemFilename(name) {
				out[strings.ToLower(name)] = true
			}
		}
	}
	return out, nil
}
