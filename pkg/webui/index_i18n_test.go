package webui

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// #67: every string on /ui comes from the four-language table T, and the page
// has no hard-coded Chinese outside it (the language switch names excepted).
func TestConsoleIsFullyTranslated(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	start, end := strings.Index(page, "const T={"), strings.Index(page, "\n};\n")
	if start < 0 || end < start {
		t.Fatal("no translation table")
	}
	table := page[start:end]
	entries := map[string]int{}
	for _, m := range regexp.MustCompile(`(\w+):\[('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*')\]`).FindAllStringSubmatch(table, -1) {
		n := 0
		for _, s := range m[2:] {
			if len(s) > 2 {
				n++
			}
		}
		entries[m[1]] = n
	}
	used := map[string]bool{}
	for _, re := range []string{`data-i18n(?:-ph|-aria|-alt)?="(\w+)"`, `\bt\('(\w+)'`} {
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(page, -1) {
			used[m[1]] = true
		}
	}
	for _, key := range []string{"jQueued", "jMatching", "jDownloading", "jAnalyzing", "jImporting", "jDone", "jError", "kInternal", "kHd", "kSd", "kUsb", "kDrive", "btMaster", "btBooth", "btHeadphones", "btZone", "btLayerA", "btLayerB"} {
		used[key] = true // looked up through a map, not a literal t('...')
	}
	if len(used) < 60 {
		t.Fatalf("found only %d keys; did the markup change?", len(used))
	}
	for key := range used {
		if entries[key] != 4 {
			t.Errorf("%s: %d of 4 languages", key, entries[key])
		}
	}
	rest := page[:start] + page[end:]
	for _, name := range []string{"简体中文", "繁體中文"} {
		rest = strings.ReplaceAll(rest, name, "")
	}
	if m := regexp.MustCompile(`\p{Han}+`).FindString(rest); m != "" {
		t.Errorf("untranslated text outside the table: %q", m)
	}
}

// #67: service icons need no console login, prefer the UI pack's PNG and serve
// nothing but the known services.
func TestServiceIcons(t *testing.T) {
	uiDir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: uiDir, StateDir: t.TempDir()}, nil)
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		ui.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Header().Get("Content-Type")
	}
	for id := range serviceIcons {
		if code, ctype := get("/icons/" + id); code != 200 || ctype != "image/svg+xml" {
			t.Errorf("%s: %d %s", id, code, ctype)
		}
	}
	os.MkdirAll(filepath.Join(uiDir, "icons"), 0o755)
	os.WriteFile(filepath.Join(uiDir, "icons", "spotify.png"), []byte("\x89PNG"), 0o644)
	if code, ctype := get("/icons/spotify"); code != 200 || ctype != "image/png" {
		t.Fatalf("pack icon not preferred: %d %s", code, ctype)
	}
	for _, bad := range []string{"/icons/..%2Fsettings.conf", "/icons/settings.conf"} {
		if code, _ := get(bad); code == 200 {
			t.Errorf("%s served", bad)
		}
	}
}

// Console redesign: the nav has one link per section, in page order, and the phone QR sits
// in the same row as the Remote access control that makes it work from other networks.
func TestConsoleNavReachesEverySection(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	links := regexp.MustCompile(`href="#([\w-]+)"`).FindAllStringSubmatch(page, -1)
	sections := regexp.MustCompile(`<section class="sec" id="([\w-]+)"`).FindAllStringSubmatch(page, -1)
	if len(links) == 0 || len(links) != len(sections) {
		t.Fatalf("%d nav links for %d sections", len(links), len(sections))
	}
	for i, m := range links {
		if sections[i][1] != m[1] {
			t.Errorf("nav link %d goes to %q, section %d is %q", i, m[1], i, sections[i][1])
		}
	}
	_, row, _ := strings.Cut(page, `<div class="grid pair">`)
	row, _, _ = strings.Cut(row, `<div class="grid">`)
	for _, id := range []string{`id="cfCard"`, `id="consoleQr"`} {
		if !strings.Contains(row, id) {
			t.Errorf("%s is not in the Remote access row", id)
		}
	}
}

func TestConsoleSettingsUseShortDescriptionsAndCompactLanguagePicker(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	if strings.Contains(page, `<div class="seg" data-seg="lang">`) {
		t.Fatal("deck language still uses a flat button row")
	}
	if !strings.Contains(page, `<select id="deckLang" data-seg="lang"`) {
		t.Fatal("deck language picker is not a compact select")
	}
	keys := []string{
		"spotifySourceHint", "spHow", "guestSub", "cloudOneHint", "cloudGoogleHint", "qualitySub", "trackGainHint", "tgBackfillHint",
		"stemsTargetHint", "deckLangSub", "sEcho", "sLimiter", "sGain", "sAnalysisEngine", "sPhono",
		"sRestoreBpm", "sJogInvert", "sFxTimeMode", "sColorFxSlot", "sColorFx", "sColorFxSweep",
		"sPitchBendBeatJump", "sFxOffOnLoad", "sReadOnlyMedia", "sFineTempoMode", "sFineTempoRange", "sGlide", "sGlideRate",
		"sMixstreamFx", "sDeckBarAction", "sRollHideTriplets", "sPadModeSlot", "sBtOut", "sOmni",
		"sRbLibraryView", "sShare", "sRbxShare", "sHttps", "sSdHighSpeed", "sDriveProtect", "sBootFilm",
		"sStagelinqTimeout", "verboseLogSub", "audioXrunsSub",
	}
	start, end := strings.Index(page, "const T={"), strings.Index(page, "\n};\n")
	if start < 0 || end < start {
		t.Fatal("no translation table")
	}
	table := page[start:end]
	if regexp.MustCompile(`(?m)^[A-Za-z0-9_]+:\[[^\n]*#[0-9]+`).MatchString(table) {
		t.Fatal("issue number remains in a console string")
	}
	valuesOnly := regexp.MustCompile(`(?m)^[A-Za-z0-9_]+:`).ReplaceAllString(table, "")
	for _, term := range []string{"ALSA", "hook active", "hook inactive", "inverse-RIAA", "developer.spotify.com", "settings.conf"} {
		if strings.Contains(strings.ToLower(valuesOnly), strings.ToLower(term)) {
			t.Fatalf("developer wording remains in console strings: %q", term)
		}
	}
	for _, key := range keys {
		m := regexp.MustCompile(`(?m)` + regexp.QuoteMeta(key) + `:\[('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*'),('(?:[^'\\]|\\.)*')\]`).FindStringSubmatch(table)
		if len(m) != 5 {
			t.Fatalf("%s is missing a four-language description", key)
		}
		for i, raw := range m[1:] {
			value := strings.TrimSuffix(strings.TrimPrefix(raw, "'"), "'")
			value = strings.ReplaceAll(value, `\'`, `'`)
			if i == 0 && len(strings.Fields(value)) > 12 {
				t.Errorf("%s English description has %d words: %q", key, len(strings.Fields(value)), value)
			}
			if strings.TrimSpace(value) == "" {
				t.Errorf("%s language %d is empty", key, i+1)
			}
		}
	}
}
