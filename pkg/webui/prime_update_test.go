package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrimeSharedUpdateCheck(t *testing.T) {
	var hits atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(50 * time.Millisecond)
		w.Write([]byte(`{"tag_name":"v5.4.0.4","assets":[{"name":"notes.txt"}]}`))
	}))
	defer gh.Close()
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), VersionFile: t.TempDir() + "/version", GitHubURL: gh.URL}, nil)
	defer s.Close()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			path := "/api/update"
			if i%2 == 0 {
				path = "/v1/enginex/update"
			}
			w := httptest.NewRecorder()
			s.update(w, httptest.NewRequest("GET", path, nil))
			var v updateStatus
			if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || v.Latest != "v5.4.0.4" || v.Updating {
				t.Errorf("status %s: %v", w.Body, err)
			}
		}(i)
	}
	wg.Wait()
	if n := hits.Load(); n != 1 {
		t.Fatalf("one release check should serve both interfaces, got %d", n)
	}
}

func TestPrimeRejectsOutdatedConfirmation(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.updateCache = updateStatus{Repo: defaultGitHubRepo, Latest: "v5.4.0.4", UpdateAvailable: true, DownloadURL: "https://example.invalid/PRIME4PLUS-Update.img", checked: time.Now()}
	for _, query := range []string{"target=v5.4.0.3", "target=v5.4.0.4&source=other/fork"} {
		w := httptest.NewRecorder()
		s.update(w, httptest.NewRequest("GET", "/v1/enginex/update?apply=1&"+query, nil))
		var status updateStatus
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.Error == "" || status.Updating || s.updateCache.Updating {
			t.Fatalf("stale approval: %s", w.Body)
		}
	}
}
