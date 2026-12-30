package dbhealer

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// A change that was cut off in the middle of a write leaves a song whose cues, beat grid or waveform cannot be unpacked any more, in a
// library SQLite calls sound. The verified copy of the library (.enginex-backup/db) still has that song as it was. What cannot be read
// is taken from it, value by value, for the same song at the same file: never a value that can be read, never the whole older library.
type rowCopy struct {
	mount  string
	opened bool
	copies []*sql.DB // the verified generations of this library, newest first
}

type rowCopyKey struct{}

var packedColumns = []string{"trackData", "beatData", "quickCues", "overviewWaveFormData"}

func withRowCopy(ctx context.Context, c *rowCopy) context.Context {
	return context.WithValue(ctx, rowCopyKey{}, c)
}

func rowCopyOf(ctx context.Context) *rowCopy {
	c, _ := ctx.Value(rowCopyKey{}).(*rowCopy)
	return c
}

func (c *rowCopy) close() {
	for _, db := range c.copies {
		_ = db.Close()
	}
	c.copies, c.opened = nil, false
}

// open opens the generations the first time a value is wanted: no insertion of a library in order reads them. They are not read
// whole first (the manifest's check sum): every value taken from one is checked by its own length and checksum, and a drive with a
// value that no copy has would pay for that reading at every insertion.
func (c *rowCopy) open(ctx context.Context, uuid string) {
	if c.opened {
		return
	}
	c.opened = true
	m, ok, err := loadSnapshotManifest(c.mount)
	if err != nil || !ok {
		return
	}
	seen := map[string]bool{}
	for _, meta := range []*dbSnapshotMeta{m.Current, m.Previous, m.Round, m.Populated} {
		if meta == nil || seen[meta.File] || meta.UUID != uuid || !validSnapshotMeta(meta) {
			continue
		}
		seen[meta.File] = true
		path := filepath.Join(snapshotDir(c.mount), meta.File)
		if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if db, err := openImmutableRO(ctx, path); err == nil {
			c.copies = append(c.copies, db)
		}
	}
}

// value is what the newest copy that can be read has in this column for the song with this number and this file.
func (c *rowCopy) value(ctx context.Context, uuid string, id int64, path, column string) ([]byte, bool) {
	c.open(ctx, uuid)
	for _, db := range c.copies {
		var b []byte
		err := db.QueryRowContext(ctx, "SELECT p."+column+" FROM PerformanceData p JOIN Track t ON t.id=p.trackId WHERE p.trackId=? AND t.path=?", id, path).Scan(&b)
		if err == nil && readable(b) {
			if len(b) > 8 && len(b) <= maxBlobSize {
				return b, true
			}
			return nil, false
		}
	}
	return nil, false
}

// readable says whether a packed value of PerformanceData can be unpacked at all, as far as Engine would: the zlib stream comes to its
// end with its checksum. A wrong length in front of it or bytes behind it are no reason to take another value in its place, and neither
// is a layout inside that this program does not know. Empty is readable: no value, or Qt's four zero bytes for an empty one. The saved
// loops are not packed, and nothing here says that one of them is damaged.
func readable(b []byte) bool {
	if len(b) == 0 || len(b) >= 4 && len(b) <= 8 && binary.BigEndian.Uint32(b) == 0 {
		return true
	}
	if len(b) < 5 || len(b) > maxBlobSize {
		return false
	}
	z, err := unpacker(bytes.NewReader(b[4:]))
	if err != nil {
		return false
	}
	defer unpackers.Put(z)
	n, err := io.Copy(io.Discard, io.LimitReader(z, maxBlobSize+1))
	return err == nil && n <= maxBlobSize
}

// restoreUnreadable puts back, from the verified copy, those of a song's values that cannot be unpacked. values points at what was
// read of the song, and holds the copy's value afterwards. It returns how many came back, and whether the waveform was one of them.
func restoreUnreadable(ctx context.Context, tx *sql.Tx, id int64, values map[string]*[]byte) (restored int, waveform bool, err error) {
	c := rowCopyOf(ctx)
	if c == nil {
		return 0, false, nil
	}
	var path, uuid string
	for _, column := range packedColumns {
		v := values[column]
		if v == nil || readable(*v) {
			continue
		}
		if path == "" {
			if err := tx.QueryRowContext(ctx, "SELECT t.path, i.uuid FROM Track t, Information i WHERE t.id=?", id).Scan(&path, &uuid); err != nil {
				return restored, waveform, nil // a row without its song: nothing to look up
			}
		}
		b, ok := c.value(ctx, uuid, id, path, column)
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE PerformanceData SET "+column+"=? WHERE trackId=?", b, id); err != nil {
			return restored, waveform, err
		}
		*v = b
		restored++
		waveform = waveform || column == "overviewWaveFormData"
	}
	return restored, waveform, nil
}

// restoreQueuedRows repairs packed values for tracks whose queued edits need to
// read them before applying. This runs while the live database is still open,
// so a torn row is restored from the verified copy before the queue consumes it.
func restoreQueuedRows(ctx context.Context, mount string, db *sql.DB) (restored, waveforms int, err error) {
	path := filepath.Join(mount, "Engine Library", "Database2", "enginex-pending.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, nil
	}
	var pending struct {
		HotCues []struct {
			TrackID int64 `json:"trackId"`
		} `json:"hotCues"`
		BeatGrids []struct {
			TrackID int64 `json:"trackId"`
		} `json:"beatGrids"`
		Traktor []struct {
			TrackID int64 `json:"trackId"`
		} `json:"traktor"`
	}
	if json.Unmarshal(b, &pending) != nil {
		return 0, 0, nil
	}
	seen := map[int64]bool{}
	var ids []int64
	add := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, e := range pending.HotCues {
		add(e.TrackID)
	}
	for _, e := range pending.BeatGrids {
		add(e.TrackID)
	}
	for _, e := range pending.Traktor {
		add(e.TrackID)
	}
	if len(ids) == 0 {
		return 0, 0, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		var trackData, beatData, quickCues, overview []byte
		err := tx.QueryRowContext(ctx, `SELECT trackData,beatData,quickCues,overviewWaveFormData FROM PerformanceData WHERE trackId=?`, id).Scan(&trackData, &beatData, &quickCues, &overview)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return restored, waveforms, err
		}
		n, wf, err := restoreUnreadable(ctx, tx, id, map[string]*[]byte{
			"trackData": &trackData, "beatData": &beatData, "quickCues": &quickCues, "overviewWaveFormData": &overview,
		})
		if err != nil {
			return restored, waveforms, err
		}
		restored += n
		if wf {
			waveforms++
		}
	}
	if restored == 0 {
		return 0, 0, nil
	}
	if err := tx.Commit(); err != nil {
		return restored, waveforms, err
	}
	return restored, waveforms, nil
}
