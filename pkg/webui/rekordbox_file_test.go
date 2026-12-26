package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// fileServer is a deck with one drive, STICK, that has a rekordbox export of n tracks, and a client of the hook's socket.
func fileServer(t *testing.T, n int, take func(stick string)) (stick string, ask func(route string, req rbFileRequest) (int, []byte)) {
	t.Helper()
	media := t.TempDir()
	stick = filepath.Join(media, "STICK")
	if err := os.MkdirAll(stick, 0o755); err != nil {
		t.Fatal(err)
	}
	testfixture.LargeExport(t, stick, n)
	take(stick)
	sock := shortSockPath(t, "rb-ondemand.sock")
	srv := New(Config{StateDir: t.TempDir(), MediaRoot: media, RekordboxOnDemandSock: sock}, nil)
	t.Cleanup(func() { srv.Close() })
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	return stick, func(route string, req rbFileRequest) (int, []byte) {
		t.Helper()
		body, _ := json.Marshal(req)
		resp, err := client.Post("http://unix"+route, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b
	}
}

func convert(t *testing.T) func(string) {
	return func(stick string) {
		t.Helper()
		if _, err := bridge.ConvertAtMount(context.Background(), stick, bridge.MountOptions{OnDemand: true}); err != nil {
			t.Fatal(err)
		}
	}
}

// parts splits an analysis reply as the hook does.
func parts(t *testing.T, b []byte) (expf, rgb []byte) {
	t.Helper()
	if !bytes.HasPrefix(b, []byte("RBXP1")) {
		t.Fatalf("reply %.80q", b)
	}
	b = b[5:]
	var out [2][]byte
	for i := range out {
		n := binary.LittleEndian.Uint32(b)
		out[i], b = b[4:4+n], b[4+n:]
	}
	if len(b) != 0 || !bytes.HasPrefix(out[0], []byte("EXPF")) {
		t.Fatalf("%d bytes left, first part %.8q", len(b), out[0])
	}
	return out[0], out[1]
}

// What OfflineAnalyzer asks before it analyses a file: rekordbox's own analysis, for a row the bridge made, for one
// Engine made, and for a drive that has no library of the bridge's.
func TestRekordboxAnalysisRoute(t *testing.T) {
	stick, ask := fileServer(t, 2, convert(t))
	file := filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))
	status, body := ask(RekordboxAnalysisRoute, rbFileRequest{File: file})
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}
	expf, rgb := parts(t, body)
	if !enginedb.ValidRGBOverview(rgb) {
		t.Fatalf("no colour overview (%d bytes)", len(rgb))
	}

	// The same file on a drive without a library (read-only, or not read yet).
	bare, askBare := fileServer(t, 2, func(string) {})
	status, body = askBare(RekordboxAnalysisRoute, rbFileRequest{File: filepath.Join(bare, filepath.FromSlash(testfixture.LargeTrackPath(1)))})
	if status != http.StatusOK {
		t.Fatalf("without a library: status %d: %s", status, body)
	}
	if e, _ := parts(t, body); !bytes.Equal(e, expf) {
		t.Fatal("without a library: another analysis")
	}

	// A row Engine made itself: the row fill leaves it alone, the analysis is rekordbox's all the same.
	dir := filepath.Join(stick, "Engine Library", "Database2")
	snap, err := rbstate.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range snap.Tracks {
		tr.Native = true
	}
	if err = snap.Save(dir); err != nil {
		t.Fatal(err)
	}
	if status, body = ask(RekordboxAnalysisRoute, rbFileRequest{File: file}); status != http.StatusOK {
		t.Fatalf("Engine's own row: status %d: %s", status, body)
	}
	parts(t, body)

}

// Engine's loader read the row empty, because the stick was slower than the load can wait or the read was one the hook
// does not hold up. Before OfflineAnalyzer asks, another read of the same track fills the row. The question is still that
// load's: rekordbox's analysis is the answer, for the bridge's row and for one of Engine's own.
func TestRekordboxAnalysisOfARowFilledInBetween(t *testing.T) {
	t.Setenv(rbstate.StageEnv, t.TempDir())
	stick, ask := fileServer(t, 1, convert(t))
	file := filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))
	dir := filepath.Join(stick, "Engine Library", "Database2")
	_, want := ask(RekordboxAnalysisRoute, rbFileRequest{File: file})
	db, err := sql.Open("sqlite", filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE Track SET isAnalyzed = 1; UPDATE PerformanceData SET trackData = X'01', beatData = X'01', overviewWaveFormData = X'01'`); err != nil {
		t.Fatal(err)
	}
	check := func(what string) {
		t.Helper()
		status, body := ask(RekordboxAnalysisRoute, rbFileRequest{File: file})
		if status != http.StatusOK {
			t.Fatalf("%s: status %d (%s): Engine would calculate the track again", what, status, body)
		}
		got, _ := parts(t, body)
		if w, _ := parts(t, want); !bytes.Equal(got, w) {
			t.Fatalf("%s: another analysis than before the row was filled", what)
		}
	}
	check("the bridge's row")
	snap, err := rbstate.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Engine has the track without rekordbox's hot cues now, and the row is marked for it. A load that only lacked the
	// colour overview had read them: it marks nothing.
	marks := func() int {
		root, err := rbstate.StageRoot()
		if err != nil {
			t.Fatal(err)
		}
		files, _ := os.ReadDir(filepath.Join(root, snap.LibraryUUID, "owed"))
		return len(files)
	}
	if n := marks(); n != 1 {
		t.Fatalf("%d rows marked as owed their cues, want 1", n)
	}
	root, _ := rbstate.StageRoot()
	if err = os.RemoveAll(filepath.Join(root, snap.LibraryUUID, "owed")); err != nil {
		t.Fatal(err)
	}
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: file, RGB: true}); status != http.StatusOK || marks() != 0 {
		t.Fatalf("only the colours: status %d, %d rows marked", status, marks())
	}
	for _, tr := range snap.Tracks {
		tr.Native = true
	}
	if err = snap.Save(dir); err != nil {
		t.Fatal(err)
	}
	check("Engine's own row")
}

func TestRekordboxFileRoutesRefuse(t *testing.T) {
	stick, ask := fileServer(t, 1, convert(t))
	file := filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))
	for _, bad := range []string{"", "relative.mp3", "/etc/passwd", filepath.Join(stick, "..", "..", "x.mp3"), stick, filepath.Join(stick, "..", "GONE", "a.mp3")} {
		if status, body := ask(RekordboxAnalysisRoute, rbFileRequest{File: bad}); status != http.StatusNotFound {
			t.Errorf("%q: status %d: %s", bad, status, body)
		}
	}
	if status, body := ask(RekordboxAnalysisRoute, rbFileRequest{File: file}); status != http.StatusOK {
		t.Errorf("status %d: %s", status, body)
	}
	// The DJ switched the import off for this drive.
	if err := os.WriteFile(filepath.Join(stick, "ENGINEX-RB-OFF"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: file}); status != http.StatusNotFound {
		t.Errorf("import switched off: status %d", status)
	}
}

// A file with cues that the drive does not give once: the row is not filled, or write-back would take the cues it lacks
// for deleted ones. Engine still gets rekordbox's analysis, with the row marked, and the next load asks the drive again.
func TestRowIsNotFilledWithoutAllCues(t *testing.T) {
	t.Setenv(rbstate.StageEnv, t.TempDir())
	media := t.TempDir()
	stick := filepath.Join(media, "STICK")
	if err := os.MkdirAll(stick, 0o755); err != nil {
		t.Fatal(err)
	}
	testfixture.LargeExport(t, stick, 1)
	convert(t)(stick)
	srv := New(Config{StateDir: t.TempDir(), MediaRoot: media}, nil)
	t.Cleanup(func() { srv.Close() })
	post := func(h func(http.ResponseWriter, *http.Request), req any) int {
		t.Helper()
		body, _ := json.Marshal(req)
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)))
		return w.Code
	}
	fill := func() int {
		return post(func(w http.ResponseWriter, r *http.Request) { srv.serveRekordboxOnDemand(w, r, true) },
			rbOnDemandRequest{Mount: stick, Path: "../" + testfixture.LargeTrackPath(1)})
	}
	ext := filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000.EXT")
	if err := os.Rename(ext, ext+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/proc/self/mem", ext); err != nil {
		t.Fatal(err)
	}
	analysis := post(srv.serveRekordboxAnalysis, rbFileRequest{File: filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))})
	if code := fill(); code != http.StatusServiceUnavailable || analysis != http.StatusOK {
		t.Fatalf("row fill: status %d, analysis %d; want 503 and 200", code, analysis)
	}
	head, err := rbstate.ReadHeader(filepath.Join(stick, "Engine Library", "Database2"))
	if err != nil {
		t.Fatal(err)
	}
	root, _ := rbstate.StageRoot()
	if files, _ := os.ReadDir(filepath.Join(root, head.LibraryUUID, "owed")); len(files) != 1 {
		t.Fatalf("%d rows marked, want 1", len(files))
	}
	if err := os.Rename(ext+".away", ext); err != nil {
		t.Fatal(err)
	}
	if code := fill(); code != http.StatusOK {
		t.Fatalf("the drive answers again: status %d", code)
	}
}

// The hook gave up waiting for a slow stick. Engine stores the track without rekordbox's cues then, so the row is marked.
func TestRowIsMarkedWhenNobodyWaitsForTheAnalysis(t *testing.T) {
	t.Setenv(rbstate.StageEnv, t.TempDir())
	media := t.TempDir()
	stick := filepath.Join(media, "STICK")
	if err := os.MkdirAll(stick, 0o755); err != nil {
		t.Fatal(err)
	}
	testfixture.LargeExport(t, stick, 1)
	convert(t)(stick)
	srv := New(Config{StateDir: t.TempDir(), MediaRoot: media}, nil)
	t.Cleanup(func() { srv.Close() })
	body, _ := json.Marshal(rbFileRequest{File: filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))})
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	srv.serveRekordboxAnalysis(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)).WithContext(gone))
	root, err := rbstate.StageRoot()
	if err != nil {
		t.Fatal(err)
	}
	if marks, _ := filepath.Glob(filepath.Join(root, "*", "owed", "*")); len(marks) != 1 {
		t.Fatalf("%d rows marked, want 1", len(marks))
	}
}

// The row cannot be marked: Engine does not get rekordbox's analysis then. Its own grid in the row tells write-back later
// that rekordbox's cues were never on the deck (pkg/bridge, engineGrid).
func TestNoAnalysisWithoutTheMark(t *testing.T) {
	stick, ask := fileServer(t, 1, convert(t))
	full := filepath.Join(t.TempDir(), "full")
	if err := os.WriteFile(full, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(rbstate.StageEnv, filepath.Join(full, "stage")) // below a file: nothing can be written there
	mark := filepath.Join(stick, "Engine Library", "Database2", ".rb-cues-owed")
	if err := os.Mkdir(mark, 0o755); err != nil { // nor on the stick
		t.Fatal(err)
	}
	file := filepath.Join(stick, filepath.FromSlash(testfixture.LargeTrackPath(1)))
	if status, body := ask(RekordboxAnalysisRoute, rbFileRequest{File: file}); status != http.StatusServiceUnavailable {
		t.Fatalf("status %d (%d bytes), want 503", status, len(body))
	}
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: file, RGB: true}); status != http.StatusOK {
		t.Fatalf("only the colours: status %d", status)
	}
	// One of the two marks is enough.
	if err := os.Remove(mark); err != nil {
		t.Fatal(err)
	}
	if status, _ := ask(RekordboxAnalysisRoute, rbFileRequest{File: file}); status != http.StatusOK {
		t.Fatalf("marked on the stick only: status %d", status)
	}
	if b, err := os.ReadFile(mark); err != nil || len(b) == 0 {
		t.Fatalf("no mark on the stick: %v", err)
	}
}
