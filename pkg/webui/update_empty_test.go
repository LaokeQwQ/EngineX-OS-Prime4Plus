package webui

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestUpdateRequiresNonemptyReleaseTag(t *testing.T) {
	for _, body := range []string{`{}`, `{"tag_name":"  "}`} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), HTTP: client}, nil)
		v := s.checkRelease(t.Context(), defaultGitHubRepo)
		s.Close()
		if v.Error == "" || v.UpdateAvailable || v.Latest != "" || time.Until(v.checked.Add(updateCacheFor)) > time.Minute {
			t.Errorf("%s treated as a successful release check or cached too long: %+v", body, v)
		}
	}
}
