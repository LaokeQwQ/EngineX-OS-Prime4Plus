package providers

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	extpb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func TestSelfHostedDownloadNo30sBodyTimeoutAndEmptyRejectAndSearchErrors(t *testing.T) {
	slowBody := bytes.Repeat([]byte("AUDIO"), 400)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/download.view", "/music/slow.flac", "/library/parts/1/file.flac":
			w.Header().Set("Content-Type", "audio/flac")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(slowBody[:500])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			// Longer than the base client's 40ms timeout, proving downloadHTTPClient sets Timeout:0.
			time.Sleep(100 * time.Millisecond)
			_, _ = w.Write(slowBody[500:])
		case "/music/empty.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.WriteHeader(http.StatusOK)
		case "/music/", "/music":
			w.WriteHeader(http.StatusUnauthorized)
		case "/hubs/search", "/library/all":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	baseHTTP := &http.Client{Timeout: 40 * time.Millisecond}

	// 1. Subsonic, WebDAV, Plex downloads do not abort mid-body on the base client's Timeout.
	for _, tc := range []struct {
		proto, baseURL, id string
	}{
		{"subsonic", srv.URL, "t1"},
		{"webdav", srv.URL + "/music/", "/music/slow.flac"},
		{"plex", srv.URL, "/library/parts/1/file.flac"},
	} {
		t.Run("slow_"+tc.proto, func(t *testing.T) {
			p := NewSelfHostedProvider(NASConfig{Protocol: tc.proto, URL: tc.baseURL, Enabled: true}, baseHTTP)
			dest := t.TempDir()
			saved, err := p.DownloadTrack(context.Background(), tc.id, dest)
			if err != nil {
				t.Fatalf("%s slow DownloadTrack failed: %v", tc.proto, err)
			}
			got, err := os.ReadFile(saved)
			if err != nil || !bytes.Equal(got, slowBody) {
				t.Fatalf("%s content mismatch: len=%d err=%v", tc.proto, len(got), err)
			}
			st, err := os.Stat(saved)
			if err != nil || st.Mode().Perm() != 0o644 {
				t.Fatalf("%s saved mode = %o, want 0644 (err=%v)", tc.proto, st.Mode().Perm(), err)
			}
		})
	}

	// 2. Empty response is rejected and leaves no temp file.
	wd := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL + "/music/", Enabled: true}, nil)
	dest := t.TempDir()
	if _, err := wd.DownloadTrack(context.Background(), "/music/empty.mp3", dest); err == nil {
		t.Fatal("empty download was accepted")
	}
	if entries, _ := os.ReadDir(dest); len(entries) != 0 {
		t.Fatalf("leftover files after empty download: %v", entries)
	}

	// 3. webdavSearch and plexSearch propagate auth errors instead of returning empty nil.
	if _, err := wd.Search(context.Background(), "anything"); err == nil {
		t.Fatal("webdavSearch swallowed 401 error")
	}
	px := NewSelfHostedProvider(NASConfig{Protocol: "plex", URL: srv.URL, Token: "secret-plex-token", Enabled: true}, nil)
	if _, err := px.Search(context.Background(), "anything"); err == nil {
		t.Fatal("plexSearch swallowed 401 error")
	}

	// 4. Plex m.Thumb starting with "//" or relative without leading "/" does not leak X-Plex-Token.
	for _, badThumb := range []string{"//evil.example/steal.jpg", "relative/thumb.jpg"} {
		tr := px.plexMetadataToTrack(plexMetadata{RatingKey: "1", Title: "Song", Thumb: badThumb})
		if tr.CoverURL != "" {
			t.Fatalf("m.Thumb=%q produced CoverURL=%q, want empty", badThumb, tr.CoverURL)
		}
	}
	good := px.plexMetadataToTrack(plexMetadata{RatingKey: "2", Title: "Song", Thumb: "/library/metadata/2/thumb"})
	if !strings.HasPrefix(good.CoverURL, srv.URL+"/library/metadata/2/thumb") {
		t.Fatalf("valid Thumb CoverURL = %q", good.CoverURL)
	}
}

func TestWebDAVDurationPropagatesReadErrorAndNegativeCaches(t *testing.T) {
	var hits atomic.Int32
	mode := "broken-read"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch mode {
		case "broken-read":
			// Claim 1000 bytes, send 50, then hijack/close to cause an unexpected EOF mid-body.
			w.Header().Set("Content-Range", "bytes 0-999/1000")
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(bytes.Repeat([]byte{0x00}, 50))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
		case "unprobeable":
			w.Header().Set("Content-Range", "bytes 0-63/64")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(bytes.Repeat([]byte("NOTAUDIO"), 8))
		}
	}))
	defer srv.Close()

	p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL + "/music/", Enabled: true}, nil)

	// 1. Mid-body read error must propagate error and must NOT negative-cache.
	if _, _, _, err := p.webdavFetchRange(context.Background(), "/music/bad.mp3", "", 0, 1000); err == nil {
		t.Fatal("webdavFetchRange swallowed mid-body read error")
	}
	dur, _, def := p.webdavProbeDuration(context.Background(), "/music/bad.mp3", 1000)
	if dur != 0 || def {
		t.Fatalf("transient read error got dur=%d def=%v, want 0, false", dur, def)
	}

	// 2. Clean unprobeable file is probed once and negative-cached for (id, size).
	mode = "unprobeable"
	hits.Store(0)
	tracks := []Track{{ID: "/music/unknown.mp3", Title: "unknown", Provider: "webdav"}}
	p.webdavProbeTrackDurations(context.Background(), tracks, map[string]int64{"/music/unknown.mp3": 64})
	if hits.Load() != 1 {
		t.Fatalf("first probe hits = %d, want 1", hits.Load())
	}
	// Second listing with same size skips probing entirely.
	p.webdavProbeTrackDurations(context.Background(), tracks, map[string]int64{"/music/unknown.mp3": 64})
	if hits.Load() != 1 {
		t.Fatalf("negative-cached file re-probed: hits = %d, want 1", hits.Load())
	}
	// Changed size invalidates negative cache and re-probes.
	p.webdavProbeTrackDurations(context.Background(), tracks, map[string]int64{"/music/unknown.mp3": 128})
	if hits.Load() != 2 {
		t.Fatalf("changed size did not invalidate negative cache: hits = %d, want 2", hits.Load())
	}
	// Authoritative CacheWebDAVDuration replaces negative cache entry.
	p.CacheWebDAVDuration("/music/unknown.mp3", 185000, 128)
	if got, ok := p.cachedWebDAVDurationMS("/music/unknown.mp3", 128); !ok || got != 185000 {
		t.Fatalf("authoritative duration = (%d, %v), want (185000, true)", got, ok)
	}
}

func TestSpotifySaveMuLogoutAndStreamingDecryptAndConcurrentNativeAndLibraryMeta(t *testing.T) {
	// 1. In-flight OAuth token refresh must NOT resurrect TokenPath after Logout().
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(refreshStarted)
		<-releaseRefresh
		_ = json.NewEncoder(w).Encode(Token{AccessToken: "fresh", RefreshToken: "r2", ExpiresIn: 3600})
	}))
	defer srv.Close()

	dir := t.TempDir()
	tokPath := filepath.Join(dir, "token.json")
	sp := &Spotify{
		AccountsURL: srv.URL,
		ClientID:    "cid",
		TokenPath:   tokPath,
		Token:       Token{AccessToken: "old", RefreshToken: "r1", Expiry: time.Now().Add(-time.Minute), ClientID: "cid"},
	}
	if err := SaveJSON(tokPath, sp.Token); err != nil {
		t.Fatal(err)
	}
	refreshDone := make(chan error, 1)
	go func() {
		_, err := sp.authorization(context.Background())
		refreshDone <- err
	}()
	<-refreshStarted
	if err := sp.Logout(); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	close(releaseRefresh)
	if err := <-refreshDone; err == nil {
		t.Fatal("stale refresh succeeded after Logout")
	}
	if _, err := os.Stat(tokPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("TokenPath resurrected after Logout: %v", err)
	}

	// 2. streamSpotifyAudio decrypts >64 KiB AES-CTR stream with leading Spotify Ogg metadata page.
	key := []byte("0123456789abcdef")
	vorbisPayload := append([]byte("OggS"), bytes.Repeat([]byte("V"), 90<<10)...)
	plain := append(testaudio.SpotifyOggMetadataPage(139), vorbisPayload...)
	enc := bytes.Clone(plain)
	block, _ := aes.NewCipher(key)
	cipher.NewCTR(block, spotifyIV).XORKeyStream(enc, enc)

	outDir := t.TempDir()
	outPath, err := streamSpotifyAudio(context.Background(), bytes.NewReader(enc), int64(len(enc)), key, "track123", outDir)
	if err != nil {
		t.Fatalf("streamSpotifyAudio: %v", err)
	}
	gotAudio, err := os.ReadFile(outPath)
	if err != nil || !bytes.Equal(gotAudio, vorbisPayload) {
		t.Fatalf("streamed audio mismatch: len=%d want=%d err=%v", len(gotAudio), len(vorbisPayload), err)
	}
	if st, err := os.Stat(outPath); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("streamed audio mode = %o, want 0644", st.Mode().Perm())
	}

	// 3. withNative releases nativeMu before calling fn, allowing concurrent RPCs.
	sp2 := spotifyStoredTest(t)
	sp2.native = &fakeSpotifyNative{done: make(chan struct{})}
	in1, in2, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = sp2.withNative(context.Background(), func(spotifyNative) error {
			close(in1)
			<-release
			return nil
		})
	}()
	go func() {
		defer wg.Done()
		_ = sp2.withNative(context.Background(), func(spotifyNative) error {
			close(in2)
			<-release
			return nil
		})
	}()
	select {
	case <-in1:
	case <-time.After(time.Second):
		t.Fatal("first withNative did not start")
	}
	select {
	case <-in2:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("second withNative blocked on nativeMu during first RPC")
	}
	close(release)
	wg.Wait()

	// 4. resolveSpotifyLibraryTracks extracts ISRC, CoverURL, and ThumbURL.
	var gid [16]byte
	binary.BigEndian.PutUint64(gid[8:], 42)
	spotID := librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeTrack, gid[:])
	smallID := []byte{0x01, 0x02, 0x03, 0x04}
	largeID := []byte{0xaa, 0xbb, 0xcc, 0xdd}
	tracks, err := resolveSpotifyLibraryTracks(context.Background(), []librespot.SpotifyId{spotID}, func(_ context.Context, req *extpb.BatchedEntityRequest) (*extpb.BatchedExtensionResponse, error) {
		m := &metapb.Track{
			Name: proto.String("Track One"),
			ExternalId: []*metapb.ExternalId{{
				Type: proto.String("isrc"),
				Id:   proto.String("USRC12345678"),
			}},
			Album: &metapb.Album{
				Name: proto.String("Album One"),
				CoverGroup: &metapb.ImageGroup{
					Image: []*metapb.Image{
						{FileId: smallID, Size: metapb.Image_SMALL.Enum(), Width: proto.Int32(64)},
						{FileId: largeID, Size: metapb.Image_LARGE.Enum(), Width: proto.Int32(640)},
					},
				},
			},
		}
		packed, _ := anypb.New(m)
		return &extpb.BatchedExtensionResponse{
			ExtendedMetadata: []*extpb.EntityExtensionDataArray{{
				ExtensionKind: extpb.ExtensionKind_TRACK_V4,
				ExtensionData: []*extpb.EntityExtensionData{{
					Header:        &extpb.EntityExtensionDataHeader{StatusCode: 200},
					EntityUri:     spotID.Uri(),
					ExtensionData: packed,
				}},
			}},
		}, nil
	})
	if err != nil || len(tracks) != 1 {
		t.Fatalf("resolveSpotifyLibraryTracks: %+v %v", tracks, err)
	}
	if tracks[0].ISRC != "USRC12345678" ||
		tracks[0].CoverURL != "https://i.scdn.co/image/"+hex.EncodeToString(largeID) ||
		tracks[0].ThumbURL != "https://i.scdn.co/image/"+hex.EncodeToString(smallID) {
		t.Fatalf("extracted metadata mismatch: %+v", tracks[0])
	}
}

func TestBPMStoreBatchFlushValidationRateLimitsAndClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bpm.json")

	// 1. Reject NaN, Inf, <=0, >=1000 in Put().
	store := &BPMStore{Path: path}
	defer store.Close()
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0, -5, 1000, 1500} {
		if err := store.Put(Track{Provider: "spotify", ID: "bad"}, BPMInfo{BPM: bad}); err != nil {
			t.Fatalf("Put(%v) returned err: %v", bad, err)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid BPM values wrote cache file: %v", err)
	}

	// 2. GetSongBPM 429 does NOT poison ReccoBeats rate limit, and reccoSearch deduplicates IDs.
	var reccoFeatureCalls atomic.Int32
	reccoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/audio-features":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": []map[string]any{
					{"href": "https://open.spotify.com/track/s1", "tempo": 124.0},
					{"href": "https://open.spotify.com/track/s2", "tempo": 128.0},
				},
			})
		case r.URL.Path == "/v1/track/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": []map[string]any{
					{"id": "dup1", "trackTitle": "Track A", "artists": []map[string]string{{"name": "Artist"}}},
					{"id": "dup1", "trackTitle": "Track A (Extended)", "artists": []map[string]string{{"name": "Artist"}}},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/v1/track/"):
			reccoFeatureCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"tempo": 0})
		}
	}))
	defer reccoSrv.Close()

	getSongSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer getSongSrv.Close()

	s2 := &BPMStore{Path: filepath.Join(dir, "bpm2.json"), ReccoURL: reccoSrv.URL, GetSongURL: getSongSrv.URL}
	defer s2.Close()

	// Hit GetSongBPM 429: must pause getSong only, NOT ReccoBeats.
	_ = s2.getSong(context.Background(), Track{Title: "T", Artist: "A"}, "key")
	if !s2.getSongRateLimited() {
		t.Fatal("GetSongBPM 429 did not set getSongWaitTill")
	}
	if s2.rateLimited() {
		t.Fatal("GetSongBPM 429 poisoned ReccoBeats rate limit")
	}

	// reccoSearch must call /audio-features only ONCE for duplicate ID "dup1".
	_ = s2.reccoSearch(context.Background(), Track{Title: "Track A", Artist: "Artist"})
	if reccoFeatureCalls.Load() != 1 {
		t.Fatalf("reccoSearch queried duplicate ID %d times, want 1", reccoFeatureCalls.Load())
	}

	// Enrich batch saves all tracks via putBatch.
	tracks := []Track{
		{ID: "s1", Provider: "spotify"},
		{ID: "s2", Provider: "spotify"},
	}
	s2.Enrich(context.Background(), tracks)
	if tracks[0].BPM != 124 || tracks[1].BPM != 128 {
		t.Fatalf("Enrich batch tracks = %+v", tracks)
	}
	// Close stops workers cleanly and is idempotent.
	s2.Close()
	s2.Close()
}

func TestSoundCloudHardeningOriginScriptHostSingleflightPaginationAndAuth(t *testing.T) {
	// 1. signedAddress refuses off-origin URL before sending OAuth header.
	var evilHits atomic.Int32
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer evilSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer apiSrv.Close()

	sc := &SoundCloud{BaseURL: apiSrv.URL, ClientID: "cid", Secret: "sec", Token: "secret-oauth"}
	if _, err := sc.signedAddress(context.Background(), evilSrv.URL+"/steal"); err == nil {
		t.Fatal("signedAddress allowed off-origin URL")
	}
	if evilHits.Load() != 0 {
		t.Fatalf("off-origin server received %d requests", evilHits.Load())
	}

	// 2. segments rejects non-http/https segment schemes.
	badM3U := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "#EXTM3U\nfile:///etc/passwd\n")
	}))
	defer badM3U.Close()
	if _, err := sc.segments(context.Background(), badM3U.URL); err == nil {
		t.Fatal("segments accepted file:// URL")
	}

	// 3. webClientID skips foreign script hosts and singleflights concurrent callers.
	var pageHits, jsHits atomic.Int32
	const validCID = "abcdef0123456789ABCDEF0123456789"
	var siteSrv *httptest.Server
	siteSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			pageHits.Add(1)
			time.Sleep(30 * time.Millisecond)
			_, _ = io.WriteString(w, `<script src="`+siteSrv.URL+`/ok.js"></script><script src="`+evilSrv.URL+`/evil.js"></script>`)
		case "/ok.js":
			jsHits.Add(1)
			_, _ = io.WriteString(w, `client_id:"`+validCID+`"`)
		}
	}))
	defer siteSrv.Close()
	t.Cleanup(func() {
		scWebMu.Lock()
		delete(scWebIDs, siteSrv.URL)
		scWebMu.Unlock()
	})
	webSC := &SoundCloud{WebURL: siteSrv.URL, SiteURL: siteSrv.URL}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := webSC.webClientID(context.Background(), false)
			if err != nil || id != validCID {
				t.Errorf("webClientID = %q, %v", id, err)
			}
		}()
	}
	wg.Wait()
	if pageHits.Load() != 1 || jsHits.Load() != 1 || evilHits.Load() != 0 {
		t.Fatalf("singleflight/host filter failed: page=%d js=%d evil=%d", pageHits.Load(), jsHits.Load(), evilHits.Load())
	}

	// 4. expandShareLink rejects non-https URL.
	if _, err := webSC.expandShareLink(context.Background(), "http://on.soundcloud.com/abc"); err == nil {
		t.Fatal("expandShareLink accepted plain http share link")
	}

	// 5. playlistPages stops immediately on repeating next_href loop.
	var loopHits atomic.Int32
	var loopSrv *httptest.Server
	loopSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loopHits.Add(1)
		_, _ = io.WriteString(w, `{"collection":[],"next_href":"`+loopSrv.URL+`/loop"}`)
	}))
	defer loopSrv.Close()
	loopSC := &SoundCloud{BaseURL: loopSrv.URL, ClientID: "cid", Secret: "sec", Token: "t"}
	if _, err := loopSC.playlistPages(context.Background(), loopSrv.URL+"/loop", "", nil); err != nil {
		t.Fatalf("playlistPages loop err: %v", err)
	}
	if loopHits.Load() != 1 {
		t.Fatalf("playlistPages looped %d times, want 1", loopHits.Load())
	}

	// 6. SoundCloudAuth.UserToken rejects empty UserAccess even if UserExpiry is in the future,
	//    and releases a.mu during refresh HTTP so HasUser() does not block.
	authPath := filepath.Join(t.TempDir(), "sc.json")
	_ = SaveJSON(authPath, soundCloudToken{UserAccess: "", UserRefresh: "", UserExpiry: time.Now().Add(time.Hour)})
	auth := &SoundCloudAuth{Path: authPath}
	if tok, err := auth.UserToken(context.Background(), "cid", "sec"); err == nil || tok != "" {
		t.Fatalf("UserToken returned empty token without error: %q, %v", tok, err)
	}
}

func TestNeteaseIDValidationAndSiblingCancel(t *testing.T) {
	n := &Netease{WebURL: "http://127.0.0.1:1"}
	for _, bad := range []string{"../123", `1},{"id":2`, "abc", ""} {
		if _, err := n.Tracks(context.Background(), bad); err == nil {
			t.Errorf("Tracks(%q) accepted non-numeric ID", bad)
		}
		if _, err := n.webRaw(context.Background(), "/song/detail", map[string][]string{"ids": {bad}}); err == nil {
			t.Errorf("/song/detail(%q) accepted non-numeric ID", bad)
		}
		if _, err := n.webRaw(context.Background(), "/album", map[string][]string{"id": {bad}}); err == nil {
			t.Errorf("/album(%q) accepted non-numeric ID", bad)
		}
		if _, err := n.webRaw(context.Background(), "/song/url/v1", map[string][]string{"id": {bad}, "level": {"lossless"}}); err == nil {
			t.Errorf("/song/url/v1(%q) accepted non-numeric ID", bad)
		}
	}

	// Playlists cancels slow album/radio siblings when /user/playlist fails.
	siblingCanceled := make(chan struct{}, 2)
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch r.URL.Path {
		case "/weapi/user/playlist":
			w.WriteHeader(http.StatusInternalServerError)
		case "/weapi/album/sublist", "/weapi/djradio/get/subed":
			select {
			case <-r.Context().Done():
				siblingCanceled <- struct{}{}
			case <-done:
			}
		}
	}))
	defer srv.Close()
	defer close(done)

	n2 := &Netease{WebURL: srv.URL, UserID: 42, Cookie: "MUSIC_U=1"}
	start := time.Now()
	if _, err := n2.Playlists(context.Background()); err == nil {
		t.Fatal("expected /user/playlist error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("Playlists waited for sibling goroutines instead of canceling them: %v", time.Since(start))
	}
}

func TestAppleMusicSingleflightAndNextLinkValidation(t *testing.T) {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES256","kid":"WebPlayKid"}`))
	claims := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"iss":"AMPWebPlay","exp":%d}`, time.Now().Add(48*time.Hour).Unix())))
	fakeJWT := hdr + "." + claims + ".012345678901234567890123"

	var scrapes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/us/browse":
			scrapes.Add(1)
			time.Sleep(30 * time.Millisecond)
			_, _ = io.WriteString(w, `<script src="/assets/index.js"></script>`)
		case "/assets/index.js":
			_, _ = io.WriteString(w, `var tok="`+fakeJWT+`";`)
		case "/v1/evil-next":
			_, _ = io.WriteString(w, `{"data":[],"next":"//evil.example/steal"}`)
		case "/v1/loop-next":
			_, _ = io.WriteString(w, `{"data":[],"next":"/v1/loop-next?limit=100"}`)
		}
	}))
	defer srv.Close()

	am := &AppleMusic{BaseURL: srv.URL, WebURL: srv.URL}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := am.DeveloperToken(context.Background())
			if err != nil || tok != fakeJWT {
				t.Errorf("DeveloperToken = %q, %v", tok, err)
			}
		}()
	}
	wg.Wait()
	if scrapes.Load() != 1 {
		t.Fatalf("concurrent DeveloperToken scraped %d times, want 1", scrapes.Load())
	}

	if _, err := am.pages(context.Background(), "/v1/evil-next", false, 100); err == nil {
		t.Fatal("pages accepted scheme-relative //evil.example next link")
	}
	if _, err := am.pages(context.Background(), "/v1/loop-next?limit=100", false, 100); err == nil {
		t.Fatal("pages did not reject pagination loop")
	}
}

func TestBeatportHLSFullPKCS7PaddingAndConcurrentAccessAndDeezerResolveHTTPS(t *testing.T) {
	// 1. decryptSegment must verify ALL pad bytes (not just the last byte).
	key := []byte("0123456789abcdef")
	iv := bytes.Repeat([]byte{0x11}, 16)
	badPlain := make([]byte, 16)
	copy(badPlain, []byte("0123456789ab\x01\x02\x03\x04")) // claims pad=4, but preceding bytes are 1,2,3!
	ct := bytes.Clone(badPlain)
	blk, _ := aes.NewCipher(key)
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(ct, ct)
	if _, err := decryptSegment(ct, key, iv); err == nil {
		t.Fatal("decryptSegment accepted invalid PKCS#7 padding")
	}

	// 2. Beatport.access releases b.mu during HTTP refresh so Ready() does not block.
	started := make(chan struct{})
	release := make(chan struct{})
	bpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, `{"access_token":"new-tok","refresh_token":"new-ref","expires_in":3600}`)
	}))
	defer bpSrv.Close()

	bp := &Beatport{BaseURL: bpSrv.URL, Path: filepath.Join(t.TempDir(), "bp.json")}
	_ = bp.SetToken(BeatportToken{Access: "old-tok", Refresh: "old-ref", Expiry: time.Now().Add(-time.Minute)})
	accessDone := make(chan string, 1)
	go func() {
		tok, _ := bp.access(context.Background(), "")
		accessDone <- tok
	}()
	<-started
	readyDone := make(chan bool, 1)
	go func() { readyDone <- bp.Ready() }()
	select {
	case ready := <-readyDone:
		if !ready {
			t.Fatal("Ready returned false")
		}
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("Beatport.Ready blocked on b.mu during HTTP refresh")
	}
	close(release)
	if tok := <-accessDone; tok != "new-tok" {
		t.Fatalf("access returned %q, want new-tok", tok)
	}

	// 3. Deezer.ResolveUser rejects http:// redirect target even on deezer.com host.
	dz := &Deezer{HTTP: &http.Client{Transport: redirects{"https://link.deezer.com/s/abc": "http://www.deezer.com/profile/685"}}}
	if _, err := dz.ResolveUser(context.Background(), "https://link.deezer.com/s/abc"); err == nil {
		t.Fatal("Deezer.ResolveUser accepted http:// redirect location")
	}
}
