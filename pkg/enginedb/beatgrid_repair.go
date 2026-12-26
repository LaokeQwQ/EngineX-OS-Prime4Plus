package enginedb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
)

// Beatgrid repair (AI Beatgrid Engine, pkg/beatgrid): replace only the ADJUSTED grid of one track.
// The default grid stays byte-identical, so Engine's own grid reset brings the original back.
// Refused: locked grids, grids the DJ already edited (adjusted != default), rows whose beatData
// changed since it was audited, libraries Engine has open. Cues and loops are never touched.

var (
	ErrGridLocked     = errors.New("beatgrid is locked")
	ErrGridEdited     = errors.New("beatgrid was edited on the deck")
	ErrGridChanged    = errors.New("beatgrid changed since it was audited")
	ErrGridUnreadable = errors.New("beatgrid cannot be parsed")
	ErrGridAnchors    = errors.New("beatgrid repair: invalid anchors")
	// ErrGridImported: rekordbox / bridge rows carry the DJ's rekordbox grid and are never repaired
	// (a differing adjusted grid would also read as a deck edit to the write-back, pkg/bridge).
	ErrGridImported = errors.New("beatgrid comes from rekordbox")
)

// GridAnchor is one beatgrid anchor in samples of the track's own sample rate.
type GridAnchor struct {
	SamplePos float64
	Beat      int64
}

// BeatgridRepair describes one repair.
type BeatgridRepair struct {
	TrackID int64
	// Audited is the beatData blob the audit read; the write happens only if the row still holds it.
	Audited []byte
	Anchors []GridAnchor
}

// BeatgridRepairBackupSuffix names the m.db snapshot taken before the first repair on a drive.
const BeatgridRepairBackupSuffix = ".bak.beatgrid"

// encodeAdjustedGrid rebuilds uncompressed beatData with grids[1] replaced.
func encodeAdjustedGrid(raw []byte, anchors []GridAnchor) ([]byte, error) {
	def, adj, ok := beatGrids(raw)
	if !ok || len(raw) < 17 {
		return nil, ErrGridUnreadable
	}
	if !bytes.Equal(def, adj) {
		return nil, ErrGridEdited
	}
	if len(anchors) < 2 || len(anchors) > 1<<16 {
		return nil, fmt.Errorf("%w: %d anchors", ErrGridAnchors, len(anchors))
	}
	for i, a := range anchors {
		if math.IsNaN(a.SamplePos) || math.IsInf(a.SamplePos, 0) {
			return nil, fmt.Errorf("%w: non-finite", ErrGridAnchors)
		}
		if i > 0 && (!(a.SamplePos > anchors[i-1].SamplePos) || a.Beat <= anchors[i-1].Beat) {
			return nil, fmt.Errorf("%w: not increasing", ErrGridAnchors)
		}
	}
	var b bytes.Buffer
	b.Write(raw[:17])
	b.Write(def)
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(anchors)))
	b.Write(n[:])
	for i, a := range anchors {
		var m [24]byte
		binary.LittleEndian.PutUint64(m[0:], math.Float64bits(a.SamplePos))
		binary.LittleEndian.PutUint64(m[8:], uint64(a.Beat))
		next := uint32(0)
		if i+1 < len(anchors) {
			next = uint32(anchors[i+1].Beat - a.Beat)
		}
		binary.LittleEndian.PutUint32(m[16:], next)
		b.Write(m[:])
	}
	end := 17 + len(def) + len(adj)
	b.Write(raw[end:]) // anything Engine stores after the grids stays as it was
	return b.Bytes(), nil
}

// RepairBeatgrid applies one repair to the library on root and returns the backup path.
func RepairBeatgrid(ctx context.Context, root string, rep BeatgridRepair) (string, error) {
	dbPath := filepath.Join(root, "Engine Library", "Database2", "m.db")
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-journal", dbPath + "-shm", dbPath + BeatgridRepairBackupSuffix} {
		if err := safeFile(p); err != nil {
			return "", err
		}
	}
	if _, err := os.Stat(dbPath); err != nil {
		return "", err
	}
	ctx, release, err := HoldForEdit(ctx, root)
	if err != nil {
		return "", err
	}
	defer release()
	if LibraryInUse(root) {
		return "", ErrLibraryInUse
	}
	db, err := OpenLibraryRW(ctx, root, "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var major, minor, patch int
	if err := db.QueryRowContext(ctx, `SELECT schemaVersionMajor,schemaVersionMinor,schemaVersionPatch FROM Information LIMIT 1`).Scan(&major, &minor, &patch); err != nil || !SupportedSchema(major, minor, patch) {
		return "", fmt.Errorf("beatgrid repair: unsupported library schema")
	}
	var blob []byte
	if err := db.QueryRowContext(ctx, `SELECT beatData FROM PerformanceData WHERE trackId=?`, rep.TrackID).Scan(&blob); err != nil {
		return "", err
	}
	if !bytes.Equal(blob, rep.Audited) {
		return "", ErrGridChanged
	}
	if TraktorGridImported(root, rep.TrackID, blob) {
		return "", ErrGridImported // the grid a Traktor import wrote (#505) is the DJ's
	}
	// The first repair on a drive keeps a full snapshot; later ones rely on the untouched default grid.
	backup, err := beatgridBackup(ctx, db, dbPath)
	if err != nil {
		return "", err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return backup, err
	}
	defer tx.Rollback()
	newBlob, err := repairBeatgridTx(ctx, tx, rep.TrackID, func(b []byte) bool { return bytes.Equal(b, rep.Audited) }, rep.Anchors)
	if err != nil {
		return backup, err
	}
	if err := tx.Commit(); err != nil {
		return backup, err
	}
	var got []byte
	if err := db.QueryRowContext(ctx, `SELECT beatData FROM PerformanceData WHERE trackId=?`, rep.TrackID).Scan(&got); err != nil || !bytes.Equal(got, newBlob) {
		return backup, errors.New("beatgrid repair: read-back mismatch")
	}
	return backup, nil
}

// BeatgridRow is what the beatgrid audit needs from one library row (read-only).
type BeatgridRow struct {
	TrackID   int64
	AudioPath string // resolved, inside the drive
	FileType  string
	BeatData  []byte // as stored (compressed); pass back as BeatgridRepair.Audited
	// SampleRate and Default/Adjusted anchors are parsed from BeatData (empty if unparsable).
	SampleRate        float64
	Default, Adjusted []GridAnchor
	Locked            bool
	Imported          bool // rekordbox / bridge row
	Edited            bool // adjusted grid differs from the default grid
}

func parseAnchors(g []byte) []GridAnchor {
	if len(g) < 8 {
		return nil
	}
	n := int(big.Uint64(g))
	out := make([]GridAnchor, 0, n)
	for i := 0; i < n && 8+24*(i+1) <= len(g); i++ {
		m := g[8+24*i:]
		out = append(out, GridAnchor{SamplePos: math.Float64frombits(little.Uint64(m)), Beat: int64(little.Uint64(m[8:]))})
	}
	return out
}

// ReadBeatgridRow reads one track's grid and audio path without writing anything.
func ReadBeatgridRow(ctx context.Context, root string, trackID int64) (BeatgridRow, error) {
	r := BeatgridRow{TrackID: trackID}
	dbPath := filepath.Join(root, "Engine Library", "Database2", "m.db")
	if err := safeFile(dbPath); err != nil {
		return r, err
	}
	dsn := (&url.URL{Scheme: "file", Path: dbPath}).String() + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(2000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return r, err
	}
	defer db.Close()
	var path string
	var pdbKey, thirdParty int64
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(t.path,''), COALESCE(t.fileType,''), p.beatData, COALESCE(t.isBeatGridLocked,0), COALESCE(t.pdbImportKey,0), COALESCE(p.thirdPartySourceId,0) FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, trackID).
		Scan(&path, &r.FileType, &r.BeatData, &r.Locked, &pdbKey, &thirdParty); err != nil {
		return r, err
	}
	r.Imported = pdbKey != 0 || thirdParty != 0
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return r, err
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}
	if r.AudioPath, err = resolveTrackAudioPath(rootAbs, rootReal, path); err != nil {
		return r, err
	}
	if len(r.BeatData) > 0 {
		if raw, err := QUncompress(r.BeatData, 8<<20); err == nil && len(raw) >= 17 {
			if def, adj, ok := beatGrids(raw); ok {
				r.SampleRate = math.Float64frombits(big.Uint64(raw[0:8]))
				r.Default, r.Adjusted = parseAnchors(def), parseAnchors(adj)
				r.Edited = !bytes.Equal(def, adj)
			}
		}
	}
	return r, nil
}

func beatgridBackup(ctx context.Context, db *sql.DB, dbPath string) (string, error) {
	backup := dbPath + BeatgridRepairBackupSuffix
	if _, err := os.Lstat(backup); errors.Is(err, os.ErrNotExist) {
		if err := vacuumInto(ctx, db, backup); err != nil {
			return "", fmt.Errorf("beatgrid repair: backup: %w", err)
		}
	}
	return backup, nil
}

// repairBeatgridTx replaces the adjusted grid of one row inside tx when audited(beatData) holds and the
// row may be repaired; it returns the new blob.
func repairBeatgridTx(ctx context.Context, tx sqlExecQuerier, trackID int64, audited func([]byte) bool, anchors []GridAnchor) ([]byte, error) {
	var blob []byte
	var locked bool
	var pdbKey, thirdParty int64
	if err := tx.QueryRowContext(ctx, `SELECT p.beatData, COALESCE(t.isBeatGridLocked,0), COALESCE(t.pdbImportKey,0), COALESCE(p.thirdPartySourceId,0) FROM PerformanceData p JOIN Track t ON t.id=p.trackId WHERE p.trackId=?`, trackID).Scan(&blob, &locked, &pdbKey, &thirdParty); err != nil {
		return nil, err
	}
	if locked {
		return nil, ErrGridLocked
	}
	if pdbKey != 0 || thirdParty != 0 {
		return nil, ErrGridImported
	}
	if !audited(blob) {
		return nil, ErrGridChanged
	}
	raw, err := QUncompress(blob, 8<<20)
	if err != nil {
		return nil, ErrGridUnreadable
	}
	newRaw, err := encodeAdjustedGrid(raw, anchors)
	if err != nil {
		return nil, err
	}
	newBlob, err := QCompress(newRaw)
	if err != nil {
		return nil, err
	}
	if back, err := QUncompress(newBlob, 8<<20); err != nil || !bytes.Equal(back, newRaw) {
		return nil, errors.New("beatgrid repair: compressed blob does not round-trip")
	}
	res, err := tx.ExecContext(ctx, `UPDATE PerformanceData SET beatData=? WHERE trackId=? AND beatData=?`, newBlob, trackID, blob)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, ErrGridChanged
	}
	return newBlob, nil
}

// PendingBeatgrid is a repair queued while Engine had the library open (Pending.BeatGrids). It applies
// at the next mount only if the row still holds the grid whose SHA-256 was audited.
type PendingBeatgrid struct {
	TrackID       int64        `json:"trackId"`
	AuditedSHA256 string       `json:"auditedSha256"`
	Anchors       []GridAnchor `json:"anchors"`
}

// BeatDataSHA256 names a stored beatData blob for PendingBeatgrid.
func BeatDataSHA256(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// QueueBeatgridRepair queues a repair in the drive's pending edits (one per track; newer replaces older).
func QueueBeatgridRepair(ctx context.Context, root string, audited []byte, trackID int64, anchors []GridAnchor) error {
	return QueuePending(ctx, root, func(p *Pending) {
		out := p.BeatGrids[:0]
		for _, e := range p.BeatGrids {
			if e.TrackID != trackID {
				out = append(out, e)
			}
		}
		p.BeatGrids = append(out, PendingBeatgrid{TrackID: trackID, AuditedSHA256: BeatDataSHA256(audited), Anchors: anchors})
	})
}
