package webui

// #470, after the first carry: the streamed song's row and its copy's row each keep their own, and the DJ works on whichever the deck
// loads: the copy while the song has Stems, the streamed row once they are deleted. Noted for each pair is what both rows held when they
// were last alike. A row that holds something else since is the one the DJ worked on:
//
//   - only the row the song leaves has changed: its work goes over (at stems/local to the copy, at a deleted copy to the streamed row);
//   - only the other one, or both: nothing is touched.
//
// What the DJ can prepare is compared (hot cues, saved loops, the cue point, a corrected grid), not the rows: Engine writes a row at every
// load, and an analysis of its own is nobody's work. Engine's analysis can also set a corrected grid back to its own seconds after a load,
// so a grid that is Engine's own never counts as a change and never replaces a corrected one.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var stemsPairsDir = "/data/enginex/state/stems-pairs" // one note per copy, named as its statements are

const stemsPairTTL = 366 * 24 * time.Hour // a pair nobody loaded for that long is forgotten, the drive it was on perhaps long gone

// Both sides keep their own positions, including any offset between the files.
// A changed pad says nothing about the cue point, the grid or the other pads.
type stemsWork struct {
	Hot, Loops [8]string
	Cue, Grid  string
	Active     float64
	Unreadable bool
}

type stemsSides struct {
	Stream stemsWork `json:"stream"`
	Copy   stemsWork `json:"copy"`
}

type stemsPair struct {
	UUID     string `json:"uuid"` // the streamed row: its library, number and path
	ID       int64  `json:"id"`
	Path     string `json:"path"`
	CopyUUID string `json:"copyUuid"`
	CopyID   int64  `json:"copyId"`
	// Shift counts samples and is valid only for this stream analysis and copy.
	Shift         int64  `json:"shift"`
	SoundKey      string `json:"soundKey,omitempty"`
	AnalysisTrack string `json:"analysisTrack,omitempty"`
	AnalysisBeat  string `json:"analysisBeat,omitempty"`
	// Base is what the rows held when last alike; Next what they will hold once the statements that wait for To have run.
	Base stemsSides  `json:"base"`
	Next *stemsSides `json:"next,omitempty"`
	To   string      `json:"to,omitempty"` // "copy" or "stream"
}

func prepDigest(r perfRow) (work stemsWork) {
	cues, errC := decodeQuickCues(r.cues)
	loops, errL := decodeSavedLoops(r.loops)
	if errC != nil || errL != nil {
		return stemsWork{Unreadable: true}
	}
	digest := func(text string) string {
		sum := sha1.Sum([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	for i, c := range cues.slots {
		if c.pos != -1 {
			work.Hot[i] = digest(fmt.Sprintf("%g %q %x", c.pos, c.name, c.color))
		}
	}
	for i, x := range loops {
		if x.hasStart || x.hasEnd {
			work.Loops[i] = digest(fmt.Sprintf("%v %g %v %g %q %x", x.hasStart, x.start, x.hasEnd, x.end, x.name, x.color))
			work.Active = r.activeLoops.Float64
		}
	}
	if cues.cueSet {
		work.Cue = fmt.Sprint(cues.cue)
	}
	if grid, err := decodeBeatData(r.beat); err == nil && grid.corrected() {
		work.Grid = digest(string(grid.dj))
	}
	return work
}

func workChanged(now, was stemsWork) bool {
	if now.Grid == "" { // Engine can put its own analysis back after the load.
		now.Grid = was.Grid
	}
	return now != was
}

func (p *stemsPair) sameRow(mine *perfRow) bool {
	return mine != nil && mine.uuid != "" && mine.id > 0 && p.CopyUUID == mine.uuid && p.CopyID == mine.id
}

func (p *stemsPair) remember(mine *perfRow) {
	if mine != nil {
		p.CopyUUID, p.CopyID = mine.uuid, mine.id
	}
}

func analysisDigest(data []byte) string {
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:])
}

func (p *stemsPair) rememberAnalysis(mine *perfRow) {
	if mine == nil {
		return
	}
	p.AnalysisTrack, p.AnalysisBeat = analysisDigest(mine.track), analysisDigest(mine.beat)
}

func (p *stemsPair) analysisChanged(mine *perfRow) bool {
	return mine != nil && p.AnalysisTrack != "" && (p.AnalysisTrack != analysisDigest(mine.track) || p.AnalysisBeat != analysisDigest(mine.beat))
}

func analysed(r *perfRow) bool { return r != nil && len(r.track) > 0 && len(r.beat) > 0 }

func firstAnalysed(rows []perfRow) *perfRow {
	for i := range rows {
		if analysed(&rows[i]) {
			return &rows[i]
		}
	}
	return nil
}

func lastEdited(rows []perfRow) *perfRow {
	var best *perfRow
	for i := range rows {
		if best == nil || analysed(&rows[i]) && !analysed(best) || analysed(&rows[i]) == analysed(best) && rows[i].edit > best.edit {
			best = &rows[i]
		}
	}
	return best
}

// row is the noted streamed row among rows, nil when its library is not there.
func (p *stemsPair) row(rows []perfRow) *perfRow {
	for i := range rows {
		if r := &rows[i]; r.uuid == p.UUID && r.id == p.ID && r.path == p.Path {
			return r
		}
	}
	return nil
}

// settle moves the note on once the statements it speaks of have run: the hook noted the row it filled, or the row already holds it.
func (p *stemsPair) settle(copyPath string, stream, mine *perfRow) {
	if p.Next == nil {
		return
	}
	dest, keys, want := mine, stemsCarryKeys(copyPath), p.Next.Copy
	if p.To == "stream" {
		dest, keys, want = stream, []string{stemsCarryStreamKey(p.UUID, p.Path)}, p.Next.Stream
	}
	if dest == nil {
		return
	}
	was := p.Base.Copy
	if p.To == "stream" {
		was = p.Base.Stream
	}
	// The hook notes a row before Engine has closed its own transaction. A row that still holds what it held before was taken back with it,
	// and one that cannot be read says nothing.
	held := prepDigest(*dest)
	if held == want || !held.Unreadable && stemsMarked(keys, *dest) && held != (stemsWork{}) && held != was {
		p.remember(mine)
		p.Base, p.Next, p.To = *p.Next, nil, ""
	}
}

// A fresh analysis can clear a whole bank. Start that bank over, so that
// setting the next pad cannot turn the missing ones into deletions either.
func (p *stemsPair) freshBanks(held stemsWork, fresh bool) {
	if held.Unreadable { // nobody knows what is in it: no sign of a cleared bank
		return
	}
	if fresh || held.Hot == [8]string{} {
		p.Base.Copy.Hot = [8]string{}
	}
	if fresh || held.Loops == [8]string{} {
		p.Base.Copy.Loops, p.Base.Copy.Active = [8]string{}, 0
	}
}

func (p *stemsPair) compared(source perfRow, copyPath string, shift int64) {
	p.Shift, p.SoundKey = shift, stemsPairKey(source, copyPath)
}

func loadStemsPair(copyPath string) *stemsPair {
	for _, key := range stemsCarryKeys(copyPath) {
		b, err := os.ReadFile(filepath.Join(stemsPairsDir, key))
		if err != nil {
			continue
		}
		var p stemsPair
		if json.Unmarshal(b, &p) == nil && p.Path != "" {
			return &p
		}
	}
	return nil
}

func saveStemsPair(copyPath string, p *stemsPair) error {
	if err := os.MkdirAll(stemsPairsDir, 0o700); err != nil {
		return err
	}
	old, _ := os.ReadDir(stemsPairsDir)
	for _, f := range old {
		if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > stemsPairTTL {
			os.Remove(filepath.Join(stemsPairsDir, f.Name()))
		}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	for _, key := range stemsCarryKeys(copyPath) {
		if err := writeAtomicTemp(stemsPairsDir, ".pair-*", filepath.Join(stemsPairsDir, key), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Only fields changed on the departing row follow the song. An empty bank can
// also mean a fresh analysis. It never clears a bank on the streamed row.
func stemsReplaceSQL(src, dst perfRow, shift int64, was stemsWork, toCopy bool) (statements string, after perfRow, what string, err error) {
	from, errC := decodeQuickCues(src.cues)
	loops, errL := decodeSavedLoops(src.loops)
	grid, errB := decodeBeatData(src.beat)
	to, errD := decodeQuickCues(dst.cues)
	moved, errM := decodeSavedLoops(dst.loops)
	if err := errors.Join(errC, errL, errB, errD, errM); err != nil {
		return "", dst, "", err
	}
	rate, _, valid := trackLength(src.track)
	other, samples, ok := trackLength(dst.track)
	if !ok || !valid || rate != other || was.Unreadable {
		return "", dst, "", errBlob
	}
	by, length := float64(shift), float64(samples)
	inside := func(p float64) bool { return p >= 0 && p <= length }
	now := prepDigest(src)
	// Nothing has gone over yet: a first transfer that Engine took back is made again. As there, the cue point and the grid that the DJ
	// has set on the copy itself stay.
	first, ownGrid := toCopy && was == (stemsWork{}), prepDigest(dst).Grid != ""
	after = dst
	var set, parts []string
	hot := 0
	for i, c := range from.slots {
		if now.Hot[i] == was.Hot[i] {
			continue
		}
		if c.pos != -1 {
			c.pos += by
			if shift != 0 && !inside(c.pos) {
				return "", dst, "", fmt.Errorf("hot cue %d would fall outside the other file", i+1)
			}
		}
		to.slots[i] = c
		hot++
	}
	if hot > 0 {
		parts = append(parts, strconv.Itoa(hot)+" hot cues")
	}
	if from.cueSet && now.Cue != was.Cue && !(first && to.cueSet) {
		to.cue, to.cueSet = min(max(from.cue+by, 0), length), true
		parts = append(parts, "the cue point")
	}
	if len(parts) > 0 {
		if after.cues, err = to.encode(); err != nil {
			return "", dst, "", err
		}
		set = append(set, "quickCues="+sqlBlob(after.cues))
	}
	changed := 0
	for i := range now.Loops {
		if now.Loops[i] == was.Loops[i] {
			continue
		}
		x := savedLoop{start: -1, end: -1}
		if i < len(loops) {
			x = loops[i]
		}
		if x.hasStart {
			x.start += by
		}
		if x.hasEnd {
			x.end += by
		}
		if shift != 0 && (x.hasStart && !inside(x.start) || x.hasEnd && !inside(x.end)) {
			return "", dst, "", fmt.Errorf("saved loop %d would fall outside the other file", i+1)
		}
		for len(moved) < 8 {
			moved = append(moved, savedLoop{start: -1, end: -1})
		}
		moved[i] = x
		changed++
	}
	if changed > 0 {
		after.loops = moved.encode()
		set = append(set, "loops="+sqlBlob(after.loops))
		parts = append(parts, strconv.Itoa(changed)+" saved loops")
	}
	guard := " AND trackData IS " + sqlBlob(dst.track)
	if now.Active != was.Active {
		after.activeLoops = src.activeLoops
		set = append(set, "activeOnLoadLoops="+sqlNumber(src.activeLoops))
		guard += " AND activeOnLoadLoops IS " + sqlNumber(dst.activeLoops)
		parts = append(parts, "loops on load")
	}
	// Restore the stream's correction when Engine analysed the copy again.
	regrid := grid.corrected() && (now.Grid != was.Grid || toCopy && !ownGrid) && !(first && ownGrid)
	if regrid {
		if after.beat, err = grid.moved(by, length); err != nil {
			return "", dst, "", err
		}
		set = append(set, "beatData="+sqlBlob(after.beat))
		guard += " AND beatData IS " + sqlBlob(dst.beat)
		parts = append(parts, "the beat grid")
	}
	if len(set) == 0 || prepDigest(after) == prepDigest(dst) {
		return "", dst, "", nil
	}
	var out strings.Builder
	fmt.Fprintf(&out, "UPDATE PerformanceData SET %s WHERE trackId=@ID AND trackId=%d AND (SELECT uuid FROM Information)=%s AND quickCues IS %s AND loops IS %s%s;\n",
		strings.Join(set, ", "), dst.id, sqlText(dst.uuid), sqlBlob(dst.cues), sqlBlob(dst.loops), guard)
	if regrid {
		fmt.Fprintf(&out, "UPDATE Track SET bpm=%s, bpmAnalyzed=%s WHERE id=@ID AND changes()>0;\n", sqlNumber(src.bpm), sqlNumber(src.bpmAnalyzed))
	}
	return out.String(), after, strings.Join(parts, ", "), nil
}

// --- back to the streamed row --------------------------------------------------------------------------------------------

// carryBackLater is carryBack on its own: a deck's report of a deletion does not wait for two libraries and perhaps a comparison.
func (s *Server) carryBackLater(copyPath string) {
	e := &s.stemsEar
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case <-s.closed:
		return
	default:
	}
	e.running.Add(1)
	go func() {
		defer e.running.Done()
		s.carryBack(copyPath)
	}()
}

// carryBack gives the streamed row what the DJ set on the copy whose Stems were just deleted, if the DJ set anything there since the two
// were alike and nothing on the streamed row. The statements wait for the hook until Engine next reads that row.
func (s *Server) carryBack(copyPath string) {
	note := loadStemsPair(copyPath)
	if note == nil {
		return // never loaded with Stems as a streamed song
	}
	ctx, cancel := context.WithTimeout(context.Background(), stemsEarLimit)
	defer cancel()
	dataRoot, mediaRoot := s.shadow.dataRoot, s.shadow.mediaRoot
	copies, err := readCopyRows(ctx, engineLibrary(copyPath, dataRoot, mediaRoot), copyPath)
	mine := firstAnalysed(copies)
	if mine == nil {
		if err != nil {
			log.Printf("stream-sync: stems cues: nothing taken back to the streamed song, the library of the copy did not answer: %v", err)
		}
		return
	}
	held := prepDigest(*mine)
	if note.CopyID != 0 && !note.sameRow(mine) {
		if workChanged(held, note.Base.Copy) {
			log.Printf("stream-sync: stems cues: work left on the copy, its library or track number changed")
		}
		return
	}
	row := note.row(s.streamedRows(ctx, "t.path = ?", []any{note.Path}, func(path, _ string) bool { return path == note.Path }))
	note.settle(copyPath, row, mine)
	if note.Next != nil {
		if workChanged(held, note.Base.Copy) {
			log.Printf("stream-sync: stems cues: work left on the copy, the previous handover could not be confirmed")
		}
		return
	}
	fresh := note.analysisChanged(mine)
	note.remember(mine)
	note.rememberAnalysis(mine)
	was := note.Base.Copy
	note.freshBanks(held, fresh)
	if !workChanged(held, note.Base.Copy) {
		if was != note.Base.Copy {
			if err := saveStemsPair(copyPath, note); err != nil {
				log.Printf("stream-sync: stems cues: %v", err)
			}
		}
		return // nothing new on the copy
	}
	switch {
	case row == nil:
		log.Printf("stream-sync: stems cues: nothing taken back to the streamed song, its library is not there")
		return
	case workChanged(prepDigest(*row), note.Base.Stream):
		log.Printf("stream-sync: stems cues: both the streamed song and its copy with Stems have new work: each keeps its own")
		return
	case !analysed(row):
		log.Printf("stream-sync: stems cues: nothing taken back to the streamed song, Engine never analysed it")
		return
	}
	shift := note.Shift
	if note.SoundKey != stemsPairKey(*row, copyPath) {
		sound, ok := s.soundOfPair(ctx, *row, copies, copyPath, nil)
		if !ok {
			return
		}
		shift = sound.shift
		note.compared(*row, copyPath, shift)
	}
	statements, after, what, err := stemsReplaceSQL(*mine, *row, -shift, note.Base.Copy, false)
	if err != nil {
		log.Printf("stream-sync: stems cues: not taken back to the streamed song: %v", err)
		return
	}
	if statements == "" {
		return
	}
	note.Next, note.To = &stemsSides{Stream: prepDigest(after), Copy: held}, "stream"
	if err := handOver(copyPath, note, []string{stemsCarryStreamKey(row.uuid, row.path)}, statements); err != nil {
		log.Printf("stream-sync: stems cues: not taken back to the streamed song: %v", err)
		return
	}
	log.Printf("stream-sync: stems cues: %s of the copy with Stems for the streamed song at its next load (moved %d samples)", what, -shift)
}

// handOver notes the pair and leaves the statements for the hook, under keys, forgetting that it filled that row before.
func handOver(copyPath string, note *stemsPair, keys []string, statements string) error {
	for _, key := range keys {
		os.Remove(filepath.Join(stemsCarriedDir, key))
	}
	if err := saveStemsPair(copyPath, note); err != nil {
		return err
	}
	return writeStemsCarry(keys, statements)
}
