package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHotCuesFailedDatabaseEditNotPublished(t *testing.T) {
	media := t.TempDir()
	dir := filepath.Join(media, "USB", "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "m.db"), []byte("damaged database"), 0644); err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(dir, "enginex_hotcues.json")
	const prior = `{"17":[]}`
	if err := os.WriteFile(sidecar, []byte(prior), 0644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{MediaRoot: media, StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/hotcues", strings.NewReader(`{"drive":"USB","trackId":7,"index":0,"label":"Chorus","color":"#E53935"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Errorf("damaged m.db: got HTTP %d, want conflict", w.Code)
	}
	if got, err := os.ReadFile(sidecar); err != nil || string(got) != prior {
		t.Errorf("failed edit replaced the previous cue sidecar: %v", err)
	}
}
