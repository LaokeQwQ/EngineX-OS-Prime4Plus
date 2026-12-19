package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProlinkExportAliasUsesSingleShareSetting(t *testing.T) {
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: t.TempDir()}, nil)
	defer s.Close()
	for _, tc := range []struct {
		query   string
		status  int
		enabled bool
	}{
		{"export=1", 200, true},
		{"share=0&export=1", 400, true},
		{"share=1&export=no", 400, true},
		{"share=1&export=1", 200, true},
		{"export=0", 200, false},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/prolink?"+tc.query, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.status || s.ProlinkShareEnabled() != tc.enabled {
			t.Errorf("%s: HTTP %d enabled=%t, want %d %t", tc.query, w.Code, s.ProlinkShareEnabled(), tc.status, tc.enabled)
		}
	}
}
