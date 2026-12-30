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

// #511 / #493: the settings are off by default, written the way engine_ui_hook.c reads them, survive a restart, and a request with one
// bad value changes nothing.
func TestOutputEQAndMicFXSettings_511_493(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if v := ui.loadUI(); v.OutputEQ || v.OutputEQBooth || v.OutputEQLow != 0 || v.MicFX != "off" || v.MicFXAmount != 50 || v.MicFXBeats != "0.5" {
		t.Fatalf("defaults: %+v", v)
	}
	if code, _ := uiPost(t, srv.URL, "bpmDecimals=2"); code != 200 || strings.Contains(conf(), "output_eq") || strings.Contains(conf(), "mic_fx") {
		t.Fatalf("defaults were written: %d %q", code, conf())
	}
	code, v := uiPost(t, srv.URL, "outputEq=1&outputEqLow=-3&outputEqHigh=12&outputEqBooth=1&micFx=echo&micFxAmount=80&micFxBeats=0.75")
	if code != 200 || !v.OutputEQ || v.OutputEQLow != -3 || v.OutputEQMid != 0 || v.OutputEQHigh != 12 || !v.OutputEQBooth || v.MicFX != "echo" || v.MicFXAmount != 80 || v.MicFXBeats != "0.75" {
		t.Fatalf("not taken: %d %+v", code, v)
	}
	for _, line := range []string{"output_eq=1", "output_eq_booth=1", "output_eq_low=-3", "output_eq_high=12", "mic_fx=echo", "mic_fx_amount=80", "mic_fx_beats=0.75"} {
		if !strings.Contains(conf(), "\n"+line+"\n") {
			t.Errorf("settings.conf lacks %q", line)
		}
	}
	if again := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); again.OutputEQHigh != 12 || again.MicFX != "echo" || again.MicFXBeats != "0.75" || again.MicFXAmount != 80 {
		t.Fatalf("lost over a restart: %+v", again)
	}
	before := conf()
	for _, bad := range []string{"outputEq=on", "outputEqLow=13", "outputEqMid=1.5", "outputEqHigh=", "micFx=delay", "micFxAmount=101", "micFxAmount=-1", "micFxBeats=2", "outputEqLow=1&micFx=x"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: %d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "outputEq=0&micFx=off"); code != 200 || v.OutputEQ || v.OutputEQLow != -3 || strings.Contains(conf(), "\noutput_eq=1") || strings.Contains(conf(), "mic_fx=") {
		t.Fatalf("switching off keeps the values, not the effect: %d %+v", code, v)
	}
	// Which models offer them: the Output EQ on every mixer whose Engine keeps its own to itself, never on a player. The software of
	// the PRIME 4 G2 and SYSTEM ONE shows Engine's own, and two in a row would move every band twice.
	for board, want := range map[string][3]bool{"PRIME4": {true, true, false}, "PRIME2": {true, false, false}, "SCLIVE4": {true, false, true}, "SCLIVE2": {true, false, true},
		"MIXSTREAMPRO": {true, false, true}, "MIXSTREAMPROPLUS": {true, false, true}, "MIXSTREAMPROGO": {true, false, true}, "PRIMEGO": {true, false, false}, "SC5000": {}, "SC6000M": {}, "PRIME4G2": {}, "SYSTEMONE": {}} {
		if c := boardCapabilities(board); [3]bool{c.OutputEQ, c.OutputEQBooth, c.MicFX} != want {
			t.Errorf("%s: %v %v %v, want %v", board, c.OutputEQ, c.OutputEQBooth, c.MicFX, want)
		}
	}
	// Nor does it come along with another unit's settings.
	for _, key := range []string{"outputEq", "outputEqLow", "outputEqMid", "outputEqHigh"} {
		if copyUISupported(key, "PRIME4G2") || copyUISupported(key, "SYSTEMONE") || !copyUISupported(key, "PRIME4") {
			t.Errorf("%s is copied to the wrong models", key)
		}
	}
}

// #493: Mic 2 goes along with Mic 1 until it has a setting of its own; its two lines are written only then.
func TestMic2FXSettings_493(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if v := ui.loadUI(); v.MicFX2 != "same" || v.MicFX2Amount != 50 {
		t.Fatalf("defaults: %q %d", v.MicFX2, v.MicFX2Amount)
	}
	if code, v := uiPost(t, srv.URL, "micFx=reverb&micFxAmount=70"); code != 200 || v.MicFX2 != "same" || strings.Contains(conf(), "mic_fx_2") {
		t.Fatalf("Mic 1's setting alone wrote Mic 2's: %d %q", code, conf())
	}
	code, v := uiPost(t, srv.URL, "micFx2=echo&micFx2Amount=35")
	if code != 200 || v.MicFX2 != "echo" || v.MicFX2Amount != 35 || v.MicFX != "reverb" || v.MicFXAmount != 70 {
		t.Fatalf("not taken: %d %+v", code, v)
	}
	for _, line := range []string{"mic_fx=reverb", "mic_fx_amount=70", "mic_fx_2=echo", "mic_fx_2_amount=35"} {
		if !strings.Contains(conf(), "\n"+line+"\n") {
			t.Errorf("settings.conf lacks %q", line)
		}
	}
	if again := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); again.MicFX2 != "echo" || again.MicFX2Amount != 35 {
		t.Fatalf("lost over a restart: %q %d", again.MicFX2, again.MicFX2Amount)
	}
	before := conf()
	for _, bad := range []string{"micFx2=delay", "micFx2=", "micFx2Amount=101", "micFx2Amount=-1", "micFx2=off&micFx2Amount=x"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: %d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "micFx2=off"); code != 200 || v.MicFX2 != "off" || !strings.Contains(conf(), "\nmic_fx_2=off\n") {
		t.Fatalf("off is a setting of its own: %d %q", code, conf())
	}
	if code, v := uiPost(t, srv.URL, "micFx2=same"); code != 200 || v.MicFX2 != "same" || v.MicFX2Amount != 35 || strings.Contains(conf(), "mic_fx_2=") {
		t.Fatalf("back to Same as Mic 1: %d %q", code, conf())
	}
}

// Settings Copy: between SC LIVE decks Mic 2's setting arrives as it is, "Same as Mic 1" included; a copy that says nothing about
// Mic 2 (an older deck, or the default) leaves it going along with Mic 1; no other model takes or changes it.
func TestMic2FXCopy_493(t *testing.T) {
	defaults := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil).loadUI()
	source := func(mic2 string) uiSettings {
		v := defaults
		v.MicFX, v.MicFXAmount, v.MicFX2, v.MicFX2Amount = "reverb", 70, mic2, 35
		return v
	}
	old := defaults
	old.MicFX2, old.MicFX2Amount = "echo", 90
	for _, c := range []struct {
		mic2   string
		sent   []string
		amount int
	}{
		{"same", nil, 90},
		{"off", []string{"micFx2"}, 90},
		{"reverb", []string{"micFx2", "micFx2Amount"}, 35},
		{"echo", []string{"micFx2", "micFx2Amount"}, 35},
	} {
		sent := copyUIForOthers(source(c.mic2))
		for _, key := range []string{"micFx2", "micFx2Amount"} {
			if _, ok := sent[key]; ok != slices.Contains(c.sent, key) {
				t.Errorf("Mic 2 %s: %s sent %v", c.mic2, key, ok)
			}
		}
		got, skipped, err := copyUIMerge(old, sent, "SCLIVE4")
		if err != nil || got.MicFX2 != c.mic2 || got.MicFX2Amount != c.amount || got.MicFX != "reverb" {
			t.Errorf("Mic 2 %s arrives as %q %d (%v, %v)", c.mic2, got.MicFX2, got.MicFX2Amount, skipped, err)
		}
		for _, board := range []string{"PRIME4", "SCLIVE2"} { // no second microphone there
			other, _, err := copyUIMerge(old, sent, board)
			if err != nil || other.MicFX2 != "echo" || other.MicFX2Amount != 90 {
				t.Errorf("%s changed its Mic 2 keys from a copy: %q %d %v", board, other.MicFX2, other.MicFX2Amount, err)
			}
		}
	}
	// a copy without any Mic FX keys (from a model without it) leaves Mic 2 alone
	if got, _, err := copyUIMerge(old, map[string]json.RawMessage{"autoGain": json.RawMessage("true")}, "SCLIVE4"); err != nil || got.MicFX2 != "echo" {
		t.Errorf("Mic 2 changed by a copy without Mic FX: %q %v", got.MicFX2, err)
	}
	for _, bad := range []map[string]json.RawMessage{{"micFx2": json.RawMessage(`"delay"`)}, {"micFx2Amount": json.RawMessage("101")}, {"micFx2Amount": json.RawMessage("1.5")}} {
		if _, _, err := copyUIMerge(old, bad, "SCLIVE4"); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
}

// The Web Console hides the Mic 2 rows while the hook's marker says the SC LIVE 4's second input is AUX.
func TestMic2AuxStatus_493(t *testing.T) {
	old := micFXAuxPath
	micFXAuxPath = filepath.Join(t.TempDir(), "mic2-aux")
	defer func() { micFXAuxPath = old }()
	if mic2Aux(boardCapabilities("SCLIVE4")) {
		t.Fatal("AUX without the marker")
	}
	if err := os.WriteFile(micFXAuxPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, board := range []string{"SCLIVE4", "SCLIVE2", "PRIME4", "PRIME4G2", "SC6000", ""} {
		if got := boardCapabilities(board).MicFX2; got != (board == "SCLIVE4") {
			t.Errorf("%q: a second microphone %v", board, got)
		}
	}
	for board, want := range map[string]bool{"SCLIVE4": true, "SCLIVE2": false, "PRIME4": false, "": false} {
		if got := mic2Aux(boardCapabilities(board)); got != want {
			t.Errorf("%q: %v, want %v", board, got, want)
		}
	}
}

func TestMicFXTempo_493(t *testing.T) {
	old := micFXTempoPath
	micFXTempoPath = filepath.Join(t.TempDir(), "run", "mic-fx-bpm")
	defer func() { micFXTempoPath = old }()
	s := &Server{}
	post := func(q string) int {
		w := httptest.NewRecorder()
		s.micFXTempo(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/mic-fx/tempo?bpm="+q, nil))
		return w.Code
	}
	if post("128.004") != 200 {
		t.Fatal("tempo refused")
	}
	if b, _ := os.ReadFile(micFXTempoPath); string(b) != "128.00\n" {
		t.Fatalf("the hook reads %q", b)
	}
	for _, bad := range []string{"", "NaN", "0", "29", "301", "x", "1e999"} {
		if post(bad) != 400 {
			t.Errorf("%q accepted", bad)
		}
	}
	if b, _ := os.ReadFile(micFXTempoPath); string(b) != "128.00\n" {
		t.Fatalf("a refused tempo was written: %q", b)
	}
}

// #589: the Mixstreams have the Mic FX for their one microphone. A SC LIVE's settings copied to one carry it over, never a second microphone's;
// the other units of the Mixstream Pro's program (PRIME 4, PRIME 2, PRIME GO) take none of it.
func TestMicFXMixstreams_589(t *testing.T) {
	v := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil).loadUI()
	v.MicFX, v.MicFXAmount, v.MicFXBeats, v.MicFX2, v.MicFX2Amount = "echo", 70, "0.75", "reverb", 35
	sent := copyUIForOthers(v)
	for _, board := range []string{"MIXSTREAMPRO", "MIXSTREAMPROPLUS", "MIXSTREAMPROGO"} {
		if c := boardCapabilities(board); !c.MicFX || c.MicFX2 {
			t.Errorf("%s: Mic FX %v, a second microphone %v", board, c.MicFX, c.MicFX2)
		}
		old := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil).loadUI()
		got, _, err := copyUIMerge(old, sent, board)
		if err != nil || got.MicFX != "echo" || got.MicFXAmount != 70 || got.MicFXBeats != "0.75" || got.MicFX2 != "same" || got.MicFX2Amount != 50 {
			t.Errorf("%s takes %q %d %q, Mic 2 %q %d (%v)", board, got.MicFX, got.MicFXAmount, got.MicFXBeats, got.MicFX2, got.MicFX2Amount, err)
		}
	}
	for _, board := range []string{"PRIME4", "PRIME2", "PRIMEGO", "PRIMEGOPLUS", "SC5000", "PRIME4G2", "SYSTEMONE"} {
		for _, key := range []string{"micFx", "micFxAmount", "micFxBeats"} {
			if copyUISupported(key, board) {
				t.Errorf("%s takes %s from another unit", board, key)
			}
		}
	}
}
