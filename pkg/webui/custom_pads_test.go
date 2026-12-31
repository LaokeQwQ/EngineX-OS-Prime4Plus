package webui

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// #573: the pads of the pad mode "Custom": 16 jobs, 8 for each side of the deck.
func TestCustomPadsDefaultPersistenceAndValidation(t *testing.T) {
	if len(uiCustomPadJobs) != 95 || uiCustomPadJobs[0] != "NONE" || uiCustomPadJobs[67] != "STEMFX_DRUMS" {
		t.Fatalf("jobs: %v", uiCustomPadJobs)
	}
	// The first 80 saved numbers must not move as new jobs are appended.
	wantTail := []string{
		"VOCAL_ROLL_1/32", "VOCAL_ROLL_1/16", "VOCAL_ROLL_1/8", "VOCAL_ROLL_1/4", "VOCAL_ROLL_1/2", "VOCAL_ROLL_1",
		"DRUM_ROLL_1/32", "DRUM_ROLL_1/16", "DRUM_ROLL_1/8", "DRUM_ROLL_1/4", "DRUM_ROLL_1/2", "DRUM_ROLL_1",
		"AUTO_BUILD_UP_4", "AUTO_BUILD_UP_8", "AUTO_BUILD_UP_16", "AUTO_BUILD_UP_32",
		"LAST_WORD_1/4", "LAST_WORD_1/2", "LAST_WORD_1", "LAST_WORD_2", "LAST_WORD_3", "LAST_WORD_4",
		"STEM_RELAY_VOCAL", "STEM_RELAY_DRUMS", "STEM_RELAY_BASS", "STEM_RELAY_MELODY", "STEM_RELAY_MASHUP",
	}
	if !slices.Equal(uiCustomPadJobs[68:], wantTail) {
		t.Fatalf("stem and performance pad IDs changed: %v", uiCustomPadJobs[68:])
	}
	if n := len(slices.Compact(slices.Sorted(slices.Values(uiCustomPadJobs)))); n != len(uiCustomPadJobs) {
		t.Fatalf("a job is there twice: %d of %d", n, len(uiCustomPadJobs))
	}
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	reload := func() uiSettings {
		fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
		defer fresh.Close()
		return fresh.loadUI()
	}
	code, v := uiPost(t, srv.URL, "")
	if code != 200 || !slices.Equal(v.CustomPads, uiCustomPadDefaults) || v.CustomPadsSplit || strings.Contains(conf(), "custom_pads") {
		t.Fatalf("default: code=%d %v %v conf=%q", code, v.CustomPads, v.CustomPadsSplit, conf())
	}
	want := slices.Clone(uiCustomPadDefaults)
	want[0], want[5], want[10], want[15] = "STEMFX_BASS", "ROLL_1/4T", "JUMP_BACK_1/32", "NONE"
	want[2], want[12] = "VOCAL_ROLL_1/32", "DRUM_ROLL_1"
	want[4], want[9], want[14] = "AUTO_BUILD_UP_32", "LAST_WORD_1/4", "STEM_RELAY_MASHUP"
	code, v = uiPost(t, srv.URL, "customPads="+url.QueryEscape(strings.Join(want, ","))+"&customPadsSplit=1&padModeSlot2=CUSTOM")
	if code != 200 || !slices.Equal(v.CustomPads, want) || !v.CustomPadsSplit || v.PadModeSlots[1] != "CUSTOM" {
		t.Fatalf("set: code=%d %v %v %v", code, v.CustomPads, v.CustomPadsSplit, v.PadModeSlots)
	}
	if got := reload(); !slices.Equal(got.CustomPads, want) || !got.CustomPadsSplit {
		t.Fatalf("after a restart: %v %v\n%s", got.CustomPads, got.CustomPadsSplit, conf())
	}
	// Every job goes on a pad.
	for _, job := range uiCustomPadJobs {
		one := slices.Clone(uiCustomPadDefaults)
		one[7] = job
		if code, v := uiPost(t, srv.URL, "customPads="+url.QueryEscape(strings.Join(one, ","))); code != 200 || v.CustomPads[7] != job {
			t.Fatalf("%s: code=%d %v", job, code, v.CustomPads)
		}
	}
	before := conf()
	for _, bad := range []string{"", "CUE1", strings.Join(want[:15], ","), strings.Join(want, ",") + ",NONE", strings.Replace(strings.Join(want, ","), "NONE", "CUE9", 1),
		strings.Replace(strings.Join(want, ","), "NONE", "DRUM_ROLL_1/4T", 1),
		strings.Replace(strings.Join(want, ","), "NONE", "VOCAL_ROLL_2", 1),
		strings.Replace(strings.Join(want, ","), "NONE", "AUTO_BUILD_UP_2", 1),
		strings.Replace(strings.Join(want, ","), "NONE", "LAST_WORD_1/8", 1),
		strings.Replace(strings.Join(want, ","), "NONE", "STEM_RELAY_DRUM", 1),
		strings.Replace(strings.Join(want, ","), "NONE", "ROLL_16", 1), strings.ToLower(strings.Join(want, ","))} {
		if code, _ := uiPost(t, srv.URL, "customPads="+url.QueryEscape(bad)); code != 400 {
			t.Fatalf("%q accepted with code=%d", bad, code)
		}
	}
	if code, _ := uiPost(t, srv.URL, "customPadsSplit=maybe"); code != 400 || conf() != before {
		t.Fatalf("customPadsSplit=maybe: code=%d", code)
	}
	if code, _ := uiPost(t, srv.URL, "customPadsSplit=0&customPads="+url.QueryEscape(strings.Join(uiCustomPadDefaults, ","))); code != 200 || strings.Contains(conf(), "custom_pads") {
		t.Fatalf("back to the defaults: code=%d conf=%q", code, conf())
	}
}

// The pads travel with a settings copy when a button has the mode. A unit without it sends neither key: an older version refuses a whole copy over
// a key it does not know.
func TestSettingsCopyCustomPads(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	source := s.loadUI()
	source.CustomPads = slices.Clone(uiCustomPadDefaults)
	source.CustomPads[3], source.CustomPadsSplit = "LOOP_64", true
	if out := copyUIForOthers(source); out["customPads"] != nil || out["customPadsSplit"] != nil {
		t.Fatalf("sent although no button has the mode: %v", out)
	}
	source.PadModeSlots = []string{"Default", "Default", "Default", "CUSTOM"}
	out := copyUIForOthers(source)
	if out["customPads"] == nil || out["customPadsSplit"] == nil {
		t.Fatalf("not sent: %v", out)
	}
	for _, board := range []string{"SC5000", "MIXSTREAMPROGO", "PRIME4", "PRIME4G2", "SYSTEMONE"} {
		got, skipped, err := copyUIMerge(s.loadUI(), out, board)
		if err != nil || !slices.Equal(got.CustomPads, source.CustomPads) || !got.CustomPadsSplit || got.PadModeSlots[3] != "CUSTOM" || slices.Contains(skipped, "customPads") {
			t.Fatalf("%s: %v %v %v skipped %v err %v", board, got.CustomPads, got.CustomPadsSplit, got.PadModeSlots, skipped, err)
		}
	}
	for _, bad := range []string{`["CUE1"]`, `null`, `"CUE1"`, `[]`, strings.Replace(string(out["customPads"]), "LOOP_64", "LOOP_128", 1)} {
		if _, _, err := copyUIMerge(s.loadUI(), map[string]json.RawMessage{"customPads": json.RawMessage(bad)}, "SC5000"); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestPadsPerDeck(t *testing.T) {
	four := []string{"PRIMEGO", "PRIMEGOPLUS", "SCLIVE2", "MIXSTREAMPRO", "MIXSTREAMPROPLUS", "MIXSTREAMPROGO"}
	for _, board := range bootReportModels {
		want := 8
		if slices.Contains(four, board) {
			want = 4
		}
		if got := boardCapabilities(board); got.Pads != want || got.EngineStemsFX == got.StemsFX {
			t.Errorf("%s: %d pads, Stems FX of Engine %v and of EngineX %v", board, got.Pads, got.EngineStemsFX, got.StemsFX)
		}
	}
}

// The page's lists are the ones of the service, and each of its words has the four languages.
func TestUIIndexOffersCustomPads(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for name, list := range map[string][]string{"PAD_LENGTHS": uiPadLengths, "PAD_ROLLS": uiPadRolls, "PAD_STEM_ROLLS": uiPadStemRolls} {
		if want := name + "=['" + strings.Join(list, "','") + "']"; !strings.Contains(html, want) {
			t.Errorf("index.html: want %s", want)
		}
	}
	words := regexp.MustCompile(`(?m)^(cp[A-Z][A-Za-z0-9]*|[ts]Custom(?:Pads|Split)|padCustom):\['((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)','((?:[^'\\]|\\.)+)'\],$`).FindAllStringSubmatch(html, -1)
	have := map[string]bool{}
	for _, w := range words {
		have[w[1]] = true
	}
	for _, m := range regexp.MustCompile(`'(cp[A-Z][A-Za-z0-9]*)'`).FindAllStringSubmatch(html, -1) {
		if !have[m[1]] {
			t.Errorf("%s has no translations", m[1])
		}
	}
	if len(have) != 47 {
		t.Errorf("%d words", len(have))
	}
	for _, set := range regexp.MustCompile(`\['cpSet[A-Za-z]+',\[([^\]]+)\]\]`).FindAllStringSubmatch(html, -1) {
		jobs := strings.Split(strings.ReplaceAll(set[1], "'", ""), ",")
		if len(jobs) != 8 {
			t.Errorf("a ready-made set with %d pads", len(jobs))
		}
		for _, job := range jobs {
			if !slices.Contains(uiCustomPadJobs, job) {
				t.Errorf("a ready-made set has %s", job)
			}
		}
	}
}
