package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Perf wave 2: the Web Console switch "Rest the screen while the deck view is hidden" (pauseHiddenWaveforms /
// pause_hidden_waveforms). It follows uiPauseHiddenWaveformsDefault, settings.conf keeps only a value that differs from the
// default, and a hand-edited 0 / 1 / false is read back.
func TestPauseHiddenWaveformsSwitchDefaultsAndPersists(t *testing.T) {
	dir := t.TempDir()
	token := "secret-code"
	cfg := Config{AccessToken: token, UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()
	client := srv.Client()
	get := func(url string) uiSettings {
		t.Helper()
		req, _ := http.NewRequest("GET", url+"/api/ui", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v uiSettings
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	post := func(params string) int {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+"/api/ui?"+params, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	conf := func() []string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return splitLines(b)
	}

	if v := get(srv.URL); v.PauseHiddenWaveforms != uiPauseHiddenWaveformsDefault {
		t.Fatalf("default = %v, want uiPauseHiddenWaveformsDefault (%v)", v.PauseHiddenWaveforms, uiPauseHiddenWaveformsDefault)
	}
	if !uiPauseHiddenWaveformsDefault {
		t.Fatal("test builds of the perf wave carry the switch on")
	}

	// Off is stored and survives a new server; the JSON key the deck reads is pauseHiddenWaveforms.
	if code := post("pauseHiddenWaveforms=0"); code != 200 {
		t.Fatalf("POST pauseHiddenWaveforms=0: %d", code)
	}
	if !slices.Contains(conf(), "pause_hidden_waveforms=0") {
		t.Fatalf("settings.conf has no pause_hidden_waveforms=0: %q", conf())
	}
	srv2 := httptest.NewServer(New(cfg, nil))
	if v := get(srv2.URL); v.PauseHiddenWaveforms {
		t.Fatal("pause_hidden_waveforms=0 was not read back")
	}
	srv2.Close()
	b, _ := json.Marshal(uiSettings{PauseHiddenWaveforms: true})
	if !strings.Contains(string(b), `"pauseHiddenWaveforms":true`) {
		t.Fatalf("JSON key: %s", b)
	}

	// Back to the default: nothing is stored, so a later change of the default reaches this deck too.
	if code := post("pauseHiddenWaveforms=1"); code != 200 {
		t.Fatalf("POST pauseHiddenWaveforms=1: %d", code)
	}
	for _, l := range conf() {
		if strings.HasPrefix(l, "pause_hidden_waveforms=") {
			t.Fatalf("the default is stored: %q", l)
		}
	}

	// A hand-edited value and a bad request.
	for _, c := range []struct {
		line string
		want bool
	}{{"pause_hidden_waveforms=false", false}, {"pause_hidden_waveforms=1", true}, {"pause_hidden_waveforms=0", false}} {
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte(c.line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		s3 := httptest.NewServer(New(cfg, nil))
		if v := get(s3.URL); v.PauseHiddenWaveforms != c.want {
			t.Errorf("%s: got %v, want %v", c.line, v.PauseHiddenWaveforms, c.want)
		}
		s3.Close()
	}
	if code := post("pauseHiddenWaveforms=maybe"); code != 400 {
		t.Fatalf("POST pauseHiddenWaveforms=maybe: %d, want 400", code)
	}
}
