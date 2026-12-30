package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/internal/testsmb"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func traktorServer(t *testing.T) (*Server, string, []byte) {
	t.Helper()
	_, root, db := testlibrary.Create(t)
	tree := tf.TraktorSample()
	mp3 := tf.TraktorMP3(&tree, 40, 576)
	if err := os.MkdirAll(filepath.Join(root, "Music"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Music", "a.mp3"), mp3, 0o444); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename) VALUES(1,'../Music/a.mp3','a.mp3')`); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: t.TempDir(), MediaRoot: filepath.Dir(root), HTTP: http.DefaultClient}, nil)
	return s, filepath.Base(root), mp3
}

func traktorCall(t *testing.T, h http.HandlerFunc, method, target, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// Off by default: the import refuses until the Web Console switch is on.
func TestTraktorImportIsOffByDefault(t *testing.T) {
	s, drive, _ := traktorServer(t)
	code, v := traktorCall(t, s.handleTraktorSettings, http.MethodGet, "/api/traktor", "")
	if code != 200 || v["enabled"] != false || v["slots"] != "after-grid" {
		t.Fatalf("defaults: %d %v", code, v)
	}
	if code, _ := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?drive="+drive, ""); code != http.StatusConflict {
		t.Fatalf("import while off: %d", code)
	}
}

func TestTraktorImportFromTheConsole(t *testing.T) {
	s, drive, mp3 := traktorServer(t)
	if code, _ := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true,"slots":"sideways"}`); code != http.StatusBadRequest {
		t.Fatalf("bad slot mode: %d", code)
	}
	if code, v := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true}`); code != 200 || v["slots"] != "after-grid" {
		t.Fatalf("enable: %d %v", code, v)
	}
	for _, bad := range []string{"drive=..", "drive=", "drive=" + drive + "&folder=../../etc"} {
		if code, _ := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?"+bad, ""); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?preview=1&folder=Music&drive="+drive, "")
	if code != 200 || v["preview"] != float64(1) || v["imported"] != float64(0) || v["withTag"] != float64(1) {
		t.Fatalf("preview: %d %v", code, v)
	}
	code, v = traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?drive="+drive, "")
	if code != 200 || v["imported"] != float64(1) {
		t.Fatalf("import: %d %v", code, v)
	}
	tracks, _ := v["tracks"].([]any)
	line, _ := tracks[0].(map[string]any)
	pads, _ := line["pads"].([]any)
	if len(pads) != 2 || !strings.HasPrefix(pads[0].(string), "A ") || !strings.HasPrefix(pads[1].(string), "G ") {
		t.Fatalf("report pads: %v", line)
	}
	code, v = traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?drive="+drive, "")
	if code != 200 || v["imported"] != float64(0) || v["skipped"] != float64(1) {
		t.Fatalf("second import: %d %v", code, v)
	}
	b, err := os.ReadFile(filepath.Join(s.mediaRoot(), drive, "Music", "a.mp3"))
	if err != nil || !bytes.Equal(b, mp3) {
		t.Fatal("the MP3 changed")
	}
}

func TestTraktorDoesNotTrimAMissingPickedFolder(t *testing.T) {
	for _, name := range []string{" Music", " "} {
		t.Run(url.QueryEscape(name), func(t *testing.T) {
			s, drive, _ := traktorServer(t)
			root := filepath.Join(s.mediaRoot(), drive)
			picked := filepath.Join(root, name)
			if err := os.Mkdir(picked, 0o755); err != nil {
				t.Fatal(err)
			}
			if code, v := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true}`); code != http.StatusOK {
				t.Fatalf("enable: %d %v", code, v)
			}
			q := url.Values{"drive": {drive}, "mount": {s.mountOf(root)}, "folder": {name}}
			if code, v := traktorCall(t, s.handleTraktorFolders, http.MethodGet, "/api/traktor/folders?"+q.Encode(), ""); code != http.StatusOK {
				t.Fatalf("browse: %d %v", code, v)
			}
			if err := os.Remove(picked); err != nil {
				t.Fatal(err)
			}
			q.Set("overwrite", "1")
			q.Set("folderExact", "1")
			code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?"+q.Encode(), "")
			if code != http.StatusNotFound || v["error"] != errFolderGone.Error() {
				t.Errorf("the missing folder %q was not rejected: %d %v", name, code, v)
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var rows int
			if err := db.QueryRow(`SELECT count(*) FROM PerformanceData WHERE trackId=1 AND length(quickCues)>0`).Scan(&rows); err != nil || rows != 0 {
				t.Fatalf("the untouched Music folder: cue rows %d, %v", rows, err)
			}
		})
	}
}

// A reporter had 588 tracks skipped as "tag-damaged" and nothing in the log that said more (#505).
func TestTraktorImportLogsWhatItCouldNotRead(t *testing.T) {
	s, drive, _ := traktorServer(t)
	root := filepath.Join(s.mediaRoot(), drive)
	bad := append(tf.ID3Tag(3, tf.PrivFrame("TRAKTOR4", []byte{1, 2, 3})), tf.MP3Stream44k(8, 576)...)
	if err := os.WriteFile(filepath.Join(root, "Music", "a private name.mp3"), bad, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename) VALUES(2,'../Music/a private name.mp3','a private name.mp3')`); err != nil {
		t.Fatal(err)
	}
	if code, v := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true}`); code != 200 {
		t.Fatalf("enable: %d %v", code, v)
	}
	var buf syncBuffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?preview=1&drive="+drive, "")
	if code != 200 {
		t.Fatalf("preview: %d %v", code, v)
	}
	want := "traktor preview from a drive: checked=2 withTraktorData=2 imported=0 queued=0 wouldImport=1 skipped=1 interrupted=false " +
		"reasons: tag-damaged 1 (track 2: Traktor data is damaged: truncated frame header)"
	if out := buf.String(); !strings.Contains(out, want) || strings.Contains(out, "private") {
		t.Fatalf("log: %s", out)
	}
}

// The deck-local /v1 paths go through the streaming gateway's own mux: the Traktor routes must
// be registered there, or Engine-side callers get a gateway list instead of the setting.
func TestTraktorRoutesReachTheHandlersThroughTheGateway(t *testing.T) {
	s, drive, _ := traktorServer(t)
	call := func(method, target, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:40000"
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, v := call(http.MethodGet, "/v1/enginex/traktor", ""); code != 200 || v["enabled"] != false || v["slots"] != "after-grid" {
		t.Fatalf("GET /v1/enginex/traktor: %d %v", code, v)
	}
	if code, v := call(http.MethodPost, "/v1/enginex/traktor/import?drive="+drive, ""); code != http.StatusConflict {
		t.Fatalf("import while off: %d %v", code, v)
	}
	if code, v := call(http.MethodPost, "/v1/enginex/traktor", `{"enabled":true}`); code != 200 || v["enabled"] != true {
		t.Fatalf("enable: %d %v", code, v)
	}
	if code, v := call(http.MethodPost, "/v1/enginex/traktor/import?preview=1&drive="+drive, ""); code != 200 || v["withTag"] != float64(1) {
		t.Fatalf("preview: %d %v", code, v)
	}
}

// #505 round 2: a track EngineX serves from an SMB NAS (read-only share) gets its Traktor data in
// Engine's streamed row (stm.db), through the queue the guardian applies before Engine starts.
func TestTraktorNASImportFromAReadOnlyShare(t *testing.T) {
	smb := testsmb.Start(t)
	tree := tf.TraktorSample()
	mp3 := tf.TraktorMP3(&tree, 40, 576)
	if err := os.MkdirAll(filepath.Join(smb.Root, "Sets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(smb.Root, "Sets", "a.mp3"), mp3, 0o400); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	old := shadowDataRoot
	shadowDataRoot = data
	t.Cleanup(func() { shadowDataRoot = old })
	internal := filepath.Join(data, "AppDataUser/AIR Music Technology/Engine")
	db2 := filepath.Join(internal, "Engine Library", "Database2")
	src, _, _ := testlibrary.Create(t)
	empty, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(db2, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"m.db", enginedb.STMFile} {
		if err := os.WriteFile(filepath.Join(db2, name), empty, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stm, err := sql.Open("sqlite", filepath.Join(db2, enginedb.STMFile))
	if err != nil {
		t.Fatal(err)
	}
	defer stm.Close()
	if _, err := stm.Exec(`INSERT INTO Track(id,path,filename,uri) VALUES(5,'../../../data/downloads/TIDAL/x.mp3','x.mp3',?)`, enginedb.StreamingURIPrefix+"42"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	s := New(Config{UIDir: dir, MediaRoot: t.TempDir(), HTTP: http.DefaultClient}, nil)
	cfg := providers.NASConfig{Protocol: "smb", URL: smb.URL, Username: smb.User, Password: smb.Password, Enabled: true}
	b, _ := json.Marshal(cfg)
	w := httptest.NewRecorder()
	s.handleNASConfig(w, httptest.NewRequest("POST", "/api/nas", bytes.NewReader(b)))
	if w.Code != 200 {
		t.Fatalf("NAS save: %d %s", w.Code, w.Body.String())
	}
	s.tidal.mu.Lock()
	s.tidal.tracks[42] = trackRef{track: providers.Track{ID: "Sets/a.mp3", Title: "a", Provider: "smb"}, session: nasScope}
	s.tidal.tracks[43] = trackRef{track: providers.Track{ID: "Sets/b.flac", Title: "b", Provider: "smb"}, session: nasScope}
	s.tidal.mu.Unlock()

	if code, _ := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?source=nas", ""); code != http.StatusConflict {
		t.Fatalf("NAS import while off: %d", code)
	}
	if code, _ := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true}`); code != 200 {
		t.Fatal("enable")
	}
	code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?source=nas&preview=1", "")
	if code != 200 || v["preview"] != float64(1) || v["withTag"] != float64(1) || v["checked"] != float64(1) {
		t.Fatalf("NAS preview: %d %v", code, v)
	}
	if _, err := os.Stat(filepath.Join(db2, enginedb.PendingFile)); !os.IsNotExist(err) {
		t.Fatal("preview queued")
	}
	code, v = traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?source=nas&folder=Sets", "")
	if code != 200 || v["queued"] != float64(1) {
		t.Fatalf("NAS import: %d %v", code, v)
	}
	if n, err := enginedb.ApplyPending(context.Background(), internal); err != nil || n != 1 {
		t.Fatalf("apply before Engine starts: %d %v", n, err)
	}
	var cues []byte
	if err := stm.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=5`).Scan(&cues); err != nil || len(cues) == 0 {
		t.Fatalf("stm row: %v", err)
	}
	code, v = traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?source=nas", "")
	if code != 200 || v["queued"] != float64(0) || v["skipped"] != float64(1) {
		t.Fatalf("second NAS import: %d %v", code, v)
	}
	if code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, "/api/traktor/import?source=nas&folder=Other", ""); code != 200 || v["checked"] != float64(0) {
		t.Fatalf("folder filter: %d %v", code, v)
	}
	got, _ := os.ReadFile(filepath.Join(smb.Root, "Sets", "a.mp3"))
	if !bytes.Equal(got, mp3) {
		t.Fatal("the file on the share changed")
	}
}

// A NAS request is not for a selected local drive. The import must classify
// it before checking a local mount, just as the folder browser does (#610 No.138).
func TestTraktorNASImportDoesNotCheckLocalMount(t *testing.T) {
	s, drive, _ := traktorServer(t)
	old := shadowDataRoot
	shadowDataRoot = t.TempDir()
	t.Cleanup(func() { shadowDataRoot = old })
	const endpoint = "/api/traktor/import?"
	// The import switch still gates a network request with an irrelevant mount.
	if code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, endpoint+"source=nas&preview=1&mount=stale", ""); code != http.StatusConflict || v["error"] != "the Traktor import is turned off" {
		t.Errorf("NAS import while off, with mount: %d %v", code, v)
	}
	if code, v := traktorCall(t, s.handleTraktorSettings, http.MethodPost, "/api/traktor", `{"enabled":true}`); code != http.StatusOK {
		t.Fatalf("enable: %d %v", code, v)
	}
	for _, query := range []string{"source=nas&preview=1", "source=nas&preview=1&mount=stale", "source=nas&preview=1&drive=" + url.QueryEscape(drive) + "&mount=stale"} {
		if code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, endpoint+query, ""); code != http.StatusOK || v["drive"] != traktorNASSource || v["dryRun"] != true || v["checked"] != float64(0) {
			t.Errorf("NAS %q should be a network preview: %d %v", query, code, v)
		}
	}
	// The stale-token rejection remains in force for an actually selected drive.
	q := url.Values{"drive": {drive}, "preview": {"1"}, "mount": {"stale"}}
	if code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, endpoint+q.Encode(), ""); code != http.StatusConflict || v["error"] != errDriveChanged.Error() {
		t.Errorf("stale local mount: %d %v", code, v)
	}
	q.Set("mount", s.mountOf(filepath.Join(s.mediaRoot(), drive)))
	if code, v := traktorCall(t, s.handleTraktorImport, http.MethodPost, endpoint+q.Encode(), ""); code != http.StatusOK || v["drive"] != drive || v["preview"] != float64(1) {
		t.Errorf("valid local mount: %d %v", code, v)
	}
}
