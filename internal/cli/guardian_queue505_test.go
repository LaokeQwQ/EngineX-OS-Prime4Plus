package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "unsafe" // for the linkname below

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// How long a mount heal looks at the places of a healthy library's songs. A slow card is through
// 128 of them in that time; a test sets it so low that it is through 64.
//
//go:linkname cleanPathProbeCap github.com/Cd1s/EngineX-OS/pkg/dbhealer.cleanPathProbeCap
var cleanPathProbeCap time.Duration

// queue505 is a card like the one of the report in #505: 632 songs, 587 of them with a queued
// Traktor import that replaces what Engine has, 553 with hot cues, 23 at 48 kHz.
type queue505 struct {
	t             *testing.T
	mount, db     string
	songs, queued int
}

func (q queue505) rate(id int) int {
	if id%25 == 0 {
		return 48000
	}
	return 44100
}

func (q queue505) delta(id int) int { return []int{0, 529, 1105, 1105}[id%4] }
func (q queue505) cues(id int) bool { return id%17 != 0 }
func (q queue505) path(id int) string {
	return fmt.Sprintf("../Music/Folder %02d/Song %05d.mp3", id%40, id)
}
func (q queue505) queue() string { return filepath.Join(filepath.Dir(q.db), "enginex-pending.json") }

func newQueue505(t *testing.T, mount string, songs, queued int) queue505 {
	t.Helper()
	q := queue505{t: t, mount: mount, db: filepath.Join(mount, "Engine Library", "Database2", "m.db"), songs: songs, queued: queued}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.MkdirAll(filepath.Dir(q.db), 0o755))
	empty, _, _ := testlibrary.Create(t)
	b, err := os.ReadFile(empty)
	check(err)
	check(os.WriteFile(q.db, b, 0o644))
	db, err := sql.Open("sqlite", q.db+"?_pragma=synchronous(OFF)")
	check(err)
	defer db.Close()
	tx, err := db.Begin()
	check(err)
	mp3 := tf.TraktorMP3(nil, 40, 576)
	rnd := rand.New(rand.NewSource(505))
	for d := range 40 {
		check(os.MkdirAll(filepath.Join(mount, "Music", fmt.Sprintf("Folder %02d", d)), 0o755))
	}
	for id := 1; id <= songs; id++ {
		check(os.WriteFile(filepath.Join(mount, "Engine Library", filepath.FromSlash(q.path(id))), mp3, 0o644))
		wave := make([]byte, 3*1024)
		rnd.Read(wave)
		p, err := enginedb.EncodePerformance(rekordbox.Track{SampleRate: q.rate(id), Duration: 300, BPM: 124.9},
			&rekordbox.Analysis{Beats: []rekordbox.Beat{{Number: 1, BPM: 124.9, TimeMS: 20}}, Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: wave}}})
		check(err)
		_, err = tx.Exec(`INSERT INTO Track(id,path,filename,title,artist,fileBytes,isAnalyzed,key,bpmAnalyzed) VALUES(?,?,?,?,'Somebody',?,1,3,124.9)`,
			id, q.path(id), filepath.Base(q.path(id)), fmt.Sprintf("Song %d", id), len(mp3))
		check(err)
		_, err = tx.Exec(`UPDATE PerformanceData SET trackData=?,overviewWaveFormData=?,beatData=?,quickCues=?,loops=? WHERE trackId=?`,
			p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops, id)
		check(err)
	}
	check(tx.Commit())
	var pending enginedb.Pending
	for id := 1; id <= queued; id++ {
		e := enginedb.PendingTraktor{TrackID: int64(id), Path: q.path(id), Tag: fmt.Sprintf("%064x", id), Delta: q.delta(id), Rate: q.rate(id), BPM: q.bpm(id), Overwrite: true}
		grid, key := q.gridMS(id), id%24
		e.GridMS, e.Key = &grid, &key
		if q.cues(id) {
			p, err := enginedb.EncodePerformanceOnDemand(rekordbox.Track{SampleRate: e.Rate, StartOffsetSamples: e.Delta, SampleCount: uint64(e.Rate) * 3600},
				&rekordbox.Analysis{Cues: []rekordbox.Cue{{HotCue: 2, TimeMS: uint32(30000 + id)}, {HotCue: 3, TimeMS: uint32(60000 + id), EndMS: uint32(64000 + id), Loop: true}, {HotCue: 8, TimeMS: uint32(230000 + id)}}})
			check(err)
			e.QuickCues, e.Loops = p.QuickCues, p.Loops
		}
		pending.Traktor = append(pending.Traktor, e)
	}
	// As the version of the report wrote it.
	b, err = json.MarshalIndent(map[string]any{"traktor": pending.Traktor}, "", "  ")
	check(err)
	check(os.WriteFile(q.queue(), b, 0o644))
	return q
}

func (q queue505) gridMS(id int) float64 { return 36.88 + float64(id%200) }
func (q queue505) bpm(id int) float64    { return 118 + float64(id%25) }

// insert is one insertion of the card, with the time and the flags of the mount hook, and returns the
// journal's line.
func (q queue505) insert() string {
	q.t.Helper()
	var out, errOut bytes.Buffer
	ui, err := os.MkdirTemp("", "queue505-ui")
	if err != nil {
		q.t.Fatal(err)
	}
	defer os.RemoveAll(ui)
	if code := Guardian([]string{"--heal-mount", q.mount, "--data-only", "--timeout", "13715ms", "--ui-dir", ui}, &out, &errOut); code != 0 {
		q.t.Fatalf("guardian exited %d: %s", code, &errOut)
	}
	return errOut.String()
}

// rows returns every value of the songs' rows that is not a time of editing, by song.
func (q queue505) rows() map[int]string {
	q.t.Helper()
	db, err := sql.Open("sqlite", q.db)
	if err != nil {
		q.t.Fatal(err)
	}
	defer db.Close()
	out := map[int]string{}
	res, err := db.Query(`SELECT t.id, t.path, t.title, t.artist, t.key, t.bpmAnalyzed, t.isAnalyzed, t.albumArtId, t.rating, p.trackData, p.overviewWaveFormData, p.beatData, p.quickCues, p.loops FROM Track t LEFT JOIN PerformanceData p ON p.trackId=t.id`)
	if err != nil {
		q.t.Fatal(err)
	}
	defer res.Close()
	for res.Next() {
		v := make([]any, 14)
		dst := make([]any, 14)
		for i := range v {
			dst[i] = &v[i]
		}
		if err := res.Scan(dst...); err != nil {
			q.t.Fatal(err)
		}
		out[int(v[0].(int64))] = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%#v", v)))
	}
	if err := res.Err(); err != nil {
		q.t.Fatal(err)
	}
	return out
}

// imported reads the cues, the loop, the grid and the key of the first n queued songs back and says
// how many have what their entry asks for.
func (q queue505) imported(n int) (ok int, first string) {
	q.t.Helper()
	db, err := sql.Open("sqlite", q.db)
	if err != nil {
		q.t.Fatal(err)
	}
	defer db.Close()
	for id := 1; id <= n; id++ {
		var cues, loops, beats []byte
		var key sql.NullInt64
		var bpm float64
		if err := db.QueryRow(`SELECT p.quickCues,p.loops,p.beatData,t.key,t.bpmAnalyzed FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, id).Scan(&cues, &loops, &beats, &key, &bpm); err != nil {
			q.t.Fatal(err)
		}
		if why := q.wrong(id, cues, loops, beats, key.Int64, bpm); why == "" {
			ok++
		} else if first == "" {
			first = fmt.Sprintf("song %d: %s", id, why)
		}
	}
	return ok, first
}

func (q queue505) wrong(id int, cues, loops, beats []byte, key int64, bpm float64) string {
	rate := float64(q.rate(id))
	at := func(ms float64) float64 { return ms*rate/1000 - float64(q.delta(id)) }
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	raw, err := enginedb.QUncompress(cues, 64<<10)
	if err != nil || len(raw) != 129 {
		return fmt.Sprintf("hot cues: %d bytes, %v", len(raw), err)
	}
	pads := [8]float64{-1, -1, -1, -1, -1, -1, -1, -1}
	if q.cues(id) {
		pads[1], pads[7] = at(float64(30000+id)), at(float64(230000+id))
		pads[2] = -1 // the loop is a saved loop, not a cue
	}
	for i, want := range pads {
		if got := math.Float64frombits(binary.BigEndian.Uint64(raw[8+i*13+1:])); !near(got, want) && i != 2 {
			return fmt.Sprintf("pad %d at %v, want %v", i+1, got, want)
		}
	}
	if q.cues(id) {
		start, end := math.Float64frombits(binary.LittleEndian.Uint64(loops[8+2*23+1:])), math.Float64frombits(binary.LittleEndian.Uint64(loops[8+2*23+9:]))
		if !near(start, at(float64(60000+id))) || !near(end, at(float64(64000+id))) {
			return fmt.Sprintf("loop %v to %v", start, end)
		}
	}
	grid, err := enginedb.QUncompress(beats, 8<<20)
	if err != nil {
		return err.Error()
	}
	// 17 bytes of head, then the default grid: count, and markers of position, beat, beats to the next.
	m := grid[17+8:]
	p0, b0, n := math.Float64frombits(binary.LittleEndian.Uint64(m)), int64(binary.LittleEndian.Uint64(m[8:])), float64(binary.LittleEndian.Uint32(m[16:]))
	p1 := math.Float64frombits(binary.LittleEndian.Uint64(m[24:]))
	spb := (p1 - p0) / n
	if anchor := p0 - float64(b0)*spb; !near(anchor, at(q.gridMS(id))) || math.Abs(60*rate/spb-q.bpm(id)) > 1e-3 {
		return fmt.Sprintf("grid from %v at %v BPM, want %v at %v", anchor, 60*rate/spb, at(q.gridMS(id)), q.bpm(id))
	}
	if key != int64(id%24) || math.Abs(bpm-q.bpm(id)) > 1e-6 {
		return fmt.Sprintf("key %d, BPM %v", key, bpm)
	}
	return ""
}

// #505, the report of 2026-12-25: 587 songs were queued, the card was inserted again and again, and
// nothing arrived. The check of the songs' places stops at its own limit, long before the insertion's
// time is over, and everything behind it was put off, the DJ's edits among it.
func TestGuardianAppliesQueuedEditsBeforeTheUnfinishedPathPass(t *testing.T) {
	limit := cleanPathProbeCap
	cleanPathProbeCap = time.Nanosecond
	t.Cleanup(func() { cleanPathProbeCap = limit })
	q := newQueue505(t, t.TempDir(), 632, 587)
	queue, err := os.ReadFile(q.queue())
	if err != nil {
		t.Fatal(err)
	}
	before := q.rows()
	line := q.insert()
	if ok, first := q.imported(q.queued); ok != q.queued {
		t.Fatalf("after one insertion %d of %d queued songs have their cues, loop, grid and key (%s)\n%s", ok, q.queued, first, line)
	}
	if _, err := os.Stat(q.queue()); !os.IsNotExist(err) {
		t.Fatalf("the queue is still there: %v", err)
	}
	// The place check really was not done, and that no longer holds the library's upkeep up.
	if !strings.Contains(line, "queued-edits: applied=587") || !strings.Contains(line, "remaining=568") ||
		strings.Contains(line, "mount budget") || strings.Contains(line, "library: not run") || strings.Contains(line, "history: not run (put") || strings.Contains(line, "mp3-grids: not run") {
		t.Fatalf("the journal: %s", line)
	}
	after := q.rows()
	for id := q.queued + 1; id <= q.songs; id++ {
		if after[id] != before[id] {
			t.Fatalf("song %d has no queued edit and was changed", id)
		}
	}
	// The same queue once more: a card pulled out after the write, before the queue was gone.
	if err := os.WriteFile(q.queue(), queue, 0o644); err != nil {
		t.Fatal(err)
	}
	q.insert()
	for id, row := range q.rows() {
		if row != after[id] {
			t.Fatalf("applied a second time, song %d changed", id)
		}
	}
	if _, err := os.Stat(q.queue()); !os.IsNotExist(err) {
		t.Fatalf("the queue is still there after the second time: %v", err)
	}
}

func TestGuardianRecoversDamagedRowBeforeApplyingQueuedHotCue(t *testing.T) {
	for _, field := range []string{"trackData", "quickCues"} {
		t.Run(field, func(t *testing.T) {
			q := newQueue505(t, t.TempDir(), 25, 0)
			q.insert() // establish a verified snapshot of the 48 kHz track
			posMS := 10000.0
			if err := enginedb.QueuePending(context.Background(), q.mount, func(p *enginedb.Pending) {
				p.HotCues = []enginedb.PendingCue{{TrackID: 25, Index: 0, Label: "mine", Color: "#123456", PositionMS: &posMS}}
			}); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", q.db)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE PerformanceData SET `+field+`=? WHERE trackId=25`, []byte{0, 0, 0, 9, 1}); err != nil {
				db.Close()
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			q.insert()
			if enginedb.HasPending(q.mount) {
				t.Fatalf("queued cue was not consumed after recovering %s", field)
			}
			db, err = sql.Open("sqlite", q.db)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var trackData, cues []byte
			if err := db.QueryRow(`SELECT trackData,quickCues FROM PerformanceData WHERE trackId=25`).Scan(&trackData, &cues); err != nil {
				t.Fatal(err)
			}
			raw, err := enginedb.QUncompress(trackData, 4096)
			if err != nil || len(raw) < 8 {
				t.Fatalf("trackData after %s recovery: len=%d err=%v", field, len(raw), err)
			}
			if rate := math.Float64frombits(binary.BigEndian.Uint64(raw)); rate != 48000 {
				t.Fatalf("trackData after %s recovery: rate=%v, want 48000", field, rate)
			}
			cueRaw := mustCueRaw(t, cues)
			if got := math.Float64frombits(binary.BigEndian.Uint64(cueRaw[8+1+int(cueRaw[8]):])); got != 480000 {
				t.Fatalf("cue after %s recovery: %v samples, want 480000", field, got)
			}
		})
	}
}

func mustCueRaw(t *testing.T, cues []byte) []byte {
	t.Helper()
	raw, err := enginedb.QUncompress(cues, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Engine's start runs the internal library through these flags and no others. Edits queued for it
// were never applied.
func TestGuardianAppliesQueuedEditsToTheInternalLibraryBeforeEngineStarts(t *testing.T) {
	q := newQueue505(t, t.TempDir(), 40, 30)
	var out, errOut bytes.Buffer
	if code := Guardian([]string{"--heal-mount", q.mount, "--normalize-reserve", "--fix-mp3-grids", "--timeout", "10s", "--ui-dir", t.TempDir()}, &out, &errOut); code != 0 {
		t.Fatalf("guardian exited %d: %s", code, &errOut)
	}
	if ok, first := q.imported(q.queued); ok != q.queued {
		t.Fatalf("%d of %d queued songs were imported (%s)\n%s", ok, q.queued, first, &errOut)
	}
	if _, err := os.Stat(q.queue()); !os.IsNotExist(err) {
		t.Fatalf("the queue is still there: %v", err)
	}
}

// A damaged internal library is not written to; the queue stays and says why.
func TestGuardianKeepsQueuedEditsOfADamagedInternalLibrary(t *testing.T) {
	q := newQueue505(t, t.TempDir(), 40, 30)
	b, err := os.ReadFile(q.db)
	if err != nil {
		t.Fatal(err)
	}
	copy(b[len(b)-4096*20:], bytes.Repeat([]byte{0xA5}, 4096*10))
	if err := os.WriteFile(q.db, b, 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	Guardian([]string{"--heal-mount", q.mount, "--normalize-reserve", "--timeout", "10s", "--ui-dir", t.TempDir()}, &out, &errOut)
	now, err := os.ReadFile(q.db)
	if err != nil || !bytes.Equal(now, b) {
		t.Fatalf("the damaged library was written to (%v)", err)
	}
	counts, note, err := enginedb.ReadPendingState(q.mount)
	if err != nil || counts.Traktor != q.queued || note == nil || note.Why != enginedb.PendingDamaged && note.Why != enginedb.PendingNotReady {
		t.Fatalf("queue %+v, note %+v, %v\n%s", counts, note, err, &errOut)
	}
}

// The journal says how many edits are left and why, and why there was no run at all.
func TestHealLogSaysWhatIsLeftOfTheQueue(t *testing.T) {
	for want, h := range map[string]healLog{
		"; queued-edits: applied=128 left=459 (1.5s) the mount's time ended, goes on at the next mount;": {queuedRan: true, queued: 128, queuedLeft: 459, queuedTook: 1500 * time.Millisecond, queuedWhy: queuedWhyText(enginedb.PendingTime, "")},
		"; queued-edits: not run (the library failed its check);":                                        {queuedWhy: queuedWhyText(enginedb.PendingDamaged, "")},
	} {
		if line := h.line(); !strings.Contains(line, want) || !strings.Contains(line, "deferred: queued-edits (") {
			t.Errorf("want %q in %s", want, line)
		}
	}
}
