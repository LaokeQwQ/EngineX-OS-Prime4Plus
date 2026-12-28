package webui

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateRequiresNonemptyReleaseTag(t *testing.T) {
	for _, body := range []string{`{}`, `{"tag_name":"  "}`} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		ui := t.TempDir()
		if err := os.WriteFile(filepath.Join(ui, "settings.conf"), []byte("github_mirror=off\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := New(Config{UIDir: ui, StateDir: t.TempDir(), HTTP: client}, nil)
		v := s.checkRelease(t.Context(), defaultGitHubRepo)
		s.Close()
		if v.Error == "" || v.UpdateAvailable || v.Latest != "" || time.Until(v.checked.Add(updateCacheFor)) > time.Minute {
			t.Errorf("%s treated as a successful release check or cached too long: %+v", body, v)
		}
	}
}
