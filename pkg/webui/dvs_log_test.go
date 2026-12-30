package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #506: a PRIME 4 owner's Deck 4 stood for nine minutes beside a turning record, and none of the four logs they sent said what arrived on its input.
func TestLogSaysWhatArrivesOnTheTurntableInputs(t *testing.T) {
	old := dvsStatusPath
	dvsStatusPath = filepath.Join(t.TempDir(), "dvs.json")
	t.Cleanup(func() { dvsStatusPath = old })
	jdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(jdir, "journalctl"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", jdir+":"+os.Getenv("PATH"))
	s := New(Config{AccessToken: "console-code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	line := func(status string) string {
		t.Helper()
		if status != "" {
			if err := os.WriteFile(dvsStatusPath, []byte(status), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		req, w := httptest.NewRequest(http.MethodGet, "/api/logs", nil), httptest.NewRecorder()
		req.Header.Set("Authorization", "Bearer console-code")
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("/api/logs: %d", w.Code)
		}
		for _, l := range strings.SplitN(w.Body.String(), "\n", 8) {
			if strings.HasPrefix(l, "# dvs:") {
				return l
			}
		}
		return ""
	}
	if got := line(""); got != "" {
		t.Errorf("DVS is off, and the log says %q", got)
	}
	const inputs = `"tsMs":1,"rate":44100,"captureBound":true,"capturePairs":[0,9120,8800,0],"captureChannels":[0,0,9120,9050,8800,35,0,0],"ringDropped":0,"mmapDupFrames":0`
	for name, c := range map[string]struct{ status, want string }{
		"one deck reads, the other has one side only": {`{` + inputs + `,"decks":[{"deck":1,"mode":"off","active":false},{"deck":3,"mode":"serato","active":true,"signal":true,"locked":true,"profile":"serato_2b","pair":2,"carrierHz":1000,"speed":1.00012,"positionMs":95210.4,"signalDb":-11.2},` +
			`{"deck":4,"mode":"serato","active":true,"signal":true,"locked":false,"why":"left","profile":"","pair":3,"carrierHz":0,"speed":0,"positionMs":-1,"signalDb":-14.4}]}`,
			"# dvs: rate=44100 channels=0/0 9120/9050 8800/35 0/0 | deck 3 serato input 3/4 -11 dB reads serato_2b at 95.2 s speed 1.000 | deck 4 serato input 5/6 -14 dB, no record recognised why=left"},
		"nothing arrives, and the mixer has not handed CH3 over": {`{` + inputs + `,"ch3":"zone","decks":[{"deck":4,"mode":"auto","active":true,"signal":false,"pair":3}]}`,
			"# dvs: rate=44100 channels=0/0 9120/9050 8800/35 0/0 ch3=zone | deck 4 auto input 5/6 silent"},
		"a record that is known, without a place; blocks were lost": {`{"rate":48000,"captureBound":true,"captureChannels":[1,2],"ringDropped":12,"missing":"mic2","decks":[{"deck":1,"mode":"traktor","active":true,"signal":true,"locked":false,"swapped":true,"noPreamp":true,"turned":true,"profile":"traktor_a","pair":1,"carrierHz":2000,"signalDb":-30}]}`,
			"# dvs: rate=48000 channels=1/2 missing=mic2 lost=12 | deck 1 traktor input 1/2 -30 dB knows traktor_a, no place swapped no-preamp one-plug-turned"},
		"no input": {`{"rate":44100,"captureBound":false,"captureRefused":"deck2:no input\nx","decks":[]}`, "# dvs: rate=44100 channels= refused=deck2:no_input_x input=closed"},
	} {
		if got := line(c.status); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}
