package webui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// #509: the Beat FX the DJ hides: everything shown by default, known names only, never all of the board's list,
// saved in settings.conf, and the board's own list as the deck's UI pack reports it.
func TestBeatFxHiddenSetting(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()

	code, def := uiPost(t, srv.URL, "")
	if code != 200 || def.BeatFxHidden == nil || len(def.BeatFxHidden) != 0 || len(def.BeatFxNames) != 0 {
		t.Fatalf("default: code=%d hidden=%#v names=%v", code, def.BeatFxHidden, def.BeatFxNames)
	}
	q := "beatFxHidden=" + url.QueryEscape("Swell Verb,Flanger (–),Crush,Swell Verb")
	code, v := uiPost(t, srv.URL, q)
	if code != 200 || !slices.Equal(v.BeatFxHidden, []string{"Swell Verb", "Flanger (–)", "Crush"}) {
		t.Fatalf("hide: code=%d hidden=%v", code, v.BeatFxHidden)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !strings.Contains(string(raw), "\nbeatfx_hidden=Swell Verb,Flanger (–),Crush\n") {
		t.Fatalf("settings.conf: %v\n%s", err, raw)
	}
	srv2 := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv2.Close()
	if code, re := uiPost(t, srv2.URL, ""); code != 200 || !slices.Equal(re.BeatFxHidden, v.BeatFxHidden) {
		t.Fatalf("reload: code=%d hidden=%v", code, re.BeatFxHidden)
	}

	// Unknown names, separators and hiding all of Engine's 26 (with no list reported yet) are refused, unchanged.
	all := strings.Join(uiMixstreamFxChoices, ",")
	for _, bad := range []string{"Noise", "Echo|Delay", "Echo\nDelay", all} {
		if code, _ := uiPost(t, srv.URL, "beatFxHidden="+url.QueryEscape(bad)); code != 400 {
			t.Errorf("beatFxHidden=%q: code=%d, want 400", bad, code)
		}
	}
	if _, now := uiPost(t, srv.URL, ""); !slices.Equal(now.BeatFxHidden, v.BeatFxHidden) {
		t.Fatalf("a refused write changed the setting: %v", now.BeatFxHidden)
	}

	// The deck reports its board's list; then that list decides what is known and what "all" means.
	board := []string{"Echo", "Delay", "Reverb", "Spiral (PX)"}
	resp, err := http.Post(srv.URL+"/v1/enginex/ui?beatFxNames="+url.QueryEscape(strings.Join(board, "|")), "", nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("report: %v %v", err, resp)
	}
	resp.Body.Close()
	if _, now := uiPost(t, srv.URL, ""); !slices.Equal(now.BeatFxNames, board) {
		t.Fatalf("names = %v, want %v", now.BeatFxNames, board)
	}
	if code, _ := uiPost(t, srv.URL, "beatFxHidden="+url.QueryEscape("Echo,Delay,Reverb,Spiral (PX)")); code != 400 {
		t.Fatalf("hiding the whole board list: code=%d, want 400", code)
	}
	if code, ok := uiPost(t, srv.URL, "beatFxHidden="+url.QueryEscape("Echo,Delay,Spiral (PX)")); code != 200 || len(ok.BeatFxHidden) != 3 {
		t.Fatalf("one left: code=%d hidden=%v", code, ok.BeatFxHidden)
	}
	if code, ok := uiPost(t, srv.URL, "beatFxHidden="); code != 200 || len(ok.BeatFxHidden) != 0 {
		t.Fatalf("show all again: code=%d hidden=%v", code, ok.BeatFxHidden)
	}
	// Only the deck reports the list: not from the LAN console API, not mixed with settings, no bad names.
	for _, path := range []string{
		"/api/ui?beatFxNames=Echo",
		"/v1/enginex/ui?beatFxNames=Echo&rollHideTriplets=1",
		"/v1/enginex/ui?beatFxNames=" + url.QueryEscape("Echo||Delay"),
		"/v1/enginex/ui?beatFxNames=" + url.QueryEscape("Echo|Echo"),
	} {
		resp, err := http.Post(srv.URL+path, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == 200 {
			t.Errorf("%s accepted", path)
		}
	}
	if _, now := uiPost(t, srv.URL, ""); !slices.Equal(now.BeatFxNames, board) {
		t.Fatalf("a refused report changed the list: %v", now.BeatFxNames)
	}
}

func TestBeatFxHiddenParse(t *testing.T) {
	if got, ok := parseBeatFxHidden(" Echo , ,Flanger (-), flanger (–) ", nil); !ok || !slices.Equal(got, []string{"Echo", "Flanger (-)"}) {
		t.Fatalf("parse = %v %v", got, ok)
	}
	if got := loadBeatFxHidden("Echo,,Bad|Name,Some Board FX,Echo"); !slices.Equal(got, []string{"Echo", "Some Board FX"}) {
		t.Fatalf("settings.conf reader = %v", got)
	}
}

// The Web Console lists the reported names with a box each, keeps one ticked, and posts the unticked ones.
func TestBeatFxHideConsole(t *testing.T) {
	raw, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(raw)
	for _, want := range []string{
		`id="beatFxHideList"`, `function renderBeatFxHide(names,hid)`, `c.disabled=c.checked&&shown<=1`,
		`post('ui?beatFxHidden='+encodeURIComponent(now.join(',')))`, `renderBeatFxHide(names,hid)}`,
		`$('beatFxHideRow').hidden=$('beatFxHideList').hidden=!names.length||off.includes('ui-packs')`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
}
