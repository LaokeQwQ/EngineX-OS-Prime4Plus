package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
)

// ImportRow is a row's performance data as it is now, and the Track fields write-back keeps its
// note by: what the bridge reads, inside one transaction, before it gives a row back its import
// stub (#318).
type ImportRow struct {
	Untouched             bool // trackData, beatData and overviewWaveFormData are NULL (the UI hook's SC_RBS_UNTOUCHED)
	Beats, QuickCues      []byte
	Loops                 []byte
	ActiveLoops           int64
	LastEditTime          int64
	Genre, Comment, Label string
}

// LeftWithoutCues reports that the row is as Engine stores a track it had read without cues and nobody has worked on: no
// hot cue, no loop, no loop active on load, the main cue where the import or Engine put it, and the grid not moved.
func (r ImportRow) LeftWithoutCues() bool {
	if r.ActiveLoops != 0 || !loopsAreCompletelyEmpty(r.Loops) {
		return false
	}
	if len(r.QuickCues) > 0 {
		slots, trailer, ok := cueSlots(r.QuickCues)
		if !ok || len(trailer) != 17 || trailer[8] != 0 && !bytes.Equal(trailer[:8], trailer[9:]) {
			return false
		}
		for _, s := range slots {
			if len(s) != 1+12 || s[0] != 0 || cuePos(s) >= 0 {
				return false
			}
		}
	}
	if len(r.Beats) == 0 {
		return true
	}
	raw, err := QUncompress(r.Beats, 8<<20)
	if err != nil {
		return false
	}
	def, adj, ok := beatGrids(raw)
	return ok && bytes.Equal(def, adj)
}

// ImportRow reads the row of track id in the batch's transaction. ok is false when the library has
// no such track.
func (b *Batch) ImportRow(ctx context.Context, id int64) (row ImportRow, ok bool, err error) {
	var untouched int
	err = b.tx.QueryRowContext(ctx, `SELECT
		(p.trackData IS NULL AND p.beatData IS NULL AND p.overviewWaveFormData IS NULL),
		p.beatData, p.quickCues, p.loops, COALESCE(p.activeOnLoadLoops, 0),
		COALESCE(t.lastEditTime, 0), COALESCE(t.genre, ''), COALESCE(t.comment, ''), COALESCE(t.label, '')
		FROM Track t JOIN PerformanceData p ON p.trackId = t.id WHERE t.id = ?`, id).Scan(
		&untouched, &row.Beats, &row.QuickCues, &row.Loops, &row.ActiveLoops,
		&row.LastEditTime, &row.Genre, &row.Comment, &row.Label)
	if errors.Is(err, sql.ErrNoRows) {
		return ImportRow{}, false, nil
	}
	if err != nil {
		return ImportRow{}, false, err
	}
	row.Untouched = untouched != 0
	return row, true, nil
}
