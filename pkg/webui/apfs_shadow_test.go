package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAPFSShadowSettingAndCapabilities(t *testing.T) {
	// Capabilities: only AZ04 boards (PRIME4G2, SYSTEMONE) expose APFS shadow; others stay false.
	for _, b := range []string{"PRIME4G2", "SYSTEMONE"} {
		if !boardCapabilities(b).APFSShadow {
			t.Fatalf("boardCapabilities(%q).APFSShadow = false, want true", b)
		}
	}
	for _, b := range []string{"", "SC5000", "PRIME4", "SCLIVE4", "PRIME4PLUS", "MIXSTREAMPRO"} {
		if boardCapabilities(b).APFSShadow {
			t.Fatalf("boardCapabilities(%q).APFSShadow = true, want false", b)
		}
	}

	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)

	// Default is off and omitted from a clean settings.conf.
	if v := s.loadUI(); v.APFSShadow {
		t.Fatalf("default APFSShadow = true, want false")
	}

	// Enable via POST /v1/enginex/ui?apfsShadow=1.
	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?apfsShadow=1", nil)
	rec := httptest.NewRecorder()
	s.uiUpdate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable apfsShadow status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		APFSShadow bool `json:"apfsShadow"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.APFSShadow {
		t.Fatalf("response apfsShadow = false after enable")
	}
	confBytes, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatalf("read settings.conf: %v", err)
	}
	if !strings.Contains(string(confBytes), "apfs_shadow=1\n") {
		t.Fatalf("settings.conf missing apfs_shadow=1:\n%s", confBytes)
	}

	// Disable via POST /v1/enginex/ui?apfsShadow=0.
	req = httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?apfsShadow=0", nil)
	rec = httptest.NewRecorder()
	s.uiUpdate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable apfsShadow status = %d: %s", rec.Code, rec.Body.String())
	}
	if s.loadUI().APFSShadow {
		t.Fatalf("APFSShadow still true after disable")
	}

	// Reject invalid values.
	req = httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?apfsShadow=maybe", nil)
	rec = httptest.NewRecorder()
	s.uiUpdate(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid apfsShadow status = %d, want 400", rec.Code)
	}

	// Verify Web Console HTML exposes the exact setting label and toggle.
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	for _, want := range []string{
		`data-toggle="apfsShadow"`,
		`APFS drives (read-only, experimental)`,
		`!caps.apfsShadow`,
	} {
		if !strings.Contains(string(html), want) {
			t.Errorf("index.html missing %q", want)
		}
	}
}
