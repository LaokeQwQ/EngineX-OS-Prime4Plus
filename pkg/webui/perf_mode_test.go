package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPerformanceModeSettingsMigrationAnd304(t *testing.T) {
	uiDir := t.TempDir()
	stateDir := t.TempDir()
	pausedPath := filepath.Join(t.TempDir(), "minimal-club-mode", "paused.json")

	oldPaused := legacyClubModePausedPath
	oldRunner := perfTuneRunner
	t.Cleanup(func() {
		legacyClubModePausedPath = oldPaused
		perfTuneRunner = oldRunner
	})
	legacyClubModePausedPath = pausedPath
	tuned := make(chan struct{}, 1)
	perfTuneRunner = func(_ context.Context) error {
		select {
		case tuned <- struct{}{}:
		default:
		}
		return nil
	}

	// 1. Default without paused.json is standard.
	s := New(Config{AccessToken: "tok", UIDir: uiDir, StateDir: stateDir}, nil)
	defer s.Close()
	if got := s.PerformanceMode(); got != PerfModeStandard {
		t.Fatalf("default performanceMode = %q, want standard", got)
	}

	// 2. Legacy minimal-club-mode paused.json migrates automatically to club.
	if err := os.MkdirAll(filepath.Dir(pausedPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pausedPath, []byte(`{"active":true,"services":["enginex-deemixd.service"],"phase":"paused"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := s.PerformanceMode(); got != PerfModeClub {
		t.Fatalf("migrated performanceMode = %q, want club", got)
	}

	// 3. Explicit POST to each level persists and invalid value fails 400.
	for _, want := range []string{PerfModeMinimal, PerfModeUltra, PerfModeStandard, PerfModeClub} {
		req := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?performanceMode="+want, nil)
		req.RemoteAddr = "127.0.0.1:42000"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("POST performanceMode=%s: %d %s", want, w.Code, w.Body.String())
		}
		var body struct {
			PerformanceMode string `json:"performanceMode"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.PerformanceMode != want {
			t.Fatalf("response performanceMode = %q, want %q", body.PerformanceMode, want)
		}
	}
	select {
	case <-tuned:
	case <-time.After(2 * time.Second):
		t.Fatal("performanceMode did not trigger the shared tuner")
	}
	badReq := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui?performanceMode=turbo", nil)
	badReq.RemoteAddr = "127.0.0.1:42000"
	badW := httptest.NewRecorder()
	s.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("invalid performanceMode status = %d, want 400", badW.Code)
	}

	// 4. Club mode blocks batch library analysis and deemixd on first use.
	anReq := httptest.NewRequest(http.MethodPost, "/v1/enginex/library/analyze", strings.NewReader(`{"path":"/media/USB"}`))
	anReq.RemoteAddr = "127.0.0.1:42000"
	anW := httptest.NewRecorder()
	s.ServeHTTP(anW, anReq)
	if anW.Code != http.StatusConflict {
		t.Fatalf("library analyze in club mode = %d, want 409", anW.Code)
	}
	if err := s.EnsureDeemixdOnFirstUse(); err == nil {
		t.Fatal("EnsureDeemixdOnFirstUse succeeded in club mode")
	}
	if err := s.SetBroadcastEnabled(true); err != errPerfModeBlocked {
		t.Fatalf("SetBroadcastEnabled(true) in club mode = %v, want errPerfModeBlocked", err)
	}
	stReq := httptest.NewRequest(http.MethodPost, "/api/stems/requests", strings.NewReader(`{"action":"recalculate","items":[{"libraryUUID":"u","trackId":1,"token":"t"}]}`))
	stReq.Header.Set("Authorization", "Bearer tok")
	stW := httptest.NewRecorder()
	s.ServeHTTP(stW, stReq)
	if stW.Code != http.StatusConflict {
		t.Fatalf("stems recalculate in club mode = %d, want 409", stW.Code)
	}

	// 5. GET /v1/enginex/ui supports If-None-Match -> 304 Not Modified.
	g1 := httptest.NewRequest(http.MethodGet, "/v1/enginex/ui", nil)
	g1.RemoteAddr = "127.0.0.1:42000"
	w1 := httptest.NewRecorder()
	s.ServeHTTP(w1, g1)
	if w1.Code != http.StatusOK {
		t.Fatalf("GET /v1/enginex/ui = %d", w1.Code)
	}
	digest := w1.Header().Get("X-UI-Digest")
	if digest == "" {
		t.Fatal("missing X-UI-Digest")
	}
	g2 := httptest.NewRequest(http.MethodGet, "/v1/enginex/ui", nil)
	g2.RemoteAddr = "127.0.0.1:42000"
	g2.Header.Set("If-None-Match", `"`+digest+`"`)
	w2 := httptest.NewRecorder()
	s.ServeHTTP(w2, g2)
	if w2.Code != http.StatusNotModified {
		t.Fatalf("GET with matching If-None-Match = %d, want 304", w2.Code)
	}
	if w2.Body.Len() != 0 {
		t.Fatalf("304 body len = %d, want 0", w2.Body.Len())
	}
}

func TestUIBusyYieldsWorkersAndInputBoostsSafely(t *testing.T) {
	sys := t.TempDir()
	for i := 0; i < 4; i++ {
		dir := filepath.Join(sys, "devices", "system", "cpu", "cpu"+string(rune('0'+i)), "cpufreq")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "scaling_governor"), []byte("ondemand\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "scaling_min_freq"), []byte("1200000\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "scaling_max_freq"), []byte("1608000\n"), 0o644)
	}
	reserve := filepath.Join(sys, "class", "thermal", "thermal_zone0")
	if err := os.MkdirAll(reserve, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reserve, "type"), []byte("reserve-thermal"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reserve, "temp"), []byte("99000"), 0o644); err != nil {
		t.Fatal(err)
	}
	tz := filepath.Join(sys, "class", "thermal", "thermal_zone1")
	_ = os.MkdirAll(tz, 0o755)
	_ = os.WriteFile(filepath.Join(tz, "temp"), []byte("68000\n"), 0o644)

	s := New(Config{AccessToken: "tok", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	s.inputBoost.sysRoot = sys
	s.inputBoost.boostHold = 80 * time.Millisecond

	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/ui-busy?kind=browse", nil)
	req.RemoteAddr = "127.0.0.1:42000"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("POST /v1/enginex/ui-busy = %d, want 204", w.Code)
	}
	if busy, why := s.trackGainBusy(true); !busy || why != "ui browsing" {
		t.Fatalf("trackGainBusy(true) = %v %q, want true 'ui browsing'", busy, why)
	}
	minPath := filepath.Join(sys, "devices", "system", "cpu", "cpu0", "cpufreq", "scaling_min_freq")
	if got := readTrimmedSys(minPath); got != "1608000" {
		t.Fatalf("boosted scaling_min_freq = %q, want 1608000", got)
	}
	// A timer ends the boost.
	waitFor(t, "scaling_min_freq to be restored to 1200000", func() bool { return readTrimmedSys(minPath) == "1200000" })

	// Thermal guard: >= 80 C must refuse boost.
	_ = os.WriteFile(filepath.Join(tz, "temp"), []byte("82000\n"), 0o644)
	s.MarkUIBusy("layer")
	if got := readTrimmedSys(minPath); got != "1200000" {
		t.Fatalf("boosted despite hot temp: %q", got)
	}

	if err := os.Remove(filepath.Join(tz, "temp")); err != nil {
		t.Fatal(err)
	}
	s.MarkUIBusy("browse")
	if got := readTrimmedSys(minPath); got != "1200000" {
		t.Fatalf("boosted without usable temperature: %q", got)
	}
	if err := os.WriteFile(filepath.Join(tz, "temp"), []byte("68000"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.inputBoost.mu.Lock()
	s.inputBoost.boostHold = time.Hour
	s.inputBoost.mu.Unlock()
	s.MarkUIBusy("layer")
	if got := readTrimmedSys(minPath); got != "1608000" {
		t.Fatalf("cool burst floor = %q", got)
	}
	if err := os.WriteFile(minPath, []byte("816000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.inputBoost.close()
	if got := readTrimmedSys(minPath); got != "816000" {
		t.Fatalf("boost restore overwrote newer thermal floor: %q", got)
	}
}
