package webui

// #470: a streamed song keeps what the DJ prepared on it when it is loaded with its Stems.

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const (
	carryURI  = "streaming://TIDAL/Track/77640617"
	carryRate = 44100
	carryLen  = 8 * carryRate
)

// carrySong is a sound that is like itself at one place only.
func carrySong(n int) []int16 {
	r := rand.New(rand.NewPCG(470, 1))
	out := make([]int16, n)
	smooth := 0.0
	for i := range out {
		smooth = 0.7*smooth + 0.3*(r.Float64()*2-1)
		out[i] = int16(smooth * 30000)
	}
	return out
}

func carryWAV(t *testing.T, path string, samples []int16) {
	t.Helper()
	b := []byte("RIFF")
	b = binary.LittleEndian.AppendUint32(b, uint32(36+2*len(samples)))
	b = append(b, "WAVEfmt "...)
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(carryRate), uint32(2 * carryRate), uint16(2), uint16(16)} {
		b, _ = binary.Append(b, binary.LittleEndian, v)
	}
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(2*len(samples)))
	b, _ = binary.Append(b, binary.LittleEndian, samples)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func qz(t *testing.T, raw []byte) []byte {
	t.Helper()
	b, err := enginedb.QCompress(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func carryTrackData(t *testing.T, samples int) []byte {
	raw := binary.BigEndian.AppendUint64(nil, math.Float64bits(carryRate))
	raw = binary.BigEndian.AppendUint64(raw, uint64(samples))
	raw = binary.BigEndian.AppendUint32(raw, 7)
	return qz(t, append(raw, make([]byte, 24)...))
}

// carryBeats is a beatData blob with two markers a grid; the DJ's grid is moved by moved samples against Engine's.
func carryBeats(t *testing.T, samples int, moved float64) []byte {
	raw := binary.BigEndian.AppendUint64(nil, math.Float64bits(carryRate))
	raw = binary.BigEndian.AppendUint64(raw, math.Float64bits(float64(samples)))
	raw = append(raw, 1)
	for _, by := range []float64{0, moved} {
		raw = binary.BigEndian.AppendUint64(raw, 2)
		for _, m := range [][3]int64{{-90000, -4, 20}, {360000, 16, 0}} {
			raw = binary.LittleEndian.AppendUint64(raw, math.Float64bits(float64(m[0])+by))
			raw = binary.LittleEndian.AppendUint64(raw, uint64(m[1]))
			raw = binary.LittleEndian.AppendUint32(raw, uint32(m[2]))
			raw = binary.LittleEndian.AppendUint32(raw, 0)
		}
	}
	return qz(t, raw)
}

func carryCues(t *testing.T, hot map[int]float64, cue float64, set bool) []byte {
	q, err := decodeQuickCues(nil)
	if err != nil {
		t.Fatal(err)
	}
	for slot, pos := range hot {
		q.slots[slot-1] = quickCue{name: []byte("Cue é"), pos: pos, color: [4]byte{255, byte(slot), 2, 3}}
	}
	q.cue, q.cueSet, q.firstCue = cue, set, 10000
	b, err := q.encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func carryLoops(loops map[int][2]float64) []byte {
	l := make(savedLoops, 8)
	for i := range l {
		l[i] = savedLoop{start: -1, end: -1}
	}
	for slot, x := range loops {
		l[slot-1] = savedLoop{name: []byte("Loop"), start: x[0], end: x[1], hasStart: true, hasEnd: true, color: [4]byte{255, 0, 255, 0}}
	}
	return l.encode()
}

type carryDeck struct {
	s                *Server
	lib, drive       string // the unit's own library, a drive's library
	copyPath, stream string
	own, prepared    *sql.DB
	source           perfRow
}

var carryHot = map[int]float64{1: 30011, 2: 150018, 8: 250007}
var carryLoop = map[int][2]float64{1: {100001, 144101}, 3: {200003, 288211}}

// newCarryDeck is a unit on which Plain Track was streamed, prepared (on a drive's library, where Engine keeps a streamed row when a
// drive is selected) and given its Stems: the copy stands in the unit's own library, not analysed.
func newCarryDeck(t *testing.T, copySound []int16) *carryDeck {
	t.Helper()
	data, media, run := t.TempDir(), t.TempDir(), t.TempDir()
	was := []string{shadowDataRoot, shadowMediaRoot, stemsCarryDir, stemsCarriedDir, stemsPairsDir}
	shadowDataRoot, shadowMediaRoot = data, media
	// A note of another test's pair would decide what is new here: every unit has a folder of its own.
	stemsCarryDir, stemsCarriedDir, stemsPairsDir = filepath.Join(run, "carry"), filepath.Join(run, "carried"), filepath.Join(run, "pairs")
	answer := stemsCarryAnswer
	stemsCarryAnswer = time.Minute // a slow build host must not turn a comparison into "later"
	t.Cleanup(func() {
		shadowDataRoot, shadowMediaRoot, stemsCarryDir, stemsCarriedDir, stemsPairsDir = was[0], was[1], was[2], was[3], was[4]
		stemsCarryAnswer = answer
	})
	d := &carryDeck{
		lib:      filepath.Join(data, "AppDataUser/AIR Music Technology/Engine/Engine Library"),
		drive:    filepath.Join(media, "STICK", "Engine Library"),
		copyPath: filepath.Join(data, "enginex/Stream/Stems/official-tidal-77640617/Mock Artist - Plain Track.wav"),
		stream:   filepath.Join(data, "downloads/TIDAL/f004707852e7bfaae999e88fde9ed0be8cde1a74.wav"),
	}
	carryWAV(t, d.stream, carrySong(carryLen))
	carryWAV(t, d.copyPath, copySound)
	open := func(lib, uuid string) *sql.DB {
		schema, err := os.ReadFile("../enginedb/schema.sql")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(lib, "Database2"), 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(lib, "Database2/m.db")}).String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if _, err := db.Exec(string(schema)); err != nil {
			t.Fatal(err)
		}
		d.exec(t, db, "DELETE FROM Information")
		d.exec(t, db, "INSERT INTO Information(uuid, schemaVersionMajor) VALUES(?, 3)", uuid)
		return db
	}
	d.own, d.prepared = open(d.lib, "uuid-own"), open(d.drive, "uuid-stick")
	d.own.SetMaxOpenConns(1) // the helpers count the changes a connection made
	d.prepared.SetMaxOpenConns(1)
	d.exec(t, d.prepared, "INSERT INTO Track(id, path, uri, isAnalyzed, bpm, bpmAnalyzed, key, isBeatGridLocked, fileType, fileBytes) VALUES(4, ?, ?, 1, 117, 117.02, 7, 0, 'wav', ?)",
		carryURI, carryURI, 44+2*carryLen)
	d.source = perfRow{track: carryTrackData(t, carryLen), overview: []byte("overview"), beat: carryBeats(t, carryLen, 22615),
		cues: carryCues(t, carryHot, 120007, true), loops: carryLoops(carryLoop)}
	d.exec(t, d.prepared, "INSERT OR REPLACE INTO PerformanceData(trackId, trackData, overviewWaveFormData, beatData, quickCues, loops, activeOnLoadLoops) VALUES(4,?,?,?,?,?,2)",
		d.source.track, d.source.overview, d.source.beat, d.source.cues, d.source.loops)
	rel, err := filepath.Rel(d.lib, d.copyPath)
	if err != nil {
		t.Fatal(err)
	}
	d.exec(t, d.own, "INSERT INTO Track(id, path, filename, isAnalyzed) VALUES(1, ?, ?, 0)", rel, filepath.Base(d.copyPath))
	d.exec(t, d.own, "INSERT OR REPLACE INTO PerformanceData(trackId) VALUES(1)")
	d.s = New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}, NewJobs(Pipeline{Catalog: noCatalog{}}))
	t.Cleanup(d.s.Close)
	return d
}

func (d *carryDeck) exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (d *carryDeck) carry() {
	d.s.carryPrepared(context.Background(), []string{carryURI}, "tidal-77640617", d.copyPath, nil)
}

// statements is what waits for the hook for the copy, "" when nothing does.
func (d *carryDeck) statements() string {
	b, _ := os.ReadFile(filepath.Join(stemsCarryDir, stemsCarryKey(d.copyPath)))
	return string(b)
}

// read runs what waits as the hook does when Engine reads the copy's row (tools/ui-mod/stems_carry.h), and returns the row.
func (d *carryDeck) read(t *testing.T) (row perfRow, analyzed int) {
	t.Helper()
	if s := d.statements(); s != "" {
		d.exec(t, d.own, strings.ReplaceAll(s, "@ID", "1"))
	}
	if err := d.own.QueryRow("SELECT p.trackData, p.overviewWaveFormData, p.beatData, p.quickCues, p.loops, t.isAnalyzed, t.bpmAnalyzed, t.key "+
		"FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=1").
		Scan(&row.track, &row.overview, &row.beat, &row.cues, &row.loops, &analyzed, &row.bpmAnalyzed, &row.tkey); err != nil {
		t.Fatal(err)
	}
	return row, analyzed
}

// prepared reads what a row holds of the DJ's work: hot cue places, cue point, loops, and the DJ's grid's first marker.
func prepared(t *testing.T, row perfRow) (hot map[int]float64, cue float64, loops map[int][2]float64, grid float64) {
	t.Helper()
	q, err := decodeQuickCues(row.cues)
	if err != nil {
		t.Fatal(err)
	}
	hot = map[int]float64{}
	for i, c := range q.slots {
		if c.pos != -1 {
			hot[i+1] = c.pos
			if string(c.name) != "Cue é" || c.color != [4]byte{255, byte(i + 1), 2, 3} {
				t.Errorf("hot cue %d: name %q, colour %v", i+1, c.name, c.color)
			}
		}
	}
	l, err := decodeSavedLoops(row.loops)
	if err != nil {
		t.Fatal(err)
	}
	loops = map[int][2]float64{}
	for i, x := range l {
		if x.hasStart {
			loops[i+1] = [2]float64{x.start, x.end}
		}
	}
	b, err := decodeBeatData(row.beat)
	if err != nil {
		t.Fatal(err)
	}
	return hot, q.cue, loops, math.Float64frombits(binary.LittleEndian.Uint64(b.dj[8:]))
}

func movedBy(by float64) (map[int]float64, map[int][2]float64) {
	hot, loops := map[int]float64{}, map[int][2]float64{}
	for k, v := range carryHot {
		hot[k] = v + by
	}
	for k, v := range carryLoop {
		loops[k] = [2]float64{v[0] + by, v[1] + by}
	}
	return hot, loops
}

func (d *carryDeck) wants(t *testing.T, row perfRow, by float64) {
	t.Helper()
	hot, cue, loops, grid := prepared(t, row)
	wantHot, wantLoops := movedBy(by)
	if !reflect.DeepEqual(hot, wantHot) || cue != 120007+by || !reflect.DeepEqual(loops, wantLoops) || grid != -90000+22615+by {
		t.Fatalf("the copy has hot cues %v, cue %v, loops %v, grid at %v; want them moved by %v", hot, cue, loops, grid, by)
	}
}

// The deck asks for the copy right before it loads it: from that moment the copy's row gets all of it, as the hook runs it.
func TestStemsLocalCarriesWhatWasPreparedOnTheStreamedSong(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	entry := stemmedTrack{Track: providers.Track{Provider: officialProvider, ID: "tidal-77640617", Title: "Plain Track"}, Path: d.copyPath}
	if err := d.s.addStemmed("tidal", entry); err != nil {
		t.Fatal(err)
	}
	stemsFile := filepath.Join(d.lib, "Stems", "1 uuid-own.stems")
	os.MkdirAll(filepath.Dir(stemsFile), 0o755)
	if err := os.WriteFile(stemsFile, []byte("stems"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/v1/enginex/stems/local?uri="+url.QueryEscape(carryURI), nil)
	req.RemoteAddr = "127.0.0.1:41000"
	w := httptest.NewRecorder()
	d.s.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ready":true`) {
		t.Fatalf("stems/local: %d %s", w.Code, w.Body.String())
	}
	row, analyzed := d.read(t)
	d.wants(t, row, 0)
	// The same sound, so Engine need not analyse it again.
	if analyzed != 1 || !reflect.DeepEqual(row.track, d.source.track) || string(row.overview) != "overview" || row.bpmAnalyzed.Float64 != 117.02 || row.tkey.Float64 != 7 {
		t.Fatalf("analysis: analyzed %d, track data kept %v, overview %q, bpm %v, key %v", analyzed, reflect.DeepEqual(row.track, d.source.track), row.overview, row.bpmAnalyzed, row.tkey)
	}
}

// A copy that starts elsewhere (a cut, an encoder's lead-in): the cues move by exactly that, found by comparing the sound.
func TestStemsCarryMovesByWhatTheCopyIsShifted(t *testing.T) {
	song := carrySong(carryLen)
	for name, c := range map[string]struct {
		copy []int16
		by   float64
	}{
		"cut at the start": {song[1105:], -1105},
		"a lead-in":        {append(make([]int16, 2117), song...), 2117},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, c.copy)
			d.carry()
			row, analyzed := d.read(t)
			d.wants(t, row, c.by)
			if _, n, ok := trackLength(row.track); !ok || n != int64(len(c.copy)) || analyzed != 1 {
				t.Fatalf("length %d (ok %v), analyzed %d; want the copy's %d", n, ok, analyzed, len(c.copy))
			}
		})
	}
}

// A copy Engine has analysed since its Stems were made months ago: the DJ's work alone, its analysis stays.
func TestStemsCarryOverAnAnalysedCopy(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	own := perfRow{track: carryTrackData(t, carryLen), overview: []byte("its own"), beat: carryBeats(t, carryLen, 0), cues: carryCues(t, nil, 0, false), loops: carryLoops(nil)}
	d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1", own.track, own.overview, own.beat, own.cues, own.loops)
	d.exec(t, d.own, "UPDATE Track SET isAnalyzed=1 WHERE id=1")
	os.Remove(d.stream) // the stream is gone: the very same length speaks for the sound
	d.carry()
	row, _ := d.read(t)
	d.wants(t, row, 0)
	if string(row.overview) != "its own" {
		t.Fatalf("overview %q: the copy's analysis was replaced", row.overview)
	}
	var on int
	if err := d.own.QueryRow("SELECT activeOnLoadLoops FROM PerformanceData WHERE trackId=1").Scan(&on); err != nil || on != 2 {
		t.Fatalf("loops on at a load: %d %v, want the streamed row's 2", on, err)
	}
}

func TestStemsCarryLeavesACopyWithCuesOfItsOwn(t *testing.T) {
	for name, set := range map[string]struct{ cues, loops []byte }{
		"a hot cue": {carryCues(t, map[int]float64{4: 5000}, 0, false), carryLoops(nil)},
		"a loop":    {carryCues(t, nil, 0, false), carryLoops(map[int][2]float64{2: {10, 20}})},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, carrySong(carryLen))
			d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1", carryTrackData(t, carryLen), carryBeats(t, carryLen, 0), set.cues, set.loops)
			d.carry()
			if s := d.statements(); s != "" {
				t.Fatalf("statements wait for a copy the DJ has prepared:\n%s", s)
			}
		})
	}
}

// What the DJ sets on the copy between the reading and the load is never overwritten.
func TestStemsCarryNeverOverwritesWhatCameInBetween(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1", carryTrackData(t, carryLen), carryBeats(t, carryLen, 0), carryCues(t, nil, 0, false), carryLoops(nil))
	d.carry()
	theirs := carryCues(t, map[int]float64{5: 777}, 0, false)
	d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=? WHERE trackId=1", theirs)
	row, _ := d.read(t)
	if !reflect.DeepEqual(row.cues, theirs) {
		t.Fatal("a hot cue set in between was overwritten")
	}
}

// The row says how large the file was that Engine analysed it from. The quality of the stream changed since: what the deck holds now is not
// that file, although the Stems are made of it, and nothing is carried over. That file may still be named .temp, or be gone and stand beside
// the Stems' folder as the download they were made from: it is known by its size in both places.
func TestStemsCarryKnowsTheFileTheSongWasPreparedOn(t *testing.T) {
	t.Run("another quality now", func(t *testing.T) {
		d := newCarryDeck(t, carrySong(carryLen))
		longer := carrySong(carryLen + 2112)
		carryWAV(t, d.stream, longer)
		carryWAV(t, d.copyPath, longer)
		d.carry()
		if s := d.statements(); s != "" {
			t.Fatalf("statements wait although the DJ prepared on another file:\n%s", s)
		}
	})
	for name, file := range map[string]func(d *carryDeck) string{
		"still named .temp": func(d *carryDeck) string { return strings.TrimSuffix(d.stream, ".wav") + ".temp" },
		"beside the Stems": func(*carryDeck) string {
			return filepath.Join(shadowDataRoot, "enginex/Stream/official-tidal-77640617.wav")
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, carrySong(carryLen)[1105:])
			if err := os.Rename(d.stream, file(d)); err != nil {
				t.Fatal(err)
			}
			d.carry()
			row, _ := d.read(t)
			d.wants(t, row, -1105)
		})
	}
}

// Once: the hook notes the row it filled, and a DJ who deletes the cues on the copy does not get them back.
func TestStemsCarryHappensOnce(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	os.MkdirAll(stemsCarriedDir, 0o755)
	os.WriteFile(filepath.Join(stemsCarriedDir, stemsCarryKey(d.copyPath)), []byte("uuid-own 1\n"), 0o644)
	d.carry()
	if d.statements() != "" {
		t.Fatal("a row that was carried over once gets it again")
	}
	// Another row (the library was set up anew) is another copy.
	os.WriteFile(filepath.Join(stemsCarriedDir, stemsCarryKey(d.copyPath)), []byte("uuid-old 1\n"), 0o644)
	d.carry()
	if d.statements() == "" {
		t.Fatal("the note of another library's row held this one back")
	}
}

func TestStemsCarryTakesNothingFromAnotherSound(t *testing.T) {
	other := carrySong(carryLen + 3000)[3000:]
	r := rand.New(rand.NewPCG(9, 9))
	for i := range other {
		other[i] = int16(r.IntN(40000) - 20000)
	}
	for name, sound := range map[string][]int16{"another recording of the same length": other, "another edit": carrySong(carryLen - 90000)[:]} {
		t.Run(name, func(t *testing.T) {
			d := newCarryDeck(t, sound)
			if name == "another edit" {
				os.Remove(d.stream)
			}
			d.carry()
			if s := d.statements(); s != "" {
				t.Fatalf("statements wait for another sound:\n%s", s)
			}
		})
	}
}

func TestStemsCarryDoesNothingForASongNobodyPrepared(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.exec(t, d.prepared, "UPDATE PerformanceData SET beatData=?, quickCues=?, loops=? WHERE trackId=4", carryBeats(t, carryLen, 0), carryCues(t, nil, 120007, false), carryLoops(nil))
	was := decodeSong
	decodeSong = func(context.Context, string, analyzer.Ticker, [][2]int) (decodedSong, error) {
		t.Error("a song was decoded for nothing")
		return decodedSong{}, nil
	}
	defer func() { decodeSong = was }()
	d.carry()
	if d.statements() != "" {
		t.Fatal("statements wait although nothing was prepared")
	}
}

// heard is a decoded file as decodeSong keeps it: the stretches asked for.
func heard(all []float32, keep [][2]int) decodedSong {
	d := decodedSong{total: int64(len(all)), rate: carryRate, exact: true}
	for _, k := range keep {
		from, to := max(k[0], 0), min(k[1], len(all))
		d.parts = append(d.parts, stretch{from: from, s: all[from:max(from, to)]})
	}
	return d
}

type neverPause struct{}

func (neverPause) Tick() error { return nil }

// Music that repeats is like itself at many places: then no place is the answer.
func TestSoundLag(t *testing.T) {
	a := make([]float32, carryLen)
	for i, v := range carrySong(carryLen) {
		a[i] = float32(v) / 32768
	}
	lagOf := func(a, b []float32) (int, bool) {
		ofA, ofB := comparedStretches(len(a), 3*carryRate)
		return soundLag(neverPause{}, heard(a, ofA), heard(b, ofB), len(a), 3*carryRate)
	}
	for _, by := range []int{0, 1, -1, 529, -1105, 2112, 88200} {
		b := make([]float32, carryLen+100000)
		for i := range b {
			if j := i - by; j >= 0 && j < len(a) {
				b[i] = a[j]
			}
		}
		if lag, ok := lagOf(a, b); !ok || lag != by {
			t.Errorf("moved by %d: found %d (%v)", by, lag, ok)
		}
	}
	loop := make([]float32, carryLen)
	for i := range loop {
		loop[i] = a[i%22050]
	}
	if lag, ok := lagOf(loop, loop); ok {
		t.Errorf("a loop of half a second: found %d, want no answer", lag)
	}
}

// decoding wraps decodeSong: every call is counted, takes `each` longer, and says how many ran at once.
type decoding struct {
	mu               sync.Mutex
	calls, now, most int
	kept             int // samples kept of the last file
}

func slowDecoder(t *testing.T, each time.Duration) *decoding {
	t.Helper()
	d, was := &decoding{}, decodeSong
	decodeSong = func(ctx context.Context, path string, ticker analyzer.Ticker, keep [][2]int) (decodedSong, error) {
		d.mu.Lock()
		d.calls, d.now = d.calls+1, d.now+1
		d.most = max(d.most, d.now)
		d.mu.Unlock()
		time.Sleep(each)
		song, err := was(ctx, path, ticker, keep)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.now, d.kept = d.now-1, 0
		for _, p := range song.parts {
			d.kept += len(p.s)
		}
		return song, err
	}
	t.Cleanup(func() { decodeSong = was })
	return d
}

func (d *decoding) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// The deck that asks for the copy has the stream on it and may be started: the answer does not wait for two files to be decoded. What is
// heard afterwards is there at the next load, without decoding again.
func TestStemsCarryDoesNotKeepTheDeckWaiting(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen)[1105:])
	slow := slowDecoder(t, 2*time.Second)
	stemsCarryAnswer = 300 * time.Millisecond
	began := time.Now()
	d.carry()
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the answer took %v", took)
	}
	if d.statements() != "" {
		t.Fatal("statements before anything was heard")
	}
	d.s.stemsEar.running.Wait()
	calls := slow.count()
	began = time.Now()
	d.carry()
	if took := time.Since(began); took > time.Second || slow.count() != calls {
		t.Fatalf("the next load took %v and decoded %d more times", took, slow.count()-calls)
	}
	row, _ := d.read(t)
	d.wants(t, row, -1105)
}

// Of a file only the stretches around the compared places are kept, whatever its length.
func TestStemsCarryKeepsOnlyWhatItCompares(t *testing.T) {
	for _, minutes := range []int{5, 12} {
		first, second := comparedStretches(minutes*60*carryRate, 3*carryRate)
		kept := 0
		for i := range first {
			kept += first[i][1] - first[i][0] + second[i][1] - second[i][0]
		}
		// Both files together, 4 bytes a sample: about 11 MB at any length, where the two whole songs of 5 minutes are over 100 MB.
		if kept*4 > 12<<20 {
			t.Errorf("%d minutes: %d bytes kept", minutes, kept*4)
		}
	}
	d := newCarryDeck(t, carrySong(carryLen)[1105:])
	slow := slowDecoder(t, 0)
	d.carry()
	if _, second := comparedStretches(carryLen, 3*carryRate); slow.kept == 0 || slow.kept > 3*(second[0][1]-second[0][0]) {
		t.Fatalf("kept %d samples of the last file", slow.kept)
	}
}

// What could not be told about a pair is kept too: it is not decoded at every load of that song.
func TestStemsCarryHearsAPairOnce(t *testing.T) {
	other := carrySong(carryLen)
	r := rand.New(rand.NewPCG(9, 9))
	for i := range other {
		other[i] = int16(r.IntN(40000) - 20000)
	}
	d := newCarryDeck(t, other)
	slow := slowDecoder(t, 0)
	for range 3 {
		d.carry()
		d.s.stemsEar.running.Wait()
	}
	if slow.count() != 2 || d.statements() != "" {
		t.Fatalf("decoded %d times in three loads, want the two files once", slow.count())
	}
	// The copy made anew is another pair.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(d.copyPath, later, later); err != nil {
		t.Fatal(err)
	}
	d.carry()
	d.s.stemsEar.running.Wait()
	if slow.count() != 4 {
		t.Fatalf("decoded %d times, want the new copy heard", slow.count())
	}
}

// Two decks ask for two songs at once: one is heard after the other, and both have theirs at the next load.
func TestStemsCarryHearsOneSongAtATime(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen)[1105:])
	// A second prepared song with its copy, in the same libraries; its file has another size.
	const uri = "streaming://TIDAL/Track/77640620"
	song := append(slices.Clone(carrySong(carryLen + 4000)[4000:]), 1, 2, 3)
	stream := filepath.Join(shadowDataRoot, "downloads/TIDAL/0123456789012345678901234567890123456789.wav")
	second := filepath.Join(shadowDataRoot, "enginex/Stream/Stems/official-tidal-77640620/Other Artist - Second Plain Track.wav")
	carryWAV(t, stream, song)
	carryWAV(t, second, song[2000:])
	d.exec(t, d.prepared, "INSERT INTO Track(id, path, uri, isAnalyzed, fileBytes) VALUES(5, ?, ?, 1, ?)", uri, uri, 44+2*len(song))
	d.exec(t, d.prepared, "INSERT OR REPLACE INTO PerformanceData(trackId, trackData, beatData, quickCues, loops) VALUES(5,?,?,?,?)",
		carryTrackData(t, len(song)), carryBeats(t, len(song), 0), carryCues(t, map[int]float64{1: 90000}, 0, false), carryLoops(nil))
	slow := slowDecoder(t, 500*time.Millisecond)
	stemsCarryAnswer = 200 * time.Millisecond
	load := func() {
		var both sync.WaitGroup
		both.Add(2)
		go func() { defer both.Done(); d.carry() }()
		go func() {
			defer both.Done()
			d.s.carryPrepared(context.Background(), []string{uri}, "tidal-77640620", second, nil)
		}()
		both.Wait()
	}
	load()
	d.s.stemsEar.running.Wait()
	if slow.most != 1 {
		t.Fatalf("%d files were decoded at once", slow.most)
	}
	calls := slow.count()
	stemsCarryAnswer = time.Minute
	load()
	if slow.count() != calls {
		t.Fatalf("decoded again at the next load: %d more", slow.count()-calls)
	}
	if d.statements() == "" {
		t.Fatal("nothing for the first song")
	}
	if b, _ := os.ReadFile(filepath.Join(stemsCarryDir, stemsCarryKey(second))); len(b) == 0 {
		t.Fatal("nothing for the second song")
	}
}

// The comparison waits while a deck loads or the screen is browsed, as the other background decoding does.
func TestStemsCarryWaitsForTheScreen(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen)[1105:])
	stemsCarryAnswer = 100 * time.Millisecond
	stop := make(chan struct{})
	var browsing sync.WaitGroup
	browsing.Add(1)
	d.s.MarkUIBusy("browse")
	go func() {
		defer browsing.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
				d.s.MarkUIBusy("browse")
			}
		}
	}()
	d.carry()
	finished := make(chan struct{})
	go func() { d.s.stemsEar.running.Wait(); close(finished) }()
	select {
	case <-finished:
		t.Fatal("heard while the screen was browsed")
	case <-time.After(1500 * time.Millisecond):
	}
	close(stop)
	browsing.Wait()
	select {
	case <-finished:
	case <-time.After(time.Minute):
		t.Fatal("not heard after the screen was quiet")
	}
	d.carry()
	row, _ := d.read(t)
	d.wants(t, row, -1105)
}

func TestStemsCarryKeepsTheOriginalWork(t *testing.T) {
	for _, change := range []string{"new library", "new row", "blank copy", "rollback", "rollback before analysis", "different cue and grid", "loop switch"} {
		t.Run(change, func(t *testing.T) {
			d := newCarryDeck(t, carrySong(carryLen))
			blank := func(cue, grid float64) {
				d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=1",
					carryTrackData(t, carryLen), carryBeats(t, carryLen, grid), carryCues(t, nil, cue, cue > 0), carryLoops(nil))
				d.exec(t, d.own, "UPDATE Track SET isAnalyzed=1 WHERE id=1")
			}
			was := d.row(t, true)
			switch change {
			case "rollback", "rollback before analysis":
				if change == "rollback" {
					blank(0, 0)
				}
				d.carry()
				d.exec(t, d.own, "BEGIN")
				d.fill(t, d.own, stemsCarryKey(d.copyPath), "uuid-own", 1)
				d.exec(t, d.own, "ROLLBACK")
			case "different cue and grid", "loop switch":
				blank(99999, 500)
				d.loadCopy(t)
				d.djSets(t, false, 1, 40000)
			default:
				d.loadCopy(t)
				d.carry()
				blank(0, 0)
				if change == "new library" {
					d.exec(t, d.own, "UPDATE Information SET uuid='uuid-new'")
				}
				if change == "new row" {
					path := d.row(t, false).path
					d.exec(t, d.own, "DELETE FROM Track WHERE id=1")
					d.exec(t, d.own, "INSERT INTO Track(id, path, filename, isAnalyzed) VALUES(8, ?, ?, 1)", path, filepath.Base(path))
					d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=?, quickCues=?, loops=? WHERE trackId=8",
						carryTrackData(t, carryLen), carryBeats(t, carryLen, 0), carryCues(t, nil, 0, false), carryLoops(nil))
				}
				d.carry()
			}
			d.s.carryBack(d.copyPath)
			if change == "loop switch" {
				d.exec(t, d.prepared, "UPDATE PerformanceData SET activeOnLoadLoops=1 WHERE trackId=4")
			}
			got := d.loadStream(t)
			if strings.HasPrefix(change, "rollback") {
				if !stemsMarked(stemsCarryKeys(d.copyPath), d.row(t, false)) || d.statements() != "" {
					t.Fatal("expected only the receipt after rollback")
				}
				if retry := hotOf(t, d.loadCopy(t)); !reflect.DeepEqual(retry, carryHot) {
					t.Errorf("the receipt stopped the next handover: %v", retry)
				}
			}
			if change == "loop switch" && got.activeLoops.Float64 != 1 {
				t.Errorf("active loops %v, want 1", got.activeLoops)
			}
			hot, cue, loops, grid := prepared(t, got)
			want, start, saved, beat := prepared(t, was)
			if change == "different cue and grid" || change == "loop switch" {
				want[1] = 40000
			}
			if !reflect.DeepEqual(hot, want) || !reflect.DeepEqual(loops, saved) || cue != start || grid != beat {
				t.Fatalf("got pads %v loops %v cue %v grid %v, want %v %v %v %v", hot, loops, cue, grid, want, saved, start, beat)
			}
		})
	}
}

func TestStemsCarryFindsTheSameFileWhileListening(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	link := filepath.Join(t.TempDir(), "again.wav")
	if err := os.Link(d.copyPath, link); err != nil {
		t.Fatal(err)
	}
	source := d.row(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // another song occupies the listener for the entire load
	d.s.stemsEar.turn = make(chan struct{}, 1)
	d.s.stemsEar.turn <- struct{}{}
	defer func() { <-d.s.stemsEar.turn }()
	if _, ok := d.s.soundOfPair(ctx, source, nil, d.copyPath, []string{d.stream, link}); !ok {
		t.Fatal("a hard link after another candidate waited for the listener")
	}
}

func TestStemsCarryReusesWhatWasHeard(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen)[1105:])
	row := d.row(t, true)
	other := filepath.Join(t.TempDir(), "another.wav")
	carryWAV(t, other, carrySong(carryLen))
	before, ok := d.s.soundOfPair(t.Context(), row, nil, d.copyPath, []string{d.stream})
	if !ok || before.shift != -1105 {
		t.Fatal(before, ok)
	}
	if after, ok := d.s.soundOfPair(t.Context(), row, nil, d.copyPath, []string{d.stream, other}); !ok || after != before {
		t.Fatal(after, ok)
	}
	if n := len(d.s.stemsEar.pairs); n != 1 {
		t.Fatalf("%d comparisons after an unrelated download", n)
	}
}

func TestStemsCarryRemembersAClearWhenTheSoundDiffers(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.carry()
	d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=?, loops=?, trackData=? WHERE trackId=1",
		carryCues(t, nil, 120007, true), carryLoops(nil), carryTrackData(t, carryLen))
	d.djSets(t, true, 1, 55000)
	other := carrySong(carryLen)
	slices.Reverse(other)
	carryWAV(t, d.copyPath, other)
	d.carry()
	if note := loadStemsPair(d.copyPath); note == nil || note.Base.Copy.Hot != [8]string{} || note.Base.Copy.Loops != [8]string{} {
		t.Fatal("the failed comparison forgot that the copy was empty")
	}
}

func TestStemsCarryRechecksTheReplacedStream(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen)[1105:])
	other := carrySong(carryLen)
	slices.Reverse(other)
	carryWAV(t, d.stream, other)
	d.carry()
	if d.statements() != "" {
		t.Fatal("accepted another recording")
	}
	carryWAV(t, d.stream, carrySong(carryLen))
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(d.stream, later, later); err != nil {
		t.Fatal(err)
	}
	d.carry()
	if d.statements() == "" {
		t.Fatal("kept the refusal after the original stream returned")
	}
}

func TestStemsCarryWaitsOnlyItsBudgetForEqualFiles(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	was := compareStemsAudio
	release, started := make(chan struct{}), make(chan struct{})
	compareStemsAudio = func(a, b string) (bool, error) {
		close(started)
		<-release
		return was(a, b)
	}
	defer func() {
		close(release)
		d.s.stemsEar.running.Wait()
		compareStemsAudio = was
	}()
	stemsCarryAnswer = 250 * time.Millisecond
	done := make(chan struct{})
	go func() { d.carry(); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no comparison")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("the answer still waits for the byte comparison")
		close(release)
		release = make(chan struct{})
		<-done
	}
}

func TestStemsCarryOnlyChangesTheEditedPads(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.carry()
	// A fresh analysis loses the copy's pads. A new pad set afterwards is an addition.
	d.exec(t, d.own, "UPDATE PerformanceData SET quickCues=?, loops=? WHERE trackId=1",
		carryCues(t, nil, 0, false), carryLoops(nil))
	d.carry()
	d.djSets(t, false, 5, 80000)
	d.exec(t, d.own, "UPDATE PerformanceData SET loops=?, activeOnLoadLoops=4 WHERE trackId=1",
		carryLoops(map[int][2]float64{4: {30000, 60000}}))
	d.s.carryBack(d.copyPath)
	got := d.loadStream(t)
	hot, _, loops, _ := prepared(t, got)
	if len(hot) != 4 || hot[5] != 80000 || len(loops) != 3 || loops[4][0] != 30000 || got.activeLoops.Float64 != 4 {
		t.Fatalf("pads %v loops %v active %v", hot, loops, got.activeLoops)
	}
}

func TestStemsCarryNeverMixesSampleRates(t *testing.T) {
	d := newCarryDeck(t, carrySong(carryLen))
	d.loadCopy(t)
	d.carry()
	at96 := func(blob []byte) []byte {
		raw, err := enginedb.QUncompress(blob, 65536)
		if err != nil {
			t.Fatal(err)
		}
		binary.BigEndian.PutUint64(raw, math.Float64bits(96000))
		return qz(t, raw)
	}
	d.exec(t, d.prepared, "UPDATE PerformanceData SET trackData=?, beatData=? WHERE trackId=4",
		at96(carryTrackData(t, 8*96000)), at96(carryBeats(t, 8*96000, 0)))
	d.djSets(t, false, 1, 44100)
	d.s.carryBack(d.copyPath)
	if got := hotOf(t, d.loadStream(t)); !reflect.DeepEqual(got, carryHot) {
		t.Fatalf("44.1 kHz cue written at 96 kHz: %v", got)
	}
}

func TestStemsCarryCopyAnalysisGuard(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed=%v", changed), func(t *testing.T) {
			d := newCarryDeck(t, carrySong(carryLen))
			d.exec(t, d.own, "UPDATE PerformanceData SET trackData=?, beatData=? WHERE trackId=1", d.source.track, d.source.beat)
			d.carry()
			if d.statements() == "" {
				t.Fatal("no initial carry statement")
			}
			if changed {
				other := carryTrackData(t, carryLen+1)
				d.exec(t, d.own, "UPDATE PerformanceData SET trackData=? WHERE trackId=1", other)
			}
			d.fill(t, d.own, stemsCarryKey(d.copyPath), "uuid-own", 1)
			row := d.row(t, false)
			if changed && len(row.cues) != 0 {
				t.Fatal("analysis mismatch wrote cues")
			}
			if !changed && len(row.cues) == 0 {
				t.Fatal("matching analysis did not write cues")
			}
		})
	}
}
