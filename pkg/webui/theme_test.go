package webui

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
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
