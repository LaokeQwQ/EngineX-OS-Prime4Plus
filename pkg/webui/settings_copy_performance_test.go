package webui

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"
)

func TestSettingsCopyPerformance(t *testing.T) {
	s, _ := copyTestServer(t)
	// Every field differs. A/B must be validated after both changes, not mid-swap.
	fixture := func(raw string) (uiSettings, map[string]json.RawMessage) {
		t.Helper()
		v := s.loadUI()
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(raw), &fields); err != nil {
			t.Fatal(err)
		}
		return v, fields
	}
	src, incoming := fixture(`{
		"rollShiftLayer":true,"keyPlayHold":false,"keyPlayScale":"minor","keyPlayGlide":"short","keyPlayVocal":true,
		"buildCurve":"late","buildSpace":true,"wordPitch":0,"wordDecay":false,"relayLatch":true,
		"streamStemsAuto":false,"mixMemory":false,"gigMemory":true,"dropGuide":true,"vocalRadar":false,
		"guideA":2,"guideB":1,"guideCueA":8,"guideCueB":4,"radarBars":32
	}`)
	dst, original := fixture(`{
		"rollShiftLayer":false,"keyPlayHold":true,"keyPlayScale":"major","keyPlayGlide":"long","keyPlayVocal":false,
		"buildCurve":"early","buildSpace":false,"wordPitch":-5,"wordDecay":true,"relayLatch":false,
		"streamStemsAuto":true,"mixMemory":true,"gigMemory":false,"dropGuide":false,"vocalRadar":true,
		"guideA":1,"guideB":2,"guideCueA":1,"guideCueB":3,"radarBars":8
	}`)
	sent := copyUIForBoard(src, "PRIME4PLUS")
	legacy := maps.Clone(sent)
	for key, value := range incoming {
		if string(sent[key]) != string(value) {
			t.Errorf("sent %s=%s, want %s", key, sent[key], value)
		}
		delete(legacy, key)
	}
	for _, key := range []string{"plays", "mixes", "mixJournal", "gigHistory"} {
		if sent[key] != nil || copyUIAllowed(key) {
			t.Errorf("private history %q must not be transferable", key)
		}
	}
	check := func(board string, payload, want map[string]json.RawMessage) []string {
		t.Helper()
		got, skipped, err := copyUIMerge(dst, payload, board)
		if err != nil {
			t.Fatal(err)
		}
		fields := copyUIExport(got)
		for key, value := range want {
			if string(fields[key]) != string(value) {
				t.Errorf("target %q: %s=%s, want %s", board, key, fields[key], value)
			}
		}
		return skipped
	}
	check("PRIME4PLUS", sent, incoming)
	check("PRIME4PLUS", legacy, original)
	for _, board := range []string{"SCLIVE4", ""} {
		export := copyUIForBoard(src, board)
		skipped := check(board, sent, original)
		for key := range incoming {
			if export[key] != nil || !slices.Contains(skipped, key) {
				t.Errorf("board %q: %s sent=%s skipped=%v", board, key, export[key], skipped)
			}
		}
	}
}

func TestSettingsCopyPerformanceValidation(t *testing.T) {
	var dst uiSettings
	dst.GuideA, dst.GuideB = 1, 2
	for _, raw := range []string{
		`{"rollShiftLayer":1}`, `{"keyPlayHold":"true"}`, `{"keyPlayScale":"blues"}`, `{"keyPlayGlide":"fast"}`, `{"keyPlayVocal":1}`,
		`{"buildSpace":null}`, `{"buildCurve":"fast"}`, `{"wordPitch":1}`, `{"wordDecay":"true"}`,
		`{"relayLatch":0}`, `{"streamStemsAuto":"yes"}`, `{"mixMemory":{"mixes":[]}}`, `{"gigMemory":[]}`,
		`{"vocalRadar":1}`, `{"dropGuide":null}`, `{"radarBars":24}`, `{"guideCueA":0}`, `{"guideCueB":9}`,
		`{"guideA":1.5}`, `{"guideA":0}`, `{"guideB":5}`, `{"guideA":3,"guideB":3}`, `{"guideA":2}`, `{"guideB":1}`,
	} {
		values := map[string]json.RawMessage{"keyPlayHold": json.RawMessage("true")}
		if err := json.Unmarshal([]byte(raw), &values); err != nil {
			t.Fatal(err)
		}
		got, _, err := copyUIMerge(dst, values, "PRIME4PLUS")
		if err == nil || !reflect.DeepEqual(got, dst) {
			t.Errorf("%s accepted or partially applied (err=%v)", raw, err)
		}
	}
}
