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

func TestTapWaveformToPreviewSetting(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	if got := s.loadUI(); got.TapWaveformToPreview {
		t.Fatalf("default tap waveform setting = true, want false")
	}

	post := func(value string) (int, uiSettings) {
		rec := httptest.NewRecorder()
		s.uiUpdate(rec, httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?tapWaveformToPreview="+value, nil))
		var got uiSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode %q: %v", value, err)
		}
		return rec.Code, got
	}
	if code, got := post("1"); code != http.StatusOK || !got.TapWaveformToPreview {
		t.Fatalf("enable: status=%d value=%v", code, got.TapWaveformToPreview)
	}
	if conf, err := os.ReadFile(filepath.Join(dir, "settings.conf")); err != nil || !strings.Contains(string(conf), "tap_waveform_preview=1\n") {
		t.Fatalf("settings.conf missing enabled setting: %q (%v)", conf, err)
	}
	if code, got := post("0"); code != http.StatusOK || got.TapWaveformToPreview {
		t.Fatalf("disable: status=%d value=%v", code, got.TapWaveformToPreview)
	}
	if code, _ := post("maybe"); code != http.StatusBadRequest {
		t.Fatalf("invalid setting status=%d, want 400", code)
	}
	if exported := copyUIExport(uiSettings{TapWaveformToPreview: true}); string(exported["tapWaveformToPreview"]) != "true" {
		t.Fatalf("settings copy omitted tapWaveformToPreview: %s", exported["tapWaveformToPreview"])
	}
	html, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-toggle="tapWaveformToPreview"`, "Tap waveform to preview", "点击波形预览", "點擊波形預覽", "Toca la forma de onda para preescuchar"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("index.html missing %q", want)
		}
	}
}
