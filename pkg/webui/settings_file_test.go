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

// settingsUnit is a unit of a model, with a phone that is signed in.
func settingsUnit(t *testing.T, board, conf string) (s *Server, do func(method, target, body string) *httptest.ResponseRecorder, read func() string) {
	t.Helper()
	asBoard(t, map[string]string{"SCLIVE4": "jp21", "SC6000": "jp13"}[board])
	dir := t.TempDir()
	ui := filepath.Join(dir, "ui")
	if err := os.MkdirAll(ui, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "settings.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	s = New(Config{AccessToken: "ABCD-EFGH", UIDir: ui, StateDir: filepath.Join(dir, "state")}, nil)
	t.Cleanup(func() { s.Close() })
	return s, func(method, target, body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, target, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer ABCD-EFGH")
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			return w
		}, func() string {
			b, _ := os.ReadFile(filepath.Join(ui, "settings.conf"))
			return string(b)
		}
}

type settingsAnswer struct {
	Saved, Model     string
	SameModel, Undo  bool
	Changed, Skipped []string
	Views, Midi      int
}

func settingsSaid(t *testing.T, w *httptest.ResponseRecorder) (v settingsAnswer) {
	t.Helper()
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v
}

// Discussion 554: one file on the phone, and the unit is as it was after a factory reset.
func TestTheSettingsComeBackFromThePhone(t *testing.T) {
	const mine = "lang=es\nwaveform=rgb\nmic_fx=echo\nmic_fx_amount=63\nfour_deck_waveform=1\ndvs_deck1=serato\nhint_size=2\npad_mode_slots=Default,Default,Default,CUSTOM\n" +
		"custom_pads=CUE3,LOOP_8,STEM_DRUMS,STEM_VOCAL,CUE2,ROLL_1/2,JUMP_BACK,JUMP_FWD,CUE1,LOOP_4,STEM_DRUMS,STEM_VOCAL,CUE2,ROLL_1/2,JUMP_BACK,JUMP_FWD\n" +
		"github_repo=somebody/fork\nverbose_log=1\nsd_high_speed=1\n"
	_, do, read := settingsUnit(t, "SCLIVE4", mine)
	w := do("GET", "/api/settings-file", "")
	name := w.Header().Get("Content-Disposition")
	if w.Code != 200 || !strings.HasPrefix(name, `attachment; filename="enginex-settings-sclive4-20`) || !strings.HasSuffix(name, `.json"`) {
		t.Fatalf("%d %q", w.Code, name)
	}
	file := w.Body.String()
	var f settingsFile
	if err := json.Unmarshal([]byte(file), &f); err != nil || f.Model != "SCLIVE4" || !strings.Contains(f.Settings, "mic_fx_amount=63\n") {
		t.Fatalf("%v %s", err, file)
	}
	for _, private := range []string{"somebody/fork", "verbose_log", "sd_high_speed", "ABCD", "token"} {
		if strings.Contains(file, private) {
			t.Errorf("%q is in the file", private)
		}
	}
	before := read()
	if v := settingsSaid(t, do("POST", "/api/settings-file?look=1", file)); len(v.Changed) != 0 || !v.SameModel || v.Undo {
		t.Fatalf("on the unit it comes from: %+v", v)
	}

	// The same model, fresh from a factory reset.
	_, do, read = settingsUnit(t, "SCLIVE4", "lang=en\n")
	look := settingsSaid(t, do("POST", "/api/settings-file?look=1", file))
	for _, key := range []string{"language", "waveform", "micFx", "micFxAmount", "fourDeckWaveform", "dvsDeck1", "hintSize", "customPads", "padModeSlots"} {
		if !slices.Contains(look.Changed, key) {
			t.Errorf("%s is not among what would change: %v", key, look.Changed)
		}
	}
	if slices.Contains(look.Changed, "githubRepo") || slices.Contains(look.Changed, "sdHighSpeed") || len(look.Skipped) != 0 {
		t.Errorf("%+v", look)
	}
	fresh := read()
	if strings.Contains(fresh, "mic_fx=echo") {
		t.Fatal("looking at a file loaded it")
	}
	if v := settingsSaid(t, do("POST", "/api/settings-file", file)); !v.Undo || len(v.Changed) != len(look.Changed) {
		t.Fatalf("%+v", v)
	}
	lines := func(s string) []string {
		var out []string
		for _, l := range strings.Split(settingsFileLines([]byte(s)), "\n") {
			out = append(out, l)
		}
		slices.Sort(out)
		return out
	}
	var again settingsFile
	if err := json.Unmarshal(do("GET", "/api/settings-file", "").Body.Bytes(), &again); err != nil {
		t.Fatal(err)
	}
	for _, l := range lines(before) {
		if !slices.Contains(lines(again.Settings), l) {
			t.Errorf("did not come back: %s", l)
		}
	}
	// Undo, once.
	if v := settingsSaid(t, do("POST", "/api/settings-file?undo=1", "")); v.Undo {
		t.Fatalf("%+v", v)
	}
	if strings.Contains(read(), "mic_fx=echo") || !strings.Contains(read(), "lang=en") {
		t.Fatalf("after Undo:\n%s", read())
	}
	if w := do("POST", "/api/settings-file?undo=1", ""); w.Code != http.StatusConflict {
		t.Fatalf("Undo again: %d", w.Code)
	}
}

// Another model takes what models may copy from each other, and says what it left out.
func TestTheSettingsOfAnotherModel(t *testing.T) {
	_, do, _ := settingsUnit(t, "SCLIVE4", "lang=es\nwaveform=rgb\nmic_fx=echo\nmic_fx_amount=63\ndvs_deck1=serato\nsrc_mode=direct\n")
	file := do("GET", "/api/settings-file", "").Body.String()
	_, do, read := settingsUnit(t, "SC6000", "lang=en\n")
	v := settingsSaid(t, do("POST", "/api/settings-file", file))
	if v.SameModel || !slices.Contains(v.Changed, "waveform") || !slices.Contains(v.Skipped, "micFx") || slices.Contains(v.Changed, "srcMode") || slices.Contains(v.Changed, "dvsDeck1") {
		t.Fatalf("%+v", v)
	}
	if got := read(); !strings.Contains(got, "waveform=rgb") || strings.Contains(got, "mic_fx=echo") || strings.Contains(got, "dvs_deck1=serato") {
		t.Fatalf("%s", got)
	}
}

func TestAFileThatIsNone(t *testing.T) {
	_, do, read := settingsUnit(t, "SCLIVE4", "lang=en\n")
	before := read()
	for _, body := range []string{"", "[]", "{}", `{"enginex":"settings","version":2,"settings":"lang=es\n"}`, `{"enginex":"settings","version":1,"what":1}`,
		`{"enginex":"settings","version":1,"settings":"` + strings.Repeat("x", settingsFileLimit) + `"}`} {
		if w := do("POST", "/api/settings-file", body); w.Code < 400 || w.Code > 499 {
			t.Errorf("%.60s: %d", body, w.Code)
		}
	}
	// Lines nobody knows, values that are none and a second line hidden in one change nothing.
	hostile := `{"enginex":"settings","version":1,"model":"SCLIVE4","settings":"lang=xx\nmic_fx=/etc/passwd\nnothing=1\ngithub_repo=somebody/fork\nperformance_mode=../..\n"}`
	if v := settingsSaid(t, do("POST", "/api/settings-file", hostile)); len(v.Changed) != 0 {
		t.Errorf("%+v", v)
	}
	if strings.Contains(read(), "somebody") || strings.Contains(read(), "passwd") {
		t.Errorf("before:\n%s\nafter:\n%s", before, read())
	}
}

func TestAStrangerGetsNoSettings(t *testing.T) {
	s, _, _ := settingsUnit(t, "SCLIVE4", "lang=en\n")
	for _, method := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, "/api/settings-file", strings.NewReader("{}")))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", method, w.Code)
		}
	}
}

func TestEmptySettingsFileMeansDefaults(t *testing.T) {
	_, do, _ := settingsUnit(t, "SCLIVE4", "lang=en\n")
	empty := `{"enginex":"settings","version":1,"settings":""}`
	if w := do("POST", "/api/settings-file", empty); w.Code != http.StatusOK {
		t.Fatalf("empty settings: %d %s", w.Code, w.Body)
	}
}

func TestUnreadableSettingsAreNotExportedAsEmpty(t *testing.T) {
	s, do, _ := settingsUnit(t, "SCLIVE4", "lang=en\n")
	path := filepath.Join(s.uiDir(), "settings.conf")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if w := do("GET", "/api/settings-file", ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreadable settings export: %d %s", w.Code, w.Body)
	}
}

func TestSettingsFileRequiresPayload(t *testing.T) {
	s, do, read := settingsUnit(t, "SCLIVE4", "lang=es\nwaveform=rgb\n")
	before := read()
	for _, body := range []string{
		`{"enginex":"settings","version":1,"model":"SCLIVE4"}`,
		`{"enginex":"settings","version":1,"model":"SCLIVE4","settings":null}`,
	} {
		for _, q := range []string{"?look=1", ""} {
			if w := do("POST", "/api/settings-file"+q, body); w.Code != http.StatusBadRequest {
				t.Fatalf("incomplete settings %s: %d %s", q, w.Code, w.Body)
			}
		}
	}
	if got := read(); got != before {
		t.Fatalf("incomplete backup changed settings: %q", got)
	}
	if _, err := os.Stat(filepath.Join(s.copyDir(), settingsFileUndo)); !os.IsNotExist(err) {
		t.Fatalf("incomplete backup must not create undo: %v", err)
	}
}
