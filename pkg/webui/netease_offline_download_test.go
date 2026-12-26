package webui

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// validOfflineFLAC builds a minimal valid 44.1 kHz 16-bit stereo FLAC so
// deemixclient.Inspect accepts it during FetchDirect.
func validOfflineFLAC() []byte {
	var b [42]byte
	copy(b[0:4], "fLaC")
	b[4], b[5], b[6], b[7] = 0x80, 0, 0, 34 // last metadata block = STREAMINFO (34 bytes)
	// min/max blocksize = 4096
	binary.BigEndian.PutUint16(b[8:10], 4096)
	binary.BigEndian.PutUint16(b[10:12], 4096)
	// sampleRate=44100 (20 bits), channels-1=1 (3 bits), bps-1=15 (5 bits), totalSamples=44100 (36 bits)
	v := (uint64(44100) << 44) | (uint64(1) << 41) | (uint64(15) << 36) | uint64(44100)
	binary.BigEndian.PutUint64(b[18:26], v)
	return append(b[:], bytes.Repeat([]byte{0xFF, 0xF8, 0x69, 0x08}, 256)...)
}

// tinyMP3 is a minimal valid MPEG-1 Layer III frame (320 kbps, 44.1 kHz, stereo)
// so deemixclient.Inspect recognizes it as real MP3 audio.
func tinyMP3() []byte {
	frame := make([]byte, 1044)
	frame[0], frame[1], frame[2], frame[3] = 0xFF, 0xFB, 0xE0, 0x00
	return append(append([]byte{}, frame...), frame...)
}

// TestNeteaseSwipeLeftOfflineDownloadEndToEnd verifies the full Engine 5.4.0
// Swipe-Left Download protocol for NetEase tracks on the TIDAL gateway:
//  1. GET /v1/sessions reports client.id and client.authorizedForOffline=true.
//  2. POST /v1/users/1/clients/offline returns 204 No Content.
//  3. GET /v1/tracks/{id}/playbackinfopostpaywall/v4?playbackmode=OFFLINE&...
//     returns audioQuality, audioMode, manifestMimeType, manifestHash,
//     offlineValidUntil (future Unix seconds), offlineRevalidateAt, and manifest
//     with the true codec (both FLAC and MP3 when PreferMP3=true, AllowLossy=false).
//  4. HEAD & GET /v1/stream/{id}.{ext} return exact Content-Length, matching
//     Content-Type, audio bytes, and record the track in EngineX Offline Library.
//  5. POST /v1/report/offlineplays returns 204 No Content.
func TestNeteaseSwipeLeftOfflineDownloadEndToEnd(t *testing.T) {
	for _, tc := range []struct {
		name      string
		preferMP3 bool
		wantExt   string
		wantCodec string
		wantMIME  string
		payload   []byte
	}{
		{
			name:      "flac_lossless",
			preferMP3: false,
			wantExt:   "flac",
			wantCodec: "flac",
			wantMIME:  "audio/flac",
			payload:   validOfflineFLAC(),
		},
		{
			name:      "mp3_320_prefer_mp3_with_allow_lossy_false",
			preferMP3: true,
			wantExt:   "mp3",
			wantCodec: "mp3",
			wantMIME:  "audio/mpeg",
			payload:   tinyMP3(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mediaSrv *httptest.Server
			mediaSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/song/url/v1":
					ext := tc.wantExt
					_ = json.NewEncoder(w).Encode(map[string]any{
						"code": 200,
						"data": []map[string]any{
							{"id": 1901371647, "url": mediaSrv.URL + "/audio." + ext, "type": ext, "freeTrialInfo": nil},
						},
					})
				case "/audio.flac":
					w.Header().Set("Content-Type", "audio/flac")
					_, _ = w.Write(tc.payload)
				case "/audio.mp3":
					w.Header().Set("Content-Type", "audio/mpeg")
					_, _ = w.Write(tc.payload)
				default:
					http.NotFound(w, r)
				}
			}))
			defer mediaSrv.Close()

			uiDir, stateDir, dlDir := t.TempDir(), t.TempDir(), t.TempDir()
			preferMP3 := tc.preferMP3
			dlClient := &deemixclient.Client{
				DownloadDir: dlDir,
				AllowLossy:  false, // Production default: PreferMP3 alone must enable lossy codec detection!
				PreferMP3:   func() bool { return preferMP3 },
				Media:       mediaSrv.Client(),
			}
			jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: dlClient})
			t.Cleanup(jobs.Close)

			s := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: stateDir}, jobs)
			t.Cleanup(s.Close)

			qualityVal := "flac"
			if tc.preferMP3 {
				qualityVal = "320k"
			}
			if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("scope=netease\nquality="+qualityVal+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			ne := &providers.Netease{BaseURL: mediaSrv.URL, HTTP: mediaSrv.Client(), Cookie: "MUSIC_U=test", UserID: 42}
			jobs.mu.Lock()
			jobs.netease = func(string, bool) *providers.Netease { return ne }
			jobs.neteaseDirect = func() bool { return true }
			jobs.mu.Unlock()

			gwID := s.tidal.addTrack(trackRef{
				track: providers.Track{
					ID:         "1901371647",
					Title:      "孤勇者",
					Artist:     "陈奕迅",
					Album:      "英雄联盟：双城之战",
					DurationMS: 256000,
					Provider:   "netease",
				},
			})

			reqDo := func(method, target string) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(method, target, nil)
				req.Host = "127.0.0.1:8080"
				req.RemoteAddr = "127.0.0.1:41000"
				w := httptest.NewRecorder()
				s.ServeHTTP(w, req)
				return w
			}

			// 1. GET /v1/sessions must include client.id and client.authorizedForOffline=true.
			w := reqDo(http.MethodGet, "/v1/sessions")
			if w.Code != http.StatusOK {
				t.Fatalf("GET /v1/sessions: status=%d body=%s", w.Code, w.Body.String())
			}
			var sess struct {
				SessionID string `json:"sessionId"`
				UserID    int64  `json:"userId"`
				Client    *struct {
					ID                   int64 `json:"id"`
					AuthorizedForOffline bool  `json:"authorizedForOffline"`
				} `json:"client"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &sess); err != nil {
				t.Fatalf("decode /v1/sessions: %v", err)
			}
			if sess.Client == nil || sess.Client.ID <= 0 || !sess.Client.AuthorizedForOffline {
				t.Fatalf("/v1/sessions missing offline-authorized client: %s", w.Body.String())
			}

			// 2. POST /v1/users/1/clients/offline must return 204 No Content.
			w = reqDo(http.MethodPost, "/v1/users/1/clients/offline")
			if w.Code != http.StatusNoContent {
				t.Fatalf("POST /v1/users/1/clients/offline: status=%d want 204 body=%s", w.Code, w.Body.String())
			}

			// 3. GET /v1/tracks/{id}/playbackinfopostpaywall/v4?playbackmode=OFFLINE...
			v4Path := fmt.Sprintf("/v1/tracks/%d/playbackinfopostpaywall/v4?playbackmode=OFFLINE&assetpresentation=FULL&audioquality=LOSSLESS&sessionid=enginex-session", gwID)
			w = reqDo(http.MethodGet, v4Path)
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s: status=%d body=%s", v4Path, w.Code, w.Body.String())
			}
			var pb struct {
				TrackID              int64  `json:"trackId"`
				AudioQuality         string `json:"audioQuality"`
				AudioMode            string `json:"audioMode"`
				ManifestMimeType     string `json:"manifestMimeType"`
				ManifestHash         string `json:"manifestHash"`
				Manifest             string `json:"manifest"`
				OfflineValidUntil    int64  `json:"offlineValidUntil"`
				OfflineRevalidateAt  int64  `json:"offlineRevalidateAt"`
				LicenseSecurityToken string `json:"licenseSecurityToken"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &pb); err != nil {
				t.Fatalf("decode v4 playbackinfo: %v (body=%s)", err, w.Body.String())
			}
			if pb.AudioQuality == "" || pb.ManifestMimeType != "application/vnd.tidal.bts" || pb.Manifest == "" {
				t.Fatalf("v4 playbackinfo missing required keys: %s", w.Body.String())
			}
			if pb.ManifestHash == "" {
				t.Fatalf("v4 playbackinfo missing manifestHash: %s", w.Body.String())
			}
			nowSec := time.Now().Unix()
			if pb.OfflineValidUntil <= nowSec+86400 {
				t.Fatalf("offlineValidUntil=%d not a future Unix-seconds timestamp (now=%d)", pb.OfflineValidUntil, nowSec)
			}
			if pb.OfflineRevalidateAt <= nowSec+3600 {
				t.Fatalf("offlineRevalidateAt=%d not a future Unix-seconds timestamp (now=%d)", pb.OfflineRevalidateAt, nowSec)
			}
			rawManifest, err := base64.StdEncoding.DecodeString(pb.Manifest)
			if err != nil {
				t.Fatalf("decode manifest base64: %v", err)
			}
			var mf struct {
				MIMEType string   `json:"mimeType"`
				Codecs   string   `json:"codecs"`
				URLs     []string `json:"urls"`
			}
			if err := json.Unmarshal(rawManifest, &mf); err != nil {
				t.Fatalf("decode manifest JSON: %v", err)
			}
			if mf.Codecs != tc.wantCodec || mf.MIMEType != tc.wantMIME {
				t.Fatalf("manifest codec=%q mime=%q, want codec=%q mime=%q", mf.Codecs, mf.MIMEType, tc.wantCodec, tc.wantMIME)
			}
			if len(mf.URLs) != 1 || !strings.HasSuffix(mf.URLs[0], "/v1/stream/"+strconv.FormatInt(gwID, 10)+"."+tc.wantExt) {
				t.Fatalf("manifest urls=%v, want suffix /v1/stream/%d.%s", mf.URLs, gwID, tc.wantExt)
			}

			// Revalidation call returns the exact same deterministic manifestHash.
			w2 := reqDo(http.MethodGet, v4Path)
			var pb2 struct {
				ManifestHash string `json:"manifestHash"`
			}
			_ = json.Unmarshal(w2.Body.Bytes(), &pb2)
			if pb2.ManifestHash != pb.ManifestHash {
				t.Fatalf("manifestHash not deterministic across revalidation: %q vs %q", pb.ManifestHash, pb2.ManifestHash)
			}

			// 4. HEAD & GET /v1/stream/{id}.{ext}
			streamPath := strings.TrimPrefix(mf.URLs[0], "http://127.0.0.1:8080")
			hw := reqDo(http.MethodHead, streamPath)
			if hw.Code != http.StatusOK {
				t.Fatalf("HEAD %s: status=%d", streamPath, hw.Code)
			}
			cl, err := strconv.Atoi(hw.Header().Get("Content-Length"))
			if err != nil || cl < len(tc.payload) {
				t.Fatalf("HEAD Content-Length=%q, want >= %d", hw.Header().Get("Content-Length"), len(tc.payload))
			}
			if hw.Body.Len() != 0 {
				t.Fatalf("HEAD returned %d body bytes, want 0", hw.Body.Len())
			}

			gw := reqDo(http.MethodGet, streamPath)
			if gw.Code != http.StatusOK {
				t.Fatalf("GET %s: status=%d body=%s", streamPath, gw.Code, gw.Body.String())
			}
			if gw.Body.Len() != cl {
				t.Fatalf("GET %s body length=%d, want HEAD Content-Length=%d", streamPath, gw.Body.Len(), cl)
			}
			if !bytes.Contains(gw.Body.Bytes(), tc.payload[42:]) {
				t.Fatalf("GET %s body does not contain downloaded audio frames", streamPath)
			}

			// Verify EngineX Offline Library also recorded the NetEase track.
			ow := reqDo(http.MethodGet, "/v1/enginex/offline/tracks?service=netease")
			if ow.Code != http.StatusOK {
				t.Fatalf("GET /v1/enginex/offline/tracks: status=%d body=%s", ow.Code, ow.Body.String())
			}
			var offResp offlineTracksResp
			if err := json.Unmarshal(ow.Body.Bytes(), &offResp); err != nil {
				t.Fatalf("decode offline tracks: %v", err)
			}
			if len(offResp.Tracks) != 1 || offResp.Tracks[0].ID != "1901371647" {
				t.Fatalf("expected recorded NetEase offline track, got %+v", offResp.Tracks)
			}

			// 5. POST /v1/report/offlineplays returns 204 No Content.
			rw := reqDo(http.MethodPost, "/v1/report/offlineplays")
			if rw.Code != http.StatusNoContent {
				t.Fatalf("POST /v1/report/offlineplays: status=%d want 204", rw.Code)
			}
		})
	}
}

// TestTidalRealAuthOfflineRoutesProxyUpstream verifies that adding local offline
// routes does not shadow real TIDAL offline requests when scope=tidal has real auth.
func TestTidalRealAuthOfflineRoutesProxyUpstream(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/clients/offline") || strings.HasSuffix(r.URL.Path, "/report/offlineplays") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"upstream":true,"audioQuality":"LOSSLESS"}`))
	}))
	defer upstream.Close()

	uiDir, stateDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("scope=tidal\nsources=tidal,netease\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{
		AccessToken: "code",
		UIDir:       uiDir,
		StateDir:    stateDir,
		TidalAPIURL: upstream.URL,
	}, nil)
	t.Cleanup(s.Close)

	reqDo := func(method, target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, nil)
		req.Host = "127.0.0.1:8080"
		req.RemoteAddr = "127.0.0.1:41000"
		req.Header.Set("Authorization", "Bearer real-tidal-access-token")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	if w := reqDo(http.MethodPost, "/v1/users/99/clients/offline"); w.Code != http.StatusNoContent {
		t.Fatalf("POST clients/offline status=%d", w.Code)
	}
	if w := reqDo(http.MethodGet, "/v1/tracks/123456/playbackinfopostpaywall/v4?playbackmode=OFFLINE"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"upstream":true`) {
		t.Fatalf("GET v4 status=%d body=%s", w.Code, w.Body.String())
	}
	if w := reqDo(http.MethodPost, "/v1/report/offlineplays"); w.Code != http.StatusNoContent {
		t.Fatalf("POST offlineplays status=%d", w.Code)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 3 {
		t.Fatalf("expected 3 upstream proxy hits, got %v", seen)
	}
}

// TestAppleMusicHeadStreamDoesNotStreamBody verifies that HEAD /v1/stream/{id}.flac
// on an Apple Music row does not invoke progressive streaming (which only applies to GET),
// returning exact Content-Length and 0 body bytes for Engine's queryDownloadSize.
func TestAppleMusicHeadStreamDoesNotStreamBody(t *testing.T) {
	flacBytes := validOfflineFLAC()
	helper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/download":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"file":    "/v1/files/x.flac",
				"quality": map[string]any{"sampleRate": 44100, "channels": 2, "bits": 16, "lossless": true},
			})
		case "/v1/files/x.flac":
			w.Header().Set("Content-Type", "audio/flac")
			_, _ = w.Write(flacBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer helper.Close()

	uiDir, stateDir, dlDir := t.TempDir(), t.TempDir(), t.TempDir()
	jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dlDir, Media: helper.Client()}})
	t.Cleanup(jobs.Close)

	tr := providers.Track{ID: "12345", Title: "Song", Artist: "Artist", Provider: "applemusic"}
	s := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: stateDir, AppleMusicHelperURL: helper.URL, AppleMusicHelperToken: "tok"}, jobs)
	t.Cleanup(s.Close)
	gwID := s.tidal.addTrack(trackRef{track: tr})

	req := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/v1/stream/%d.flac", gwID), nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:41000"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("HEAD applemusic stream status=%d body=%s", w.Code, w.Body.String())
	}
	cl, err := strconv.Atoi(w.Header().Get("Content-Length"))
	if err != nil || cl < len(flacBytes) {
		t.Fatalf("HEAD Content-Length=%q, want >= %d", w.Header().Get("Content-Length"), len(flacBytes))
	}
	if w.Body.Len() != 0 {
		t.Fatalf("HEAD returned %d body bytes, want 0", w.Body.Len())
	}
}

// TestTidalRealAuthDecidesRoutingOfRegisteredGatewayTrack discriminates real-auth routing from the
// unregistered-track case above: the same registered NetEase gateway row is served locally while the
// deck holds no real TIDAL login, and its number is proxied upstream only once a real login is stored and TIDAL has listed a track of its
// own under it (#513: without that the row played TIDAL's song).
func TestTidalRealAuthDecidesRoutingOfRegisteredGatewayTrack(t *testing.T) {
	for _, tc := range []struct {
		name      string
		realLogin bool
		wantProxy bool
	}{{"no real auth serves the gateway row locally", false, false}, {"real auth proxies upstream", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			var id int64
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1/playlists/mine/items" {
					fmt.Fprintf(w, `{"items":[{"id":%d,"title":"TIDAL's own","trackNumber":1,"audioQuality":"LOSSLESS"}]}`, id)
					return
				}
				hits.Add(1)
				_, _ = w.Write([]byte(`{"upstream":true}`))
			}))
			defer upstream.Close()
			uiDir, stateDir := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("scope=tidal\nsources=tidal,netease\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			s := New(Config{AccessToken: "code", UIDir: uiDir, StateDir: stateDir, TidalAPIURL: upstream.URL}, nil)
			t.Cleanup(s.Close)
			if tc.realLogin {
				if err := s.tidal.saveRealAuth(tidalAuth{AccessToken: "real-access-token-qa", RefreshToken: "real-refresh-token-qa"}); err != nil {
					t.Fatal(err)
				}
			}
			id = s.tidal.addTrack(trackRef{track: providers.Track{ID: "1901371647", Title: "t", Artist: "a", Provider: "netease"}})
			ask := func(target string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, target, nil)
				req.Host, req.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:41000"
				w := httptest.NewRecorder()
				s.ServeHTTP(w, req)
				return w
			}
			load := fmt.Sprintf("/v1/tracks/%d/playbackinfopostpaywall/v4?playbackmode=OFFLINE", id)
			if tc.realLogin {
				if w := ask(load); hits.Load() != 0 || w.Code != http.StatusOK {
					t.Fatalf("the NetEase row played TIDAL's song: status=%d body=%s", w.Code, w.Body.String())
				}
				ask("/v1/playlists/mine/items")
			}
			w := ask(load)
			if got := hits.Load() > 0; got != tc.wantProxy {
				t.Fatalf("upstream hit=%v want %v (status=%d body=%s)", got, tc.wantProxy, w.Code, w.Body.String())
			}
		})
	}
}
