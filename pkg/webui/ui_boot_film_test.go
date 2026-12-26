package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// #475: an SC LIVE 4 owner who restarts during an event asked to turn the start-up film off. The Web Console switch is on by
// default, a settings.conf without the key reads as on, and only the off state is written (boot_film=0), which EngineX reads
// at the next Engine start (tools/ui-mod/bootvid_hook.h).
func TestBootFilmSwitch475(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "settings.conf")
	cfg := Config{AccessToken: "secret-code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer func() { srv.Close() }()

	call := func(method, query string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/api/ui"+query, nil)
		req.Header.Set("Authorization", "Bearer secret-code")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		v := map[string]any{}
		_ = json.NewDecoder(resp.Body).Decode(&v)
		return resp.StatusCode, v
	}
	lines := func() []string {
		t.Helper()
		b, err := os.ReadFile(conf)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Split(string(b), "\n")
	}

	if _, v := call("GET", ""); v["bootFilm"] != true {
		t.Fatalf("a deck without the key plays the film: bootFilm=%v", v["bootFilm"])
	}
	code, v := call("POST", "?bootFilm=0")
	if code != 200 || v["bootFilm"] != false {
		t.Fatalf("turn off: status %d, bootFilm=%v", code, v["bootFilm"])
	}
	if !slices.Contains(lines(), "boot_film=0") {
		t.Fatalf("settings.conf has no boot_film=0: %q", lines())
	}
	// A restart of the web service keeps it, and so does a save of another setting.
	srv.Close()
	srv = httptest.NewServer(New(cfg, nil))
	if _, v := call("GET", ""); v["bootFilm"] != false {
		t.Fatalf("after a restart: bootFilm=%v", v["bootFilm"])
	}
	call("POST", "?cueCountdown=0")
	if !slices.Contains(lines(), "boot_film=0") {
		t.Fatalf("another setting dropped boot_film=0: %q", lines())
	}
	if code, _ := call("POST", "?bootFilm=banana"); code != 400 {
		t.Fatalf("invalid value: status %d", code)
	}
	if code, v := call("POST", "?bootFilm=1"); code != 200 || v["bootFilm"] != true {
		t.Fatalf("turn on: status %d, bootFilm=%v", code, v["bootFilm"])
	}
	for _, l := range lines() {
		if strings.HasPrefix(l, "boot_film=") {
			t.Fatalf("the default must not be written: %q", l)
		}
	}
}

// The switch is in the Web Console, wired as a toggle, and named in all four languages.
func TestBootFilmConsoleRow475(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	row := regexp.MustCompile(`<b data-i18n="tBootFilm"></b><span class="sub" data-i18n="sBootFilm"></span></div><label class="sw"><input type="checkbox" data-toggle="bootFilm">`)
	if len(row.FindAllString(page, -1)) != 1 {
		t.Fatal("no Start-up film switch in the console")
	}
	for _, key := range []string{"tBootFilm", "sBootFilm"} {
		m := regexp.MustCompile(`(?m)^` + key + `:\['((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)'\],$`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("%s is not translated into four languages", key)
		}
	}
}
