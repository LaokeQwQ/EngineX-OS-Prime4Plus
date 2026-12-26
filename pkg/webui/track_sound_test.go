package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// #464: how a song sounds when its tempo or its sample rate is changed. Clean is the default on every model and leaves no line in settings.conf.
func TestTrackSoundSetting_464(t *testing.T) {
	origCompat := deviceCompatiblePath
	t.Cleanup(func() { deviceCompatiblePath = origCompat })
	for _, code := range []string{"jp07", "jc11", "nh08", "jp21", "jp24", "rmz2", "a-later-model"} {
		dir := t.TempDir()
		deviceCompatiblePath = filepath.Join(dir, "compatible")
		if err := os.WriteFile(deviceCompatiblePath, []byte("inmusic,"+code+"\x00"), 0o644); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
		conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
		if status, v := uiPost(t, srv.URL, "autoGain=1"); status != 200 || v.TrackSound != "clean" || strings.Contains(conf(), "track_sound") {
			t.Fatalf("%s: default: %d %q conf=%q", code, status, v.TrackSound, conf())
		}
		for _, want := range []string{"stock"} {
			status, v := uiPost(t, srv.URL, "trackSound="+want)
			if status != 200 || v.TrackSound != want || !v.AutoGain || !strings.Contains(conf(), "\ntrack_sound="+want+"\n") {
				t.Fatalf("%s: %s: %d %q conf=%q", code, want, status, v.TrackSound, conf())
			}
			fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			if got := fresh.loadUI().TrackSound; got != want {
				t.Errorf("%s: %s is read back as %q", code, want, got)
			}
			fresh.Close()
		}
		before := conf()
		for _, bad := range []string{"trackSound=", "trackSound=1", "trackSound=Stock", "trackSound=warm", "autoGain=0&trackSound=cubic"} {
			if status, _ := uiPost(t, srv.URL, bad); status != 400 || conf() != before {
				t.Errorf("%s: %s: %d, file changed %v", code, bad, status, conf() != before)
			}
		}
		if status, v := uiPost(t, srv.URL, "trackSound=clean"); status != 200 || v.TrackSound != "clean" || strings.Contains(conf(), "track_sound") {
			t.Fatalf("%s: back: %d %q conf=%q", code, status, v.TrackSound, conf())
		}
		// a line this version does not know is the default, as it is in the hook (song_sound_of)
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("track_sound=later\nwaveform=rgb\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		other := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
		if v := other.loadUI(); v.TrackSound != "clean" || v.Waveform != "rgb" {
			t.Errorf("%s: an unknown value is %q, waveform %q", code, v.TrackSound, v.Waveform)
		}
		other.Close()
		srv.Close()
	}
}

// Settings Copy: the choice arrives as it is on every model. A copy without the key (the default, or an older version) means clean; older versions
// refuse a whole copy over a key they do not know, so it only travels where it says something.
func TestTrackSoundCopy_464(t *testing.T) {
	for board := range imagePrefixBoards541() {
		if !copyUISupported("trackSound", board) {
			t.Errorf("%s: not offered", board)
		}
		for _, from := range uiTrackSounds {
			for _, had := range uiTrackSounds {
				all := copyUIForOthers(uiSettings{TrackSound: from})
				raw, ok := all["trackSound"]
				if ok != (from != "clean") {
					t.Errorf("%s is sent: %v", from, ok)
				}
				sent := map[string]json.RawMessage{"autoGain": all["autoGain"]}
				if ok {
					sent["trackSound"] = raw
				}
				got, skipped, err := copyUIMerge(uiSettings{TrackSound: had}, sent, board)
				if err != nil || got.TrackSound != from || slices.Contains(skipped, "trackSound") {
					t.Errorf("%s: %s over %s arrives as %q (%v, %v)", board, from, had, got.TrackSound, skipped, err)
				}
			}
		}
	}
	if _, _, err := copyUIMerge(uiSettings{}, map[string]json.RawMessage{"trackSound": json.RawMessage(`"cubic"`)}, "PRIME4"); err == nil {
		t.Error("an unknown value was accepted")
	}
	// the unit's own undo brings each of them back
	for _, was := range uiTrackSounds {
		got, _, err := copyUIMerge(uiSettings{TrackSound: "stock"}, map[string]json.RawMessage{"trackSound": copyUIExport(uiSettings{TrackSound: was})["trackSound"]}, "SC5000")
		if err != nil || got.TrackSound != was {
			t.Errorf("undo to %s: %q %v", was, got.TrackSound, err)
		}
	}
}

// The Web Console: one row beside the Output Resampler, in four languages, on every model, and heard without a restart.
func TestConsoleTrackSound_464(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(page), `<select id="trackSound" data-i18n-aria="tTrackSound"><option value="clean" data-i18n="trackSoundClean"></option><option value="stock" data-i18n="trackSoundStock"></option></select></div>`); n != 1 {
		t.Fatalf("%d rows", n)
	}
	for _, key := range []string{"tTrackSound", "sTrackSound", "trackSoundClean", "trackSoundStock", "hfd_song_sound"} {
		line := regexp.MustCompile(`(?m)^` + key + `:\[(.*)\],$`).FindSubmatch(page)
		if line == nil {
			t.Fatalf("no words for %s", key)
		}
		if n := len(regexp.MustCompile(`'(?:[^'\\]|\\.)+'`).FindAll(line[1], -1)); n != 4 {
			t.Errorf("%s has %d languages", key, n)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	show := regexp.MustCompile(`(?m)^ \$\('trackSoundRow'\).*$`).Find(page)
	set := regexp.MustCompile(`(?m)^ setVal\('trackSound'.*$`).Find(page)
	send := regexp.MustCompile(`(?m)^\$\('trackSound'\)\.onchange=.*$`).Find(page)
	if show == nil || set == nil || send == nil {
		t.Fatal("the page does not show, set or send the choice")
	}
	script := `const {off,v}=JSON.parse(process.argv[1]),els={},$=id=>els[id]||(els[id]={}),setVal=(id,x)=>$(id).value=x,sent=[];
const action=f=>f(),showUI=()=>{},post=async p=>{sent.push(p)};
` + string(set) + "\n" + string(show) + "\n" + string(send) + `
$('trackSound').onchange();process.stdout.write([$('trackSoundRow').hidden,$('trackSound').value,sent.join(' ')].join(' '))`
	for _, c := range []struct{ in, want string }{
		{`{"off":[],"v":{"trackSound":"stock"}}`, "false stock ui?trackSound=stock"},
		{`{"off":[],"v":{"trackSound":"clean"}}`, "false clean ui?trackSound=clean"},
		{`{"off":[],"v":{}}`, "true clean ui?trackSound=clean"}, // a service that does not know it yet
		{`{"off":["song-sound"],"v":{"trackSound":"clean"}}`, "true clean ui?trackSound=clean"},
		{`{"off":["dsp-guards"],"v":{"trackSound":"clean"}}`, "true clean ui?trackSound=clean"},
	} {
		out, err := exec.Command(node, "-e", script, c.in).CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s\n got %q (%v)\nwant %q", c.in, out, err, c.want)
		}
	}
}
