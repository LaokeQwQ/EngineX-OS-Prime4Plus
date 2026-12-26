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

// StageLinQ Timeout (SC LIVE 4): settings.conf stagelinq_timeout=<s> is read by the UI
// hook at Engine start-up (prepare_stagelinq_timeout); 5 s is Engine's own and the default,
// so it is never written and the hook leaves Engine stock.
func TestStagelinqTimeoutSetting(t *testing.T) {
	dir := t.TempDir()
	token := "secret-code"
	cfg := Config{AccessToken: token, UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()
	client := srv.Client()
	call := func(method, query string) (int, uiSettings) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/api/ui"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v uiSettings
		json.NewDecoder(resp.Body).Decode(&v)
		return resp.StatusCode, v
	}
	conf := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
		return string(b)
	}

	if _, v := call("GET", ""); v.StagelinqTimeout != 5 {
		t.Fatalf("default StagelinqTimeout = %d, want 5 (stock)", v.StagelinqTimeout)
	}
	for _, s := range []string{"10", "15", "20", "30"} {
		code, v := call("POST", "?stagelinqTimeout="+s)
		if code != 200 || v.StagelinqTimeout == 5 {
			t.Fatalf("stagelinqTimeout=%s: status %d, value %d", s, code, v.StagelinqTimeout)
		}
		if !slices.Contains(splitLines([]byte(conf())), "stagelinq_timeout="+s) {
			t.Fatalf("settings.conf lacks stagelinq_timeout=%s:\n%s", s, conf())
		}
	}
	srv2 := httptest.NewServer(New(cfg, nil))
	defer srv2.Close()
	req, _ := http.NewRequest("GET", srv2.URL+"/api/ui", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv2.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded uiSettings
	json.NewDecoder(resp.Body).Decode(&reloaded)
	resp.Body.Close()
	if reloaded.StagelinqTimeout != 30 {
		t.Fatalf("reloaded StagelinqTimeout = %d, want 30", reloaded.StagelinqTimeout)
	}

	if code, v := call("POST", "?stagelinqTimeout=5"); code != 200 || v.StagelinqTimeout != 5 {
		t.Fatalf("stagelinqTimeout=5: status %d, value %d", code, v.StagelinqTimeout)
	}
	if strings.Contains(conf(), "stagelinq_timeout") {
		t.Fatalf("5 s (stock) must not be written:\n%s", conf())
	}
	for _, bad := range []string{"0", "4", "12", "60", "15s", "", "abc"} {
		req, _ := http.NewRequest("POST", srv.URL+"/api/ui?stagelinqTimeout="+bad, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("stagelinqTimeout=%q: status %d, want 400", bad, resp.StatusCode)
		}
		// Like every other setting, a refused value still tells the console the settings revision.
		if resp.Header.Get("X-UI-Rev") == "" || resp.Header.Get("X-UI-Epoch") == "" {
			t.Errorf("stagelinqTimeout=%q: 400 without X-UI-Rev/X-UI-Epoch", bad)
		}
	}
	if strings.Contains(conf(), "stagelinq_timeout") {
		t.Fatalf("rejected values must not be written:\n%s", conf())
	}

	// A value the hook would not take (hand-edited file) reads as stock.
	os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("lang=en\nstagelinq_timeout=12\n"), 0o644)
	if _, v := call("GET", ""); v.StagelinqTimeout != 5 {
		t.Fatalf("stagelinq_timeout=12 reads as %d, want 5", v.StagelinqTimeout)
	}
}

func TestStagelinqTimeoutOnlyOnSCLive4And2(t *testing.T) {
	for _, board := range []string{"", "SC5000", "SC6000", "PRIME4", "PRIME4G2", "MIXSTREAMPRO"} {
		if boardCapabilities(board).StagelinqTimeout {
			t.Errorf("board %q offers StageLinQ Timeout; only the SC LIVE 4 and SC LIVE 2 do", board)
		}
	}
	for _, board := range []string{"SCLIVE4", "SCLIVE2"} { // the same Engine, and neither has a network socket (#577)
		if !boardCapabilities(board).StagelinqTimeout {
			t.Errorf("%s must offer StageLinQ Timeout", board)
		}
	}
}
