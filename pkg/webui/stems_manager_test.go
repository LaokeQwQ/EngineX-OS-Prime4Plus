package webui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	smToken    = "stems-mgr-token"
	smUSBUUID  = "11111111-aaaa-bbbb-cccc-222222222222"
	smSDUUID   = "33333333-aaaa-bbbb-cccc-444444444444"
	smDesktop  = "99999999-aaaa-bbbb-cccc-000000000000"
	smDeckStem = "1 " + smUSBUUID + ".stems"
	smOwnStem  = "2 " + smUSBUUID + ".stems"
	smDeskStem = "88 " + smDesktop + ".stems"
)

// smDrive makes <media>/<name>/Engine Library with an m.db and returns the stems dir.
func smDrive(t *testing.T, media, name, uuid string, tracks string) string {
	t.Helper()
	lib := filepath.Join(media, name, "Engine Library")
	stemsDir := filepath.Join(lib, "Stems")
	for _, d := range []string{stemsDir, filepath.Join(lib, "Database2")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(lib, "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE Information (id INTEGER PRIMARY KEY, uuid TEXT)`,
		`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT, title TEXT, artist TEXT, album TEXT, originTrackId INTEGER, originDatabaseUuid TEXT)`,
		fmt.Sprintf(`INSERT INTO Information(id, uuid) VALUES(1, '%s')`, uuid),
		tracks,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	smEnsureAudio(t, lib)
	return stemsDir
}

// smAudioTime is the modification time of the audio files smEnsureAudio writes.
var smAudioTime = time.Unix(1_650_000_000, 0)

// smEnsureAudio writes an audio file for every track of the library at <libRoot> that lists a relative path and has none yet. Since
// issue #12 the Stems Manager pins a track by its audio file (size, time, content), and refuses a track whose file is missing.
func smEnsureAudio(t *testing.T, libRoot string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(libRoot, "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT path FROM Track`)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for rows.Next() {
		var p sql.NullString
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		if p.Valid && strings.TrimSpace(p.String) != "" && !filepath.IsAbs(p.String) {
			paths = append(paths, p.String)
		}
	}
	rows.Close()
	for _, rel := range paths {
		p := filepath.Join(libRoot, filepath.FromSlash(rel))
		if _, err := os.Lstat(p); err == nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("audio:"+rel), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, smAudioTime, smAudioTime); err != nil {
			t.Fatal(err)
		}
	}
}

// smWithTokens gives every item of a POST body the identity token its track's row carries in the list now, as the page does
// (issue #12: a request is queued only with the token of the row the DJ chose). An item whose track lists no token keeps none.
func (g *smRig) smWithTokens(t *testing.T, body string) string {
	t.Helper()
	var req map[string]any
	if json.Unmarshal([]byte(body), &req) != nil {
		return body
	}
	items, ok := req["items"].([]any)
	if !ok {
		return body
	}
	w := g.do(smReq("GET", "/api/stems/files", "", ""))
	var list struct {
		Files []struct {
			LibraryUUID string `json:"libraryUuid"`
			TrackID     int64  `json:"trackId"`
			Token       string `json:"token"`
		} `json:"files"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil {
		t.Fatalf("GET files = %d %s", w.Code, w.Body.String())
	}
	tokens := map[string]string{}
	for _, f := range list.Files {
		if f.Token != "" {
			tokens[stemsKey(f.LibraryUUID, f.TrackID)] = f.Token
		}
	}
	for _, x := range items {
		it, ok := x.(map[string]any)
		if !ok {
			continue
		}
		uuid, _ := it["libraryUuid"].(string)
		id, _ := it["trackId"].(float64)
		if tok := tokens[stemsKey(uuid, int64(id))]; tok != "" {
			it["token"] = tok
		}
	}
	out, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func smReq(method, path, body, origin string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:41234"
	req.Header.Set("Authorization", "Bearer "+smToken)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return req
}

type smQueued struct {
	ID          string `json:"id"`
	Action      string `json:"action"`
	LibraryUUID string `json:"libraryUuid"`
	TrackID     int64  `json:"trackId"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
}

type smRig struct {
	s     *Server
	media string
	state string
	usb   string
}

func newSMRig(t *testing.T) *smRig {
	t.Helper()
	media, state := t.TempDir(), t.TempDir()
	usb := smDrive(t, media, "USB_DJ", smUSBUUID, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES
		(1, '../Music/One.flac', 'One.flac', 'One More Time', 'Daft Punk', '', 1, '%[1]s'),
		(2, '../Music/Two.mp3', 'Two.mp3', 'Levels', 'Avicii', '', 2, '%[1]s'),
		(3, '../Music/Three.wav', 'Three.wav', 'Strobe', 'deadmau5', '', 88, '%[2]s')`, smUSBUUID, smDesktop))
	sd := smDrive(t, media, "SD_DJ", smSDUUID, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid) VALUES
		(1, '../Music/Other.flac', 'Other.flac', 'Other Song', 'Someone', '', 1, '%s')`, smSDUUID))
	now := time.Now()
	write := func(dir, name string, age time.Duration) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("stem-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	write(usb, smDeckStem, 10*time.Second)
	write(usb, smOwnStem, 24*time.Hour)
	write(usb, smDeskStem, 48*time.Hour)
	write(sd, "1 "+smSDUUID+".stems", time.Hour)
	// A render receipt for the first file: made by EngineX's htdemucs renderer.
	rc, _ := json.Marshal([]map[string]any{{"engine": "htdemucs", "backend": "htdemucs", "model": "htdemucs", "target": "lan", "host": "mac.local",
		"startedAt": now.Add(-20 * time.Second).Unix(), "completedAt": now.Add(-10 * time.Second).Unix()}})
	if err := os.WriteFile(filepath.Join(state, "stems-render-history.json"), rc, 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{AccessToken: smToken, MediaRoot: media, StateDir: state, UIDir: t.TempDir()}, nil)
	t.Cleanup(func() { s.Close() })
	return &smRig{s: s, media: media, state: state, usb: usb}
}

func (g *smRig) do(req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	g.s.ServeHTTP(w, req)
	return w
}

type smFile struct {
	Drive       string `json:"drive"`
	Filename    string `json:"filename"`
	Title       string `json:"title"`
	Engine      string `json:"engine"`
	EngineLabel string `json:"engineLabel"`
	LibraryUUID string `json:"libraryUuid"`
	TrackID     int64  `json:"trackId"`
	Renderable  bool   `json:"renderable"`
	// BlockedReason is the machine code of a visible row that is not actionable.
	BlockedReason string `json:"blockedReason"`
}

func (g *smRig) files(t *testing.T, query string) map[string]smFile {
	t.Helper()
	w := g.do(smReq("GET", "/api/stems/files"+query, "", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("GET files = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Files []smFile `json:"files"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	out := map[string]smFile{}
	for _, f := range resp.Files {
		out[f.Drive+"/"+f.Filename] = f
	}
	return out
}

func TestStemsManagerListShowsDesktopDeckAndEngineXStems(t *testing.T) {
	g := newSMRig(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/stems/files", nil)
	req.RemoteAddr = "127.0.0.1:41234"
	g.s.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d, want 401", w.Code)
	}
	all := g.files(t, "")
	if len(all) != 4 {
		t.Fatalf("got %d files, want 4: %+v", len(all), all)
	}
	made := all["USB_DJ/"+smDeckStem]
	if made.Engine != "htdemucs" || made.Title != "One More Time" || !made.Renderable || made.LibraryUUID != smUSBUUID || made.TrackID != 1 {
		t.Fatalf("EngineX stem mismatch: %+v", made)
	}
	desk := all["USB_DJ/"+smDeskStem]
	if desk.Engine != "desktop" || desk.EngineLabel != "Engine DJ Desktop" || desk.Title != "Strobe" || !desk.Renderable || desk.TrackID != 3 {
		t.Fatalf("Desktop stem mismatch: %+v", desk)
	}
	own := all["USB_DJ/"+smOwnStem]
	if own.Engine != "stock" || own.Title != "Levels" {
		t.Fatalf("deck stem mismatch: %+v", own)
	}
	if got := g.files(t, "?q=daft"); len(got) != 1 {
		t.Fatalf("search daft = %d files, want 1", len(got))
	}
	if got := g.files(t, "?drive=SD_DJ"); len(got) != 1 {
		t.Fatalf("drive filter = %d files, want 1", len(got))
	}
	if got := g.files(t, "?engine=desktop"); len(got) != 1 {
		t.Fatalf("engine filter = %d files, want 1", len(got))
	}
}

func (g *smRig) post(t *testing.T, body string) (int, struct {
	Queued   []smQueued `json:"queued"`
	Rejected []struct {
		Reason string `json:"reason"`
	} `json:"rejected"`
}) {
	t.Helper()
	w := g.do(smReq("POST", "/api/stems/requests", g.smWithTokens(t, body), ""))
	var resp struct {
		Queued   []smQueued `json:"queued"`
		Rejected []struct {
			Reason string `json:"reason"`
		} `json:"rejected"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w.Code, resp
}

func TestStemsManagerRequestNeedsExactIdentityAndTouchesNoFile(t *testing.T) {
	g := newSMRig(t)
	item := func(uuid string, id int) string { return fmt.Sprintf(`{"libraryUuid":%q,"trackId":%d}`, uuid, id) }
	// The exact library and track id are queued.
	code, r := g.post(t, `{"action":"recalculate","items":[`+item(smUSBUUID, 2)+`]}`)
	if code != 200 || len(r.Queued) != 1 || r.Queued[0].Action != "recalculate" || r.Queued[0].Status != "pending" || r.Queued[0].TrackID != 2 {
		t.Fatalf("exact request = %d %+v", code, r)
	}
	// A Desktop stem is queued through its local id.
	if code, r = g.post(t, `{"action":"delete","items":[`+item(smUSBUUID, 3)+`]}`); code != 200 || len(r.Queued) != 1 {
		t.Fatalf("desktop request = %d %+v", code, r)
	}
	// The same track again is not queued twice.
	if _, r = g.post(t, `{"action":"delete","items":[`+item(smUSBUUID, 2)+`]}`); len(r.Queued) != 0 || len(r.Rejected) != 1 {
		t.Fatalf("duplicate = %+v", r)
	}
	// Track 1 exists in both libraries: only the exact pair counts, never the id alone.
	if _, r = g.post(t, `{"action":"delete","items":[`+item(smSDUUID, 1)+`,`+item("00000000-0000-0000-0000-000000000000", 1)+`,`+item(smUSBUUID, 77)+`]}`); len(r.Queued) != 1 || r.Queued[0].LibraryUUID != smSDUUID || len(r.Rejected) != 2 {
		t.Fatalf("identity checks = %+v", r)
	}
	for _, bad := range []string{`{"action":"purge","items":[` + item(smUSBUUID, 1) + `]}`, `{"action":"delete","items":[]}`, `{"action":"delete"}`,
		`{"action":"delete","items":[{"trackId":1}]}`, `{"action":"delete","items":[{"libraryUuid":"` + smUSBUUID + `","filename":"1.stems"}]}`} {
		if code, r := g.post(t, bad); code == 200 && len(r.Queued) != 0 {
			t.Fatalf("%s queued %+v", bad, r)
		}
	}
	// The server never touches a stem file.
	if got := g.files(t, ""); len(got) != 4 {
		t.Fatalf("stem files changed: %d left", len(got))
	}
}

func TestStemsManagerRefusesCrossOriginAndAnonymousPosts(t *testing.T) {
	g := newSMRig(t)
	body := `{"action":"delete","items":[{"libraryUuid":"` + smUSBUUID + `","trackId":1}]}`
	if w := g.do(smReq("POST", "/api/stems/requests", body, "https://evil.example")); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST = %d, want 403", w.Code)
	}
	anon := httptest.NewRequest("POST", "/api/stems/requests", strings.NewReader(body))
	anon.RemoteAddr = "127.0.0.1:41234"
	if w := g.do(anon); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous POST = %d, want 401", w.Code)
	}
	if list := g.statusList(t); len(list) != 0 {
		t.Fatalf("%d requests queued by refused posts", len(list))
	}
	// The deck's result route also refuses a request that carries an Origin.
	if w := g.do(smReq("POST", "/v1/enginex/stems/requests/result", `{"id":"x","status":"done"}`, "https://evil.example")); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin result = %d, want 403", w.Code)
	}
}

func TestStemsManagerDeckHandOutAndStatus(t *testing.T) {
	g := newSMRig(t)
	g.post(t, `{"action":"recalculate","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":1},{"libraryUuid":"`+smUSBUUID+`","trackId":2}]}`)
	next := func() *smQueued {
		w := g.do(smReq("GET", "/v1/enginex/stems/requests/next", "", ""))
		var resp struct {
			Request *smQueued `json:"request"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil {
			t.Fatalf("next = %d %s", w.Code, w.Body.String())
		}
		return resp.Request
	}
	first := next()
	if first == nil || first.TrackID != 1 || first.Status != "running" {
		t.Fatalf("first hand-out = %+v", first)
	}
	if second := next(); second != nil {
		t.Fatalf("a second request while one runs: %+v", second)
	}
	report := func(id, status string) int {
		return g.do(smReq("POST", "/v1/enginex/stems/requests/result", fmt.Sprintf(`{"id":%q,"status":%q,"reason":"r"}`, id, status), "")).Code
	}
	if code := report("nope", "done"); code != 404 {
		t.Fatalf("unknown id = %d, want 404", code)
	}
	if code := report(first.ID, "weird"); code != 400 {
		t.Fatalf("bad status = %d, want 400", code)
	}
	if code := report(first.ID, "skipped"); code != 200 {
		t.Fatalf("skipped = %d", code)
	}
	if code := report(first.ID, "done"); code != 404 {
		t.Fatalf("second answer for one request = %d, want 404", code)
	}
	second := next()
	if second == nil || second.TrackID != 2 {
		t.Fatalf("next after answer = %+v", second)
	}
	if code := report(second.ID, "failed"); code != 200 {
		t.Fatalf("failed = %d", code)
	}
	list := g.statusList(t)
	if len(list) != 2 || list[0].Status != "skipped" || list[1].Status != "failed" || list[1].Reason != "r" {
		t.Fatalf("status list = %+v", list)
	}
}

func (g *smRig) statusList(t *testing.T) []smQueued {
	t.Helper()
	w := g.do(smReq("GET", "/api/stems/requests", "", ""))
	var st struct {
		Requests []smQueued `json:"requests"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	return st.Requests
}

// A request the deck took and never answered fails by itself.
func TestStemsManagerRunningRequestExpires(t *testing.T) {
	g := newSMRig(t)
	g.post(t, `{"action":"delete","items":[{"libraryUuid":"`+smUSBUUID+`","trackId":1}]}`)
	g.do(smReq("GET", "/v1/enginex/stems/requests/next", "", ""))
	g.s.stemsMgr.mu.Lock()
	g.s.stemsMgr.reqs[0].At = time.Now().Add(-time.Hour).Unix()
	g.s.stemsMgr.mu.Unlock()
	if list := g.statusList(t); len(list) != 1 || list[0].Status != "failed" {
		t.Fatalf("expired list = %+v", list)
	}
}
