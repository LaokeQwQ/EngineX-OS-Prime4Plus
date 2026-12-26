package webui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func newDeckStateTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	sockDir := t.TempDir()
	sock := filepath.Join(sockDir, "analyzer.sock")
	j := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true})})
	t.Cleanup(j.Close)
	s := New(Config{
		AccessToken:  "test",
		UIDir:        t.TempDir(),
		StateDir:     t.TempDir(),
		AnalyzerSock: sock,
	}, j)
	t.Cleanup(s.Close)
	return s, filepath.Join(sockDir, "deck-load-state")
}

func TestAnalyzerDeckStateEndpointSecurityValidationAndPersistence(t *testing.T) {
	s, statePath := newDeckStateTestServer(t)

	post := func(remoteAddr string, hdr map[string]string, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/analyzer/deck-state", strings.NewReader(body))
		req.RemoteAddr = remoteAddr
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	// Non-loopback and tunneled requests must be rejected.
	if w := post("192.168.1.55:4321", nil, `{"deck":1,"state":"loading","file":"a.wav"}`); w.Code != http.StatusForbidden {
		t.Fatalf("LAN remote status = %d, want 403", w.Code)
	}
	if w := post("127.0.0.1:4321", map[string]string{"Cf-Connecting-Ip": "203.0.113.10"}, `{"deck":1,"state":"loading","file":"a.wav"}`); w.Code != http.StatusForbidden {
		t.Fatalf("tunneled remote status = %d, want 403", w.Code)
	}

	// Invalid payloads return 400 and do not create the state file.
	for _, bad := range []string{
		`{`,
		`{"deck":0,"state":"loading","file":"a.wav"}`,
		`{"deck":5,"state":"loading","file":"a.wav"}`,
		`{"deck":1,"state":"playing","file":"a.wav"}`,
		`{"deck":1,"state":"loaded","file":".."}`,
		`{"deck":1,"state":"loaded","file":"dir/.."}`,
		"{\"deck\":1,\"state\":\"loaded\",\"file\":\"bad\\nline.wav\"}",
	} {
		if w := post("127.0.0.1:4321", nil, bad); w.Code != http.StatusBadRequest {
			t.Fatalf("bad body %q status = %d, want 400", bad, w.Code)
		}
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state file should not exist after rejected requests: err=%v", err)
	}

	// Path traversal components are stripped down to the basename, keeping spaces.
	if w := post("127.0.0.1:4321", nil, `{"deck":1,"state":"loading","file":"../../media/USB/Music/Track One (Dub Mix).flac"}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 1 loading status = %d, want 204 (%s)", w.Code, w.Body.String())
	}
	if w := post("[::1]:4321", nil, `{"deck":3,"state":"loaded","file":"C:\\sets\\Deck Three.m4a"}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 3 IPv6 loaded status = %d, want 204 (%s)", w.Code, w.Body.String())
	}
	if w := post("127.0.0.1:4321", nil, `{"deck":1,"state":"loaded","file":"/media/USB/Music/Track One (Dub Mix).flac"}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 1 loaded status = %d, want 204 (%s)", w.Code, w.Body.String())
	}

	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("stat %s: %v", statePath, err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("state file mode = %#o, want 0644", perm)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read %s: %v", statePath, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3:\n%s", len(lines), raw)
	}
	if !strings.HasPrefix(lines[0], "ts=") {
		t.Fatalf("line 0 = %q, want ts=...", lines[0])
	}
	tsVal, err := strconv.ParseInt(strings.TrimPrefix(lines[0], "ts="), 10, 64)
	if err != nil || tsVal <= 0 {
		t.Fatalf("invalid ts header %q: %v", lines[0], err)
	}

	checkLine := func(line string, wantDeck int, wantState, wantFile string) {
		t.Helper()
		parts := strings.SplitN(line, " ", 4)
		if len(parts) != 4 {
			t.Fatalf("malformed line %q", line)
		}
		if parts[0] != fmt.Sprint(wantDeck) || parts[1] != wantState || parts[3] != wantFile {
			t.Fatalf("line %q != (%d %s <ms> %s)", line, wantDeck, wantState, wantFile)
		}
		if ev, err := strconv.ParseInt(parts[2], 10, 64); err != nil || ev <= 0 {
			t.Fatalf("invalid event ms in %q: %v", line, err)
		}
	}
	checkLine(lines[1], 1, "loaded", "Track One (Dub Mix).flac")
	checkLine(lines[2], 3, "loaded", "Deck Three.m4a")

	// Unloading deck 1 drops deck 1 while preserving deck 3.
	if w := post("127.0.0.1:4321", nil, `{"deck":1,"state":"unloaded","file":""}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 1 unloaded status = %d, want 204", w.Code)
	}
	raw, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read %s after unload: %v", statePath, err)
	}
	lines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("after unload got %d lines, want 2:\n%s", len(lines), raw)
	}
	checkLine(lines[1], 3, "loaded", "Deck Three.m4a")

	// Monotonic seq ordering: out-of-order late loading updates must not clobber newer state,
	// while seq=1 resets on a fresh Engine restart.
	if w := post("127.0.0.1:4321", nil, `{"deck":2,"state":"loaded","file":"settle.wav","seq":5}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 2 seq=5 status = %d, want 204", w.Code)
	}
	if w := post("127.0.0.1:4321", nil, `{"deck":2,"state":"loading","file":"","seq":2}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 2 late seq=2 status = %d, want 204", w.Code)
	}
	raw, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read %s after seq=2: %v", statePath, err)
	}
	lines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected deck 2 + deck 3 (3 lines), got:\n%s", raw)
	}
	checkLine(lines[1], 2, "loaded", "settle.wav")
	if w := post("127.0.0.1:4321", nil, `{"deck":2,"state":"unloaded","file":"","seq":6}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 2 seq=6 unload status = %d, want 204", w.Code)
	}
	if w := post("127.0.0.1:4321", nil, `{"deck":2,"state":"loading","file":"","seq":4}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 2 late seq=4 after unload status = %d, want 204", w.Code)
	}
	raw, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read %s after seq=4: %v", statePath, err)
	}
	lines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("late seq=4 must not resurrect unloaded deck 2, got:\n%s", raw)
	}
	checkLine(lines[1], 3, "loaded", "Deck Three.m4a")
	if w := post("127.0.0.1:4321", nil, `{"deck":2,"state":"loading","file":"restart.wav","seq":1}`); w.Code != http.StatusNoContent {
		t.Fatalf("deck 2 seq=1 restart status = %d, want 204", w.Code)
	}
	raw, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read %s after seq=1 restart: %v", statePath, err)
	}
	lines = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("seq=1 restart should re-arm deck 2, got:\n%s", raw)
	}
	checkLine(lines[1], 2, "loading", "restart.wav")

	// Stopping the analyzer service removes deck-load-state.
	s.stopAnalyzerService()
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state file still present after stopAnalyzerService: err=%v", err)
	}
}
