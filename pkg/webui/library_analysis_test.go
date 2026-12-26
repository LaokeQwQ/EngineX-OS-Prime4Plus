package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

type retryLibraryAnalyzer struct {
	root          string
	busy          atomic.Int32
	inUse         atomic.Int32
	prepare       atomic.Int32
	prepareForced atomic.Bool
	commits       atomic.Int32
	commitForced  atomic.Bool
	toctouOnce    atomic.Bool
}

func (l *retryLibraryAnalyzer) Root() string { return l.root }
func (l *retryLibraryAnalyzer) ExistingTrackAnalyzed(context.Context, string) (bool, error) {
	return false, nil
}
func (l *retryLibraryAnalyzer) PrepareExisting(_ context.Context, path string, opts analyzer.Options) (*analyzer.PreparedAnalysis, error) {
	l.prepare.Add(1)
	if opts.Force {
		l.prepareForced.Store(true)
	}
	return &analyzer.PreparedAnalysis{}, nil
}
func (l *retryLibraryAnalyzer) CommitExisting(_ context.Context, _ *analyzer.PreparedAnalysis, opts analyzer.Options) (int64, *analyzer.Result, bool, error) {
	l.commits.Add(1)
	if opts.Force {
		l.commitForced.Store(true)
	}
	if l.toctouOnce.CompareAndSwap(true, false) && !opts.Force {
		return 0, nil, false, analyzer.ErrAnalysisNotPrepared
	}
	if l.busy.Load() > 0 {
		l.busy.Add(-1)
		return 0, nil, false, enginedb.ErrLibraryBusy
	}
	if l.inUse.Load() > 0 {
		return 0, nil, false, enginedb.ErrLibraryInUse
	}
	return 1, &analyzer.Result{}, false, nil
}
func (*retryLibraryAnalyzer) Import(context.Context, analyzer.Import) (int64, error) { return 1, nil }

func TestLibraryAnalyzeEndpointIgnoresForceOnProtectedTrack(t *testing.T) {
	mdb, root, db := testlibrary.Create(t)
	lib, err := analyzer.OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	path := filepath.Join(root, "folder", "track.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	audio, err := analyzer.DecodeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analyzer.Analyze(audio, analyzer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Import(context.Background(), analyzer.Import{Path: path, Playlist: "Analysis", Result: result}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE Track SET isBeatGridLocked=1,bpm=123,bpmAnalyzed=123 WHERE path='../folder/track.wav'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE PerformanceData SET quickCues=?,loops=?,activeOnLoadLoops=1 WHERE trackId=(SELECT id FROM Track WHERE path='../folder/track.wav')`, []byte("cue"), []byte("loop")); err != nil {
		t.Fatal(err)
	}
	h := analyzerHarness{t: t, db: db}
	before := h.rowDigest("../folder/track.wav")
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: lib})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	body, _ := json.Marshal(map[string]any{"path": filepath.Dir(path), "force": true})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+libraryAnalyzeRoute, bytes.NewReader(body))
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var queued libraryAnalyzeStatus
	if err := json.NewDecoder(resp.Body).Decode(&queued); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || queued.ID == "" {
		t.Fatalf("queue response %d %+v", resp.StatusCode, queued)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err = srv.Client().Get(srv.URL + libraryAnalyzeRoute + "/" + queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		var status libraryAnalyzeStatus
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if status.State == "done" || status.State == "done-with-errors" || status.State == "error" {
			if status.State != "done" || status.Analyzed != 0 || status.Skipped != 1 {
				t.Fatalf("analysis status %+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("analysis timeout: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var analyzed int
	if err := db.QueryRow(`SELECT isAnalyzed FROM Track WHERE path='../folder/track.wav'`).Scan(&analyzed); err != nil {
		t.Fatal(err)
	}
	if analyzed != 1 {
		t.Fatalf("isAnalyzed=%d", analyzed)
	}
	var bpm, active int
	var bpmAnalyzed float64
	var cues, loops, beatData []byte
	if err := db.QueryRow(`SELECT bpm,bpmAnalyzed FROM Track WHERE path='../folder/track.wav'`).Scan(&bpm, &bpmAnalyzed); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT quickCues,loops,activeOnLoadLoops,beatData FROM PerformanceData WHERE trackId=(SELECT id FROM Track WHERE path='../folder/track.wav')`).Scan(&cues, &loops, &active, &beatData); err != nil {
		t.Fatal(err)
	}
	if before != h.rowDigest("../folder/track.wav") || bpm != 123 || bpmAnalyzed <= 0 || len(beatData) == 0 || string(cues) != "cue" || string(loops) != "loop" || active != 1 {
		t.Fatalf("locked metadata was clobbered or analysis missing: bpm=%d bpmAnalyzed=%.2f beatData=%d cues=%q loops=%q active=%d", bpm, bpmAnalyzed, len(beatData), cues, loops, active)
	}
}

func TestLibraryAnalyzeEndpointInsertsUntrackedFolderTrack(t *testing.T) {
	mdb, root, db := testlibrary.Create(t)
	lib, err := analyzer.OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	path := filepath.Join(root, "FolderBrowse", "fresh.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: lib})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	body, _ := json.Marshal(map[string]any{"path": filepath.Dir(path), "force": false})
	resp, err := srv.Client().Post(srv.URL+libraryAnalyzeRoute, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var queued libraryAnalyzeStatus
	if err := json.NewDecoder(resp.Body).Decode(&queued); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || queued.ID == "" {
		t.Fatalf("queue response %d %+v", resp.StatusCode, queued)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := srv.Client().Get(srv.URL + libraryAnalyzeRoute + "/" + queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		var status libraryAnalyzeStatus
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if status.State == "done" || status.State == "done-with-errors" || status.State == "error" {
			if status.State != "done" || status.Analyzed != 1 {
				t.Fatalf("untracked folder status %+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("untracked folder timeout: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var analyzed int
	var bpm int
	if err := db.QueryRow(`SELECT isAnalyzed,bpm FROM Track WHERE path='../FolderBrowse/fresh.wav'`).Scan(&analyzed, &bpm); err != nil {
		t.Fatal(err)
	}
	if analyzed != 1 || bpm <= 0 {
		t.Fatalf("untracked row isAnalyzed=%d bpm=%d", analyzed, bpm)
	}
}

func TestLibraryAnalyzeMalformedJSONSingle400(t *testing.T) {
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true})}))
	defer s.Close()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString("{malformed"))
	s.handleLibraryAnalyze(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON status=%d, want 400", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] == "" {
		t.Fatalf("malformed JSON response is not one JSON object: %q", w.Body.String())
	}
}

func TestLibraryAnalysisQueueCap(t *testing.T) {
	m := newLibraryAnalysisManager()
	for i := 0; i < maxLibraryAnalysisJobs; i++ {
		if _, _, ok := m.create("/tmp/track.wav"); !ok {
			t.Fatalf("job %d was rejected before queue cap", i)
		}
	}
	if _, _, ok := m.create("/tmp/track.wav"); ok {
		t.Fatal("queue accepted a job beyond its cap")
	}
}

func TestLibraryAnalysisPathGuards(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Engine Library", "Database2"), 0o755); err != nil {
		t.Fatal(err)
	}
	lowerEngine := filepath.Join(root, "engine library", "nested.wav")
	if err := os.MkdirAll(filepath.Dir(lowerEngine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lowerEngine, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	music := filepath.Join(root, "Music")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(music, "track.wav"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.wav")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(music, "escape.wav")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, filepath.Join(root, "Engine Library"), filepath.Dir(lowerEngine), lowerEngine, link, filepath.Join(root, "..", filepath.Base(root), "missing.wav")} {
		if _, err := analysisPaths(path, root); err == nil {
			t.Errorf("analysisPaths accepted %q", path)
		}
	}
}

func TestLibraryAnalyzeForceFalseSkipsAnalyzedTrack(t *testing.T) {
	mdb, root, _ := testlibrary.Create(t)
	lib, err := analyzer.OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	path := filepath.Join(root, "skip.wav")
	if err := os.WriteFile(path, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	audio, err := analyzer.DecodeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analyzer.Analyze(audio, analyzer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Import(context.Background(), analyzer.Import{Path: path, Playlist: "Analysis", Result: result}); err != nil {
		t.Fatal(err)
	}
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: lib})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	w := httptest.NewRecorder()
	body := bytes.NewBufferString(`{"path":"` + path + `","force":false}`)
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, body))
	if w.Code != http.StatusAccepted {
		t.Fatalf("queue status=%d body=%s", w.Code, w.Body.String())
	}
	var queued libraryAnalyzeStatus
	if err := json.Unmarshal(w.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, ok := s.libraryAnalysis.get(queued.ID)
		if !ok {
			t.Fatal("queued analysis disappeared")
		}
		if st.State == "done" || st.State == "done-with-errors" || st.State == "error" {
			if st.State != "done" || st.Skipped != 1 || st.Analyzed != 0 {
				t.Fatalf("force=false status=%+v", st)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("analysis did not finish: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLibraryAnalyzeUsesMountedDriveFromMediaRoot(t *testing.T) {
	mdb, oldRoot, db := testlibrary.Create(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	media := t.TempDir()
	driveRoot := filepath.Join(media, "USB")
	if err := os.Rename(oldRoot, driveRoot); err != nil {
		t.Fatal(err)
	}
	mdb = filepath.Join(driveRoot, "Engine Library", "Database2", "m.db")
	lib, err := analyzer.OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(driveRoot, "folder", "track.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	audio, err := analyzer.DecodeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analyzer.Analyze(audio, analyzer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Import(context.Background(), analyzer.Import{Path: path, Playlist: "Analysis", Result: result}); err != nil {
		t.Fatal(err)
	}
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
	verifyDB, err := sql.Open("sqlite", mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer verifyDB.Close()
	if _, err := verifyDB.Exec(`UPDATE Track SET isAnalyzed=0 WHERE path='../folder/track.wav'`); err != nil {
		t.Fatal(err)
	}
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true})})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir(), MediaRoot: media}, j)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	body := bytes.NewBufferString(`{"path":"` + path + `","force":true}`)
	resp, err := srv.Client().Post(srv.URL+libraryAnalyzeRoute, "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	var queued libraryAnalyzeStatus
	if err := json.NewDecoder(resp.Body).Decode(&queued); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("queue status=%d", resp.StatusCode)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := srv.Client().Get(srv.URL + libraryAnalyzeRoute + "/" + queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		var status libraryAnalyzeStatus
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if status.State == "done" || status.State == "done-with-errors" || status.State == "error" {
			if status.State != "done" || status.Analyzed != 1 {
				t.Fatalf("mounted-drive status=%+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mounted-drive analysis timeout: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var analyzed int
	if err := verifyDB.QueryRow(`SELECT isAnalyzed FROM Track WHERE path='../folder/track.wav'`).Scan(&analyzed); err != nil {
		t.Fatal(err)
	}
	if analyzed != 1 {
		t.Fatalf("mounted track isAnalyzed=%d", analyzed)
	}

	badRoot := filepath.Join(media, "BadUSB")
	badDB := filepath.Join(badRoot, "Engine Library", "Database2", "m.db")
	if err := os.MkdirAll(filepath.Dir(badDB), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badDB, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	badPath := filepath.Join(badRoot, "bad.wav")
	if err := os.WriteFile(badPath, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.jobsLibraryAnalyzer(badPath); err == nil || !strings.Contains(err.Error(), "expected an Engine Database2 schema") {
		t.Fatalf("corrupt mounted database error=%v", err)
	}
}

func TestLibraryAnalyzeMissingPathReportsResolutionError(t *testing.T) {
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true})})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	if _, _, err := s.jobsLibraryAnalyzer(filepath.Join(t.TempDir(), "missing.wav")); err == nil {
		t.Fatal("missing path was masked as an unconfigured library")
	}
}

func TestLibraryAnalyzeFailedTrackDoesNotIncrementSkipped(t *testing.T) {
	mdb, root, db := testlibrary.Create(t)
	lib, err := analyzer.OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	path := filepath.Join(root, "bad", "broken.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track(path,filename,isAnalyzed,isAvailable) VALUES('../bad/broken.wav','broken.wav',0,1)`); err != nil {
		t.Fatal(err)
	}
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: lib})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	w := httptest.NewRecorder()
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Dir(path)+`","force":false}`)))
	if w.Code != http.StatusAccepted {
		t.Fatalf("queue status=%d", w.Code)
	}
	var queued libraryAnalyzeStatus
	if err := json.Unmarshal(w.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, ok := s.libraryAnalysis.get(queued.ID)
		if !ok {
			t.Fatal("failed analysis disappeared")
		}
		if status.State == "done-with-errors" || status.State == "done" || status.State == "error" {
			if status.State != "done-with-errors" || status.Completed != 1 || status.Skipped != 0 || len(status.Errors) == 0 {
				t.Fatalf("failed-track status=%+v", status)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("failed analysis timeout: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLibraryAnalysisRetriesCommitWithoutRepreparing(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Music", "track.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &retryLibraryAnalyzer{root: root}
	fake.busy.Store(2)
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: fake})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	w := httptest.NewRecorder()
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Dir(path)+`","force":false}`)))
	if w.Code != http.StatusAccepted {
		t.Fatalf("queue status=%d", w.Code)
	}
	var queued libraryAnalyzeStatus
	if err := json.Unmarshal(w.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, ok := s.libraryAnalysis.get(queued.ID)
		if !ok {
			t.Fatal("retry job disappeared")
		}
		if status.State == "done" || status.State == "done-with-errors" || status.State == "error" {
			if status.State != "done" || status.Analyzed != 1 {
				t.Fatalf("retry status=%+v", status)
			}
			if fake.prepare.Load() != 1 || fake.commits.Load() < 3 {
				t.Fatalf("prepare=%d commits=%d, want one prepare and retries", fake.prepare.Load(), fake.commits.Load())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("retry job timeout: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLibraryAnalysisTOCTOURepreparesOnce(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Music", "track.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &retryLibraryAnalyzer{root: root}
	fake.toctouOnce.Store(true)
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: fake})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	w := httptest.NewRecorder()
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Dir(path)+`","force":false}`)))
	var queued libraryAnalyzeStatus
	if err := json.Unmarshal(w.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, ok := s.libraryAnalysis.get(queued.ID)
		if !ok {
			t.Fatal("TOCTOU job disappeared")
		}
		if status.State == "done" || status.State == "done-with-errors" || status.State == "error" {
			if status.State != "done" || fake.prepare.Load() != 2 {
				t.Fatalf("TOCTOU status=%+v prepare=%d", status, fake.prepare.Load())
			}
			if fake.prepareForced.Load() {
				t.Fatal("TOCTOU retry escalated PrepareExisting to Force=true")
			}
			if fake.commitForced.Load() {
				t.Fatal("non-forced TOCTOU retry escalated CommitExisting to Force=true")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("TOCTOU job timeout: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLibraryAnalysisCloseCancelsWaitingJob(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Music", "track.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &retryLibraryAnalyzer{root: root}
	fake.inUse.Store(1)
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: fake})
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	w := httptest.NewRecorder()
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Dir(path)+`","force":false}`)))
	var queued libraryAnalyzeStatus
	if err := json.Unmarshal(w.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, ok := s.libraryAnalysis.get(queued.ID)
		if ok && status.State == "waiting" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job never reached waiting: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Server.Close did not cancel waiting analysis")
	}
	status, ok := s.libraryAnalysis.get(queued.ID)
	if !ok || status.State != "canceled" {
		t.Fatalf("waiting job after close=%+v ok=%v", status, ok)
	}
	j.Close()
}

type pathScopedInUseAnalyzer struct {
	retryLibraryAnalyzer
	stuckPath string
}

func (l *pathScopedInUseAnalyzer) PrepareExisting(_ context.Context, path string, opts analyzer.Options) (*analyzer.PreparedAnalysis, error) {
	l.prepare.Add(1)
	if path == l.stuckPath {
		l.inUse.Store(1)
	} else {
		l.inUse.Store(0)
	}
	return &analyzer.PreparedAnalysis{}, nil
}

func TestLibraryAnalysisInUseTimeoutReleasesSlotForNextJob(t *testing.T) {
	root := t.TempDir()
	stuckDir := filepath.Join(root, "Stuck")
	freeDir := filepath.Join(root, "Free")
	if err := os.MkdirAll(stuckDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(freeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stuckTrack := filepath.Join(stuckDir, "busy.wav")
	freeTrack := filepath.Join(freeDir, "ok.wav")
	if err := os.WriteFile(stuckTrack, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freeTrack, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &pathScopedInUseAnalyzer{
		retryLibraryAnalyzer: retryLibraryAnalyzer{root: root},
		stuckPath:            stuckTrack,
	}
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: fake})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)
	defer s.Close()
	s.libraryAnalysis.setInUseTimeout(180 * time.Millisecond)

	queue := func(dir string) libraryAnalyzeStatus {
		w := httptest.NewRecorder()
		s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+dir+`","force":false}`)))
		if w.Code != http.StatusAccepted {
			t.Fatalf("queue %s status=%d body=%s", dir, w.Code, w.Body.String())
		}
		var st libraryAnalyzeStatus
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	job1 := queue(stuckDir)
	// Wait until job1 holds the slot and enters waiting state before queueing job2.
	waitDeadline := time.Now().Add(2 * time.Second)
	for {
		st, ok := s.libraryAnalysis.get(job1.ID)
		if ok && st.State == "waiting" {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatalf("job1 never entered waiting state: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	job2 := queue(freeDir)

	deadline := time.Now().Add(3 * time.Second)
	for {
		st1, ok1 := s.libraryAnalysis.get(job1.ID)
		st2, ok2 := s.libraryAnalysis.get(job2.ID)
		if !ok1 || !ok2 {
			t.Fatal("jobs disappeared")
		}
		if st1.State == "error" && st2.State == "done" {
			if st1.Error != "Engine still has this drive's library open" {
				t.Fatalf("job1 error=%q, want Engine in-use message", st1.Error)
			}
			if st2.Analyzed != 1 {
				t.Fatalf("job2 status=%+v, want Analyzed=1", st2)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for job1 error and job2 done: job1=%+v job2=%+v", st1, st2)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLibraryAnalysisConcurrentSubmitAndClose(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Music", "track.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &retryLibraryAnalyzer{root: root}
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: fake})
	defer j.Close()
	s := New(Config{AccessToken: "test", StateDir: t.TempDir()}, j)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Dir(path)+`","force":false}`)))
			if w.Code != http.StatusAccepted && w.Code != http.StatusServiceUnavailable {
				t.Errorf("unexpected status=%d body=%s", w.Code, w.Body.String())
			}
		}()
	}
	s.Close()
	wg.Wait()
	w := httptest.NewRecorder()
	s.handleLibraryAnalyze(w, httptest.NewRequest(http.MethodPost, libraryAnalyzeRoute, bytes.NewBufferString(`{"path":"`+filepath.Dir(path)+`","force":false}`)))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("post-close status=%d, want 503", w.Code)
	}
}
