package webui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRemotePlaybackHistoryRecordsOncePerPlay(t *testing.T) {
	state := t.TempDir()
	s := New(Config{AccessToken: "history-code", StateDir: state, UIDir: t.TempDir()}, nil)
	defer s.Close()
	post := func(playing bool, title string) {
		t.Helper()
		body, _ := json.Marshal([]deckState{{Deck: 1, Net: "net://desktop/remote/track", Title: title, Artist: "Remote Artist", Playing: playing}})
		r := httptest.NewRequest(http.MethodPost, "/v1/enginex/decks", bytes.NewReader(body))
		r.RemoteAddr = "127.0.0.1:8080"
		w := httptest.NewRecorder()
		s.decksPost(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("decks post: %d %s", w.Code, w.Body.String())
		}
	}
	post(true, "Remote Song")
	time.Sleep(1100 * time.Millisecond)
	post(false, "Remote Song")
	post(false, "Remote Song")

	r := httptest.NewRequest(http.MethodGet, "/api/history", nil)
	r.Header.Set("Authorization", "Bearer history-code")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("history GET: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Plays []struct{ Title string } `json:"plays"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Plays) != 1 || out.Plays[0].Title != "Remote Song" {
		t.Fatalf("history plays: %+v", out.Plays)
	}
	for _, format := range []string{"csv", "txt", "m3u"} {
		r := httptest.NewRequest(http.MethodGet, "/api/history?format="+format, nil)
		r.Header.Set("Authorization", "Bearer history-code")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Fatalf("history %s: %d %s", format, w.Code, w.Body.String())
		}
	}
	clearReq := httptest.NewRequest(http.MethodDelete, "/api/history", nil)
	clearReq.Header.Set("Authorization", "Bearer history-code")
	clearResp := httptest.NewRecorder()
	s.ServeHTTP(clearResp, clearReq)
	if clearResp.Code != http.StatusOK {
		t.Fatalf("history clear: %d %s", clearResp.Code, clearResp.Body.String())
	}
}

func TestPlaybackHistorySanitizesMediaAndKeepsSourcesSeparate(t *testing.T) {
	s := New(Config{AccessToken: "history-code", StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	t0 := time.Now()
	s.recordHistory([]deckState{{Deck: 2, Net: "local-track", Title: "Local", Artist: "Artist", Playing: true}}, t0, "local", true)
	s.recordHistory([]deckState{{Deck: 1, Net: "prolink-track", Title: "Remote", Artist: "Artist", Name: "A&B [Remix]!.mp3", Playing: true}}, t0, "prolink", false)
	s.recordHistory([]deckState{{Deck: 1, Net: "prolink-track", Title: "Remote", Artist: "Artist", Name: "A&B [Remix]!.mp3", Playing: false}}, t0.Add(2*time.Second), "prolink", false)
	s.flushHistory()
	s.historyMu.Lock()
	plays, err := s.historyStores["prolink"].SnapshotAll()
	s.historyMu.Unlock()
	if err != nil || len(plays) != 1 || plays[0].Media != "" {
		t.Fatalf("plays=%+v err=%v", plays, err)
	}
	s.historyMu.Lock()
	localIdentity := s.historyDecks["local"][2].identity
	s.historyMu.Unlock()
	if localIdentity == "" {
		t.Fatal("a Pro DJ Link observation cleared the local deck state")
	}
}

func TestPrepareListCRUDPersistsAndProtectsRoutes(t *testing.T) {
	state := t.TempDir()
	s := New(Config{AccessToken: "prepare-code", StateDir: state, UIDir: t.TempDir()}, nil)
	defer s.Close()
	request := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer prepare-code")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body.String(), want)
		}
		return w
	}
	request(http.MethodGet, "/api/prepare", "", http.StatusOK)
	first := request(http.MethodPost, "/api/prepare", `{"path":"streaming://tidal/track-1","title":"One","artist":"Artist"}`, http.StatusOK)
	var item prepareItem
	if err := json.Unmarshal(first.Body.Bytes(), &item); err != nil || item.ID == "" {
		t.Fatalf("prepare item: %+v %v", item, err)
	}
	second := request(http.MethodPost, "/api/prepare", `{"path":"Music/two.mp3","drive":"USB"}`, http.StatusOK)
	var item2 prepareItem
	if err := json.Unmarshal(second.Body.Bytes(), &item2); err != nil {
		t.Fatal(err)
	}
	request(http.MethodPatch, "/api/prepare/"+item2.ID, `{"index":0}`, http.StatusOK)
	request(http.MethodDelete, "/api/prepare/"+item.ID, "", http.StatusOK)
	request(http.MethodDelete, "/api/prepare", "", http.StatusOK)

	if _, err := os.Stat(filepath.Join(state, "prepare-list.json")); err != nil {
		t.Fatalf("prepare state missing: %v", err)
	}
	s.Close()
	restarted := New(Config{AccessToken: "prepare-code", StateDir: state, UIDir: t.TempDir()}, nil)
	defer restarted.Close()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/prepare", nil)
	r.Header.Set("Authorization", "Bearer prepare-code")
	restarted.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"items":[]`)) {
		t.Fatalf("prepare restart: %d %s", w.Code, w.Body.String())
	}
	unauth := httptest.NewRecorder()
	restarted.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/prepare", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated prepare route: %d", unauth.Code)
	}
}

func TestPrepareLoadValidatesTunnelAndRemovablePaths(t *testing.T) {
	root := t.TempDir()
	stick := filepath.Join(root, "STICK")
	if err := os.MkdirAll(filepath.Join(stick, "Music"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stick, "Music", "one.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldMounts := remoteMountDevices
	remoteMountDevices = func() map[string]string { return map[string]string{stick: "/dev/sda1"} }
	t.Cleanup(func() { remoteMountDevices = oldMounts })
	s := New(Config{AccessToken: "prepare-code", MediaRoot: root, StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	loopback := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.RemoteAddr = "127.0.0.1:1"
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := loopback(http.MethodPost, "/v1/enginex/ui?remoteLoad=1", ""); w.Code != http.StatusOK {
		t.Fatalf("enable remote load: %d %s", w.Code, w.Body.String())
	}
	if w := loopback(http.MethodPost, "/v1/enginex/remote-load", `{"decks":[{"deck":1,"local":true}]}`); w.Code != http.StatusOK {
		t.Fatalf("remote state: %d %s", w.Code, w.Body.String())
	}
	add := func(path string) string {
		t.Helper()
		body := fmt.Sprintf(`{"path":%q}`, path)
		r := httptest.NewRequest(http.MethodPost, "/api/prepare", strings.NewReader(body))
		r.RemoteAddr = "192.0.2.1:1"
		r.Header.Set("Authorization", "Bearer prepare-code")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("add %q: %d %s", path, w.Code, w.Body.String())
		}
		var item prepareItem
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	load := func(id string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/prepare/"+id+"/load", strings.NewReader(`{"deck":1}`))
		r.RemoteAddr = "192.0.2.1:1"
		r.Header.Set("Authorization", "Bearer prepare-code")
		r.Header.Set("Content-Type", "application/json")
		for key, value := range headers {
			r.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := load(add("Music/one.mp3"), nil); w.Code != http.StatusAccepted {
		t.Fatalf("valid load: %d %s", w.Code, w.Body.String())
	}
	s.remote.mu.Lock()
	requestID := s.remote.reqs[len(s.remote.reqs)-1].ID
	s.remote.mu.Unlock()
	s.remote.report([]remoteDeck{{Deck: 1, Local: true}}, nil, true)
	s.remote.report([]remoteDeck{{Deck: 1, Local: true}}, []remoteLoadUpdate{{ID: requestID, Status: "loaded"}}, true)
	if w := loopback(http.MethodPost, "/v1/enginex/remote-load", `{"decks":[{"deck":1,"local":true}]}`); w.Code != http.StatusOK {
		t.Fatalf("refresh remote state: %d %s", w.Code, w.Body.String())
	}
	if w := load(add("../outside.mp3"), nil); w.Code != http.StatusBadRequest {
		t.Fatalf("traversal load: %d %s", w.Code, w.Body.String())
	}
	if w := load(add("file:///media/STICK/Music/one.mp3"), nil); w.Code != http.StatusBadRequest {
		t.Fatalf("file URI load: %d %s", w.Code, w.Body.String())
	}
	if w := load(add("Music/one.mp3"), map[string]string{"Cf-Connecting-Ip": "198.51.100.10"}); w.Code != http.StatusForbidden {
		t.Fatalf("tunnel load: %d %s", w.Code, w.Body.String())
	}
}

func TestPrepareStoreRecoversTempAndRollsBackSaveFailure(t *testing.T) {
	state := t.TempDir()
	tmp := filepath.Join(state, "prepare-list.json.tmp")
	if err := os.WriteFile(tmp, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := newPrepareStore(state)
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("stale temp remains: %v", err)
	}
	s := New(Config{AccessToken: "prepare-code", StateDir: state, UIDir: t.TempDir()}, nil)
	defer s.Close()
	s.prepare.path = filepath.Join(state, "missing", "prepare-list.json")
	r := httptest.NewRequest(http.MethodPost, "/api/prepare", strings.NewReader(`{"path":"Music/one.mp3"}`))
	r.RemoteAddr = "192.0.2.1:1"
	r.Header.Set("Authorization", "Bearer prepare-code")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("save failure: %d %s", w.Code, w.Body.String())
	}
	if got := len(s.prepare.snapshot()); got != 0 {
		t.Fatalf("in-memory list diverged after save failure: %d", got)
	}
	_ = p
}

func TestHistoryFlushAndCloseWhenQueueIsFull(t *testing.T) {
	s := New(Config{AccessToken: "history-code"}, nil)
	s.historyMu.Lock()
	s.startHistoryWorkerLocked()
	for i := 0; i < cap(s.historyQueue); i++ {
		s.historyQueue <- historyObservation{}
	}
	s.historyMu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		s.flushHistory()
	}()
	go func() {
		defer wg.Done()
		s.Close()
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("history flush and close deadlocked with a full queue")
	}
}
