package webui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	midimapper "github.com/Cd1s/EngineX-OS/docs/mods/src/midi-controller-mapper"
	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

// Every key the deck saves in a view is on the allow-list: a new one must be added here to travel.
func TestSettingsCopyViewKeysAreTheOnesTheDeckSaves(t *testing.T) {
	source, err := os.ReadFile("../../tools/ui-mod/build_packs.py")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	part := func(from, to string) string {
		at := strings.Index(text, from)
		if at < 0 {
			t.Fatalf("%q not found", from)
		}
		text := text[at:]
		return text[:strings.Index(text, to)]
	}
	names := []string{"pads", "fx", "library", "albumArt"}
	for _, m := range regexp.MustCompile(`(\w+): c\.`).FindAllStringSubmatch(part("function scViewControls()", "function scViewSnapshot()"), -1) {
		names = append(names, m[1])
	}
	for _, m := range regexp.MustCompile(`\["(sc\w+)", "(\w+)"\]`).FindAllStringSubmatch(part("property var scViewPrefs:", "function scViewApply("), -1) {
		names = append(names, m[1])
		if copyViewPrefs[m[1]] != m[2] {
			t.Errorf("view key %s is the setting %s, not %q", m[1], m[2], copyViewPrefs[m[1]])
		}
	}
	allowed := slices.Concat(copyViewNames, copyViewBools)
	for key := range copyViewPrefs {
		allowed = append(allowed, key)
	}
	slices.Sort(names)
	slices.Sort(allowed)
	if !slices.Equal(names, allowed) {
		t.Fatalf("saved by the deck %v, copied %v", names, allowed)
	}
}

func TestSettingsCopyViewsAllowlistAndModel(t *testing.T) {
	in := copyViews{
		"1": {"pads": true, "albumArt": true, "scBeatJumpPads": false, "deckStyle": "https://x.invalid/?t=1", "deckLayout": "10.0.0.1", "scWave": "rgb",
			"scUIScale": "90", "token": "abc", "deckCount": "4 Decks"},
		"2": {"waveformCount": "me@example.org", "scUIScale": "91", "scWave": "pink", "pads": "yes"},
		"6": {"pads": true}, "01": {"pads": true},
	}
	got, left := cleanCopyViews(in, "SC5000")
	b, _ := json.Marshal(got)
	if string(b) != `{"1":{"deckCount":"4 Decks","pads":true,"scUIScale":"90","scWave":"rgb"}}` {
		t.Fatalf("views: %s", b)
	}
	for _, key := range []string{"albumArt", "scBeatJumpPads", "deckStyle", "token"} {
		if !slices.Contains(left, key) {
			t.Errorf("%s not listed as skipped: %v", key, left)
		}
	}
	if got, _ := cleanCopyViews(in, "SYSTEMONE"); got["1"]["albumArt"] != true {
		t.Error("the portrait screen lost Album Art")
	}
	if got, _ := cleanCopyViews(in, "MIXSTREAMPRO"); got["1"]["scBeatJumpPads"] != false {
		t.Error("Mixstream lost its view's Beat Jump pads")
	}
}

func TestSettingsCopyPresetIsCleanedOrRefused(t *testing.T) {
	// preset is a valid one with some top-level fields replaced or added.
	preset := func(fields string) []byte {
		all := map[string]json.RawMessage{}
		base := `{"id":"p","name":"N","jog":{},"tempoSlider":{},"controls":{"a":{"type":"note","number":1,"action":"toggle_play"}}}`
		for _, part := range []string{base, "{" + fields + "}"} {
			if err := json.Unmarshal([]byte(part), &all); err != nil {
				t.Fatal(err)
			}
		}
		b, _ := json.Marshal(all)
		return b
	}
	_, out, ok := cleanCopyPreset(preset(`"password":"x","vendor":"me@example.org","description":"d","ledFeedback":{"note":"http://a.invalid"}`))
	if !ok || string(out) != string(preset("")) {
		t.Fatalf("unknown keys and prose must be dropped: %v %s", ok, out)
	}
	for _, bad := range []string{
		`"name":"rtsp://cam"`, `"name":"dj@example.org"`, `"name":"deck 192.168.1.20"`, `"name":"my-nas.local"`, `"name":"fe80::1c2:3"`,
		`"model":"0123456789abcdef0123456789abcdef"`, `"controls":{"http://a":{"type":"note","number":1,"action":"toggle_play"}}`,
		`"controls":{"a":{"type":"note","number":1,"action":"toggle_play","label":"user@host"}}`, `"match":{"alsaClientPatterns":["www.x"]}`,
		`"controls":{}`, `"id":"../x"`, `"jog":null`, `"version":{"url":"x"}`,
	} {
		if _, out, ok := cleanCopyPreset(preset(bad)); ok {
			t.Errorf("travels: %s -> %s", bad, out)
		}
	}
	twice := `{"id":"p","name":"N","name":"M","jog":{},"tempoSlider":{},"controls":{"a":{"type":"note","number":1,"action":"toggle_play"}}}`
	if _, _, ok := cleanCopyPreset([]byte(twice)); ok {
		t.Error("a repeated key travels")
	}
}

// What a copy writes is what the Mapper loads: every preset it ships, cleaned, is still a preset.
func TestSettingsCopyCleanedPresetsLoadInTheMapper(t *testing.T) {
	shipped := readCopyPresets("../../docs/mods/src/midi-controller-mapper/presets")
	if len(shipped) < 3 {
		t.Fatal("shipped presets not found")
	}
	state := t.TempDir()
	var ids []string
	for _, f := range shipped {
		id, cleaned, ok := cleanCopyPreset(f.raw)
		if !ok {
			t.Fatalf("%s is refused", f.name)
		}
		id += "-copy"
		copyFlowWrite(t, filepath.Join(state, "presets", id+".json"), strings.Replace(string(cleaned), `"id":"`+f.id+`"`, `"id":"`+id+`"`, 1))
		ids = append(ids, id)
	}
	mapper, err := midimapper.New(modkit.Env{State: state, ModDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer mapper.Close()
	for _, id := range ids {
		if _, err := mapper.Action(map[string]any{"action": "configure", "presetId": id}); err != nil {
			t.Errorf("Mapper refuses %s: %v", id, err)
		}
	}
}

func TestSettingsCopyWithoutTheMapperOrAnOlderSource(t *testing.T) {
	source, sourceRoot := copyFlowDeck(t, true)
	receiver, root := copyFlowDeck(t, false)
	copyFlowSeed(t, sourceRoot, root)
	before := copyFlowFiles(root)
	preview := copyFlowPair(t, source, receiver)
	if preview["midi"] != 0.0 || preview["noMidiMapper"] != true {
		t.Fatalf("a deck without the Mapper must say so: %v", preview)
	}
	copyFlowApply(t, receiver, preview, `,"includeMidi":true`)
	for name, got := range copyFlowFiles(root) {
		if got != before[name] {
			t.Errorf("changed %s: %s", name, got)
		}
	}
	// An older source sends neither part: nothing to tick, nothing touched even if asked.
	receiver.copyReceived = &copyBundle{Version: 1, ReceivedAt: time.Now(), Native: map[string]json.RawMessage{"DisplayFileName": json.RawMessage(`{"type":1,"state":false}`)}}
	p, err := receiver.copyPreview(*receiver.copyReceived, copyControl{Entries: map[string][]string{"DisplayFileName": {}}})
	if err != nil || p["views"] != 0 || p["midi"] != 0 || p["noMidiMapper"] != false {
		t.Fatalf("older source: %v %v", p, err)
	}
}

// A running helper is told, and Undo leaves its config.json byte for byte.
func TestSettingsCopyTellsARunningMapper(t *testing.T) {
	source, sourceRoot := copyFlowDeck(t, true)
	receiver, root := copyFlowDeck(t, true)
	copyFlowSeed(t, sourceRoot, root)
	config := filepath.Join(root, "mods-state", "midi-controller-mapper", "config.json")
	original := copyFlowRead(config)
	var asked []string
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asked = append(asked, string(b))
		_ = os.WriteFile(config, []byte(`{"written":"by the helper"}`), 0o644)
	}))
	defer helper.Close()
	old := copyMidiURL
	copyMidiURL = helper.URL + "/action"
	defer func() { copyMidiURL = old }()
	preview := copyFlowPair(t, source, receiver)
	copyFlowApply(t, receiver, preview, `,"includeMidi":true`)
	copyFlowPost(t, receiver, `{"action":"undo","confirmed":true,"playing":false}`)
	copyFlowRestart(t, receiver)
	want := []string{`{"action":"configure","presetId":"my-booth"}`, `{"action":"configure","presetId":"keep"}`}
	if !slices.Equal(asked, want) {
		t.Fatalf("helper heard %v", asked)
	}
	if got := copyFlowRead(config); got != original {
		t.Fatalf("config after undo: %s", got)
	}
}
