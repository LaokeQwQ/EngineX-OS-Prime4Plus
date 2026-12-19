package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func buildRawPNG(t *testing.T, w, h uint32, includeIDAT bool, idatPayload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.Write(pngSignature[:])

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB
	writeChunk := func(typ string, payload []byte) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
		buf.Write(lenBuf[:])
		buf.WriteString(typ)
		buf.Write(payload)
		var crcBuf [4]byte
		sum := crc32.ChecksumIEEE(append([]byte(typ), payload...))
		binary.BigEndian.PutUint32(crcBuf[:], sum)
		buf.Write(crcBuf[:])
	}
	writeChunk("IHDR", ihdr[:])
	if includeIDAT {
		writeChunk("IDAT", idatPayload)
	}
	writeChunk("IEND", nil)
	return buf.Bytes()
}

func makeRawIHDRPNG(t *testing.T, w, h uint32) []byte {
	t.Helper()
	return buildRawPNG(t, w, h, false, nil)
}

func makeRawIHDRWithIDATPNG(t *testing.T, w, h uint32, idatPayload []byte) []byte {
	t.Helper()
	return buildRawPNG(t, w, h, true, idatPayload)
}

func setupTestEnv(t *testing.T, langs []string) (config, *manager, map[string][]byte) {
	t.Helper()
	root := t.TempDir()
	packsDir := filepath.Join(root, "packs")
	stateBase := filepath.Join(root, "state")
	if err := os.MkdirAll(packsDir, 0755); err != nil {
		t.Fatal(err)
	}
	stocks := make(map[string][]byte)
	for i, lang := range langs {
		imgDir := filepath.Join(packsDir, lang, "Skins", "Embedded", "img")
		if err := os.MkdirAll(imgDir, 0755); err != nil {
			t.Fatal(err)
		}
		stock := makeTestPNG(t, 4, 4, color.RGBA{R: uint8(10 + i*30), G: 20, B: 30, A: 255})
		stocks[lang] = stock
		if err := os.WriteFile(filepath.Join(imgDir, "SplashScreen.png"), stock, 0644); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(stateBase, "splash-manager")
	cfg := config{
		stateBase:  stateBase,
		stateDir:   stateDir,
		backupDir:  filepath.Join(stateDir, "backup"),
		customPath: filepath.Join(stateDir, "custom.png"),
		stateFile:  filepath.Join(stateDir, "state.json"),
		pidFile:    filepath.Join(stateDir, "server.pid"),
		packsDir:   packsDir,
		listenAddr: "127.0.0.1:0",
		healthAddr: "127.0.0.1:8081",
	}
	return cfg, newManager(cfg), stocks
}

func TestValidatePNG(t *testing.T) {
	valid := makeTestPNG(t, 8, 6, color.RGBA{R: 255, A: 255})
	if err := validatePNG(valid); err != nil {
		t.Fatalf("expected valid PNG, got %v", err)
	}

	valid1x1 := makeTestPNG(t, 1, 1, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	if err := validatePNG(valid1x1); err != nil {
		t.Fatalf("expected valid 1x1 PNG, got %v", err)
	}

	if err := validatePNG([]byte("not a png")); err == nil {
		t.Fatal("expected error for short non-PNG")
	}

	badSig := append([]byte(nil), valid...)
	badSig[0] = 0x00
	if err := validatePNG(badSig); err == nil {
		t.Fatal("expected error for bad PNG signature")
	}

	badCRC := append([]byte(nil), valid...)
	badCRC[len(badCRC)-1] ^= 0xff
	if err := validatePNG(badCRC); err == nil {
		t.Fatal("expected error for bad chunk CRC")
	}

	trailing := append(append([]byte(nil), valid...), 0x01)
	if err := validatePNG(trailing); err == nil {
		t.Fatal("expected error for trailing bytes after IEND")
	}

	headerOnly := makeRawIHDRPNG(t, 1, 1)
	if err := validatePNG(headerOnly); err == nil || !strings.Contains(err.Error(), "IDAT") {
		t.Fatalf("expected missing IDAT error for header-only 1x1 PNG, got %v", err)
	}

	emptyIDAT := makeRawIHDRWithIDATPNG(t, 1, 1, nil)
	if err := validatePNG(emptyIDAT); err == nil || !strings.Contains(err.Error(), "IDAT") {
		t.Fatalf("expected missing IDAT error for zero-length IDAT PNG, got %v", err)
	}

	tooBigDim := makeRawIHDRWithIDATPNG(t, 4097, 100, []byte{0x00})
	if err := validatePNG(tooBigDim); err == nil || !strings.Contains(err.Error(), "dimensions") {
		t.Fatalf("expected dimensions error for > 4096, got %v", err)
	}

	zeroDim := makeRawIHDRWithIDATPNG(t, 0, 100, []byte{0x00})
	if err := validatePNG(zeroDim); err == nil {
		t.Fatal("expected error for zero dimension")
	}

	oversize := make([]byte, maxPNGBytes+1)
	copy(oversize, valid)
	if err := validatePNG(oversize); err == nil {
		t.Fatal("expected error for > 4 MiB payload")
	}
}

func TestValidHost(t *testing.T) {
	allow := []string{
		"127.0.0.1:8081",
		"192.168.1.42:8081",
		"10.0.0.5",
		"[::1]:8081",
		"[fe80::1]",
		"localhost",
		"LocalHost:8081",
		"prime4.local:8081",
		"SC-LIVE-4.local",
		"a1.b2.local:8081",
	}
	for _, h := range allow {
		if !validHost(h) {
			t.Errorf("validHost(%q) = false, want true", h)
		}
	}

	deny := []string{
		"",
		"1.evil.com:8081",
		"evil.com",
		"foo.local.evil.com",
		"foo.local.evil.com:8081",
		"[bad",
		"[::1",
		"bad]:8081",
		"[::1]:99999",
		"localhost:abc",
		"-bad.local",
		"bad-.local",
		"bad_host.local",
		"local",
		".local",
		"127.0.0.1/path",
		"localhost:8081:80",
	}
	for _, h := range deny {
		if validHost(h) {
			t.Errorf("validHost(%q) = true, want false", h)
		}
	}
}

func TestValidOrigin(t *testing.T) {
	cases := []struct {
		origin string
		host   string
		scheme string
		want   bool
	}{
		{"http://127.0.0.1:8081", "127.0.0.1:8081", "http", true},
		{"https://127.0.0.1:8081", "127.0.0.1:8081", "http", false},
		{"http://127.0.0.1:8081", "127.0.0.1:8081", "https", false},
		{"http://localhost", "LOCALHOST:80", "http", true},
		{"https://prime4.local", "prime4.local:443", "https", true},
		{"https://prime4.local", "prime4.local:80", "http", false},
		{"http://[::1]:8081", "[0:0:0:0:0:0:0:1]:8081", "http", true},
		{"http://127.0.0.1:8081", "127.0.0.1:8082", "http", false},
		{"http://evil.com:8081", "127.0.0.1:8081", "http", false},
		{"null", "127.0.0.1:8081", "http", false},
		{"", "127.0.0.1:8081", "http", false},
		{"ftp://127.0.0.1:8081", "127.0.0.1:8081", "http", false},
		{"http://127.0.0.1:8081/path", "127.0.0.1:8081", "http", false},
		{"http://user@127.0.0.1:8081", "127.0.0.1:8081", "http", false},
		{"http://127.0.0.1:8081", "127.0.0.1:8081", "ftp", false},
	}
	for _, tc := range cases {
		if got := validOrigin(tc.origin, tc.host, tc.scheme); got != tc.want {
			t.Errorf("validOrigin(%q, %q, %q) = %v, want %v", tc.origin, tc.host, tc.scheme, got, tc.want)
		}
	}
}

func TestApplyFirmwareUpdateAndRestoreLifecycle(t *testing.T) {
	cfg, mgr, stocks := setupTestEnv(t, []string{"en", "es", "zh-Hans", "zh-Hant"})
	custom := makeTestPNG(t, 6, 6, color.RGBA{G: 220, A: 255})

	if err := mgr.applyCustom(custom); err != nil {
		t.Fatalf("applyCustom: %v", err)
	}

	// All 4 packs * 3 variants must have custom.png.
	for _, lang := range []string{"en", "es", "zh-Hans", "zh-Hant"} {
		for _, variant := range splashVariants {
			p := filepath.Join(cfg.packsDir, lang, "Skins", "Embedded", "img", variant)
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("missing %s: %v", p, err)
			}
			if !bytes.Equal(got, custom) {
				t.Fatalf("%s content mismatch", p)
			}
		}
	}

	// Simulate firmware update: overwrite en/SplashScreen.png with v2, remove en/SplashScreen_16x9.png, add fr pack.
	enV2 := makeTestPNG(t, 5, 5, color.RGBA{B: 250, A: 255})
	frStock := makeTestPNG(t, 5, 5, color.RGBA{R: 120, G: 120, A: 255})
	if err := os.WriteFile(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen.png"), enV2, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen_16x9.png")); err != nil {
		t.Fatal(err)
	}
	frDir := filepath.Join(cfg.packsDir, "fr", "Skins", "Embedded", "img")
	if err := os.MkdirAll(frDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frDir, "SplashScreen.png"), frStock, 0644); err != nil {
		t.Fatal(err)
	}

	// Reapply should save enV2 and frStock as backups and re-apply custom.png across all 5 packs * 3 variants.
	if err := mgr.reapply(); err != nil {
		t.Fatalf("reapply: %v", err)
	}
	for _, lang := range []string{"en", "es", "fr", "zh-Hans", "zh-Hant"} {
		for _, variant := range splashVariants {
			p := filepath.Join(cfg.packsDir, lang, "Skins", "Embedded", "img", variant)
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("after reapply missing %s: %v", p, err)
			}
			if !bytes.Equal(got, custom) {
				t.Fatalf("after reapply %s mismatch", p)
			}
		}
	}
	gotBackupEn, err := os.ReadFile(filepath.Join(cfg.backupDir, "en__SplashScreen.png"))
	if err != nil || !bytes.Equal(gotBackupEn, enV2) {
		t.Fatalf("expected backup en__SplashScreen.png to equal enV2")
	}

	// Restore (preserve custom=false as in start.sh stop): restores enV2, frStock, es/zh stocks, and removes *_16x9 / *_portrait!
	restored, _, err := mgr.restore(false)
	if err != nil {
		t.Fatalf("restore(false): %v", err)
	}
	if restored != 15 {
		t.Fatalf("expected 15 restored entries, got %d", restored)
	}
	if _, err := os.Stat(cfg.customPath); err != nil {
		t.Fatalf("custom.png must be preserved on restore(false): %v", err)
	}
	expectedStocks := map[string][]byte{
		"en":      enV2,
		"es":      stocks["es"],
		"fr":      frStock,
		"zh-Hans": stocks["zh-Hans"],
		"zh-Hant": stocks["zh-Hant"],
	}
	for lang, want := range expectedStocks {
		p := filepath.Join(cfg.packsDir, lang, "Skins", "Embedded", "img", "SplashScreen.png")
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("restored %s mismatch", p)
		}
		for _, variant := range []string{"SplashScreen_16x9.png", "SplashScreen_portrait.png"} {
			vp := filepath.Join(cfg.packsDir, lang, "Skins", "Embedded", "img", variant)
			if _, err := os.Lstat(vp); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be removed on restore, got err=%v", vp, err)
			}
		}
	}

	// Re-enabling calls reapply() and brings custom.png back.
	if err := mgr.reapply(); err != nil {
		t.Fatalf("re-enable reapply: %v", err)
	}
	gotEn, _ := os.ReadFile(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen.png"))
	if !bytes.Equal(gotEn, custom) {
		t.Fatal("expected custom splash after re-enable")
	}

	// restore(true) clears custom.png as well.
	_, hadCustom, err := mgr.restore(true)
	if err != nil || !hadCustom {
		t.Fatalf("restore(true): hadCustom=%v err=%v", hadCustom, err)
	}
	if _, err := os.Lstat(cfg.customPath); !os.IsNotExist(err) {
		t.Fatalf("expected custom.png removed on restore(true)")
	}
}

func TestLegacyV102Migration(t *testing.T) {
	cfg, mgr, stocks := setupTestEnv(t, []string{"en", "zh-Hans"})
	custom := makeTestPNG(t, 7, 7, color.RGBA{R: 200, G: 100, A: 255})

	// Seed v1.0.2 state: backup/.done, backup/en__SplashScreen.png, custom applied to en/SplashScreen.png and en/SplashScreen_16x9.png (no backup for 16x9).
	if err := os.MkdirAll(cfg.backupDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.backupDir, ".done"), []byte("1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.backupDir, "en__SplashScreen.png"), stocks["en"], 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen.png"), custom, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen_16x9.png"), custom, 0644); err != nil {
		t.Fatal(err)
	}

	if err := mgr.reapply(); err != nil {
		t.Fatalf("reapply after v1.0.2 migration: %v", err)
	}
	if _, err := os.Stat(cfg.customPath); err != nil {
		t.Fatalf("expected migrated custom.png: %v", err)
	}

	if _, _, err := mgr.restore(true); err != nil {
		t.Fatalf("restore after migration: %v", err)
	}
	gotEn, _ := os.ReadFile(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen.png"))
	if !bytes.Equal(gotEn, stocks["en"]) {
		t.Fatal("expected en/SplashScreen.png restored to stock after v1.0.2 migration")
	}
	if _, err := os.Lstat(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen_16x9.png")); !os.IsNotExist(err) {
		t.Fatal("expected v1.0.2 created SplashScreen_16x9.png to be removed on restore")
	}
}

func TestSymlinkRejection(t *testing.T) {
	cfg, mgr, _ := setupTestEnv(t, []string{"en"})
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, []byte("secret"), 0644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen_16x9.png")
	if err := os.Symlink(outside, target); err != nil {
		t.Fatal(err)
	}
	custom := makeTestPNG(t, 4, 4, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	if err := mgr.applyCustom(custom); err == nil {
		t.Fatal("expected symlink rejection on applyCustom")
	}
}

func TestHTTPHandlersAndSecurity(t *testing.T) {
	_, mgr, stocks := setupTestEnv(t, []string{"en", "es"})
	h := mgr.handler()

	// Bad Host -> 403
	req := httptest.NewRequest(http.MethodGet, "http://1.evil.com:8081/status", nil)
	req.Host = "1.evil.com:8081"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad host got %d, want 403", rec.Code)
	}

	// GET / -> 200 HTML with security headers and no CORS
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081/", nil)
	req.Host = "127.0.0.1:8081"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / got %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing security headers: %v", rec.Header())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unexpected CORS header")
	}
	bodyHTML := rec.Body.String()
	if !strings.Contains(bodyHTML, "DJ MR. BROWN") || !strings.Contains(bodyHTML, "@Frequenzbetrieb") {
		t.Fatal("missing author attribution in GET / HTML")
	}

	// OPTIONS -> 405
	req = httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8081/upload", nil)
	req.Host = "127.0.0.1:8081"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("OPTIONS /upload got %d, want 405", rec.Code)
	}

	// GET /current.png?t=12345 -> 200 with stock en PNG
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081/current.png?t=12345", nil)
	req.Host = "127.0.0.1:8081"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), stocks["en"]) {
		t.Fatalf("GET /current.png?t=12345 got %d, len=%d", rec.Code, rec.Body.Len())
	}

	custom := makeTestPNG(t, 4, 4, color.RGBA{R: 99, G: 88, B: 77, A: 255})

	// POST /upload with mismatched https Origin on plain HTTP -> 403
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/upload", bytes.NewReader(custom))
	req.Host = "127.0.0.1:8081"
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("Origin", "https://127.0.0.1:8081")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("https origin on http got %d, want 403", rec.Code)
	}

	// POST /upload with evil Origin -> 403
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/upload", bytes.NewReader(custom))
	req.Host = "127.0.0.1:8081"
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("Origin", "http://evil.com:8081")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("evil origin got %d, want 403", rec.Code)
	}

	// POST /upload valid -> 200
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/upload", bytes.NewReader(custom))
	req.Host = "127.0.0.1:8081"
	req.Header.Set("Content-Type", "image/png")
	req.Header.Set("Origin", "http://127.0.0.1:8081")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /upload got %d: %s", rec.Code, rec.Body.String())
	}

	// GET /status -> customActive true
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081/status", nil)
	req.Host = "127.0.0.1:8081"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var st struct {
		OK           bool     `json:"ok"`
		CustomActive bool     `json:"customActive"`
		Packs        []string `json:"packs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || !st.OK || !st.CustomActive || len(st.Packs) != 2 {
		t.Fatalf("unexpected /status: %s (%v)", rec.Body.String(), err)
	}

	// POST /restore -> 200
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/restore", strings.NewReader("restore"))
	req.Host = "127.0.0.1:8081"
	req.Header.Set("Content-Type", "application/x-restore")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /restore got %d: %s", rec.Code, rec.Body.String())
	}

	// Second POST /restore -> 400
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/restore", strings.NewReader("restore"))
	req.Host = "127.0.0.1:8081"
	req.Header.Set("Content-Type", "application/x-restore")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("second POST /restore got %d, want 400", rec.Code)
	}
}

func TestShutdownOnSIGTERMPreservesCustomSplash(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "splash-server")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	cfg, mgr, _ := setupTestEnv(t, []string{"en"})
	custom := makeTestPNG(t, 4, 4, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	if err := mgr.applyCustom(custom); err != nil {
		t.Fatal(err)
	}

	// Pick an ephemeral port by briefly listening and closing.
	lnCmd := exec.Command(bin, "serve")
	stateBase := filepath.Dir(cfg.stateDir)
	lnCmd.Env = append(os.Environ(),
		"ENGINEX_MOD_STATE="+stateBase,
		"ENGINEX_UI_PACKS="+cfg.packsDir,
		"SPLASH_LISTEN_ADDR=127.0.0.1:18081",
	)
	if err := lnCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if lnCmd.Process != nil {
			_ = lnCmd.Process.Kill()
			_ = lnCmd.Wait()
		}
	}()

	if !probeHealth("127.0.0.1:18081", 20) {
		t.Fatal("server did not become healthy")
	}

	if err := lnCmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- lnCmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected clean exit on SIGTERM, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not exit promptly on SIGTERM")
	}

	// Custom splash must still be active on disk after SIGTERM!
	got, err := os.ReadFile(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen.png"))
	if err != nil || !bytes.Equal(got, custom) {
		t.Fatal("SIGTERM wiped custom splash")
	}

	// Avoid unused import warning if any.
	sum := sha256.Sum256(got)
	_ = hex.EncodeToString(sum[:])
	_ = io.Discard
}

func TestSymlinkRejectionComprehensive(t *testing.T) {
	custom := makeTestPNG(t, 4, 4, color.RGBA{R: 1, G: 2, B: 3, A: 255})

	// 1. Symlinked stateBase
	t.Run("symlinked_stateBase", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		outside := t.TempDir()
		if err := os.Symlink(outside, cfg.stateBase); err != nil {
			t.Fatal(err)
		}
		if err := mgr.applyCustom(custom); err == nil {
			t.Fatal("expected error for symlinked stateBase")
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("wrote outside symlinked stateBase: %v", entries)
		}
	})

	// 2. Symlinked stateDir
	t.Run("symlinked_stateDir", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		outside := t.TempDir()
		if err := os.MkdirAll(cfg.stateBase, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, cfg.stateDir); err != nil {
			t.Fatal(err)
		}
		if err := mgr.applyCustom(custom); err == nil {
			t.Fatal("expected error for symlinked stateDir")
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("wrote outside symlinked stateDir: %v", entries)
		}
	})

	// 3. Symlinked backupDir
	t.Run("symlinked_backupDir", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		outside := t.TempDir()
		if err := os.MkdirAll(cfg.stateDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, cfg.backupDir); err != nil {
			t.Fatal(err)
		}
		if err := mgr.applyCustom(custom); err == nil {
			t.Fatal("expected error for symlinked backupDir")
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("wrote outside symlinked backupDir: %v", entries)
		}
	})

	// 4. Symlinked packsDir
	t.Run("symlinked_packsDir", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		outside := t.TempDir()
		symPacks := filepath.Join(t.TempDir(), "packs-link")
		if err := os.Symlink(outside, symPacks); err != nil {
			t.Fatal(err)
		}
		cfg.packsDir = symPacks
		mgr = newManager(cfg)
		if err := mgr.applyCustom(custom); err == nil {
			t.Fatal("expected error for symlinked packsDir")
		}
	})

	// 5. Symlinked pack subdir (ignored in discoverPacksFD, never traversed)
	t.Run("symlinked_pack_subdir", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		outside := t.TempDir()
		outsideImg := filepath.Join(outside, "Skins", "Embedded", "img")
		if err := os.MkdirAll(outsideImg, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(cfg.packsDir, "es")); err != nil {
			t.Fatal(err)
		}
		if err := mgr.applyCustom(custom); err != nil {
			t.Fatalf("applyCustom: %v", err)
		}
		if entries, _ := os.ReadDir(outsideImg); len(entries) != 0 {
			t.Fatalf("traversed symlinked pack subdir: %v", entries)
		}
	})

	// 6. Symlinked img dir
	t.Run("symlinked_img_dir", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		outside := t.TempDir()
		imgDir := filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img")
		if err := os.RemoveAll(imgDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, imgDir); err != nil {
			t.Fatal(err)
		}
		if err := mgr.applyCustom(custom); err == nil {
			t.Fatal("expected error for symlinked img dir")
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("wrote outside symlinked img dir: %v", entries)
		}
	})

	// 7. Symlinked state.json, custom.png, backup file, server.pid
	for _, tc := range []struct {
		name string
		path func(config) string
		op   func(*manager, config) error
	}{
		{
			name: "symlinked_state_json",
			path: func(c config) string { return c.stateFile },
			op:   func(m *manager, c config) error { return m.applyCustom(custom) },
		},
		{
			name: "symlinked_custom_png",
			path: func(c config) string { return c.customPath },
			op:   func(m *manager, c config) error { return m.applyCustom(custom) },
		},
		{
			name: "symlinked_backup_file",
			path: func(c config) string { return filepath.Join(c.backupDir, "en__SplashScreen.png") },
			op:   func(m *manager, c config) error { return m.applyCustom(custom) },
		},
		{
			name: "symlinked_server_pid_stop",
			path: func(c config) string { return c.pidFile },
			op:   func(m *manager, c config) error { return stopServer(c, io.Discard) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, mgr, _ := setupTestEnv(t, []string{"en"})
			if err := os.MkdirAll(cfg.backupDir, 0755); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "outside.dat")
			if err := os.WriteFile(outside, []byte("secret"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, tc.path(cfg)); err != nil {
				t.Fatal(err)
			}
			if err := tc.op(mgr, cfg); err == nil {
				t.Fatalf("expected symlink rejection for %s", tc.name)
			}
			got, _ := os.ReadFile(outside)
			if string(got) != "secret" {
				t.Fatalf("outside target modified for %s", tc.name)
			}
		})
	}
}

func TestPartialApplyRollbackAndDurableJournaling(t *testing.T) {
	custom := makeTestPNG(t, 6, 6, color.RGBA{R: 11, G: 22, B: 33, A: 255})

	// 1. Static invalid target (symlink on pack 2): applyCustom fails cleanly without mutating pack 1 or custom.png.
	t.Run("static_preflight_symlink_pack2", func(t *testing.T) {
		cfg, mgr, stocks := setupTestEnv(t, []string{"en", "zh-Hans"})
		outside := filepath.Join(t.TempDir(), "outside.png")
		if err := os.WriteFile(outside, []byte("keep"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(cfg.packsDir, "zh-Hans", "Skins", "Embedded", "img", "SplashScreen_16x9.png")); err != nil {
			t.Fatal(err)
		}
		if err := mgr.applyCustom(custom); err == nil {
			t.Fatal("expected preflight failure on pack 2 symlink")
		}
		if _, err := os.Lstat(cfg.customPath); !os.IsNotExist(err) {
			t.Fatalf("custom.png must not be written when preflight fails, got err=%v", err)
		}
		gotEn, err := os.ReadFile(filepath.Join(cfg.packsDir, "en", "Skins", "Embedded", "img", "SplashScreen.png"))
		if err != nil || !bytes.Equal(gotEn, stocks["en"]) {
			t.Fatal("pack 1 must not be mutated when preflight fails")
		}
	})

	// 2. Mid-loop failure after pack 1 succeeds: retry reapply() -> restore(true) restores pack 1's exact stock bytes.
	t.Run("mid_loop_failure_preserves_pack1_backup", func(t *testing.T) {
		cfg, mgr, stocks := setupTestEnv(t, []string{"en", "zh-Hans"})
		mgr.testBeforeTargetWrite = func(lang, variant string) error {
			if lang == "zh-Hans" && variant == "SplashScreen.png" {
				return errors.New("injected write failure on pack 2")
			}
			return nil
		}
		if err := mgr.applyCustom(custom); err == nil {
			t.Fatal("expected mid-loop failure on pack 2")
		}

		// Clear injected failure and retry reapply().
		mgr.testBeforeTargetWrite = nil
		if err := mgr.reapply(); err != nil {
			t.Fatalf("retry reapply: %v", err)
		}

		// Restore must bring back exact original stock bytes for both en and zh-Hans!
		if _, _, err := mgr.restore(true); err != nil {
			t.Fatalf("restore(true): %v", err)
		}
		for _, lang := range []string{"en", "zh-Hans"} {
			got, err := os.ReadFile(filepath.Join(cfg.packsDir, lang, "Skins", "Embedded", "img", "SplashScreen.png"))
			if err != nil || !bytes.Equal(got, stocks[lang]) {
				t.Fatalf("pack %s original stock corrupted after mid-loop failure + retry", lang)
			}
		}
	})
}

func TestMissingOrCorruptedBackupFailsRestore(t *testing.T) {
	cfg, mgr, stocks := setupTestEnv(t, []string{"en", "es"})
	custom := makeTestPNG(t, 5, 5, color.RGBA{R: 50, G: 60, B: 70, A: 255})
	if err := mgr.applyCustom(custom); err != nil {
		t.Fatal(err)
	}

	// Delete backup/en__SplashScreen.png.
	enBackup := filepath.Join(cfg.backupDir, "en__SplashScreen.png")
	if err := os.Remove(enBackup); err != nil {
		t.Fatal(err)
	}

	// restore(false) must return an error, keep en/SplashScreen.png LastWrittenSha256 intact, and still restore es.
	if _, _, err := mgr.restore(false); err == nil {
		t.Fatal("expected error from restore(false) with missing backup")
	}
	gotEs, err := os.ReadFile(filepath.Join(cfg.packsDir, "es", "Skins", "Embedded", "img", "SplashScreen.png"))
	if err != nil || !bytes.Equal(gotEs, stocks["es"]) {
		t.Fatal("expected es/SplashScreen.png to still restore cleanly")
	}
	rawState, err := os.ReadFile(cfg.stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var st splashState
	if err := json.Unmarshal(rawState, &st); err != nil {
		t.Fatal(err)
	}
	if st.Entries["en/SplashScreen.png"].LastWrittenSha256 == "" {
		t.Fatal("expected en/SplashScreen.png LastWrittenSha256 to remain intact after failed restore")
	}

	// restore(true) must also fail and leave custom.png untouched.
	if _, _, err := mgr.restore(true); err == nil {
		t.Fatal("expected error from restore(true) with missing backup")
	}
	if _, err := os.Stat(cfg.customPath); err != nil {
		t.Fatalf("expected custom.png untouched on failed restore(true): %v", err)
	}

	// POST /restore must return HTTP 500 JSON error.
	h := mgr.handler()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/restore", strings.NewReader("restore"))
	req.Host = "127.0.0.1:8081"
	req.Header.Set("Content-Type", "application/x-restore")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST /restore with missing backup got %d, want 500", rec.Code)
	}
	var errBody struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody.OK || errBody.Error == "" {
		t.Fatalf("expected JSON error body on 500, got %s (%v)", rec.Body.String(), err)
	}

	// Corrupted backup (sha256 mismatch) must also fail restore.
	if err := os.WriteFile(enBackup, []byte("corrupted"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.restore(true); err == nil {
		t.Fatal("expected error from restore(true) with corrupted backup")
	}
}

func TestStopServerPidfdAndIdentity(t *testing.T) {
	// 1. Exact cmdline identity checks.
	if isSplashServerServeCmdline([]byte("splash-server-evil\x00serve\x00")) {
		t.Fatal("must reject splash-server-evil")
	}
	if isSplashServerServeCmdline([]byte("/usr/bin/splash-server\x00status\x00")) {
		t.Fatal("must reject non-serve subcommand")
	}
	if !isSplashServerServeCmdline([]byte("/tmp/bin/splash-server-armv7\x00serve\x00")) {
		t.Fatal("must accept splash-server-armv7 serve")
	}
	if !isSplashServerServeCmdline([]byte("/tmp/bin/splash-server-arm64\x00serve\x00")) {
		t.Fatal("must accept splash-server-arm64 serve")
	}

	// 2. /proc/<pid>/stat parsing with spaces and parentheses in comm.
	statSample := []byte("12345 (my (weird) comm) S 1 12345 12345 0 -1 4194304 10 0 0 0 0 0 0 0 20 0 1 0 987654321 1000 10 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0")
	st, start, ok := parseProcStat(statSample)
	if !ok || st != "S" || start != "987654321" {
		t.Fatalf("parseProcStat got (%q, %q, %v), want (S, 987654321, true)", st, start, ok)
	}

	// 3. Mismatched start time in server.pid must not signal the process.
	cfg, _, _ := setupTestEnv(t, []string{"en"})
	if err := os.MkdirAll(cfg.stateDir, 0755); err != nil {
		t.Fatal(err)
	}
	sleepCmd := exec.Command("sleep", "30")
	if err := sleepCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if sleepCmd.Process != nil {
			_ = sleepCmd.Process.Kill()
			_ = sleepCmd.Wait()
		}
	}()
	if err := os.WriteFile(cfg.pidFile, []byte(fmt.Sprintf("%d 999999999999\n", sleepCmd.Process.Pid)), 0644); err != nil {
		t.Fatal(err)
	}
	if err := stopServer(cfg, io.Discard); err != nil {
		t.Fatalf("stopServer mismatch: %v", err)
	}
	if _, err := os.Stat(cfg.pidFile); !os.IsNotExist(err) {
		t.Fatal("expected stale pidfile removed on start-time mismatch")
	}
	if err := sleepCmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("sleep process should not have been signaled: %v", err)
	}

	// 4. Real child splash-server stopped via pidfd.
	bin := filepath.Join(t.TempDir(), "splash-server")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	srvCmd := exec.Command(bin, "serve")
	srvCmd.Env = append(os.Environ(),
		"ENGINEX_MOD_STATE="+cfg.stateBase,
		"ENGINEX_UI_PACKS="+cfg.packsDir,
		"SPLASH_LISTEN_ADDR=127.0.0.1:18082",
	)
	if err := srvCmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if srvCmd.Process != nil {
			_ = srvCmd.Process.Kill()
			_ = srvCmd.Wait()
		}
	}()
	if !probeHealth("127.0.0.1:18082", 20) {
		t.Fatal("server did not become healthy")
	}
	pidRaw, err := os.ReadFile(cfg.pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, startTime, ok := parsePIDFile(pidRaw)
	if !ok || pid != srvCmd.Process.Pid || startTime == "" {
		t.Fatalf("unexpected server.pid content %q", string(pidRaw))
	}

	waitDone := make(chan error, 1)
	go func() { waitDone <- srvCmd.Wait() }()

	if err := stopServer(cfg, io.Discard); err != nil {
		t.Fatalf("stopServer(real): %v", err)
	}
	select {
	case err := <-waitDone:
		if err != nil {
			t.Fatalf("child exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("child did not exit after stopServer")
	}
	if _, err := os.Stat(cfg.pidFile); !os.IsNotExist(err) {
		t.Fatal("expected server.pid removed after stopServer")
	}
}

func assertNoHangReject(t *testing.T, label string, wantSubstr string, fn func() error) {
	t.Helper()
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		done <- fn()
	}()
	select {
	case err := <-done:
		elapsed := time.Since(start)
		if elapsed >= 200*time.Millisecond {
			t.Fatalf("%s took %v (>= 200ms)", label, elapsed)
		}
		if err == nil {
			t.Fatalf("%s unexpectedly succeeded", label)
		}
		if wantSubstr != "" && !strings.Contains(err.Error(), wantSubstr) {
			t.Fatalf("%s error = %q, want substring %q", label, err.Error(), wantSubstr)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("%s hung (> 200ms)", label)
	}
}

func TestFIFORejectionNoBlock(t *testing.T) {
	custom := makeTestPNG(t, 4, 4, color.RGBA{R: 12, G: 34, B: 56, A: 255})

	t.Run("regular_file_clears_nonblock", func(t *testing.T) {
		dir := t.TempDir()
		samplePath := filepath.Join(dir, "sample.txt")
		want := []byte("regular-file-payload")
		if err := os.WriteFile(samplePath, want, 0644); err != nil {
			t.Fatal(err)
		}
		dirFD, err := openDirNoFollow(dir)
		if err != nil {
			t.Fatalf("openDirNoFollow: %v", err)
		}
		defer syscall.Close(dirFD)

		fd, err := openFileNoFollowAt(dirFD, "sample.txt")
		if err != nil {
			t.Fatalf("openFileNoFollowAt: %v", err)
		}
		flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFL, 0)
		_ = syscall.Close(fd)
		if errno != 0 {
			t.Fatalf("fcntl(F_GETFL): %v", errno)
		}
		if flags&syscall.O_NONBLOCK != 0 {
			t.Fatalf("expected O_NONBLOCK cleared on regular file fd, flags=%#x", flags)
		}

		got, err := readFileNoFollowAt(dirFD, "sample.txt")
		if err != nil {
			t.Fatalf("readFileNoFollowAt: %v", err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("readFileNoFollowAt = %q, want %q", got, want)
		}
	})

	t.Run("openFileNoFollowAt_and_readFileNoFollowAt_fifo", func(t *testing.T) {
		dir := t.TempDir()
		fifoPath := filepath.Join(dir, "pipe.fifo")
		if err := syscall.Mkfifo(fifoPath, 0644); err != nil {
			t.Fatalf("Mkfifo: %v", err)
		}
		dirFD, err := openDirNoFollow(dir)
		if err != nil {
			t.Fatalf("openDirNoFollow: %v", err)
		}
		defer syscall.Close(dirFD)

		assertNoHangReject(t, "openFileNoFollowAt(fifo)", "non-regular file", func() error {
			fd, err := openFileNoFollowAt(dirFD, "pipe.fifo")
			if err == nil {
				_ = syscall.Close(fd)
			}
			return err
		})
		assertNoHangReject(t, "readFileNoFollowAt(fifo)", "non-regular file", func() error {
			_, err := readFileNoFollowAt(dirFD, "pipe.fifo")
			return err
		})
	})

	t.Run("fifo_state_json_loadState", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		if err := os.MkdirAll(cfg.backupDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(cfg.stateFile, 0644); err != nil {
			t.Fatalf("Mkfifo(state.json): %v", err)
		}
		stateFD, err := openDirNoFollow(cfg.stateDir)
		if err != nil {
			t.Fatalf("openDirNoFollow(stateDir): %v", err)
		}
		defer syscall.Close(stateFD)
		backupFD, err := openDirNoFollow(cfg.backupDir)
		if err != nil {
			t.Fatalf("openDirNoFollow(backupDir): %v", err)
		}
		defer syscall.Close(backupFD)

		assertNoHangReject(t, "loadOrMigrateStateAtLocked(fifo)", "non-regular file", func() error {
			mgr.mu.Lock()
			defer mgr.mu.Unlock()
			_, err := mgr.loadOrMigrateStateAtLocked(stateFD, backupFD)
			return err
		})
		assertNoHangReject(t, "applyCustom(fifo state.json)", "non-regular file", func() error {
			return mgr.applyCustom(custom)
		})
	})

	t.Run("fifo_custom_png", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		if err := os.MkdirAll(cfg.backupDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(cfg.customPath, 0644); err != nil {
			t.Fatalf("Mkfifo(custom.png): %v", err)
		}

		assertNoHangReject(t, "reapply(fifo custom.png)", "non-regular file", func() error {
			return mgr.reapply()
		})
		assertNoHangReject(t, "applyCustom(fifo custom.png)", "non-regular file", func() error {
			return mgr.applyCustom(custom)
		})
		assertNoHangReject(t, "restore(fifo custom.png)", "non-regular file", func() error {
			_, _, err := mgr.restore(true)
			return err
		})
	})

	t.Run("fifo_backup_file", func(t *testing.T) {
		cfg, mgr, _ := setupTestEnv(t, []string{"en"})
		if err := os.MkdirAll(cfg.backupDir, 0755); err != nil {
			t.Fatal(err)
		}
		backupPath := filepath.Join(cfg.backupDir, "en__SplashScreen.png")
		if err := syscall.Mkfifo(backupPath, 0644); err != nil {
			t.Fatalf("Mkfifo(backup preflight): %v", err)
		}
		assertNoHangReject(t, "applyCustom(fifo backup)", "non-regular file", func() error {
			return mgr.applyCustom(custom)
		})

		cfg2, mgr2, _ := setupTestEnv(t, []string{"en"})
		if err := mgr2.applyCustom(custom); err != nil {
			t.Fatalf("applyCustom setup: %v", err)
		}
		backupPath2 := filepath.Join(cfg2.backupDir, "en__SplashScreen.png")
		if err := os.Remove(backupPath2); err != nil {
			t.Fatalf("Remove backup: %v", err)
		}
		if err := syscall.Mkfifo(backupPath2, 0644); err != nil {
			t.Fatalf("Mkfifo(backup restore): %v", err)
		}
		assertNoHangReject(t, "restore(fifo backup)", "non-regular file", func() error {
			_, _, err := mgr2.restore(true)
			return err
		})
	})

	t.Run("fifo_server_pid_stopServer", func(t *testing.T) {
		cfg, _, _ := setupTestEnv(t, []string{"en"})
		if err := os.MkdirAll(cfg.stateDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(cfg.pidFile, 0644); err != nil {
			t.Fatalf("Mkfifo(server.pid): %v", err)
		}
		assertNoHangReject(t, "stopServer(fifo server.pid)", "non-regular file", func() error {
			return stopServer(cfg, io.Discard)
		})
	})
}
