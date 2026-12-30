package dbhealer

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// songsOf says in which library the songs of a history are looked for, and how.
type songsOf struct {
	library string
	// Engine's own library of streamed songs (stm.db). The history of a song that is played from there names itself as its origin, so the song is known
	// by its address, streaming://TIDAL/Track/<number>, which is the same song for good.
	streamed bool
	// The internal libraries, before Engine starts: nothing has looked at them yet. What a power cut has left half done in the library is finished first,
	// and a history that is to be written is checked before that is kept.
	internal bool
}

// analysedRow: Engine 5.4.0 stores a song's whole analysis and now and then never marks the row as analysed (3 of 50 loads, shadowUnmarkedAfter in
// pkg/webui); rows of its library of streamed songs were seen without the mark, too. Such a row counts when all of the analysis is in it. While Engine
// works, or when it was stopped at it, the row has a grid and no tempo, or a tempo of 120, and its overview is empty or ends in the middle: wholeOverview.
const analysedRow = `(t.isAnalyzed=1 OR t.bpmAnalyzed>0 AND length(p.trackData)>4 AND length(p.beatData)>4)`

func isPlaceholderOverview(raw []byte) bool {
	if len(raw) != 3099 || binary.BigEndian.Uint64(raw[:8]) != 1024 || binary.BigEndian.Uint64(raw[8:16]) != 1024 {
		return false
	}
	for _, b := range raw[24:] {
		if b != 1 {
			return false
		}
	}
	return true
}

func wholeOverview(blob []byte) bool {
	raw, err := DecodeQCompress(blob)
	return err == nil && validOverview(raw) && !isPlaceholderOverview(raw)
}

// healHistoryAnalysis gives the songs of the history the analysis that the library has of them. After thirty seconds of a song Engine copies its row
// into the history, as it is at that moment, and never looks at the copy again. A song whose analysis was not finished by then (one that comes in
// slowly while it plays, or a long one that nobody has analysed) stands in the history without BPM, key, beat grid and waveform from then on, while
// the library has them all.
//
// Only what an analysis writes is copied, and only from the row that the history's own row says it is a copy of, for the same file: cues, loops, and
// what the DJ has changed since stay as they were on that evening. The row keeps the time of its last edit (healStars says why). Without such a song
// in the history the library is not opened.
func healHistoryAnalysis(ctx context.Context, history *sql.DB, from songsOf) (done int, err error) {
	for table, want := range map[string][]string{
		"Track":           {"isanalyzed", "bpmanalyzed", "key", "length", "path", "uri", "origintrackid", "origindatabaseuuid", "lastedittime"},
		"PerformanceData": {"trackid", "trackdata", "overviewwaveformdata", "beatdata"},
	} {
		cols, err := columns(ctx, history, table)
		if err != nil {
			return 0, err
		}
		for _, name := range want {
			if cols[name] == "" {
				return 0, nil // another version's history
			}
		}
	}
	type copied struct {
		id, origin int64
		uuid       string
		edited     sql.NullInt64
	}
	var bare []copied
	rows, err := history.QueryContext(ctx, "SELECT id,originTrackId,originDatabaseUuid,lastEditTime FROM main.Track WHERE IFNULL(isAnalyzed,0)=0 AND IFNULL(originTrackId,0)<>0 AND IFNULL(originDatabaseUuid,'')<>''")
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var c copied
		if err = rows.Scan(&c.id, &c.origin, &c.uuid, &c.edited); err != nil {
			break
		}
		bare = append(bare, c)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil || len(bare) == 0 {
		return 0, err
	}
	busyMS, err := effectiveBusyTimeoutMS(ctx)
	if err != nil {
		return 0, err
	}
	songs, err := openDatabaseWithOptions(ctx, from.library, !from.internal, false, busyMS)
	if err != nil {
		return 0, err
	}
	defer songs.Close()
	tx, err := history.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	same := "t.originTrackId=? AND t.originDatabaseUuid=?"
	if from.streamed {
		same = "t.uri LIKE 'streaming://%'"
	}
	for _, c := range bare {
		var length sql.NullInt64
		var path, uri sql.NullString
		if err = tx.QueryRowContext(ctx, "SELECT length,path,uri FROM main.Track WHERE id=?", c.id).Scan(&length, &path, &uri); err != nil {
			return 0, err
		}
		known := []any{c.origin, c.uuid, length, path, uri}
		if from.streamed {
			known = known[2:]
		}
		var bpm sql.NullFloat64
		var key sql.NullInt64
		var marked bool
		var track, overview, beats []byte
		err = songs.QueryRowContext(ctx, `SELECT IFNULL(t.isAnalyzed,0)=1,t.bpmAnalyzed,t.key,p.trackData,p.overviewWaveFormData,p.beatData FROM main.Track t JOIN main.PerformanceData p ON p.trackId=t.id
			WHERE `+same+` AND `+analysedRow+` AND t.length IS ? AND t.path IS ? AND t.uri IS ?
			AND length(p.trackData)>0 AND length(p.beatData)>0`, known...).Scan(&marked, &bpm, &key, &track, &overview, &beats)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !marked && !wholeOverview(overview) {
			continue // the library has no analysis of it either, or has another song in that place
		}
		if err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE main.PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=? WHERE trackId=?", track, overview, beats, c.id); err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE main.Track SET bpmAnalyzed=?,key=?,isAnalyzed=1 WHERE id=?", bpm, key, c.id); err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE main.Track SET lastEditTime=? WHERE id=?", c.edited, c.id); err != nil { // Engine's triggers have set it to now
			return 0, err
		}
		done++
	}
	if done == 0 {
		return 0, nil
	}
	if from.internal {
		var said string
		if err = tx.QueryRowContext(ctx, "PRAGMA main.quick_check(1)").Scan(&said); err == nil && said != "ok" {
			err = fmt.Errorf("the history failed its check: %s", said)
		}
		if err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return done, nil
}

// HealInternalHistory is that step for the history in the unit's own memory, which no mount repair sees: Engine writes it there when no drive is in, as
// for a DJ who plays streamed songs only. Engine must not run.
func HealInternalHistory(ctx context.Context, root string) (done int, err error) {
	dir := filepath.Join(root, "Engine Library", "Database2")
	history, err := OpenContext(ctx, filepath.Join(dir, "hm.db"), false)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer history.Close()
	if err := validateHistorySchema(ctx, history); err != nil {
		return 0, err
	}
	for _, from := range []songsOf{{library: "stm.db", streamed: true, internal: true}, {library: "m.db", internal: true}} {
		from.library = filepath.Join(dir, from.library)
		if _, e := os.Stat(from.library); errors.Is(e, fs.ErrNotExist) {
			continue
		}
		n, e := healHistoryAnalysis(ctx, history, from)
		done, err = done+n, errors.Join(err, e)
	}
	return done, err
}
