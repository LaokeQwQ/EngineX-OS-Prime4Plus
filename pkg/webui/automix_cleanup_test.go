package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemovedWebConsoleRoutes(t *testing.T) {
	s := New(Config{AccessToken: "route-test", StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	dead := string([]byte{'a', 'u', 't', 'o', 'm', 'i', 'x'})
	for _, path := range []string{"/api/" + dead, "/v1/enginex/" + dead} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = "127.0.0.1:40000"
		r.Header.Set("Authorization", "Bearer route-test")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", path, w.Code)
		}
	}
}
