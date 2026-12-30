package webui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// #606 No. 47: Club, Minimal and Ultra say that Mods pause. A Mod that is switched on in the Mod Hub meanwhile stays on and waits for Standard.
func TestAModSwitchedOnInClubWaitsForStandard(t *testing.T) {
	oldRunner := perfTuneRunner
	perfTuneRunner = func(context.Context) error { return nil }
	t.Cleanup(func() { perfTuneRunner = oldRunner })

	base := t.TempDir()
	uiDir, modDir, said := filepath.Join(base, "ui"), filepath.Join(base, "mods", "waits"), filepath.Join(base, "said")
	for _, d := range []string{uiDir, modDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{"mod.json": `{"id":"waits","version":"1.0.0","script":"run.sh"}`, "run.sh": fmt.Sprintf("echo $ENGINEX_MOD_ACTION >> %q\n", said)} {
		if err := os.WriteFile(filepath.Join(modDir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Config{AccessToken: "tok", UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	post := func(target, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:42000"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("POST %s: %d %s", target, w.Code, w.Body.String())
		}
		return w
	}
	script := func() string {
		b, _ := os.ReadFile(said)
		return strings.Join(strings.Fields(string(b)), ",")
	}
	waitFor := func(what, want string) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); script() != want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: the script ran for %q, want %q", what, script(), want)
			}
		}
	}

	post("/v1/enginex/ui?performanceMode=club", "")
	post("/v1/enginex/mods", `{"id":"waits","enabled":true}`)
	if got := script(); got != "" { // the start of a script is waited for before the answer goes out
		t.Fatalf("the Mod's script ran in Club: %q", got)
	}
	if !s.modsManager().IsModEnabled("waits") {
		t.Fatal("the switch did not stay on")
	}
	post("/v1/enginex/ui?performanceMode=standard", "")
	waitFor("back to Standard", "start")
	post("/v1/enginex/ui?performanceMode=club", "")
	waitFor("Club again", "start,stop")
	post("/v1/enginex/mods", `{"id":"waits","enabled":false}`)
	waitFor("switched off in Club", "start,stop,stop")
	post("/v1/enginex/ui?performanceMode=standard", "")
	time.Sleep(300 * time.Millisecond)
	if got := script(); got != "start,stop,stop" {
		t.Fatalf("a Mod that was switched off meanwhile came back: %q", got)
	}
}
