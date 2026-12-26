package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func holdBatchLibrary(t *testing.T, path string) func() {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	child := exec.Command("sleep", "300")
	child.ExtraFiles = []*os.File{f}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	closed := false
	release := func() {
		if !closed {
			closed = true
			child.Process.Kill()
			child.Wait()
		}
	}
	t.Cleanup(release)
	return release
}

func TestLiveLibraryBatch(t *testing.T) {
	noOtherTestsDecks(t)
	for _, playlist := range []bool{false, true} {
		t.Run(fmt.Sprintf("playlist=%t", playlist), func(t *testing.T) {
			file, root, db := testlibrary.Create(t)
			state := t.TempDir()
			jobs := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true})})
			defer jobs.Close()
			s := New(Config{StateDir: state, UIDir: t.TempDir(), MediaRoot: filepath.Dir(root)}, jobs)
			defer s.Close()
			s.libraryAnalysis.setInUseTimeout(100 * time.Millisecond)
			srv := httptest.NewServer(s)
			defer srv.Close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			dir := filepath.Join(root, "Music")
			must(os.MkdirAll(dir, 0755))
			_, err := db.Exec("INSERT INTO Playlist(id,title,parentListId) VALUES(1,'Set',0)")
			must(err)
			mixed := os.Getenv("BATCH_MIXED_FIXTURE")
			var paths []string
			for i := 1; i <= 9; i++ {
				name := fmt.Sprintf("%02d.wav", i)
				if mixed != "" {
					name = fmt.Sprintf("%02d.%s", i, []string{"flac", "m4a"}[i%2])
				}
				path := filepath.Join(dir, name)
				paths = append(paths, path)
				if mixed == "" {
					writeBarredWAV(t, path, 8)
				} else {
					b, err := os.ReadFile(filepath.Join(mixed, "beat"+filepath.Ext(path)))
					must(err)
					must(os.WriteFile(path, b, 0600))
				}
				_, err = db.Exec("INSERT INTO Track(id,path,isAnalyzed,isBeatGridLocked) VALUES(?,?,?,?)", i, "../Music/"+name, i == 1, i == 2)
				must(err)
				_, err = db.Exec("INSERT INTO PlaylistEntity(listId,trackId,databaseUuid) VALUES(1,?,'test-library-uuid')", i)
				must(err)
			}
			_, err = db.Exec("UPDATE PerformanceData SET quickCues=x'4142',loops=x'43'")
			must(err)
			release := holdBatchLibrary(t, file)
			before, err := os.ReadFile(file)
			must(err)
			body := map[string]any{"path": dir}
			if playlist {
				body = map[string]any{"path": root, "playlist": "Set"}
			}
			data, _ := json.Marshal(body)
			req, err := http.NewRequest("POST", srv.URL+libraryAnalyzeRoute, bytes.NewReader(data))
			must(err)
			req.Header.Set("Content-Type", "application/json")
			// A loaded but paused track (4) is eligible; only track 3 is playing.
			players, _ := json.Marshal([]map[string]any{{"path": "file://" + paths[2], "playing": true}, {"path": "file://" + paths[3], "playing": false}})
			req.Header.Set("X-EngineX-Batch", url.PathEscape(string(players)))
			resp, err := srv.Client().Do(req)
			must(err)
			var ack libraryAnalyzeStatus
			must(json.NewDecoder(resp.Body).Decode(&ack))
			resp.Body.Close()
			if ack.ID == "" {
				t.Fatal(ack)
			}
			status := func() map[string]any {
				poll, err := http.NewRequest("GET", srv.URL+libraryAnalyzeRoute+"/"+ack.ID, nil)
				must(err)
				poll.Header.Set("X-EngineX-Batch", req.Header.Get("X-EngineX-Batch"))
				r, err := srv.Client().Do(poll)
				must(err)
				defer r.Body.Close()
				var v map[string]any
				must(json.NewDecoder(r.Body).Decode(&v))
				return v
			}
			deadline := time.Now().Add(90 * time.Second)
			var st map[string]any
			for {
				st = status()
				if !strings.Contains("queued running waiting", fmt.Sprint(st["state"])) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("job stalled", st)
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Logf("held: state=%v total=%v completed=%v saved=%v pending=%v playing=%v skipped=%v", st["state"], st["total"], st["completed"], st["analyzed"], st["pending"], st["playing"], st["skipped"])
			after, err := os.ReadFile(file)
			must(err)
			if !bytes.Equal(before, after) {
				t.Fatal("live database changed")
			}
			if st["state"] != "done" || st["analyzed"] != float64(0) || st["pending"] != float64(6) || st["playing"] != float64(1) {
				t.Fatal(st)
			}
			release()
			wait := time.Now().Add(25 * time.Second)
			for {
				st = status()
				if st["analyzed"] == float64(6) {
					break
				}
				if time.Now().After(wait) {
					t.Fatal("pending did not apply", st)
				}
				time.Sleep(100 * time.Millisecond)
			}
			var ids string
			must(db.QueryRow("SELECT group_concat(id) FROM (SELECT id FROM Track WHERE isAnalyzed=1 ORDER BY id)").Scan(&ids))
			var count int
			must(db.QueryRow("SELECT count(*) FROM PerformanceData WHERE hex(quickCues)='4142' AND hex(loops)='43'").Scan(&count))
			if ids != "1,4,5,6,7,8,9" || count != 9 {
				t.Fatalf("ids=%s protected cues=%d", ids, count)
			}
			t.Logf("applied: %v saved; analyzed IDs %s, intact cues/loops %d", st["analyzed"], ids, count)
		})
	}
}

func TestPendingBatchRestartAndFirstLoad(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	s := h.srv.Config.Handler.(*Server)
	path := filepath.Join(h.root, "Set", "never loaded.wav")
	writeBarredWAV(t, path, 24)
	release := holdBatchLibrary(t, filepath.Join(h.root, "Engine Library", "Database2", "m.db"))
	for i := 0; i < 2; i++ {
		st := h.run(map[string]any{"path": filepath.Dir(path)})
		if st.State != "done" || st.Pending != 1 || st.Analyzed != 0 {
			t.Fatal(st)
		}
	}
	s.libraryAnalysis.close()
	entries, err := os.ReadDir(s.batchDir())
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	restarted := New(s.cfg, h.jobs)
	defer restarted.Close()
	ctx := context.Background()
	if restarted.pendingBatchAnalysis(ctx, path, false) != nil {
		t.Fatal("reused the wrong analyzer")
	}
	hit := restarted.pendingBatchAnalysis(ctx, path, true)
	if hit == nil {
		t.Fatal("miss after restart")
	}
	got, err := hit.EncodeEXPF()
	if err != nil {
		t.Fatal(err)
	}
	native, err := h.jobs.analyzeTrackNative(path, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	want, err := native.EncodeEXPF()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("EXPF mismatch: %v", err)
	}
	restarted.startBatchReplay()
	release()
	until := time.Now().Add(12 * time.Second)
	for {
		var n int
		if err := h.db.QueryRow("SELECT count(*) FROM Track WHERE isAnalyzed=1").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("restart did not save untracked folder file")
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("two requests, one record, identical %d-byte BeatGridX EXPF after restart, one insertion", len(got))
}

func TestPendingBatchRejectsChangedTargets(t *testing.T) {
	h := newAnalyzerHarness(t)
	s := h.srv.Config.Handler.(*Server)
	dir := filepath.Join(h.root, "Music")
	for _, name := range []string{"lock", "edit", "import", "analyzed", "swap", "replaced", "damaged", "ok"} {
		path := filepath.Join(dir, name+".wav")
		writeBarredWAV(t, path, 8)
		if _, err := h.db.Exec("INSERT INTO Track(path,isAnalyzed) VALUES (?,0)", "../Music/"+name+".wav"); err != nil {
			t.Fatal(err)
		}
	}
	release := holdBatchLibrary(t, filepath.Join(h.root, "Engine Library", "Database2", "m.db"))
	job := h.run(map[string]any{"path": dir, "force": true})
	if job.Pending != 8 {
		t.Fatal(job)
	}
	s.libraryAnalysis.close()
	release()
	_, err := h.db.Exec(`UPDATE Track SET isBeatGridLocked=1 WHERE path LIKE '%lock.wav';
 UPDATE PerformanceData SET thirdPartySourceId=2 WHERE trackId=(SELECT id FROM Track WHERE path LIKE '%edit.wav');
 UPDATE Track SET pdbImportKey=1 WHERE path LIKE '%import.wav';
 UPDATE Track SET isAnalyzed=1 WHERE path LIKE '%analyzed.wav';
 UPDATE Track SET path='../old.wav' WHERE path LIKE '%swap.wav';
 INSERT INTO Track(path,isAnalyzed) VALUES('../Music/swap.wav',0);`)
	if err != nil {
		t.Fatal(err)
	}
	replaced := filepath.Join(dir, "replaced.wav")
	st, err := os.Stat(replaced)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(replaced, make([]byte, st.Size()), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(replaced, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.batchDir(), batchKey(filepath.Join(dir, "damaged.wav"))), []byte("truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	keep := make(map[string]string)
	restarted := New(s.cfg, h.jobs)
	defer restarted.Close()
	for _, name := range []string{"lock", "edit", "import", "analyzed", "swap", "replaced", "damaged"} {
		key := "../Music/" + name + ".wav"
		keep[key] = h.rowDigest(key)
		if restarted.pendingBatchAnalysis(context.Background(), filepath.Join(dir, name+".wav"), false) != nil {
			t.Fatal("stale first-load hit", name)
		}
	}
	restarted.replayBatch()
	for path, digest := range keep {
		if h.rowDigest(path) != digest {
			t.Error("changed", path)
		}
	}
	var n int
	if err = h.db.QueryRow("SELECT count(*) FROM Track WHERE isAnalyzed=1 AND path LIKE '%ok.wav'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestPendingBatchFirstLoadReusesAfterEngineInsertsUnanalyzedRow(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	s := h.srv.Config.Handler.(*Server)
	path := filepath.Join(h.root, "Set", "deck-inserted.wav")
	writeBarredWAV(t, path, 24)
	release := holdBatchLibrary(t, filepath.Join(h.root, "Engine Library", "Database2", "m.db"))
	st := h.run(map[string]any{"path": filepath.Dir(path)})
	if st.State != "done" || st.Pending != 1 || st.Analyzed != 0 {
		t.Fatal(st)
	}
	// Engine creates an unanalyzed Track row on deck load before calling OfflineAnalyzer.
	res, err := h.db.Exec("INSERT INTO Track(path,isAnalyzed,pdbImportKey) VALUES(?,0,0)", "../Set/deck-inserted.wav")
	if err != nil {
		t.Fatal(err)
	}
	rowID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hit := s.pendingBatchAnalysis(ctx, path, true)
	if hit == nil {
		t.Fatal("pendingBatchAnalysis missed after Engine inserted unanalyzed row")
	}
	got, err := hit.EncodeEXPF()
	if err != nil {
		t.Fatal(err)
	}
	native, err := h.jobs.analyzeTrackNative(path, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	want, err := native.EncodeEXPF()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("EXPF mismatch: %v", err)
	}
	release()
	s.replayBatch()
	var count, gotID, isAnalyzed int64
	if err := h.db.QueryRow("SELECT count(*), COALESCE(MAX(id),0), COALESCE(MAX(isAnalyzed),0) FROM Track WHERE path=?", "../Set/deck-inserted.wav").Scan(&count, &gotID, &isAnalyzed); err != nil {
		t.Fatal(err)
	}
	if count != 1 || gotID != rowID || isAnalyzed != 1 {
		t.Fatalf("want single updated row id=%d isAnalyzed=1, got count=%d id=%d isAnalyzed=%d", rowID, count, gotID, isAnalyzed)
	}
}

func TestReuseBatchSkipsNowAnalyzedTrackWithoutError(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	s := h.srv.Config.Handler.(*Server)
	path := filepath.Join(h.root, "Set", "deck-analyzed.wav")
	writeBarredWAV(t, path, 24)
	release := holdBatchLibrary(t, filepath.Join(h.root, "Engine Library", "Database2", "m.db"))
	st := h.run(map[string]any{"path": filepath.Dir(path)})
	if st.State != "done" || st.Pending != 1 || st.Analyzed != 0 {
		t.Fatal(st)
	}
	if _, err := h.db.Exec("INSERT INTO Track(path,isAnalyzed,pdbImportKey) VALUES(?,1,0)", "../Set/deck-analyzed.wav"); err != nil {
		t.Fatal(err)
	}
	// Verify reuseBatch itself skips a newly protected row and removes its stale .batch file without error.
	job := &libraryAnalyzeJob{status: libraryAnalyzeStatus{ID: "reuse-test", State: "running"}}
	if handled := s.reuseBatch(job, h.lib, path, true, 0); !handled {
		t.Fatal("reuseBatch did not handle staged key")
	}
	if len(job.status.Errors) != 0 || job.status.Skipped != 1 || job.status.Pending != 0 || job.status.Completed != 1 {
		t.Fatalf("unexpected reuseBatch status: %+v", job.status)
	}
	if _, err := os.Stat(filepath.Join(s.batchDir(), batchKey(path))); !os.IsNotExist(err) {
		t.Fatalf("stale .batch still present: %v", err)
	}
	// Re-running Analyze on the folder while m.db is still held must also finish clean with Skipped == 1.
	st2 := h.run(map[string]any{"path": filepath.Dir(path)})
	if st2.State != "done" || len(st2.Errors) != 0 || st2.Skipped != 1 || st2.Pending != 0 {
		t.Fatalf("unexpected rerun status: %+v", st2)
	}
	release()
}

func TestReuseBatchAllowsPlaylistAfterFolderStage(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	path := filepath.Join(h.root, "Set", "folder-then-playlist.wav")
	writeBarredWAV(t, path, 24)
	release := holdBatchLibrary(t, filepath.Join(h.root, "Engine Library", "Database2", "m.db"))
	st := h.run(map[string]any{"path": filepath.Dir(path)})
	if st.State != "done" || st.Pending != 1 || st.Analyzed != 0 {
		t.Fatal(st)
	}
	// Insert an unanalyzed Track row + Playlist membership (RowID != 0 vs staged RowID == 0).
	res, err := h.db.Exec("INSERT INTO Track(path,isAnalyzed,pdbImportKey) VALUES(?,0,0)", "../Set/folder-then-playlist.wav")
	if err != nil {
		t.Fatal(err)
	}
	rowID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec("INSERT INTO Playlist(id,title,parentListId) VALUES(1,'Mix',0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec("INSERT INTO PlaylistEntity(listId,trackId,databaseUuid) VALUES(1,?,'test-library-uuid')", rowID); err != nil {
		t.Fatal(err)
	}
	st2 := h.run(map[string]any{"path": h.root, "playlist": "Mix"})
	if st2.State != "done" || len(st2.Errors) != 0 || st2.Pending != 1 || st2.Analyzed != 0 {
		t.Fatalf("unexpected playlist rerun status: %+v", st2)
	}
	release()
}
