package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

type peerAnalyzerPair struct {
	t         *testing.T
	mediaRoot string
	vol       string
	mdbA      string
	dbA       *sql.DB
	jobsA     *Jobs
	srvA      *Server
	tsA       *httptest.Server
	hostA     string
	portA     int
	ownerUUID string
	dbUUID    string
	srvB      *Server
	clientB   *http.Client
}

func setupPeerAnalyzerPair(t *testing.T) *peerAnalyzerPair {
	t.Helper()
	mediaRoot := t.TempDir()
	if abs, err := filepath.EvalSymlinks(mediaRoot); err == nil {
		mediaRoot = abs
	}
	vol := filepath.Join(mediaRoot, "USB1")
	mdbA := filepath.Join(vol, "Engine Library", "Database2", "m.db")
	if err := os.MkdirAll(filepath.Dir(mdbA), 0o755); err != nil {
		t.Fatal(err)
	}
	tmpMDB, _, tmpDB := testlibrary.Create(t)
	tmpDB.Close()
	rawDB, err := os.ReadFile(tmpMDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mdbA, rawDB, 0o644); err != nil {
		t.Fatal(err)
	}
	dbA, err := sql.Open("sqlite", mdbA)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dbA.Close() })
	const dbUUID = "11111111-2222-3333-4444-555555555555"
	if _, err := dbA.Exec(`UPDATE Information SET uuid=?`, dbUUID); err != nil {
		t.Fatal(err)
	}
	libA, err := analyzer.OpenLibrary(mdbA)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { libA.Close() })
	jobsA := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Library: libA})
	t.Cleanup(jobsA.Close)

	sockDirA, err := os.MkdirTemp("", "axa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDirA) })
	sockA := filepath.Join(sockDirA, "a.sock")
	const ownerUUID = "aaaa1111-bbbb-2222-cccc-3333dddd4444"
	srvA := New(Config{
		AccessToken:  "test",
		UIDir:        t.TempDir(),
		StateDir:     t.TempDir(),
		MediaRoot:    mediaRoot,
		LinkUUID:     ownerUUID,
		AnalyzerSock: sockA,
	}, jobsA)
	t.Cleanup(func() { srvA.Close() })
	srvA.libraryAnalysis.setInUseTimeout(100 * time.Millisecond)

	tsA := httptest.NewServer(srvA)
	t.Cleanup(tsA.Close)
	if code, v := uiPost(t, tsA.URL, "analyzer=beatgridx"); code != 200 || v.Analyzer != "beatgridx" {
		t.Fatalf("set analyzer beatgridx on A: %d %+v", code, v)
	}

	hostA, portStr, err := net.SplitHostPort(tsA.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	portA, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}

	jobsB := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true})})
	t.Cleanup(jobsB.Close)
	sockDirB, err := os.MkdirTemp("", "axb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDirB) })
	sockB := filepath.Join(sockDirB, "b.sock")
	srvB := New(Config{
		AccessToken:  "test",
		UIDir:        t.TempDir(),
		StateDir:     t.TempDir(),
		MediaRoot:    t.TempDir(),
		LinkUUID:     "bbbb1111-2222-3333-4444-555566667777",
		AnalyzerSock: sockB,
	}, jobsB)
	t.Cleanup(func() { srvB.Close() })
	jobsB.aiBeatgrid = func() bool { return true }

	clientB := &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", sockB)
			},
		},
		Timeout: 40 * time.Second,
	}

	p := &peerAnalyzerPair{
		t:         t,
		mediaRoot: mediaRoot,
		vol:       vol,
		mdbA:      mdbA,
		dbA:       dbA,
		jobsA:     jobsA,
		srvA:      srvA,
		tsA:       tsA,
		hostA:     hostA,
		portA:     portA,
		ownerUUID: ownerUUID,
		dbUUID:    dbUUID,
		srvB:      srvB,
		clientB:   clientB,
	}
	p.heartbeat()
	return p
}

func (p *peerAnalyzerPair) heartbeat() {
	now := time.Now()
	p.srvB.shadow.mu.Lock()
	p.srvB.shadow.peerPort = p.portA
	p.srvB.shadow.peers[p.hostA] = now
	p.srvB.shadow.peerDecks[1] = peerDeck{
		deckState: deckState{Deck: 1, Link: "{" + strings.ToUpper(p.ownerUUID) + "}"},
		ip:        p.hostA,
		at:        now,
	}
	p.srvB.shadow.mu.Unlock()
}

func (p *peerAnalyzerPair) postB(req map[string]any, stream bool) (code int, contentType string, chunked bool, body []byte) {
	p.t.Helper()
	p.heartbeat()
	b, _ := json.Marshal(req)
	r, err := http.NewRequest(http.MethodPost, "http://analyzer"+AnalyzerTrackRoute, bytes.NewReader(b))
	if err != nil {
		p.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	if stream {
		r.Header.Set(analyzerStreamHeader, analyzerStreamValue)
	}
	resp, err := p.clientB.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ = io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), len(resp.TransferEncoding) > 0, body
}

func (p *peerAnalyzerPair) runAnalyzeA(body map[string]any) libraryAnalyzeStatus {
	p.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := p.tsA.Client().Post(p.tsA.URL+libraryAnalyzeRoute, "application/json", bytes.NewReader(b))
	if err != nil {
		p.t.Fatal(err)
	}
	var queued libraryAnalyzeStatus
	_ = json.NewDecoder(resp.Body).Decode(&queued)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || queued.ID == "" {
		p.t.Fatalf("queue response %d %+v", resp.StatusCode, queued)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		r, err := p.tsA.Client().Get(p.tsA.URL + libraryAnalyzeRoute + "/" + queued.ID)
		if err != nil {
			p.t.Fatal(err)
		}
		var st libraryAnalyzeStatus
		_ = json.NewDecoder(r.Body).Decode(&st)
		r.Body.Close()
		switch st.State {
		case "done", "done-with-errors", "error", "canceled":
			return st
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("job timeout: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPeerAnalyzerRelayNetPaths(t *testing.T) {
	noOtherTestsDecks(t)
	p := setupPeerAnalyzerPair(t)
	fileA := filepath.Join(p.vol, "Set", "a.wav")
	writeBarredWAV(t, fileA, 24)
	resA, err := p.dbA.Exec(`INSERT INTO Track(path,filename,title,isAnalyzed,isAvailable) VALUES('../Set/a.wav','a.wav','a',0,1)`)
	if err != nil {
		t.Fatal(err)
	}
	idA, _ := resA.LastInsertId()

	wantA, err := p.jobsA.analyzeTrackNative(fileA, nil, true)
	if err != nil {
		t.Fatal(err)
	}

	// Case 1: net://<peer-link-uuid>/<vol>/Set/a.wav via Peer B's analyzer socket (EXPF v1.1 stream).
	code, ctype, chunked, body := p.postB(map[string]any{
		"path":       "net://" + p.ownerUUID + "/USB1/Set/a.wav",
		"source":     "engine-load",
		"format":     "wav",
		"timeout_ms": 19000,
	}, true)
	if code != http.StatusOK || !chunked || ctype != "application/x-enginex-expf-stream" {
		t.Fatalf("peer net:// link-uuid stream: code=%d chunked=%v ctype=%q body=%q", code, chunked, ctype, body)
	}
	bpm, parts := parseStreamFinal(t, body)
	if bpm != wantA.BPM || !bytes.Equal(parts[0], wantA.TrackData) || !bytes.Equal(parts[1], wantA.BeatData) || !bytes.Equal(parts[2], wantA.Overview) {
		t.Fatalf("peer relayed analysis mismatch: bpm=%.3f vs %.3f", bpm, wantA.BPM)
	}

	// Case 2: net://<m.db-information-uuid>/Set/a.wav (no volume prefix) resolves via Information.uuid on A.
	code, _, _, body = p.postB(map[string]any{
		"path":       "net://" + p.dbUUID + "/Set/a.wav",
		"source":     "engine-load",
		"format":     "wav",
		"timeout_ms": 19000,
	}, false)
	if code != http.StatusOK {
		t.Fatalf("peer net:// db-uuid: code=%d body=%q", code, body)
	}
	bpm2, parts2 := parseEXPF(t, body)
	if bpm2 != wantA.BPM || !bytes.Equal(parts2[0], wantA.TrackData) || !bytes.Equal(parts2[1], wantA.BeatData) || !bytes.Equal(parts2[2], wantA.Overview) {
		t.Fatalf("peer db-uuid analysis mismatch: bpm=%.3f vs %.3f", bpm2, wantA.BPM)
	}

	// Case 3: Owner A holds m.db and stages Staged/staged.wav; Peer B receives staged BeatGridX result without re-decoding.
	stagedFile := filepath.Join(p.vol, "Staged", "staged.wav")
	writeBarredWAV(t, stagedFile, 24)
	release := holdBatchLibrary(t, p.mdbA)
	st := p.runAnalyzeA(map[string]any{"path": filepath.Dir(stagedFile)})
	if st.State != "done" || st.Pending != 1 || st.Analyzed != 0 {
		t.Fatalf("stage batch on A: %+v", st)
	}
	wantStaged, err := p.jobsA.analyzeTrackNative(stagedFile, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var decoded atomic.Bool
	oldAnalyze := analyzeTrackProgress
	analyzeTrackProgress = func(j *Jobs, path string, th *resourceguard.Throttle, on func([]byte) error) (*NativeTrackAnalysis, error) {
		decoded.Store(true)
		return oldAnalyze(j, path, th, on)
	}
	code, _, _, body = p.postB(map[string]any{
		"path":       "net://" + p.ownerUUID + "/USB1/Staged/staged.wav",
		"source":     "engine-load",
		"format":     "wav",
		"timeout_ms": 19000,
	}, false)
	analyzeTrackProgress = oldAnalyze
	release()
	if code != http.StatusOK {
		t.Fatalf("peer staged batch request: code=%d body=%q", code, body)
	}
	if decoded.Load() {
		t.Fatal("owner re-decoded staged track instead of returning staged .batch BeatGridX result")
	}
	bpm3, parts3 := parseEXPF(t, body)
	if bpm3 != wantStaged.BPM || !bytes.Equal(parts3[0], wantStaged.TrackData) || !bytes.Equal(parts3[1], wantStaged.BeatData) || !bytes.Equal(parts3[2], wantStaged.Overview) {
		t.Fatalf("staged batch analysis mismatch: bpm=%.3f vs %.3f", bpm3, wantStaged.BPM)
	}

	// Case 4a: Protected / already-analyzed track on Owner A -> 409 relayed to Peer B (fails open to stock Engine).
	if _, err := p.dbA.Exec(`UPDATE Track SET isAnalyzed=1 WHERE id=?`, idA); err != nil {
		t.Fatal(err)
	}
	code, _, _, body = p.postB(map[string]any{
		"path":       "net://" + p.ownerUUID + "/USB1/Set/a.wav",
		"source":     "engine-load",
		"format":     "wav",
		"timeout_ms": 19000,
	}, true)
	if code != http.StatusConflict {
		t.Fatalf("analyzed track on owner: code=%d body=%q, want 409", code, body)
	}

	// Case 4b: Engine mode selected on Owner A -> 409 relayed to Peer B.
	if _, err := p.dbA.Exec(`UPDATE Track SET isAnalyzed=0 WHERE id=?`, idA); err != nil {
		t.Fatal(err)
	}
	p.jobsA.aiBeatgrid = func() bool { return false }
	code, _, _, body = p.postB(map[string]any{
		"path":       "net://" + p.ownerUUID + "/USB1/Set/a.wav",
		"source":     "engine-load",
		"format":     "wav",
		"timeout_ms": 19000,
	}, true)
	if code != http.StatusConflict {
		t.Fatalf("engine mode on owner: code=%d body=%q, want 409", code, body)
	}
}
