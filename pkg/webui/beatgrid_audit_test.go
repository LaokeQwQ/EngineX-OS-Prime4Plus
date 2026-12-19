package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBeatgridAuditInputValidation(t *testing.T) {
	media := t.TempDir()
	if err := os.Mkdir(filepath.Join(media, "USB1"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: media}, nil)
	for _, c := range []struct {
		h    http.HandlerFunc
		url  string
		code int
	}{
		{s.handleBeatgridAudit, "/v1/enginex/beatgrid/audit?drive=../etc&track=1", 400},
		{s.handleBeatgridAudit, "/v1/enginex/beatgrid/audit?drive=USB1&track=x", 400},
		{s.handleBeatgridAudit, "/v1/enginex/beatgrid/audit?drive=MISSING&track=1", 400},
		{s.handleBeatgridAudit, "/v1/enginex/beatgrid/audit?drive=USB1&track=1", 404},   // no library
		{s.handleBeatgridRepair, "/v1/enginex/beatgrid/repair?drive=USB1&track=1", 409}, // not audited
	} {
		w := httptest.NewRecorder()
		c.h(w, httptest.NewRequest(http.MethodGet, c.url, nil))
		if w.Code != c.code {
			t.Errorf("%s: %d, want %d (%s)", c.url, w.Code, c.code, w.Body.String())
		}
	}
	// Gateway dispatch: both /v1/enginex/beatgrid/* routes must reach s handlers through ServeHTTP.
	for _, tc := range []struct {
		method, url string
		code        int
	}{
		{http.MethodGet, "/v1/enginex/beatgrid/audit?drive=USB1&track=1", 404},
		{http.MethodPost, "/v1/enginex/beatgrid/repair?drive=USB1&track=1", 409},
	} {
		req := httptest.NewRequest(tc.method, tc.url, nil)
		req.RemoteAddr = "127.0.0.1:43210"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Errorf("ServeHTTP %s %s: %d, want %d (%s)", tc.method, tc.url, w.Code, tc.code, w.Body.String())
		}
	}
}
