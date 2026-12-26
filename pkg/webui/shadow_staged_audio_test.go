package webui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The audio of a copy waits for its analysis under a hidden name. When /data runs full meanwhile, the space backstop takes
// it: the next attempt brings it again instead of failing on the missing file for as long as the track is loaded.
func TestStagedPeerAudioTakenByTheSpaceBackstop(t *testing.T) {
	song := bytes.Repeat([]byte("song"), 4096)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Unix(1700000000, 0), bytes.NewReader(song))
	}))
	defer peer.Close()
	custom := t.TempDir()
	dir := filepath.Join(custom, "shadow-v3", "peer-1")
	s, cp := &Server{}, &shadowCopy{}
	if err := s.takePeerAudio(t.Context(), cp, dir, peer.URL); err != nil || !cp.whole {
		t.Fatalf("first: whole %v, %v", cp.whole, err)
	}
	reapRebuildable(custom)
	if _, err := os.Stat(cp.staged); err == nil {
		t.Fatal("the backstop left the file")
	}
	if err := s.takePeerAudio(t.Context(), cp, dir, peer.URL); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(cp.staged); err != nil || !bytes.Equal(b, song) {
		t.Fatalf("after the backstop: %d bytes, %v", len(b), err)
	}
}
