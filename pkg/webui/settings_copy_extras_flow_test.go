package webui

// Saved views and MIDI mappings in a settings copy (#205), through the routes and files only: the file also
// compiles on the code before them, where these tests fail.

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const copyFlowNative = `"native":{"DisplayFileName":{"type":1,"state":false}}`

const copyFlowPreset = `{"id":"my-booth","name":"Booth pads","description":"see https://private.invalid/?token=abc","midiChannel":0,
"match":{"alsaClientPatterns":["CDJ-400"]},"jog":{},"tempoSlider":{"cc":29},
"controls":{"zz":{"type":"note","number":1,"action":"toggle_play","label":"Play"},"aa":{"type":"note","number":2,"action":"hold_cue"}}}`

func copyFlowWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func copyFlowDeck(t *testing.T, mapper bool) (*Server, string) {
	t.Helper()
	t.Setenv("ENGINEX_MOD_STATE", "")
	s, root := copyTestServer(t)
	old := uiScaleEnvPath
	uiScaleEnvPath = filepath.Join(root, "ui-scale.env")
	t.Cleanup(func() { uiScaleEnvPath = old })
	if mapper {
		mod := filepath.Join(root, "mods", "midi-controller-mapper")
		copyFlowWrite(t, filepath.Join(mod, "mod.json"), `{"id":"midi-controller-mapper","name":"MIDI","version":"1.2.0","author":"EngineX-OS","description":"mapper","script":"start.sh"}`)
		copyFlowWrite(t, filepath.Join(mod, "start.sh"), "#!/bin/sh\n")
		copyFlowWrite(t, filepath.Join(mod, "presets", "pioneer-cdj-400.json"), `{"id":"pioneer-cdj-400","name":"CDJ-400","jog":{},"tempoSlider":{},"controls":{"p":{"type":"note","number":0,"action":"toggle_play"}}}`)
	}
	return s, root
}

func copyFlowPost(t *testing.T, s *Server, body string) string {
	t.Helper()
	w := copyTestRequest(s, "POST", "/v1/enginex/settings-copy", body, "127.0.0.1:1234", "Bearer TEST-CODE")
	if w.Code != 200 {
		t.Fatalf("%.80s: %d %s", body, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// copyFlowPair asks source for its settings the way two decks on a network do, and returns the receiver's preview.
func copyFlowPair(t *testing.T, source, receiver *Server) map[string]any {
	t.Helper()
	web := httptest.NewServer(source)
	t.Cleanup(web.Close)
	_, port, _ := net.SplitHostPort(web.Listener.Addr().String())
	receiver.shadow.peerPort, _ = strconv.Atoi(port)
	for _, s := range []*Server{source, receiver} {
		s.shadow.mu.Lock()
		s.shadow.peers["127.0.0.1"] = time.Now()
		s.shadow.mu.Unlock()
	}
	copyFlowPost(t, receiver, `{"action":"begin","peer":"127.0.0.1"}`)
	source.copyMu.Lock()
	token := source.copyIncoming.Token
	source.copyMu.Unlock()
	copyFlowPost(t, source, `{"action":"allow","token":"`+token+`",`+copyFlowNative+`}`)
	copyFlowPost(t, receiver, `{"action":"poll"}`)
	var preview map[string]any
	if err := json.Unmarshal([]byte(copyFlowPost(t, receiver, `{"action":"preview","entries":{"DisplayFileName":[]},`+copyFlowNative+`}`)), &preview); err != nil {
		t.Fatal(err)
	}
	return preview
}

func copyFlowApply(t *testing.T, s *Server, preview map[string]any, extras string) {
	t.Helper()
	copyFlowPost(t, s, `{"action":"apply","confirmed":true,"playing":false,"bundleHash":"`+preview["bundleHash"].(string)+
		`","entries":{"DisplayFileName":[]},`+copyFlowNative+extras+`}`)
	copyFlowRestart(t, s)
}

func copyFlowRestart(t *testing.T, s *Server) {
	t.Helper()
	w := copyTestRequest(s, "POST", "/v1/enginex/settings-copy/prestart", `{}`, "127.0.0.1:1234", "")
	if w.Code != 200 {
		t.Fatalf("prestart: %d %s", w.Code, w.Body.String())
	}
	copyFlowPost(t, s, `{"action":"finish","id":"`+copyTestOpID(t, s)+`",`+copyFlowNative+`}`)
}

func copyFlowRead(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "absent"
	}
	return string(b)
}

func copyFlowFiles(root string) map[string]string {
	state := filepath.Join(root, "mods-state", "midi-controller-mapper")
	files := map[string]string{}
	for name, path := range map[string]string{
		"views":  filepath.Join(root, "ui", "views.json"),
		"config": filepath.Join(state, "config.json"),
		"mine":   filepath.Join(state, "presets", "my-booth.json"),
		"other":  filepath.Join(state, "presets", "hand-named.json"),
		"keep":   filepath.Join(state, "presets", "keep.json"),
	} {
		files[name] = copyFlowRead(path)
	}
	return files
}

func copyFlowSeed(t *testing.T, source, receiver string) {
	t.Helper()
	copyFlowWrite(t, filepath.Join(source, "ui", "views.json"), `{"active":2,"views":{"2":{"pads":true,"deckCount":"2 Decks","scWave":"rgb"},"5":{"fx":true,"library":false,"scUIScale":"90"}}}`)
	state := filepath.Join(source, "mods-state", "midi-controller-mapper")
	copyFlowWrite(t, filepath.Join(state, "presets", "my-booth.json"), copyFlowPreset)
	copyFlowWrite(t, filepath.Join(state, "config.json"), `{"enabled":true,"presetId":"my-booth","selectedDevice":"24:0","targetDeck":4}`)

	copyFlowWrite(t, filepath.Join(receiver, "ui", "views.json"), `{"active":1,"views":{"1":{"pads":false},"2":{"pads":false,"deckCount":"4 Decks"}}}`)
	state = filepath.Join(receiver, "mods-state", "midi-controller-mapper")
	// The same preset id under another file name, and one of the receiver's own.
	copyFlowWrite(t, filepath.Join(state, "presets", "hand-named.json"), strings.Replace(copyFlowPreset, "Booth pads", "Old pads", 1))
	copyFlowWrite(t, filepath.Join(state, "presets", "keep.json"), strings.Replace(copyFlowPreset, "my-booth", "keep", 1))
	copyFlowWrite(t, filepath.Join(state, "config.json"), `{"enabled":false, "presetId":"keep", "targetDeck":3}`)
}

func TestSettingsCopyViewsAndMidiMappingsOverTheNetworkAndUndo(t *testing.T) {
	source, sourceRoot := copyFlowDeck(t, true)
	receiver, root := copyFlowDeck(t, true)
	copyFlowSeed(t, sourceRoot, root)
	before := copyFlowFiles(root)

	preview := copyFlowPair(t, source, receiver)
	if preview["views"] != 2.0 || preview["midi"] != 1.0 {
		t.Fatalf("preview does not count what the source saved: %v", preview)
	}
	copyFlowApply(t, receiver, preview, `,"includeViews":true,"includeMidi":true`)

	after := copyFlowFiles(root)
	var views struct {
		Active int                       `json:"active"`
		Views  map[string]map[string]any `json:"views"`
	}
	if err := json.Unmarshal([]byte(after["views"]), &views); err != nil {
		t.Fatal(err)
	}
	if views.Active != 1 || views.Views["2"]["deckCount"] != "2 Decks" || views.Views["2"]["scWave"] != "rgb" || views.Views["5"]["scUIScale"] != "90" || views.Views["1"] == nil {
		t.Fatalf("views: %s", after["views"])
	}
	if !strings.Contains(after["mine"], `"Booth pads"`) || strings.Contains(after["mine"], "private.invalid") || strings.Contains(after["mine"], "description") {
		t.Fatalf("copied preset: %s", after["mine"])
	}
	if strings.Index(after["mine"], `"zz"`) > strings.Index(after["mine"], `"aa"`) {
		t.Fatalf("control order changed: %s", after["mine"])
	}
	if after["other"] != "absent" || after["keep"] != before["keep"] {
		t.Fatalf("same id was not replaced, or another preset was touched: %q %q", after["other"], after["keep"])
	}
	var config map[string]any
	if json.Unmarshal([]byte(after["config"]), &config) != nil || config["presetId"] != "my-booth" || config["targetDeck"] != 3.0 || config["enabled"] != false || config["selectedDevice"] != nil {
		t.Fatalf("only the selected preset follows: %s", after["config"])
	}

	copyFlowPost(t, receiver, `{"action":"undo","confirmed":true,"playing":false}`)
	copyFlowRestart(t, receiver)
	for name, got := range copyFlowFiles(root) {
		if got != before[name] {
			t.Errorf("undo did not restore %s byte for byte:\n%s\n%s", name, got, before[name])
		}
	}
}

func TestSettingsCopyLeavesViewsAndMappingsUnlessTicked(t *testing.T) {
	source, sourceRoot := copyFlowDeck(t, true)
	receiver, root := copyFlowDeck(t, true)
	copyFlowSeed(t, sourceRoot, root)
	copyFlowWrite(t, filepath.Join(root, "ui", "views.json"), `{"active":1,"views":{"1":{"pads":false}}}`)
	before := copyFlowFiles(root)
	preview := copyFlowPair(t, source, receiver)
	copyFlowApply(t, receiver, preview, "")
	for name, got := range copyFlowFiles(root) {
		if got != before[name] {
			t.Errorf("unticked copy changed %s: %s", name, got)
		}
	}
	// Undo of it leaves a view saved afterwards alone.
	later := `{"active":1,"views":{"1":{"pads":true}}}`
	copyFlowWrite(t, filepath.Join(root, "ui", "views.json"), later)
	copyFlowPost(t, receiver, `{"action":"undo","confirmed":true,"playing":false}`)
	copyFlowRestart(t, receiver)
	if got := copyFlowRead(filepath.Join(root, "ui", "views.json")); got != later {
		t.Fatalf("undo of a copy without views rewrote them: %s", got)
	}
}

// The receiver's selected view is applied over the settings at every Engine start.
func TestSettingsCopyCopiedSettingsSurviveTheSelectedView(t *testing.T) {
	s, root := copyFlowDeck(t, false)
	path := filepath.Join(root, "ui", "views.json")
	original := `{"active":3,"views":{"3":{"pads":true,"scWave":"denon","scUIScale":"100","scCueCountdown":true},"4":{"scWave":"denon"}}}`
	copyFlowWrite(t, path, original)
	s.copyReceived = &copyBundle{Version: 1, ReceivedAt: time.Now(), Native: map[string]json.RawMessage{"DisplayFileName": json.RawMessage(`{"type":1,"state":false}`)},
		UI: map[string]json.RawMessage{"waveform": json.RawMessage(`"rgb"`), "uiScale": json.RawMessage(`85`)}}
	copyFlowPost(t, s, `{"action":"apply","confirmed":true,"playing":false,"bundleHash":"`+copyBundleHash(*s.copyReceived)+`","entries":{"DisplayFileName":[]},`+copyFlowNative+`}`)
	copyFlowRestart(t, s)
	var views struct {
		Views map[string]map[string]any `json:"views"`
	}
	if err := json.Unmarshal([]byte(copyFlowRead(path)), &views); err != nil {
		t.Fatal(err)
	}
	active := views.Views["3"]
	if active["scWave"] != "rgb" || active["scUIScale"] != "85" || active["pads"] != true || active["scCueCountdown"] != true || views.Views["4"]["scWave"] != "denon" {
		t.Fatalf("the selected view would put the old settings back: %s", copyFlowRead(path))
	}
	copyFlowPost(t, s, `{"action":"undo","confirmed":true,"playing":false}`)
	copyFlowRestart(t, s)
	if got := copyFlowRead(path); got != original {
		t.Fatalf("undo: %s", got)
	}
}

func TestSettingsCopyOlderReceiverGetsTheOldBundle(t *testing.T) {
	source, sourceRoot := copyFlowDeck(t, true)
	_, root := copyFlowDeck(t, true)
	copyFlowSeed(t, sourceRoot, root)
	source.shadow.mu.Lock()
	source.shadow.peers["192.0.2.20"] = time.Now()
	source.shadow.mu.Unlock()
	token := strings.Repeat("2", 32)
	if w := copyTestRequest(source, "POST", "/peer/settings-copy/request", `{"token":"`+token+`"}`, "192.0.2.20:1234", ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	copyFlowPost(t, source, `{"action":"allow","token":"`+token+`",`+copyFlowNative+`}`)
	w := copyTestRequest(source, http.MethodGet, "/api/settings-copy/transfer", "", "192.0.2.20:1234", "SettingsCopy "+token)
	// The bundle of the EngineX before: it refuses any field it does not know.
	var old struct {
		Version int                        `json:"version"`
		Board   string                     `json:"board"`
		Native  map[string]json.RawMessage `json:"native"`
		UI      map[string]json.RawMessage `json:"ui"`
	}
	d := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	d.DisallowUnknownFields()
	if err := d.Decode(&old); err != nil || w.Code != 200 {
		t.Fatalf("older receiver refuses the bundle: %d %v %s", w.Code, err, w.Body.String())
	}
}

func TestSettingsCopyViewsAndMappingsThroughAUSBStick(t *testing.T) {
	source, sourceRoot := copyFlowDeck(t, true)
	receiver, root := copyFlowDeck(t, true)
	copyFlowSeed(t, sourceRoot, root)
	before := copyFlowFiles(root)
	profile := `{"data":{"User":{"childorder":["DisplayFileName"],"children":{"DisplayFileName":{"type":1,"state":true}}}}}`
	drive := filepath.Join(sourceRoot, "media", "STICK")
	copyFlowWrite(t, filepath.Join(drive, "Engine Library", "user.profile"), profile)
	copyFlowPost(t, source, `{"action":"usb-export","drive":"`+drive+`"}`)
	companion := copyFlowRead(filepath.Join(drive, "Engine Library", "enginex.profile"))
	if strings.Contains(companion, "private.invalid") || strings.Contains(companion, "24:0") {
		t.Fatalf("stick holds what must stay on the deck: %s", companion)
	}
	there := filepath.Join(root, "media", "STICK")
	copyFlowWrite(t, filepath.Join(there, "Engine Library", "user.profile"), profile)
	copyFlowWrite(t, filepath.Join(there, "Engine Library", "enginex.profile"), companion)

	in := `"drive":"` + there + `","entries":{"DisplayFileName":[]},` + copyFlowNative
	var preview map[string]any
	if err := json.Unmarshal([]byte(copyFlowPost(t, receiver, `{"action":"usb-preview",`+in+`}`)), &preview); err != nil {
		t.Fatal(err)
	}
	if preview["views"] != 2.0 || preview["midi"] != 1.0 {
		t.Fatalf("preview: %v", preview)
	}
	copyFlowPost(t, receiver, `{"action":"usb-prepare","confirmed":true,"includeViews":true,"includeMidi":true,"profileHash":"`+preview["profileHash"].(string)+`",`+in+`}`)
	if got := copyFlowFiles(root); got["views"] != before["views"] || got["mine"] != "absent" {
		t.Fatalf("written before Engine loaded the profile: %v", got)
	}
	copyFlowPost(t, receiver, `{"action":"finish","id":"`+copyTestOpID(t, receiver)+`","native":{"DisplayFileName":{"type":1,"state":true}}}`)
	after := copyFlowFiles(root)
	if !strings.Contains(after["views"], `"2 Decks"`) || !strings.Contains(after["mine"], "Booth pads") || !strings.Contains(after["config"], "my-booth") {
		t.Fatalf("stick copy: %v", after)
	}
	copyFlowPost(t, receiver, `{"action":"undo","confirmed":true,"playing":false}`)
	copyFlowRestart(t, receiver)
	for name, got := range copyFlowFiles(root) {
		if got != before[name] {
			t.Errorf("undo did not restore %s byte for byte: %s", name, got)
		}
	}
}

// A stick copy of settings alone: the running Engine autosaves the copied values into its selected view, so Undo
// has to bring the views back too, or the next start applies that view over the restored settings.
func TestSettingsCopyUndoOfAStickCopyRestoresTheSelectedView(t *testing.T) {
	source, sourceRoot := copyFlowDeck(t, false)
	receiver, root := copyFlowDeck(t, false)
	copyFlowWrite(t, filepath.Join(sourceRoot, "ui", "settings.conf"), "waveform=rgb\n")
	copyFlowWrite(t, filepath.Join(root, "ui", "settings.conf"), "waveform=denon\n")
	path := filepath.Join(root, "ui", "views.json")
	original := `{"active":1,"views":{"1":{"scWave":"denon"}}}`
	copyFlowWrite(t, path, original)
	profile := `{"data":{"User":{"childorder":["DisplayFileName"],"children":{"DisplayFileName":{"type":1,"state":true}}}}}`
	drive := filepath.Join(sourceRoot, "media", "STICK")
	copyFlowWrite(t, filepath.Join(drive, "Engine Library", "user.profile"), profile)
	copyFlowPost(t, source, `{"action":"usb-export","drive":"`+drive+`"}`)
	there := filepath.Join(root, "media", "STICK")
	copyFlowWrite(t, filepath.Join(there, "Engine Library", "user.profile"), profile)
	copyFlowWrite(t, filepath.Join(there, "Engine Library", "enginex.profile"), copyFlowRead(filepath.Join(drive, "Engine Library", "enginex.profile")))
	in := `"drive":"` + there + `","entries":{"DisplayFileName":[]},` + copyFlowNative
	var preview map[string]any
	if err := json.Unmarshal([]byte(copyFlowPost(t, receiver, `{"action":"usb-preview",`+in+`}`)), &preview); err != nil {
		t.Fatal(err)
	}
	copyFlowPost(t, receiver, `{"action":"usb-prepare","confirmed":true,"includeEngineX":true,"profileHash":"`+preview["profileHash"].(string)+`",`+in+`}`)
	copyFlowPost(t, receiver, `{"action":"finish","id":"`+copyTestOpID(t, receiver)+`","native":{"DisplayFileName":{"type":1,"state":true}}}`)
	copyFlowWrite(t, path, `{"active":1,"views":{"1":{"scWave":"rgb"}}}`) // the deck's autosave
	copyFlowPost(t, receiver, `{"action":"undo","confirmed":true,"playing":false}`)
	copyFlowRestart(t, receiver)
	if got := copyFlowRead(path); got != original {
		t.Fatalf("the selected view would put the copied waveform back after Undo: %s", got)
	}
}
