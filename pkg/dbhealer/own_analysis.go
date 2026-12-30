package dbhealer

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"math"
)

// Until 5.4.0.4 the player's Analyze Playlist and Analyze Folder, and every import of a file EngineX brought to the
// deck (streaming downloads, Wi-Fi Drop, cloud and NAS tracks), wrote the grid of EngineX's own DSP analyzer
// (pkg/analyzer) and the analyzed flag, also with Engine as the chosen analyzer. Engine never analyzes such a track
// again, so a wrong grid stayed for good. The mount pass gives those tracks back: the row returns to "not
// analyzed" and Engine analyzes it at its next load.
//
// ownDSPAnalysis recognizes the blobs of that writer, and nothing else:
//   - trackData and beatData were compressed by Go (goDeflated), where Engine and Engine Desktop use zlib. The overview
//     says nothing: Engine stores its own at the first load of the track and leaves the other two (sandbox, 5.4.0);
//   - beatData ends one byte after the second grid, where Engine writes nine, and its padding is zero;
//   - the grid is the one buildBeatgrid makes from the BPM: two markers, the first at beat -4 with beat 0 inside the
//     first beat period. BeatGridX starts a grid whose beat 0 lies after the start of the track at beat -5 or lower.
//
// Two more kinds of row came from imports only: a track without a tempo to find got a neutral 120 BPM grid with beat 0
// on the first sample, and enginedb.FixMP3Grids moved the grid of an MP3 from before 5.3.0.4 back by the encoder's
// delay, which can put beat 0 before the first sample. BeatGridX could make the second one's grid; the peaks of the
// repaired row tell them apart: they are enginedb.TrackDataPeaks' guess from the overview, not a measurement.
const ownBeatLen = 17 + 2*(8+2*24) + 1

func ownDSPAnalysis(track, beats []byte, bpm float64) bool {
	if !finite(bpm) || bpm <= 0 {
		return false
	}
	raw, err := DecodeQCompress(beats)
	if err != nil || len(raw) != ownBeatLen || raw[16] != 1 || raw[ownBeatLen-1] != 0 || !bytes.Equal(raw[17:73], raw[73:129]) {
		return false
	}
	rate, total := beFloat(raw[:8]), beFloat(raw[8:16])
	le32 := func(o int) uint32 { return binary.LittleEndian.Uint32(raw[o:]) }
	le64 := func(o int) int64 { return int64(binary.LittleEndian.Uint64(raw[o:])) }
	if binary.BigEndian.Uint64(raw[17:]) != 2 || le64(33) != -4 || le32(45) != 0 || le32(65) != 0 || le32(69) != 0 {
		return false
	}
	first, last, beat := leFloat(raw[25:33]), leFloat(raw[49:57]), le64(57)
	spb := 60 * rate / bpm
	zero := first + 4*spb // beat 0
	neutral := bpm == 120 && math.Abs(zero) < 1e-6
	inside := zero > 1e-3 && zero < spb-1e-3
	repaired := !neutral && zero <= 1e-3 && zero > -maxMP3Delay
	if !(finite(first) && finite(last) && finite(spb) && int64(int32(le32(41))) == beat+4 &&
		(neutral || inside || repaired) &&
		math.Abs(last-zero-float64(beat)*spb) < 1e-2 &&
		math.Abs(float64(beat)-(math.Ceil((total-zero)/spb)+1)) <= 1) {
		return false
	}
	rawTrack, err := DecodeQCompress(track)
	if err != nil || (len(rawTrack) != 44 && len(rawTrack) != 68) { // 44: written before 5.3.0.4
		return false
	}
	return goDeflated(beats) && goDeflated(track) && (!repaired || guessedPeaks(rawTrack))
}

// maxMP3Delay is more samples than FixMP3Grids ever subtracts: a frame, the longest encoder delay a LAME tag can hold
// and the decoder's own.
const maxMP3Delay = 1152 + 4095 + 529 + 1

// guessedPeaks reports whether raw 68-byte trackData carries the peaks enginedb.TrackDataPeaks takes from an overview's
// band maxima (a whole number of steps, 1 at most, or the default of an empty band) rather than measured ones.
func guessedPeaks(track []byte) bool {
	if len(track) != 68 {
		return false
	}
	for c, step := range [3]float64{0.0066, 0.0035, 0.0016} {
		v := beFloat(track[20+8*c:][:8])
		if n := math.Round(v / step); v != [3]float64{0.68, 0.40, 0.18}[c] && v != 1 && !(n >= 1 && n <= 255 && v == n*step) {
			return false
		}
	}
	return true
}

// goDeflated reports whether Go's compress/zlib made a qCompress blob of a few kilobytes: the first block does not
// carry the final bit. zlib writes so little data as one block, and that one is final. Go never marks a block with
// data final: it closes every stream with an empty one (stored up to Go 1.26, fixed Huffman since; both occur).
func goDeflated(b []byte) bool {
	return len(b) > 6 && b[6]&1 == 0
}

// padsUsed reports whether the DJ set a Hot Cue or moved the main cue; an unreadable blob counts as used.
func padsUsed(blob []byte) bool {
	if len(blob) == 0 {
		return false
	}
	raw, err := DecodeQCompress(blob)
	if err != nil || len(raw) < 8 {
		return true
	}
	o := 8
	for i := uint64(0); i < binary.BigEndian.Uint64(raw[:8]); i++ {
		if o >= len(raw) || o+1+int(raw[o])+12 > len(raw) {
			return true
		}
		o += 1 + int(raw[o])
		if beFloat(raw[o:o+8]) != -1 {
			return true
		}
		o += 12
	}
	return len(raw) != o+17 || raw[o+8] != 0 // the adjusted main cue
}

// loopsUsed reports whether a saved loop is set; an unreadable blob counts as used.
func loopsUsed(blob []byte) bool {
	if len(blob) == 0 {
		return false
	}
	if len(blob) < 8 {
		return true
	}
	o := 8
	for i := 0; i < int(blob[0]); i++ {
		if o >= len(blob) || o+1+int(blob[o])+22 > len(blob) {
			return true
		}
		o += 1 + int(blob[o])
		if blob[o+16] != 0 || blob[o+17] != 0 {
			return true
		}
		o += 22
	}
	return o != len(blob)
}

// mayBeOwnAnalysis says whether a grid is as long as those of our own analyzers.
func mayBeOwnAnalysis(beats []byte) bool {
	return len(beats) >= 4 && binary.BigEndian.Uint32(beats) == ownBeatLen
}

// notWorkedOn returns the tempo of each analyzed song from first to last whose row does not speak against giving its analysis back: it is
// not from rekordbox, its grid is not locked and no loop is played when it is loaded.
func notWorkedOn(ctx context.Context, tx *sql.Tx, first, last int64) (map[int64]float64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.bpmAnalyzed FROM Track t JOIN PerformanceData p ON p.trackId=t.id
 WHERE t.id>=? AND t.id<=? AND t.isAnalyzed=1 AND COALESCE(t.pdbImportKey,0)<=0 AND COALESCE(t.isBeatGridLocked,0)=0
   AND p.thirdPartySourceId IS NULL AND COALESCE(p.activeOnLoadLoops,0)=0`, first, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	free := map[int64]float64{}
	for rows.Next() {
		var id int64
		var bpm sql.NullFloat64
		if err := rows.Scan(&id, &bpm); err != nil {
			return nil, err
		}
		free[id] = bpm.Float64
	}
	return free, rows.Err()
}

// giveBackOwnAnalysis returns one track to "not analyzed" (Engine's own reset: isAnalyzed=0, bpmAnalyzed=NULL, no
// blobs) when its analysis is ours and the DJ has not worked on it. Rekordbox tracks, locked grids, cues and loops are
// left alone. The key goes too when it is the one we wrote: -1 is Engine's own value for a track it has not analyzed, and
// with NULL it would not store the key again if it finds key 0.
// free holds what notWorkedOn says about the songs of this page.
func giveBackOwnAnalysis(ctx context.Context, tx *sql.Tx, id int64, track, beats, cues, loops []byte, free map[int64]float64) (bool, error) {
	bpm, ok := free[id]
	if !ok || !mayBeOwnAnalysis(beats) || padsUsed(cues) || loopsUsed(loops) || !ownDSPAnalysis(track, beats, bpm) {
		return false, nil
	}
	raw, _ := DecodeQCompress(track)
	key := int64(int32(binary.BigEndian.Uint32(raw[16:20])))
	if _, err := tx.ExecContext(ctx, `UPDATE Track SET isAnalyzed=0,bpmAnalyzed=NULL,bpm=NULL,key=CASE WHEN key IS NULL OR key=? THEN -1 ELSE key END WHERE id=?`, key, id); err != nil {
		return false, err
	}
	_, err := tx.ExecContext(ctx, `UPDATE PerformanceData SET trackData=NULL,overviewWaveFormData=NULL,beatData=NULL WHERE trackId=?`, id)
	return err == nil, err
}
