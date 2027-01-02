package webui

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func newThemeTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	uiDir := t.TempDir()
	s := New(Config{
		AccessToken: "THEME-1234",
		UIDir:       uiDir,
		StateDir:    t.TempDir(),
	}, nil)
	t.Cleanup(s.Close)
	return s, uiDir
}

func doLocalReq(s *Server, method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.RemoteAddr = "127.0.0.1:41234"
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func doAuthAPIReq(s *Server, method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.RemoteAddr = "192.168.1.42:51234"
	req.Header.Set("Authorization", "Bearer "+s.AccessToken())
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func makeMultipartUpload(t *testing.T, field, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

func sampleGIF89a() []byte {
	return []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
}

func sampleGIF87a() []byte {
	return []byte("GIF87a\x01\x00\x01\x00\x00\x00\x00;")
}

func sampleWebP() []byte {
	return []byte{'R', 'I', 'F', 'F', 0x18, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' ', 0x0c, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
}

func samplePNG() []byte {
	return []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
}

func sampleJPEG() []byte {
	return []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0xff, 0xd9}
}

func TestThemeDefaultsPresetsAndAuth(t *testing.T) {
	s, _ := newThemeTestServer(t)

	// 1. Loopback /v1/enginex/theme GET succeeds with defaults and presets catalog.
	w := doLocalReq(s, http.MethodGet, "/v1/enginex/theme", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /v1/enginex/theme: got %d (%s)", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode theme status: %v", err)
	}
	if st.UiTheme != "stock" || st.BootAnim != "stock" || st.StageLinqRelay {
		t.Fatalf("unexpected defaults: theme=%q boot=%q relay=%v", st.UiTheme, st.BootAnim, st.StageLinqRelay)
	}
	if st.ThemeRev != 0 || st.BootPreviewSeq != 0 {
		t.Fatalf("expected zero initial revs, got themeRev=%d bootPreviewSeq=%d", st.ThemeRev, st.BootPreviewSeq)
	}
	if len(st.Presets) != len(uiThemes) {
		t.Fatalf("got %d presets, want %d", len(st.Presets), len(uiThemes))
	}
	for _, p := range st.Presets {
		if len(p.Swatches) < 4 {
			t.Errorf("preset %q missing swatches: %v", p.ID, p.Swatches)
		}
		if p.ID != "stock" && p.ID != "custom" {
			if len(p.Colors) == 0 {
				t.Errorf("built-in preset %q has no colors", p.ID)
			}
			if _, err := validateThemeColors(p.Colors); err != nil {
				t.Errorf("built-in preset %q failed color validation: %v", p.ID, err)
			}
		}
	}
	if len(st.BootPresets) != len(uiBootAnims) {
		t.Fatalf("got %d bootPresets, want %d", len(st.BootPresets), len(uiBootAnims))
	}
	if st.BootSplash.Present || st.BootSplash.URL != "/v1/enginex/theme/boot-splash" {
		t.Fatalf("unexpected bootSplash default: %+v", st.BootSplash)
	}
	if st.Wallpaper.Present || st.Wallpaper.URL != "/v1/enginex/theme/wallpaper" || st.Wallpaper.Opacity != defaultWallpaperOpacity {
		t.Fatalf("unexpected wallpaper default: %+v", st.Wallpaper)
	}
	if st.CustomTheme.Colors == nil {
		t.Fatalf("customTheme.colors must be non-nil map")
	}

	// 2. Non-loopback /v1/enginex/theme is rejected with 403.
	req := httptest.NewRequest(http.MethodGet, "/v1/enginex/theme", nil)
	req.RemoteAddr = "192.0.2.55:1234"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback /v1/enginex/theme: got %d, want 403", rec.Code)
	}

	// 3. Relayed (tunnel) /v1/enginex/theme is rejected with 403.
	req = httptest.NewRequest(http.MethodPost, "/v1/enginex/theme", strings.NewReader(`{"uiTheme":"cyber-booth"}`))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Cf-Connecting-Ip", "198.51.100.7")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tunnel /v1/enginex/theme: got %d, want 403", rec.Code)
	}

	// 4. Unauthenticated /api/theme is rejected with 401; Bearer token succeeds.
	req = httptest.NewRequest(http.MethodGet, "/api/theme", nil)
	req.RemoteAddr = "192.168.1.42:5000"
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/theme: got %d, want 401", rec.Code)
	}
	w = doAuthAPIReq(s, http.MethodGet, "/api/theme", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("authenticated /api/theme: got %d (%s)", w.Code, w.Body.String())
	}
}

func TestThemeSettingsPersistenceAndStageLinqRelaySync(t *testing.T) {
	s, uiDir := newThemeTestServer(t)

	// Set all three via /v1/enginex/ui query params.
	for _, theme := range uiThemes {
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/ui?uiTheme="+theme, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("POST uiTheme=%s: %d %s", theme, w.Code, w.Body.String())
		}
		var u uiSettings
		if err := json.Unmarshal(w.Body.Bytes(), &u); err != nil {
			t.Fatal(err)
		}
		if u.UiTheme != theme {
			t.Fatalf("uiTheme=%s, got %q", theme, u.UiTheme)
		}
	}
	for _, ba := range uiBootAnims {
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/ui?bootAnim="+ba, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("POST bootAnim=%s: %d %s", ba, w.Code, w.Body.String())
		}
		var u uiSettings
		if err := json.Unmarshal(w.Body.Bytes(), &u); err != nil {
			t.Fatal(err)
		}
		if u.BootAnim != ba {
			t.Fatalf("bootAnim=%s, got %q", ba, u.BootAnim)
		}
	}

	// Reject invalid values on /v1/enginex/ui.
	for _, q := range []string{"uiTheme=invalid", "bootAnim=bogus", "stageLinqRelay=maybe"} {
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/ui?"+q, nil, "")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d", q, w.Code)
		}
	}

	// Set via /v1/enginex/theme JSON (including legacy alias normalization) and verify settings.conf + atomic stageLinqRelayOn.
	w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme",
		strings.NewReader(`{"uiTheme":"cyber-booth","bootAnim":"vinyl","stageLinqRelay":true}`),
		"application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("POST /v1/enginex/theme: %d %s", w.Code, w.Body.String())
	}
	if !s.stageLinqRelayOn.Load() {
		t.Fatal("expected stageLinqRelayOn atomic to be true")
	}
	confBytes, err := os.ReadFile(filepath.Join(uiDir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(confBytes)
	for _, want := range []string{"ui_theme=cyber-booth\n", "boot_anim=vinyl\n", "stagelinq_relay=1\n"} {
		if !strings.Contains(conf, want) {
			t.Fatalf("settings.conf missing %q:\n%s", want, conf)
		}
	}

	// Rollback test: inject save error when turning stageLinqRelay off -> atomic must stay true!
	prevErrHook := writeSettingsErrForTest
	writeSettingsErrForTest = func(string) error { return errors.New("simulated disk full") }
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/ui?stageLinqRelay=0", nil, "")
	writeSettingsErrForTest = prevErrHook
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on simulated save error, got %d", w.Code)
	}
	if !s.stageLinqRelayOn.Load() {
		t.Fatal("stageLinqRelayOn was not rolled back on save error")
	}

	// Reload on a fresh server instance to verify full disk persistence.
	s2 := New(Config{AccessToken: "T2", UIDir: uiDir, StateDir: t.TempDir()}, nil)
	defer s2.Close()
	if !s2.stageLinqRelayOn.Load() {
		t.Fatal("fresh server did not sync stageLinqRelayOn from settings.conf")
	}
	w = doLocalReq(s2, http.MethodGet, "/v1/enginex/ui", nil, "")
	var reloaded uiSettings
	if err := json.Unmarshal(w.Body.Bytes(), &reloaded); err != nil {
		t.Fatal(err)
	}
	if reloaded.UiTheme != "cyber-booth" || reloaded.BootAnim != "vinyl" || !reloaded.StageLinqRelay {
		t.Fatalf("reloaded mismatch: %+v", reloaded)
	}

	// Reset to defaults -> keys omitted from settings.conf.
	w = doLocalReq(s2, http.MethodPost, "/v1/enginex/ui?uiTheme=stock&bootAnim=stock&stageLinqRelay=0", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("reset to defaults: %d %s", w.Code, w.Body.String())
	}
	if s2.stageLinqRelayOn.Load() {
		t.Fatal("expected stageLinqRelayOn false after disabling")
	}
	confBytes, _ = os.ReadFile(filepath.Join(uiDir, "settings.conf"))
	conf = string(confBytes)
	for _, omit := range []string{"ui_theme=", "boot_anim=", "stagelinq_relay="} {
		if strings.Contains(conf, omit) {
			t.Fatalf("settings.conf should omit default %q:\n%s", omit, conf)
		}
	}
}

func TestThemeCustomColorsValidationAndPersistence(t *testing.T) {
	s, uiDir := newThemeTestServer(t)

	// Invalid color token rejected.
	w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme",
		strings.NewReader(`{"colors":{"notAToken":"#112233"}}`), "application/json")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown color token: got %d, want 400", w.Code)
	}

	// Invalid hex formats rejected.
	for _, badHex := range []string{"#fff", "112233", "#12345", "#1234567", "#zzzzzz", "red", ""} {
		payload, _ := json.Marshal(map[string]any{"colors": map[string]string{"base01Color": badHex}})
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme", bytes.NewReader(payload), "application/json")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad hex %q: got %d, want 400", badHex, w.Code)
		}
	}

	// Invalid wallpaperOpacity rejected.
	for _, badOp := range []int{-1, 91, 200} {
		payload, _ := json.Marshal(map[string]any{"wallpaperOpacity": badOp})
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme", bytes.NewReader(payload), "application/json")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad opacity %d: got %d, want 400", badOp, w.Code)
		}
	}

	// Valid 6-digit + 8-digit hex colors, name, and opacity persisted atomically with mode 0644.
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme",
		strings.NewReader(`{
			"name": "Booth Gold",
			"uiTheme": "custom",
			"colors": {
				"base01Color": "#050608",
				"active01Color": "#FFB300",
				"surface01Color": "#0D1015CC",
				"deckCyanColor": "#00E5FF"
			},
			"wallpaperOpacity": 60
		}`), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("save valid custom colors: %d %s", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.ThemeRev != 1 {
		t.Fatalf("expected themeRev=1, got %d", st.ThemeRev)
	}
	if st.CustomTheme.Name != "Booth Gold" || st.CustomTheme.WallpaperOpacity != 60 {
		t.Fatalf("unexpected customTheme metadata: %+v", st.CustomTheme)
	}
	if st.CustomTheme.Colors["active01Color"] != "#ffb300" || st.CustomTheme.Colors["surface01Color"] != "#0d1015cc" {
		t.Fatalf("colors not normalized: %+v", st.CustomTheme.Colors)
	}

	// Check custom-theme.json permissions and content on disk.
	ctPath := filepath.Join(uiDir, customThemeFilename)
	fi, err := os.Stat(ctPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("custom-theme.json perm=%o, want 0644", fi.Mode().Perm())
	}

	// Verify /v1/enginex/ui exposes bumped themeRev.
	w = doLocalReq(s, http.MethodGet, "/v1/enginex/ui", nil, "")
	var ui uiSettings
	if err := json.Unmarshal(w.Body.Bytes(), &ui); err != nil {
		t.Fatal(err)
	}
	if ui.ThemeRev != 1 || ui.UiTheme != "custom" {
		t.Fatalf("/v1/enginex/ui mismatch: themeRev=%d uiTheme=%q", ui.ThemeRev, ui.UiTheme)
	}

	// Reset colors clears map and bumps themeRev.
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme", strings.NewReader(`{"resetColors":true}`), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("resetColors: %d %s", w.Code, w.Body.String())
	}
	var stReset themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stReset); err != nil {
		t.Fatal(err)
	}
	if len(stReset.CustomTheme.Colors) != 0 || stReset.ThemeRev != 2 {
		t.Fatalf("expected empty colors & themeRev=2, got %+v rev=%d", stReset.CustomTheme.Colors, stReset.ThemeRev)
	}
	// Also verify custom-theme.json on disk has empty colors map.
	ctBytes, err := os.ReadFile(ctPath)
	if err != nil {
		t.Fatal(err)
	}
	var diskReset customThemeFile
	if err := json.Unmarshal(ctBytes, &diskReset); err != nil {
		t.Fatal(err)
	}
	if len(diskReset.Colors) != 0 {
		t.Fatalf("custom-theme.json on disk still has colors: %+v", diskReset.Colors)
	}
}

// Changing the choice on the touchscreen uses /ui, not /theme. A cold
// start must pick it up before a local HTTP request can complete.
func TestThemeBootSplashDeckSelection(t *testing.T) {
	s, dir := newThemeTestServer(t)
	check := func(mode, file string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "boot-splash-config.qml"))
		if err != nil || !strings.Contains(string(b), "bootAnim: "+strconv.Quote(mode)) ||
			!strings.Contains(string(b), "customSplashFile: "+strconv.Quote(file)) {
			t.Fatalf("want mode=%q file=%q, got %q (%v)", mode, file, b, err)
		}
	}
	selectMode := func(mode string) {
		t.Helper()
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/ui?bootAnim="+mode, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("setting %s from deck: %d %s", mode, w.Code, w.Body.String())
		}
	}
	upload := func(data []byte) {
		t.Helper()
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(data), "application/octet-stream")
		if w.Code != http.StatusOK {
			t.Fatalf("splash upload: %d %s", w.Code, w.Body.String())
		}
	}
	for _, mode := range []string{"cyber", "minimal", "vinyl", "stock", "custom"} {
		selectMode(mode)
		check(mode, "")
	}
	upload(sampleGIF89a())
	check("custom", "boot-splash.gif")
	upload(sampleWebP()) // mode unchanged; the cached filename must follow
	check("custom", "boot-splash.webp")
	selectMode("minimal")
	check("minimal", "")
	selectMode("custom")
	check("custom", "boot-splash.webp")
	if w := doLocalReq(s, http.MethodDelete, "/v1/enginex/theme/boot-splash", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("delete: %d", w.Code)
	}
	check("stock", "")

	// The fallback in /run is temporary. Don't copy its settings to the
	// boot snapshot until a subsequent settings save succeeds on /data.
	runDir := t.TempDir()
	t.Setenv("ENGINEX_GUARD_RUN_DIR", runDir)
	if err := os.Remove(filepath.Join(dir, "settings.conf")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "settings.conf"), []byte("boot_anim=cyber\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.themeMu.Lock()
	s.writeBootSplashConfigQMLLocked()
	s.themeMu.Unlock()
	check("stock", "")
	if w := doLocalReq(s, http.MethodPost, "/v1/enginex/ui?uiTheme=stock", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("save after fallback: %d", w.Code)
	}
	check("cyber", "")
}

func TestThemeBootSplashRepairOnlyStaleSnapshot(t *testing.T) {
	for _, stale := range []bool{true, false} {
		dir := t.TempDir()
		cfg := Config{AccessToken: "THEME-1234", UIDir: dir, StateDir: t.TempDir()}
		put := func(name string, data []byte) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		snapshot := "boot-splash-config.qml"
		if stale {
			put(snapshot, []byte("import QtQml\nQtObject { readonly property string bootAnim: \"stock\" }\n"))
		}
		put("settings.conf", []byte("boot_anim=custom\n"))
		put("boot-splash.gif", sampleGIF89a())
		// An interrupted upgrade can leave a second file. Use the manifest.
		put("boot-splash.webp", sampleWebP())
		put(bootSplashMetaFilename, []byte("{\"file\":\"boot-splash.webp\"}\n"))
		first := New(cfg, nil)
		first.Close()
		path := filepath.Join(dir, snapshot)
		b, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(b), "bootAnim: \"custom\"") ||
			!strings.Contains(string(b), "customSplashFile: \"boot-splash.webp\"") {
			t.Fatalf("repair (stale=%v): %q (%v)", stale, b, err)
		}
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		second := New(cfg, nil)
		second.Close()
		after, err := os.Stat(path)
		if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			t.Fatalf("unchanged snapshot rewritten: %v", err)
		}
	}
}

func TestThemeBootSplashMagicBytesSwapManifestAndDelete(t *testing.T) {
	s, uiDir := newThemeTestServer(t)

	// 404 when no boot splash exists.
	if w := doLocalReq(s, http.MethodGet, "/v1/enginex/theme/boot-splash", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("GET absent boot-splash: got %d, want 404", w.Code)
	}

	// Reject invalid magic bytes (HTML, SVG, text, empty).
	for name, payload := range map[string][]byte{
		"html":  []byte("<html><script>alert(1)</script></html>"),
		"svg":   []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>"),
		"text":  []byte("hello world"),
		"empty": {},
	} {
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(payload), "application/octet-stream")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("boot-splash bad payload %s: got %d, want 400", name, w.Code)
		}
	}

	// Upload GIF89a via multipart/form-data.
	gifData := sampleGIF89a()
	mpBody, mpCT := makeMultipartUpload(t, "file", "intro.gif", gifData)
	w := doAuthAPIReq(s, http.MethodPost, "/api/theme/boot-splash", mpBody, mpCT)
	if w.Code != http.StatusOK {
		t.Fatalf("upload GIF89a: %d %s", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.BootSplash.Present || st.BootSplash.File != "boot-splash.gif" || st.BootSplash.MIME != "image/gif" || st.BootSplash.Size != int64(len(gifData)) {
		t.Fatalf("unexpected bootSplash status after GIF: %+v", st.BootSplash)
	}
	if st.BootAnim != "custom" {
		t.Fatalf("expected bootAnim switched to custom, got %q", st.BootAnim)
	}

	// Verify boot-splash.json manifest written accurately.
	metaBytes, err := os.ReadFile(filepath.Join(uiDir, bootSplashMetaFilename))
	if err != nil {
		t.Fatal(err)
	}
	var meta bootSplashManifest
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.File != "boot-splash.gif" || meta.MIME != "image/gif" || meta.Rev != st.ThemeRev {
		t.Fatalf("unexpected boot-splash.json: %+v", meta)
	}

	// Verify GET serves exact bytes and security headers.
	w = doLocalReq(s, http.MethodGet, "/v1/enginex/theme/boot-splash", nil, "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), gifData) {
		t.Fatalf("GET boot-splash GIF mismatch: code=%d len=%d", w.Code, w.Body.Len())
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/gif" {
		t.Fatalf("Content-Type=%q, want image/gif", ct)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing security headers: %v", w.Header())
	}

	// Replace with WebP (raw body) -> old .gif must be removed!
	webpData := sampleWebP()
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(webpData), "image/webp")
	if w.Code != http.StatusOK {
		t.Fatalf("upload WebP: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(uiDir, "boot-splash.gif")); !os.IsNotExist(err) {
		t.Fatal("old boot-splash.gif was not cleaned up on WebP replacement")
	}
	if _, err := os.Stat(filepath.Join(uiDir, "boot-splash.webp")); err != nil {
		t.Fatalf("boot-splash.webp missing: %v", err)
	}

	// Replace with PNG -> old .webp removed!
	pngData := samplePNG()
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(pngData), "image/png")
	if w.Code != http.StatusOK {
		t.Fatalf("upload PNG: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(uiDir, "boot-splash.webp")); !os.IsNotExist(err) {
		t.Fatal("old boot-splash.webp was not cleaned up on PNG replacement")
	}

	// Replace with JPEG -> old .png removed!
	jpgData := sampleJPEG()
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(jpgData), "image/jpeg")
	if w.Code != http.StatusOK {
		t.Fatalf("upload JPEG: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(uiDir, "boot-splash.png")); !os.IsNotExist(err) {
		t.Fatal("old boot-splash.png was not cleaned up on JPEG replacement")
	}
	w = doLocalReq(s, http.MethodGet, "/v1/enginex/theme/boot-splash", nil, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(w.Body.Bytes(), jpgData) {
		t.Fatalf("GET boot-splash JPEG mismatch: code=%d ct=%q", w.Code, w.Header().Get("Content-Type"))
	}

	// GIF87a also accepted.
	gif87 := sampleGIF87a()
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(gif87), "image/gif")
	if w.Code != http.StatusOK {
		t.Fatalf("upload GIF87a: %d %s", w.Code, w.Body.String())
	}

	// Oversize upload (> 12 MiB) rejected with 413 and does NOT overwrite existing file.
	oversize := make([]byte, bootSplashMaxBytes+1)
	copy(oversize, samplePNG())
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(oversize), "image/png")
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize boot-splash raw: got %d, want 413", w.Code)
	}
	mpBig, mpBigCT := makeMultipartUpload(t, "file", "huge.png", oversize)
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", mpBig, mpBigCT)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize boot-splash multipart: got %d, want 413", w.Code)
	}
	if _, err := os.Stat(filepath.Join(uiDir, "boot-splash.gif")); err != nil {
		t.Fatal("existing boot-splash.gif was harmed by failed oversize upload")
	}

	// DELETE removes file + manifest and resets bootAnim from custom -> stock.
	w = doLocalReq(s, http.MethodDelete, "/v1/enginex/theme/boot-splash", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE boot-splash: %d %s", w.Code, w.Body.String())
	}
	var stDel themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stDel); err != nil {
		t.Fatal(err)
	}
	if stDel.BootSplash.Present || stDel.BootAnim != "stock" {
		t.Fatalf("expected absent splash & stock bootAnim after DELETE, got %+v bootAnim=%q", stDel.BootSplash, stDel.BootAnim)
	}
	if _, err := os.Stat(filepath.Join(uiDir, bootSplashMetaFilename)); !os.IsNotExist(err) {
		t.Fatal("boot-splash.json still exists after DELETE")
	}
	if w := doLocalReq(s, http.MethodGet, "/v1/enginex/theme/boot-splash", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("GET after DELETE: got %d, want 404", w.Code)
	}
}

func TestThemeWallpaperValidationSwapAndDelete(t *testing.T) {
	s, uiDir := newThemeTestServer(t)

	// 404 when absent.
	if w := doLocalReq(s, http.MethodGet, "/v1/enginex/theme/wallpaper", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("GET absent wallpaper: got %d, want 404", w.Code)
	}

	// GIF is rejected for wallpaper (only PNG/JPEG/WebP allowed).
	w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme/wallpaper", bytes.NewReader(sampleGIF89a()), "image/gif")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("GIF wallpaper: got %d, want 400", w.Code)
	}

	// Oversize (> 8 MiB) rejected with 413.
	oversize := make([]byte, wallpaperMaxBytes+1)
	copy(oversize, sampleJPEG())
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/wallpaper", bytes.NewReader(oversize), "image/jpeg")
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize wallpaper: got %d, want 413", w.Code)
	}

	// Upload PNG wallpaper via multipart -> updates custom-theme.json wallpaperFile.
	pngData := samplePNG()
	mpBody, mpCT := makeMultipartUpload(t, "file", "bg.png", pngData)
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme/wallpaper", mpBody, mpCT)
	if w.Code != http.StatusOK {
		t.Fatalf("upload PNG wallpaper: %d %s", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Wallpaper.Present || st.Wallpaper.File != "wallpaper.png" || st.Wallpaper.MIME != "image/png" || st.CustomTheme.WallpaperFile != "wallpaper.png" {
		t.Fatalf("unexpected wallpaper status: wp=%+v ct=%+v", st.Wallpaper, st.CustomTheme)
	}

	// Replace with JPEG -> old .png removed & custom-theme.json updated!
	jpgData := sampleJPEG()
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/wallpaper", bytes.NewReader(jpgData), "image/jpeg")
	if w.Code != http.StatusOK {
		t.Fatalf("upload JPEG wallpaper: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(uiDir, "wallpaper.png")); !os.IsNotExist(err) {
		t.Fatal("old wallpaper.png was not cleaned up")
	}
	ctBytes, err := os.ReadFile(filepath.Join(uiDir, customThemeFilename))
	if err != nil {
		t.Fatal(err)
	}
	var diskCT customThemeFile
	if err := json.Unmarshal(ctBytes, &diskCT); err != nil {
		t.Fatal(err)
	}
	if diskCT.WallpaperFile != "wallpaper.jpg" {
		t.Fatalf("custom-theme.json wallpaperFile=%q, want wallpaper.jpg", diskCT.WallpaperFile)
	}

	// GET serves exact JPEG bytes and headers.
	w = doAuthAPIReq(s, http.MethodGet, "/api/theme/wallpaper", nil, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(w.Body.Bytes(), jpgData) {
		t.Fatalf("GET wallpaper mismatch: code=%d ct=%q", w.Code, w.Header().Get("Content-Type"))
	}

	// Replace with WebP -> works cleanly.
	webpData := sampleWebP()
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/wallpaper", bytes.NewReader(webpData), "image/webp")
	if w.Code != http.StatusOK {
		t.Fatalf("upload WebP wallpaper: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(uiDir, "wallpaper.jpg")); !os.IsNotExist(err) {
		t.Fatal("old wallpaper.jpg was not cleaned up")
	}

	// DELETE clears wallpaper file and custom-theme.json wallpaperFile.
	w = doLocalReq(s, http.MethodDelete, "/v1/enginex/theme/wallpaper", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE wallpaper: %d %s", w.Code, w.Body.String())
	}
	var stDel themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stDel); err != nil {
		t.Fatal(err)
	}
	if stDel.Wallpaper.Present || stDel.CustomTheme.WallpaperFile != "" {
		t.Fatalf("expected cleared wallpaper, got wp=%+v ct=%+v", stDel.Wallpaper, stDel.CustomTheme)
	}
	if w := doLocalReq(s, http.MethodGet, "/v1/enginex/theme/wallpaper", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("GET wallpaper after DELETE: got %d, want 404", w.Code)
	}
}

func TestThemeBootPreviewSeqAndConcurrency(t *testing.T) {
	s, _ := newThemeTestServer(t)

	w0 := doLocalReq(s, http.MethodGet, "/v1/enginex/ui", nil, "")
	digest0 := w0.Header().Get("X-UI-Digest")

	for want := int64(1); want <= 2; want++ {
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme/preview-boot", nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("preview-boot #%d: %d %s", want, w.Code, w.Body.String())
		}
		var out struct {
			OK             bool  `json:"ok"`
			BootPreviewSeq int64 `json:"bootPreviewSeq"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !out.OK || out.BootPreviewSeq != want {
			t.Fatalf("preview-boot #%d: got %+v", want, out)
		}
	}

	// Also works through /api/theme/preview-boot with Bearer auth.
	w := doAuthAPIReq(s, http.MethodPost, "/api/theme/preview-boot", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("/api/theme/preview-boot: %d %s", w.Code, w.Body.String())
	}

	w1 := doLocalReq(s, http.MethodGet, "/v1/enginex/ui", nil, "")
	if w1.Header().Get("X-UI-Digest") == digest0 {
		t.Fatal("expected X-UI-Digest to change after preview-boot")
	}
	var ui uiSettings
	if err := json.Unmarshal(w1.Body.Bytes(), &ui); err != nil {
		t.Fatal(err)
	}
	if ui.BootPreviewSeq != 3 {
		t.Fatalf("expected bootPreviewSeq=3 in /v1/enginex/ui, got %d", ui.BootPreviewSeq)
	}

	// Concurrent safety under -race.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if id%2 == 0 {
				_ = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/preview-boot", nil, "")
				_ = doLocalReq(s, http.MethodPost, "/v1/enginex/theme", strings.NewReader(`{"uiTheme":"club-oled","colors":{"active01Color":"#ffb300"}}`), "application/json")
			} else {
				_ = doLocalReq(s, http.MethodGet, "/v1/enginex/theme", nil, "")
				_ = doLocalReq(s, http.MethodGet, "/v1/enginex/ui", nil, "")
			}
		}(i)
	}
	wg.Wait()
}

func TestThemeQueryParamsDeletePreserveAndConsoleCards(t *testing.T) {
	s, _ := newThemeTestServer(t)

	// POST /v1/enginex/theme supports query params as well as JSON (and normalizes legacy aliases).
	w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme?uiTheme=emerald-pulse&bootAnim=cyber&stageLinqRelay=1", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("POST query params: %d %s", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.UiTheme != "aurora-nebula" || st.BootAnim != "cyber" || !st.StageLinqRelay {
		t.Fatalf("unexpected query-param state: %+v", st)
	}

	// Upload a splash (switches bootAnim to custom), switch back to cyber, then DELETE -> stays cyber!
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(samplePNG()), "image/png")
	if w.Code != http.StatusOK {
		t.Fatalf("upload PNG: %d %s", w.Code, w.Body.String())
	}
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme", strings.NewReader(`{"bootAnim":"cyber"}`), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("set cyber: %d %s", w.Code, w.Body.String())
	}
	w = doLocalReq(s, http.MethodDelete, "/v1/enginex/theme/boot-splash", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE boot-splash: %d %s", w.Code, w.Body.String())
	}
	var stAfter themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stAfter); err != nil {
		t.Fatal(err)
	}
	if stAfter.BootSplash.Present || stAfter.BootAnim != "cyber" {
		t.Fatalf("expected non-custom bootAnim preserved as cyber, got %q present=%v", stAfter.BootAnim, stAfter.BootSplash.Present)
	}

	// Verify embedded index.html ships both Theme Studio and StageLinQ/Network Diagnostics cards.
	pageBytes, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(pageBytes)
	for _, needle := range []string{
		`id="themeCard"`,
		`id="skinGrid"`,
		`id="themeSaveColors"`,
		`id="themeExportJson"`,
		`id="themeImportFile"`,
		`id="wpFile"`,
		`id="wpOpacity"`,
		`id="bootAnim"`,
		`id="bsFile"`,
		`id="bsPreviewDeckBtn"`,
		`id="openSkinEditorBtn"`,
		`href="/skin-editor"`,
		`id="netDiagCard"`,
		`id="netTcpPill"`,
		`id="netIfaces"`,
		`data-toggle="stageLinqRelay"`,
		`id="netSlPeers"`,
		`id="netPingBtn"`,
		`id="netOptBtn"`,
		`id="netRefreshBtn"`,
	} {
		if !strings.Contains(page, needle) {
			t.Errorf("index.html missing expected control %s", needle)
		}
	}
}

func TestWebSkinEditorRouteAndBootSplashConfigQML(t *testing.T) {
	s, uiDir := newThemeTestServer(t)

	// Unauthenticated GET /skin-editor returns login page, never the editor body.
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/skin-editor", nil))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "EngineX DreamSkin Studio") {
		t.Fatalf("unauthenticated /skin-editor leaked editor: code=%d", w.Code)
	}

	// Authenticated GET /skin-editor serves the DreamSkin Studio HTML.
	w = doAuthAPIReq(s, http.MethodGet, "/skin-editor", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("authenticated /skin-editor failed: code=%d ct=%q", w.Code, w.Header().Get("Content-Type"))
	}
	editorHTML := w.Body.String()
	for _, needle := range []string{
		`EngineX DreamSkin Studio`,
		`id="curatedGrid"`,
		`id="savedGrid"`,
		`id="screenWrap"`,
		`id="artDropZone"`,
		`id="rngGlassOpacity"`,
		`id="rngFocalX"`,
		`id="rngArtZoom"`,
		`id="btnApplyLive"`,
		`id="btnSaveLibrary"`,
		`id="btnExportZip"`,
		`base01Color`,
		`focus01Color`,
		`activeFauxOpacityColor`,
		`waveformRGBLowColor`,
		`/api/theme`,
		`/api/theme/skins`,
		`/api/theme/slot/`,
		`id="dockTabs"`,
		`id="sceneSlotGrid"`,
		`id="scrimStyleSeg"`,
		`id="boothTagInp"`,
		`id="deckRecipeStrip"`,
	} {
		if !strings.Contains(editorHTML, needle) {
			t.Errorf("skin_editor.html missing %q", needle)
		}
	}

	// Verify 50 verified EngineOS.UI.Style tokens are accepted (including new waveform/faux-opacity tokens).
	if len(allowedThemeColorKeys) != 50 {
		t.Fatalf("expected 50 verified EngineOS.UI.Style tokens, got %d", len(allowedThemeColorKeys))
	}
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme",
		strings.NewReader(`{"uiTheme":"custom","bootAnim":"vinyl","colors":{"activeFauxOpacityColor":"#002e40","waveformRGBLowColor":"#ff0055","focus01Color":"#b338280e","loopActiveColor":"#9ef5b841"},"focalX":35,"focalY":65,"wallpaperScale":125,"glassOpacity":48,"glassTint":"tinted"}`),
		"application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("POST new tokens + framing failed: %d %s", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.CustomTheme.FocalX != 35 || st.CustomTheme.FocalY != 65 || st.CustomTheme.WallpaperScale != 125 || st.CustomTheme.GlassOpacity != 48 || st.CustomTheme.GlassTint != "tinted" {
		t.Fatalf("framing/glass fields not persisted: %+v", st.CustomTheme)
	}
	if st.Wallpaper.FocalX != 35 || st.Wallpaper.FocalY != 65 || st.Wallpaper.Scale != 125 {
		t.Fatalf("wallpaper status missing framing fields: %+v", st.Wallpaper)
	}

	// Verify boot-splash-config.qml was atomically written for zero-warning 0ms cold boot in SplashScreen.qml.
	cfgBytes, err := os.ReadFile(filepath.Join(uiDir, "boot-splash-config.qml"))
	if err != nil {
		t.Fatalf("boot-splash-config.qml missing: %v", err)
	}
	cfgText := string(cfgBytes)
	if !strings.Contains(cfgText, `bootAnim: "vinyl"`) || !strings.Contains(cfgText, `customSplashFile: ""`) {
		t.Fatalf("unexpected boot-splash-config.qml: %s", cfgText)
	}

	// Upload custom boot splash GIF -> boot-splash-config.qml updates atomically to custom + boot-splash.gif.
	w = doLocalReq(s, http.MethodPost, "/v1/enginex/theme/boot-splash", bytes.NewReader(sampleGIF89a()), "image/gif")
	if w.Code != http.StatusOK {
		t.Fatalf("upload GIF failed: %d %s", w.Code, w.Body.String())
	}
	cfgBytes, err = os.ReadFile(filepath.Join(uiDir, "boot-splash-config.qml"))
	if err != nil {
		t.Fatalf("boot-splash-config.qml missing after upload: %v", err)
	}
	cfgText = string(cfgBytes)
	if !strings.Contains(cfgText, `bootAnim: "custom"`) || !strings.Contains(cfgText, `customSplashFile: "boot-splash.gif"`) {
		t.Fatalf("unexpected boot-splash-config.qml after GIF upload: %s", cfgText)
	}
}

func makeTestZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDreamSkinLibraryPresetArtAndZipPackSecurity(t *testing.T) {
	s, _ := newThemeTestServer(t)

	// 1. All 4 built-in DreamSkin preset artworks are embedded and served cleanly as JPEG.
	for _, id := range builtinPresetArtIDs {
		w := doAuthAPIReq(s, http.MethodGet, "/api/theme/preset-art/"+id, nil, "")
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatalf("preset art %s: code=%d ct=%q", id, w.Code, w.Header().Get("Content-Type"))
		}
		if ext, _, ok := detectImageFormat(w.Body.Bytes(), false); !ok || ext != "jpg" {
			t.Fatalf("preset art %s is not valid JPEG", id)
		}
	}
	if w := doAuthAPIReq(s, http.MethodGet, "/api/theme/preset-art/nonexistent", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("invalid preset art expected 404, got %d", w.Code)
	}

	// 2. Reject out-of-range framing / glass parameters.
	for _, bad := range []string{
		`{"focalX":101}`,
		`{"focalY":-1}`,
		`{"wallpaperScale":90}`,
		`{"wallpaperScale":200}`,
		`{"glassOpacity":10}`,
		`{"glassTint":"neon-invalid"}`,
		`{"presetArt":"../etc/passwd"}`,
	} {
		w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme", strings.NewReader(bad), "application/json")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d", bad, w.Code)
		}
	}

	// 3. Upload custom artwork -> save to DreamSkins library -> list -> fetch art -> export .zip -> delete -> re-import .zip with ?apply=1!
	jpg := sampleJPEG()
	w := doAuthAPIReq(s, http.MethodPost, "/api/theme/wallpaper", bytes.NewReader(jpg), "image/jpeg")
	if w.Code != http.StatusOK {
		t.Fatalf("upload wallpaper: %d %s", w.Code, w.Body.String())
	}
	saveBody := `{"name":"Midnight Cathedral","author":"Laoke","colors":{"base01Color":"#00000000","surface01Color":"#7c08090e","active01Color":"#f5b841"},"wallpaperOpacity":80,"focalX":40,"focalY":60,"wallpaperScale":115,"glassOpacity":48,"glassTint":"obsidian","apply":true}`
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme/skins", strings.NewReader(saveBody), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("save skin: %d %s", w.Code, w.Body.String())
	}
	var saveResp struct {
		OK     bool                `json:"ok"`
		SkinID string              `json:"skinId"`
		Theme  themeStatusResponse `json:"theme"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &saveResp); err != nil {
		t.Fatal(err)
	}
	if !saveResp.OK || saveResp.SkinID != "midnight-cathedral" || len(saveResp.Theme.SavedSkins) != 1 || !saveResp.Theme.SavedSkins[0].Active {
		t.Fatalf("unexpected save response: %+v", saveResp)
	}

	// Serve saved skin artwork
	w = doAuthAPIReq(s, http.MethodGet, "/api/theme/skins/midnight-cathedral/art", nil, "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), jpg) {
		t.Fatalf("GET saved skin art failed: code=%d len=%d", w.Code, w.Body.Len())
	}

	// Export saved skin as .dreamskin.zip
	w = doAuthAPIReq(s, http.MethodGet, "/api/theme/skins/midnight-cathedral/export", nil, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("export zip failed: code=%d ct=%q", w.Code, w.Header().Get("Content-Type"))
	}
	exportedZip := slices.Clone(w.Body.Bytes())

	// Delete saved skin -> library empty
	w = doAuthAPIReq(s, http.MethodDelete, "/api/theme/skins/midnight-cathedral", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete skin: %d %s", w.Code, w.Body.String())
	}
	var afterDel themeStatusResponse
	_ = json.Unmarshal(w.Body.Bytes(), &afterDel)
	if len(afterDel.SavedSkins) != 0 {
		t.Fatalf("expected 0 saved skins after delete, got %d", len(afterDel.SavedSkins))
	}

	// Re-import exported .dreamskin.zip with ?apply=1 -> restores skin + wallpaper + SHA-256 passes!
	mpBody, mpCT := makeMultipartUpload(t, "file", "midnight-cathedral.dreamskin.zip", exportedZip)
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme/skins/import?apply=1", mpBody, mpCT)
	if w.Code != http.StatusOK {
		t.Fatalf("import exported zip failed: %d %s", w.Code, w.Body.String())
	}
	var impResp struct {
		OK     bool                `json:"ok"`
		SkinID string              `json:"skinId"`
		Theme  themeStatusResponse `json:"theme"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &impResp); err != nil {
		t.Fatal(err)
	}
	if impResp.SkinID != "midnight-cathedral" || impResp.Theme.UiTheme != "custom" || !impResp.Theme.Wallpaper.Present || impResp.Theme.CustomTheme.FocalX != 40 {
		t.Fatalf("unexpected imported theme state: %+v", impResp)
	}

	// 4. DreamSkin .zip security rejections: zip-slip, SHA-256 tamper, bad image magic, bad token, missing theme.json
	cases := []struct {
		name string
		data []byte
	}{
		{"zip-slip", makeTestZip(t, map[string][]byte{"../evil.json": []byte(`{}`), "theme.json": []byte(`{"name":"x"}`)})},
		{"missing-theme", makeTestZip(t, map[string][]byte{"manifest.json": []byte(`{"format":"enginex-dreamskin-v1"}`)})},
		{"bad-image", makeTestZip(t, map[string][]byte{"theme.json": []byte(`{"name":"x"}`), "background.jpg": []byte("not-a-jpeg")})},
		{"bad-token", makeTestZip(t, map[string][]byte{"theme.json": []byte(`{"name":"x","colors":{"evilToken":"#ffffff"}}`)})},
		{"bad-sha256", makeTestZip(t, map[string][]byte{
			"manifest.json": []byte(`{"format":"enginex-dreamskin-v1","id":"tampered","themeSha256":"0000000000000000000000000000000000000000000000000000000000000000"}`),
			"theme.json":    []byte(`{"name":"Tampered"}`),
		})},
	}
	for _, tc := range cases {
		w := doAuthAPIReq(s, http.MethodPost, "/api/theme/skins/import", bytes.NewReader(tc.data), "application/zip")
		if w.Code != http.StatusBadRequest {
			t.Errorf("security case %s: expected 400, got %d (%s)", tc.name, w.Code, w.Body.String())
		}
	}
}

func encodeTestPNG(t *testing.T, w, h int, fn func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, fn(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAutoDualColorPaletteAndWCAGGuard(t *testing.T) {
	s, _ := newThemeTestServer(t)

	// 1. Bright-sky dual-color sunset artwork (bright golden-white sky top 35%, vibrant sakura pink + sunset gold + electric cyan below).
	brightSunsetPNG := encodeTestPNG(t, 160, 100, func(x, y int) color.RGBA {
		if y < 35 {
			return color.RGBA{252, 248, 232, 255} // Very bright sunset sky (L > 0.92)
		}
		if x < 65 {
			return color.RGBA{242, 102, 166, 255} // Sakura pink
		}
		if x < 120 {
			return color.RGBA{252, 206, 54, 255} // Sunset gold
		}
		return color.RGBA{46, 178, 248, 255} // Electric cyan-blue
	})

	mpBody, mpCT := makeMultipartUpload(t, "file", "sunset-bocchi.png", brightSunsetPNG)
	w := doAuthAPIReq(s, http.MethodPost, "/api/theme/wallpaper?apply=1", mpBody, mpCT)
	if w.Code != http.StatusOK {
		t.Fatalf("upload bright sunset wallpaper: %d %s", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.UiTheme != "custom" {
		t.Fatalf("expected uiTheme=custom with ?apply=1, got %q", st.UiTheme)
	}
	if st.ExtractedPalette == nil {
		t.Fatal("expected ExtractedPalette in wallpaper upload response")
	}
	p := st.ExtractedPalette
	if p.TopLuminance < 0.80 {
		t.Fatalf("expected bright topLum >= 0.80, got %.2f", p.TopLuminance)
	}
	if !p.AutoAdjustedGlass || st.CustomTheme.GlassOpacity < 58 {
		t.Fatalf("expected adaptive glass boost for bright sky, got auto=%v glass=%d", p.AutoAdjustedGlass, st.CustomTheme.GlassOpacity)
	}
	if p.ContrastText < 7.0 || p.ContrastMuted < 4.8 || p.ContrastAccent1 < 4.5 || p.ContrastAccent2 < 4.5 {
		t.Fatalf("WCAG contrast below floor: %+v", p)
	}
	if p.InverseContrast1 < 6.0 {
		t.Fatalf("inverse ink contrast too low: %.2f (accent1=%s ink=%s)", p.InverseContrast1, p.Accent1, p.Accent1InverseInk)
	}
	if st.CustomTheme.Colors["fontInverted02Color"] != p.Accent1InverseInk || st.CustomTheme.Colors["activePadFontColor"] != p.Accent1InverseInk {
		t.Fatalf("inverse ink mismatch between palette and custom colors: palette=%s fontInv=%s pad=%s",
			p.Accent1InverseInk, st.CustomTheme.Colors["fontInverted02Color"], st.CustomTheme.Colors["activePadFontColor"])
	}
	a1RGB, _, ok1 := parseHexRGB(p.Accent1)
	a2RGB, _, ok2 := parseHexRGB(p.Accent2)
	if !ok1 || !ok2 {
		t.Fatalf("invalid extracted hexes: %q %q", p.Accent1, p.Accent2)
	}
	h1, _, _ := rgbToHSV(a1RGB)
	h2, _, _ := rgbToHSV(a2RGB)
	if hueDistDeg(h1, h2) < 28.0 {
		t.Fatalf("expected dual-color hue separation >= 28 deg, got %.1f deg (%s vs %s)", hueDistDeg(h1, h2), p.Accent1, p.Accent2)
	}
	if st.CustomTheme.Colors["active01Color"] != p.Accent1 || st.CustomTheme.Colors["stemsEnabledColor"] != p.Accent2 {
		t.Fatalf("expected active01=%s stemsEnabled=%s, got active01=%s stems=%s",
			p.Accent1, p.Accent2, st.CustomTheme.Colors["active01Color"], st.CustomTheme.Colors["stemsEnabledColor"])
	}
	f2RGB, _, okF2 := parseHexRGB(st.CustomTheme.Colors["focus02Color"])
	fTextRGB, _, okFT := parseHexRGB(st.CustomTheme.Colors["font02Color"])
	if !okF2 || !okFT {
		t.Fatalf("invalid focus02/font02 hex: %q %q", st.CustomTheme.Colors["focus02Color"], st.CustomTheme.Colors["font02Color"])
	}
	fh2, _, _ := rgbToHSV(f2RGB)
	if fh2 >= 42.0 && fh2 <= 98.0 {
		t.Fatalf("focus02Color %s fell into muddy olive-yellow band (hue=%.1f°)", st.CustomTheme.Colors["focus02Color"], fh2)
	}
	if crF2 := wcagContrast(fTextRGB, f2RGB); crF2 < 7.0 {
		t.Fatalf("focus02Color %s vs font02Color %s contrast %.2f < 7.0", st.CustomTheme.Colors["focus02Color"], st.CustomTheme.Colors["font02Color"], crF2)
	}

	// 2. Re-extract via POST /api/theme/auto-palette with tinted glass mode -> succeeds and persists!
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme/auto-palette", strings.NewReader(`{"glassTint":"tinted","apply":true}`), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/theme/auto-palette tinted: %d %s", w.Code, w.Body.String())
	}
	var stTinted themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stTinted); err != nil {
		t.Fatal(err)
	}
	if stTinted.CustomTheme.GlassTint != "tinted" || stTinted.ExtractedPalette == nil || stTinted.ExtractedPalette.ContrastText < 7.0 {
		t.Fatalf("unexpected tinted auto-palette result: tint=%q pal=%+v", stTinted.CustomTheme.GlassTint, stTinted.ExtractedPalette)
	}

	// Invalid glassTint rejected with 400.
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme/auto-palette", strings.NewReader(`{"glassTint":"rainbow"}`), "application/json")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid glassTint, got %d", w.Code)
	}

	// 3. Dark deep-indigo monochrome wallpaper -> lifts accent brightness & synthesizes split secondary accent.
	darkIndigoPNG := encodeTestPNG(t, 120, 80, func(x, y int) color.RGBA {
		return color.RGBA{26, 20, 88, 255}
	})
	an, ok := extractWallpaperDualPalette(darkIndigoPNG)
	if !ok {
		t.Fatal("expected dark indigo PNG decode to succeed")
	}
	cols, _, _, palDark := synthesizeDualToneDreamSkin(an, "obsidian", 50, 76, true)
	if palDark.ContrastAccent1 < 4.5 || palDark.ContrastAccent2 < 4.5 || palDark.ContrastText < 7.0 {
		t.Fatalf("dark indigo WCAG guard failed: %+v", palDark)
	}
	if palDark.Accent1InverseInk != "#090b12" && palDark.Accent1InverseInk != "#ffffff" {
		t.Fatalf("unexpected inverse ink %q", palDark.Accent1InverseInk)
	}
	if cols["base01Color"] != "#00000000" {
		t.Fatalf("expected transparent DreamSkin base01Color, got %q", cols["base01Color"])
	}

	// 4. autoPalette=0 preserves previously set custom colors on wallpaper upload.
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme", strings.NewReader(`{"colors":{"active01Color":"#12ff88"}}`), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("set custom active01Color: %d", w.Code)
	}
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme/wallpaper?autoPalette=0", bytes.NewReader(darkIndigoPNG), "image/png")
	if w.Code != http.StatusOK {
		t.Fatalf("upload wallpaper autoPalette=0: %d %s", w.Code, w.Body.String())
	}
	var stKeep themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stKeep); err != nil {
		t.Fatal(err)
	}
	if stKeep.CustomTheme.Colors["active01Color"] != "#12ff88" {
		t.Fatalf("autoPalette=0 overwrote active01Color: got %q, want #12ff88", stKeep.CustomTheme.Colors["active01Color"])
	}
}

func TestDreamSkinDIYMultiSceneSlotsAndZipV2(t *testing.T) {
	s, _ := newThemeTestServer(t)

	mainJPG := sampleJPEG()
	browserJPG := sampleJPEG()
	controlPNG := encodeTestPNG(t, 24, 16, func(x, y int) color.RGBA {
		return color.RGBA{24, 48, 120, 255}
	})
	badgePNG := encodeTestPNG(t, 32, 32, func(x, y int) color.RGBA {
		if x > 6 && x < 26 && y > 6 && y < 26 {
			return color.RGBA{252, 168, 135, 220}
		}
		return color.RGBA{0, 0, 0, 0}
	})

	// 1. Invalid slot name and invalid badge format (JPEG) must return 400.
	if w := doAuthAPIReq(s, http.MethodPost, "/api/theme/slot/unknown", bytes.NewReader(browserJPG), "image/jpeg"); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid slot, got %d", w.Code)
	}
	if w := doAuthAPIReq(s, http.MethodPost, "/api/theme/slot/badge", bytes.NewReader(browserJPG), "image/jpeg"); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for JPEG badge upload, got %d (%s)", w.Code, w.Body.String())
	}

	// 2. Upload main wallpaper + all 3 DIY slots (browser, control, badge).
	if w := doAuthAPIReq(s, http.MethodPost, "/api/theme/wallpaper?autoPalette=0", bytes.NewReader(mainJPG), "image/jpeg"); w.Code != http.StatusOK {
		t.Fatalf("upload main wallpaper: %d %s", w.Code, w.Body.String())
	}
	if w := doAuthAPIReq(s, http.MethodPost, "/api/theme/slot/browser", bytes.NewReader(browserJPG), "image/jpeg"); w.Code != http.StatusOK {
		t.Fatalf("upload browser slot: %d %s", w.Code, w.Body.String())
	}
	if w := doAuthAPIReq(s, http.MethodPost, "/api/theme/slot/control", bytes.NewReader(controlPNG), "image/png"); w.Code != http.StatusOK {
		t.Fatalf("upload control slot: %d %s", w.Code, w.Body.String())
	}
	w := doAuthAPIReq(s, http.MethodPost, "/api/theme/slot/badge?apply=1", bytes.NewReader(badgePNG), "image/png")
	if w.Code != http.StatusOK {
		t.Fatalf("upload badge slot: %d %s", w.Code, w.Body.String())
	}
	var st themeStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Slots["browser"].Present || !st.Slots["control"].Present || !st.Slots["badge"].Present {
		t.Fatalf("expected all 3 DIY slots present, got %+v", st.Slots)
	}
	// Verify local QML route serves the badge PNG bytes directly.
	w = doLocalReq(s, http.MethodGet, "/v1/enginex/theme/slot/badge", nil, "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), badgePNG) {
		t.Fatalf("GET /v1/enginex/theme/slot/badge failed: code=%d len=%d", w.Code, w.Body.Len())
	}

	// 3. Reject out-of-range DIY parameters with HTTP 400.
	for _, bad := range []string{
		`{"scrimStyle":"matrix"}`,
		`{"vignetteStrength":105}`,
		`{"ambientGlow":-5}`,
		`{"glassBorderGlow":120}`,
		`{"badgeX":101}`,
		`{"badgeY":-1}`,
		`{"badgeScale":15}`,
		`{"badgeOpacity":5}`,
		`{"boothTagPos":"middle"}`,
	} {
		if w := doLocalReq(s, http.MethodPost, "/v1/enginex/theme", strings.NewReader(bad), "application/json"); w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d", bad, w.Code)
		}
	}

	// 4. Persist all DIY 2.0 parameters via POST /api/theme.
	diyBody := `{"uiTheme":"custom","name":"Kessoku Stage DIY","author":"Laoke","scrimStyle":"duotone","vignetteStrength":28,"ambientGlow":35,"glassBorderGlow":85,"badgeX":14,"badgeY":76,"badgeScale":130,"badgeOpacity":92,"boothTag":"结束乐队 · PRIME 4+","boothTagPos":"bottom-left"}`
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme", strings.NewReader(diyBody), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("POST DIY fields failed: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	ct := st.CustomTheme
	if ct.ScrimStyle != "duotone" || ct.VignetteStrength != 28 || ct.AmbientGlow != 35 || ct.GlassBorderGlow != 85 ||
		ct.BadgeX != 14 || ct.BadgeY != 76 || ct.BadgeScale != 130 || ct.BadgeOpacity != 92 ||
		ct.BoothTag != "结束乐队 · PRIME 4+" || ct.BoothTagPos != "bottom-left" {
		t.Fatalf("DIY fields not persisted accurately: %+v", ct)
	}

	// 5. Save to library -> verify saved skin slot URLs + export enginex-dreamskin-v2 ZIP.
	saveReq := `{"name":"Kessoku Stage DIY","author":"Laoke","colors":{"base01Color":"#00000000","surface01Color":"#99090b12","active01Color":"#fca887","stemsEnabledColor":"#eedc13"},"wallpaperOpacity":70,"glassOpacity":60,"glassTint":"obsidian","scrimStyle":"duotone","vignetteStrength":28,"ambientGlow":35,"glassBorderGlow":85,"badgeX":14,"badgeY":76,"badgeScale":130,"badgeOpacity":92,"boothTag":"结束乐队 · PRIME 4+","boothTagPos":"bottom-left","useCurrentArt":true,"apply":true}`
	w = doAuthAPIReq(s, http.MethodPost, "/api/theme/skins", strings.NewReader(saveReq), "application/json")
	if w.Code != http.StatusOK {
		t.Fatalf("save DIY skin failed: %d %s", w.Code, w.Body.String())
	}
	var saveResp struct {
		OK     bool                `json:"ok"`
		SkinID string              `json:"skinId"`
		Theme  themeStatusResponse `json:"theme"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &saveResp); err != nil {
		t.Fatal(err)
	}
	if saveResp.SkinID != "kessoku-stage-diy" || len(saveResp.Theme.SavedSkins) != 1 {
		t.Fatalf("unexpected saved DIY skin: %+v", saveResp)
	}
	savedEntry := saveResp.Theme.SavedSkins[0]
	for _, slot := range []string{"browser", "control", "badge"} {
		if savedEntry.SlotURLs[slot] == "" {
			t.Fatalf("saved skin missing slotUrl for %s: %+v", slot, savedEntry.SlotURLs)
		}
		gw := doAuthAPIReq(s, http.MethodGet, savedEntry.SlotURLs[slot], nil, "")
		if gw.Code != http.StatusOK || gw.Body.Len() == 0 {
			t.Fatalf("GET saved skin slot %s failed: code=%d", slot, gw.Code)
		}
	}

	w = doAuthAPIReq(s, http.MethodGet, "/api/theme/skins/kessoku-stage-diy/export", nil, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("export v2 zip failed: %d ct=%q", w.Code, w.Header().Get("Content-Type"))
	}
	zipBytes := slices.Clone(w.Body.Bytes())
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("open exported v2 zip: %v", err)
	}
	zipNames := map[string]bool{}
	var manifest savedSkinManifest
	for _, f := range zr.File {
		zipNames[f.Name] = true
		if f.Name == "manifest.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			_ = json.NewDecoder(rc).Decode(&manifest)
			_ = rc.Close()
		}
	}
	if manifest.Format != dreamSkinFormatV2 {
		t.Fatalf("expected v2 manifest format %q, got %q", dreamSkinFormatV2, manifest.Format)
	}
	for _, wantFile := range []string{"manifest.json", "theme.json", "background.jpg", "browser-bg.jpg", "control-bg.png", "badge.png"} {
		if !zipNames[wantFile] {
			t.Fatalf("exported v2 zip missing %q (have: %v)", wantFile, zipNames)
		}
	}
	if len(manifest.SlotSHA256) != 3 {
		t.Fatalf("expected 3 slot SHA-256 digests in v2 manifest, got %+v", manifest.SlotSHA256)
	}

	// 6. Import v2 ZIP into a brand-new server with ?apply=1 -> verify all 3 slots & DIY fields round-trip cleanly!
	s2, _ := newThemeTestServer(t)
	mpBody, mpCT := makeMultipartUpload(t, "file", "kessoku-stage-diy.dreamskin.zip", zipBytes)
	w = doAuthAPIReq(s2, http.MethodPost, "/api/theme/skins/import?apply=1", mpBody, mpCT)
	if w.Code != http.StatusOK {
		t.Fatalf("import v2 zip into fresh server failed: %d %s", w.Code, w.Body.String())
	}
	var impResp struct {
		OK     bool                `json:"ok"`
		SkinID string              `json:"skinId"`
		Theme  themeStatusResponse `json:"theme"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &impResp); err != nil {
		t.Fatal(err)
	}
	if impResp.Theme.CustomTheme.ScrimStyle != "duotone" ||
		impResp.Theme.CustomTheme.BoothTag != "结束乐队 · PRIME 4+" ||
		impResp.Theme.CustomTheme.BadgeScale != 130 ||
		!impResp.Theme.Slots["browser"].Present ||
		!impResp.Theme.Slots["control"].Present ||
		!impResp.Theme.Slots["badge"].Present {
		t.Fatalf("v2 zip import did not restore DIY slots/fields: ct=%+v slots=%+v", impResp.Theme.CustomTheme, impResp.Theme.Slots)
	}

	// 7. Tampered slot SHA-256 must be rejected with HTTP 400.
	badSlotZip := makeTestZip(t, map[string][]byte{
		"manifest.json": []byte(`{"format":"enginex-dreamskin-v2","id":"tamper-slot","slotFiles":{"badge":"badge.png"},"slotSha256":{"badge":"0000000000000000000000000000000000000000000000000000000000000000"}}`),
		"theme.json":    []byte(`{"name":"Tamper Slot"}`),
		"badge.png":     badgePNG,
	})
	if w := doAuthAPIReq(s2, http.MethodPost, "/api/theme/skins/import", bytes.NewReader(badSlotZip), "application/zip"); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for tampered slot SHA-256, got %d (%s)", w.Code, w.Body.String())
	}

	// 8. Delete slot clears file & status cleanly.
	w = doAuthAPIReq(s2, http.MethodDelete, "/api/theme/slot/badge", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE badge slot failed: %d", w.Code)
	}
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if st.Slots["badge"].Present {
		t.Fatalf("expected badge slot cleared after DELETE")
	}
}

func TestThemeWallpaperCanonicalBaselineAndEmbeddedPresets(t *testing.T) {
	s, _ := newThemeTestServer(t)

	for _, ep := range []struct {
		name string
		do   func() *httptest.ResponseRecorder
	}{
		{"local", func() *httptest.ResponseRecorder { return doLocalReq(s, http.MethodGet, "/v1/enginex/theme", nil, "") }},
		{"api", func() *httptest.ResponseRecorder { return doAuthAPIReq(s, http.MethodGet, "/api/theme", nil, "") }},
	} {
		w := ep.do()
		if w.Code != http.StatusOK {
			t.Fatalf("%s GET theme: %d %s", ep.name, w.Code, w.Body.String())
		}
		var st themeStatusResponse
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatalf("%s decode: %v", ep.name, err)
		}
		if st.WallpaperBaseline.Width != 1280 || st.WallpaperBaseline.Height != 800 || st.WallpaperBaseline.Aspect != "16:10" {
			t.Fatalf("%s wallpaperBaseline mismatch: got %+v, want 1280x800 16:10", ep.name, st.WallpaperBaseline)
		}
	}

	// All 4 embedded DreamSkin presets must decode to exact 1280x800 JPEG (zero black bars on PRIME 4+ 16:10 display).
	if len(builtinPresetArtIDs) != 4 {
		t.Fatalf("expected 4 built-in preset artworks, got %d", len(builtinPresetArtIDs))
	}
	for _, id := range builtinPresetArtIDs {
		w := doLocalReq(s, http.MethodGet, "/v1/enginex/theme/preset-art/"+id, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET preset-art/%s: got %d", id, w.Code)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
		if err != nil {
			t.Fatalf("DecodeConfig preset-art/%s: %v", id, err)
		}
		if format != "jpeg" || cfg.Width != 1280 || cfg.Height != 800 {
			t.Fatalf("preset-art/%s dimensions=%dx%d format=%q, want 1280x800 jpeg", id, cfg.Width, cfg.Height, format)
		}
	}
}

func TestThemeWatchInstantWakeupTimeoutAndAuth(t *testing.T) {
	s, _ := newThemeTestServer(t)

	// 1. Non-loopback /v1/enginex/theme/watch rejected with 403; unauthenticated /api/theme/watch rejected with 401.
	reqLAN := httptest.NewRequest(http.MethodGet, "/v1/enginex/theme/watch", nil)
	reqLAN.RemoteAddr = "192.168.1.50:5555"
	recLAN := httptest.NewRecorder()
	s.ServeHTTP(recLAN, reqLAN)
	if recLAN.Code != http.StatusForbidden {
		t.Fatalf("LAN /v1/enginex/theme/watch: got %d, want 403", recLAN.Code)
	}
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/theme/watch", nil)
	reqUnauth.RemoteAddr = "192.168.1.50:5555"
	recUnauth := httptest.NewRecorder()
	s.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth /api/theme/watch: got %d, want 401", recUnauth.Code)
	}

	// 2. Initial handshake without filter params returns immediately with current snapshot.
	t0 := time.Now()
	w := doLocalReq(s, http.MethodGet, "/v1/enginex/theme/watch", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("initial /watch: %d %s", w.Code, w.Body.String())
	}
	if time.Since(t0) > 500*time.Millisecond {
		t.Fatalf("initial /watch should return immediately, took %v", time.Since(t0))
	}
	var ev themeWatchEvent
	if err := json.Unmarshal(w.Body.Bytes(), &ev); err != nil {
		t.Fatalf("decode initial /watch: %v", err)
	}
	if ev.Changed || ev.ThemeRev != 0 || ev.BootPreviewSeq != 0 || ev.UiTheme != "stock" || ev.BootAnim != "stock" {
		t.Fatalf("unexpected initial watch snapshot: %+v", ev)
	}

	// 3. Long-poll timeout returns changed=false cleanly after timeoutMs.
	tTimeout := time.Now()
	w = doLocalReq(s, http.MethodGet, "/v1/enginex/theme/watch?themeRev=0&bootPreviewSeq=0&uiTheme=stock&bootAnim=stock&timeoutMs=120", nil, "")
	elapsed := time.Since(tTimeout)
	if w.Code != http.StatusOK {
		t.Fatalf("timeout /watch: %d %s", w.Code, w.Body.String())
	}
	if elapsed < 90*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("timeout /watch duration out of bounds: %v", elapsed)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ev); err != nil {
		t.Fatalf("decode timeout /watch: %v", err)
	}
	if ev.Changed {
		t.Fatalf("expected changed=false on quiet timeout, got %+v", ev)
	}

	// 4. Concurrent skin switch wakes a blocked /watch caller instantaneously (<500ms vs 5000ms timeout).
	type watchResult struct {
		code int
		body []byte
		dur  time.Duration
	}
	startWatch := func(query string) <-chan watchResult {
		ch := make(chan watchResult, 1)
		go func() {
			start := time.Now()
			rec := doLocalReq(s, http.MethodGet, "/v1/enginex/theme/watch?"+query, nil, "")
			ch <- watchResult{code: rec.Code, body: slices.Clone(rec.Body.Bytes()), dur: time.Since(start)}
		}()
		return ch
	}

	resCh := startWatch("themeRev=0&bootPreviewSeq=0&uiTheme=stock&bootAnim=stock&timeoutMs=5000")
	time.Sleep(35 * time.Millisecond)
	if pw := doAuthAPIReq(s, http.MethodPost, "/api/theme", strings.NewReader(`{"uiTheme":"cyber-booth"}`), "application/json"); pw.Code != http.StatusOK {
		t.Fatalf("POST /api/theme cyber-booth: %d %s", pw.Code, pw.Body.String())
	}
	res := <-resCh
	if res.code != http.StatusOK {
		t.Fatalf("skin wakeup /watch: %d %s", res.code, string(res.body))
	}
	if res.dur >= 2*time.Second {
		t.Fatalf("skin wakeup took too long (%v), missed broadcast", res.dur)
	}
	if err := json.Unmarshal(res.body, &ev); err != nil {
		t.Fatalf("decode skin wakeup: %v", err)
	}
	if !ev.Changed || ev.UiTheme != "cyber-booth" || ev.ThemeRev < 1 {
		t.Fatalf("unexpected skin wakeup event: %+v", ev)
	}

	// 5. Concurrent boot preview wakes a blocked /watch caller instantaneously (<500ms).
	q2 := fmt.Sprintf("themeRev=%d&bootPreviewSeq=%d&uiTheme=%s&bootAnim=%s&timeoutMs=5000",
		ev.ThemeRev, ev.BootPreviewSeq, ev.UiTheme, ev.BootAnim)
	resCh2 := startWatch(q2)
	time.Sleep(35 * time.Millisecond)
	if pw := doAuthAPIReq(s, http.MethodPost, "/api/theme/preview-boot", nil, ""); pw.Code != http.StatusOK {
		t.Fatalf("POST /api/theme/preview-boot: %d %s", pw.Code, pw.Body.String())
	}
	res2 := <-resCh2
	if res2.code != http.StatusOK {
		t.Fatalf("preview wakeup /watch: %d %s", res2.code, string(res2.body))
	}
	if res2.dur >= 2*time.Second {
		t.Fatalf("preview wakeup took too long (%v), missed broadcast", res2.dur)
	}
	var ev2 themeWatchEvent
	if err := json.Unmarshal(res2.body, &ev2); err != nil {
		t.Fatalf("decode preview wakeup: %v", err)
	}
	if !ev2.Changed || ev2.BootPreviewSeq != 1 {
		t.Fatalf("unexpected preview wakeup event: %+v", ev2)
	}

	// 6. Client context cancellation exits cleanly without waiting for timeout.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		q3 := fmt.Sprintf("themeRev=%d&bootPreviewSeq=%d&uiTheme=%s&bootAnim=%s&timeoutMs=5000",
			ev2.ThemeRev, ev2.BootPreviewSeq, ev2.UiTheme, ev2.BootAnim)
		req := httptest.NewRequest(http.MethodGet, "/v1/enginex/theme/watch?"+q3, nil).WithContext(ctx)
		req.RemoteAddr = "127.0.0.1:41234"
		s.ServeHTTP(httptest.NewRecorder(), req)
	}()
	time.Sleep(25 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("/watch did not exit promptly on context cancel")
	}
}

func TestThemeCropperUIAndZeroInnerHTML(t *testing.T) {
	stripComments := func(src string) string {
		reBlock := regexp.MustCompile(`(?s)/\*.*?\*/|<!--.*?-->`)
		src = reBlock.ReplaceAllString(src, "")
		reLine := regexp.MustCompile(`(?m)^\s*//.*$`)
		return reLine.ReplaceAllString(src, "")
	}

	studioBytes, err := assets.ReadFile("skin_editor.html")
	if err != nil {
		t.Fatal(err)
	}
	studio := string(studioBytes)
	for _, needle := range []string{
		`id="cropModal"`,
		`id="ccSubSwitch"`,
		`id="baselineChip"`,
		`1280×800`,
		`16:10`,
		`Color FX`,
	} {
		if !strings.Contains(studio, needle) {
			t.Errorf("skin_editor.html missing %q", needle)
		}
	}

	indexBytes, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	indexHTML := string(indexBytes)
	for _, needle := range []string{
		`id="wpCropModal"`,
		`id="wpCropCanvas"`,
		`1280×800`,
		`aspect-ratio:16/10`,
	} {
		if !strings.Contains(indexHTML, needle) {
			t.Errorf("index.html missing %q", needle)
		}
	}

	for name, content := range map[string]string{
		"skin_editor.html": studio,
		"index.html":       indexHTML,
	} {
		clean := stripComments(content)
		for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML"} {
			if strings.Contains(clean, banned) {
				t.Errorf("%s contains forbidden DOM injection sink %q in executable code", name, banned)
			}
		}
	}
}
