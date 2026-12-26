package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// #507: Deck → Stems quality answered "invalid settings JSON". The page's api() sends Content-Type: application/json with
// every call, and its selects POST ui?key=value with no body. The other settings tests send no Content-Type, so none saw it.
func TestSettingsSelectsPostWithoutABody_507(t *testing.T) {
	values := map[string]string{
		"spotifySource": "deezer", "trackGain": "-3", "stemsTarget": "auto", "stemsQuality": "high",
		"analyzer": "engine", "performanceMode": "club", "rbLibraryView": "merged", "stemsEqPast": "only", "stemsHome": "enginex", "stemsComputers": "all", "computerModeStart": "off",
	}
	page, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	// Every settings POST of the page without a body: its key is in the call, or in the q object built just before it.
	call := regexp.MustCompile(`api\('ui\?'\+new URLSearchParams\((?:\{(\w+):|(q)\))[^;]*?method:'POST'\}\)`)
	object := regexp.MustCompile(`q=\{(\w+):`)
	found := 0
	for _, m := range call.FindAllSubmatchIndex(page, -1) {
		key := ""
		if m[2] >= 0 {
			key = string(page[m[2]:m[3]])
		} else if q := object.FindAllSubmatch(page[max(0, m[0]-900):m[0]], -1); len(q) > 0 {
			key = string(q[len(q)-1][1])
		}
		if _, ok := values[key]; !ok {
			t.Errorf("the page posts ui?%s without a body: add it to this test", key)
		}
		found++
	}
	if found < 8 {
		t.Fatalf("found %d settings calls without a body in index.html, want at least 8", found)
	}

	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	post := func(query, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/ui?"+query, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.uiUpdate(w, r)
		return w
	}
	for key, value := range values {
		w := post(key+"="+value, "")
		if w.Code != http.StatusOK {
			t.Errorf("ui?%s=%s without a body: %d %s", key, value, w.Code, w.Body.String())
			continue
		}
		var reply map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(reply[key]); got != value {
			t.Errorf("%s = %s after ui?%s=%s", key, got, key, value)
		}
	}
	// A body that is there must still be one JSON value, and a refused one changes nothing.
	for _, body := range []string{`{`, `{"stemsQuality":"standard"}{}`, `[]`, `not json`} {
		if w := post("stemsQuality=standard", body); w.Code != http.StatusBadRequest {
			t.Errorf("body %q: %d, want 400", body, w.Code)
		}
	}
	if w := post("", ""); w.Code != http.StatusBadRequest {
		t.Errorf("no query and no body: %d, want 400", w.Code)
	}
	if v := s.loadUI(); v.StemsQuality != stemsQualityHigh {
		t.Errorf("a refused body changed stemsQuality to %q", v.StemsQuality)
	}
}
