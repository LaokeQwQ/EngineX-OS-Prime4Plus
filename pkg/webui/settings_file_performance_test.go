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
		Before: []byte("before"), After: []byte("after"), UI: map[string]json.RawMessage{
			"streamStemsAuto": json.RawMessage("true"),
			"fanMode":         json.RawMessage(`"cool"`),
			"perfProfile":     json.RawMessage(`"cool"`),
		}}
	path := filepath.Join(s.uiDir(), "settings.conf")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		if err := s.writeCopyJSON("operation.json", op); err != nil {
			t.Fatal(err)
		}
		if op.Operation != "usb" {
			rev := s.currentUIRev()
			w := copyTestRequest(s, http.MethodPost, "/v1/enginex/settings-copy/prestart", "{}", "127.0.0.1:1234", "")
			if w.Code != 200 {
				t.Fatalf("prestart %s: %d %s", op.Operation, w.Code, w.Body.String())
			}
			check(op.Operation == "copy")
			if s.currentUIRev() <= rev {
				t.Fatalf("%s did not publish the UI revision", op.Operation)
			}
			// Neither worker runs on a test unit. Drain both after each step
			// so a notification from the copy cannot mask a missed undo.
			for name, wake := range map[string]<-chan struct{}{"fan": s.fan.wake, "scheduler": s.sched.wake} {
				select {
				case <-wake:
				default:
					t.Errorf("%s did not notify %s", op.Operation, name)
				}
			}
		}
		if err := s.finishCopy(copyControl{ID: op.ID}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	op.ID, op.Operation, op.Phase = "perf-undo", "undo", "undo-restart"
	run()
	if got, err := os.ReadFile(path); err != nil || string(got) != string(before) {
		t.Fatalf("undo did not restore the original bytes: %q (%v)", got, err)
	}
	op.ID, op.Operation, op.Phase = "perf-usb", "usb", "usb-load"
	if err := s.writeCopyJSON("candidate-undo.json", copyUndo{OpID: op.ID}); err != nil {
		t.Fatal(err)
	}
	run()
	check(true)
}

func TestSettingsFileFirstImportUndo(t *testing.T) {
	s, check := performanceSettingsUnit(t)
	if err := os.Remove(filepath.Join(s.uiDir(), "settings.conf")); err != nil {
		t.Fatal(err)
	}
	s.syncStreamStemsAuto()
	check(true)
	w := copyTestRequest(s, http.MethodGet, "/api/settings-file", "", "192.0.2.10:1234", "Bearer TEST-CODE")
	var f settingsFile
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &f) != nil {
		t.Fatalf("export on a fresh unit: %d %s", w.Code, w.Body)
	}
	v := s.loadUI()
	for _, p := range v.performanceSettings() {
		if !strings.Contains("\n"+f.Settings, "\n"+p.disk+"="+p.initial+"\n") {
			t.Errorf("missing default %s=%s", p.disk, p.initial)
		}
	}
	body := `{"enginex":"settings","version":1,"model":"PRIME4PLUS","settings":"key_play_scale=minor\nstream_stems_auto=0\n"}`
	post := func(q, data string) {
		t.Helper()
		settingsSaid(t, copyTestRequest(s, http.MethodPost, "/api/settings-file"+q, data, "192.0.2.10:1234", "Bearer TEST-CODE"))
	}
	post("?look=1", body)
	check(true)
	post("", body)
	check(false)
	post("?undo=1", "")
	check(true)
	if got := s.loadUI().KeyPlayScale; got != v.KeyPlayScale {
		t.Fatalf("first import undo: scale=%q, want %q", got, v.KeyPlayScale)
	}
}

func TestSettingsCopyRequiresPersistentSettings(t *testing.T) {
	run := t.TempDir()
	t.Setenv("ENGINEX_GUARD_RUN_DIR", run)
	s, _ := performanceSettingsUnit(t)
	if err := os.Remove(filepath.Join(s.uiDir(), "settings.conf")); err != nil {
		t.Fatal(err)
	}
	snap, err := s.copySnapshot(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(run, "settings.conf")
	const pending = "fan_mode=quiet\n"
	if err := os.WriteFile(path, []byte(pending), 0600); err != nil {
		t.Fatal(err)
	}
	rev := s.currentUIRev()
	if _, err := s.copySnapshot(nil, false); err != errCopyUnsaved {
		t.Fatalf("snapshotted a missing primary instead of live settings: %v", err)
	}
	if wrote, err := s.restoreCopySnapshot(snap); wrote || err != errCopyUnsaved {
		t.Fatalf("restore over unsaved settings: wrote=%v err=%v", wrote, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != pending || s.currentUIRev() != rev {
		t.Fatalf("unsaved settings or revision changed: %q (%v)", got, err)
	}
}
