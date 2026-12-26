package webui

import (
	"bytes"
	"compress/zlib"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Small complete media files, generated once from silence (ffmpeg lavfi
// anullsrc=r=44100:cl=mono, -t 0.05); no external codec or account at test time.
var cloudSmallMedia = map[string]string{
	"aac":  "eNr7/zHAgXn+n3tMDD6JZclmhnqGlnqGBoYMTAYOfP+Bcoz1fxglFNixMwG4MxV4",
	"m4a":  "eNqVE8tKAzFwst1qES1FLIrsoUI9CFVsrRVvFTx40JMoKl5is9tWk+6ySQt66tGf6AcI+hd+hzfBv6iTdBdTFcEhk3lnXgQAvEDdRyf1gxKAA5p2ZSgQawCQC2LfR7ohGFVvDhzTQatR3arub1W3q+BsN/NkpTSbIkBmToThAAO4GHQYTEHmA68aENDnC8i013e5CX+Cg2dXxfQO+Wt1Z3JmfnmtZuvI//OWfaYkUs/nUlkR+K6bxJIXwboUmZJg33t/PgSYH529GmGzw3icWmTY79mepyizI9pj3Nc+5EJ0ewEyBSmmHi2zid5jsR9YBc33Y16a8MST6oYjfyuVZJbPlYjq9EfbBAppqQgNXzJp1jYcDtfR6CJdbhaN58IjQL6YRU12MXf+DjPIEUe3LpUZU7IavQo3zTLS1WIlLSuzRjehZbQ9WB1qfTGhKS5J1Qqt+AriqmxHTAtxyHmSl4zHJttNO4Ivi52N9pnSM7gUvkpnsWYvBpcZ0yji9nIq3cn2y08qDM3wqQk2Q8S/EeDf2MOvsfMJEvNqMg==",
	"alac": "eNqVUc1KAzEQnrQeShGtIOih4Ap78FCLXUXBUwUPPVgvIih4iU2WLk2aZZMW9Oxr+ACKj+Cxr+A7+AjedJJtbbaK4EAymZlv/r4AQD02d2n34CQAKIHViVYSTwQAlTjjHPWWZNQA1ADWjgFWKwRy+Xw4TzHtWSo1RlPIcZ9BQcrveEWACcR3kyJq0W7Dn1LChDeT0QG+b8zA9Sz/Ui3yfeT/fUPOjEZd50IbLyOa55KuZAnFRyDZ4u4vp8jg4+XEGbt9JrJZRKvR0EdeoM06dMgEd5gPmQxj1DUtC0VDlvvrLOOxN9DyKBPB9P2qza1AfaWNZh6mQwXt/Vib2E/NR7X15xh013aqKw4ZLEF10p6iNrVxpMzqELuknQn79Yr+77OOsftpbGPu6ykP38BDR8xYMq8ld9rKtk8ckp3RNBU+eY0k/53wySjlyKEu2Y1+RsfxYat51Gzt7X8BqMpZ7Q==",
	"aiff": "eNrtxrENgCAURdFHZ2XAiRDNTyyABJZwKTdgSIkLuMA91bHashTu/TI7ap7XJictj3xcx6lP72UuJAEAAAAAAODHC0sEB4E=",
}

func cloudMedia(t *testing.T, kind string) []byte {
	t.Helper()
	switch kind {
	case "wav":
		return testaudio.WAV(testaudio.Song(6))
	case "flac":
		var b bytes.Buffer
		if err := testaudio.FLAC(&b, testaudio.Song(6)); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	case "mp3", "ogg":
		path := "testdata/spotify-matched-44100.mp3"
		if kind == "ogg" {
			path = "testdata/spotify-native-44100.ogg"
		}
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return b
	default:
		z, err := zlib.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(cloudSmallMedia[kind])))
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		b, err := io.ReadAll(z)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}

// Exercise the actual provider download, job, guarded on-volume SQLite library,
// authenticated BTS manifest and descriptor-based Range delivery, not just sniffers.
func TestCloudRealLibraryAndPlaybackFormats(t *testing.T) {
	cloudTestConfig(t)
	root := t.TempDir()
	oldOverviewDir := streamOverviewDir
	streamOverviewDir = t.TempDir()
	t.Cleanup(func() { streamOverviewDir = oldOverviewDir })
	dir := filepath.Join(root, "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	seed, err := enginedb.OpenLibrary(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = seed.Close(); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "m.db")
	lib, err := analyzer.OpenLibrary(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	state := t.TempDir()
	const ns = "abcdefghijklmnopqrst"
	if err = os.WriteFile(filepath.Join(state, "onedrive-owner.json"), []byte(`{"ClientID":"fixture","Namespace":"abcdefghijklmnopqrst","OAuth":{"access_token":"fixture","token_type":"Bearer","expiry":"2099-01-01T00:00:00Z"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	// codec is one of the three Engine 5.4.0 can name a file after (carrierCodec); the MIME type is the file's own.
	for _, tc := range []struct {
		ext, media, mime, codec string
		analyzed, lossless      bool
	}{
		{"wav", "wav", "audio/wav", "mp3", true, true}, {"flac", "flac", "audio/flac", "flac", true, true}, {"mp3", "mp3", "audio/mpeg", "mp3", true, false},
		{"aac", "aac", "audio/aac", "mp4a.40.2", false, false}, {"m4a", "m4a", "audio/mp4", "mp4a.40.2", false, false}, {"m4a", "alac", "audio/mp4", "mp4a.40.2", false, true}, {"alac", "alac", "audio/mp4", "mp4a.40.2", false, true},
		{"aif", "aiff", "audio/aiff", "mp3", false, true}, {"aiff", "aiff", "audio/aiff", "mp3", false, true}, {"ogg", "ogg", "audio/ogg", "mp3", true, false},
	} {
		for _, bgx := range []bool{false, true} { // Engine selected: every import is left to the player
			t.Run(tc.ext+"-"+tc.media+"-"+analyzerName(bgx), func(t *testing.T) {
				body := cloudMedia(t, tc.media)
				streamDir := filepath.Join(root, "Stream")
				j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: streamDir, AllowLossy: true}, Library: lib})
				defer j.Close()
				s := New(Config{UIDir: t.TempDir(), StateDir: state, AccessToken: "test", HTTP: &http.Client{Transport: cloudWebTransport(func(r *http.Request) (*http.Response, error) {
					if !strings.HasSuffix(r.URL.Path, "/content") {
						return nil, fmt.Errorf("unexpected fixture request %s", r.URL.Path)
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{tc.mime}}, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body))}, nil
				})}}, j)
				defer s.Close()
				j.mu.Lock()
				j.aiBeatgrid = func() bool { return bgx }
				j.mu.Unlock()
				owner, err := s.ownerSession(providers.OneDrive)
				if err != nil {
					t.Fatal(err)
				}
				tr := providers.Track{ID: ns + ":" + base64.RawURLEncoding.EncodeToString([]byte(tc.media+"-"+tc.ext)) + ":0123456789abcdef." + tc.ext, Provider: providers.OneDrive, Title: "Test " + tc.media}
				v := Job{ID: "fixture", SessionID: owner.ID, Track: tr, Playlist: providers.OwnerPlaylist}
				// The fixture exercises the production job without CPU throttling.
				if err := j.run(t.Context(), v, nil); err != nil {
					t.Fatal(err)
				}
				j.mu.Lock()
				job := j.items[v.ID]
				cached := j.files[trackKey(tr)]
				j.mu.Unlock()
				if job.TrackID <= 0 || job.State != "done" || cached.dl == nil || cached.dl.Quality.Lossless != tc.lossless {
					t.Fatalf("job=%+v cache=%+v", job, cached.dl)
				}
				db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
				if err != nil {
					t.Fatal(err)
				}
				var analyzed, members, key int
				var grid []byte
				err = db.QueryRow("SELECT t.isAnalyzed,t.key,p.beatData,(SELECT count(*) FROM PlaylistEntity WHERE trackId=t.id) FROM Track t LEFT JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?", job.TrackID).Scan(&analyzed, &key, &grid, &members)
				db.Close()
				if err != nil || (analyzed != 0) != (tc.analyzed && bgx) || (len(grid) > 0) != (tc.analyzed && bgx) || (key == -1) == (tc.analyzed && bgx) || members != 1 {
					t.Fatalf("row: analyzed=%d key=%d grid=%d membership=%d err=%v", analyzed, key, len(grid), members, err)
				}
				ref := trackRef{session: owner.ID, track: tr}
				id := s.tidal.addTrack(ref)
				// Request the stream before the manifest, which independently enqueues
				// an overview. A cloud-only early return would still serve the bytes
				// but would leave the shared stream-hook queue uninitialized.
				streamExt := tc.ext
				if streamExt == "alac" || streamExt == "m4a" {
					streamExt = "mp4"
				}
				streamFile := fmt.Sprintf("%d.%s", id, streamExt)
				request := httptest.NewRequest("GET", "/v1/stream/"+streamFile, nil)
				request.SetPathValue("file", streamFile)
				request.Header.Set("Range", "bytes=0-11")
				reply := httptest.NewRecorder()
				s.tidal.stream(reply, request)
				s.streamOvMu.Lock()
				hooksRan := s.streamOv != nil
				s.streamOvMu.Unlock()
				if reply.Code != 206 || !hooksRan {
					t.Fatalf("cloud stream bypassed shared hooks: HTTP %d, hooks=%t", reply.Code, hooksRan)
				}
				request = httptest.NewRequest("GET", "http://deck/v1/tracks", nil)
				request.SetPathValue("id", fmt.Sprint(id))
				reply = httptest.NewRecorder()
				s.tidal.playbackInfo(reply, request)
				var response struct{ Manifest string }
				if reply.Code != 200 || json.Unmarshal(reply.Body.Bytes(), &response) != nil {
					t.Fatalf("manifest: %d %s", reply.Code, reply.Body.String())
				}
				b, err := base64.StdEncoding.DecodeString(response.Manifest)
				if err != nil {
					t.Fatal(err)
				}
				var m struct {
					MimeType, Codecs string
					URLs             []string
				}
				if err = json.Unmarshal(b, &m); err != nil || m.MimeType != tc.mime || m.Codecs != tc.codec || len(m.URLs) != 1 {
					t.Fatalf("manifest %s: %v", b, err)
				}
				request = httptest.NewRequest("GET", m.URLs[0], nil)
				request.SetPathValue("file", filepath.Base(request.URL.Path))
				request.Header.Set("Range", "bytes=0-11")
				reply = httptest.NewRecorder()
				s.tidal.stream(reply, request)
				if reply.Code != 206 || reply.Header().Get("Content-Type") != tc.mime || !bytes.Equal(reply.Body.Bytes(), body[:12]) {
					t.Fatalf("stream code=%d mime=%q", reply.Code, reply.Header().Get("Content-Type"))
				}
			})
		}
	}
}

func TestCloudCallbackPageLanguages(t *testing.T) {
	for lang, word := range map[string]string{"en": "Connected", "zh-CN": "已连接", "zh-TW": "已連接", "es": "Conectado"} {
		r := httptest.NewRequest("GET", "https://deck/oauth/google/callback?code=oneshot-redacted&state=oneshot-state", nil)
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		cloudLinkedPage(w, r)
		if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), word) || strings.Contains(w.Body.String(), "oneshot") {
			t.Errorf("%s: wrong callback page", lang)
		}
	}
}

// Both the deck and console must accept a configured, enabled owner's cloud
// scope. A missing login or a disabled service still conflicts; an unknown
// scope is a bad request and must not change the active source.
func TestCloudScopeUpdateRoutes(t *testing.T) {
	cloudTestConfig(t)
	for _, path := range []string{"/v1/enginex/ui", "/api/ui"} {
		t.Run(path, func(t *testing.T) {
			cfg := Config{UIDir: t.TempDir(), StateDir: t.TempDir(), AccessToken: "testing"}
			s := New(cfg, nil)
			defer s.Close()
			post := func(query string, want int) {
				t.Helper()
				req := httptest.NewRequest(http.MethodPost, path+"?"+query, nil)
				req.RemoteAddr = "127.0.0.1:1234"
				if path == "/api/ui" {
					req.Header.Set("Authorization", "Bearer testing")
				}
				w := httptest.NewRecorder()
				s.ServeHTTP(w, req)
				if w.Code != want {
					t.Errorf("%s: HTTP %d, want %d", query, w.Code, want)
				}
			}
			for _, scope := range []string{providers.GoogleDrive, providers.OneDrive} {
				post("scope="+scope, http.StatusConflict) // logged out
				const owner = `{"ClientID":"fixture","Namespace":"abcdefghijklmnopqrst","OAuth":{"access_token":"fixture","token_type":"Bearer","expiry":"2099-01-01T00:00:00Z"}}`
				if err := os.WriteFile(filepath.Join(cfg.StateDir, scope+"-owner.json"), []byte(owner), 0600); err != nil {
					t.Fatal(err)
				}
				post("scope="+scope, http.StatusConflict) // still off
				post("source_"+scope+"=1", http.StatusOK)
				post("scope="+scope, http.StatusOK)
				post("scope=not-a-provider", http.StatusBadRequest)
				if got := (&Server{cfg: cfg}).loadUI().Scope; got != scope {
					t.Errorf("persisted scope = %q, want %q", got, scope)
				}
			}
		})
	}
}
