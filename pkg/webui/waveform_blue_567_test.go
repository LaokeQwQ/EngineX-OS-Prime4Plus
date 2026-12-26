package webui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Discussion 567: Waveform Style has a fourth look, Blue. It is saved, kept over a restart and part of the unit's own undo; the RGB
// overviews are not asked for (it is drawn from the same bands as Denon and 3-Band).
func TestBlueWaveformIsASettingLikeTheOthers_567(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	if code, v := uiPost(t, srv.URL, "waveform=blue"); code != 200 || v.Waveform != "blue" {
		t.Fatalf("waveform=blue: %d %q", code, v.Waveform)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if !slices.Contains(strings.Split(string(b), "\n"), "waveform=blue") {
		t.Fatalf("settings.conf: %s", b)
	}
	again := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer again.Close()
	if _, v := uiPost(t, again.URL, ""); v.Waveform != "blue" {
		t.Fatalf("after a restart: %q", v.Waveform)
	}
	old := streamOverviewSettingsPath
	defer func() { streamOverviewSettingsPath = old }()
	streamOverviewSettingsPath = filepath.Join(dir, "settings.conf")
	if streamOverviewRGBMode() {
		t.Fatal("Blue asks for RGB overviews")
	}
	was := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil).loadUI()
	now := was
	now.Waveform = "rgb"
	got, _, err := copyUIMerge(now, copyUIExport(was), "")
	if err != nil || got.Waveform != "blue" {
		t.Fatalf("undo: %q %v", got.Waveform, err)
	}
}

// A saved view keeps the style. views.json names it where only we look, because a version before Blue applies a view in one request and
// refuses all its settings over one value it does not know.
func TestBlueWaveformInASavedView_567(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	post := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		s.viewsPost(w, httptest.NewRequest("POST", "/v1/enginex/views", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	read := func() uiViews {
		t.Helper()
		w := httptest.NewRecorder()
		s.viewsGet(w, httptest.NewRequest("GET", "/v1/enginex/views", nil))
		var v uiViews
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	stored := func() map[string]map[string]any {
		t.Helper()
		b, _ := os.ReadFile(filepath.Join(dir, viewsFile))
		var v uiViews
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		return v.Views
	}
	post(`{"active":2,"views":{"1":{"scWave":"rgb","pads":true},"2":{"scWave":"blue","scUIScale":"90"}}}`)
	// What the old version reads: every value of the file is one it knows.
	for slot, snap := range stored() {
		if style := snap["scWave"]; !slices.Contains([]any{"denon", "rgb", "3band"}, style) {
			t.Errorf("view %s: an older version is handed %v", slot, style)
		}
	}
	v := read()
	if v.Views["2"]["scWave"] != "blue" || v.Views["1"]["scWave"] != "rgb" || len(v.Views["2"]) != 2 {
		t.Fatalf("the screen gets %v", v.Views)
	}
	// Another write of the file keeps it.
	s.uiMu.Lock()
	err := s.setActiveViewWaveformsLocked(true)
	s.uiMu.Unlock()
	if v = read(); err != nil || v.Views["2"]["scWave"] != "blue" || v.Views["2"]["deckCount"] != "2 Decks" || stored()["2"]["scWave"] != "denon" {
		t.Fatalf("after another write: %v, file %v, %v", v.Views, stored(), err)
	}
	// A style chosen on the older version counts.
	os.WriteFile(filepath.Join(dir, viewsFile), []byte(`{"active":2,"views":{"2":{"scWave":"3band","scWaveNewer":"blue"}}}`), 0o644)
	if v = read(); v.Views["2"]["scWave"] != "3band" || len(v.Views["2"]) != 1 {
		t.Fatalf("the older version's choice is lost: %v", v.Views)
	}
	// The key never makes a view too long to be read again.
	long := map[string]any{"scWave": "blue"}
	for i := range maxViewSettings - 1 {
		long["k"+string(rune('A'+i))] = true
	}
	b, _ := json.Marshal(uiViews{Active: 1, Views: map[string]map[string]any{"1": long}})
	post(string(b))
	if v = read(); v.Views["1"]["scWave"] != "blue" || len(v.Views["1"]) != maxViewSettings {
		t.Fatalf("a long view: %d settings", len(v.Views["1"]))
	}
}

// From one unit to another over the network: a unit with this version gets Blue, an older one Denon and everything else of the copy,
// where it used to refuse all of it.
func TestBlueWaveformCopiedToAnotherUnit_567(t *testing.T) {
	for _, c := range []struct{ name, header, want string }{
		{"this version", copyExtrasValue, "blue"}, {"r7", "1", "denon"}, {"before saved views", "", "denon"},
	} {
		s, _ := copyTestServer(t)
		s.shadow.mu.Lock()
		s.shadow.peers["127.0.0.1"] = time.Now()
		s.shadow.mu.Unlock()
		ui := map[string]json.RawMessage{"waveform": json.RawMessage(`"blue"`), "uiScale": json.RawMessage(`90`)}
		s.copyIncoming = &copyPeerRequest{Token: "t", Peer: "127.0.0.1", Expires: time.Now().Add(time.Minute), Bundle: &copyBundle{Version: 1, UI: ui}}
		r := httptest.NewRequest("GET", "/api/settings-copy/transfer", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "SettingsCopy t")
		if c.header != "" {
			r.Header.Set(copyExtrasHeader, c.header)
		}
		w := httptest.NewRecorder()
		s.settingsCopyTransfer(w, r)
		var got copyBundle
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body)
		}
		if string(got.UI["waveform"]) != `"`+c.want+`"` || string(got.UI["uiScale"]) != "90" || string(ui["waveform"]) != `"blue"` {
			t.Errorf("%s: gets %s", c.name, w.Body)
		}
	}
}

// Over a stick: the profile names Blue beside a list of settings that an older version takes whole.
func TestBlueWaveformInTheDriveProfile_567(t *testing.T) {
	s, _ := copyTestServer(t)
	drive := filepath.Join(s.mediaRoot(), "STICK")
	copyFlowWrite(t, filepath.Join(drive, "Engine Library", "user.profile"), `{"data":{"User":{"childorder":["DisplayFileName"],"children":{"DisplayFileName":{"type":1,"state":true}}}}}`)
	copyFlowWrite(t, filepath.Join(s.uiDir(), "settings.conf"), "waveform=blue\n")
	if err := s.exportCopyUSB(drive); err != nil {
		t.Fatal(err)
	}
	root, err := s.copyUSBRoot(drive)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b, err := readCopyUSBFile(root, copyUSBCompanion)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		UI map[string]json.RawMessage `json:"ui"`
	}
	if json.Unmarshal(b, &file) != nil || string(file.UI["waveform"]) != `"denon"` {
		t.Fatalf("an older version is handed %s", file.UI["waveform"])
	}
	bundle, _, available, err := s.readCopyUSB(copyControl{Drive: drive, IncludeUI: true})
	if err != nil || !available || string(bundle.UI["waveform"]) != `"blue"` {
		t.Fatalf("this version reads %s (%v, %v)", bundle.UI["waveform"], available, err)
	}
}
