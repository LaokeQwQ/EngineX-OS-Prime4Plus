package webui

import (
	"encoding/json"
	"errors"
	"fmt"

	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func uiPost(t *testing.T, base, query string) (int, uiSettings) {
	t.Helper()
	resp, err := http.Post(base+"/v1/enginex/ui?"+query, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v uiSettings
	json.NewDecoder(resp.Body).Decode(&v)
	return resp.StatusCode, v
}

func TestUISettingsPersistAndRestart(t *testing.T) {
	dir := t.TempDir()
	restarts := 0
	cfg := Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir(), RestartEngine: func() error { restarts++; return nil }}
	s := New(cfg, nil)
	s.mu.Lock()
	s.sessions["owner-spotify"] = &Session{ID: "owner-spotify", Provider: "spotify", Ready: true, p: &providers.Spotify{Token: providers.Token{AccessToken: "tok"}}, expires: time.Now().Add(time.Hour)}
	s.mu.Unlock()
	srv := httptest.NewServer(s)
	defer srv.Close()

	if code, v := uiPost(t, srv.URL, "waveform=3band&sources=spotify,netease&scope=spotify"); code != 200 || v.Waveform != "3band" || v.Scope != "spotify" || !slices.Equal(v.Sources, []string{"netease", "spotify"}) || restarts != 0 {
		t.Fatalf("%d %+v restarts=%d", code, v, restarts)
	}
	if err := os.WriteFile(filepath.Join(dir, "safe-mode"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// Settings restarts must preserve safety state; only /api/boot-reset clears it.
	if err := os.WriteFile(filepath.Join(dir, "boot-count"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, "lang=zh-Hant&restart=1"); code != 200 || v.Language != "zh-Hant" || !v.SafeMode || restarts != 1 {
		t.Fatalf("%d %+v restarts=%d", code, v, restarts)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "boot-count")); err != nil || string(data) != "2\n" {
		t.Fatalf("settings restart changed boot-count: %q %v", data, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !slices.Contains(splitLines(data), "lang=zh-Hant") {
		t.Fatalf("hook cannot read the language: %q %v", data, err)
	}
	// Spanish (es) works and persists the same way.
	if code, v := uiPost(t, srv.URL, "lang=es"); code != 200 || v.Language != "es" {
		t.Fatalf("%d %+v", code, v)
	}
	data, err = os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !slices.Contains(splitLines(data), "lang=es") {
		t.Fatalf("hook cannot read the language: %q %v", data, err)
	}
	// A second server, as after a reboot, sees the same settings.
	again := httptest.NewServer(New(cfg, nil))
	defer again.Close()
	if _, v := uiPost(t, again.URL, ""); v.Waveform != "3band" || v.Language != "es" {
		t.Fatalf("not persisted: %+v", v)
	}
}

func splitLines(b []byte) []string {
	var out []string
	start := 0
	for i, c := range b {
		if c == '\n' {
			out = append(out, string(b[start:i]))
			start = i + 1
		}
	}
	return out
}

func TestUISettingsRejectBadValues(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	for _, q := range []string{"lang=../../etc", "waveform=x", "scope=evil", "sources=netease,evil", "neteaseMode=quota"} {
		if code, _ := uiPost(t, srv.URL, q); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.conf")); err == nil {
		t.Error("rejected values were written")
	}
}

func TestProfileLoadModeDefaultsPersistsAndRejectsBad(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	if _, v := uiPost(t, srv.URL, ""); v.ProfileLoadMode != uiProfileLoadDefault {
		t.Fatalf("default profile load mode: %+v", v)
	}
	for _, mode := range uiProfileLoadModes {
		if code, v := uiPost(t, srv.URL, "profileLoadMode="+mode); code != 200 || v.ProfileLoadMode != mode {
			t.Fatalf("%s: status=%d value=%q", mode, code, v.ProfileLoadMode)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !strings.Contains(string(data), "profile_load_mode=always_no\n") {
		t.Fatalf("settings.conf: %q (%v)", data, err)
	}
	if code, _ := uiPost(t, srv.URL, "profileLoadMode=bogus"); code != 400 {
		t.Fatalf("bad profile load mode accepted: %d", code)
	}
}

func TestUISettingsConsoleNeedsLoginAndRemoteGatewayIsRefused(t *testing.T) {
	ui := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/v1/enginex/ui?lang=en&restart=1", nil)
	r.RemoteAddr = "192.0.2.10:4000"
	ui.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("remote restart: %d", w.Code)
	}
	w = httptest.NewRecorder()
	ui.ServeHTTP(w, httptest.NewRequest("POST", "/api/ui?lang=en&restart=1", nil))
	if w.Code != 401 {
		t.Fatalf("console without login: %d", w.Code)
	}
}

func TestQualitySettingAppliesWithoutARestart(t *testing.T) {
	restarted := false
	jobs := NewJobs(Pipeline{Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer jobs.Close()
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir(), RestartEngine: func() error { restarted = true; return nil }}, jobs)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	if !jobs.p.Deemix.Lossless() {
		t.Fatal("FLAC should be the default")
	}
	if code, v := uiPost(t, srv.URL, "quality=320k"); code != 200 || v.Quality != "320k" {
		t.Fatalf("%d %+v", code, v)
	}
	if jobs.p.Deemix.Lossless() || restarted {
		t.Fatalf("not applied at once, restarted=%v", restarted)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if !strings.Contains(string(data), "quality=320k") {
		t.Fatalf("%s", data)
	}
	if code, _ := uiPost(t, srv.URL, "quality=128k"); code != 400 {
		t.Fatalf("bad quality accepted: %d", code)
	}
}

func TestNeteaseModeDefaultsToOfficialAndPersists(t *testing.T) {
	jobs := NewJobs(Pipeline{Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer jobs.Close()
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, jobs))
	defer srv.Close()
	// Without a Deezer account, NetEase tracks must work out of the box.
	if _, v := uiPost(t, srv.URL, ""); v.NeteaseMode != "official" || !jobs.neteaseDirect() {
		t.Fatalf("%+v", v)
	}
	if code, v := uiPost(t, srv.URL, "neteaseMode=deemix"); code != 200 || v.NeteaseMode != "deemix" || jobs.neteaseDirect() {
		t.Fatalf("%d %+v", code, v)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if !slices.Contains(splitLines(data), "netease_mode=deemix") {
		t.Fatalf("%s", data)
	}
	// An unknown value in the file falls back to the default.
	os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("netease_mode=other\n"), 0o644)
	if _, v := uiPost(t, srv.URL, ""); v.NeteaseMode != "official" {
		t.Fatalf("%+v", v)
	}
}

func TestPlayheadPersistAndLegacyJogIgnored(t *testing.T) {
	dir := t.TempDir()
	// Legacy settings.conf with jog= must load without error and ignore the removed key.
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("lang=zh-Hans\njog=rainbow\nplayhead=0.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	if got := ui.loadUI(); got.Language != "zh-Hans" || got.Playhead != 0.25 {
		t.Fatalf("legacy settings load: %+v", got)
	}
	srv := httptest.NewServer(ui)
	defer srv.Close()
	if code, v := uiPost(t, srv.URL, "playhead=0.42"); code != 200 || v.Playhead != 0.42 {
		t.Fatalf("%d %+v", code, v)
	}
	again := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	if got := again.loadUI(); got.Playhead != 0.42 {
		t.Fatalf("%+v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); strings.Contains(string(b), "jog=") {
		t.Fatalf("saved settings.conf must omit removed jog key: %q", b)
	}
	for _, q := range []string{"playhead=2", "playhead=x"} {
		if code, _ := uiPost(t, srv.URL, q); code != 400 {
			t.Fatalf("%s: %d", q, code)
		}
	}
}

// #55: the auto-analyze toggle is off until switched on, and persists.
func TestAutoAnalyzeTogglePersists(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	if ui.loadUI().AutoAnalyze {
		t.Fatal("auto-analyze must default to off")
	}
	if code, v := uiPost(t, srv.URL, "autoAnalyze=1"); code != 200 || !v.AutoAnalyze {
		t.Fatalf("%d %+v", code, v)
	}
	if !New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI().AutoAnalyze {
		t.Fatal("not persisted")
	}
	if code, v := uiPost(t, srv.URL, "autoAnalyze=0"); code != 200 || v.AutoAnalyze {
		t.Fatalf("%d %+v", code, v)
	}
	if code, _ := uiPost(t, srv.URL, "autoAnalyze=yes"); code != 400 {
		t.Fatal(code)
	}
}

func TestAutoAnalyzeRowRemovedFromWebConsoleAndStoredValueRetained(t *testing.T) {
	hb, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	indexHTML := string(hb)
	if strings.Contains(indexHTML, "autoAnalyze") || strings.Contains(indexHTML, "tAnalyze") || strings.Contains(indexHTML, "sAnalyze") {
		t.Fatal("dead autoAnalyze row must not appear in the web console")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("lang=en\nauto_analyze=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	if code, v := uiPost(t, srv.URL, "masterLimiter=1"); code != 200 || !v.MasterLimiter || !v.AutoAnalyze {
		t.Fatalf("%d %+v", code, v)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !strings.Contains(string(b), "\nauto_analyze=1\n") {
		t.Fatalf("stored auto_analyze value was not retained: %q (%v)", b, err)
	}
}

// #58: the limiter toggle defaults off, persists as the key engine_ui_hook.c
// polls, and only takes 0 or 1.
func TestMasterLimiterToggle(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	if v := ui.loadUI(); v.MasterLimiter {
		t.Fatalf("defaults: %+v", v)
	}
	if code, v := uiPost(t, srv.URL, "masterLimiter=1"); code != 200 || !v.MasterLimiter {
		t.Fatalf("%d %+v", code, v)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(b), "\nmaster_limiter=1\n") {
		t.Fatalf("settings.conf: %q", b)
	}
	if code, v := uiPost(t, srv.URL, "masterLimiter=0"); code != 200 || v.MasterLimiter {
		t.Fatalf("%d %+v", code, v)
	}
	if code, _ := uiPost(t, srv.URL, "masterLimiter=on"); code != 400 {
		t.Fatalf("bad value: %d", code)
	}
}

// #64: Auto-Gain defaults off, persists as auto_gain=1 next to the limiter
// key, is independent of it, and only takes 0 or 1.
func TestAutoGainToggle(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	if v := ui.loadUI(); v.AutoGain {
		t.Fatalf("defaults: %+v", v)
	}
	if code, v := uiPost(t, srv.URL, "autoGain=1"); code != 200 || !v.AutoGain || v.MasterLimiter {
		t.Fatalf("%d %+v", code, v)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(b), "\nauto_gain=1\n") || strings.Contains(string(b), "master_limiter=1") {
		t.Fatalf("settings.conf: %q", b)
	}
	if v := ui.loadUI(); !v.AutoGain {
		t.Fatalf("reload: %+v", v)
	}
	if code, v := uiPost(t, srv.URL, "autoGain=0"); code != 200 || v.AutoGain {
		t.Fatalf("%d %+v", code, v)
	}
	if code, _ := uiPost(t, srv.URL, "autoGain=yes"); code != 400 {
		t.Fatalf("bad value: %d", code)
	}
}

func TestAccessTokenSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	first, created, err := LoadAccessToken(dir)
	if err != nil || !created || first == "" {
		t.Fatal(first, created, err)
	}
	again, created, err := LoadAccessToken(dir)
	if err != nil || created || again != first {
		t.Fatal(again, created, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "access-token")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info, err)
	}
}

func TestUpgradedSettingsShowNewServicesOnce(t *testing.T) {
	dir := t.TempDir()
	// What 5.0.4.2 saves by default: no "known=" line, all five services of that time.
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("lang=zh-Hans\nsources=tidal,netease,spotify,deezer,soundcloud\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	if got := ui.loadUI().Sources; !slices.Equal(got, uiServices) {
		t.Fatalf("upgraded deck hides a new service: %v", got)
	}
	// The owner turns Beatport off: the saved "known=" keeps it off.
	v := ui.loadUI()
	v.Sources = []string{"netease", "spotify"}
	if err := ui.saveUI(v); err != nil {
		t.Fatal(err)
	}
	if got := ui.loadUI().Sources; !slices.Equal(got, []string{"netease", "spotify"}) {
		t.Fatalf("a service turned off came back: %v", got)
	}
}

func TestUIProlinkWaveformSetting(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()

	// Default
	if _, v := uiPost(t, srv.URL, ""); v.ProlinkWaveform != true {
		t.Fatalf("defaults wrong: %+v", v)
	}

	// Update prolinkWaveform=0
	if code, v := uiPost(t, srv.URL, "prolinkWaveform=0"); code != 200 || v.ProlinkWaveform {
		t.Fatalf("update failed: code=%d, v=%+v", code, v)
	}

	// Verify persistence in settings.conf
	data, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(data)
	if !slices.Contains(lines, "prolink_waveform=0") {
		t.Fatalf("settings.conf missing line: %s", string(data))
	}

	// Re-reading in new server instance
	srv2 := httptest.NewServer(New(cfg, nil))
	defer srv2.Close()
	if _, v := uiPost(t, srv2.URL, ""); v.ProlinkWaveform {
		t.Fatalf("did not reload from file: %+v", v)
	}

	// Rejects invalid boolean values
	if code, _ := uiPost(t, srv.URL, "prolinkWaveform=invalid"); code != 400 {
		t.Errorf("expected 400 for prolinkWaveform=invalid, got %d", code)
	}
}

func TestUIBroadcastSetting(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()

	if _, v := uiPost(t, srv.URL, ""); v.BroadcastEnabled != false {
		t.Fatalf("broadcast default wrong: %+v", v)
	}

	if code, v := uiPost(t, srv.URL, "broadcast=1"); code != 200 || !v.BroadcastEnabled {
		t.Fatalf("broadcast enable failed: code=%d, v=%+v", code, v)
	}

	if code, v := uiPost(t, srv.URL, "broadcast=false"); code != 200 || v.BroadcastEnabled {
		t.Fatalf("broadcast disable failed: code=%d, v=%+v", code, v)
	}

	if code, _ := uiPost(t, srv.URL, "broadcast=notabool"); code != 400 {
		t.Fatalf("expected 400 for invalid broadcast value")
	}
}

func TestUICrossfaderReversePersists(t *testing.T) {
	t.Parallel()
	cfg := Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	t.Cleanup(srv.Close)
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.CrossfaderReverse {
		t.Fatalf("default: status %d, crossfaderReverse %v", code, v.CrossfaderReverse)
	}
	if code, v := uiPost(t, srv.URL, "crossfaderReverse=1"); code != 200 || !v.CrossfaderReverse {
		t.Fatalf("enable: status %d, crossfaderReverse %v", code, v.CrossfaderReverse)
	}
	srv.Close()
	again := httptest.NewServer(New(cfg, nil))
	t.Cleanup(again.Close)
	if code, v := uiPost(t, again.URL, "waveform=rgb"); code != 200 || !v.CrossfaderReverse {
		t.Fatalf("after restart and unrelated save: status %d, crossfaderReverse %v", code, v.CrossfaderReverse)
	}
	if code, _ := uiPost(t, again.URL, "crossfaderReverse=2"); code != 400 {
		t.Fatalf("invalid value: status %d, want 400", code)
	}
	if code, v := uiPost(t, again.URL, "crossfaderReverse=0"); code != 200 || v.CrossfaderReverse {
		t.Fatalf("disable: status %d, crossfaderReverse %v", code, v.CrossfaderReverse)
	}
	data, err := os.ReadFile(filepath.Join(cfg.UIDir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "crossfader_reverse=") {
		t.Fatal("default off must not be written to settings.conf")
	}
}

func TestUIUpfaderEchoSetting(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()

	// Default
	if _, v := uiPost(t, srv.URL, ""); v.UpfaderEcho != false {
		t.Fatalf("default UpfaderEcho should be false, got %+v", v)
	}

	// Update upfaderEcho=1
	if code, v := uiPost(t, srv.URL, "upfaderEcho=1"); code != 200 || !v.UpfaderEcho {
		t.Fatalf("update upfaderEcho=1 failed: code=%d, v=%+v", code, v)
	}

	// Verify persistence in settings.conf
	data, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(splitLines(data), "upfader_echo=1") {
		t.Fatalf("settings.conf missing upfader_echo=1: %s", string(data))
	}

	// Update upfaderEcho=0
	if code, v := uiPost(t, srv.URL, "upfaderEcho=0"); code != 200 || v.UpfaderEcho {
		t.Fatalf("update upfaderEcho=0 failed: code=%d, v=%+v", code, v)
	}

	data, err = os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(splitLines(data), "upfader_echo=1") {
		t.Fatalf("settings.conf should not contain upfader_echo=1 after disabling: %s", string(data))
	}

	// Reject invalid values
	for _, bad := range []string{"upfaderEcho=bad", "upfaderEcho=2", "upfaderEcho=yes"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Errorf("expected 400 for %s, got %d", bad, code)
		}
	}
}

// #59: the toggle defaults off, persists as the key rb-bridge reads, and only takes 0 or 1.
func TestProlinkShareSetting(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	if v := ui.loadUI(); v.ProlinkShare {
		t.Fatalf("defaults: %+v", v)
	}
	if code, v := uiPost(t, srv.URL, "prolinkShare=1"); code != 200 || !v.ProlinkShare {
		t.Fatalf("%d %+v", code, v)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(b), "\nprolink_share=1\n") {
		t.Fatalf("settings.conf: %q", b)
	}
	if code, _ := uiPost(t, srv.URL, "prolinkShare=2"); code != 400 {
		t.Fatalf("bad value: %d", code)
	}
}

func TestProlinkSwitchMigration(t *testing.T) {
	for _, tc := range []struct {
		name string
		conf string
		want bool
	}{
		{"only_share", "prolink_share=1\n", true},
		{"only_export", "prolink_export=1\n", true},
		{"both", "prolink_share=1\nprolink_export=1\n", true},
		{"share_off_export_on", "prolink_share=0\nprolink_export=1\n", true},
		{"export_on_share_off", "prolink_export=1\nprolink_share=0\n", true},
		{"neither", "", false},
		{"both_off", "prolink_share=0\nprolink_export=0\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.conf != "" {
				if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte(tc.conf), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ui := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			defer ui.Close()
			v := ui.loadUI()
			if v.ProlinkShare != tc.want {
				t.Fatalf("loadUI(%q).ProlinkShare = %v, want %v", tc.conf, v.ProlinkShare, tc.want)
			}
			if err := ui.saveUI(v); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(filepath.Join(dir, "settings.conf"))
			if strings.Contains(string(b), "prolink_export") {
				t.Fatalf("saveUI wrote legacy prolink_export: %q", b)
			}
			if tc.want != strings.Contains(string(b), "prolink_share=1\n") {
				t.Fatalf("saveUI prolink_share=%v mismatch: %q", tc.want, b)
			}
		})
	}
}

func TestWebConsoleSingleProlinkSwitch(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if !strings.Contains(html, `data-toggle="prolinkShare"`) {
		t.Fatal("missing prolinkShare toggle in index.html")
	}
	if strings.Contains(html, `data-toggle="prolinkExport"`) {
		t.Fatal("legacy prolinkExport toggle still present in index.html")
	}
	if !strings.Contains(html, `tShare:['Pro DJ Link','Pro DJ Link','Pro DJ Link','Pro DJ Link']`) {
		t.Fatal("tShare must be named Pro DJ Link in all 4 languages")
	}
}

// #49: the 4-deck role is saved only when it is not the default, and checked.
func TestFourDeckRole(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	if code, v := uiPost(t, srv.URL, "waveform=rgb"); code != 200 || v.FourDeckRole != "auto" {
		t.Fatalf("default role: %d %q", code, v.FourDeckRole)
	}
	if code, v := uiPost(t, srv.URL, "fourDeckRole=24"); code != 200 || v.FourDeckRole != "24" {
		t.Fatalf("role 24: %d %q", code, v.FourDeckRole)
	}
	if code, v := uiPost(t, srv.URL, "fourDeckRole=34"); code != 200 || v.FourDeckRole != "34" {
		t.Fatalf("role 34 (#160): %d %q", code, v.FourDeckRole)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(b), "four_deck_role=34\n") {
		t.Fatalf("not saved: %s", b)
	}
	for _, role := range []string{"3", "4"} {
		if code, v := uiPost(t, srv.URL, "fourDeckRole="+role); code != 200 || v.FourDeckRole != role {
			t.Fatalf("role %s: %d %q", role, code, v.FourDeckRole)
		}
	}
	if code, _ := uiPost(t, srv.URL, "fourDeckRole=5"); code != 400 {
		t.Fatalf("bad role accepted: %d", code)
	}
	// The UI locks loading by the role the guard applied (auto resolved), with 4 decks on.
	roleBefore := fourDeckRolePath
	fourDeckRolePath = filepath.Join(t.TempDir(), "role")
	defer func() { fourDeckRolePath = roleBefore }()
	os.WriteFile(fourDeckRolePath, []byte("13\n"), 0o644)
	if _, v := uiPost(t, srv.URL, "fourDeckWaveform=1"); v.FourDeckRoleActive != "13" {
		t.Fatalf("active role: %q", v.FourDeckRoleActive)
	}
	os.WriteFile(fourDeckRolePath, []byte("auto\n"), 0o644)
	if _, v := uiPost(t, srv.URL, "fourDeckWaveform=1"); v.FourDeckRoleActive != "" {
		t.Fatalf("unresolved role exposed: %q", v.FourDeckRoleActive)
	}
}

// UI Scale is saved only when it is not the stock 100%, and reaches Qt through the env
// file Engine's unit reads (engine.service.d/70-ui-scale.conf).
func TestUIScale(t *testing.T) {
	dir := t.TempDir()
	uiScaleMu.Lock()
	origPath := uiScaleEnvPath
	uiScaleEnvPath = filepath.Join(dir, "ui-scale.env")
	uiScaleMu.Unlock()
	defer func() {
		uiScaleMu.Lock()
		uiScaleEnvPath = origPath
		uiScaleMu.Unlock()
	}()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()

	if code, v := uiPost(t, srv.URL, "uiScale=75"); code != 200 || v.UIScale != 75 {
		t.Fatalf("scale 75: %d %d", code, v.UIScale)
	}
	if b, _ := os.ReadFile(uiScaleEnvPath); string(b) != "ENGINEX_UI_SCALE=0.75\n" {
		t.Fatalf("env file: %q", b)
	}
	if c, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(c), "ui_scale=75\n") {
		t.Fatalf("not saved: %s", c)
	}
	if code, v := uiPost(t, srv.URL, "uiScale=105"); code != 200 || v.UIScale != 105 {
		t.Fatalf("scale 105: %d %d", code, v.UIScale)
	}
	if b, _ := os.ReadFile(uiScaleEnvPath); string(b) != "ENGINEX_UI_SCALE=1.05\n" {
		t.Fatalf("env file: %q", b)
	}
	if c, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(c), "ui_scale=105\n") {
		t.Fatalf("not saved: %s", c)
	}
	if code, v := uiPost(t, srv.URL, "uiScale=110"); code != 200 || v.UIScale != 110 {
		t.Fatalf("scale 110: %d %d", code, v.UIScale)
	}
	if b, _ := os.ReadFile(uiScaleEnvPath); string(b) != "ENGINEX_UI_SCALE=1.1\n" {
		t.Fatalf("env file: %q", b)
	}
	if c, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(c), "ui_scale=110\n") {
		t.Fatalf("not saved: %s", c)
	}
	for _, bad := range []string{"uiScale=50", "uiScale=101", "uiScale=115", "uiScale=abc"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted: %d", bad, code)
		}
	}

	// A server started over reads the saved scale back from disk.
	srv2 := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv2.Close()
	resp, err := http.Get(srv2.URL + "/v1/enginex/ui")
	if err != nil {
		t.Fatal(err)
	}
	var got uiSettings
	json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if got.UIScale != 110 {
		t.Fatalf("reloaded scale: %d", got.UIScale)
	}

	// Back to the stock size drops both files, so nothing overrides Denon's layout.
	if code, v := uiPost(t, srv2.URL, "uiScale=100"); code != 200 || v.UIScale != 100 {
		t.Fatalf("scale 100: %d %d", code, v.UIScale)
	}
	if _, err := os.Stat(uiScaleEnvPath); err == nil {
		t.Fatal("env file left behind at 100%")
	}
	if c, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); strings.Contains(string(c), "ui_scale") {
		t.Fatalf("stock scale saved: %s", c)
	}
}

func TestUIScaleConcurrentWrites(t *testing.T) {
	dir := t.TempDir()
	uiScaleMu.Lock()
	origPath := uiScaleEnvPath
	uiScaleEnvPath = filepath.Join(dir, "ui-scale.env")
	uiScaleMu.Unlock()
	defer func() {
		uiScaleMu.Lock()
		uiScaleEnvPath = origPath
		uiScaleMu.Unlock()
	}()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		pct := uiUIScales[i%len(uiUIScales)]
		go func(p int) {
			defer wg.Done()
			if err := writeUIScaleEnv(p); err != nil {
				t.Errorf("writeUIScaleEnv(%d) failed: %v", p, err)
			}
		}(pct)
	}
	wg.Wait()
}

func TestUISettingsQoLFXAndStreamingSort(t *testing.T) {
	dir := t.TempDir()
	token := "secret-code"
	cfg := Config{AccessToken: token, UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()

	// 1. Verify defaults
	client := srv.Client()
	req, _ := http.NewRequest("GET", srv.URL+"/api/ui", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v uiSettings
	json.NewDecoder(resp.Body).Decode(&v)
	if v.DebugTelemetry {
		t.Fatal("DebugTelemetry must default to false")
	}
	if v.StreamSortRole != "default" || v.StreamSortOrder != "asc" || v.BrowserDualColumn != false ||
		!v.TracklistWaveform || v.RbLibraryView != "folders" ||
		v.SyncGuardPct != 0 || v.SwapLoopOrder != false || v.LedBrightness != 100 || !v.CueCountdown || !v.DriveProtect ||
		v.StemsEqMode != false || v.BeatJumpPads != false || v.PioneerFx != "off" || v.ColorFxSlot != "all" {
		t.Fatalf("unexpected defaults: %+v", v)
	}

	// 2. Update via POST /api/ui with query params and Bearer token
	updateParams := "streamSortRole=bpm&streamSortOrder=desc&browserDualColumn=1&tracklistWaveform=0&rbLibraryView=onelibrary&cueCountdown=0&driveProtect=0&syncGuardPct=15&swapLoopOrder=1&ledBrightness=60&stemsEqMode=1&beatJumpPads=1&pioneerFx=spiral&colorFxSlot=noise"
	postReq, _ := http.NewRequest("POST", srv.URL+"/api/ui?"+updateParams, nil)
	postReq.Header.Set("Authorization", "Bearer "+token)
	postResp, err := client.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	defer postResp.Body.Close()
	if postResp.StatusCode != 200 {
		t.Fatalf("POST /api/ui returned status %d", postResp.StatusCode)
	}
	var updated uiSettings
	json.NewDecoder(postResp.Body).Decode(&updated)
	if updated.StreamSortRole != "bpm" || updated.StreamSortOrder != "desc" || !updated.BrowserDualColumn || updated.CueCountdown || updated.DriveProtect ||
		updated.TracklistWaveform || updated.RbLibraryView != "onelibrary" ||
		updated.SyncGuardPct != 15 || !updated.SwapLoopOrder || updated.LedBrightness != 60 ||
		!updated.StemsEqMode || !updated.BeatJumpPads || updated.PioneerFx != "spiral" || updated.ColorFxSlot != "noise" {
		t.Fatalf("updated values mismatch: %+v", updated)
	}

	// 3. Verify GET /api/ui reflects the update
	getReq, _ := http.NewRequest("GET", srv.URL+"/api/ui", nil)
	getReq.Header.Set("Authorization", "Bearer "+token)
	getResp, err := client.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	defer getResp.Body.Close()
	var fetched uiSettings
	json.NewDecoder(getResp.Body).Decode(&fetched)
	if fetched.StreamSortRole != "bpm" || fetched.StreamSortOrder != "desc" || !fetched.BrowserDualColumn ||
		fetched.TracklistWaveform || fetched.DriveProtect || fetched.RbLibraryView != "onelibrary" ||
		fetched.SyncGuardPct != 15 || !fetched.SwapLoopOrder || fetched.LedBrightness != 60 ||
		!fetched.StemsEqMode || !fetched.BeatJumpPads || fetched.PioneerFx != "spiral" || fetched.ColorFxSlot != "noise" {
		t.Fatalf("fetched values mismatch: %+v", fetched)
	}

	// 4. Verify settings.conf persistence
	confBytes, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(confBytes)
	for _, expected := range []string{
		"stream_sort_role=bpm",
		"stream_sort_order=desc",
		"browser_dual_column=1",
		"tracklist_waveform=0",
		"drive_protect=0",
		"rb_library_view=onelibrary",
		"sync_guard_pct=15",
		"swap_loop_order=1",
		"led_brightness=60",
		"stems_eq_mode=1",
		"beat_jump_pads=1",
		"pioneer_fx=spiral",
		"color_fx_slot=noise",
	} {
		if !slices.Contains(lines, expected) {
			t.Errorf("settings.conf missing %q in:\n%s", expected, string(confBytes))
		}
	}

	// 5. Reload in new Server instance
	srv2 := httptest.NewServer(New(cfg, nil))
	defer srv2.Close()
	req2, _ := http.NewRequest("GET", srv2.URL+"/api/ui", nil)
	req2.Header.Set("Authorization", "Bearer "+token)
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var reloaded uiSettings
	json.NewDecoder(resp2.Body).Decode(&reloaded)
	if reloaded.StreamSortRole != "bpm" || reloaded.StreamSortOrder != "desc" || !reloaded.BrowserDualColumn || reloaded.CueCountdown || reloaded.DriveProtect ||
		reloaded.TracklistWaveform || reloaded.RbLibraryView != "onelibrary" ||
		reloaded.SyncGuardPct != 15 || !reloaded.SwapLoopOrder || reloaded.LedBrightness != 60 ||
		!reloaded.StemsEqMode || !reloaded.BeatJumpPads || reloaded.PioneerFx != "spiral" || reloaded.ColorFxSlot != "noise" {
		t.Fatalf("reloaded values mismatch: %+v", reloaded)
	}

	// 6. Test bad values rejected (including pruned AZ04 5th slot reverb)
	badCases := []string{
		"streamSortRole=invalid",
		"streamSortOrder=invalid",
		"rbLibraryView=invalid",
		"browserDualColumn=maybe",
		"tracklistWaveform=maybe",
		"cueCountdown=maybe",
		"driveProtect=maybe",
		"syncGuardPct=25",
		"swapLoopOrder=notabool",
		"ledBrightness=10",
		"ledBrightness=120",
		"stemsEqMode=trueish",
		"beatJumpPads=2",
		"pioneerFx=echo_delay",
		"colorFxSlot=invalid_slot",
		"colorFxSlot=reverb",
	}
	for _, bad := range badCases {
		badReq, _ := http.NewRequest("POST", srv.URL+"/api/ui?"+bad, nil)
		badReq.Header.Set("Authorization", "Bearer "+token)
		badResp, err := client.Do(badReq)
		if err != nil {
			t.Fatal(err)
		}
		badResp.Body.Close()
		if badResp.StatusCode != 400 {
			t.Errorf("expected 400 for %s, got %d", bad, badResp.StatusCode)
		}
	}

	// 7. Verify dateImported is accepted for streamSortRole
	diReq, _ := http.NewRequest("POST", srv2.URL+"/api/ui?streamSortRole=dateImported", nil)
	diReq.Header.Set("Authorization", "Bearer "+token)
	diResp, err := client.Do(diReq)
	if err != nil {
		t.Fatal(err)
	}
	defer diResp.Body.Close()
	if diResp.StatusCode != 200 {
		t.Fatalf("POST /api/ui?streamSortRole=dateImported returned status %d", diResp.StatusCode)
	}
	var diUpdated uiSettings
	if err := json.NewDecoder(diResp.Body).Decode(&diUpdated); err != nil {
		t.Fatal(err)
	}
	if diUpdated.StreamSortRole != "dateImported" {
		t.Fatalf("expected streamSortRole dateImported, got %q", diUpdated.StreamSortRole)
	}
}

func TestUIStatusDigestFollowsTheBody(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(s)
	defer srv.Close()
	get := func() (string, string) {
		t.Helper()
		r, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatalf("body %q: %v", b, err)
		}
		return r.Header.Get("X-UI-Digest"), string(b)
	}
	d1, b1 := get()
	d2, b2 := get()
	if d1 == "" || d1 != d2 || b1 != b2 {
		t.Fatalf("same settings: %q %q", d1, d2)
	}
	if fmt.Sprintf("%x", fnvSum(strings.TrimSuffix(b1, "\n"))) != d1 {
		t.Fatalf("digest %q is not the body's", d1)
	}
	uiPost(t, srv.URL, "waveform=rgb")
	if d3, _ := get(); d3 == d1 {
		t.Fatal("a changed setting kept the digest")
	}
}

func TestBoardCapabilitiesAndSettingsCompatJP07vsJC11(t *testing.T) {
	oldCompat := deviceCompatiblePath
	defer func() { deviceCompatiblePath = oldCompat }()

	cases := []struct {
		name      string
		compat    string
		wantBoard string
		player    bool
		caps      uiCapabilities
	}{
		{
			name:      "JP07 SC5000",
			compat:    "inmusic,jp07\x00rockchip,rk3288\x00",
			wantBoard: "SC5000",
			player:    true,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     false, FourDeck: true, AutoLoopKnob: true, BeatJumpPads: false,
				TrackSkipKeys: true, ParameterButtons: true, StemsEq: false, LineInAux: false, Gen2: false, RemoteStems: true, ComputerMode: true, JogWheel: false, SDHighSpeed: true, StemsFX: true, Pads: 8,
			},
		},
		{
			name:      "JC11 PRIME 4",
			compat:    "inmusic,jc11\x00rockchip,rk3288\x00",
			wantBoard: "PRIME4",
			player:    false,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     true, FourDeck: true, AutoLoopKnob: true, BeatJumpPads: false,
				TrackSkipKeys: true, ParameterButtons: true, StemsEq: true, LineInAux: false, Gen2: false, RemoteStems: true, ComputerMode: true, JogWheel: true, SDHighSpeed: true, DVS: true, DVSDecks: 4, OutputEQ: true, OutputEQBooth: true, StemsFX: true, Pads: 8,
			},
		},
		{
			name:      "JP11 PRIME GO",
			compat:    "inmusic,jp11\x00",
			wantBoard: "PRIMEGO",
			player:    false,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     true, FourDeck: false, AutoLoopKnob: true, BeatJumpPads: false,
				TrackSkipKeys: false, StemsEq: true, LineInAux: false, Gen2: false, RemoteStems: true, ComputerMode: true, JogWheel: true, SDHighSpeed: true, DVS: false, OutputEQ: true, HeadphoneGain: true, StemsFX: true, ChannelFX: true, Pads: 4,
			},
		},
		{
			name:      "NH08 Mixstream Pro",
			compat:    "inmusic,nh08\x00",
			wantBoard: "MIXSTREAMPRO",
			player:    false,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     true, FourDeck: false, AutoLoopKnob: false, BeatJumpPads: true,
				TrackSkipKeys: false, StemsEq: true, LineInAux: false, Gen2: false, RemoteStems: true, ComputerMode: true, JogWheel: true, SDHighSpeed: true, DVS: false, OutputEQ: true, HeadphoneGain: true, StemsFX: true, ChannelFX: true, Pads: 4,
			},
		},
		{
			name:      "JP21 SC LIVE 4",
			compat:    "inmusic,jp21\x00",
			wantBoard: "SCLIVE4",
			player:    false,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     true, FourDeck: true, AutoLoopKnob: true, BeatJumpPads: false,
				TrackSkipKeys: true, ParameterButtons: true, StemsEq: true, LineInAux: true, StagelinqTimeout: true, Gen2: true, RemoteStems: true, ComputerMode: true, JogWheel: true, SDHighSpeed: true, DVS: true, DVSDecks: 2, DVSMics: true, OutputEQ: true, HeadphoneGain: true, MicFX: true, MicFX2: true, StemsFX: true, ChannelFX: true, Pads: 8,
			},
		},
		{
			name:      "JP24 PRIME 4 G2",
			compat:    "inmusic,jp24\x00",
			wantBoard: "PRIME4G2",
			player:    false,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     true, FourDeck: true, AutoLoopKnob: true, BeatJumpPads: false,
				TrackSkipKeys: true, ParameterButtons: true, StemsEq: true, LineInAux: false, Gen2: true, RemoteStems: true, JogWheel: true, APFSShadow: true, DVS: true, DVSDecks: 4, HeadphoneGain: true, MicEchoBeats: true, FaderFXKeys: true, Pads: 8, EngineStemsFX: true,
			},
		},
		{
			name:      "JP08 SC5000M",
			compat:    "inmusic,jp08\x00",
			wantBoard: "SC5000M",
			player:    true,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     false, FourDeck: true, AutoLoopKnob: true, BeatJumpPads: false,
				TrackSkipKeys: true, ParameterButtons: true, StemsEq: false, LineInAux: false, Gen2: false, RemoteStems: true, ComputerMode: true, JogWheel: false, SDHighSpeed: true, StemsFX: true, Pads: 8,
			},
		},
		{
			name:      "RMZ2 SYSTEM ONE",
			compat:    "inmusic,rmz2\x00",
			wantBoard: "SYSTEMONE",
			player:    false,
			caps: uiCapabilities{
				TrackGain: true,
				Mixer:     true, FourDeck: false, AutoLoopKnob: true, BeatJumpPads: false,
				TrackSkipKeys: true, ParameterButtons: true, StemsEq: true, LineInAux: false, Gen2: true, RemoteStems: true, JogWheel: false, APFSShadow: true, DVS: true, DVSDecks: 2, DVSMics: true, HeadphoneGain: true, MicEchoBeats: true, FaderFXKeys: true, ChannelFX: true, Pads: 8, EngineStemsFX: true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cf := filepath.Join(t.TempDir(), "compatible")
			if err := os.WriteFile(cf, []byte(tc.compat), 0o600); err != nil {
				t.Fatal(err)
			}
			deviceCompatiblePath = cf
			srv := httptest.NewServer(New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil))
			defer srv.Close()
			// Backend accepts and keeps settings compatible regardless of board.
			code, v := uiPost(t, srv.URL, "upfaderEcho=1&stemsEqMode=1&beatJumpPads=1")
			if code != 200 || !v.UpfaderEcho || !v.StemsEqMode || !v.BeatJumpPads {
				t.Fatalf("compat POST failed: code=%d %+v", code, v)
			}
			if v.Board != tc.wantBoard || v.Player != tc.player || v.Capabilities != tc.caps {
				t.Fatalf("got board=%q player=%v caps=%+v; want board=%q player=%v caps=%+v",
					v.Board, v.Player, v.Capabilities, tc.wantBoard, tc.player, tc.caps)
			}
		})
	}
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	indexHTML := string(b)
	if !strings.Contains(indexHTML, "caps.mixer!==undefined?!caps.mixer:!!v.player") {
		t.Fatal("web console missing mixer capability gate for upfaderEcho")
	}
	// Strip the 26-item MIXSTREAM_FX Beat FX catalog (which legitimately contains Engine's Beat FX named "Echo Out")
	// before asserting that Fader Echo is never mislabeled "Echo Out" anywhere else in the Web Console.
	indexWithoutFxCatalog := strings.Replace(indexHTML, "'Echo Out',", "", 1)
	if !strings.Contains(indexHTML, "tEcho:['Fader Echo','推子回音','推桿回音','Fader Echo']") || strings.Contains(indexWithoutFxCatalog, "Echo Out") {
		t.Fatal("web console must use Fader Echo everywhere")
	}
	for _, f := range hookFeatures {
		if f.Name == "dsp-guards" && strings.Contains(f.About, "Echo Out") {
			t.Fatal("dsp-guards About must use Fader Echo")
		}
	}
	if !strings.Contains(indexHTML, "v.buildTag") {
		t.Fatal("web console missing buildTag display")
	}
}

// PRIME 4 G2 and SYSTEM ONE have Fader FX buttons of their own: no Fader Echo switch in the web console.
func TestFaderEchoSwitchOnlyWithoutFaderFXButtons(t *testing.T) {
	for board, want := range map[string]bool{"PRIME4G2": true, "SYSTEMONE": true, "PRIME4": false, "PRIME4PLUS": false, "SCLIVE4": false, "SC6000": false, "": false} {
		if got := boardCapabilities(board).FaderFXKeys; got != want {
			t.Errorf("%q FaderFXKeys=%v, want %v", board, got, want)
		}
	}
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "tg('upfaderEcho').closest('.setting').hidden=!!caps.faderFxKeys||(") {
		t.Fatal("the web console offers Fader Echo on a unit that has Fader FX buttons")
	}
}

// FX Off on Track Load switches off a channel's own effect: PRIME 4, PRIME 4+ and PRIME 4 G2 have two shared units and nothing it could switch.
func TestFXOffOnLoadOnlyWithChannelFX(t *testing.T) {
	for board, want := range map[string]bool{"PRIME4": false, "PRIME4PLUS": false, "PRIME4G2": false, "SC6000": false,
		"SYSTEMONE": true, "SCLIVE4": true, "SCLIVE2": true, "PRIMEGO": true, "MIXSTREAMPRO": true, "": true} {
		if got := boardCapabilities(board).ChannelFX; got != want {
			t.Errorf("%q ChannelFX=%v, want %v", board, got, want)
		}
	}
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "tg('fxOffOnLoad').closest('.setting').hidden=caps.mixer===false||caps.channelFx===false||!!v.player;") {
		t.Fatal("the web console offers FX Off on Track Load on a unit without channel FX")
	}
}

func TestHotCueParameterStemsBoardCapabilitiesAndSettingsCopy(t *testing.T) {
	for board, want := range map[string]bool{
		"JP07": true, "JP13": true, "JC11": true,
		"JP11": false, "NH10": false,
		"SC5000": true, "PRIME4": true, "PRIMEGO": false, "MIXSTREAMPROGO": false,
	} {
		if got := boardCapabilities(board).ParameterButtons; got != want {
			t.Errorf("%s ParameterButtons=%v, want %v", board, got, want)
		}
		payload := map[string]json.RawMessage{"hotCueParameterStems": json.RawMessage("true")}
		got, skipped, err := copyUIMerge(uiSettings{}, payload, board)
		if err != nil {
			t.Fatalf("%s copy: %v", board, err)
		}
		if got.HotCueParameterStems != want || (want && len(skipped) != 0) || (!want && len(skipped) != 1) {
			t.Errorf("%s copy result=%v skipped=%v want=%v", board, got.HotCueParameterStems, skipped, want)
		}
	}
}

// A re-release (v5.4.0.5-r3) keeps the version number: About and the Web Console say which one it is.
func TestReReleaseIsShown(t *testing.T) {
	dir := t.TempDir()
	put := func(name, text string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("version.txt", "5.4.0.5\n")
	srv := httptest.NewServer(New(Config{UIDir: t.TempDir(), StateDir: t.TempDir(), VersionFile: filepath.Join(dir, "version.txt")}, nil))
	defer srv.Close()
	for tag, want := range map[string]string{"v5.4.0.5-r3": "r3", "v5.4.0.5-r12": "r12", "v5.4.0.5": "", "v5.4.0.4-r5": "", "v5.4.0.5-beta1": "", "test-475-2": "", "": ""} {
		put("bundle/release-tag", tag+"\n")
		if _, v := uiPost(t, srv.URL, ""); v.Version != "5.4.0.5" || v.Release != want {
			t.Errorf("%q: version %q release %q, want %q", tag, v.Version, v.Release, want)
		}
	}
}

func TestBuildTagStatusAndReleaseSuppression(t *testing.T) {
	oldTag, oldTrack, oldRel := BuildTag, BuildTrack, ReleaseBuild
	defer func() { BuildTag, BuildTrack, ReleaseBuild = oldTag, oldTrack, oldRel }()

	srv := httptest.NewServer(New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil))
	defer srv.Close()

	BuildTag = "sbx 085a437"
	ReleaseBuild = ""
	if _, v := uiPost(t, srv.URL, ""); v.BuildTag != "sbx 085a437" {
		t.Fatalf("expected sbx buildTag, got %q", v.BuildTag)
	}

	ReleaseBuild = "1"
	if _, v := uiPost(t, srv.URL, ""); v.BuildTag != "" {
		t.Fatalf("release build must suppress buildTag, got %q", v.BuildTag)
	}
}

func TestUISettingsFxTimeMode(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()

	// 1. Verify defaults
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.FxTimeMode != "beats" || v.FxTimeMs != 500 {
		t.Fatalf("unexpected defaults: code=%d %+v", code, v)
	}

	// 2. Update to valid non-defaults
	if code, v := uiPost(t, srv.URL, "fxTimeMode=ms&fxTimeMs=250"); code != 200 || v.FxTimeMode != "ms" || v.FxTimeMs != 250 {
		t.Fatalf("update failed: code=%d %+v", code, v)
	}

	// Verify persistence in settings.conf
	confBytes, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(confBytes)
	for _, expected := range []string{"fx_time_mode=ms", "fx_time_ms=250"} {
		if !slices.Contains(lines, expected) {
			t.Errorf("settings.conf missing %q in:\n%s", expected, string(confBytes))
		}
	}

	// 3. Reload in new server instance
	srv2 := httptest.NewServer(New(cfg, nil))
	defer srv2.Close()
	if code, v := uiPost(t, srv2.URL, ""); code != 200 || v.FxTimeMode != "ms" || v.FxTimeMs != 250 {
		t.Fatalf("reloaded settings mismatch: code=%d %+v", code, v)
	}

	// 4. Test boundary values and rejections
	badQueries := []string{
		"fxTimeMode=invalid",
		"fxTimeMode=seconds",
		"fxTimeMs=0",
		"fxTimeMs=-1",
		"fxTimeMs=4001",
		"fxTimeMs=99999",
		"fxTimeMs=notanumber",
	}
	for _, bad := range badQueries {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Errorf("expected 400 for %s, got %d", bad, code)
		}
	}

	// 5. Test valid boundary limits 10 and 4000
	if code, v := uiPost(t, srv.URL, "fxTimeMs=10"); code != 200 || v.FxTimeMs != 10 {
		t.Errorf("expected 200 for fxTimeMs=10, got %d %+v", code, v)
	}
	if code, v := uiPost(t, srv.URL, "fxTimeMs=4000"); code != 200 || v.FxTimeMs != 4000 {
		t.Errorf("expected 200 for fxTimeMs=4000, got %d %+v", code, v)
	}

	// 6. Reset back to defaults and verify omissions in settings.conf
	if code, v := uiPost(t, srv.URL, "fxTimeMode=beats&fxTimeMs=500"); code != 200 || v.FxTimeMode != "beats" || v.FxTimeMs != 500 {
		t.Fatalf("reset failed: code=%d %+v", code, v)
	}
	confBytes, _ = os.ReadFile(filepath.Join(dir, "settings.conf"))
	lines = splitLines(confBytes)
	for _, unexpected := range []string{"fx_time_mode=ms", "fx_time_ms="} {
		for _, line := range lines {
			if strings.HasPrefix(line, unexpected) {
				t.Errorf("settings.conf should not contain default %q, but has %q", unexpected, line)
			}
		}
	}
}

func TestUISettingsFxTimeFileReplacement(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	for _, tc := range []struct {
		text, mode string
		ms         int
	}{
		{"fx_time_mode=ms\nfx_time_ms=4000\n", "ms", 4000},
		{"", "beats", 500},
		{"fx_time_mode=msjunk\nfx_time_ms=125ms\n", "beats", 500},
		{"fx_time_mode=ms\nfx_time_ms=4294967295\n", "ms", 4000},
		{"fx_time_ms=0\n", "beats", 10},
		{"  fx_time_mode=ms  \r\n\tfx_time_ms=250 \r\n", "ms", 250},
		{"fx_time_ms= 250\n", "beats", 500},
		{"fx_time_mode=ms\nfx_time_ms=125\nfx_time_mode=msjunk\nfx_time_ms=125ms\n", "beats", 500},
		{"fx_time_mode=ms\nfx_time_ms=4294967296\n", "ms", 500},
	} {
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte(tc.text), 0600); err != nil {
			t.Fatal(err)
		}
		s.uiMu.Lock()
		v := s.loadUI()
		s.uiMu.Unlock()
		if v.FxTimeMode != tc.mode || v.FxTimeMs != tc.ms {
			t.Fatalf("%q: got %s/%d", tc.text, v.FxTimeMode, v.FxTimeMs)
		}
	}
}

func TestEngineLightingDefaultOffAndPersistence(t *testing.T) {
	dir := t.TempDir()
	restarts := 0
	s := New(Config{UIDir: dir, StateDir: t.TempDir(), RestartEngine: func() error { restarts++; return nil }}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	check := func(want bool) {
		t.Helper()
		s.uiMu.Lock()
		b, err := json.Marshal(s.loadUI())
		s.uiMu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		var loaded map[string]any
		if err := json.Unmarshal(b, &loaded); err != nil {
			t.Fatal(err)
		}
		if got, ok := loaded["engineLighting"]; !ok || got != want {
			t.Errorf("loadUI engineLighting: got %v (present=%v), want %v", got, ok, want)
		}
		resp, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		if got, ok := v["engineLighting"]; !ok || got != want {
			t.Errorf("GET engineLighting: got %v (present=%v), want %v", got, ok, want)
		}
	}
	check(false)
	for _, query := range []string{"engineLighting=1", "waveform=rgb"} {
		if code, _ := uiPost(t, srv.URL, query); code != 200 {
			t.Fatalf("%s: HTTP %d", query, code)
		}
		check(true)
		b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(splitLines(b), "engine_lighting=1") {
			t.Errorf("%s did not preserve engine_lighting=1", query)
		}
	}
	resp, err := http.Post(srv.URL+"/v1/enginex/ui", "application/json", strings.NewReader(`{"engineLighting":false}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("JSON Off: HTTP %d", resp.StatusCode)
	}
	check(false)
	b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "engine_lighting=1") {
		t.Error("Off left engine_lighting=1")
	}
	for _, key := range []string{"engineLighting", "engine_lighting"} {
		if code, _ := uiPost(t, srv.URL, key+"=invalid"); code != 400 {
			t.Errorf("invalid %s: HTTP %d, want 400", key, code)
		}
		if code, _ := uiPost(t, srv.URL, key+"=true"); code != 200 {
			t.Errorf("%s=true: HTTP %d", key, code)
		}
		check(true)
		if code, _ := uiPost(t, srv.URL, key+"=0"); code != 200 {
			t.Errorf("%s=0: HTTP %d", key, code)
		}
		check(false)
	}
	if restarts != 0 {
		t.Errorf("lighting caused %d Engine restarts", restarts)
	}
}

func TestSoundSwitchQuickAccessDefaultOffAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	check := func(want bool) {
		t.Helper()
		s.uiMu.Lock()
		v := s.loadUI()
		s.uiMu.Unlock()
		if v.SoundSwitchQuickAccess != want {
			t.Fatalf("loadUI soundSwitchQuickAccess=%v, want %v", v.SoundSwitchQuickAccess, want)
		}
		resp, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got["soundSwitchQuickAccess"] != want {
			t.Fatalf("GET soundSwitchQuickAccess=%v, want %v", got["soundSwitchQuickAccess"], want)
		}
	}
	check(false)
	if code, _ := uiPost(t, srv.URL, "soundSwitchQuickAccess=1"); code != 200 {
		t.Fatalf("on: HTTP %d", code)
	}
	check(true)
	b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "sound_switch_quick_access=1") {
		t.Fatalf("settings missing quick access: %s", b)
	}
	if code, _ := uiPost(t, srv.URL, "soundSwitchQuickAccess=0"); code != 200 {
		t.Fatalf("off: HTTP %d", code)
	}
	check(false)
	if code, _ := uiPost(t, srv.URL, "soundSwitchQuickAccess=invalid"); code != 400 {
		t.Fatalf("invalid: HTTP %d", code)
	}
}

func TestUISettingsBpmDecimals(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()

	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.BpmDecimals != 2 {
		t.Fatalf("unexpected default BpmDecimals: code=%d got=%d", code, v.BpmDecimals)
	}

	if code, v := uiPost(t, srv.URL, "bpmDecimals=1"); code != 200 || v.BpmDecimals != 1 {
		t.Fatalf("bpmDecimals=1 failed: code=%d got=%d", code, v.BpmDecimals)
	}
	confBytes, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(splitLines(confBytes), "bpm_decimals=1") {
		t.Fatalf("settings.conf missing bpm_decimals=1:\n%s", string(confBytes))
	}

	srv2 := httptest.NewServer(New(cfg, nil))
	defer srv2.Close()
	if code, v := uiPost(t, srv2.URL, ""); code != 200 || v.BpmDecimals != 1 {
		t.Fatalf("reloaded BpmDecimals mismatch: code=%d got=%d", code, v.BpmDecimals)
	}

	for _, bad := range []string{"bpmDecimals=0", "bpmDecimals=3", "bpmDecimals=-1", "bpmDecimals=abc", "bpmDecimals=1.5", "bpm_decimals=9"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Errorf("expected 400 for %s, got %d", bad, code)
		}
	}

	if code, v := uiPost(t, srv.URL, "bpmDecimals=2"); code != 200 || v.BpmDecimals != 2 {
		t.Fatalf("reset bpmDecimals=2 failed: code=%d got=%d", code, v.BpmDecimals)
	}
	confBytes, _ = os.ReadFile(filepath.Join(dir, "settings.conf"))
	for _, line := range splitLines(confBytes) {
		if strings.HasPrefix(line, "bpm_decimals=") {
			t.Errorf("settings.conf should omit default bpm_decimals=2, got %q", line)
		}
	}
}

// #224: disabling TIDAL must remove the stale upstream routing choice, on disk
// and in responses, whether the setting came from this UI or an older version.
func TestTidalDisabledClearsScope(t *testing.T) {
	for _, query := range []string{"sources=spotify,netease", "sources="} {
		t.Run(query, func(t *testing.T) {
			dir := t.TempDir()
			s := New(Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}, nil)
			srv := httptest.NewServer(s)
			defer srv.Close()
			uiPost(t, srv.URL, "scope=tidal")
			code, v := uiPost(t, srv.URL, query)
			if code != 200 || v.Scope != "" {
				t.Errorf("disabled scope = %q, HTTP %d", v.Scope, code)
			}
			b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
			if err != nil || strings.Contains(string(b), "scope=tidal") {
				t.Errorf("stale scope persisted: %v", err)
			}
			var status map[string]any
			tidalGet(t, srv.URL, "/v1/enginex/ui", 200, &status)
			if status["scope"] != "" {
				t.Errorf("GET stale scope = %v", status["scope"])
			}
			// A settings file written before this fix must also read safely.
			os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("scope=tidal\nsources=spotify,netease\n"), 0600)
			tidalGet(t, srv.URL, "/v1/enginex/ui", 200, &status)
			if status["scope"] != "" {
				t.Errorf("legacy scope = %v", status["scope"])
			}
		})
	}
}

func TestUIUpdateIgnoresRemovedToggleParameter(t *testing.T) {
	srv := httptest.NewServer(New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil))
	defer srv.Close()
	uiPost(t, srv.URL, "sources=tidal,spotify&scope=tidal")
	code, v := uiPost(t, srv.URL, "toggle=tidal")
	if code != 200 || v.Scope != "tidal" || !slices.Contains(v.Sources, "tidal") {
		t.Error("removed toggle parameter still changes sources")
	}
}

func TestUISettingsJogInvert(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}
	srv := httptest.NewServer(New(cfg, nil))
	defer srv.Close()

	// 1. Default off
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.JogInvertLeft || v.JogInvertRight {
		t.Fatalf("unexpected defaults: code=%d %+v", code, v)
	}

	// 2. Enable left only, then both, verify settings.conf and reload
	if code, v := uiPost(t, srv.URL, "jogInvertLeft=1"); code != 200 || !v.JogInvertLeft || v.JogInvertRight {
		t.Fatalf("left enable failed: code=%d %+v", code, v)
	}
	confBytes, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(confBytes)
	if !slices.Contains(lines, "jog_invert_left=1") || slices.Contains(lines, "jog_invert_right=1") {
		t.Fatalf("unexpected settings.conf after left enable:\n%s", string(confBytes))
	}

	if code, v := uiPost(t, srv.URL, "jogInvertRight=1"); code != 200 || !v.JogInvertLeft || !v.JogInvertRight {
		t.Fatalf("right enable failed: code=%d %+v", code, v)
	}

	srv2 := httptest.NewServer(New(cfg, nil))
	defer srv2.Close()
	if code, v := uiPost(t, srv2.URL, ""); code != 200 || !v.JogInvertLeft || !v.JogInvertRight {
		t.Fatalf("reload failed: code=%d %+v", code, v)
	}

	// 3. Reject invalid values
	for _, bad := range []string{"jogInvertLeft=maybe", "jogInvertRight=2"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Errorf("expected 400 for %s, got %d", bad, code)
		}
	}

	// 4. Reset to false omits keys from settings.conf
	if code, v := uiPost(t, srv.URL, "jogInvertLeft=0&jogInvertRight=0"); code != 200 || v.JogInvertLeft || v.JogInvertRight {
		t.Fatalf("reset failed: code=%d %+v", code, v)
	}
	confBytes, _ = os.ReadFile(filepath.Join(dir, "settings.conf"))
	for _, line := range splitLines(confBytes) {
		if strings.HasPrefix(line, "jog_invert_") {
			t.Errorf("unexpected default line in settings.conf: %q", line)
		}
	}

	// 5. Legacy 5.0.4 UI pack without ControlSurfaceModules/JogWheel.qml suppresses JogWheel capability
	pack504 := filepath.Join(dir, "packs", "en", "Skins", "EmbeddedCommon")
	if err := os.MkdirAll(pack504, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack504, "EmbeddedMain.qml"), []byte("Item{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.Capabilities.JogWheel {
		t.Fatalf("expected JogWheel=false for legacy 5.0.4 pack, got code=%d %+v", code, v.Capabilities)
	}
	pack530 := filepath.Join(dir, "packs", "en", "ControlSurfaceModules", "ControlSurfaceModules")
	if err := os.MkdirAll(pack530, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack530, "JogWheel.qml"), []byte("Item{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, ""); code != 200 || !v.Capabilities.JogWheel {
		t.Fatalf("expected JogWheel=true when 5.3.0 JogWheel.qml is present, got code=%d %+v", code, v.Capabilities)
	}

	// 6. Standalone players (JP07 SC5000, JP13 SC6000, JP08/JP14) hide JogWheel and ignore stored jog_invert_*
	oldCompat := deviceCompatiblePath
	defer func() { deviceCompatiblePath = oldCompat }()
	compatFile := filepath.Join(t.TempDir(), "compatible")
	if err := os.WriteFile(compatFile, []byte("inmusic,jp07\x00rockchip,rk3288\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = compatFile
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("jog_invert_left=1\njog_invert_right=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.Capabilities.JogWheel || v.JogInvertLeft || v.JogInvertRight {
		t.Fatalf("expected player JP07 to hide JogWheel and ignore stored jog_invert_*, got code=%d caps=%+v left=%v right=%v",
			code, v.Capabilities, v.JogInvertLeft, v.JogInvertRight)
	}
	if code, v := uiPost(t, srv.URL, "jogInvertLeft=1&jogInvertRight=1"); code != 200 || v.JogInvertLeft || v.JogInvertRight {
		t.Fatalf("expected player JP07 POST jogInvert* to stay false, got code=%d left=%v right=%v", code, v.JogInvertLeft, v.JogInvertRight)
	}
}

func TestSdHighSpeedDefaultsOffPersistsAndApplies(t *testing.T) {
	for _, board := range []string{"SC5000", "SCLIVE4", "PRIME4PLUS", "MIXSTREAMPROGO"} {
		if !boardCapabilities(board).SDHighSpeed {
			t.Fatalf("RK3288 board %s must support sdHighSpeed", board)
		}
	}
	for _, board := range []string{"PRIME4G2", "SYSTEMONE"} {
		if boardCapabilities(board).SDHighSpeed {
			t.Fatalf("RK3588 board %s must hide sdHighSpeed", board)
		}
	}

	dir := t.TempDir()
	runDir := t.TempDir()
	var calls []struct {
		enabled bool
		playing bool
	}
	pendingNext := false
	failNext := false
	cfg := Config{
		AccessToken:       "c",
		UIDir:             dir,
		StateDir:          t.TempDir(),
		SDHighSpeedRunDir: runDir,
		ApplySDHighSpeed: func(enabled, playing bool) (bool, error) {
			calls = append(calls, struct {
				enabled bool
				playing bool
			}{enabled, playing})
			if failNext {
				return false, fmt.Errorf("mmc1 error -110")
			}
			return pendingNext, nil
		},
	}
	s := New(cfg, nil)
	defer s.Close()
	audioFile := filepath.Join(runDir, "audio-activity")
	s.reclaim.audioActivityPath = audioFile
	srv := httptest.NewServer(s)
	defer srv.Close()

	// 1. Default Off, pending false
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.SdHighSpeed || v.SdHighSpeedPending || !v.Capabilities.SDHighSpeed {
		t.Fatalf("unexpected defaults: code=%d %+v", code, v)
	}

	// 1b. Without fresh QML or audio-activity telemetry, anyDeckPlaying() MUST fail closed (playing=true).
	if !s.anyDeckPlaying() {
		t.Fatal("anyDeckPlaying must fail closed when playback state is unknown")
	}

	// 2. Toggle On while confirmed idle via audio-activity persists sd_high_speed=1 and invokes apply hook with playing=false
	if err := os.WriteFile(audioFile, []byte("busy=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, "sdHighSpeed=1"); code != 200 || !v.SdHighSpeed || v.SdHighSpeedPending {
		t.Fatalf("enable failed: code=%d %+v", code, v)
	}
	if len(calls) != 1 || !calls[0].enabled || calls[0].playing {
		t.Fatalf("unexpected apply calls: %+v", calls)
	}
	confBytes, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !slices.Contains(splitLines(confBytes), "sd_high_speed=1") {
		t.Fatalf("settings.conf missing sd_high_speed=1: %q %v", string(confBytes), err)
	}

	// 3. Reload keeps sd_high_speed=1
	s2 := New(cfg, nil)
	defer s2.Close()
	srv2 := httptest.NewServer(s2)
	defer srv2.Close()
	if code, v := uiPost(t, srv2.URL, ""); code != 200 || !v.SdHighSpeed {
		t.Fatalf("reload failed: code=%d %+v", code, v)
	}

	// 4. Playing guard reports sdHighSpeedPending from state file
	pendingNext = true
	if err := os.WriteFile(filepath.Join(runDir, "sd-highspeed.state"), []byte("deferred\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, v := uiPost(t, srv.URL, "sdHighSpeed=0"); code != 200 || v.SdHighSpeed || !v.SdHighSpeedPending {
		t.Fatalf("expected sdHighSpeedPending=true when deferred: code=%d %+v", code, v)
	}
	pendingNext = false
	_ = os.Remove(filepath.Join(runDir, "sd-highspeed.state"))

	// 5. Revert on hardware apply error restores previous persisted setting
	failNext = true
	if code, _ := uiPost(t, srv.URL, "sdHighSpeed=1"); code != 500 {
		t.Fatalf("expected 500 when apply reverts, got %d", code)
	}
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.SdHighSpeed {
		t.Fatalf("setting not reverted after apply error: code=%d %+v", code, v)
	}
	failNext = false

	// 6. Reject invalid boolean values
	if code, _ := uiPost(t, srv.URL, "sdHighSpeed=maybe"); code != 400 {
		t.Fatalf("expected 400 for invalid value, got %d", code)
	}

	// 7. Web console markup includes RK3288 gate, toggle, and deferred hint
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	for _, want := range []string{`data-toggle="sdHighSpeed"`, `data-i18n="tSdHighSpeed"`, `data-i18n="sSdHighSpeed"`, `caps.sdHighSpeed===false`, `'sdHighSpeedPending'`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html missing %s", want)
		}
	}
}

func TestSpotifySourceSettingsPersistenceAndWiring(t *testing.T) {
	dir := t.TempDir()
	j := NewJobs(Pipeline{})
	defer j.Close()
	cfg := Config{UIDir: dir, StateDir: t.TempDir(), AccessToken: "fixture"}
	s := New(cfg, j)
	defer s.Close()
	if got := j.spotifySource(); got != "auto" {
		t.Fatalf("default source %q", got)
	}
	for _, source := range []string{"auto", "deezer", "netease", "beatport", "applemusic", "soundcloud"} {
		t.Run(source, func(t *testing.T) {
			for _, path := range []string{"/api/ui", "/v1/enginex/ui", "/v1/enginex/ui"} {
				req := httptest.NewRequest("POST", path+"?spotifySource="+source, nil)
				req.RemoteAddr = "127.0.0.1:1234"
				req.Header.Set("Authorization", "Bearer fixture")
				w := httptest.NewRecorder()
				s.ServeHTTP(w, req)
				if w.Code != 200 || j.spotifySource() != source {
					t.Fatalf("%s: %d %s, source %s", path, w.Code, w.Body, j.spotifySource())
				}
			}
			b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
			if err != nil || !strings.Contains(string(b), "spotify_source="+source+"\n") {
				t.Fatalf("setting not saved: %v", err)
			}
			again := New(cfg, nil)
			defer again.Close()
			if got := again.spotifySource(); got != source {
				t.Fatalf("restart source %q, want %q", got, source)
			}
		})
	}
	before, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "tidal", "AUTO", "../../etc/passwd"} {
		req := httptest.NewRequest("POST", "/v1/enginex/ui?spotifySource="+bad, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 400 {
			t.Fatalf("accepted invalid source %q: %d", bad, w.Code)
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || string(after) != string(before) {
		t.Fatal("invalid source changed settings")
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("spotify_source=invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := s.spotifySource(); got != "auto" {
		t.Fatalf("invalid saved source %q", got)
	}
}

// #289: opt-in, default Off; the pack reads it from settings.conf and the UI JSON.
func TestRestoreBpmOnUnsyncSetting(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	code, def := uiPost(t, srv.URL, "")
	if code != 200 || def.RestoreBpmOnUnsync {
		t.Fatalf("default must be Off: code=%d %+v", code, def.RestoreBpmOnUnsync)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); strings.Contains(string(b), "restore_bpm_on_unsync") {
		t.Fatalf("Off must not write the key: %q", b)
	}
	code, on := uiPost(t, srv.URL, "restoreBpmOnUnsync=1")
	if code != 200 || !on.RestoreBpmOnUnsync {
		t.Fatalf("turning it On failed: code=%d on=%v", code, on.RestoreBpmOnUnsync)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); !strings.Contains(string(b), "restore_bpm_on_unsync=1\n") {
		t.Fatalf("On must be saved for the pack: %q", b)
	}
	code, again := uiPost(t, srv.URL, "")
	if code != 200 || !again.RestoreBpmOnUnsync {
		t.Fatalf("On must persist: code=%d on=%v", code, again.RestoreBpmOnUnsync)
	}
	if code, _ = uiPost(t, srv.URL, "restoreBpmOnUnsync=maybe"); code != 400 {
		t.Fatalf("a bad value must be refused, got %d", code)
	}
	code, off := uiPost(t, srv.URL, "restoreBpmOnUnsync=0")
	if code != 200 || off.RestoreBpmOnUnsync {
		t.Fatalf("turning it Off failed: code=%d on=%v", code, off.RestoreBpmOnUnsync)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); strings.Contains(string(b), "restore_bpm_on_unsync") {
		t.Fatalf("Off must remove the key: %q", b)
	}
}

func TestGlideToOriginalSettings(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	code, def := uiPost(t, srv.URL, "")
	if code != 200 || def.GlideToOriginal || def.GlideRate != 1 {
		t.Fatalf("defaults must be Off and 1 BPM per bar: code=%d on=%v rate=%v", code, def.GlideToOriginal, def.GlideRate)
	}
	if c := conf(); strings.Contains(c, "glide_") {
		t.Fatalf("defaults must not write keys: %q", c)
	}
	code, on := uiPost(t, srv.URL, "glideToOriginal=1&glideRate=0.5")
	if code != 200 || !on.GlideToOriginal || on.GlideRate != 0.5 {
		t.Fatalf("setting On at 0.5 failed: code=%d on=%v rate=%v", code, on.GlideToOriginal, on.GlideRate)
	}
	if c := conf(); !strings.Contains(c, "glide_to_original=1\n") || !strings.Contains(c, "glide_rate=0.5\n") {
		t.Fatalf("On and the rate must be saved for the pack: %q", c)
	}
	code, again := uiPost(t, srv.URL, "")
	if code != 200 || !again.GlideToOriginal || again.GlideRate != 0.5 {
		t.Fatalf("settings must persist: code=%d on=%v rate=%v", code, again.GlideToOriginal, again.GlideRate)
	}
	for _, bad := range []string{"glideToOriginal=maybe", "glideRate=3", "glideRate=0", "glideRate=abc"} {
		if code, _ = uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s must be refused, got %d", bad, code)
		}
	}
	for _, rate := range []string{"15", "10", "5"} { // two songs that are far apart (#578)
		code, fast := uiPost(t, srv.URL, "glideRate="+rate)
		if got := fmt.Sprint(fast.GlideRate); code != 200 || got != rate || !strings.Contains(conf(), "glide_rate="+rate+"\n") {
			t.Fatalf("rate %s failed: code=%d rate=%v conf=%q", rate, code, fast.GlideRate, conf())
		}
	}
	code, off := uiPost(t, srv.URL, "glideToOriginal=0&glideRate=1")
	if code != 200 || off.GlideToOriginal || off.GlideRate != 1 {
		t.Fatalf("back to defaults failed: code=%d on=%v rate=%v", code, off.GlideToOriginal, off.GlideRate)
	}
	if c := conf(); strings.Contains(c, "glide_") {
		t.Fatalf("defaults must remove the keys: %q", c)
	}
}

func TestMixstreamPitchBendBeatJumpAndFxSlots(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()

	// Defaults: PitchBendBeatJump off, MixstreamFx = [Echo, Flanger, Delay, Phaser].
	code, def := uiPost(t, srv.URL, "")
	if code != 200 {
		t.Fatalf("GET-like empty POST failed: %d", code)
	}
	if def.PitchBendBeatJump {
		t.Fatalf("expected PitchBendBeatJump false by default, got true")
	}
	wantDefaultFx := []string{"Echo", "Flanger", "Delay", "Phaser"}
	if !slices.Equal(def.MixstreamFx, wantDefaultFx) {
		t.Fatalf("default MixstreamFx = %v, want %v", def.MixstreamFx, wantDefaultFx)
	}

	// Update PitchBendBeatJump and individual FX slots.
	code, updated := uiPost(t, srv.URL, "pitchBendBeatJump=1&mixstreamFx1=Phaser&mixstreamFx3=Echo")
	if code != 200 || !updated.PitchBendBeatJump {
		t.Fatalf("update failed: code=%d %+v", code, updated)
	}
	wantUpdatedFx := []string{"Phaser", "Flanger", "Echo", "Phaser"}
	if !slices.Equal(updated.MixstreamFx, wantUpdatedFx) {
		t.Fatalf("updated MixstreamFx = %v, want %v", updated.MixstreamFx, wantUpdatedFx)
	}

	// Reload from settings.conf on a fresh server.
	srv2 := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv2.Close()
	code, reloaded := uiPost(t, srv2.URL, "")
	if code != 200 || !reloaded.PitchBendBeatJump || !slices.Equal(reloaded.MixstreamFx, wantUpdatedFx) {
		t.Fatalf("reloaded mismatch: code=%d pitchBend=%v fx=%v", code, reloaded.PitchBendBeatJump, reloaded.MixstreamFx)
	}

	// Reject invalid FX effect name or invalid boolean. Reverb is one of the 26 Engine Beat FX now (#381).
	if code, v := uiPost(t, srv.URL, "mixstreamFx2=Reverb"); code != 200 || v.MixstreamFx[1] != "Reverb" {
		t.Fatalf("Reverb must be accepted: code=%d fx=%v", code, v.MixstreamFx)
	}
	for _, bad := range []string{"mixstreamFx2=Noise", "mixstreamFx1=BadFx", "pitchBendBeatJump=maybe"} {
		code, _ = uiPost(t, srv.URL, bad)
		if code != 400 {
			t.Fatalf("expected 400 for %q, got %d", bad, code)
		}
	}

	// Verify index.html exposes the controls gated by Mixstream capability.
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for _, want := range []string{"pitchBendBeatJump", "mixstreamFx1", "mixstreamFx4", "caps.beatJumpPads"} {
		if !strings.Contains(html, want) {
			t.Fatalf("index.html missing %q", want)
		}
	}
}

func TestFineTempoModeAndRange(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()

	code, def := uiPost(t, srv.URL, "")
	if code != 200 {
		t.Fatalf("GET-like empty POST failed: %d", code)
	}
	if def.FineTempoMode {
		t.Fatalf("expected FineTempoMode false by default, got true")
	}
	if def.FineTempoRange != 4 {
		t.Fatalf("expected FineTempoRange 4 by default, got %d", def.FineTempoRange)
	}

	code, updated := uiPost(t, srv.URL, "fineTempoMode=1&fineTempoRange=2")
	if code != 200 || !updated.FineTempoMode || updated.FineTempoRange != 2 {
		t.Fatalf("update failed: code=%d %+v", code, updated)
	}

	srv2 := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv2.Close()
	code, reloaded := uiPost(t, srv2.URL, "")
	if code != 200 || !reloaded.FineTempoMode || reloaded.FineTempoRange != 2 {
		t.Fatalf("reloaded mismatch: code=%d mode=%v range=%d", code, reloaded.FineTempoMode, reloaded.FineTempoRange)
	}

	for _, bad := range []string{"fineTempoMode=maybe", "fineTempoRange=3", "fineTempoRange=16"} {
		code, _ = uiPost(t, srv.URL, bad)
		if code != 400 {
			t.Fatalf("expected 400 for %q, got %d", bad, code)
		}
	}

	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for _, want := range []string{"fineTempoMode", "fineTempoRange"} {
		if !strings.Contains(html, want) {
			t.Fatalf("index.html missing %q", want)
		}
	}
	for _, want := range []string{"tg('fineTempoMode').closest('.setting').hidden=!isMixstream", "$('fineTempoRange').closest('.setting').hidden=!isMixstream"} {
		if !strings.Contains(html, want) {
			t.Fatalf("index.html missing Mixstream visibility guard %q", want)
		}
	}
}

func TestScopeRejectsDisabledOrUnloggedAndPreservesUnchangedConf(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{AccessToken: "code", UIDir: dir, StateDir: t.TempDir()}, nil)
	t.Cleanup(s.Close)
	s.mu.Lock()
	s.sessions["owner-deezer"] = &Session{
		ID:       "owner-deezer",
		Provider: "deezer",
		Ready:    true,
		p:        &providers.Deezer{UserID: "12345"},
		expires:  time.Now().Add(time.Hour),
	}
	s.sessions["owner-spotify"] = &Session{
		ID:       "owner-spotify",
		Provider: "spotify",
		Ready:    true,
		p:        &providers.Spotify{Token: providers.Token{AccessToken: "tok"}},
		expires:  time.Now().Add(time.Hour),
	}
	s.mu.Unlock()

	srv := httptest.NewServer(s)
	defer srv.Close()

	// Enabled + logged-in service succeeds.
	if code, v := uiPost(t, srv.URL, "sources=netease,deezer&scope=deezer&streamSortRole=bpm"); code != 200 || v.Scope != "deezer" {
		t.Fatalf("valid deezer scope: code=%d scope=%q", code, v.Scope)
	}
	confPath := filepath.Join(dir, "settings.conf")
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(confPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// Enabled but NOT logged-in service (netease) must be rejected without touching scope or settings.conf.
	if code, _ := uiPost(t, srv.URL, "scope=netease"); code != http.StatusConflict {
		t.Fatalf("unlogged netease scope: got HTTP %d, want 409", code)
	}
	// Unavailable dynamic rekordbox must be rejected without touching scope or settings.conf.
	if code, _ := uiPost(t, srv.URL, "scope=rekordbox"); code != http.StatusConflict {
		t.Fatalf("unavailable rekordbox scope: got HTTP %d, want 409", code)
	}
	// Logged-in but switched-off service (spotify) must be rejected without touching scope or settings.conf.
	if code, _ := uiPost(t, srv.URL, "scope=spotify"); code != http.StatusConflict {
		t.Fatalf("disabled spotify scope: got HTTP %d, want 409", code)
	}
	// A no-op settings POST (e.g. startup SortMenu re-sending streamSortRole=bpm) must not rewrite settings.conf.
	if code, v := uiPost(t, srv.URL, "streamSortRole=bpm"); code != 200 || v.Scope != "deezer" {
		t.Fatalf("no-op sort POST: code=%d scope=%q", code, v.Scope)
	}
	st, err := os.Stat(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ModTime().Equal(oldTime) {
		t.Fatalf("settings.conf mtime changed on rejected/no-op POSTs: got %v want %v", st.ModTime(), oldTime)
	}
	if got := s.scope(); got != "deezer" {
		t.Fatalf("scope mutated to %q, want deezer", got)
	}

	// Switching off the currently active non-TIDAL service clears scope.
	if code, v := uiPost(t, srv.URL, "sources=spotify"); code != 200 || v.Scope != "" {
		t.Fatalf("disabling active deezer scope: code=%d scope=%q", code, v.Scope)
	}
	b, err := os.ReadFile(confPath)
	if err != nil || strings.Contains(string(b), "scope=deezer") {
		t.Fatalf("disabled deezer scope persisted: %q %v", b, err)
	}

	// A legacy settings.conf with a disabled non-TIDAL scope must read empty, never the disabled service.
	if err := os.WriteFile(confPath, []byte("scope=netease\nsources=deezer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.scope(); got != "" {
		t.Fatalf("loadUI retained disabled scope=%q, want empty", got)
	}

	// Deezer with an ARL-only deemix login (no UserID) counts as logged in for both uiStatus and scope selection.
	arlState := t.TempDir()
	if err := os.WriteFile(filepath.Join(arlState, "deezer-owner.json"), []byte(`{"ARL":"0123456789abcdef0123456789abcdef"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sARL := New(Config{AccessToken: "code", UIDir: t.TempDir(), StateDir: arlState}, nil)
	t.Cleanup(sARL.Close)
	srvARL := httptest.NewServer(sARL)
	defer srvARL.Close()
	if code, v := uiPost(t, srvARL.URL, "sources=deezer&scope=deezer"); code != 200 || v.Scope != "deezer" || !slices.Contains(v.LoggedIn, "deezer") {
		t.Fatalf("ARL-only deezer scope: code=%d scope=%q loggedIn=%v", code, v.Scope, v.LoggedIn)
	}
}

func TestRbLibraryViewSetting(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{AccessToken: "tok", UIDir: dir, StateDir: dir}
	s := New(cfg, nil)
	t.Cleanup(s.Close)
	srv := httptest.NewServer(s)
	defer srv.Close()

	// Default when settings.conf has no rb_library_view key is "folders".
	if v := s.loadUI(); v.RbLibraryView != "folders" {
		t.Fatalf("default RbLibraryView = %q, want folders", v.RbLibraryView)
	}

	// Cycle through all valid values and verify persistence and default omission.
	for _, val := range []string{"merged", "device", "onelibrary", "folders"} {
		code, updated := uiPost(t, srv.URL, "rbLibraryView="+val)
		if code != 200 || updated.RbLibraryView != val {
			t.Fatalf("POST rbLibraryView=%s: code=%d got=%q", val, code, updated.RbLibraryView)
		}
		conf, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		if val == "folders" {
			if strings.Contains(string(conf), "rb_library_view=") {
				t.Fatalf("default folders should be omitted from settings.conf, got:\n%s", conf)
			}
		} else {
			if !strings.Contains(string(conf), "rb_library_view="+val) {
				t.Fatalf("settings.conf missing rb_library_view=%s:\n%s", val, conf)
			}
		}
		if reloaded := s.loadUI(); reloaded.RbLibraryView != val {
			t.Fatalf("loadUI after %s = %q, want %q", val, reloaded.RbLibraryView, val)
		}
	}

	// Invalid value in settings.conf falls back to "folders".
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("rb_library_view=bogus\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := s.loadUI(); v.RbLibraryView != "folders" {
		t.Fatalf("invalid settings.conf value gave %q, want folders", v.RbLibraryView)
	}
}

func TestStemsTargetSettingsPersistenceAndConsole(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{UIDir: dir, StateDir: t.TempDir(), AccessToken: "fixture"}
	s := New(cfg, nil)
	defer s.Close()

	// Default on both GET /v1/enginex/ui and GET /api/ui is "auto".
	for _, path := range []string{"/v1/enginex/ui", "/api/ui"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		if strings.HasPrefix(path, "/api/") {
			req.Header.Set("Authorization", "Bearer fixture")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
		var got uiSettings
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("GET %s decode: %v", path, err)
		}
		if got.StemsTarget != "auto" {
			t.Fatalf("GET %s default stemsTarget = %q, want auto", path, got.StemsTarget)
		}
	}

	// All 4 valid targets persist through both /api/ui and /v1/enginex/ui and survive restart.
	for _, target := range []string{"lan", "server", "local", "auto"} {
		t.Run(target, func(t *testing.T) {
			for _, path := range []string{"/api/ui", "/v1/enginex/ui"} {
				req := httptest.NewRequest(http.MethodPost, path+"?stemsTarget="+target, nil)
				req.RemoteAddr = "127.0.0.1:1234"
				if strings.HasPrefix(path, "/api/") {
					req.Header.Set("Authorization", "Bearer fixture")
				}
				w := httptest.NewRecorder()
				s.ServeHTTP(w, req)
				if w.Code != http.StatusOK {
					t.Fatalf("POST %s?stemsTarget=%s: %d %s", path, target, w.Code, w.Body.String())
				}
				var got uiSettings
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatalf("POST %s decode: %v", path, err)
				}
				if got.StemsTarget != target {
					t.Fatalf("POST %s stemsTarget = %q, want %q", path, got.StemsTarget, target)
				}
			}
			b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
			if err != nil || !strings.Contains(string(b), "stems_target="+target+"\n") {
				t.Fatalf("stems_target=%s not saved in settings.conf: %v\n%s", target, err, string(b))
			}
			again := New(cfg, nil)
			defer again.Close()
			again.uiMu.Lock()
			loaded := again.loadUI().StemsTarget
			again.uiMu.Unlock()
			if loaded != target {
				t.Fatalf("reloaded stemsTarget = %q, want %q", loaded, target)
			}
		})
	}

	before, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "cloud", "AUTO", "../bad"} {
		for _, path := range []string{"/api/ui", "/v1/enginex/ui"} {
			req := httptest.NewRequest(http.MethodPost, path+"?stemsTarget="+bad, nil)
			req.RemoteAddr = "127.0.0.1:1234"
			if strings.HasPrefix(path, "/api/") {
				req.Header.Set("Authorization", "Bearer fixture")
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("POST %s?stemsTarget=%q accepted: %d", path, bad, w.Code)
			}
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || string(after) != string(before) {
		t.Fatal("invalid stemsTarget modified settings.conf")
	}

	// Unknown saved value in settings.conf falls back to "auto".
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("stems_target=bogus\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.uiMu.Lock()
	fallback := s.loadUI().StemsTarget
	s.uiMu.Unlock()
	if fallback != "auto" {
		t.Fatalf("invalid saved stems_target gave %q, want auto", fallback)
	}

	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	for _, want := range []string{
		`id="stemsTarget"`,
		`data-i18n="stemsTarget"`,
		`value="auto"`,
		`value="lan"`,
		`value="server"`,
		`value="local"`,
		`caps.remoteStems===false`,
		`setVal('stemsTarget'`,
		`stemsTarget:$('stemsTarget').value`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("pkg/webui/index.html missing %s", want)
		}
	}
}

func TestPhonoOutputSettingAndBoardGate(t *testing.T) {
	oldCompat := deviceCompatiblePath
	compatPath := filepath.Join(t.TempDir(), "compatible")
	deviceCompatiblePath = compatPath
	t.Cleanup(func() { deviceCompatiblePath = oldCompat })
	setBoard := func(code string) {
		if err := os.WriteFile(compatPath, []byte("inmusic,"+strings.ToLower(code)+"\x00"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	dir := t.TempDir()
	cfg := Config{UIDir: dir, StateDir: t.TempDir(), AccessToken: "fixture"}
	s := New(cfg, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()

	// Gen-1 player board (JP07): default is "line", omitted from settings.conf.
	setBoard("JP07")
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.PhonoA != "line" || v.PhonoB != "line" {
		t.Fatalf("default phono: code=%d A=%q B=%q", code, v.PhonoA, v.PhonoB)
	}
	for _, tc := range []struct {
		query string
		wantA string
		wantB string
	}{
		{"phonoA=2mv&phonoB=5mv", "2mv", "5mv"},
		{"phono_a=10MV&phono_b=20Mv", "10mv", "20mv"},
		{"phonoA=0.316v&phonoB=1.228v", "0.316v", "1.228v"},
		{"phono_a=1.228V&phono_b=0.316V", "1.228v", "0.316v"},
		{"phonoA=line&phonoB=line", "line", "line"},
	} {
		code, v := uiPost(t, srv.URL, tc.query)
		if code != 200 || v.PhonoA != tc.wantA || v.PhonoB != tc.wantB {
			t.Fatalf("POST %s: code=%d A=%q B=%q", tc.query, code, v.PhonoA, v.PhonoB)
		}
		b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		if tc.wantA == "line" {
			if strings.Contains(string(b), "phono_a=") || strings.Contains(string(b), "phono_b=") {
				t.Fatalf("default line must be omitted from settings.conf:\n%s", b)
			}
		} else if !strings.Contains(string(b), "phono_a="+tc.wantA+"\n") || !strings.Contains(string(b), "phono_b="+tc.wantB+"\n") {
			t.Fatalf("settings.conf missing phono_a/b (%s/%s):\n%s", tc.wantA, tc.wantB, b)
		}
	}

	// Reject invalid PHONO modes with HTTP 400.
	for _, bad := range []string{"phonoA=1mv", "phonoB=on", "phono_a=line2"} {
		if code, _ := uiPost(t, srv.URL, bad); code != http.StatusBadRequest {
			t.Fatalf("invalid %s accepted with code=%d", bad, code)
		}
	}

	// Verify SC6000M (JP14) allows PHONO and settings_copy NEVER exports phonoA/phonoB.
	setBoard("JP14")
	code, v := uiPost(t, srv.URL, "phonoA=5mv&phonoB=10mv")
	if code != 200 || v.PhonoA != "5mv" || v.PhonoB != "10mv" {
		t.Fatalf("JP14 phono: code=%d A=%q B=%q", code, v.PhonoA, v.PhonoB)
	}
	exported := copyUIExport(v)
	if _, ok := exported["phonoA"]; ok {
		t.Fatal("phonoA must never be exported in settings copy")
	}
	if _, ok := exported["phonoB"]; ok {
		t.Fatal("phonoB must never be exported in settings copy")
	}

	// Strictly rejected (HTTP 400) on all-in-one consoles (JC11, NH08, JP21, JP24) AND unknown/empty board.
	for _, tc := range []struct {
		name   string
		compat string
	}{
		{"JC11 PRIME 4", "inmusic,jc11\x00"},
		{"NH08 Mixstream Pro", "inmusic,nh08\x00"},
		{"JP21 SC LIVE 4", "inmusic,jp21\x00"},
		{"JP24 PRIME 4 G2", "inmusic,jp24\x00"},
		{"empty unknown board", ""},
		{"unrecognized board", "inmusic,unknown99\x00"},
	} {
		if err := os.WriteFile(compatPath, []byte(tc.compat), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, badPost := range []string{"phonoA=5mv", "phonoB=20mv", "phono_a=2mv", "phono_b=10mv", "phonoA=0.316v", "phonoB=1.228v"} {
			if code, _ := uiPost(t, srv.URL, badPost); code != http.StatusBadRequest {
				t.Fatalf("%s POST %s: got code=%d, want 400 Bad Request", tc.name, badPost, code)
			}
		}
		// Explicitly setting "line" remains allowed cleanly.
		if code, v := uiPost(t, srv.URL, "phonoA=line&phonoB=line"); code != 200 || v.PhonoA != "line" || v.PhonoB != "line" {
			t.Fatalf("%s POST line: code=%d A=%q B=%q", tc.name, code, v.PhonoA, v.PhonoB)
		}
		// Even if settings.conf had phono_a/b on disk, GET status fails closed to "line".
		if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("phono_a=5mv\nphono_b=10mv\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		resp, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		var st uiSettings
		_ = json.NewDecoder(resp.Body).Decode(&st)
		resp.Body.Close()
		if st.PhonoA != "line" || st.PhonoB != "line" {
			t.Fatalf("%s GET leaked phono: A=%q B=%q", tc.name, st.PhonoA, st.PhonoB)
		}
	}

	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if !strings.Contains(html, "const phonoPlayers=['SC5000','SC5000M','SC6000','SC6000M']") ||
		!strings.Contains(html, "!(v.player&&phonoPlayers.includes(v.board))") {
		t.Fatal("pkg/webui/index.html must require explicit standalone player board for phono controls")
	}
}

func TestReverbOffTailSetting(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{UIDir: dir, StateDir: t.TempDir(), AccessToken: "fixture"}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()

	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.ReverbOffTail != "off" {
		t.Fatalf("default reverbOffTail: code=%d got=%q", code, v.ReverbOffTail)
	}
	for _, mode := range []string{"5-8s", "8-12s", "follow", "off"} {
		code, v := uiPost(t, srv.URL, "reverbOffTail="+mode)
		if code != 200 || v.ReverbOffTail != mode {
			t.Fatalf("POST reverbOffTail=%s: code=%d got=%q", mode, code, v.ReverbOffTail)
		}
		b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		if mode == "off" {
			if strings.Contains(string(b), "reverb_off_tail=") {
				t.Fatalf("default off must be omitted from settings.conf:\n%s", b)
			}
		} else if !strings.Contains(string(b), "reverb_off_tail="+mode+"\n") {
			t.Fatalf("settings.conf missing reverb_off_tail=%s:\n%s", mode, b)
		}
	}
	for _, bad := range []string{"reverbOffTail=99s", "reverb_off_tail=infinite"} {
		if code, _ := uiPost(t, srv.URL, bad); code != http.StatusBadRequest {
			t.Fatalf("invalid %s accepted with code=%d", bad, code)
		}
	}
}

func TestUISettingsUpgradeIgnoresLegacyHifiOutput(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "settings.conf")
	legacyConf := strings.Join([]string{
		"hifi_output=1",
		"phono_a=5mv",
		"phono_b=10mv",
		"four_deck_waveform=1",
		"four_deck_role=24",
		"paired_view=1",
		"console_decks=1",
		"share_decks=1",
		"mixstream_fx=Reverb,Crush,Brake,Roll",
		"deck_bar_action=beatjump",
		"pitch_bend_beat_jump=1",
		"color_fx_slot=reverb",
		"auto_gain=1",
		"pioneer_fx=space",
	}, "\n") + "\n"
	if err := os.WriteFile(confPath, []byte(legacyConf), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(s)
	defer srv.Close()

	code, v := uiPost(t, srv.URL, "masterLimiter=1")
	if code != 200 || !v.AutoGain || !v.MasterLimiter || v.PioneerFx != "space" || v.ColorFxSlot != "all" {
		t.Fatalf("POST after legacy settings.conf: code=%d %+v", code, v)
	}
	raw, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []string{"hifi_output", "phono_a", "phono_b", "four_deck_waveform", "four_deck_role", "paired_view", "console_decks", "share_decks", "mixstream_fx", "deck_bar_action", "pitch_bend_beat_jump", "color_fx_slot=reverb"} {
		if strings.Contains(string(raw), legacy) {
			t.Fatalf("saved settings.conf still contains pruned key %q:\n%s", legacy, raw)
		}
	}
	for _, keep := range []string{"auto_gain=1", "master_limiter=1", "pioneer_fx=space"} {
		if !strings.Contains(string(raw), keep) {
			t.Fatalf("saved settings.conf dropped valid setting %q:\n%s", keep, raw)
		}
	}
}

func TestFanModePerfProfileAndAutoGCSettings(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }

	// Defaults: fanMode=auto, perfProfile=balanced, autoGc=true (none written).
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.FanMode != "auto" || v.PerfProfile != "balanced" || !v.AutoGC {
		t.Fatalf("defaults: code=%d fan=%q perf=%q autoGc=%v", code, v.FanMode, v.PerfProfile, v.AutoGC)
	}
	for _, key := range []string{"fan_mode=", "perf_profile=", "auto_gc="} {
		if strings.Contains(conf(), key) {
			t.Fatalf("default wrote %q:\n%s", key, conf())
		}
	}

	// Update all three and verify persistence + reload.
	if code, v := uiPost(t, srv.URL, "fanMode=cool&perfProfile=performance&autoGc=0"); code != 200 || v.FanMode != "cool" || v.PerfProfile != "performance" || v.AutoGC {
		t.Fatalf("update: code=%d fan=%q perf=%q autoGc=%v", code, v.FanMode, v.PerfProfile, v.AutoGC)
	}
	for _, want := range []string{"fan_mode=cool\n", "perf_profile=performance\n", "auto_gc=0\n"} {
		if !strings.Contains(conf(), want) {
			t.Fatalf("settings.conf missing %q:\n%s", want, conf())
		}
		fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
		got := fresh.loadUI().DeckBarAction
		fresh.Close()
		if got != want {
			t.Fatalf("reload of %s = %q", want, got)
		}
		if has := strings.Contains(conf(), "deck_bar_action="+want+"\n"); has != (want != "slip") {
			t.Fatalf("%s: conf has key = %v:\n%s", want, has, conf())
		}
	}
	// JSON body form.
	req, _ := http.NewRequest("POST", srv.URL+"/v1/enginex/ui", strings.NewReader(`{"deckBarAction":"off"}`))
	req.Header.Set("Content-Type", "application/json")
	jr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var jv uiSettings
	json.NewDecoder(jr.Body).Decode(&jv)
	jr.Body.Close()
	if jr.StatusCode != 200 || jv.DeckBarAction != "off" || !strings.Contains(conf(), "deck_bar_action=off\n") {
		t.Fatalf("JSON body: code=%d %q", jr.StatusCode, jv.DeckBarAction)
	}
	// Invalid values are refused with 400 and leave the file alone.
	before := conf()
	for _, bad := range []string{"deckBarAction=Slip", "deckBarAction=bogus", "deckBarAction=", "deckBarAction=1", "deckBarAction=beat_jump", "deckBarAction=slip,off"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted with code=%d", bad, code)
		}
	}
	if conf() != before {
		t.Fatalf("a rejected write changed settings.conf:\n%s", conf())
	}
	// A stored value outside the choices loads as the default.
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "settings.conf"), []byte("deck_bar_action=sideways\n"), 0o600)
	bs := New(Config{UIDir: d, StateDir: t.TempDir()}, nil)
	defer bs.Close()
	if got := bs.loadUI().DeckBarAction; got != "slip" {
		t.Fatalf("corrupt value loaded %q", got)
	}
}

// Track Gain on Load: off by default, persists as track_gain=<dB> next to Auto-Gain without touching it.
func TestTrackGainDefaultPersistenceAndValidation(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.TrackGain != "off" || strings.Contains(conf(), "track_gain") {
		t.Fatalf("default: code=%d trackGain=%q conf=%q", code, v.TrackGain, conf())
	}
	if !slices.Equal(uiTrackGains, []string{"off", "0", "-3", "-6"}) {
		t.Fatalf("choices = %v", uiTrackGains)
	}
	// Auto-Gain (the master one) is independent: both can be on.
	uiPost(t, srv.URL, "autoGain=1")
	for _, want := range []string{"0", "-3", "-6", "off"} {
		code, v := uiPost(t, srv.URL, "trackGain="+want)
		if code != 200 || v.TrackGain != want || !v.AutoGain {
			t.Fatalf("trackGain=%s: code=%d got=%q autoGain=%v", want, code, v.TrackGain, v.AutoGain)
		}
		if got := (New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)).loadUI().TrackGain; got != want {
			t.Fatalf("reloaded %q, want %q", got, want)
		}
		if has := strings.Contains(conf(), "\ntrack_gain="+want+"\n"); has != (want != "off") {
			t.Fatalf("settings.conf for %s: %q", want, conf())
		}
		if !strings.Contains(conf(), "\nauto_gain=1\n") {
			t.Fatalf("auto_gain lost: %q", conf())
		}
	}
	uiPost(t, srv.URL, "trackGain=-3")
	before := conf()
	for _, bad := range []string{"trackGain=3", "trackGain=-9", "trackGain=", "trackGain=Off", "trackGain=-3dB", "trackGain=0.0", "trackGain=1"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted with code=%d", bad, code)
		}
	}
	if conf() != before {
		t.Fatalf("a rejected write changed settings.conf:\n%s", conf())
	}
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "settings.conf"), []byte("track_gain=-9\n"), 0o600)
	bs := New(Config{UIDir: d, StateDir: t.TempDir()}, nil)
	defer bs.Close()
	if got := bs.loadUI().TrackGain; got != "off" {
		t.Fatalf("corrupt value loaded %q", got)
	}
}

// #383: the Parameter-arrow stem action is opt-in and persists through settings.conf.
func TestHotCueParameterStemsDefaultPersistenceAndValidation(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.HotCueParameterStems || strings.Contains(conf(), "hot_cue_parameter_stems") {
		t.Fatalf("default: code=%d on=%v conf=%q", code, v.HotCueParameterStems, conf())
	}
	if code, v := uiPost(t, srv.URL, "hotCueParameterStems=1"); code != 200 || !v.HotCueParameterStems || !strings.Contains(conf(), "hot_cue_parameter_stems=1\n") {
		t.Fatalf("on: code=%d on=%v conf=%q", code, v.HotCueParameterStems, conf())
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	loaded := fresh.loadUI()
	fresh.Close()
	if loaded.FanMode != "cool" || loaded.PerfProfile != "performance" || loaded.AutoGC {
		t.Fatalf("reloaded: fan=%q perf=%q autoGc=%v", loaded.FanMode, loaded.PerfProfile, loaded.AutoGC)
	}

	// Settings copy allows all three.
	exported := copyUIExport(loaded)
	for _, k := range []string{"fanMode", "perfProfile", "autoGc"} {
		if !copyUIAllowed(k) {
			t.Fatalf("%s missing from copy allowlist", k)
		}
		if _, ok := exported[k]; !ok {
			t.Fatalf("%s missing from copy export", k)
		}
	}

	// Invalid values rejected with 400.
	for _, bad := range []string{"fanMode=turbo", "perfProfile=overclock", "autoGc=maybe"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted with code=%d", bad, code)
		}
	}

	// Returning to defaults drops keys from settings.conf.
	if code, v := uiPost(t, srv.URL, "fanMode=auto&perfProfile=balanced&autoGc=1"); code != 200 || v.FanMode != "auto" || v.PerfProfile != "balanced" || !v.AutoGC {
		t.Fatalf("reset: code=%d fan=%q perf=%q autoGc=%v", code, v.FanMode, v.PerfProfile, v.AutoGC)
	}
	for _, key := range []string{"fan_mode=", "perf_profile=", "auto_gc="} {
		if strings.Contains(conf(), key) {
			t.Fatalf("reset left %q:\n%s", key, conf())
		}
	}
}

// #381: rollHideTriplets is read by engine_ui_hook.c straight from settings.conf as roll_hide_triplets=1.
func TestRollHideTripletsDefaultPersistenceAndValidation(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	hasLine := func(line string) bool { return slices.Contains(strings.Split(conf(), "\n"), line) }

	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.RollHideTriplets || strings.Contains(conf(), "roll_hide_triplets") {
		t.Fatalf("default: code=%d on=%v conf=%q", code, v.RollHideTriplets, conf())
	}
	resp, err := http.Get(srv.URL + "/v1/enginex/ui")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	json.NewDecoder(resp.Body).Decode(&raw)
	resp.Body.Close()
	if on, ok := raw["rollHideTriplets"].(bool); !ok || on {
		t.Fatalf("GET rollHideTriplets = %v", raw["rollHideTriplets"])
	}
	uiPost(t, srv.URL, "padModeSlot1=ROLL")
	if code, v := uiPost(t, srv.URL, "rollHideTriplets=1"); code != 200 || !v.RollHideTriplets || v.PadModeSlots[0] != "ROLL" {
		t.Fatalf("On: code=%d %+v", code, v)
	}
	if !hasLine("roll_hide_triplets=1") {
		t.Fatalf("the hook reads roll_hide_triplets=1:\n%s", conf())
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	if !fresh.loadUI().RollHideTriplets {
		t.Fatal("not restored from settings.conf")
	}
	fresh.Close()
	if code, v := uiPost(t, srv.URL, "rollHideTriplets=0"); code != 200 || v.RollHideTriplets || strings.Contains(conf(), "roll_hide_triplets") {
		t.Fatalf("Off: code=%d on=%v conf=%q", code, v.RollHideTriplets, conf())
	}
	if code, v := uiPost(t, srv.URL, "rollHideTriplets=true"); code != 200 || !v.RollHideTriplets {
		t.Fatalf("true: code=%d", code)
	}
	before := conf()
	for _, bad := range []string{"rollHideTriplets=maybe", "rollHideTriplets=2", "rollHideTriplets=", "rollHideTriplets=yes"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted with code=%d", bad, code)
		}
	}
	if conf() != before {
		t.Fatalf("a rejected write changed settings.conf:\n%s", conf())
	}
}

// #381, #573: padModeSlots are four slots, each one of eleven pad modes; both the list and padModeSlot1..4 are accepted.
func TestPadModeSlotsDefaultPersistenceAndValidation(t *testing.T) {
	choices := []string{"Default", "CUES", "LOOPS", "AUTO", "ROLL", "SLICER", "FIXED", "SAMPLER", "STEMS", "BEAT_JUMP", "CUSTOM"}
	if !slices.Equal(uiPadModeSlotChoices, choices) || !slices.Equal(uiPadModeSlotDefaults, []string{"Default", "Default", "Default", "Default"}) {
		t.Fatalf("choices %v defaults %v", uiPadModeSlotChoices, uiPadModeSlotDefaults)
	}
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	reload := func() []string {
		fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
		defer fresh.Close()
		return fresh.loadUI().PadModeSlots
	}

	if code, v := uiPost(t, srv.URL, ""); code != 200 || !slices.Equal(v.PadModeSlots, uiPadModeSlotDefaults) || strings.Contains(conf(), "pad_mode_slots") {
		t.Fatalf("default: code=%d slots=%v conf=%q", code, v.PadModeSlots, conf())
	}
	resp, err := http.Get(srv.URL + "/v1/enginex/ui")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	json.NewDecoder(resp.Body).Decode(&raw)
	resp.Body.Close()
	if got, _ := raw["padModeSlots"].([]any); len(got) != 4 || got[0] != "Default" {
		t.Fatalf("GET padModeSlots = %v", raw["padModeSlots"])
	}
	// Every mode is accepted in every slot.
	for slot := 1; slot <= 4; slot++ {
		for _, mode := range choices {
			if code, v := uiPost(t, srv.URL, fmt.Sprintf("padModeSlot%d=%s", slot, mode)); code != 200 || v.PadModeSlots[slot-1] != mode {
				t.Fatalf("slot %d %s: code=%d %v", slot, mode, code, v.PadModeSlots)
			}
		}
	}
	// The combined form replaces all four and is written comma-separated, in slot order.
	want := []string{"CUES", "LOOPS", "AUTO", "ROLL"}
	if code, v := uiPost(t, srv.URL, "padModeSlots="+strings.Join(want, ",")); code != 200 || !slices.Equal(v.PadModeSlots, want) {
		t.Fatalf("combined: code=%d %v", code, v.PadModeSlots)
	}
	if !slices.Contains(strings.Split(conf(), "\n"), "pad_mode_slots=CUES,LOOPS,AUTO,ROLL") || !slices.Equal(reload(), want) {
		t.Fatalf("persistence:\n%s", conf())
	}
	// One slot changes only that slot (and neighbouring settings are untouched).
	uiPost(t, srv.URL, "rollHideTriplets=1&pioneerFx=dub_echo")
	code, v := uiPost(t, srv.URL, "padModeSlot3=STEMS")
	if code != 200 || !slices.Equal(v.PadModeSlots, []string{"CUES", "LOOPS", "STEMS", "ROLL"}) || !v.RollHideTriplets || v.PioneerFx != "dub_echo" {
		t.Fatalf("single slot: code=%d %+v", code, v)
	}
	// Wrong counts and unknown or differently cased modes are refused with 400 and change nothing.
	before := conf()
	for _, bad := range []string{
		"padModeSlots=CUES,LOOPS,AUTO", "padModeSlots=CUES,LOOPS,AUTO,ROLL,SLICER", "padModeSlots=", "padModeSlots=CUES,LOOPS,AUTO,nope",
		"padModeSlots=cues,loops,auto,roll", "padModeSlot1=Hot%20Cue", "padModeSlot2=cues", "padModeSlot4=", "padModeSlot1=CUES,LOOPS",
		"padModeSlots=CUES,LOOPS,AUTO,ROLL&padModeSlot2=bogus",
	} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted with code=%d", bad, code)
		}
	}
	if conf() != before {
		t.Fatalf("a rejected write changed settings.conf:\n%s", conf())
	}
	// Back to the defaults drops the key. A stored list of the wrong length or with an unknown mode loads as the defaults.
	if code, v := uiPost(t, srv.URL, "padModeSlots=Default,Default,Default,Default"); code != 200 || !slices.Equal(v.PadModeSlots, uiPadModeSlotDefaults) || strings.Contains(conf(), "pad_mode_slots") {
		t.Fatalf("defaults: code=%d %v conf=%q", code, v.PadModeSlots, conf())
	}
	for _, bad := range []string{"pad_mode_slots=CUES,LOOPS", "pad_mode_slots=CUES,LOOPS,AUTO,Hot Cue", "pad_mode_slots="} {
		d := t.TempDir()
		os.WriteFile(filepath.Join(d, "settings.conf"), []byte(bad+"\n"), 0o600)
		bs := New(Config{UIDir: d, StateDir: t.TempDir()}, nil)
		got := bs.loadUI().PadModeSlots
		bs.Close()
		if !slices.Equal(got, uiPadModeSlotDefaults) {
			t.Fatalf("%q loaded %v", bad, got)
		}
	}
}

func TestColorFxSlotsMatrixAndGitHubMirrorSettings(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }

	// Defaults: all 4 Color FX buttons stock (cfx_slots omitted), githubMirror=auto (omitted).
	if code, v := uiPost(t, srv.URL, ""); code != 200 || !slices.Equal(v.ColorFxSlots, []string{"stock", "stock", "stock", "stock"}) || v.GitHubMirror != "auto" {
		t.Fatalf("defaults: code=%d slots=%v mirror=%q", code, v.ColorFxSlots, v.GitHubMirror)
	}
	if strings.Contains(conf(), "cfx_slots=") || strings.Contains(conf(), "github_mirror=") {
		t.Fatalf("defaults written unexpectedly:\n%s", conf())
	}

	// Update per-button slots individually + githubMirror=gh-proxy.
	if code, v := uiPost(t, srv.URL, "colorFxSlotFilter=spiral&colorFxSlotEcho=dub_echo&colorFxSlotWash=space&colorFxSlotNoise=off&githubMirror=gh-proxy"); code != 200 ||
		!slices.Equal(v.ColorFxSlots, []string{"spiral", "dub_echo", "space", "stock"}) || v.GitHubMirror != "gh-proxy" {
		t.Fatalf("per-button update: code=%d slots=%v mirror=%q", code, v.ColorFxSlots, v.GitHubMirror)
	}
	if !strings.Contains(conf(), "cfx_slots=spiral,dub_echo,space,stock\n") || !strings.Contains(conf(), "github_mirror=gh-proxy\n") {
		t.Fatalf("settings.conf missing cfx_slots/github_mirror:\n%s", conf())
	}
	// Reload from disk.
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	loaded := fresh.loadUI()
	fresh.Close()
	if !slices.Equal(loaded.ColorFxSlots, []string{"spiral", "dub_echo", "space", "stock"}) || loaded.GitHubMirror != "gh-proxy" {
		t.Fatalf("reloaded mismatch: slots=%v mirror=%q", loaded.ColorFxSlots, loaded.GitHubMirror)
	}

	// Combined update (including new DJM/rekordbox Pioneer FX: jet, crush, low_cut_echo, mobius_saw, pitch) and invalid rejections.
	if code, v := uiPost(t, srv.URL, "colorFxSlots=jet,crush,low_cut_echo,mobius_saw&githubMirror=off"); code != 200 ||
		!slices.Equal(v.ColorFxSlots, []string{"jet", "crush", "low_cut_echo", "mobius_saw"}) || v.GitHubMirror != "off" {
		t.Fatalf("combined update (new FX): code=%d slots=%v mirror=%q", code, v.ColorFxSlots, v.GitHubMirror)
	}
	if code, v := uiPost(t, srv.URL, "colorFxSlots=pitch,pitch_echo,slip_roll,none&githubMirror=off"); code != 200 ||
		!slices.Equal(v.ColorFxSlots, []string{"pitch", "pitch_echo", "slip_roll", "stock"}) || v.GitHubMirror != "off" {
		t.Fatalf("combined update (pitch): code=%d slots=%v mirror=%q", code, v.ColorFxSlots, v.GitHubMirror)
	}
	for _, bad := range []string{"colorFxSlots=spiral,dub_echo", "colorFxSlots=spiral,bogus,space,stock", "colorFxSlotFilter=reverb", "githubMirror=invalid"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Fatalf("%s accepted with code=%d", bad, code)
		}
	}

	// Reset to stock/auto drops both keys from settings.conf.
	if code, v := uiPost(t, srv.URL, "colorFxSlots=stock,stock,stock,stock&githubMirror=auto"); code != 200 ||
		!slices.Equal(v.ColorFxSlots, []string{"stock", "stock", "stock", "stock"}) || v.GitHubMirror != "auto" {
		t.Fatalf("reset: code=%d slots=%v mirror=%q", code, v.ColorFxSlots, v.GitHubMirror)
	}
	if strings.Contains(conf(), "cfx_slots=") || strings.Contains(conf(), "github_mirror=") {
		t.Fatalf("reset left keys in settings.conf:\n%s", conf())
	}
}

// Verify PRIME 4+ web console offers Color FX, 4-Button Matrix, GitHub Mirror, Fan Mode, Performance Profile,
// Auto GC, Reclaim RAM, Roll/Pad Mode slots, health-strip badges, and clean copy with no pruned controls or stale strings.
func TestUIIndexPRIME4PlusControlsAndPolish(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for _, want := range []string{
		`<title>EngineX OS · PRIME 4+</title>`,
		`id="healthStrip"`,
		`id="pioneerFx"`,
		`id="colorFxSlot"`,
		`id="cfxMatrix"`,
		`id="cfxSlotFilter"`,
		`id="cfxSlotEcho"`,
		`id="cfxSlotWash"`,
		`id="cfxSlotNoise"`,
		`id="cfxResetBtn"`,
		`id="githubMirror"`,
		`id="fanMode"`,
		`id="perfProfile"`,
		`data-toggle="autoSched"`,
		`data-toggle="autoGc"`,
		`id="reclaimBtn"`,
		`id="sataBadge"`,
		`id="thermalBadge"`,
		`id="ramBadge"`,
		`id="xrunBadge"`,
		`data-toggle="rollHideTriplets"`,
		`id="padModeSlot1"`,
		`id="padModeSlot4"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html missing %s", want)
		}
	}
	for _, gone := range []string{
		`id="phonoA"`, `id="phonoB"`, `id="deckBarAction"`, `id="mixstreamFx1"`, `data-toggle="pitchBendBeatJump"`,
		`<option value="reverb"`, `5.3.0`, `writing to the SD library`, `写入 SD 曲库`,
		`(#74)`, `(#159)`, `(#197)`, `(#152)`, `(#77)`, `(#206)`, `(#336)`, `(#207)`,
		`hfd_sweep_fx`, `hfd_aux_input`, `hfd_four_deck`, `hfd_phono_out`,
	} {
		if strings.Contains(html, gone) {
			t.Errorf("index.html still contains pruned/stale %q", gone)
		}
	}
	if n := strings.Count(html, "hfd_shadow_paused_follow:["); n != 1 {
		t.Errorf("hfd_shadow_paused_follow defined %d times, want 1", n)
	}
	for _, mode := range uiPioneerFxModes {
		if !strings.Contains(html, `<option value="`+mode+`"`) {
			t.Errorf("pioneerFx mode %q not offered in index.html", mode)
		}
	}
	for _, slot := range uiColorFxSlots {
		if !strings.Contains(html, `<option value="`+slot+`"`) {
			t.Errorf("colorFxSlot %q not offered in index.html", slot)
		}
	}
	for _, mode := range uiFanModes {
		if !strings.Contains(html, `<option value="`+mode+`"`) {
			t.Errorf("fanMode %q not offered in index.html", mode)
		}
	}
	for _, prof := range uiPerfProfiles {
		if !strings.Contains(html, `<option value="`+prof+`"`) {
			t.Errorf("perfProfile %q not offered in index.html", prof)
		}
	}
	for _, mirror := range uiGitHubMirrors {
		if !strings.Contains(html, `<option value="`+mirror+`"`) {
			t.Errorf("githubMirror %q not offered in index.html", mirror)
		}
	}
	pads := make([]string, 0, len(uiPadModeSlotChoices))
	for _, mode := range uiPadModeSlotChoices {
		pads = append(pads, "['"+mode+"','pad")
	}
	padLine := html[strings.Index(html, "const PAD_MODES="):]
	padLine = padLine[:strings.Index(padLine, "\n")]
	if n := strings.Count(padLine, "['"); n != len(uiPadModeSlotChoices) {
		t.Errorf("PAD_MODES offers %d modes, want %d", n, len(uiPadModeSlotChoices))
	}
	for _, p := range pads {
		if !strings.Contains(padLine, p) {
			t.Errorf("PAD_MODES lacks %s", p)
		}
	}
	keys := []string{
		"tPioneerFx", "sPioneerFx", "cfxOff", "tColorFxSlot", "sColorFxSlot", "cfxSlotAll",
		"tCfxMatrix", "sCfxMatrix", "cfxReset", "cfxStock",
		"tGhMirror", "sGhMirror", "ghMirrorAuto", "ghMirrorOff",
		"sataFree", "xrunBadge", "thermalBadge", "ramBadge",
		"tFanMode", "sFanMode", "fanAuto", "fanCool", "fanQuiet", "fanMax",
		"tPerfProfile", "sPerfProfile", "perfBalanced", "perfPerformance", "perfCool",
		"tAutoGc", "sAutoGc", "tReclaimRam", "sReclaimRam", "reclaimBtn", "memHealthSummary", "reclaimDone", "reclaimDonePlaying",
		"tRollHideTriplets", "sRollHideTriplets", "sPadModeSlot",
		"tPadModeSlot1", "tPadModeSlot2", "tPadModeSlot3", "tPadModeSlot4", "padDefault", "padCues", "padLoops", "padAuto", "padRoll", "padSlicer", "padFixed", "padSampler", "padStems", "padBeatJump",
	}
	// Every new key has all four languages (en, zh-Hans, zh-Hant, es).
	keys := []string{"tDeckBarAction", "sDeckBarAction", "deckBarSlip", "deckBarBeatJump", "deckBarOff", "tRollHideTriplets", "sRollHideTriplets", "sPadModeSlot",
		"tPadModeSlot1", "tPadModeSlot2", "tPadModeSlot3", "tPadModeSlot4", "padDefault", "padCues", "padLoops", "padAuto", "padRoll", "padSlicer", "padFixed", "padSampler", "padStems", "padBeatJump", "padCustom"}
	for _, k := range keys {
		line := ""
		for _, l := range strings.Split(html, "\n") {
			if strings.HasPrefix(l, k+":[") {
				line = l
			}
		}
		if line == "" {
			t.Errorf("no translation entry for %s", k)
			continue
		}
		if n := strings.Count(line, "','") + 1; n != 4 {
			t.Errorf("%s has %d of 4 languages", k, n)
		}
	}
	for _, line := range strings.Split(html, "\n") {
		if strings.HasPrefix(line, "sRollHideTriplets:[") {
			for _, want := range []string{"1/4T", "1/2T", "1T"} {
				if strings.Count(line, want) != 4 {
					t.Errorf("sRollHideTriplets must mention %s in every language", want)
				}
			}
		}
		if strings.HasPrefix(line, "thermalSensorErr:[") {
			if n := strings.Count(line, "','") + 1; n != 4 {
				t.Errorf("thermalSensorErr has %d of 4 languages", n)
			}
		}
	}
	for _, want := range []string{
		"function safeHref(",
		"v.tempValid===false",
		"t('thermalSensorErr'",
		"b.disabled=true;try{const r=await post('system/reclaim')",
		"finally{b.disabled=false}",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html missing Round 2 hardening %q", want)
		}
	}
}

func TestRound2ColorFxClearsPioneerFxAndApiUIIncludesFeaturesOff(t *testing.T) {
	dir := t.TempDir()
	s := New(Config{AccessToken: "secret", UIDir: dir, StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()

	// 1. Set legacy pioneerFx=spiral, then edit a single colorFxSlotFilter ->
	// pioneerFx MUST be cleared to "off" so reverting that slot to stock does not resurrect spiral!
	if code, v := uiPost(t, srv.URL, "pioneerFx=spiral"); code != 200 || v.PioneerFx != "spiral" {
		t.Fatalf("set pioneerFx=spiral: code=%d got=%q", code, v.PioneerFx)
	}
	if code, v := uiPost(t, srv.URL, "colorFxSlotFilter=dub_echo"); code != 200 || v.PioneerFx != "off" || v.ColorFxSlots[0] != "dub_echo" {
		t.Fatalf("edit colorFxSlotFilter did not clear pioneerFx: code=%d pioneerFx=%q slots=%v", code, v.PioneerFx, v.ColorFxSlots)
	}
	if code, v := uiPost(t, srv.URL, "colorFxSlotFilter=stock"); code != 200 || v.PioneerFx != "off" || !slices.Equal(v.ColorFxSlots, []string{"stock", "stock", "stock", "stock"}) {
		t.Fatalf("reset colorFxSlotFilter resurrected pioneerFx: code=%d pioneerFx=%q slots=%v", code, v.PioneerFx, v.ColorFxSlots)
	}

	// 2. GET /api/ui MUST include "featuresOff" array (matching /v1/enginex/ui).
	req, _ := http.NewRequest("GET", srv.URL+"/api/ui", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["featuresOff"]; !ok {
		t.Fatalf("GET /api/ui response missing featuresOff key: %v", raw)
	}
}

// #438: uiUpdate saves stream_sort_order in lower case, but a settings.conf edited by hand (or written
// by another build) may hold "DESC" or " Desc "; loadUI used to drop those and fall back to "asc", so
// the list ordered the wrong way round. The role already accepted any case.
func TestLoadUINormalizesTheStreamSortOrderOfAHandEditedFile(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{" DESC ", "desc"}, {"Desc", "desc"}, {"\tdesc", "desc"}, {"desc", "desc"},
		{"ASC", "asc"}, {" Asc", "asc"}, {"asc", "asc"},
		// What is not an order still leaves the default, and the role beside it is read as before.
		{"sideways", "asc"}, {"", "asc"}, {"descending", "asc"},
	} {
		t.Run(strings.TrimSpace(tc.raw+"|"+tc.want), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("stream_sort_role= BPM \nstream_sort_order="+tc.raw+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			t.Cleanup(s.Close)
			s.uiMu.Lock()
			v := s.loadUI()
			s.uiMu.Unlock()
			if v.StreamSortOrder != tc.want {
				t.Fatalf("stream_sort_order=%q loaded as %q, want %q", tc.raw, v.StreamSortOrder, tc.want)
			}
			if v.StreamSortRole != "bpm" {
				t.Fatalf("the role beside it was read as %q", v.StreamSortRole)
			}
		})
	}
}

// #448: toggling rollHideTriplets off must prompt for and trigger an Engine restart so
// the static RollEntry table reverts from straight-only back to stock triplets.
func TestRollHideTripletsRestartPromptAndEndpoint(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	if !strings.Contains(html, "e.dataset.toggle==='rollHideTriplets'") {
		t.Fatalf("index.html data-toggle handler must include rollHideTriplets in restart prompt")
	}

	dir := t.TempDir()
	restarts := 0
	srv := httptest.NewServer(New(Config{
		UIDir:         dir,
		StateDir:      t.TempDir(),
		RestartEngine: func() error { restarts++; return nil },
	}, nil))
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }

	if code, v := uiPost(t, srv.URL, "rollHideTriplets=1&restart=1"); code != 200 || !v.RollHideTriplets || restarts != 1 {
		t.Fatalf("enable+restart: code=%d on=%v restarts=%d", code, v.RollHideTriplets, restarts)
	}
	if !strings.Contains(conf(), "roll_hide_triplets=1") {
		t.Fatalf("expected roll_hide_triplets=1 in settings.conf, got %q", conf())
	}
	if code, v := uiPost(t, srv.URL, "rollHideTriplets=0&restart=1"); code != 200 || v.RollHideTriplets || restarts != 2 {
		t.Fatalf("disable+restart: code=%d on=%v restarts=%d", code, v.RollHideTriplets, restarts)
	}
	if strings.Contains(conf(), "roll_hide_triplets") {
		t.Fatalf("expected roll_hide_triplets cleared from settings.conf, got %q", conf())
	}
}

func TestPlayerLoadPolicies(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(New(Config{UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.FxOffOnLoad || v.ReadOnlyMedia != "normal" {
		t.Fatalf("unexpected defaults: code=%d fx=%v ro=%q", code, v.FxOffOnLoad, v.ReadOnlyMedia)
	}
	for _, q := range []string{"fxOffOnLoad=invalid", "readOnlyMedia=invalid"} {
		if code, _ := uiPost(t, srv.URL, q); code != 400 {
			t.Fatal(q, code)
		}
	}
	if code, v := uiPost(t, srv.URL, "fxOffOnLoad=1&readOnlyMedia=always"); code != 200 || v.ReadOnlyMedia != "always" {
		t.Fatalf("always failed: code=%d ro=%q", code, v.ReadOnlyMedia)
	}
	fresh := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
	defer fresh.Close()
	if v := fresh.loadUI(); !v.FxOffOnLoad || v.ReadOnlyMedia != "always" {
		t.Fatalf("policies lost on restart: fx=%v ro=%q", v.FxOffOnLoad, v.ReadOnlyMedia)
	}
	if code, v := uiPost(t, srv.URL, "readOnlyMedia=normal"); code != 200 || v.ReadOnlyMedia != "normal" || !v.FxOffOnLoad {
		t.Fatalf("normal failed or clobbered fx: code=%d ro=%q fx=%v", code, v.ReadOnlyMedia, v.FxOffOnLoad)
	}
	if code, v := uiPost(t, srv.URL, "readOnlyMedia=ask"); code != 200 || v.ReadOnlyMedia != "ask" || !v.FxOffOnLoad {
		t.Fatalf("ask failed or clobbered fx: code=%d ro=%q fx=%v", code, v.ReadOnlyMedia, v.FxOffOnLoad)
	}
	// Legacy boolean API values still map cleanly (1 -> always, 0 -> normal).
	if code, v := uiPost(t, srv.URL, "readOnlyMedia=1"); code != 200 || v.ReadOnlyMedia != "always" {
		t.Fatalf("legacy 1 failed: code=%d ro=%q", code, v.ReadOnlyMedia)
	}
	if code, v := uiPost(t, srv.URL, "readOnlyMedia=0"); code != 200 || v.ReadOnlyMedia != "normal" || !v.FxOffOnLoad {
		t.Fatalf("legacy 0 failed: code=%d ro=%q fx=%v", code, v.ReadOnlyMedia, v.FxOffOnLoad)
	}
}

func TestAppleMusicNativeFallbackStatus(t *testing.T) {
	s := New(Config{UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	for _, enabled := range []bool{false, true, false} {
		if enabled {
			s.appleMusic.SetHelper("https://helper.invalid", "", "fixture-only-token")
		} else {
			s.appleMusic.SetHelper("", "", "")
		}
		resp, err := http.Get(srv.URL + "/v1/enginex/ui")
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		var v struct {
			Helper *bool `json:"amHelperConfigured"`
		}
		if err != nil || json.Unmarshal(b, &v) != nil || v.Helper == nil || *v.Helper != enabled || strings.Contains(string(b), "helper.invalid") || strings.Contains(string(b), "fixture-only-token") {
			t.Fatalf("expected helper availability %t without endpoint or credentials", enabled)
		}
	}
}

func TestJogNudgeCurveAndMaxSetting(t *testing.T) {
	origCompat := deviceCompatiblePath
	t.Cleanup(func() { deviceCompatiblePath = origCompat })

	// 1. Standalone player (SC6000 / JP13): defaults, round-trip, invalid rejection, settings_copy export.
	dir := t.TempDir()
	compat := filepath.Join(dir, "compatible")
	if err := os.WriteFile(compat, []byte("inmusic,jp13\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = compat

	srv := httptest.NewServer(New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()

	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.JogNudgeCurve != "stock" || v.JogNudgeMax != "100" {
		t.Fatalf("unexpected defaults on JP13: code=%d curve=%q max=%q", code, v.JogNudgeCurve, v.JogNudgeMax)
	}
	for _, q := range []string{"jogNudgeCurve=invalid", "jogNudgeMax=250", "jogNudgeMax=0"} {
		if code, _ := uiPost(t, srv.URL, q); code != 400 {
			t.Fatalf("expected 400 for %s, got %d", q, code)
		}
	}
	if code, v := uiPost(t, srv.URL, "jogNudgeCurve=cdj&jogNudgeMax=150"); code != 200 || v.JogNudgeCurve != "cdj" || v.JogNudgeMax != "150" {
		t.Fatalf("set cdj/150 failed: code=%d curve=%q max=%q", code, v.JogNudgeCurve, v.JogNudgeMax)
	}
	conf, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !slices.Contains(splitLines(conf), "jog_nudge_curve=cdj") || !slices.Contains(splitLines(conf), "jog_nudge_max=150") {
		t.Fatalf("settings.conf missing jog_nudge_*: %q %v", string(conf), err)
	}
	// Reload persists across server restart and exports in copyUIExport.
	fresh := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	defer fresh.Close()
	loaded := fresh.loadUI()
	if loaded.JogNudgeCurve != "cdj" || loaded.JogNudgeMax != "150" {
		t.Fatalf("lost on reload: curve=%q max=%q", loaded.JogNudgeCurve, loaded.JogNudgeMax)
	}
	exported := copyUIExport(loaded)
	if string(exported["jogNudgeCurve"]) != `"cdj"` || string(exported["jogNudgeMax"]) != `"150"` {
		t.Fatalf("expected jogNudge* in copyUIExport, got %s %s", exported["jogNudgeCurve"], exported["jogNudgeMax"])
	}
	if !copyUISupported("jogNudgeCurve", "SC6000") || !copyUISupported("jogNudgeMax", "SC5000M") {
		t.Fatal("jogNudge* must be supported on player boards")
	}
	if copyUISupported("jogNudgeCurve", "PRIME4") || copyUISupported("jogNudgeMax", "SCLIVE4") {
		t.Fatal("jogNudge* must be skipped on non-player boards")
	}

	// 2. Non-player console (SCLIVE4 / JP21): rejects non-default curve/max and clamps stored values to stock.
	dir2 := t.TempDir()
	compat2 := filepath.Join(dir2, "compatible")
	if err := os.WriteFile(compat2, []byte("inmusic,jp21\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = compat2
	if err := os.WriteFile(filepath.Join(dir2, "settings.conf"), []byte("jog_nudge_curve=cdj\njog_nudge_max=200\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv2 := httptest.NewServer(New(Config{AccessToken: "c", UIDir: dir2, StateDir: t.TempDir()}, nil))
	defer srv2.Close()
	if code, v := uiPost(t, srv2.URL, ""); code != 200 || v.JogNudgeCurve != "stock" || v.JogNudgeMax != "100" {
		t.Fatalf("console must clamp jogNudge* to stock/100: code=%d curve=%q max=%q", code, v.JogNudgeCurve, v.JogNudgeMax)
	}
	for _, q := range []string{"jogNudgeCurve=cdj", "jogNudgeMax=150"} {
		if code, _ := uiPost(t, srv2.URL, q); code != 400 {
			t.Fatalf("console must reject %s with 400, got %d", q, code)
		}
	}
}

func TestSrcModeSetting(t *testing.T) {
	origCompat := deviceCompatiblePath
	t.Cleanup(func() { deviceCompatiblePath = origCompat })

	// 1. Standalone player (SC5000M / JP08): default sinc omitted from settings.conf, cubic round-trips, invalid 400.
	dir := t.TempDir()
	compat := filepath.Join(dir, "compatible")
	if err := os.WriteFile(compat, []byte("inmusic,jp08\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = compat

	srv := httptest.NewServer(New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()

	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.SrcMode != "sinc" {
		t.Fatalf("unexpected default srcMode on JP08: code=%d mode=%q", code, v.SrcMode)
	}
	for _, q := range []string{"srcMode=invalid", "srcMode=minphase", "src_mode=2"} {
		if code, _ := uiPost(t, srv.URL, q); code != 400 {
			t.Fatalf("expected 400 for %s, got %d", q, code)
		}
	}
	if code, v := uiPost(t, srv.URL, "srcMode=cubic"); code != 200 || v.SrcMode != "cubic" {
		t.Fatalf("set cubic failed: code=%d mode=%q", code, v.SrcMode)
	}
	conf, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !slices.Contains(splitLines(conf), "src_mode=cubic") {
		t.Fatalf("settings.conf missing src_mode=cubic: %q %v", string(conf), err)
	}
	fresh := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	defer fresh.Close()
	loaded := fresh.loadUI()
	if loaded.SrcMode != "cubic" {
		t.Fatalf("lost srcMode on reload: %q", loaded.SrcMode)
	}
	// Going back to a version that does not know the value: Sinc, and the rest of the file is read.
	back := t.TempDir()
	if err := os.WriteFile(filepath.Join(back, "settings.conf"), []byte("src_mode=from-a-later-version\nwaveform=rgb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	older := New(Config{AccessToken: "c", UIDir: back, StateDir: t.TempDir()}, nil)
	defer older.Close()
	if v := older.loadUI(); v.SrcMode != "sinc" || v.Waveform != "rgb" {
		t.Fatalf("unknown srcMode in the file: %q, waveform %q", v.SrcMode, v.Waveform)
	}
	exported := copyUIExport(loaded)
	if string(exported["srcMode"]) != `"cubic"` {
		t.Fatalf("expected srcMode in copyUIExport, got %s", exported["srcMode"])
	}
	if !copyUISupported("srcMode", "SC5000M") || !copyUISupported("srcMode", "SC6000") {
		t.Fatal("srcMode must be supported on player boards")
	}
	if copyUISupported("srcMode", "PRIME4") || copyUISupported("srcMode", "SCLIVE4") {
		t.Fatal("srcMode must be skipped on non-player boards")
	}
	// 48 kHz without a resampler (#464) is the third choice.
	if code, v := uiPost(t, srv.URL, "srcMode=direct"); code != 200 || v.SrcMode != "direct" {
		t.Fatalf("set direct failed: code=%d mode=%q", code, v.SrcMode)
	}
	conf, err = os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || !slices.Contains(splitLines(conf), "src_mode=direct") {
		t.Fatalf("settings.conf missing src_mode=direct: %q %v", string(conf), err)
	}
	// Switching back to stock sinc omits src_mode= from settings.conf.
	if code, v := uiPost(t, srv.URL, "srcMode=sinc"); code != 200 || v.SrcMode != "sinc" {
		t.Fatalf("reset to sinc failed: code=%d mode=%q", code, v.SrcMode)
	}
	conf, err = os.ReadFile(filepath.Join(dir, "settings.conf"))
	if err != nil || strings.Contains(string(conf), "src_mode=") {
		t.Fatalf("default sinc must be omitted from settings.conf: %q %v", string(conf), err)
	}

	// 2. Non-player console (PRIME4 / JC11): rejects cubic with 400 and clamps stored cubic to sinc.
	dir2 := t.TempDir()
	compat2 := filepath.Join(dir2, "compatible")
	if err := os.WriteFile(compat2, []byte("inmusic,jc11\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	deviceCompatiblePath = compat2
	if err := os.WriteFile(filepath.Join(dir2, "settings.conf"), []byte("src_mode=cubic\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv2 := httptest.NewServer(New(Config{AccessToken: "c", UIDir: dir2, StateDir: t.TempDir()}, nil))
	defer srv2.Close()
	if code, v := uiPost(t, srv2.URL, ""); code != 200 || v.SrcMode != "sinc" {
		t.Fatalf("console must clamp srcMode to sinc: code=%d mode=%q", code, v.SrcMode)
	}
	for _, mode := range []string{"cubic", "direct"} {
		if code, _ := uiPost(t, srv2.URL, "srcMode="+mode); code != 400 {
			t.Fatalf("console must reject srcMode=%s with 400, got %d", mode, code)
		}
	}
}

// newModsSettledServer is New after its startup Mod resume has finished. That runs in the background and
// rebuilds the overlays from the enabled Mods (none in a test), so a folder a test makes by hand before it
// ran would be removed under the test. Its removal of the stale folder planted here says it is done.
func newModsSettledServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	overlay := filepath.Join(cfg.UIDir, "mods-keyboard-overlay")
	if err := os.MkdirAll(overlay, 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(cfg, nil)
	waitFor(t, "the startup Mod resume", func() bool {
		_, err := os.Stat(overlay)
		return errors.Is(err, os.ErrNotExist)
	})
	return s
}

func TestKeyboardLayoutSetting(t *testing.T) {
	dir := t.TempDir()
	s := newModsSettledServer(t, Config{UIDir: dir, StateDir: t.TempDir()})
	defer s.Close()
	srv := httptest.NewServer(s)
	defer srv.Close()
	conf := func() string {
		b, err := os.ReadFile(filepath.Join(dir, "settings.conf"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if code, v := uiPost(t, srv.URL, ""); code != 200 || v.KeyboardLayout != "en_US" {
		t.Fatalf("default keyboardLayout: code=%d got=%q", code, v.KeyboardLayout)
	}
	if code, _ := uiPost(t, srv.URL, "keyboardLayout=de_DE"); code != 400 {
		t.Fatalf("invalid keyboardLayout expected 400, got %d", code)
	}
	if code, _ := uiPost(t, srv.URL, "keyboardLayout=ru_RU"); code != 400 {
		t.Fatalf("Russian without its Mod expected 400, got %d", code)
	}
	for _, locale := range []string{"ru_RU", "he_IL"} {
		if err := os.MkdirAll(filepath.Join(dir, "mods-keyboard-overlay", locale), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, layout := range []string{"ru_RU", "he_IL"} {
		if code, v := uiPost(t, srv.URL, "keyboardLayout="+layout); code != 200 || v.KeyboardLayout != layout {
			t.Fatalf("set %s: code=%d got=%q", layout, code, v.KeyboardLayout)
		}
		if !strings.Contains(conf(), "keyboard_layout="+layout+"\n") {
			t.Fatalf("expected keyboard_layout=%s in settings.conf, got %q", layout, conf())
		}
		fresh := newModsSettledServer(t, Config{UIDir: dir, StateDir: t.TempDir()})
		for _, locale := range []string{"ru_RU", "he_IL"} {
			if err := os.MkdirAll(filepath.Join(dir, "mods-keyboard-overlay", locale), 0755); err != nil {
				fresh.Close()
				t.Fatal(err)
			}
		}
		if got := fresh.loadUI().KeyboardLayout; got != layout {
			fresh.Close()
			t.Fatalf("reload %s: got %q", layout, got)
		}
		fresh.Close()
	}
	if err := os.RemoveAll(filepath.Join(dir, "mods-keyboard-overlay")); err != nil {
		t.Fatal(err)
	}
	if code, _ := uiPost(t, srv.URL, "keyboardLayout=he_IL"); code != 400 {
		t.Fatalf("Hebrew after its Mod is disabled expected 400, got %d", code)
	}
	for _, locale := range []string{"ru_RU", "he_IL"} {
		if err := os.MkdirAll(filepath.Join(dir, "mods-keyboard-overlay", locale), 0755); err != nil {
			t.Fatal(err)
		}
	}
	exported := copyUIExport(uiSettings{KeyboardLayout: "he_IL", KeyboardLayouts: []string{"en_US", "ru_RU", "he_IL"}, BpmDecimals: 2, LedBrightness: 100, UIScale: 100})
	merged, _, err := copyUIMerge(uiSettings{KeyboardLayout: "en_US", KeyboardLayouts: []string{"en_US", "ru_RU", "he_IL"}, BpmDecimals: 2, LedBrightness: 100, UIScale: 100}, exported, "")
	if err != nil || merged.KeyboardLayout != "he_IL" {
		t.Fatalf("copyUI round-trip: got=%q err=%v", merged.KeyboardLayout, err)
	}
	if code, v := uiPost(t, srv.URL, "keyboardLayout=en_US"); code != 200 || v.KeyboardLayout != "en_US" {
		t.Fatalf("reset en_US: code=%d got=%q", code, v.KeyboardLayout)
	}
	if strings.Contains(conf(), "keyboard_layout=") {
		t.Fatalf("expected keyboard_layout omitted for en_US, got %q", conf())
	}
}

// The analyze button of the player's playlist browser is off unless it was switched on: for a new player, and for
// one that updates with a settings file from before the key.
func TestAnalyzePlaylistIsOffByDefault(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "settings.conf")
	load := func() uiSettings {
		return New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI()
	}
	if load().AnalyzePlaylist {
		t.Fatal("on without a settings file")
	}
	for _, old := range []string{"lang=en\nanalysis_engine=engine\n", "lang=en\nanalysis_engine=beatgridx\nauto_analyze=1\n", "analyze_playlist=\n", "analyze_playlist=0\n"} {
		if err := os.WriteFile(conf, []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		if load().AnalyzePlaylist {
			t.Fatalf("on with %q", old)
		}
	}
	srv := httptest.NewServer(New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil))
	defer srv.Close()
	if code, v := uiPost(t, srv.URL, "analyzePlaylist=1"); code != 200 || !v.AnalyzePlaylist || !load().AnalyzePlaylist {
		t.Fatalf("switch on: %d %+v", code, v)
	}
	if b, _ := os.ReadFile(conf); !strings.Contains(string(b), "\nanalyze_playlist=1\n") {
		t.Fatalf("not saved as the player reads it: %q", b)
	}
	if code, v := uiPost(t, srv.URL, "analyzePlaylist=0"); code != 200 || v.AnalyzePlaylist || load().AnalyzePlaylist {
		t.Fatalf("switch off: %d %+v", code, v)
	}
	if code, _ := uiPost(t, srv.URL, "analyzePlaylist=yes"); code != 400 {
		t.Fatalf("bad value: %d", code)
	}
}
