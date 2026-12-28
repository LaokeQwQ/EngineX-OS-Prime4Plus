package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestSettingsCopyPrime4Plus(t *testing.T) {
	s, _ := copyTestServer(t)
	src := s.loadUI()
	src.AutoGC, src.AutoSched, src.KeyShiftPads, src.KeyShiftCue = false, false, false, 0
	src.FanMode, src.PerfProfile, src.GitHubMirror = "cool", "performance", "gh-proxy"
	src.ColorFxSlots = []string{"spiral", "dub_echo", "space", "stock"}
	sent := copyUIForBoard(src, "PRIME4PLUS")
	other := copyUIForBoard(src, "SCLIVE4")
	unknown := copyUIForBoard(src, "")
	if unknown["autoGain"] == nil {
		t.Fatal("a source without a board ID must still send common preferences")
	}
	for _, key := range []string{"autoGc", "autoSched", "keyShiftPads", "keyShiftCue", "fanMode", "perfProfile", "githubMirror"} {
		if sent[key] == nil || other[key] != nil || unknown[key] != nil {
			t.Errorf("%s: PRIME 4+ sent %s, SC LIVE 4 sent %s, unknown sent %s", key, sent[key], other[key], unknown[key])
		}
	}
	if sent["colorFxSlots"] != nil || sent["githubRepo"] != nil {
		t.Fatal("a legacy matrix or a repository name escaped the device")
	}
	dst := s.loadUI()
	got, skipped, err := copyUIMerge(dst, sent, "PRIME4PLUS")
	if err != nil || got.AutoGC || got.AutoSched || got.KeyShiftPads || got.KeyShiftCue != 0 ||
		got.FanMode != "cool" || got.PerfProfile != "performance" || got.GitHubMirror != "gh-proxy" {
		t.Fatalf("PRIME 4+ copy lost choices including explicit off: skipped=%v err=%v", skipped, err)
	}
	undo := copyUIExport(src)
	got, _, err = copyUIMerge(dst, undo, "PRIME4PLUS")
	if err != nil || !slices.Equal(got.ColorFxSlots, src.ColorFxSlots) {
		t.Fatalf("legacy matrix lost on Undo: %v, %v", got.ColorFxSlots, err)
	}
	got, skipped, err = copyUIMerge(dst, undo, "SC5000")
	if err != nil || got.PerfProfile != dst.PerfProfile || got.AutoSched != dst.AutoSched ||
		!slices.Contains(skipped, "fanMode") || !slices.Contains(skipped, "colorFxSlots") {
		t.Fatalf("other model took PRIME 4+ controls: skipped=%v err=%v", skipped, err)
	}
}

func TestSettingsCopyPrime4PlusValidation(t *testing.T) {
	sparse := copyUIExport(uiSettings{})
	for _, key := range []string{"fanMode", "perfProfile", "githubMirror", "colorFxSlots"} {
		if sparse[key] != nil {
			t.Errorf("unset %s exported as %s", key, sparse[key])
		}
	}
	for _, tc := range []struct{ key, value string }{
		{"autoGc", "null"}, {"autoSched", "0"}, {"keyShiftPads", `"false"`},
		{"keyShiftCue", "-1"}, {"keyShiftCue", "9"}, {"keyShiftCue", "1.5"},
		{"fanMode", `"off"`}, {"perfProfile", `"turbo"`}, {"githubMirror", `"custom"`},
		{"colorFxSlots", "[]"}, {"colorFxSlots", `["stock","stock","stock","invalid"]`},
	} {
		if _, _, err := copyUIMerge(uiSettings{}, map[string]json.RawMessage{tc.key: json.RawMessage(tc.value)}, "PRIME4PLUS"); err == nil {
			t.Errorf("accepted %s=%s", tc.key, tc.value)
		}
	}
}

func TestSettingsCopyPrime4PlusPrestart(t *testing.T) {
	asBoard(t, "jc11s")
	s, _ := copyTestServer(t)
	op := copyRecord{
		ID: "p4-settings", Phase: "restart", Operation: "copy", Expires: time.Now().Add(time.Minute),
		UI:    map[string]json.RawMessage{"fanMode": json.RawMessage(`"cool"`), "perfProfile": json.RawMessage(`"cool"`)},
		After: []byte("after"),
	}
	if err := s.writeCopyJSON("operation.json", op); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.settingsCopyPrestart(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/settings-copy/prestart", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("prestart: %d %s", w.Code, w.Body.String())
	}
	if v := s.loadUI(); v.FanMode != "cool" || v.PerfProfile != "cool" {
		t.Fatalf("saved fan=%s profile=%s", v.FanMode, v.PerfProfile)
	}
	// A server with temporary state has no running workers consuming the wakeups.
	for name, wake := range map[string]<-chan struct{}{"fan": s.fan.wake, "scheduler": s.sched.wake} {
		select {
		case <-wake:
		default:
			t.Errorf("prestart did not notify %s", name)
		}
	}
}

func TestSettingsCopyPrime4PlusLegacySweep(t *testing.T) {
	current := uiSettings{ColorFxSlot: "per_sweep", PioneerFxFilter: "jet", PioneerFxReverb: "space"}
	matrix := json.RawMessage(`["stock","dub_echo","spiral","pitch"]`)
	values := map[string]json.RawMessage{"colorFxSlots": matrix}
	got, _, err := copyUIMerge(current, values, "PRIME4PLUS")
	if err != nil || got.ColorFxSlot != "per_sweep" || got.PioneerFxFilter != "off" ||
		got.PioneerFxEcho != "dub_echo" || got.PioneerFxWash != "spiral" || got.PioneerFxNoise != "pitch" ||
		got.PioneerFxReverb != "space" {
		t.Fatalf("legacy import into an existing per-sweep configuration: %v, %v", got.ColorFxSlots, err)
	}

	// Explicit per-sweep beats a stale matrix, even if sent as escaped JSON.
	values["colorFxSlot"] = json.RawMessage(`"per\u005fsweep"`)
	values["pioneerFxEcho"] = json.RawMessage(`"filter"`)
	for _, stale := range []bool{true, false} {
		if !stale {
			delete(values, "colorFxSlots")
		}
		got, _, err = copyUIMerge(current, values, "PRIME4PLUS")
		if err != nil || got.PioneerFxEcho != "filter" || !slices.Equal(got.ColorFxSlots, []string{"jet", "filter", "stock", "stock"}) {
			t.Fatalf("explicit per-sweep, stale=%t: %v, %v", stale, got.ColorFxSlots, err)
		}
	}

	values = map[string]json.RawMessage{"colorFxSlots": json.RawMessage(`["stock","stock","stock","stock"]`)}
	got, _, err = copyUIMerge(uiSettings{ColorFxSlot: "all"}, values, "PRIME4PLUS")
	if err != nil || got.ColorFxSlot != "all" {
		t.Fatalf("an all-stock legacy copy selected %q: %v", got.ColorFxSlot, err)
	}
	values["colorFxSlots"] = matrix
	got, skipped, err := copyUIMerge(current, values, "SCLIVE4")
	if err != nil || !slices.Contains(skipped, "colorFxSlots") || got.PioneerFxFilter != "jet" || got.ColorFxSlots != nil {
		t.Fatalf("another model applied the legacy matrix: %v, %v, %v", got.ColorFxSlots, skipped, err)
	}
}
