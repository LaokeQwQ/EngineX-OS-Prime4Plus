package webui

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
)

// importOne files name through the job every import goes through (downloads, Wi-Fi Drop, cloud, NAS) and returns it.
func (h *analyzerHarness) importOne(t *testing.T, name string) Job {
	t.Helper()
	h.jobs.p.Catalog, h.jobs.p.Deemix = noCatalog{}, &deemixclient.Client{DownloadDir: h.root}
	job, ok, err := h.jobs.SubmitFile(filepath.Join(h.root, "Music", name), "Crate")
	if err != nil || !ok {
		t.Fatalf("%s not taken: %v %v", name, ok, err)
	}
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		for _, j := range h.jobs.List() {
			if j.ID == job.ID && (j.State == "done" || j.State == "error") {
				return j
			}
		}
		if time.Now().After(end) {
			t.Fatalf("%s: %+v", name, h.jobs.List())
		}
	}
}

type importedRow struct {
	analyzed, blobs, length, bitrate int
	bpm, bpmAnalyzed                 sql.NullFloat64
	key                              sql.NullInt64
	title, playlist                  string
}

func (h *analyzerHarness) imported(t *testing.T, id int64) (r importedRow) {
	t.Helper()
	if err := h.db.QueryRow(`SELECT t.isAnalyzed,(p.trackData IS NOT NULL)+(p.overviewWaveFormData IS NOT NULL)+(p.beatData IS NOT NULL),t.length,t.bitrate,t.bpm,t.bpmAnalyzed,t.key,t.title,l.title
 FROM Track t JOIN PerformanceData p ON p.trackId=t.id JOIN PlaylistEntity e ON e.trackId=t.id JOIN Playlist l ON l.id=e.listId WHERE t.id=?`, id).
		Scan(&r.analyzed, &r.blobs, &r.length, &r.bitrate, &r.bpm, &r.bpmAnalyzed, &r.key, &r.title, &r.playlist); err != nil {
		t.Fatal(err)
	}
	return
}

// With Engine selected a file EngineX brings to the deck is filed the way Engine files a new one: Engine analyzes it at
// its first load. Our DSP analyzer's grid, which Engine would have kept for good, is not even computed.
func TestImportWithEngineSelectedIsAnalyzedByEngine(t *testing.T) {
	h := newAnalyzerHarness(t)
	var calls atomic.Int32
	old := analyzeLocalFileDSP
	t.Cleanup(func() { analyzeLocalFileDSP = old })
	analyzeLocalFileDSP = func(p string, o analyzer.Options) (*analyzer.Audio, *analyzer.Result, error) {
		calls.Add(1)
		return old(p, o)
	}
	writeBarredWAV(t, filepath.Join(h.root, "Music", "a.wav"), 24)
	j := h.importOne(t, "a.wav")
	if j.State != "done" || j.Waveform {
		t.Fatalf("%+v", j)
	}
	r := h.imported(t, j.TrackID)
	if r.analyzed != 0 || r.blobs != 0 || r.bpm.Valid || r.bpmAnalyzed.Valid || r.key.Int64 != -1 { // -1: Engine's own value for a key it has not found yet
		t.Fatalf("the track carries an analysis of ours: %+v", r)
	}
	if r.length != 24 || r.bitrate != 706 || r.title != "a" || r.playlist != "Crate" {
		t.Fatalf("metadata: %+v", r)
	}
	if calls.Load() != 0 || h.jobs.Result(j.ID) != nil {
		t.Fatalf("DSP analyzer asked %d times", calls.Load())
	}
	// The console asks for the waveform of the newest finished job only when it has one: a 404 would end its refresh.
	if page, err := assets.ReadFile("index.html"); err != nil || !bytes.Contains(page, []byte("if(newest&&newest.waveform&&lastWave!==newest.id)")) {
		t.Fatalf("the page asks for a waveform that does not exist (%v)", err)
	}
}

func TestImportWithBeatGridXSelected(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	writeBarredWAV(t, filepath.Join(h.root, "Music", "beats.wav"), 24)
	writeSilentWAV(t, filepath.Join(h.root, "Music", "quiet.wav"), 24)
	j := h.importOne(t, "beats.wav")
	if r := h.imported(t, j.TrackID); j.State != "done" || !j.Waveform || r.analyzed != 1 || r.blobs != 3 || r.bpm.Float64 != 128 || !r.key.Valid {
		t.Fatalf("BeatGridX's result: %+v %+v", j, r)
	}
	j = h.importOne(t, "quiet.wav")
	if r := h.imported(t, j.TrackID); j.State != "done" || r.analyzed != 0 || r.blobs != 0 || r.bpm.Valid || r.bpmAnalyzed.Valid || r.key.Int64 != -1 {
		t.Fatalf("a track without a beat is left to the player: %+v %+v", j, r)
	}
}

// The file is still read to its end, so one that was cut off is not filed as a whole track.
func TestImportWithEngineSelectedStillRefusesADamagedFile(t *testing.T) {
	h := newAnalyzerHarness(t)
	var b bytes.Buffer
	if err := testaudio.FLAC(&b, testaudio.Song(8)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.root, "Music"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.root, "Music", "cut.flac"), b.Bytes()[:b.Len()/2], 0o644); err != nil {
		t.Fatal(err)
	}
	if j := h.importOne(t, "cut.flac"); j.State != "error" {
		t.Fatalf("a FLAC cut in half was filed: %+v", j)
	}
}
