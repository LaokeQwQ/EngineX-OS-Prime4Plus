package analyzer

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	_ "modernc.org/sqlite"
)

const DefaultDatabase = "/media/enginex-sd-cache/Engine Library/Database2/m.db"

// ErrAnalysisNotPrepared indicates that a commit was asked to write a row
// whose prepared audio result is unavailable. Callers may force one fresh
// preparation and retry the short commit transaction.
var ErrAnalysisNotPrepared = errors.New("library: analysis result was not prepared")

// Library opens an existing Engine 5.0.4 SD library. It never replaces a live
// database or invents a new schema/identity. SQLite transactions cooperate with
// Engine's connections; a lock timeout leaves the entire import uncommitted.
type Library struct {
	db         *sql.DB
	root, uuid string
}

func OpenLibrary(path string) (*Library, error) {
	return openLibrary(path, true)
}

// OpenBatchLibrary only enumerates and prepares. CommitExisting opens its
// own short-lived writer after checking the volume lock and Engine ownership.
func OpenBatchLibrary(path string) (*Library, error) {
	return openLibrary(path, false)
}

func openLibrary(path string, writable bool) (*Library, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("library: create the SD library in Engine first: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return nil, err
	}
	if filepath.Base(abs) != "m.db" || filepath.Base(filepath.Dir(abs)) != "Database2" || filepath.Base(filepath.Dir(filepath.Dir(abs))) != "Engine Library" {
		return nil, errors.New("library: expected <volume>/Engine Library/Database2/m.db")
	}
	query := "mode=ro&_pragma=busy_timeout(1500)&_pragma=query_only(1)"
	if writable {
		query = "mode=rw&_pragma=busy_timeout(1500)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_txlock=immediate"
	}
	dsn := (&url.URL{Scheme: "file", Path: abs, RawQuery: query}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(0)
	l := &Library{db: db, root: filepath.Dir(filepath.Dir(filepath.Dir(abs)))}
	var major, minor, patch int
	err = db.QueryRow("SELECT uuid,schemaVersionMajor,schemaVersionMinor,schemaVersionPatch FROM Information").Scan(&l.uuid, &major, &minor, &patch)
	if err != nil || l.uuid == "" || !enginedb.SupportedSchema(major, minor, patch) {
		db.Close()
		return nil, fmt.Errorf("library: expected an Engine Database2 schema %s with UUID", enginedb.SupportedSchemas)
	}
	return l, nil
}
func (l *Library) Close() error {
	if l == nil || l.db == nil {
		return nil
	}
	return l.db.Close()
}

// Root is the volume holding this Engine Library.
func (l *Library) Root() string { return l.root }

// PreparedAnalysis contains decoded analysis blobs ready for the short locked
// metadata transaction. Audio work completes before any volume lock is acquired.
type PreparedAnalysis struct {
	source                                     os.FileInfo
	path, root, enginePath, fileName, fileType string
	rowID                                      int64
	fileBytes                                  int64
	bitrate                                    int
	result                                     *Result
	track, overview, beats                     []byte
}

func (l *Library) resolveExistingPath(path string) (string, string, string, os.FileInfo, error) {
	if l == nil || l.db == nil {
		return "", "", "", nil, errors.New("library: closed")
	}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", "", nil, err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return "", "", "", nil, err
	}
	root, err := filepath.EvalSymlinks(l.root)
	if err != nil {
		return "", "", "", nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", "", "", nil, err
	}
	volumeRel, err := filepath.Rel(root, p)
	if err != nil || volumeRel == ".." || strings.HasPrefix(volumeRel, ".."+string(filepath.Separator)) {
		return "", "", "", nil, errors.New("library: audio must reside on the same SD volume")
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", "", "", nil, err
	}
	if !st.Mode().IsRegular() {
		return "", "", "", nil, errors.New("library: audio is not a regular file")
	}
	firstSeg := strings.SplitN(filepath.ToSlash(volumeRel), "/", 2)[0]
	if strings.EqualFold(firstSeg, "Engine Library") {
		return "", "", "", nil, errors.New("library: audio must not be inside Engine Library")
	}
	engineRel, err := filepath.Rel(filepath.Join(root, "Engine Library"), p)
	if err != nil || engineRel == "." || !strings.HasPrefix(engineRel, ".."+string(filepath.Separator)) {
		return "", "", "", nil, errors.New("library: audio must not be inside Engine Library")
	}
	return p, root, filepath.ToSlash(engineRel), st, nil
}

// Use the same protection for playlist enumeration, folder lookup and the
// last read inside the write transaction. Engine itself writes import key 0.
const protectedTrackSQL = `COALESCE(t.isAnalyzed,0) OR COALESCE(t.pdbImportKey,0)>0 OR COALESCE(t.isBeatGridLocked,0)
 OR EXISTS(SELECT 1 FROM PerformanceData p WHERE p.trackId=t.id AND p.thirdPartySourceId IS NOT NULL)`

type batchRow struct {
	id        int64
	protected bool
}

type batchReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Probe the unique path index for the spellings used by removable libraries.
// If two rows name one file there is no safe winner, even for folder inserts.
func readBatchRow(ctx context.Context, db batchReader, root, enginePath string) (batchRow, error) {
	rel := strings.TrimPrefix(enginePath, "../")
	abs := filepath.Join(root, rel)
	rows, err := db.QueryContext(ctx, `SELECT t.id, `+protectedTrackSQL+` FROM Track t WHERE t.path IN (?,?,?,?,?) LIMIT 2`,
		enginePath, rel, abs, strings.ReplaceAll(enginePath, "/", "\\"), strings.ReplaceAll(rel, "/", "\\"))
	if err != nil {
		return batchRow{}, err
	}
	defer rows.Close()
	var row batchRow
	for rows.Next() {
		if row.id != 0 {
			return batchRow{}, errors.New("library: multiple tracks name this file")
		}
		if err := rows.Scan(&row.id, &row.protected); err != nil {
			return batchRow{}, err
		}
	}
	return row, rows.Err()
}

func (l *Library) lookupExistingTrack(ctx context.Context, root, enginePath string) (batchRow, error) {
	dbPath := filepath.Join(root, "Engine Library", "Database2", "m.db")
	dsn := (&url.URL{Scheme: "file", Path: dbPath}).String() + "?mode=ro&_pragma=busy_timeout(1500)&_pragma=query_only(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return batchRow{}, err
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	return readBatchRow(ctx, db, root, enginePath)
}

// ExistingTrackAnalyzed reports an existing analysis or protected grid
// without reusing the long-lived startup database handle. Tracks not yet in
// m.db report false so folder analysis can analyze and insert them (#290).
func (l *Library) ExistingTrackAnalyzed(ctx context.Context, path string) (bool, error) {
	_, root, enginePath, _, err := l.resolveExistingPath(path)
	if err != nil {
		return false, err
	}
	row, err := l.lookupExistingTrack(ctx, root, enginePath)
	return row.protected, err
}

type Import struct {
	Path, Title, Artist, Album, Comment, Playlist, Format string
	Result                                                *Result
	// Unanalyzed files the track for Engine to analyze at its first load, as Engine does with any new file: of
	// Result only the length is stored, and its loudness reading for Track Gain. No grid, BPM, key or waveform.
	Unanalyzed bool
}

// AnalyzeFunc replaces the default whole-file analysis when a track is prepared, so a caller can
// take the grid and BPM from another analyzer (BeatGridX) while the key, waveform and band
// peaks stay in Engine's format.
type AnalyzeFunc func(path string) (*Result, error)

// PrepareExisting performs decode, DSP, and blob construction once.
func (l *Library) PrepareExisting(ctx context.Context, path string, opts Options) (*PreparedAnalysis, error) {
	return l.PrepareExistingWith(ctx, path, opts, nil)
}

// PrepareExistingWith is PrepareExisting with a caller-supplied analysis (nil means AnalyzeLocalFile:
// the DSP analysis of any audio format Engine plays that the analyzer can decode).
func (l *Library) PrepareExistingWith(ctx context.Context, path string, opts Options, analyze AnalyzeFunc) (*PreparedAnalysis, error) {
	p, root, enginePath, st, err := l.resolveExistingPath(path)
	if err != nil {
		return nil, err
	}
	row, err := l.lookupExistingTrack(ctx, root, enginePath)
	if err != nil {
		return nil, err
	}
	if opts.PlaylistTrackID != 0 && row.id != opts.PlaylistTrackID {
		return nil, errors.New("library: playlist track changed")
	}
	if row.protected && !opts.Force {
		return &PreparedAnalysis{rowID: row.id, path: p, root: root, enginePath: enginePath}, nil
	}
	var result *Result
	if analyze != nil {
		result, err = analyze(p)
		if err == nil && result == nil {
			err = errors.New("library: analysis returned no result")
		}
	} else {
		_, result, err = AnalyzeLocalFile(p, opts)
	}
	if err != nil {
		return nil, err
	}
	track, overview, beats, err := PerformanceBlobs(result)
	if err != nil {
		return nil, err
	}
	return &PreparedAnalysis{
		source: st, rowID: row.id, path: p, root: root, enginePath: enginePath, fileName: filepath.Base(p),
		fileBytes: st.Size(), bitrate: int(math.Round(float64(st.Size()) * 8 / result.Duration / 1000)),
		fileType: strings.TrimPrefix(strings.ToLower(filepath.Ext(p)), "."), result: result,
		track: track, overview: overview, beats: beats,
	}, nil
}

// CommitExisting performs only the short locked transaction. skipped is true
// when another writer analyzed the row before this transaction acquired it.
// Untracked folder files are inserted cleanly so folder browsing analysis (#290)
// works on tracks that have never been loaded or desktop-imported yet.
func (l *Library) CommitExisting(ctx context.Context, prepared *PreparedAnalysis, opts Options) (int64, *Result, bool, error) {
	if prepared == nil {
		return 0, nil, false, ErrAnalysisNotPrepared
	}
	if enginedb.LibraryInUse(prepared.root) {
		return 0, nil, false, enginedb.ErrLibraryInUse
	}
	held, release, err := enginedb.HoldForEdit(ctx, prepared.root)
	if err != nil {
		return 0, nil, false, err
	}
	defer release()
	if enginedb.LibraryInUse(prepared.root) {
		return 0, nil, false, enginedb.ErrLibraryInUse
	}
	db, err := enginedb.OpenLibraryRW(held, prepared.root, "_pragma=busy_timeout(1500)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return 0, nil, false, err
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	tx, err := db.BeginTx(held, nil)
	if err != nil {
		return 0, nil, false, err
	}
	defer tx.Rollback()
	row, err := readBatchRow(held, tx, prepared.root, prepared.enginePath)
	if err != nil {
		return 0, nil, false, err
	}
	var uuid string
	if err := tx.QueryRowContext(held, "SELECT uuid FROM Information LIMIT 1").Scan(&uuid); err != nil {
		return 0, nil, false, err
	}
	if uuid != l.uuid || row.id != prepared.rowID {
		return 0, nil, false, ErrBatchChanged
	}
	if prepared.result != nil && !prepared.sameSource() {
		return 0, nil, false, ErrBatchChanged
	}
	if enginedb.LibraryInUse(prepared.root) {
		return 0, nil, false, enginedb.ErrLibraryInUse
	}
	if row.protected && !opts.Force && prepared.result != nil {
		return row.id, nil, true, nil
	}
	var currentID int64
	var analyzed, locked bool
	var currentKey sql.NullInt64
	var currentBeat []byte
	var pdbImportKey sql.NullInt64
	err = tx.QueryRowContext(held, `SELECT t.id,COALESCE(t.isAnalyzed,0),COALESCE(t.isBeatGridLocked,0),t.key,t.pdbImportKey,p.beatData FROM Track t LEFT JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, row.id).Scan(&currentID, &analyzed, &locked, &currentKey, &pdbImportKey, &currentBeat)
	if errors.Is(err, sql.ErrNoRows) {
		if prepared.result == nil {
			return 0, nil, false, ErrAnalysisNotPrepared
		}
		title := strings.TrimSuffix(prepared.fileName, filepath.Ext(prepared.fileName))
		res, insErr := tx.ExecContext(held, `INSERT INTO Track(path,filename,title,artist,album,comment,length,bpm,bpmAnalyzed,key,fileBytes,bitrate,fileType,isAnalyzed,isAvailable,isMetadataImported,isBeatGridLocked,dateCreated,dateAdded,lastEditTime)
 VALUES(?,?,?,'','','',?,?,?,?,?,?,?,1,1,0,0,strftime('%s'),strftime('%s'),strftime('%s'))`, prepared.enginePath, prepared.fileName, title, int(math.Round(prepared.result.Duration)), int(math.Round(prepared.result.BPM)), prepared.result.BPM, int64(prepared.result.Key.EngineID), prepared.fileBytes, prepared.bitrate, prepared.fileType)
		if insErr != nil {
			return 0, nil, false, insErr
		}
		currentID, err = res.LastInsertId()
		if err != nil {
			return 0, nil, false, err
		}
		if _, err = tx.ExecContext(held, `INSERT INTO PerformanceData(trackId,trackData,overviewWaveFormData,beatData) VALUES(?,?,?,?) ON CONFLICT(trackId) DO UPDATE SET trackData=excluded.trackData,overviewWaveFormData=excluded.overviewWaveFormData,beatData=excluded.beatData`, currentID, prepared.track, prepared.overview, prepared.beats); err != nil {
			return 0, nil, false, err
		}
		if err = tx.Commit(); err != nil {
			return 0, nil, false, err
		}
		RecordLoudness(l.uuid, currentID, prepared.result)
		return currentID, prepared.result, false, nil
	}
	if err != nil {
		return 0, nil, false, err
	}
	rekordbox := pdbImportKey.Valid && pdbImportKey.Int64 > 0 // 0 is what Engine 5.4.0 writes on a row it added itself
	if (analyzed || rekordbox) && !opts.Force {
		return currentID, nil, true, nil
	}
	if prepared.result == nil {
		return currentID, nil, false, ErrAnalysisNotPrepared
	}
	key := int64(prepared.result.Key.EngineID)
	if !opts.Force && currentKey.Valid {
		key = currentKey.Int64
	}
	_, err = tx.ExecContext(held, `UPDATE Track SET filename=?,fileBytes=?,bitrate=?,fileType=?,length=?,bpm=CASE WHEN isBeatGridLocked AND bpm>0 THEN bpm ELSE ? END,bpmAnalyzed=CASE WHEN isBeatGridLocked AND bpmAnalyzed>0 THEN bpmAnalyzed ELSE ? END,key=?,isAnalyzed=1,isAvailable=1 WHERE id=?`, prepared.fileName, prepared.fileBytes, prepared.bitrate, prepared.fileType, int(math.Round(prepared.result.Duration)), int(math.Round(prepared.result.BPM)), prepared.result.BPM, key, currentID)
	if err != nil {
		return 0, nil, false, err
	}
	if locked && len(currentBeat) > 0 {
		_, err = tx.ExecContext(held, `UPDATE PerformanceData SET trackData=?,overviewWaveFormData=? WHERE trackId=?`, prepared.track, prepared.overview, currentID)
	} else {
		_, err = tx.ExecContext(held, `INSERT INTO PerformanceData(trackId,trackData,overviewWaveFormData,beatData) VALUES(?,?,?,?) ON CONFLICT(trackId) DO UPDATE SET trackData=excluded.trackData,overviewWaveFormData=excluded.overviewWaveFormData,beatData=excluded.beatData`, currentID, prepared.track, prepared.overview, prepared.beats)
	}
	if err != nil {
		return 0, nil, false, err
	}
	// Force explicitly permits clearing a third-party marker. Normal refreshes
	// preserve rekordbox ownership and all cue/loop columns.
	if opts.Force && !rekordbox {
		if _, err = tx.ExecContext(held, `UPDATE PerformanceData SET thirdPartySourceId=NULL WHERE trackId=?`, currentID); err != nil {
			return 0, nil, false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, nil, false, err
	}
	RecordLoudness(l.uuid, currentID, prepared.result)
	return currentID, prepared.result, false, nil
}

// AnalyzeExisting prepares and commits analysis for a single track on disk,
// re-preparing once on a non-forced TOCTOU race while preserving the caller's
// CommitExisting options (so non-forced runs keep existing key and third-party
// ownership markers).
func (l *Library) AnalyzeExisting(ctx context.Context, path string, opts Options) (int64, *Result, error) {
	prepared, err := l.PrepareExisting(ctx, path, opts)
	if err != nil {
		return 0, nil, err
	}
	id, result, _, err := l.CommitExisting(ctx, prepared, opts)
	if errors.Is(err, ErrAnalysisNotPrepared) && !opts.Force {
		retryOpts := opts
		retryOpts.Force = true
		prepared, err = l.PrepareExisting(ctx, path, retryOpts)
		if err != nil {
			return 0, nil, err
		}
		id, result, _, err = l.CommitExisting(ctx, prepared, opts)
	}
	return id, result, err
}

// Import atomically links metadata, verified performance blobs and playlist
// membership. quickCues/loops are deliberately omitted, including on reimport.
func (l *Library) Import(ctx context.Context, in Import) (int64, error) {
	r := in.Result
	if in.Unanalyzed {
		return l.importUnanalyzed(ctx, in)
	}
	if r == nil || r.SampleRate < 8000 || r.SampleRate > 384000 || r.TotalSamples <= 0 ||
		r.Duration <= 0 || math.IsNaN(r.Duration) || math.IsInf(r.Duration, 0) ||
		r.BPM <= 0 || math.IsNaN(r.BPM) || math.IsInf(r.BPM, 0) ||
		r.OverviewSamplesPerEntry <= 0 || math.IsNaN(r.OverviewSamplesPerEntry) || math.IsInf(r.OverviewSamplesPerEntry, 0) ||
		len(r.Overview) != OverviewEntries || len(r.Beatgrid) < 2 {
		return 0, errors.New("library: incomplete analysis")
	}
	if in.Playlist == "" {
		return 0, errors.New("library: playlist is required")
	}
	p, err := filepath.EvalSymlinks(in.Path)
	if err != nil {
		return 0, err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return 0, err
	}
	root, err := filepath.EvalSymlinks(l.root)
	if err != nil {
		return 0, err
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return 0, errors.New("library: audio must reside on the same SD volume")
	}
	// Engine resolves Track.path from Engine Library, not the volume root.
	engineRel, err := filepath.Rel(filepath.Join(root, "Engine Library"), p)
	if err != nil {
		return 0, err
	}
	enginePath := filepath.ToSlash(engineRel)
	st, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, errors.New("library: audio is not a regular file")
	}
	track, overview, beats, err := PerformanceBlobs(r)
	if err != nil {
		return 0, err
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var id int64
	var alreadyAnalyzed, beatGridLocked bool
	format := in.Format
	if format == "" {
		format = strings.TrimPrefix(strings.ToLower(filepath.Ext(p)), ".")
	}
	kbps := int(math.Round(float64(st.Size()) * 8 / r.Duration / 1000)) // Engine stores kbit/s (#34)
	err = tx.QueryRowContext(ctx, "SELECT id FROM Track WHERE path=?", enginePath).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		result, e := tx.ExecContext(ctx, `INSERT INTO Track(path,filename,title,artist,album,comment,length,bpm,bpmAnalyzed,key,fileBytes,bitrate,fileType,isAnalyzed,isAvailable,isMetadataImported,isBeatGridLocked,dateCreated,dateAdded,lastEditTime)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,1,1,1,0,strftime('%s'),strftime('%s'),strftime('%s'))`, enginePath, filepath.Base(p), in.Title, in.Artist, in.Album, in.Comment, int(math.Round(r.Duration)), int(math.Round(r.BPM)), r.BPM, r.Key.EngineID, st.Size(), kbps, format)
		if e != nil {
			return 0, e
		}
		id, err = result.LastInsertId()
	} else if err == nil {
		err = tx.QueryRowContext(ctx, "SELECT coalesce(isAnalyzed,0),coalesce(isBeatGridLocked,0) FROM Track WHERE id=?", id).Scan(&alreadyAnalyzed, &beatGridLocked)
		if err != nil {
			return 0, err
		}
		if alreadyAnalyzed {
			// Keep the analysis and the owner's tags, but describe the file now on disk (#34).
			_, err = tx.ExecContext(ctx, "UPDATE Track SET comment=?,fileBytes=?,bitrate=?,fileType=?,length=?,isAvailable=1 WHERE id=?", in.Comment, st.Size(), kbps, format, int(math.Round(r.Duration)), id)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE Track SET title=?,artist=?,album=?,filename=?,fileBytes=?,bitrate=?,fileType=?,comment=?,bpm=CASE WHEN isBeatGridLocked AND bpm>0 THEN bpm ELSE ? END,bpmAnalyzed=CASE WHEN isBeatGridLocked AND bpmAnalyzed>0 THEN bpmAnalyzed ELSE ? END,key=?,length=?,isAnalyzed=1,isAvailable=1 WHERE id=?`, in.Title, in.Artist, in.Album, filepath.Base(p), st.Size(), kbps, format, in.Comment, int(math.Round(r.BPM)), r.BPM, r.Key.EngineID, int(math.Round(r.Duration)), id)
		}
	}
	if err != nil {
		return 0, err
	}
	// Preserve an existing analysis; a locked grid may coexist with missing waveform data.
	if alreadyAnalyzed {
		// ...but fill in waveforms an analysed track lacks (#34).
		_, err = tx.ExecContext(ctx, `UPDATE PerformanceData SET trackData=coalesce(trackData,?),overviewWaveFormData=coalesce(overviewWaveFormData,?) WHERE trackId=? AND (trackData IS NULL OR overviewWaveFormData IS NULL)`, track, overview, id)
		if err != nil {
			return 0, err
		}
	} else {
		// The original trigger creates PerformanceData on Track insertion.
		_, err = tx.ExecContext(ctx, `INSERT INTO PerformanceData(trackId,trackData,overviewWaveFormData,beatData) VALUES(?,?,?,?) ON CONFLICT(trackId) DO UPDATE SET trackData=excluded.trackData,overviewWaveFormData=excluded.overviewWaveFormData,beatData=CASE WHEN ? AND PerformanceData.beatData IS NOT NULL THEN PerformanceData.beatData ELSE excluded.beatData END`, id, track, overview, beats, beatGridLocked)
		if err != nil {
			return 0, err
		}
	}
	done, err := l.finishImport(ctx, tx, id, in.Playlist)
	if err == nil && !alreadyAnalyzed {
		RecordLoudness(l.uuid, done, r)
	}
	return done, err
}

// unknownKey is Track.key as Engine stores it for a file it has added and not analyzed yet. Any other start value steers
// it (sandbox, 5.4.0): Engine keeps a key it finds, and with NULL, which it reads as key 0, it never stores that key.
const unknownKey = -1

// importUnanalyzed is Import without an analysis. A track the library knows keeps its analysis, grid, BPM and key.
func (l *Library) importUnanalyzed(ctx context.Context, in Import) (int64, error) {
	r := in.Result
	if r == nil || r.TotalSamples <= 0 || !(r.Duration > 0) || math.IsInf(r.Duration, 0) {
		return 0, errors.New("library: incomplete measurement")
	}
	p, enginePath, st, err := l.importFile(in)
	if err != nil {
		return 0, err
	}
	format := in.Format
	if format == "" {
		format = strings.TrimPrefix(strings.ToLower(filepath.Ext(p)), ".")
	}
	kbps, length := int(math.Round(float64(st.Size())*8/r.Duration/1000)), int(math.Round(r.Duration))
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var id int64
	var analyzed bool
	err = tx.QueryRowContext(ctx, "SELECT id,coalesce(isAnalyzed,0) FROM Track WHERE path=?", enginePath).Scan(&id, &analyzed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var row sql.Result
		// The original trigger creates the empty PerformanceData row.
		row, err = tx.ExecContext(ctx, `INSERT INTO Track(path,filename,title,artist,album,comment,length,key,fileBytes,bitrate,fileType,isAnalyzed,isAvailable,isMetadataImported,isBeatGridLocked,dateCreated,dateAdded,lastEditTime)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,0,1,1,0,strftime('%s'),strftime('%s'),strftime('%s'))`, enginePath, filepath.Base(p), in.Title, in.Artist, in.Album, in.Comment, length, unknownKey, st.Size(), kbps, format)
		if err == nil {
			id, err = row.LastInsertId()
		}
	case err == nil && analyzed:
		_, err = tx.ExecContext(ctx, "UPDATE Track SET comment=?,fileBytes=?,bitrate=?,fileType=?,length=?,isAvailable=1 WHERE id=?", in.Comment, st.Size(), kbps, format, length, id)
	case err == nil:
		_, err = tx.ExecContext(ctx, "UPDATE Track SET title=?,artist=?,album=?,filename=?,comment=?,fileBytes=?,bitrate=?,fileType=?,length=?,key=coalesce(key,?),isAvailable=1 WHERE id=?", in.Title, in.Artist, in.Album, filepath.Base(p), in.Comment, st.Size(), kbps, format, length, unknownKey, id)
	}
	if err != nil {
		return 0, err
	}
	done, err := l.finishImport(ctx, tx, id, in.Playlist)
	if err == nil && !analyzed {
		RecordLoudness(l.uuid, done, r)
	}
	return done, err
}

func qCompress(raw []byte) ([]byte, error) {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(len(raw)))
	z := zlib.NewWriter(&b)
	if _, err := z.Write(raw); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// PerformanceBlobs writes Engine 5.3.0's 68-byte trackData (with measured band peaks),
// overviewWaveFormData (with 3-byte band-max trailer), and beatData blobs, qCompress'ed as the
// PerformanceData columns store them.
func PerformanceBlobs(r *Result) (track, overview, beats []byte, err error) {
	rawTrack, rawOverview, rawBeats := PerformanceBlobsRaw(r)
	if track, err = qCompress(rawTrack); err != nil {
		return
	}
	if overview, err = qCompress(rawOverview); err != nil {
		return
	}
	beats, err = qCompress(rawBeats)
	return
}

// PerformanceBlobsRaw returns the same three blobs before qCompress: trackData (68 bytes),
// overviewWaveFormData and beatData, in Engine's native layout.
func PerformanceBlobsRaw(r *Result) (track, overview, beats []byte) {
	var top [3]byte
	for _, p := range r.Overview {
		top[0] = max(top[0], p.LowValue)
		top[1] = max(top[1], p.MidValue)
		top[2] = max(top[2], p.HighValue)
	}
	var t, o, b bytes.Buffer
	binary.Write(&o, binary.BigEndian, uint64(OverviewEntries))
	binary.Write(&o, binary.BigEndian, uint64(len(r.Overview)))
	binary.Write(&o, binary.BigEndian, r.OverviewSamplesPerEntry)
	for _, p := range r.Overview {
		o.Write([]byte{p.LowValue, p.MidValue, p.HighValue})
	}
	o.Write(top[:])

	binary.Write(&t, binary.BigEndian, float64(r.SampleRate))
	binary.Write(&t, binary.BigEndian, uint64(r.TotalSamples))
	binary.Write(&t, binary.BigEndian, uint32(r.Key.EngineID))
	for _, pk := range r.BandPeaks {
		if math.IsNaN(pk) || math.IsInf(pk, 0) || pk < 0 {
			pk = 0
		} else if pk > 1 {
			pk = 1
		}
		// Engine keeps the band peaks as 32-bit floats and rounds what it is handed to one. Handing it the rounded
		// value makes the stored trackData the very bytes the service sent, so a takeover can be proven byte for byte.
		binary.Write(&t, binary.BigEndian, float64(float32(pk)))
	}
	rawTrack := enginedb.TrackDataPeaks(t.Bytes(), o.Bytes())
	// A silent track measures all-zero peaks, which Engine ignores, so TrackDataPeaks puts fallback peaks (defaults,
	// or the overview's band maxima) in their place. Those are float64 values too: round them to float32 the way
	// Engine does, so a silent track's stored trackData is also the very bytes the service sent.
	if len(rawTrack) >= 44 {
		for c := 0; c < 3; c++ {
			v := math.Float64frombits(binary.BigEndian.Uint64(rawTrack[20+8*c:]))
			binary.BigEndian.PutUint64(rawTrack[20+8*c:], math.Float64bits(float64(float32(v))))
		}
	}

	binary.Write(&b, binary.BigEndian, float64(r.SampleRate))
	binary.Write(&b, binary.BigEndian, float64(r.TotalSamples))
	b.WriteByte(1)
	for grid := 0; grid < 2; grid++ {
		binary.Write(&b, binary.BigEndian, uint64(len(r.Beatgrid)))
		for _, m := range r.Beatgrid {
			binary.Write(&b, binary.LittleEndian, m.SampleOffset)
			binary.Write(&b, binary.LittleEndian, m.BeatNumber)
			binary.Write(&b, binary.LittleEndian, m.NumBeats)
			binary.Write(&b, binary.LittleEndian, uint32(0))
		}
	}
	b.WriteByte(0)
	return rawTrack, o.Bytes(), b.Bytes()
}
