package webui

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// writeBarredWAV writes a 16-bit mono 44.1 kHz WAV of the barred test track used by the
// BeatGridX tests: 128 BPM, first downbeat at 0.45 s.
func writeBarredWAV(t *testing.T, path string, seconds float64) {
	t.Helper()
	writeBarredWAVBPM(t, path, 128.0, seconds)
}

func writeBarredWAVBPM(t *testing.T, path string, bpm, seconds float64) {
	t.Helper()
	a := synthBarredTestTrack(44100, bpm, 0.45, seconds)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+2*len(a.Samples)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint32(44100))
	binary.Write(&b, binary.LittleEndian, uint32(44100*2))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(2*len(a.Samples)))
	for _, v := range a.Samples {
		iv := int(math.Round(float64(v) * 32767))
		iv = max(-32768, min(32767, iv))
		binary.Write(&b, binary.LittleEndian, int16(iv))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// harnessDB opens the fixture library the way the analyzer opens it (pkg/analyzer/library.go,
// busy_timeout(1500)), so a test's own query waits out a write of the job under test instead of
// failing with SQLITE_BUSY under load (TestPendingBatchRestartAndFirstLoad, 5.4.0.4 r2).
func harnessDB(t *testing.T, mdb string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?_pragma=busy_timeout(1500)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

type analyzerHarness struct {
	t    *testing.T
	srv  *httptest.Server
	jobs *Jobs
	lib  *analyzer.Library
	db   *sql.DB
	root string
}

// noOtherTestsDecks gives the test a place of its own for stream-sync's record of the decks. The record stands for 10 s in a
// place all tests of the process share, and some 40 of them (shadow, peer, console, share, clock) post a deck that plays
// or loads: whatever makes way for the decks would wait for one of theirs. What listens calls this, and so does a test
// that leaves a deck loading (that stops every library job). On a player there is one stream-sync and one record.
func noOtherTestsDecks(t *testing.T) {
	t.Helper()
	t.Cleanup(bridge.SetPriorityDirForTest(t.TempDir()))
}

func newAnalyzerHarness(t *testing.T) *analyzerHarness {
	t.Helper()
	noOtherTestsDecks(t)
	mdb, root, _ := testlibrary.Create(t)
	db := harnessDB(t, mdb)
	lib, err := analyzer.OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.Close() })
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: lib})
	t.Cleanup(j.Close)
	s := New(Config{AccessToken: "test", UIDir: t.TempDir(), StateDir: t.TempDir()}, j)
	t.Cleanup(func() { s.Close() })
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return &analyzerHarness{t: t, srv: srv, jobs: j, lib: lib, db: db, root: root}
}

func (h *analyzerHarness) setAnalysisEngine(name string) {
	h.t.Helper()
	if code, v := uiPost(h.t, h.srv.URL, "analyzer="+name); code != 200 || v.Analyzer != name {
		h.t.Fatalf("set analyzer %s: %d %+v", name, code, v)
	}
}

func (h *analyzerHarness) run(body map[string]any) libraryAnalyzeStatus {
	h.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := h.srv.Client().Post(h.srv.URL+libraryAnalyzeRoute, "application/json", bytes.NewReader(b))
	if err != nil {
		h.t.Fatal(err)
	}
	var queued libraryAnalyzeStatus
	json.NewDecoder(resp.Body).Decode(&queued)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || queued.ID == "" {
		h.t.Fatalf("queue response %d %+v", resp.StatusCode, queued)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := h.srv.Client().Get(h.srv.URL + libraryAnalyzeRoute + "/" + queued.ID)
		if err != nil {
			h.t.Fatal(err)
		}
		var st libraryAnalyzeStatus
		json.NewDecoder(resp.Body).Decode(&st)
		resp.Body.Close()
		switch st.State {
		case "done", "done-with-errors", "error", "canceled":
			return st
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("job timeout: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// importAnalyzed puts a file into the library as a track that Engine (or rekordbox) already analyzed.
func (h *analyzerHarness) importTrack(rel, playlist string) string {
	h.t.Helper()
	path := filepath.Join(h.root, filepath.FromSlash(rel))
	writeBarredWAV(h.t, path, 12)
	_, res, err := analyzer.AnalyzeFile(path, analyzer.Options{})
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.lib.Import(context.Background(), analyzer.Import{Path: path, Playlist: playlist, Result: res}); err != nil {
		h.t.Fatal(err)
	}
	return path
}

// rowDigest is a digest of every Track and PerformanceData column of one track path.
func (h *analyzerHarness) rowDigest(enginePath string) string {
	h.t.Helper()
	sum := sha256.New()
	for _, q := range []string{`SELECT * FROM Track WHERE path=?`, `SELECT p.* FROM PerformanceData p JOIN Track t ON t.id=p.trackId WHERE t.path=?`} {
		rows, err := h.db.Query(q, enginePath)
		if err != nil {
			h.t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				h.t.Fatal(err)
			}
			fmt.Fprintf(sum, "%q|", vals)
		}
		rows.Close()
	}
	return fmt.Sprintf("%x", sum.Sum(nil))
}

func (h *analyzerHarness) blobs(enginePath string) (track, overview, beats []byte, key int, bpm float64) {
	h.t.Helper()
	err := h.db.QueryRow(`SELECT p.trackData,p.overviewWaveFormData,p.beatData,t.key,t.bpmAnalyzed FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.path=?`, enginePath).Scan(&track, &overview, &beats, &key, &bpm)
	if err != nil {
		h.t.Fatal(err)
	}
	return
}

// The analyzer is one setting: the deck and the Web Console read and write the same value.
func TestAnalysisEngineSettingDefaultPersistsAndIsShared(t *testing.T) {
	dir := t.TempDir()
	jobs := NewJobs(Pipeline{})
	defer jobs.Close()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, jobs)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	// Nothing configured: stock Engine. A Jobs with no setting source also means Engine.
	if v := ui.loadUI(); v.Analyzer != "engine" || v.AIBeatgrid || jobs.beatGridXSelected() {
		t.Fatalf("default must be Engine: %+v", v)
	}
	if bare := NewJobs(Pipeline{}); bare.beatGridXSelected() {
		t.Fatal("a Jobs without a setting must mean Engine")
	} else {
		bare.Close()
	}
	code, v := uiPost(t, srv.URL, "analyzer=beatgridx")
	if code != 200 || v.Analyzer != "beatgridx" || !v.AIBeatgrid || !jobs.beatGridXSelected() {
		t.Fatalf("beatgridx: %d %+v", code, v)
	}
	if v := ui.loadUI(); v.Analyzer != "beatgridx" || !jobs.beatGridXSelected() {
		t.Fatalf("reload: %+v", v)
	}
	code, v = uiPost(t, srv.URL, "analyzer=engine")
	if code != 200 || v.Analyzer != "engine" || v.AIBeatgrid || jobs.beatGridXSelected() {
		t.Fatalf("engine: %d %+v", code, v)
	}
	// The line the deck and the hook read from settings.conf (analysis_engine) carries the choice; ai_beatgrid=0
	// keeps a downgrade to 5.4.0.2 on Engine.
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(b), "\nanalysis_engine=engine\n") || !strings.Contains(string(b), "\nai_beatgrid=0\n") {
		t.Fatalf("settings.conf: %q", b)
	}
	if v := ui.loadUI(); v.Analyzer != "engine" || jobs.beatGridXSelected() {
		t.Fatalf("reload: %+v", v)
	}
	// The older aiBeatgrid parameter writes the same value.
	if code, v := uiPost(t, srv.URL, "aiBeatgrid=1"); code != 200 || v.Analyzer != "beatgridx" || !jobs.beatGridXSelected() {
		t.Fatalf("aiBeatgrid=1: %d %+v", code, v)
	}
	// A stored unknown value means Engine.
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("analysis_engine=bogus\nai_beatgrid=maybe\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := ui.loadUI(); v.Analyzer != "engine" || jobs.beatGridXSelected() {
		t.Fatalf("unknown value must mean Engine: %+v", v)
	}
	if code, _ := uiPost(t, srv.URL, "analyzer=auto"); code != 400 {
		t.Fatalf("bad value: %d", code)
	}
}

// Four languages for the console strings, and the old two-state switch is gone.
func TestAnalysisEngineConsoleStringsInFourLanguages(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if strings.Contains(html, `data-toggle="aiBeatgrid"`) || strings.Contains(html, "tAIGrid") {
		t.Fatal("the AI Beatgrid switch must be replaced by the Analysis engine choice")
	}
	if !strings.Contains(html, `id="analyzer"`) || !strings.Contains(html, "analyzer:$('analyzer').value") {
		t.Fatal("console has no analyzer select wired to the shared setting")
	}
	entry := regexp.MustCompile(`(?m)^(\w+):\[((?:'(?:\\'|[^'])*'(?:,)?){4})\],?$`)
	found := map[string][]string{}
	for _, m := range entry.FindAllStringSubmatch(html, -1) {
		found[m[1]] = regexp.MustCompile(`'((?:\\'|[^'])*)'`).FindAllString(m[2], -1)
	}
	for _, k := range []string{"tAnalysisEngine", "sAnalysisEngine", "analyzerBGX", "analyzerEngine", "analyzePlaylistHint", "analyzePlaylistPh", "analyzePlaylistStart", "analyzePlaylistRequired", "analyzeSkippedNote", "analyzeLeftNote"} {
		v := found[k]
		if len(v) != 4 {
			t.Fatalf("%s has %d languages", k, len(v))
		}
		for i, s := range v {
			if len(s) <= 2 {
				t.Fatalf("%s language %d is empty", k, i)
			}
		}
	}
	if found["tAnalysisEngine"][0] != "'Analysis engine'" || !strings.Contains(found["tAnalysisEngine"][1], "分析引擎") || !strings.Contains(found["tAnalysisEngine"][3], "Motor de análisis") {
		t.Fatalf("title strings: %v", found["tAnalysisEngine"])
	}
}

// #290 with BeatGridX selected: BeatGridX's grid and BPM, the import path's key and waveform.
func TestFolderAnalyzeBeatGridXModeCommitsBeatGridXGrid(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx") // opt-in: Engine is the default
	path := filepath.Join(h.root, "Crate", "barred.wav")
	writeBarredWAV(t, path, 24)
	st := h.run(map[string]any{"path": filepath.Dir(path)})
	if st.State != "done" || st.Analyzed != 1 || st.Analyzer != "beatgridx" {
		t.Fatalf("job: %+v", st)
	}
	track, overview, beats, _, bpm := h.blobs("../Crate/barred.wav")
	_, bgx, err := h.jobs.analyzeFile(path, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	wt, wo, wb, err := analyzer.PerformanceBlobs(bgx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beats, wb) || !bytes.Equal(track, wt) || !bytes.Equal(overview, wo) {
		t.Fatal("committed blobs differ from the BeatGridX single-pass analysis")
	}
	if math.Abs(bpm-bgx.BPM) > 0.001 || math.Abs(bpm-128) > 0.2 {
		t.Fatalf("bpmAnalyzed=%.3f, BeatGridX=%.3f", bpm, bgx.BPM)
	}
	_, dsp, err := analyzer.AnalyzeFile(path, analyzer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, _, engineBeats, err := analyzer.PerformanceBlobs(dsp)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(beats, engineBeats) {
		t.Fatal("BeatGridX mode committed the older analyzer's grid")
	}
}

// With Engine selected #290 behaves exactly as before.
func TestFolderAnalyzeEngineModeKeepsTodaysOutput(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("engine")
	path := filepath.Join(h.root, "Crate", "barred.wav")
	writeBarredWAV(t, path, 24)
	st := h.run(map[string]any{"path": filepath.Dir(path)})
	if st.State != "done" || st.Analyzed != 1 || st.Analyzer != "engine" {
		t.Fatalf("job: %+v", st)
	}
	track, overview, beats, _, _ := h.blobs("../Crate/barred.wav")
	_, dsp, err := analyzer.AnalyzeFile(path, analyzer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wt, wo, wb, _ := analyzer.PerformanceBlobs(dsp)
	if !bytes.Equal(beats, wb) || !bytes.Equal(track, wt) || !bytes.Equal(overview, wo) {
		t.Fatal("Engine mode no longer commits today's analyzer output")
	}
}

// Already-analyzed, rekordbox and locked rows stay byte-identical in both modes, and switching the
// setting re-analyzes nothing.
func TestAnalyzeNeverTouchesAnalyzedRekordboxOrLockedRows(t *testing.T) {
	h := newAnalyzerHarness(t)
	engineRow := h.importTrack("Crate/engine.wav", "Imported")
	rbRow := h.importTrack("Crate/rekordbox.wav", "Imported")
	lockedRow := h.importTrack("Crate/locked.wav", "Imported")
	// rekordbox export: grid and BPM from the export; Engine's isAnalyzed flag is not set.
	if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0,pdbImportKey=5 WHERE path='../Crate/rekordbox.wav'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`UPDATE Track SET isBeatGridLocked=1,bpm=101,bpmAnalyzed=101.25 WHERE path='../Crate/locked.wav'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(`UPDATE PerformanceData SET quickCues=?,loops=? WHERE trackId=(SELECT id FROM Track WHERE path='../Crate/locked.wav')`, []byte("cue"), []byte("loop")); err != nil {
		t.Fatal(err)
	}
	paths := []string{"../Crate/engine.wav", "../Crate/rekordbox.wav", "../Crate/locked.wav"}
	before := map[string]string{}
	for _, p := range paths {
		before[p] = h.rowDigest(p)
	}
	for _, mode := range []string{"beatgridx", "engine", "beatgridx"} {
		h.setAnalysisEngine(mode)
		st := h.run(map[string]any{"path": filepath.Join(h.root, "Crate")})
		if st.State != "done" || st.Analyzed != 0 {
			t.Fatalf("%s job: %+v", mode, st)
		}
		for _, p := range paths {
			if got := h.rowDigest(p); got != before[p] {
				t.Fatalf("%s mode changed %s", mode, p)
			}
		}
	}
	_, _, _ = engineRow, rbRow, lockedRow
}

// One-click playlist Analyze: only the never-analyzed tracks, streaming rows reported, nothing else touched.
func TestPlaylistAnalyzePicksOnlyNeverAnalyzedTracks(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx") // opt-in: Engine is the default
	h.importTrack("Set/new1.wav", "Friday")
	h.importTrack("Set/new2.wav", "Friday")
	h.importTrack("Set/old.wav", "Friday")
	h.importTrack("Set/stream.wav", "Friday")
	h.importTrack("Set/outside.wav", "Other")
	for _, p := range []string{"new1", "new2", "stream", "outside"} {
		if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0 WHERE path=?`, "../Set/"+p+".wav"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.db.Exec(`UPDATE Track SET path='streaming://tidal/9' WHERE path='../Set/stream.wav'`); err != nil {
		t.Fatal(err)
	}
	keepOld, keepOutside := h.rowDigest("../Set/old.wav"), h.rowDigest("../Set/outside.wav")
	keepStream := h.rowDigest("streaming://tidal/9")
	st := h.run(map[string]any{"path": h.root, "playlist": "friday"})
	if st.State != "done" || st.Total != 2 || st.Analyzed != 2 || st.Unreachable != 1 || st.Note == "" || st.Analyzer != "beatgridx" {
		t.Fatalf("playlist job: %+v", st)
	}
	for _, p := range []string{"new1", "new2"} {
		var analyzed int
		var beats []byte
		if err := h.db.QueryRow(`SELECT t.isAnalyzed,p.beatData FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.path=?`, "../Set/"+p+".wav").Scan(&analyzed, &beats); err != nil || analyzed != 1 || len(beats) == 0 {
			t.Fatalf("%s not analyzed: %d %d %v", p, analyzed, len(beats), err)
		}
	}
	if h.rowDigest("../Set/old.wav") != keepOld || h.rowDigest("../Set/outside.wav") != keepOutside || h.rowDigest("streaming://tidal/9") != keepStream {
		t.Fatal("playlist Analyze touched a row outside the never-analyzed tracks of the playlist")
	}
	if st := h.run(map[string]any{"path": h.root, "playlist": "No such list"}); st.State != "error" {
		t.Fatalf("unknown playlist: %+v", st)
	}
}

// The single-track service core returns Engine's raw blobs, whichever analyzer is selected, and the
// same bytes that PerformanceBlobs qCompress'es into PerformanceData.
func TestAnalyzeTrackNativeReturnsEngineFormatBlobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "barred.wav")
	writeBarredWAV(t, path, 24)
	j := NewJobs(Pipeline{})
	defer j.Close()
	var grids [2][]byte
	for i, on := range []bool{true, false} {
		j.aiBeatgrid = func() bool { return on }
		a, err := j.AnalyzeTrackNative(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if a.Analyzer != analyzerName(on) || a.SampleRate != 44100 || a.Duration < 23 || a.BPM <= 0 {
			t.Fatalf("scalars: %+v", a)
		}
		tr, ov, bt := a.TrackData, a.Overview, a.BeatData
		if len(tr) != 68 || len(ov) != 3099 || len(bt) != 130 {
			t.Fatalf("blob lengths %d %d %d", len(tr), len(ov), len(bt))
		}
		if binary.BigEndian.Uint64(ov[:8]) != uint64(analyzer.OverviewEntries) || binary.BigEndian.Uint64(bt[17:25]) != 2 {
			t.Fatal("wrong byte order or entry count")
		}
		if math.Float64frombits(binary.BigEndian.Uint64(tr[:8])) != 44100 || binary.BigEndian.Uint64(tr[8:16]) != uint64(a.TotalSamples) {
			t.Fatal("trackData units")
		}
		_, res, err := j.analyzeLocalFile(path, nil, on)
		if err != nil {
			t.Fatal(err)
		}
		ct, co, cb, err := analyzer.PerformanceBlobs(res)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(inflateNative(t, ct), tr) || !bytes.Equal(inflateNative(t, co), ov) || !bytes.Equal(inflateNative(t, cb), bt) {
			t.Fatal("service blobs are not the PerformanceData blobs before qCompress")
		}
		grids[i] = bt
		if on && math.Abs(a.BPM-128) > 0.2 {
			t.Fatalf("BeatGridX BPM %.2f", a.BPM)
		}
	}
	if bytes.Equal(grids[0], grids[1]) {
		t.Fatal("both analyzers returned the same grid")
	}
}

func inflateNative(t *testing.T, b []byte) []byte {
	t.Helper()
	r, err := zlib.NewReader(bytes.NewReader(b[4:]))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(r)
	if err != nil || uint32(len(raw)) != binary.BigEndian.Uint32(b[:4]) {
		t.Fatalf("qUncompress: %d bytes, header says %d, %v", len(raw), binary.BigEndian.Uint32(b[:4]), err)
	}
	return raw
}

// settings.conf always carries the explicit analysis_engine line the Engine hook reads, and it wins
// over the older ai_beatgrid line.
func TestAnalysisEngineSettingsConfCarriesAnalysisEngine(t *testing.T) {
	dir := t.TempDir()
	jobs := NewJobs(Pipeline{})
	defer jobs.Close()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, jobs)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if code, _ := uiPost(t, srv.URL, "analyzer=beatgridx"); code != 200 || !strings.Contains(conf(), "\nanalysis_engine=beatgridx\n") || strings.Contains(conf(), "ai_beatgrid=0") {
		t.Fatalf("beatgridx: %q", conf())
	}
	if code, _ := uiPost(t, srv.URL, "analyzer=engine"); code != 200 || !strings.Contains(conf(), "\nanalysis_engine=engine\n") || !strings.Contains(conf(), "\nai_beatgrid=0\n") {
		t.Fatalf("engine: %q", conf())
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("ai_beatgrid=0\nanalysis_engine=beatgridx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := ui.loadUI(); v.Analyzer != "beatgridx" {
		t.Fatalf("analysis_engine must win: %+v", v)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("analysis_engine=engine\nai_beatgrid=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := ui.loadUI(); v.Analyzer != "engine" {
		t.Fatalf("analysis_engine must win: %+v", v)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("ai_beatgrid=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := ui.loadUI(); v.Analyzer != "engine" {
		t.Fatalf("an older file with only ai_beatgrid=0 selects Engine: %+v", v)
	}
}

// #10: a 5.4.0.2 settings.conf carries only the old switch. Without an analysis_engine line the old
// ai_beatgrid=1 is ignored, so the Web Console, the deck and the hook's first-load analysis (which reads only
// analysis_engine=) all say Engine; the DJ picks BeatGridX once. Loading writes nothing to the file.
func TestAnalysisEngineIgnoresOldAIBeatgridAfterUpgrade(t *testing.T) {
	dir := t.TempDir()
	jobs := NewJobs(Pipeline{})
	defer jobs.Close()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, jobs)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	path := filepath.Join(dir, "settings.conf")
	for _, old := range []string{
		"lang=en\nai_beatgrid=1\n",
		"lang=en\nai_beatgrid=true\n",
		"ai_beatgrid=1\nanalysis_engine=bogus\n",
		"analysis_engine=auto\nai_beatgrid=1\n",
	} {
		if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		if v := ui.loadUI(); v.Analyzer != "engine" || v.AIBeatgrid || jobs.beatGridXSelected() {
			t.Fatalf("%q must mean Engine: %+v", old, v)
		}
		if b, _ := os.ReadFile(path); string(b) != old {
			t.Fatalf("loading must not rewrite %q: %q", old, b)
		}
		if code, v := uiGet(t, srv.URL); code != 200 || v.Analyzer != "engine" || v.AIBeatgrid {
			t.Fatalf("%q: console shows %d %+v", old, code, v)
		}
	}
	// An explicit choice still selects BeatGridX, wherever the old line sits.
	for _, chosen := range []string{
		"analysis_engine=beatgridx\n",
		"ai_beatgrid=0\nanalysis_engine=beatgridx\n",
		"analysis_engine=beatgridx\nai_beatgrid=0\n",
		"ai_beatgrid=1\nanalysis_engine=beatgridx\n",
	} {
		if err := os.WriteFile(path, []byte(chosen), 0o600); err != nil {
			t.Fatal(err)
		}
		if v := ui.loadUI(); v.Analyzer != "beatgridx" || !v.AIBeatgrid || !jobs.beatGridXSelected() {
			t.Fatalf("%q must mean BeatGridX: %+v", chosen, v)
		}
	}
	// The next save of an unrelated setting keeps Engine and writes it out explicitly.
	if err := os.WriteFile(path, []byte("lang=en\nai_beatgrid=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, "autoGain=1"); code != 200 || v.Analyzer != "engine" || jobs.beatGridXSelected() {
		t.Fatalf("unrelated save: %d %+v", code, v)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "\nanalysis_engine=engine\n") || strings.Contains(string(b), "ai_beatgrid=1") {
		t.Fatalf("unrelated save switched the analyzer: %q", b)
	}
}

type analyzerSocketHarness struct {
	*analyzerHarness
	ui     *Server
	sock   string
	client *http.Client
}

func newAnalyzerSocketHarness(t *testing.T, extraRoots ...string) *analyzerSocketHarness {
	t.Helper()
	mdb, root, _ := testlibrary.Create(t)
	db := harnessDB(t, mdb)
	lib, err := analyzer.OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.Close() })
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: lib})
	t.Cleanup(j.Close)
	sockDir, err := os.MkdirTemp("", "ax")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "analyzer.sock")
	s := New(Config{AccessToken: "test", UIDir: t.TempDir(), StateDir: t.TempDir(), AnalyzerSock: sock, AnalyzerRoots: append([]string{root}, extraRoots...)}, j)
	t.Cleanup(func() { s.Close() })
	j.aiBeatgrid = func() bool { return true } // Engine is the default; the socket tests need BeatGridX selected (set after New, which installs the UI setting)
	client := &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}, Timeout: 40 * time.Second}
	return &analyzerSocketHarness{analyzerHarness: &analyzerHarness{t: t, jobs: j, lib: lib, db: db, root: root}, ui: s, sock: sock, client: client}
}

func (h *analyzerSocketHarness) post(req map[string]any) (int, []byte) {
	h.t.Helper()
	b, _ := json.Marshal(req)
	resp, err := h.client.Post("http://analyzer"+AnalyzerTrackRoute, "application/json", bytes.NewReader(b))
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func parseEXPF(t *testing.T, b []byte) (bpm float64, parts [3][]byte) {
	t.Helper()
	if len(b) < 16 || string(b[:4]) != "EXPF" || binary.LittleEndian.Uint32(b[4:8]) != 1 {
		t.Fatalf("not an EXPF v1 body: %q", b[:min(len(b), 16)])
	}
	bpm = math.Float64frombits(binary.LittleEndian.Uint64(b[8:16]))
	off := 16
	for i := range parts {
		n := int(binary.LittleEndian.Uint32(b[off : off+4]))
		off += 4
		parts[i] = b[off : off+n]
		off += n
	}
	if off != len(b) {
		t.Fatalf("%d trailing bytes", len(b)-off)
	}
	return
}

// The analyzer socket: mode 0600, one EXPF reply with the selected analyzer's native blobs, and
// the contract's status codes. Anything that is not a 200 leaves the track to stock Engine.
func TestAnalysisEngineSocketServesNativeBlobsAndRefusesAnalyzedRows(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	if st, err := os.Stat(h.sock); err != nil || st.Mode().Perm() != 0o600 || st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket: %v %v", st, err)
	}
	file := filepath.Join(h.root, "Music", "new.wav")
	writeBarredWAV(t, file, 24)
	lib := filepath.Join(h.root, "Engine Library")
	// A track Engine knows but has not analyzed.
	res, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES('../Music/new.wav','new.wav','new',0,1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	req := map[string]any{"library": lib, "track_id": id, "path": file, "source": "engine-load", "format": "wav", "timeout_ms": 19000}

	code, body := h.post(req)
	if code != 200 {
		t.Fatalf("status %d: %s", code, body)
	}
	bpm, parts := parseEXPF(t, body)
	want, err := h.jobs.analyzeTrackNative(file, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if bpm != want.BPM || !bytes.Equal(parts[0], want.TrackData) || !bytes.Equal(parts[1], want.BeatData) || !bytes.Equal(parts[2], want.Overview) || len(parts[0]) != 68 || math.Abs(bpm-128) > 0.2 {
		t.Fatalf("EXPF does not carry BeatGridX's native blobs (bpm=%.3f, lens %d/%d/%d)", bpm, len(parts[0]), len(parts[1]), len(parts[2]))
	}
	// The service never writes the library.
	var analyzed int
	var beats []byte
	h.db.QueryRow(`SELECT isAnalyzed FROM Track WHERE id=?`, id).Scan(&analyzed)
	h.db.QueryRow(`SELECT beatData FROM PerformanceData WHERE trackId=?`, id).Scan(&beats)
	if analyzed != 0 || len(beats) != 0 {
		t.Fatalf("the service wrote the library: isAnalyzed=%d beatData=%d", analyzed, len(beats))
	}
	// Path alone (no track id) finds the same row.
	req2 := map[string]any{"library": lib, "path": file, "source": "explicit-analyze"}
	if code, body := h.post(req2); code != 200 {
		t.Fatalf("by path: %d %s", code, body)
	}

	// 409: analyzed, rekordbox, locked or third-party rows stay as they are. The cases run in this
	// order, each one starting from a clean row, and the row is reset afterwards: a map here made
	// the last case random, and a rekordbox row left behind turned the later 1 ms deadline into a 409.
	for _, c := range []struct{ name, setup, undo string }{
		{"analyzed", `UPDATE Track SET isAnalyzed=1 WHERE id=%d`, ``},
		{"rekordbox", `UPDATE Track SET isAnalyzed=0,pdbImportKey=9 WHERE id=%d`, ``},
		{"locked", `UPDATE Track SET isAnalyzed=0,pdbImportKey=NULL,isBeatGridLocked=1 WHERE id=%d`, ``},
		{"third-party", `INSERT INTO PerformanceData(trackId,thirdPartySourceId) VALUES(%d,1) ON CONFLICT(trackId) DO UPDATE SET thirdPartySourceId=1`, `UPDATE PerformanceData SET thirdPartySourceId=NULL WHERE trackId=%d`},
	} {
		if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0,pdbImportKey=NULL,isBeatGridLocked=0 WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.Exec(fmt.Sprintf(c.setup, id)); err != nil {
			t.Fatal(err)
		}
		if code, body := h.post(req); code != 409 {
			t.Fatalf("%s row: %d %s", c.name, code, body)
		}
		if c.undo != "" {
			if _, err := h.db.Exec(fmt.Sprintf(c.undo, id)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := h.db.Exec(`UPDATE Track SET isAnalyzed=0,pdbImportKey=NULL,isBeatGridLocked=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if code, body := h.post(req); code != 200 {
		t.Fatalf("the reset row must be analyzable again: %d %s", code, body)
	}

	// Engine selected: EngineX does not analyze loads.
	h.jobs.aiBeatgrid = func() bool { return false }
	if code, _ := h.post(req); code != 409 {
		t.Fatalf("engine mode load: %d", code)
	}
	h.jobs.aiBeatgrid = func() bool { return true }

	// Errors: missing, unknown track, outside the roots, symlink out of the roots, not audio.
	bad := func(want int, m map[string]any) {
		t.Helper()
		c := map[string]any{}
		for k, v := range req {
			c[k] = v
		}
		for k, v := range m {
			c[k] = v
		}
		if code, body := h.post(c); code != want {
			t.Fatalf("%v: got %d %s, want %d", m, code, body, want)
		}
	}
	bad(404, map[string]any{"path": filepath.Join(h.root, "Music", "missing.wav")})
	bad(404, map[string]any{"track_id": 99999})
	bad(404, map[string]any{"library": filepath.Join(h.root, "Nowhere", "Engine Library")})
	outside := filepath.Join(t.TempDir(), "out.wav")
	writeBarredWAV(t, outside, 6)
	bad(422, map[string]any{"path": outside})
	link := filepath.Join(h.root, "Music", "link.wav")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	bad(422, map[string]any{"path": link})
	txt := filepath.Join(h.root, "Music", "notes.txt")
	os.WriteFile(txt, []byte("x"), 0o600)
	bad(422, map[string]any{"path": txt})
	bad(422, map[string]any{"path": filepath.Join(h.root, "Music")})
	bad(422, map[string]any{"path": "Music/new.wav"})
	bad(422, map[string]any{"source": "boot"})
	// 408: a deadline that passes before the analysis ends.
	h.waitSlotFree()
	bad(408, map[string]any{"timeout_ms": 1})
}

// ENGINEX_TIMING=1 measures the BeatGridX single pass for a 6-minute track under the background
// resourceguard (SCHED_IDLE, nice 19, idle I/O, CPU 3), the way the service runs it. It is a
// measurement, not a gate: it only logs, and is skipped unless asked for.
func TestBeatGridXSixMinuteTrackTiming(t *testing.T) {
	if os.Getenv("ENGINEX_TIMING") != "1" {
		t.Skip("set ENGINEX_TIMING=1")
	}
	path := filepath.Join(t.TempDir(), "six-minutes.wav")
	writeBarredWAV(t, path, 360)
	j := NewJobs(Pipeline{})
	defer j.Close()
	guard := resourceguard.New(resourceguard.DefaultConfig())
	for _, bgx := range []bool{true, false} {
		for run := 0; run < 2; run++ {
			start := time.Now()
			var out *NativeTrackAnalysis
			err := guard.Run(context.Background(), func(th *resourceguard.Throttle) error {
				var e error
				out, e = j.analyzeTrackNative(path, th, bgx)
				return e
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("TIMING analyzer=%s run=%d wall=%.2fs bpm=%.2f track=360s", analyzerName(bgx), run, time.Since(start).Seconds(), out.BPM)
		}
	}
}

// postStream is post with the v1.1 opt-in header (the deck sends it on every request); it also returns what the
// reply says about its own framing.
func (h *analyzerSocketHarness) postStream(req map[string]any) (code int, contentType string, chunked bool, body []byte) {
	h.t.Helper()
	b, _ := json.Marshal(req)
	r, err := http.NewRequest(http.MethodPost, "http://analyzer"+AnalyzerTrackRoute, bytes.NewReader(b))
	if err != nil {
		h.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(analyzerStreamHeader, analyzerStreamValue)
	resp, err := h.client.Do(r)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ = io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), len(resp.TransferEncoding) > 0, body
}

// The analyzer is chosen once per request. With Engine selected, an explicit Analyze that asks for the v1.1 stream is
// answered the v1 way with Engine's own analysis; negotiating the stream used to select BeatGridX for it (124.00 BPM
// from the BeatGridX path against Engine's 124.03 for the same file).
func TestExplicitAnalyzeWithEngineSelectedIgnoresTheStreamRequest(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "engine-chosen.wav")
	writeBarredWAV(t, file, 24)
	lib := filepath.Join(h.root, "Engine Library")
	if _, err := h.db.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES('../Music/engine-chosen.wav','engine-chosen.wav','engine-chosen',0,1)`); err != nil {
		t.Fatal(err)
	}
	req := map[string]any{"library": lib, "path": file, "source": "explicit-analyze", "format": "wav", "timeout_ms": 19000}

	// BeatGridX selected: the stream is what it was.
	code, ctype, chunked, body := h.postStream(req)
	if code != 200 || !chunked || ctype != "application/x-enginex-expf-stream" {
		t.Fatalf("BeatGridX selected: status %d, content type %q, chunked %v", code, ctype, chunked)
	}
	parseStreamFinal(t, body) // a well-formed stream with its final record

	// Engine selected: the same request, answered with Engine's analysis as one v1 body.
	h.jobs.aiBeatgrid = func() bool { return false }
	code, ctype, chunked, body = h.postStream(req)
	if code != 200 || chunked || ctype != "application/octet-stream" {
		t.Fatalf("Engine selected: status %d, content type %q, chunked %v: an Engine reply must not stream", code, ctype, chunked)
	}
	bpm, parts := parseEXPF(t, body)
	want, err := h.jobs.analyzeTrackNative(file, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if bpm != want.BPM || !bytes.Equal(parts[0], want.TrackData) || !bytes.Equal(parts[1], want.BeatData) || !bytes.Equal(parts[2], want.Overview) {
		t.Fatalf("the reply is not Engine's analysis: bpm %.3f against Engine's %.3f", bpm, want.BPM)
	}
	// ...and the same answer without the opt-in header.
	if code, plain := h.post(req); code != 200 {
		t.Fatalf("v1 request: %d", code)
	} else if b2, p2 := parseEXPF(t, plain); b2 != bpm || !bytes.Equal(p2[1], parts[1]) {
		t.Fatalf("the v1 and the v1.1 request give different Engine answers: %.3f and %.3f", b2, bpm)
	}
}

// parseStreamFinal returns the BPM and the three parts of the final EXPF record of an EXPF v1.1 body (already
// de-chunked by net/http).
func parseStreamFinal(t *testing.T, body []byte) (bpm float64, parts [3][]byte) {
	t.Helper()
	var final []byte
	for off := 0; off < len(body); {
		if len(body)-off < 5 {
			t.Fatalf("short record at %d", off)
		}
		n := int(binary.LittleEndian.Uint32(body[off:]))
		if n < 1 || off+4+n > len(body) {
			t.Fatalf("bad record length %d at %d", n, off)
		}
		if body[off+4] == 2 {
			final = body[off+5 : off+4+n]
		}
		off += 4 + n
	}
	if final == nil {
		t.Fatal("the stream has no final record")
	}
	return parseEXPF(t, final)
}
