package webui

// #470: what the DJ prepared on a streamed song (hot cues, saved loops, the cue point, the corrected beat grid) comes to its copy with
// the Stems. A streamed song is a row "streaming://..." of Engine's library; with its Stems the deck loads a file, which is another row,
// empty until Engine analyses it, and the DJ's work stayed on the first one.
//
// The deck asks stemsLocal for the copy right before it loads it. This reads both rows then (read only), makes sure that the two files
// are the same sound on the same samples, and leaves the statements for the UI hook, which runs them on Engine's own connection when
// Engine reads the copy's analysis (tools/ui-mod/stems_carry.h). Nothing is written to a library from here.
//
// The first time it happens once: a copy that has a hot cue or a saved loop is left alone and the hook notes the row it filled. From then
// on each row keeps its own, and what the DJ does on one of them follows the song to the other one (stems_carry_pairs.go).

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

var (
	// One-shot statements for the hook; stems_carry.h reads them. On /data: a streamed row's wait until its next load, after Turn Off too.
	stemsCarryDir   = "/data/enginex/state/stems-carry"
	stemsCarriedDir = "/data/enginex/state/stems-carried" // the hook's note of each row it filled: "<library uuid> <track id>"
)

const (
	stemsCarryAny       = "any"               // there while some statement waits: all the hook looks at when none does
	stemsCarryTTL       = 10 * time.Minute    // a copy's: a load that never came
	stemsCarryStreamTTL = 90 * 24 * time.Hour // a streamed row's
	stemsCarryStream    = "u-"                // how a streamed row's file is named apart
	// stemsCarrySlack is how far a length Engine counted may be from one counted here for the same encoded file (an encoder's padding),
	// for a row that does not say how large the file was.
	stemsCarrySlack = 4608
)

// perfRow is one library row with what the DJ can prepare on it.
type perfRow struct {
	uuid, path                          string
	id, edit                            int64
	track, overview, beat, cues, loops  []byte
	activeLoops, bpm, bpmAnalyzed, tkey sql.NullFloat64
	locked                              sql.NullBool
	bytes                               sql.NullInt64 // the size of the file Engine analysed the row from
}

const perfSelect = `SELECT (SELECT uuid FROM Information), t.id, coalesce(t.lastEditTime, 0), p.trackData, p.overviewWaveFormData,
	p.beatData, p.quickCues, p.loops, p.activeOnLoadLoops, t.bpm, t.bpmAnalyzed, t.key, t.isBeatGridLocked, coalesce(t.path, ''),
	coalesce(t.uri, ''), t.fileBytes FROM Track t LEFT JOIN PerformanceData p ON p.trackId = t.id `

// stemsCarry is one load's work: the rows of the streamed song and the rows of its copy.
type stemsCarry struct {
	rows   []perfRow // the streamed song's, in every library there is
	copies []perfRow // the copy's (none: Engine has not imported it yet)
}

// carryPrepared leaves for the hook what the DJ prepared on the streamed song named by uris, for its copy with Stems at copyPath. streams
// are files that may be what Engine played for those uris. A song with nothing to carry costs two reads of the libraries and a note. It
// returns within stemsCarryAnswer: what only listening can tell comes with a later load.
func (s *Server) carryPrepared(ctx context.Context, uris []string, official string, copyPath string, streams []string) {
	ctx, cancel := context.WithTimeout(ctx, stemsCarryAnswer)
	defer cancel()
	c, why := s.stemsCarryRows(ctx, uris, official, copyPath)
	if c == nil {
		if why != "" {
			log.Printf("stream-sync: stems cues: %s", why)
		}
		return
	}
	mine := firstAnalysed(c.copies)
	pending := loadStemsPair(copyPath)
	if pending != nil && mine != nil && (pending.CopyID == 0 || pending.sameRow(mine)) {
		if row := pending.row(c.rows); row != nil {
			s.carryOn(ctx, pending, row, mine, c.copies, copyPath, streams)
			return
		}
	}
	// No note of these two rows: what was prepared on the streamed song goes to a copy the DJ has not worked on.
	source := preparedRow(c.rows)
	if source == nil {
		// Nothing on the streamed song. Noted, so that what the DJ sets on the copy can come back to it: it cannot replace anything.
		if row := lastEdited(c.rows); row != nil && prepDigest(*row) == (stemsWork{}) {
			note := &stemsPair{UUID: row.uuid, ID: row.id, Path: row.path}
			note.remember(lastEdited(c.copies))
			if err := saveStemsPair(copyPath, note); err != nil {
				log.Printf("stream-sync: stems cues: %v", err)
			}
		}
		return
	}
	for _, row := range c.copies {
		cues, errC := decodeQuickCues(row.cues)
		loops, errL := decodeSavedLoops(row.loops)
		if errC != nil || errL != nil {
			log.Printf("stream-sync: stems cues: not carried over, the copy's cues could not be read")
			return
		}
		if cues.hotCues() > 0 || loops.set() > 0 {
			return // the DJ's own: never overwritten
		}
		// Engine may have rolled back even the first analysis after the hook left its receipt.
		retry := len(row.track) == 0 && pending != nil && pending.Next != nil && pending.To == "copy" &&
			(pending.CopyID == 0 || pending.sameRow(&row)) && pending.row(c.rows) == source
		if !retry && stemsMarked(stemsCarryKeys(copyPath), row) {
			return // it was carried over once: from then on each keeps its own
		}
	}
	sound, ok := s.soundOfPair(ctx, *source, c.copies, copyPath, streams)
	if !ok {
		return
	}
	statements, after, what, err := stemsCarrySQL(*source, c.copies, sound)
	if err != nil {
		if s.stemsEar.refused(stemsPairKey(*source, copyPath)+"\x00sql", err) {
			log.Printf("stream-sync: stems cues: not carried over: %v", err)
		}
		return
	}
	if statements == "" {
		return
	}
	// Until the statements run, the two were last alike with nothing on either.
	note := &stemsPair{UUID: source.uuid, ID: source.id, Path: source.path, Next: &stemsSides{Stream: prepDigest(*source), Copy: prepDigest(after)}, To: "copy"}
	note.remember(lastEdited(c.copies))
	if mine != nil {
		note.remember(mine)
		note.Base.Copy = prepDigest(*mine)
		note.rememberAnalysis(mine)
	}
	note.compared(*source, copyPath, sound.shift)
	if err := handOver(copyPath, note, stemsCarryKeys(copyPath), statements); err != nil {
		log.Printf("stream-sync: stems cues: not carried over: %v", err)
		return
	}
	log.Printf("stream-sync: stems cues: %s of the streamed song for its copy with Stems (%s, moved %d samples)", what, sound.how, sound.shift)
}

// carryOn is a load of a pair that was noted: what the DJ has set on the streamed row since goes to the copy, if the copy is as it was.
func (s *Server) carryOn(ctx context.Context, note *stemsPair, row, mine *perfRow, copies []perfRow, copyPath string, streams []string) {
	fresh := note.analysisChanged(mine)
	note.settle(copyPath, row, mine)
	theirs, held := prepDigest(*row), prepDigest(*mine)
	was := note.Base.Copy
	note.freshBanks(held, fresh)
	note.rememberAnalysis(mine)
	switch {
	case !workChanged(theirs, note.Base.Stream) || !analysed(row):
	case workChanged(held, note.Base.Copy):
		if s.stemsEar.refused(fmt.Sprint("both\x00", copyPath, theirs, held), nil) {
			log.Printf("stream-sync: stems cues: both the streamed song and its copy with Stems have new work: each keeps its own")
		}
	default:
		// Even if the comparison or the move fails, the next pad starts a fresh bank.
		if was != note.Base.Copy {
			if err := saveStemsPair(copyPath, note); err != nil {
				log.Printf("stream-sync: stems cues: %v", err)
				return
			}
		}
		sound, ok := s.soundOfPair(ctx, *row, copies, copyPath, streams)
		if !ok {
			return
		}
		statements, after, what, err := stemsReplaceSQL(*row, *mine, sound.shift, note.Base.Stream, true)
		if err != nil {
			if s.stemsEar.refused(stemsPairKey(*row, copyPath)+"\x00sql", err) {
				log.Printf("stream-sync: stems cues: not carried over: %v", err)
			}
			return
		}
		note.compared(*row, copyPath, sound.shift)
		if statements == "" { // both hold it already
			note.Base, note.Next, note.To = stemsSides{Stream: theirs, Copy: held}, nil, ""
			err = saveStemsPair(copyPath, note)
		} else {
			note.Next, note.To = &stemsSides{Stream: theirs, Copy: prepDigest(after)}, "copy"
			if err = handOver(copyPath, note, stemsCarryKeys(copyPath), statements); err == nil {
				log.Printf("stream-sync: stems cues: %s of the streamed song for its copy with Stems (%s, moved %d samples)", what, sound.how, sound.shift)
			}
		}
		if err != nil {
			log.Printf("stream-sync: stems cues: not carried over: %v", err)
		}
		return
	}
	if err := saveStemsPair(copyPath, note); err != nil {
		log.Printf("stream-sync: stems cues: %v", err)
	}
}

// soundOfPair compares the file source was prepared on with the copy. Without listening where that tells; else by ear, behind the decks:
// waited for as long as ctx allows. false: not now, or never, which was said once.
func (s *Server) soundOfPair(ctx context.Context, source perfRow, copies []perfRow, copyPath string, streams []string) (stemsSound, bool) {
	// The download the Stems were made from stands beside their folder; then the gateway's own file, and what Engine holds of its streams.
	cache := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(copyPath))), filepath.Base(filepath.Dir(copyPath))+filepath.Ext(copyPath))
	files := stemsFiles(source, append(append([]string{cache}, streams...), s.engineStreams()...))
	key := stemsPairKey(source, copyPath)
	sound, err := stemsSameSound(ctx, source, copies, copyPath, files, nil)
	switch {
	case errors.Is(err, errStemsListen):
		heard := s.compareByEar(key, stemsFileKey(files), func(ctx context.Context, ear analyzer.Ticker) (stemsSound, error) {
			return stemsSameSound(ctx, source, copies, copyPath, files, ear)
		})
		if heard == nil {
			return stemsSound{}, false
		}
		select {
		case <-heard.done:
		default:
			select {
			case <-heard.done:
			case <-ctx.Done():
				return stemsSound{}, false // the deck gets its copy now; a later load has what was heard
			}
		}
		return heard.sound, heard.err == nil // an error was said once, where it was heard
	case err != nil:
		if s.stemsEar.refused(key+"\x00refused"+stemsFileKey(files), err) {
			log.Printf("stream-sync: stems cues: not carried over: %v", err)
		}
		return stemsSound{}, false
	}
	return sound, true
}

// stemsCarryRows reads both sides. nil: the streamed song has no row here, or the copy's library did not answer, which why says.
func (s *Server) stemsCarryRows(ctx context.Context, uris []string, official string, copyPath string) (*stemsCarry, string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	where, args := []string{}, []any{}
	for _, uri := range uris {
		where, args = append(where, "t.uri = ?"), append(args, uri)
	}
	// From the Stems list only the number of an official song is known, not how Engine spells its service ("Amazon%20Music"): that takes a
	// pass over every row, where an exact name takes the index.
	spelled := slices.ContainsFunc(uris, func(uri string) bool { id, ok := officialTrackID(uri); return ok && id == official })
	if _, id, ok := strings.Cut(official, "-"); ok && !spelled && !strings.HasPrefix(official, "tidal-") {
		where, args = append(where, `(t.uri LIKE 'streaming://%' AND t.uri LIKE ? ESCAPE '\')`), append(args, "%/Track/"+likeEscape(id))
	}
	if len(where) == 0 {
		return nil, ""
	}
	c := &stemsCarry{rows: s.streamedRows(ctx, strings.Join(where, " OR "), args, func(_, uri string) bool {
		if slices.Contains(uris, uri) {
			return true
		}
		id, ok := officialTrackID(uri)
		return ok && id == official
	})}
	if len(c.rows) == 0 {
		return nil, ""
	}
	var err error
	c.copies, err = readCopyRows(ctx, engineLibrary(copyPath, s.shadow.dataRoot, s.shadow.mediaRoot), copyPath)
	if err != nil {
		return nil, fmt.Sprintf("not carried over, the library of the copy did not answer: %v", err)
	}
	return c, ""
}

// streamedRows are the rows of streamed songs that match where, in every library there is.
func (s *Server) streamedRows(ctx context.Context, where string, args []any, keep func(path, uri string) bool) []perfRow {
	dataRoot, mediaRoot := s.shadow.dataRoot, s.shadow.mediaRoot
	libs := []string{filepath.Join(dataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2/stm.db")}
	var rows []perfRow
	for _, mdb := range append(libs, streamedRowLibraries(dataRoot, mediaRoot)...) {
		found, err := readPerfRows(ctx, mdb, "WHERE "+where, args, keep)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("stream-sync: stems cues: %v", err)
		}
		rows = append(rows, found...)
	}
	return rows
}

// readCopyRows are the rows library has for the copy at copyPath; none, and no error, when it has no database.
func readCopyRows(ctx context.Context, library, copyPath string) ([]perfRow, error) {
	name := filepath.Base(copyPath)
	rows, err := readPerfRows(ctx, filepath.Join(library, "Database2/m.db"), "WHERE t.filename IN (?,?,?)",
		[]any{name, norm.NFC.String(name), norm.NFD.String(name)}, func(path, _ string) bool {
			if !filepath.IsAbs(path) {
				path = filepath.Join(library, path)
			}
			return norm.NFC.String(filepath.Clean(path)) == norm.NFC.String(filepath.Clean(copyPath))
		})
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return rows, err
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func readPerfRows(ctx context.Context, mdb, where string, args []any, keep func(path, uri string) bool) ([]perfRow, error) {
	if _, err := os.Stat(mdb); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(1000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, perfSelect+where+" LIMIT 64", args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", mdb, err)
	}
	defer rows.Close()
	var out []perfRow
	for rows.Next() {
		var r perfRow
		var uuid sql.NullString
		var path, uri string
		if err := rows.Scan(&uuid, &r.id, &r.edit, &r.track, &r.overview, &r.beat, &r.cues, &r.loops, &r.activeLoops, &r.bpm, &r.bpmAnalyzed,
			&r.tkey, &r.locked, &path, &uri, &r.bytes); err != nil {
			return nil, fmt.Errorf("%s: %w", mdb, err)
		}
		r.uuid, r.path = uuid.String, path
		if keep(path, uri) {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// preparedRow is the row whose work goes over: of the rows with hot cues or saved loops the one Engine edited last; without one, of those
// with a cue point the DJ set or a corrected grid. nil: nobody prepared anything.
func preparedRow(rows []perfRow) *perfRow {
	var best *perfRow
	bestRank := 0
	for i := range rows {
		r := &rows[i]
		if len(r.track) == 0 || len(r.beat) == 0 {
			continue // never analysed: nothing can be placed on it
		}
		cues, errC := decodeQuickCues(r.cues)
		loops, errL := decodeSavedLoops(r.loops)
		grid, errB := decodeBeatData(r.beat)
		if errC != nil || errL != nil || errB != nil {
			continue
		}
		rank := 0
		switch {
		case cues.hotCues() > 0 || loops.set() > 0:
			rank = 2
		case cues.cueSet || grid.corrected():
			rank = 1
		}
		if rank > bestRank || rank > 0 && rank == bestRank && r.edit > best.edit {
			best, bestRank = r, rank
		}
	}
	return best
}

// --- the blobs ---------------------------------------------------------------------------------------------------------

type quickCue struct {
	name  []byte
	pos   float64 // samples; -1: none
	color [4]byte
}

type quickCueData struct {
	slots    []quickCue
	cue      float64 // the cue point
	cueSet   bool    // the DJ set it
	firstCue float64 // Engine's own
}

func (q quickCueData) hotCues() (n int) {
	for _, c := range q.slots {
		if c.pos != -1 {
			n++
		}
	}
	return n
}

var errBlob = errors.New("unknown layout")

// decodeQuickCues reads PerformanceData.quickCues; an empty blob is eight free pads.
func decodeQuickCues(blob []byte) (quickCueData, error) {
	var q quickCueData
	if len(blob) == 0 {
		for range 8 {
			q.slots = append(q.slots, quickCue{pos: -1})
		}
		return q, nil
	}
	raw, err := enginedb.QUncompress(blob, 64<<10)
	if err != nil {
		return q, err
	}
	if len(raw) < 8 || binary.BigEndian.Uint64(raw) != 8 {
		return q, errBlob
	}
	at := 8
	for range 8 {
		if at >= len(raw) || at+1+int(raw[at])+12 > len(raw) {
			return q, errBlob
		}
		c := quickCue{name: raw[at+1 : at+1+int(raw[at])]}
		at += 1 + int(raw[at])
		c.pos = math.Float64frombits(binary.BigEndian.Uint64(raw[at:]))
		copy(c.color[:], raw[at+8:])
		at += 12
		q.slots = append(q.slots, c)
	}
	if len(raw)-at != 17 {
		return q, errBlob
	}
	q.cue = math.Float64frombits(binary.BigEndian.Uint64(raw[at:]))
	q.cueSet = raw[at+8] != 0
	q.firstCue = math.Float64frombits(binary.BigEndian.Uint64(raw[at+9:]))
	return q, nil
}

func (q quickCueData) encode() ([]byte, error) {
	raw := binary.BigEndian.AppendUint64(nil, 8)
	for _, c := range q.slots {
		raw = append(raw, byte(len(c.name)))
		raw = append(raw, c.name...)
		raw = binary.BigEndian.AppendUint64(raw, math.Float64bits(c.pos))
		raw = append(raw, c.color[:]...)
	}
	raw = binary.BigEndian.AppendUint64(raw, math.Float64bits(q.cue))
	if q.cueSet {
		raw = append(raw, 1)
	} else {
		raw = append(raw, 0)
	}
	raw = binary.BigEndian.AppendUint64(raw, math.Float64bits(q.firstCue))
	return enginedb.QCompress(raw)
}

type savedLoop struct {
	name             []byte
	start, end       float64
	hasStart, hasEnd bool
	color            [4]byte
}

type savedLoops []savedLoop

func (l savedLoops) set() (n int) {
	for _, x := range l {
		if x.hasStart || x.hasEnd {
			n++
		}
	}
	return n
}

// decodeSavedLoops reads PerformanceData.loops (not compressed, little endian).
func decodeSavedLoops(raw []byte) (savedLoops, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) < 8 || binary.LittleEndian.Uint64(raw) > 8 {
		return nil, errBlob
	}
	var out savedLoops
	at := 8
	for range int(raw[0]) {
		if at >= len(raw) || at+1+int(raw[at])+22 > len(raw) {
			return nil, errBlob
		}
		x := savedLoop{name: raw[at+1 : at+1+int(raw[at])]}
		at += 1 + int(raw[at])
		x.start = math.Float64frombits(binary.LittleEndian.Uint64(raw[at:]))
		x.end = math.Float64frombits(binary.LittleEndian.Uint64(raw[at+8:]))
		x.hasStart, x.hasEnd = raw[at+16] != 0, raw[at+17] != 0
		copy(x.color[:], raw[at+18:])
		at += 22
		out = append(out, x)
	}
	if at != len(raw) {
		return nil, errBlob
	}
	return out, nil
}

func (l savedLoops) encode() []byte {
	raw := binary.LittleEndian.AppendUint64(nil, uint64(len(l)))
	flag := func(b bool) byte {
		if b {
			return 1
		}
		return 0
	}
	for _, x := range l {
		raw = append(raw, byte(len(x.name)))
		raw = append(raw, x.name...)
		raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(x.start))
		raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(x.end))
		raw = append(raw, flag(x.hasStart), flag(x.hasEnd))
		raw = append(raw, x.color[:]...)
	}
	return raw
}

type beatData struct {
	rate, samples float64
	raw           []byte // as uncompressed
	own, dj       []byte // the two grids: Engine's, and the one the DJ corrects (count and 24 bytes a marker)
}

func (b beatData) corrected() bool { return !bytes.Equal(b.own, b.dj) }

func decodeBeatData(blob []byte) (beatData, error) {
	var b beatData
	raw, err := enginedb.QUncompress(blob, 1<<20)
	if err != nil {
		return b, err
	}
	if len(raw) < 17 {
		return b, errBlob
	}
	b.raw = raw
	b.rate = math.Float64frombits(binary.BigEndian.Uint64(raw))
	b.samples = math.Float64frombits(binary.BigEndian.Uint64(raw[8:]))
	at := 17
	for _, grid := range []*[]byte{&b.own, &b.dj} {
		if at+8 > len(raw) {
			return b, errBlob
		}
		n := binary.BigEndian.Uint64(raw[at:])
		if n > uint64(len(raw)-at-8)/24 {
			return b, errBlob
		}
		*grid = raw[at : at+8+24*int(n)]
		at += 8 + 24*int(n)
	}
	return b, nil
}

// moved is the blob with every marker of both grids shift samples later, for a song of that many samples.
func (b beatData) moved(shift, samples float64) ([]byte, error) {
	raw := bytes.Clone(b.raw)
	binary.BigEndian.PutUint64(raw[8:], math.Float64bits(samples))
	at := 17
	for range 2 {
		n := int(binary.BigEndian.Uint64(raw[at:]))
		at += 8
		for range n {
			pos := math.Float64frombits(binary.LittleEndian.Uint64(raw[at:]))
			binary.LittleEndian.PutUint64(raw[at:], math.Float64bits(pos+shift))
			at += 24
		}
	}
	return enginedb.QCompress(raw)
}

// trackLength reads the sample rate and the number of samples Engine counted (PerformanceData.trackData).
func trackLength(blob []byte) (rate float64, samples int64, ok bool) {
	raw, err := enginedb.QUncompress(blob, 4096)
	if err != nil || len(raw) < 16 {
		return 0, 0, false
	}
	rate = math.Float64frombits(binary.BigEndian.Uint64(raw))
	samples = int64(binary.BigEndian.Uint64(raw[8:]))
	return rate, samples, rate >= 8000 && rate <= 384000 && samples > 0
}

func withTrackLength(blob []byte, samples int64) ([]byte, error) {
	raw, err := enginedb.QUncompress(blob, 4096)
	if err != nil || len(raw) < 16 {
		return nil, errBlob
	}
	binary.BigEndian.PutUint64(raw[8:], uint64(samples))
	return enginedb.QCompress(raw)
}

// --- the statements ----------------------------------------------------------------------------------------------------

func sqlBlob(b []byte) string {
	if b == nil {
		return "NULL"
	}
	return "X'" + hex.EncodeToString(b) + "'"
}

func sqlNumber(v sql.NullFloat64) string {
	if !v.Valid || math.IsNaN(v.Float64) || math.IsInf(v.Float64, 0) {
		return "NULL"
	}
	return strconv.FormatFloat(v.Float64, 'g', -1, 64)
}

func sqlText(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// stemsCarrySQL writes what the hook runs, "@ID" being the copy's row. A copy Engine has not analysed gets the whole analysis of the
// streamed song, so Engine need not analyse the same sound again; one it has analysed gets the DJ's work alone. Every statement holds what
// was read in its WHERE, so nothing the DJ does in between is overwritten. what names what goes over, for the log.
func stemsCarrySQL(source perfRow, copies []perfRow, sound stemsSound) (statements string, after perfRow, what string, err error) {
	cues, errC := decodeQuickCues(source.cues)
	loops, errL := decodeSavedLoops(source.loops)
	grid, errB := decodeBeatData(source.beat)
	if err := errors.Join(errC, errL, errB); err != nil {
		return "", after, "", err
	}
	shift, length := float64(sound.shift), float64(sound.samples)
	inside := func(p float64) bool { return p >= 0 && p <= length }
	moved := cues
	moved.slots = slices.Clone(cues.slots)
	for i, c := range moved.slots {
		if c.pos == -1 {
			continue
		}
		// Engine keeps a pad a little before the start as it is (an encoder's lead-in).
		if moved.slots[i].pos = c.pos + shift; sound.shift != 0 && !inside(moved.slots[i].pos) {
			return "", after, "", fmt.Errorf("hot cue %d would fall outside the copy", i+1)
		}
	}
	movedLoops := slices.Clone(loops)
	for i, x := range movedLoops {
		if x.hasStart {
			movedLoops[i].start = x.start + shift
		}
		if x.hasEnd {
			movedLoops[i].end = x.end + shift
		}
		if sound.shift != 0 && (x.hasStart && !inside(movedLoops[i].start) || x.hasEnd && !inside(movedLoops[i].end)) {
			return "", after, "", fmt.Errorf("saved loop %d would fall outside the copy", i+1)
		}
	}
	if cues.cueSet {
		moved.cue = min(max(cues.cue+shift, 0), length)
	}
	moved.firstCue = max(cues.firstCue+shift, 0)

	var parts []string
	add := func(n int, one string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, strconv.Itoa(n)+" "+one+"s")
		}
	}
	add(cues.hotCues(), "hot cue")
	add(loops.set(), "saved loop")
	if cues.cueSet {
		parts = append(parts, "the cue point")
	}
	if grid.corrected() {
		parts = append(parts, "the corrected beat grid")
	}

	var out strings.Builder
	quick, err := moved.encode()
	if err != nil {
		return "", after, "", err
	}
	beat, err := grid.moved(shift, length)
	if err != nil {
		return "", after, "", err
	}
	var loopBlob []byte
	if len(source.loops) > 0 {
		loopBlob = movedLoops.encode()
	}
	_, sourceSamples, ok := trackLength(source.track)
	if !ok {
		return "", after, "", errBlob
	}
	analysis := source.track
	if sound.samples != sourceSamples {
		if analysis, err = withTrackLength(source.track, sound.samples); err != nil {
			return "", after, "", err
		}
	}
	after = perfRow{cues: quick, loops: loopBlob, activeLoops: source.activeLoops, beat: beat}
	// Engine has not analysed the copy (or has not imported it yet): the whole analysis.
	fmt.Fprintf(&out, "UPDATE PerformanceData SET trackData=%s, overviewWaveFormData=%s, beatData=%s, quickCues=%s, loops=%s, activeOnLoadLoops=%s"+
		" WHERE trackId=@ID AND coalesce(length(trackData),0)=0 AND coalesce(length(quickCues),0)=0 AND coalesce(length(loops),0)=0 AND coalesce(activeOnLoadLoops,0)=0;\n",
		sqlBlob(analysis), sqlBlob(source.overview), sqlBlob(beat), sqlBlob(quick), sqlBlob(loopBlob), sqlNumber(source.activeLoops))
	locked := "NULL"
	if source.locked.Valid {
		locked = "0"
		if source.locked.Bool {
			locked = "1"
		}
	}
	fmt.Fprintf(&out, "UPDATE Track SET isAnalyzed=1, bpm=%s, bpmAnalyzed=%s, key=%s, isBeatGridLocked=%s WHERE id=@ID AND changes()>0;\n",
		sqlNumber(source.bpm), sqlNumber(source.bpmAnalyzed), sqlNumber(source.tkey), locked)
	// A copy Engine has analysed: the DJ's work alone.
	for _, c := range copies {
		if len(c.track) == 0 {
			continue
		}
		own, err := decodeQuickCues(c.cues)
		if err != nil {
			return "", after, "", err
		}
		merged := own
		merged.slots = moved.slots
		if cues.cueSet && !own.cueSet {
			merged.cue, merged.cueSet = moved.cue, true
		}
		blob, err := merged.encode()
		if err != nil {
			return "", after, "", err
		}
		after = c
		after.cues = blob
		set := []string{"quickCues=" + sqlBlob(blob)}
		if loopBlob != nil { // and which of them are on at a load
			set = append(set, "loops="+sqlBlob(loopBlob), "activeOnLoadLoops="+sqlNumber(source.activeLoops))
			after.loops, after.activeLoops = loopBlob, source.activeLoops
		}
		regrid := false
		if theirs, err := decodeBeatData(c.beat); err == nil && grid.corrected() && !theirs.corrected() {
			regrid, after.beat = true, beat
			set = append(set, "beatData="+sqlBlob(beat))
		}
		fmt.Fprintf(&out, "UPDATE PerformanceData SET %s WHERE trackId=@ID AND trackId=%d AND (SELECT uuid FROM Information)=%s AND trackData IS %s AND quickCues IS %s AND loops IS %s",
			strings.Join(set, ", "), c.id, sqlText(c.uuid), sqlBlob(c.track), sqlBlob(c.cues), sqlBlob(c.loops))
		if loopBlob != nil {
			fmt.Fprintf(&out, " AND activeOnLoadLoops IS %s", sqlNumber(c.activeLoops))
		}
		if regrid {
			fmt.Fprintf(&out, " AND beatData IS %s;\n", sqlBlob(c.beat))
			fmt.Fprintf(&out, "UPDATE Track SET bpm=%s, bpmAnalyzed=%s WHERE id=@ID AND changes()>0;\n", sqlNumber(source.bpm), sqlNumber(source.bpmAnalyzed))
		} else {
			out.WriteString(";\n")
		}
	}
	return out.String(), after, strings.Join(parts, ", "), nil
}

// --- the hand-over -----------------------------------------------------------------------------------------------------

// stemsCarryKey names a copy as the hook can from its row's path: FNV-1a of the last two parts, "<song>/<file>".
func stemsCarryKey(path string) string {
	h := fnv.New64a()
	h.Write([]byte(filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path)))
	return fmt.Sprintf("%016x", h.Sum64())
}

func stemsCarryKeys(path string) []string {
	keys := []string{stemsCarryKey(path)}
	for _, p := range []string{norm.NFC.String(path), norm.NFD.String(path)} {
		if k := stemsCarryKey(p); !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

// stemsCarryStreamKey names a streamed row as the hook can: by its library and its path, which is its address.
func stemsCarryStreamKey(uuid, path string) string {
	h := fnv.New64a()
	h.Write([]byte(uuid + " " + path))
	return fmt.Sprintf("%s%016x", stemsCarryStream, h.Sum64())
}

// stemsMarked tells whether the hook noted that it filled row, under one of keys.
func stemsMarked(keys []string, row perfRow) bool {
	note := fmt.Sprintf("%s %d", row.uuid, row.id)
	for _, key := range keys {
		if b, err := os.ReadFile(filepath.Join(stemsCarriedDir, key)); err == nil && strings.TrimSpace(string(b)) == note {
			return true
		}
	}
	return false
}

func writeStemsCarry(keys []string, statements string) error {
	if err := os.MkdirAll(stemsCarryDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(stemsCarriedDir, 0o755); err != nil {
		return err
	}
	old, _ := os.ReadDir(stemsCarryDir)
	for _, f := range old {
		ttl := stemsCarryTTL
		if strings.HasPrefix(f.Name(), stemsCarryStream) {
			ttl = stemsCarryStreamTTL
		}
		if info, err := f.Info(); err == nil && f.Name() != stemsCarryAny && time.Since(info.ModTime()) > ttl {
			os.Remove(filepath.Join(stemsCarryDir, f.Name()))
		}
	}
	for _, key := range keys {
		if err := writeAtomicTemp(stemsCarryDir, ".carry-*", filepath.Join(stemsCarryDir, key), []byte(statements), 0o600); err != nil {
			return err
		}
	}
	// Written anew each time: the hook looks through the folder for what is too old when it is older than stemsCarryTTL.
	return os.WriteFile(filepath.Join(stemsCarryDir, stemsCarryAny), []byte("waiting\n"), 0o600)
}

// --- the same sound ----------------------------------------------------------------------------------------------------

// engineStreams are the downloads Engine holds of the streams on its decks, newest first. One still named .temp counts once it is as
// large as the file the prepared row was analysed from.
func (s *Server) engineStreams() []string {
	all, _ := filepath.Glob(filepath.Join(s.shadow.dataRoot, "downloads", "*", "*"))
	type file struct {
		path string
		at   time.Time
	}
	var files []file
	for _, p := range all {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Size() > 0 && (strings.HasSuffix(p, ".temp") || slices.Contains(shadowAudioExt, strings.ToLower(filepath.Ext(p)))) {
			files = append(files, file{p, st.ModTime()})
		}
	}
	slices.SortFunc(files, func(a, b file) int { return b.at.Compare(a.at) })
	var out []string
	for _, f := range files[:min(len(files), 8)] { // a deck each, and what was loaded just before
		out = append(out, f.path)
	}
	return out
}
