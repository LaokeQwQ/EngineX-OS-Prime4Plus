package webui

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPerformanceSettingsDefaultsValidationAndReload(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	ts := httptest.NewServer(s)
	defer ts.Close()
	status, defaults := uiPost(t, ts.URL, "")
	if status != 200 || defaults.RollShiftLayer || defaults.KeyPlayHold || defaults.KeyPlayScale != "chromatic" || defaults.KeyPlayGlide != "off" || defaults.KeyPlayVocal ||
		defaults.BuildCurve != "even" || defaults.BuildSpace || defaults.WordPitch != 0 || defaults.WordDecay || defaults.RelayLatch ||
		!defaults.StreamStemsAuto || !defaults.MixMemory || !defaults.GigMemory || defaults.DropGuide || defaults.VocalRadar ||
		defaults.GuideA != 1 || defaults.GuideB != 2 || defaults.GuideCueA != 1 || defaults.GuideCueB != 1 || defaults.RadarBars != 16 {
		t.Fatalf("unexpected defaults, status=%d: %q", status, defaults.performanceConfig())
	}
	raw, _ := json.Marshal(defaults)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	reset := url.Values{}
	for _, p := range defaults.performanceSettings() {
		if fields[p.name] == nil {
			t.Errorf("missing %q in console response", p.name)
		}
		reset.Set(p.name, p.initial)
	}
	q := "rollShiftLayer=1&keyPlayHold=1&keyPlayScale=minor&keyPlayGlide=short&keyPlayVocal=1&buildCurve=late&buildSpace=1&wordPitch=-5&wordDecay=1&relayLatch=1&streamStemsAuto=0&mixMemory=0&gigMemory=0&dropGuide=1&vocalRadar=1&guideA=2&guideB=1&guideCueA=3&guideCueB=8&radarBars=32"
	status, v := uiPost(t, ts.URL, q)
	if status != 200 {
		t.Fatalf("set performance: HTTP %d", status)
	}
	post, _ := url.ParseQuery(q)
	conf := func() string {
		b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := conf()
	s.uiMu.Lock()
	fresh := s.loadUI()
	s.uiMu.Unlock()
	for _, p := range v.performanceSettings() {
		want := post.Get(p.name)
		if want == "" || p.value() != want || !strings.Contains("\n"+before, "\n"+p.disk+"="+want+"\n") {
			t.Errorf("%s not persisted as %s=%s, got %q", p.name, p.disk, want, p.value())
		}
	}
	if fresh.performanceConfig() != v.performanceConfig() {
		t.Fatalf("reloaded: %s", fresh.performanceConfig())
	}
	for _, bad := range []string{
		"rollShiftLayer=invalid", "rollShiftLayer=1&roll_shift_layer=0", "rollShiftLayer=1&rollShiftLayer=0",
		"guideA=1", "guideA=3&guideB=3", "guideA=0", "guideCueB=9", "radarBars=12", "wordPitch=-7", "buildCurve=slow", "wordDecay=2",
		"streamStemsAuto=1&stream_stems_auto=0", "gigMemory=0&gigMemory=1", "keyPlayGlide=full", "keyPlayScale=major%0Agig_memory%3D1", "keyPlayVocal=", "applyScene=1&buildSpace=1"} {
		if status, _ := uiPost(t, ts.URL, bad); status < 400 || conf() != before {
			t.Fatalf("accepted or partially wrote %q (%d)", bad, status)
		}
	}
	if status, v = uiPost(t, ts.URL, reset.Encode()); status != 200 || v.performanceConfig() != "" {
		t.Fatalf("restore: HTTP %d: %s", status, v.performanceConfig())
	}
	for _, p := range defaults.performanceSettings() {
		if strings.Contains("\n"+conf(), "\n"+p.disk+"=") {
			t.Errorf("%s written at default", p.disk)
		}
	}
}

// ROLL is a physical second layer, not a scene or a rewrite of a pad slot.
// An old settings file and a device updated from r2 must start on stock ROLL.
func TestRollShiftLayerSurvivesRestartWithoutRemappingPads(t *testing.T) {
	asBoard(t, "jc11s")
	cfg := Config{UIDir: t.TempDir(), StateDir: t.TempDir()}
	before, enabled := func() (uiSettings, uiSettings) {
		s := New(cfg, nil)
		defer s.Close()
		ts := httptest.NewServer(s)
		defer ts.Close()
		pads := slices.Clone(uiCustomPadDefaults)
		pads[2], pads[12] = "LAST_WORD_1/2", "DRUM_ROLL_1"
		q := "padModeSlot4=CUSTOM&customPadsSplit=1&stemsFx=0&customPads=" + url.QueryEscape(strings.Join(pads, ","))
		status, before := uiPost(t, ts.URL, q)
		if status != 200 || before.RollShiftLayer || before.StemsFX || !before.CustomPadsSplit ||
			len(before.PadModeSlots) != 4 || before.PadModeSlots[3] != "CUSTOM" || !slices.Equal(before.CustomPads, pads) {
			t.Fatalf("stock setup: HTTP %d, %q", status, before.performanceConfig())
		}
		status, v := uiPost(t, ts.URL, "rollShiftLayer=1")
		if status != 200 || !v.RollShiftLayer {
			t.Fatalf("could not enable Shift + Roll: HTTP %d", status)
		}
		return before, v
	}()

	s := New(cfg, nil)
	defer s.Close()
	ts := httptest.NewServer(s)
	defer ts.Close()
	status, reloaded := uiGet(t, ts.URL)
	if status != 200 || !reloaded.RollShiftLayer {
		t.Fatalf("Shift + Roll setting lost on restart: HTTP %d", status)
	}
	// A partial scene saved by r2 cannot select or disable this layer.
	if validSceneQuery("applyScene=1&rollShiftLayer=0") {
		t.Fatal("performance scenes must leave the hardware shortcut alone")
	}
	status, stock := uiPost(t, ts.URL, "roll_shift_layer=0")
	if status != 200 || stock.RollShiftLayer || stock.performanceConfig() != before.performanceConfig() {
		t.Fatalf("could not return to stock Roll: HTTP %d", status)
	}
	for stage, v := range map[string]uiSettings{"enabled": enabled, "restart": reloaded, "stock": stock} {
		if v.StemsFX || v.CustomPadsSplit != before.CustomPadsSplit || !slices.Equal(v.PadModeSlots, before.PadModeSlots) || !slices.Equal(v.CustomPads, before.CustomPads) {
			t.Errorf("%s: Shift + Roll changed Echo or the pad layout", stage)
		}
	}
}

func TestPerformanceConsoleModules(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), AccessToken: "console-fixture"}, nil)
	defer s.Close()
	for _, file := range []string{"performance_panel.js", "performance_scenes.js"} {
		want, err := assets.ReadFile(file)
		if err != nil || len(want) == 0 {
			t.Fatalf("%s: %v", file, err)
		}
		for _, encoding := range []string{"", "gzip"} {
			r := httptest.NewRequest(http.MethodGet, "http://localhost/"+file, nil)
			r.Header.Set("Authorization", "Bearer console-fixture")
			r.Header.Set("Accept-Encoding", encoding)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != 200 || w.Header().Get("Content-Encoding") != encoding || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
				t.Fatalf("%s: HTTP %d %v", file, w.Code, w.Header())
			}
			var src io.Reader = w.Body
			if encoding != "" {
				gz, err := gzip.NewReader(w.Body)
				if err != nil {
					t.Fatal(err)
				}
				defer gz.Close()
				src = gz
			}
			if got, err := io.ReadAll(src); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%s: wrong body, %v", file, err)
			}
		}
	}
}

func BenchmarkPerformanceSettings(b *testing.B) {
	var v uiSettings
	q := url.Values{"guideA": {"3"}, "guideB": {"4"}, "wordPitch": {"12"}, "keyPlayVocal": {"1"}}
	for _, p := range v.performanceSettings() {
		p.assign(p.initial)
	}
	b.ReportAllocs()
	for b.Loop() {
		if !v.updatePerformanceSettings(q) || v.performanceConfig() == "" {
			b.Fatal("invalid performance settings")
		}
	}
}
