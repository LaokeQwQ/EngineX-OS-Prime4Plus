package webui

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func TestR1PeerDecksEnforceLANPeer(t *testing.T) {
	s, _ := newTestServer(t)
	defer s.Close()

	wavPath := filepath.Join(t.TempDir(), "deck1.wav")
	createSyntheticWav(t, wavPath, 44100, 100)
	s.shadow.mu.Lock()
	s.shadow.own = []deckState{{Deck: 1, Key: "k1", Path: wavPath}}
	s.shadow.mu.Unlock()

	endpoints := []struct {
		path    string
		handler func(http.ResponseWriter, *http.Request)
		deck    string
	}{
		{"/peer/decks", s.peerDecksGet, ""},
		{"/peer/decks/1/audio?key=k1", s.peerAudioGet, "1"},
		{"/peer/decks/1/art?key=k1", s.peerArtGet, "1"},
		{"/peer/decks/1/perf?key=k1", s.peerPerfGet, "1"},
		{"/peer/decks/1/display?key=k1", s.peerDisplayGet, "1"},
	}

	for _, ep := range endpoints {
		// Public IP hitting handler directly -> 403.
		req := httptest.NewRequest(http.MethodGet, ep.path, nil)
		req.RemoteAddr = "8.8.8.8:1234"
		if ep.deck != "" {
			req.SetPathValue("n", ep.deck)
		}
		w := httptest.NewRecorder()
		ep.handler(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s from public IP: got %d, want 403", ep.path, w.Code)
		}

		// Relayed tunnel header -> 403 on handler, 404 through ServeHTTP.
		req = httptest.NewRequest(http.MethodGet, ep.path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Cf-Ray", "abc")
		if ep.deck != "" {
			req.SetPathValue("n", ep.deck)
		}
		w = httptest.NewRecorder()
		ep.handler(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s with Cf-Ray on handler: got %d, want 403", ep.path, w.Code)
		}

		req = httptest.NewRequest(http.MethodGet, ep.path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Cf-Ray", "abc")
		w = httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s with Cf-Ray on ServeHTTP: got %d, want 404", ep.path, w.Code)
		}

		// ForwardHandler always hides /peer/*.
		req = httptest.NewRequest(http.MethodGet, ep.path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		w = httptest.NewRecorder()
		s.ForwardHandler().ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s on ForwardHandler: got %d, want 404", ep.path, w.Code)
		}
	}

	// Private LAN IP is accepted.
	req := httptest.NewRequest(http.MethodGet, "/peer/decks", nil)
	req.RemoteAddr = "192.168.1.50:5555"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("/peer/decks from LAN IP: got %d, want 200", w.Code)
	}
}

func TestR1RemoteMountsSecurity(t *testing.T) {
	mockMountCapabilities(t)
	origLoop := nasAllowLoopback.Load()
	nasAllowLoopback.Store(false)
	t.Cleanup(func() { nasAllowLoopback.Store(origLoop) })

	mockRunner := &mockSystemRunner{outputs: make(map[string][]byte)}
	SetSystemRunner(mockRunner.Run)
	defer SetSystemRunner(nil)

	mediaDir := t.TempDir()
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: mediaDir}, nil)
	defer s.Close()

	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.handleMounts(w, httptest.NewRequest(http.MethodPost, "/api/mounts", strings.NewReader(body)))
		return w
	}

	badCases := []struct {
		name string
		body string
	}{
		{"custom mountPoint", `{"name":"ok","protocol":"smb","host":"192.168.1.10","remotePath":"share","mountPoint":"/etc"}`},
		{"traversal name", `{"name":"../escape","protocol":"smb","host":"192.168.1.10","remotePath":"share"}`},
		{"leading dash host", `{"name":"ok","protocol":"sftp","host":"-oProxyCommand=id","remotePath":"/music"}`},
		{"loopback SSRF", `{"name":"ok","protocol":"smb","host":"127.0.0.1","remotePath":"share"}`},
		{"localhost SSRF", `{"name":"ok","protocol":"smb","host":"localhost","remotePath":"share"}`},
		{"link-local SSRF", `{"name":"ok","protocol":"smb","host":"169.254.169.254","remotePath":"share"}`},
		{"comma in password", `{"name":"ok","protocol":"smb","host":"192.168.1.10","remotePath":"share","username":"u","password":"a,rw"}`},
		{"newline in username", `{"name":"ok","protocol":"smb","host":"192.168.1.10","remotePath":"share","username":"u\npassword=x"}`},
		{"leading dash username", `{"name":"ok","protocol":"sftp","host":"192.168.1.10","remotePath":"/music","username":"-oProxyCommand=id"}`},
	}
	for _, tc := range badCases {
		w := post(tc.body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d (%s), want 400", tc.name, w.Code, w.Body.String())
		}
	}
	if len(mockRunner.commands) != 0 {
		t.Fatalf("rejected mount requests ran commands: %v", mockRunner.commands)
	}

	// Valid CIFS mount must pass credentials= file instead of plaintext password in argv.
	w := post(`{"name":"SafeSMB","protocol":"smb","host":"192.168.1.10","remotePath":"music","username":"dj","password":"supersecret"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("valid smb: got %d (%s)", w.Code, w.Body.String())
	}
	foundCIFS := false
	for _, cmd := range mockRunner.commands {
		joined := strings.Join(cmd, " ")
		if strings.Contains(joined, "supersecret") {
			t.Fatalf("CIFS password leaked in command argv: %q", cmd)
		}
		if len(cmd) >= 3 && cmd[0] == "mount" && cmd[1] == "-t" && cmd[2] == "cifs" {
			foundCIFS = true
			if !strings.Contains(joined, "credentials=") {
				t.Fatalf("CIFS mount missing credentials= option: %q", cmd)
			}
		}
	}
	if !foundCIFS {
		t.Fatal("expected mount -t cifs command")
	}

	// unmountRemote refuses arbitrary paths outside MediaRoot.
	badMount := RemoteMount{Name: "x", MountPoint: "/etc"}
	if err := s.unmountRemote(context.Background(), &badMount); err == nil {
		t.Fatal("unmountRemote accepted /etc")
	}

	// mountTracks skips unmounted share directories.
	shareDir := filepath.Join(mediaDir, "SafeSMB")
	_ = os.MkdirAll(shareDir, 0o755)
	_ = os.WriteFile(filepath.Join(shareDir, "Track.mp3"), []byte("mp3"), 0o644)
	origMounted := mountedAt
	mountedAt = func(string) bool { return false }
	defer func() { mountedAt = origMounted }()
	refs, err := s.mountTracks(context.Background(), RemoteMount{ID: "1", Name: "SafeSMB", MountPoint: shareDir})
	if err != nil || len(refs) != 0 {
		t.Fatalf("unmounted share returned refs=%d err=%v, want 0", len(refs), err)
	}
}

func TestR1SamplerLoopHardening(t *testing.T) {
	mediaDir := t.TempDir()
	outsideDir := t.TempDir()
	stateDir := t.TempDir()

	outsideWav := filepath.Join(outsideDir, "outside.wav")
	createSyntheticWav(t, outsideWav, 44100, 44100)
	symlinkEscape := filepath.Join(mediaDir, "USB1", "escape.wav")
	_ = os.MkdirAll(filepath.Dir(symlinkEscape), 0o755)
	_ = os.Symlink(outsideWav, symlinkEscape)

	nonAudio := filepath.Join(mediaDir, "USB1", "secret.txt")
	_ = os.WriteFile(nonAudio, []byte("not audio"), 0o644)

	validWav := filepath.Join(mediaDir, "USB1", "valid.wav")
	createSyntheticWav(t, validWav, 44100, 88200)

	guard := resourceguard.New(resourceguard.Config{Disabled: true})
	jobs := NewJobs(Pipeline{Guard: guard})
	s := New(Config{StateDir: stateDir, UIDir: t.TempDir(), MediaRoot: mediaDir}, jobs)
	defer s.Close()

	call := func(body map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		s.handleSamplerLoopToPad(w, httptest.NewRequest(http.MethodPost, "/api/sampler/loop-to-pad", bytes.NewReader(b)))
		return w
	}

	// Reject outside path, symlink escape, non-audio file, and out-of-range deck/pad/sampleRate/duration.
	badReqs := []map[string]any{
		{"deck": 1, "pad": 1, "trackPath": outsideWav, "inSample": 0, "outSample": 1000, "sampleRate": 44100},
		{"deck": 1, "pad": 1, "trackPath": symlinkEscape, "inSample": 0, "outSample": 1000, "sampleRate": 44100},
		{"deck": 1, "pad": 1, "trackPath": nonAudio, "inSample": 0, "outSample": 1000, "sampleRate": 44100},
		{"deck": 5, "pad": 1, "trackPath": validWav, "inSample": 0, "outSample": 1000, "sampleRate": 44100},
		{"deck": 1, "pad": 17, "trackPath": validWav, "inSample": 0, "outSample": 1000, "sampleRate": 44100},
		{"deck": 1, "pad": 1, "trackPath": validWav, "inSample": 0, "outSample": 1000, "sampleRate": 1000},
		{"deck": 1, "pad": 1, "trackPath": validWav, "inSample": 0, "outSample": 1000, "sampleRate": 500000},
		{"deck": 1, "pad": 1, "trackPath": validWav, "inSample": 0, "outSample": 44100 * 61, "sampleRate": 44100},
	}
	for i, req := range badReqs {
		w := call(req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("bad req #%d: got %d (%s), want 400", i, w.Code, w.Body.String())
		}
	}

	// Succeed once to populate output WAV.
	w := call(map[string]any{"deck": 1, "pad": 1, "trackPath": validWav, "inSample": 0, "outSample": 1000, "sampleRate": 44100})
	if w.Code != http.StatusOK {
		t.Fatalf("valid slice: got %d (%s)", w.Code, w.Body.String())
	}
	var resp LoopToPadResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	origBytes, err := os.ReadFile(resp.Path)
	if err != nil {
		t.Fatal(err)
	}

	// Low free space -> 507 and existing output preserved untouched.
	origFree := samplerFreeSpace
	samplerFreeSpace = func(string) (int64, int64, bool, error) { return 1024, 1 << 30, false, nil }
	defer func() { samplerFreeSpace = origFree }()
	w = call(map[string]any{"deck": 1, "pad": 1, "trackPath": validWav, "inSample": 0, "outSample": 1000, "sampleRate": 44100})
	if w.Code != http.StatusInsufficientStorage {
		t.Fatalf("low space: got %d (%s), want 507", w.Code, w.Body.String())
	}
	afterBytes, _ := os.ReadFile(resp.Path)
	if !bytes.Equal(origBytes, afterBytes) {
		t.Fatal("existing pad WAV was modified on low-space refusal")
	}
}

func TestR1NASHTTPClientReuseAndNoWholeBodyTimeout(t *testing.T) {
	orig := nasAllowLoopback.Load()
	nasAllowLoopback.Store(false)
	t.Cleanup(func() { nasAllowLoopback.Store(orig) })

	s, _ := newTestServer(t)
	c1 := s.nasHTTPClient()
	c2 := s.nasHTTPClient()
	if c1.Transport != c2.Transport {
		t.Fatal("nasHTTPClient allocated a new Transport instead of reusing Server.nasTransport")
	}
	if c1.Timeout != 0 {
		t.Fatalf("nasHTTPClient Timeout = %v, want 0 (no whole-body cutoff)", c1.Timeout)
	}
	tr, ok := c1.Transport.(*http.Transport)
	if !ok || tr.ResponseHeaderTimeout != 30*time.Second {
		t.Fatalf("unexpected transport or ResponseHeaderTimeout: %#v", c1.Transport)
	}
	s.Close()
	s.nasTransportMu.Lock()
	cleared := s.nasTransport == nil
	s.nasTransportMu.Unlock()
	if !cleared {
		t.Fatal("Server.Close() did not clear nasTransport")
	}
}

func TestR1ShadowOwnAtAndProlinkShareRace(t *testing.T) {
	s, _ := newTestServer(t)
	defer s.Close()

	// Startup deck post with masterPress=1 while paused must NOT count as a fresh MASTER press (hadOwn=false).
	body := `[{"deck":1,"master":true,"playing":false,"masterPress":1,"bpm":128}]`
	w := httptest.NewRecorder()
	s.decksPost(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/decks", strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("decksPost: %d", w.Code)
	}
	s.shadow.mu.Lock()
	if s.shadow.ownMasterPress != 1 || s.shadow.ownAt.IsZero() {
		s.shadow.mu.Unlock()
		t.Fatalf("unexpected startup shadow state: press=%d ownAt=%v", s.shadow.ownMasterPress, s.shadow.ownAt)
	}
	s.shadow.mu.Unlock()

	// Concurrent ProlinkShare toggles and consoleLineLanes/cdjDisplayDeck calls must be race-free.
	dev := prolink.Device{Number: 1, Name: "CDJ-3000", Address: "192.168.1.30", TrackID: 42, SourcePlayer: 1, SourceSlot: 3}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			s.uiMu.Lock()
			v := s.loadUI()
			v.ProlinkShare = i%2 == 0
			_ = s.saveUI(v, true)
			s.uiMu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		now := time.Now()
		for i := 0; i < 40; i++ {
			_, _ = s.cdjDisplayDeck(dev, 3, true, "", []prolink.Device{dev}, now)
			_ = s.consoleLineLanes(now, []int{3})
		}
	}()
	wg.Wait()
}

func TestR1CloseWaitGroupAndTokenClearedRace(t *testing.T) {
	origProbe := lanStemsProbe
	lanStemsProbe = func(ctx context.Context, _ *stems.LANState, _ time.Duration) (stems.LANState, bool) {
		return stems.LANState{}, false
	}
	t.Cleanup(func() { lanStemsProbe = origProbe })

	s, _ := newTestServer(t)
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			s.scheduleLANStemsProbe(nil, false)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			s.triggerPeerServersRefresh()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			s.loadAppleMusicHelper()
			s.appleMusicHelperMu.Lock()
			_ = s.appleMusicHelperTokenCleared
			s.appleMusicHelperMu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		time.Sleep(2 * time.Millisecond)
		s.Close()
	}()
	wg.Wait()
}

func TestR1ModsUploadLimitsAndFreeSpace(t *testing.T) {
	base := t.TempDir()
	s := New(Config{StateDir: filepath.Join(base, "state"), UIDir: filepath.Join(base, "ui")}, nil)
	defer s.Close()

	// 1. Archive with > 512 entries must be rejected with 400.
	var many bytes.Buffer
	gz := gzip.NewWriter(&many)
	tw := tar.NewWriter(gz)
	for i := 0; i < modMaxArchiveEntries+2; i++ {
		name := fmt.Sprintf("f%04d.txt", i)
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 0})
	}
	_ = tw.Close()
	_ = gz.Close()

	req := httptest.NewRequest(http.MethodPost, "/v1/enginex/mods/upload", bytes.NewReader(many.Bytes()))
	req.Header.Set("Content-Type", "application/gzip")
	w := httptest.NewRecorder()
	s.handleModsUpload(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("too many entries: got %d (%s), want 400", w.Code, w.Body.String())
	}

	// 2. Valid small archive refused with 507 when free space is below reserve.
	var small bytes.Buffer
	gz2 := gzip.NewWriter(&small)
	tw2 := tar.NewWriter(gz2)
	manifest := `{"id":"space-test","qmlFiles":{"view.qml":"Views/Space.qml"}}`
	_ = tw2.WriteHeader(&tar.Header{Name: "mod.json", Mode: 0o644, Size: int64(len(manifest))})
	_, _ = tw2.Write([]byte(manifest))
	_ = tw2.WriteHeader(&tar.Header{Name: "view.qml", Mode: 0o644, Size: 7})
	_, _ = tw2.Write([]byte("Item {}"))
	_ = tw2.Close()
	_ = gz2.Close()

	origFree := modsFreeSpace
	modsFreeSpace = func(string) (int64, int64, bool, error) { return 1024, 1 << 30, false, nil }
	defer func() { modsFreeSpace = origFree }()

	req = httptest.NewRequest(http.MethodPost, "/v1/enginex/mods/upload", bytes.NewReader(small.Bytes()))
	req.Header.Set("Content-Type", "application/gzip")
	w = httptest.NewRecorder()
	s.handleModsUpload(w, req)
	if w.Code != http.StatusInsufficientStorage {
		t.Fatalf("low space mod upload: got %d (%s), want 507", w.Code, w.Body.String())
	}
}

func TestR1BroadcastHotCuesTrackMetadataAndProlinkExport(t *testing.T) {
	// 1. SetBroadcastEnabled validates before persisting.
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	s.RegisterBroadcastRoutes()
	defer s.Close()
	badCfg := `{"enabled":false,"protocol":"invalid-proto"}`
	if err := os.WriteFile(s.broadcastConfigPath(), []byte(badCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBroadcastEnabled(true); err == nil {
		t.Fatal("SetBroadcastEnabled(true) accepted invalid saved config")
	}
	if b, _ := os.ReadFile(s.broadcastConfigPath()); strings.Contains(string(b), `"enabled":true`) || strings.Contains(string(b), `"enabled": true`) {
		t.Fatalf("failed SetBroadcastEnabled persisted enabled=true: %s", b)
	}

	// 2. handleHotCuesPost propagates m.db write error as 409 instead of returning 200 OK.
	mediaDir := t.TempDir()
	driveDir := filepath.Join(mediaDir, "BROKEN_USB")
	dbDir := filepath.Join(driveDir, "Engine Library", "Database2")
	_ = os.MkdirAll(dbDir, 0o755)
	_ = os.WriteFile(filepath.Join(dbDir, "m.db"), []byte("not a valid sqlite database file"), 0o644)
	s2 := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: mediaDir}, nil)
	defer s2.Close()
	hcBody := `{"drive":"BROKEN_USB","trackId":1,"index":0,"label":"Drop","color":"#E53935"}`
	w := httptest.NewRecorder()
	s2.handleHotCues(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/hotcues", strings.NewReader(hcBody)))
	if w.Code != http.StatusConflict {
		t.Fatalf("corrupt m.db hotcue sync: got %d (%s), want 409", w.Code, w.Body.String())
	}

	// 3. findTrackID escapes SQL LIKE wildcards ('_' and '%').
	mdDrive := filepath.Join(mediaDir, "META_USB")
	mdDBDir := filepath.Join(mdDrive, "Engine Library", "Database2")
	_ = os.MkdirAll(mdDBDir, 0o755)
	db, err := sql.Open("sqlite", filepath.Join(mdDBDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT);
		INSERT INTO Track VALUES (10, '../Music/trackX1.mp3', 'trackX1.mp3');`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := findTrackID(context.Background(), mdDrive, "file:///media/META_USB/Music/track_1.mp3", ""); err == nil {
		t.Fatal("findTrackID matched trackX1.mp3 via unescaped '_' LIKE wildcard")
	}

	// 4. POST /v1/enginex/prolink?export=1 and ?export=0 work cleanly, conflicting flags return 400.
	w = httptest.NewRecorder()
	s.prolinkPost(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/prolink?export=1", nil))
	if w.Code != http.StatusOK || !s.ProlinkShareEnabled() {
		t.Fatalf("?export=1 failed: code=%d share=%v body=%s", w.Code, s.ProlinkShareEnabled(), w.Body.String())
	}
	w = httptest.NewRecorder()
	s.prolinkPost(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/prolink?share=1&export=0", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("conflicting ?share=1&export=0: got %d, want 400", w.Code)
	}
	w = httptest.NewRecorder()
	s.prolinkPost(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/prolink?export=0", nil))
	if w.Code != http.StatusOK || s.ProlinkShareEnabled() {
		t.Fatalf("?export=0 failed: code=%d share=%v", w.Code, s.ProlinkShareEnabled())
	}
}

func TestR1AuthKeyCloudflareTunnelAndCap(t *testing.T) {
	s := New(Config{AccessToken: "123456", StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()

	// Attacker via Cloudflare Tunnel fails 5 times -> only attacker IP is locked out.
	for i := 0; i < authMaxFails; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/ui", nil)
		req.RemoteAddr = "127.0.0.1:44444"
		req.Header.Set("Cf-Ray", "ray-1")
		req.Header.Set("Cf-Connecting-Ip", "203.0.113.10")
		s.tryCode(req, "000000")
	}
	attackerReq := httptest.NewRequest(http.MethodGet, "/api/ui", nil)
	attackerReq.RemoteAddr = "127.0.0.1:44445"
	attackerReq.Header.Set("Cf-Ray", "ray-2")
	attackerReq.Header.Set("Cf-Connecting-Ip", "203.0.113.10")
	if !s.isAuthLocked(attackerReq) {
		t.Fatal("attacker CF IP should be locked out")
	}

	ownerReq := httptest.NewRequest(http.MethodGet, "/api/ui", nil)
	ownerReq.RemoteAddr = "127.0.0.1:44446"
	ownerReq.Header.Set("Cf-Ray", "ray-3")
	ownerReq.Header.Set("Cf-Connecting-Ip", "203.0.113.99")
	if ok, locked := s.tryCode(ownerReq, "123456"); !ok || locked {
		t.Fatalf("owner CF IP was locked out by attacker: ok=%v locked=%v", ok, locked)
	}

	// Non-loopback client cannot spoof Cf-Connecting-Ip to bypass rate limiting.
	spoofReq := httptest.NewRequest(http.MethodGet, "/api/ui", nil)
	spoofReq.RemoteAddr = "192.168.1.77:9999"
	spoofReq.Header.Set("Cf-Ray", "fake")
	spoofReq.Header.Set("Cf-Connecting-Ip", "198.51.100.1")
	if got := authKey(spoofReq); got != "192.168.1.77" {
		t.Fatalf("non-loopback client spoofed authKey: got %q, want 192.168.1.77", got)
	}

	// Map stays strictly capped at 4096 entries even with fresh non-expired entries.
	for i := 0; i < 4200; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/ui", nil)
		req.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1234", (i>>16)&0xff, (i>>8)&0xff, i&0xff)
		s.tryCode(req, "000000")
	}
	s.authMu.Lock()
	n := len(s.authFails)
	s.authMu.Unlock()
	if n > 4096 {
		t.Fatalf("authFails exceeded cap: %d > 4096", n)
	}
}

func TestR1BrowseCacheDropTOCTOU(t *testing.T) {
	c := newBrowseCache(t.TempDir())
	started := make(chan struct{})
	release := make(chan struct{})
	key := browseKey("deezer", "s1", "lists", "")

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.get(context.Background(), key, func(context.Context) (browseData, error) {
			close(started)
			<-release
			return browseData{Lists: []providers.Playlist{{ID: "p1", Title: "Pl"}}}, nil
		})
	}()
	<-started
	c.drop(key)
	close(release)
	<-done

	if _, err := os.Stat(filepath.Join(c.dir, key+".json")); !os.IsNotExist(err) {
		t.Fatalf("dropped browse cache key was resurrected on disk: err=%v", err)
	}
}

func TestR1UpdateLockFreeAndCleanup(t *testing.T) {
	started := make(chan struct{})
	unblock := make(chan struct{})
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-unblock
		w.WriteHeader(http.StatusNotFound)
	}))
	defer gh.Close()

	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), GitHubURL: gh.URL}, nil)
	s.RegisterTunnelRoutes()

	done := make(chan struct{})
	go func() {
		defer close(done)
		w := httptest.NewRecorder()
		s.update(w, httptest.NewRequest(http.MethodGet, "/v1/enginex/update", nil))
	}()
	<-started

	// Must not block while checkRelease is waiting on GitHub.
	progDone := make(chan struct{})
	go func() {
		s.setUpdateProgress(0.5, "", false)
		close(progDone)
	}()
	select {
	case <-progDone:
	case <-time.After(time.Second):
		close(unblock)
		t.Fatal("setUpdateProgress deadlocked/blocked behind updateMu during checkRelease")
	}
	close(unblock)
	<-done

	// Schedule a tidal track save timer and verify Close() cancels it and cleans tunnelRoutesRegistered.
	s.tidal.mu.Lock()
	s.tidal.scheduleSave()
	hadTimer := s.tidal.saveTimer != nil
	s.tidal.mu.Unlock()
	if !hadTimer {
		t.Fatal("expected saveTimer to be scheduled")
	}
	s.Close()
	if _, ok := tunnelRoutesRegistered.Load(s); ok {
		t.Fatal("Server.Close() did not delete tunnelRoutesRegistered entry")
	}
	s.tidal.mu.Lock()
	closed := s.tidal.savesClosed
	timer := s.tidal.saveTimer
	s.tidal.mu.Unlock()
	if !closed || timer != nil {
		t.Fatalf("tidalGateway.close() did not mark closed or clear timer: closed=%v timer=%v", closed, timer)
	}
}

func TestR1StreamMIMETypesAndCaches(t *testing.T) {
	// 1. validCompleteJPEG checks.
	if !validCompleteJPEG(testJPEG) {
		t.Fatal("validCompleteJPEG rejected valid JPEG")
	}
	if validCompleteJPEG(testJPEG[:len(testJPEG)/2]) {
		t.Fatal("validCompleteJPEG accepted truncated JPEG")
	}
	if validCompleteJPEG([]byte("\xff\xd8\xff\xe0 signature only")) {
		t.Fatal("validCompleteJPEG accepted header-only JPEG")
	}

	// 2. StreamingAccounts.json cache hits and invalidates on update.
	accPath := filepath.Join(t.TempDir(), "StreamingAccounts.json")
	if err := os.WriteFile(accPath, []byte(`{"TIDAL":"{\"accessToken\":\"t1\"}"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), StreamingAccountsPath: accPath}, nil)
	defer s.Close()
	a1 := s.tidal.streamingTidalAccount()
	if string(a1["accessToken"]) != `"t1"` {
		t.Fatalf("first streamingTidalAccount: %v", a1)
	}
	// Mutating returned map must not corrupt cached map.
	a1["accessToken"] = json.RawMessage(`"mutated"`)
	a2 := s.tidal.streamingTidalAccount()
	if string(a2["accessToken"]) != `"t1"` {
		t.Fatalf("cached streamingTidalAccount mutated: %v", a2)
	}
	// Updating file invalidates cache.
	if err := os.WriteFile(accPath, []byte(`{"TIDAL":"{\"accessToken\":\"t2-longer\"}"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a3 := s.tidal.streamingTidalAccount()
	if string(a3["accessToken"]) != `"t2-longer"` {
		t.Fatalf("updated streamingTidalAccount not reloaded: %v", a3)
	}

	// 3. MIME types for .m4a and .aiff on tidalGateway.stream.
	streamDir := t.TempDir()
	for _, tc := range []struct {
		file string
		want string
	}{
		{"track.m4a", "audio/mp4"},
		{"track.aac", "audio/mp4"},
		{"track.aiff", "audio/aiff"},
		{"track.aif", "audio/aiff"},
	} {
		fp := filepath.Join(streamDir, tc.file)
		_ = os.WriteFile(fp, []byte("audio-data"), 0o644)
		j := NewJobs(Pipeline{})
		tr := providers.Track{ID: tc.file, Provider: "deezer", Title: "Song"}
		j.putFile(trackKey(tr), fetched{matched: tr, dl: &deemixclient.Download{Path: fp}})
		sMIME := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), StreamDir: streamDir}, j)
		id := sMIME.tidal.addTrack(trackRef{track: tr, session: "s1"})
		w := httptest.NewRecorder()
		fileParam := fmt.Sprintf("%d%s", id, filepath.Ext(tc.file))
		req := httptest.NewRequest(http.MethodGet, "/au/"+fileParam, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.SetPathValue("file", fileParam)
		sMIME.tidal.stream(w, req)
		sMIME.Close()
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != tc.want {
			t.Errorf("%s: code=%d Content-Type=%q, want 200 %q", tc.file, w.Code, w.Header().Get("Content-Type"), tc.want)
		}
	}
}
