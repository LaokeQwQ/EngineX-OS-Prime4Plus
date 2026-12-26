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

// #507: the Web Console's Stems quality. Standard is the default and is never written to settings.conf (absent is
// what older builds, stems-processor and every renderer read as Standard); High is saved as stems_quality=high.
func TestStemsQualitySettingPersistsAndDefaultsToStandard(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{UIDir: dir, StateDir: t.TempDir(), AccessToken: "fixture"}
	s := New(cfg, nil)
	defer s.Close()
	call := func(method, query string) (int, uiSettings, string) {
		req := httptest.NewRequest(method, "/v1/enginex/ui"+query, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var got uiSettings
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got, w.Body.String()
	}
	conf := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
		return string(b)
	}
	if code, got, body := call(http.MethodGet, ""); code != http.StatusOK || got.StemsQuality != "standard" {
		t.Fatalf("default: %d %q %s", code, got.StemsQuality, body)
	}
	if code, got, body := call(http.MethodPost, "?stemsQuality=high"); code != http.StatusOK || got.StemsQuality != "high" {
		t.Fatalf("POST high: %d %q %s", code, got.StemsQuality, body)
	}
	if !strings.Contains(conf(), "\nstems_quality=high\n") {
		t.Fatalf("stems_quality=high not saved:\n%s", conf())
	}
	again := New(cfg, nil)
	again.uiMu.Lock()
	loaded := again.loadUI().StemsQuality
	again.uiMu.Unlock()
	again.Close()
	if loaded != "high" {
		t.Fatalf("reloaded %q", loaded)
	}
	// Another setting saved later keeps it.
	if code, got, _ := call(http.MethodPost, "?stemsTarget=lan"); code != http.StatusOK || got.StemsQuality != "high" {
		t.Fatalf("stemsTarget save dropped the quality: %d %q", code, got.StemsQuality)
	}
	if code, _, _ := call(http.MethodPost, "?stemsQuality=ultra"); code != http.StatusBadRequest {
		t.Fatalf("bad value accepted: %d", code)
	}
	if code, got, _ := call(http.MethodPost, "?stemsQuality=standard"); code != http.StatusOK || got.StemsQuality != "standard" {
		t.Fatalf("POST standard: %d %q", code, got.StemsQuality)
	}
	if strings.Contains(conf(), "stems_quality") {
		t.Fatalf("Standard was written:\n%s", conf())
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("stems_quality=bogus\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.uiMu.Lock()
	v := s.loadUI()
	s.uiMu.Unlock()
	if v.StemsQuality != "standard" {
		t.Fatalf("bogus settings.conf value gave %q", v.StemsQuality)
	}
}

// The page offers the setting in all four languages, next to Stems processing, and hides it for On Deck.
func TestStemsQualityConsoleRow(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, want := range []string{`id="stemsQuality"`, `<option value="standard" data-i18n="stemsQualityStandard">`, `<option value="high" data-i18n="stemsQualityHigh">`,
		`stemsQuality:$('stemsQuality').value`, `$('stemsQualityRow').hidden=caps.remoteStems===false||v.stemsTarget==='local'`} {
		if !strings.Contains(page, want) {
			t.Fatalf("index.html lacks %s", want)
		}
	}
	if strings.Index(page, `id="stemsQualityRow"`) < strings.Index(page, `id="stemsTarget"`) {
		t.Fatal("the quality row is not after Stems processing")
	}
	for _, key := range []string{"stemsQuality", "stemsQualityHint", "stemsQualityStandard", "stemsQualityHigh"} {
		i := strings.Index(page, "\n"+key+":[")
		if i < 0 {
			t.Fatalf("no strings for %s", key)
		}
		line := page[i+1 : i+1+strings.Index(page[i+1:], "\n")]
		if strings.Count(line, "','") != 3 {
			t.Fatalf("%s needs four languages: %s", key, line)
		}
	}
}
