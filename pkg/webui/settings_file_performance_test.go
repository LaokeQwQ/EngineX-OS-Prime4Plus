//go:build unix

package webui

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func performanceSettingsUnit(t *testing.T) (*Server, func(bool)) {
	t.Helper()
	asBoard(t, "jc11s")
	s, root := copyTestServer(t)
	oldScale := uiScaleEnvPath
	uiScaleEnvPath = filepath.Join(root, "ui-scale.env")
	t.Cleanup(func() { uiScaleEnvPath = oldScale })
	text := "lang=en\nperformance_mode=standard\nkey_play_scale=minor\nstream_stems_auto=0\nmix_memory=0\nguide_a=4\nguide_b=3\n"
	if err := os.WriteFile(filepath.Join(s.uiDir(), "settings.conf"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		s.liveStems.mu.Lock()
		enabled := s.streamStems.enabled
		s.liveStems.mu.Unlock()
		if enabled != want {
			t.Fatalf("stream worker enabled=%v, want %v", enabled, want)
		}
	}
	s.syncStreamStemsAuto()
	check(false)
	return s, check
}

func TestPerformanceSettingsFile(t *testing.T) {
	s, check := performanceSettingsUnit(t)
	if err := os.MkdirAll(s.cfg.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.cfg.StateDir, mixStateFile), []byte("private-set-list"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := s.settingsFileNowResult()
	if err != nil {
		t.Fatal(err)
	}
	before := s.loadUI()
	for _, p := range before.performanceSettings() {
		if strings.Count("\n"+f.Settings, "\n"+p.disk+"=") != 1 || !strings.Contains(f.Settings, p.disk+"="+p.value()+"\n") {
			t.Fatalf("missing or duplicate setting %s", p.disk)
		}
	}
	raw, _ := json.Marshal(f)
	if strings.Contains(string(raw), "private-set-list") {
		t.Fatal("settings included the local journal")
	}
	send := func(q, lines string, want int) {
		t.Helper()
		f.Settings = lines
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		w := copyTestRequest(s, http.MethodPost, "/api/settings-file"+q, string(b), "192.0.2.10:1234", "Bearer TEST-CODE")
		if w.Code != want {
			t.Fatalf("settings file %s: %d %s", q, w.Code, w.Body.String())
		}
	}

	// Simulate a queue not yet refreshed. Neither a preview nor rejection may
	// touch its state, even if that state does not match the current file.
	s.liveStems.mu.Lock()
	s.streamStems.enabled = true
	s.liveStems.mu.Unlock()
	send("?look=1", "lang=es\n", 200)
	for _, bad := range []string{"guide_a=3\n", "word_pitch=8\n", "mix_memory=bad\n", "radar_bars=8\nradar_bars=16\n"} {
		send("", bad, 400)
	}
	check(true)
	s.syncStreamStemsAuto()
	check(false)
	send("", "lang=es\n", 200) // no new keys: an older backup
	if v := s.loadUI(); v.KeyPlayScale != "minor" || v.MixMemory || v.StreamStemsAuto || v.GuideA != 4 || v.GuideB != 3 {
		t.Fatal("legacy backup reset performance settings")
	}
	send("", "lang=es\nkey_play_scale=major\nstream_stems_auto=1\nguide_a=3\nguide_b=4\n", 200)
	check(true)
	if v := s.loadUI(); v.KeyPlayScale != "major" || v.MixMemory || v.GuideA != 3 || v.GuideB != 4 {
		t.Fatal("partial settings file did not preserve missing preferences or swap decks")
	}
	send("?undo=1", "", 200)
	check(false)
	if v := s.loadUI(); v.KeyPlayScale != "minor" || v.GuideA != 4 || v.GuideB != 3 {
		t.Fatal("undo did not restore performance settings")
	}
}

func TestPerformanceCopySyncAfterPrestartRestoreAndUSB(t *testing.T) {
	s, check := performanceSettingsUnit(t)
	op := copyRecord{ID: "perf-copy", Phase: "restart", Operation: "copy", Expires: time.Now().Add(time.Minute),
		Before: []byte("before"), After: []byte("after"), UI: map[string]json.RawMessage{"streamStemsAuto": json.RawMessage("true")}}
	run := func() {
		t.Helper()
		if err := s.writeCopyJSON("operation.json", op); err != nil {
			t.Fatal(err)
		}
		if op.Operation != "usb" {
			w := copyTestRequest(s, http.MethodPost, "/v1/enginex/settings-copy/prestart", "{}", "127.0.0.1:1234", "")
			if w.Code != 200 {
				t.Fatalf("prestart %s: %d %s", op.Operation, w.Code, w.Body.String())
			}
			check(op.Operation == "copy")
		}
		if err := s.finishCopy(copyControl{ID: op.ID}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	op.ID, op.Operation, op.Phase = "perf-undo", "undo", "undo-restart"
	run()
	op.ID, op.Operation, op.Phase = "perf-usb", "usb", "usb-load"
	if err := s.writeCopyJSON("candidate-undo.json", copyUndo{OpID: op.ID}); err != nil {
		t.Fatal(err)
	}
	run()
	check(true)
}
