package providers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type cloudRT func(*http.Request) (*http.Response, error)

func (f cloudRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func cloudResponse(status int, b string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(b)), ContentLength: int64(len(b))}
}
func cloudTestToken() cloudOAuthToken {
	return cloudOAuthToken{AccessToken: "fixture-access", RefreshToken: "fixture-refresh", TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)}
}
func cloudWith(t *testing.T, kind, path string, fn cloudRT) *Cloud {
	t.Helper()
	t.Setenv("ENGINEX_"+strings.ToUpper(kind)+"_CLIENT_ID", "fixture-client")
	if kind == GoogleDrive {
		t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "fixture-secret")
		t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "https://deck.example/oauth/google/callback")
	}
	c, e := NewCloud(kind, path, fn)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func cloudReady(t *testing.T, kind string, fn cloudRT) *Cloud {
	c := cloudWith(t, kind, "", fn)
	c.token = cloudToken{OAuth: cloudTestToken(), Namespace: RandomID()}
	return c
}
func TestCloudGooglePKCE(t *testing.T) {
	var challenge string
	path := filepath.Join(t.TempDir(), "owner.json")
	c := cloudWith(t, GoogleDrive, path, func(r *http.Request) (*http.Response, error) {
		r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.URL.Host != "oauth2.googleapis.com" || r.Form.Get("grant_type") != "authorization_code" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.Form.Get("redirect_uri") != "https://deck.example/oauth/google/callback" {
			t.Error("wrong exchange")
		}
		return cloudResponse(200, `{"access_token":"fixture","refresh_token":"test","expires_in":3600,"token_type":"Bearer"}`), nil
	})
	d, e := c.BeginDeviceAuth(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(d.URL)
	q := u.Query()
	challenge = q.Get("code_challenge")
	if u.Host != "accounts.google.com" || q.Get("code_challenge_method") != "S256" || q.Get("scope") != "https://www.googleapis.com/auth/drive.readonly" || q.Get("state") == "" || strings.Contains(d.URL, "fixture-secret") {
		t.Fatal("bad authorization URI")
	}
	if e = c.CompleteGoogle(t.Context(), "mismatch", "code"); !errors.Is(e, ErrCloudGrant) {
		t.Fatal(e)
	}
	if e = c.CompleteGoogle(t.Context(), q.Get("state"), "code"); e != nil {
		t.Fatal(e)
	}
	if e = c.CompleteGoogle(t.Context(), q.Get("state"), "code"); !errors.Is(e, ErrCloudGrant) {
		t.Fatal("replay", e)
	}
	if st, e := os.Stat(path); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, e)
	}
	if next := cloudWith(t, GoogleDrive, path, nil); !next.Ready() || next.current().Namespace != c.current().Namespace {
		t.Fatal("restore failed")
	}
	if e = c.Logout(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func TestCloudDeviceGrantStatusMatrix(t *testing.T) {
	for _, entry := range []struct {
		code     int
		body     string
		terminal bool
		delay    int
	}{{400, "authorization_pending", false, 1}, {400, "slow_down", false, 6}, {428, "", false, 1}, {429, "", false, 17}, {400, "expired_token", true, 0}, {400, "access_denied", true, 0}, {400, "authorization_declined", true, 0}, {400, "bad_verification_code", true, 0}, {401, "invalid_client", true, 0}} {
		t.Run(entry.body+string(rune(entry.code)), func(t *testing.T) {
			calls := 0
			c := cloudWith(t, OneDrive, "", func(r *http.Request) (*http.Response, error) {
				r.ParseForm()
				if strings.HasSuffix(r.URL.Path, "/devicecode") {
					if r.Form.Get("scope") != "Files.Read offline_access" {
						t.Error("wrong scope")
					}
					return cloudResponse(200, `{"device_code":"fixture-device","user_code":"ABCD","verification_uri":"https://www.microsoft.com/devicelogin","expires_in":900,"interval":1}`), nil
				}
				calls++
				if r.Form.Get("device_code") != "fixture-device" {
					t.Error("bad grant")
				}
				if calls == 1 {
					resp := cloudResponse(entry.code, `{"error":"`+entry.body+`"}`)
					if entry.code == 429 {
						resp.Header.Set("Retry-After", "17")
					}
					return resp, nil
				}
				return cloudResponse(200, `{"access_token":"fixture","refresh_token":"renew","token_type":"Bearer","expires_in":3600}`), nil
			})
			now := time.Now()
			c.now = func() time.Time { return now }
			d, e := c.BeginDeviceAuth(t.Context())
			if e != nil || d.UserCode != "ABCD" {
				t.Fatal(d, e)
			}
			b, _ := json.Marshal(d)
			if strings.Contains(string(b), "fixture-device") {
				t.Fatal("exposed private device code")
			}
			if done, e := c.PollDeviceAuth(t.Context()); e != nil || done || calls != 0 {
				t.Fatal(done, e, calls)
			}
			now = now.Add(time.Second)
			done, e := c.PollDeviceAuth(t.Context())
			if done || entry.terminal != (e != nil) {
				t.Fatal(done, e)
			}
			if entry.terminal {
				if _, e = c.PollDeviceAuth(t.Context()); e == nil {
					t.Fatal("terminal grant reused")
				}
				return
			}
			now = now.Add(time.Duration(entry.delay)*time.Second - time.Millisecond)
			_, _ = c.PollDeviceAuth(t.Context())
			if calls != 1 {
				t.Fatal("early poll")
			}
			now = now.Add(time.Millisecond)
			done, e = c.PollDeviceAuth(t.Context())
			if e != nil || !done || !c.Ready() {
				t.Fatal(done, e)
			}
		})
	}
}
func TestCloudFailClosedAndCorruptToken(t *testing.T) {
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "")
	if CloudConfigured(OneDrive) {
		t.Fatal("no registration")
	}
	path := filepath.Join(t.TempDir(), "owner.json")
	os.WriteFile(path, []byte("not json"), 0600)
	if cloudWith(t, OneDrive, path, nil).Ready() {
		t.Fatal("corrupt token treated as ready")
	}
}
func TestCloudRefreshHerdAnd401(t *testing.T) {
	var ref, api atomic.Int32
	c := cloudReady(t, OneDrive, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "login.microsoftonline.com" {
			ref.Add(1)
			return cloudResponse(200, `{"access_token":"new","token_type":"Bearer","expires_in":3600}`), nil
		}
		switch r.Header.Get("Authorization") {
		case "Bearer fixture-access":
			return cloudResponse(401, ""), nil
		case "Bearer new":
			api.Add(1)
			return cloudResponse(200, `{"value":[]}`), nil
		default:
			t.Error("missing header")
		}
		return cloudResponse(400, ""), nil
	})
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			<-start
			if _, e := c.Tracks(t.Context(), "root"); e != nil {
				t.Error(e)
			}
		})
	}
	close(start)
	wg.Wait()
	if n := ref.Load(); n != 1 || api.Load() != 24 {
		t.Fatal(n, api.Load())
	}
}
func TestCloudGraphPagingAndOrigin(t *testing.T) {
	var calls int
	c := cloudReady(t, OneDrive, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "graph.microsoft.com" {
			t.Fatal("untrusted origin requested")
		}
		if calls == 1 {
			return cloudResponse(200, `{"value":[{"id":"X","name":"cut.aiff","file":{"mimeType":"audio/aiff"}},{"id":"Y","name":"image.jpg","file":{}}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/me/drive/root/children?$skiptoken=abc"}`), nil
		}
		return cloudResponse(200, `{"value":[{"id":"Z","name":"extra","file":{"mimeType":"audio/wav"}}],"@odata.nextLink":"https://not-an-api.invalid/next"}`), nil
	})
	list, e := c.Tracks(t.Context(), "root")
	if e == nil || len(list) != 2 || calls != 2 || !strings.HasSuffix(list[0].ID, ".aiff") || !strings.HasSuffix(list[1].ID, ".wav") {
		t.Fatal(list, e, calls)
	}
	for _, x := range []string{"..", "a/b", `a\b`, "bad\x00part"} {
		if _, e = c.Tracks(t.Context(), x); e == nil {
			t.Fatal(x)
		}
	}
}
func TestCloudDriveEscapingOpaquePagination(t *testing.T) {
	calls := 0
	q := `d'j\mix`
	c := cloudReady(t, GoogleDrive, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "www.googleapis.com" || r.URL.Query().Get("q") != `trashed = false and name contains 'd\'j\\mix'` {
			t.Fatal(r.URL)
		}
		if calls == 1 {
			return cloudResponse(200, `{"nextPageToken":"https://other.invalid/a?b=c&x=y"}`), nil
		}
		if r.URL.Query().Get("pageToken") != "https://other.invalid/a?b=c&x=y" {
			t.Fatal(r.URL)
		}
		return cloudResponse(200, `{"files":[{"id":"x","name":"x.flac","mimeType":"audio/flac"}]}`), nil
	})
	v, e := c.Search(t.Context(), q)
	if e != nil || len(v) != 1 || calls != 2 {
		t.Fatal(v, e, calls)
	}
}
func TestCloudSignedDownloadPrivateAndContainer(t *testing.T) {
	for _, dest := range []string{"https://tenant.sharepoint.com/signed?fixture=yes", "https://untrusted.invalid/signed", "https://tenant.sharepoint.com.untrusted.invalid/signed", "http://tenant.sharepoint.com/signed"} {
		t.Run(dest, func(t *testing.T) {
			calls := 0
			c := cloudReady(t, OneDrive, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host == "graph.microsoft.com" {
					if r.Header.Get("Authorization") == "" {
						t.Fatal("missing API auth")
					}
					v := cloudResponse(302, "")
					v.Header.Set("Location", dest)
					v.Request = r
					return v, nil
				}
				if r.URL.Host != "tenant.sharepoint.com" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" {
					t.Fatal("bad signed request")
				}
				v := cloudResponse(200, "RIFFxxxxWAVEfmt data")
				v.Header.Set("Content-Type", "application/octet-stream")
				return v, nil
			})
			tr, _ := c.track(cloudItem{ID: "track-1", Name: "one.WAV", File: &struct {
				MIME string `json:"mimeType"`
			}{MIME: "audio/wav"}}, c.current().Namespace)
			dir := t.TempDir()
			got, e := c.DownloadTrack(t.Context(), tr.ID, dir)
			if strings.HasPrefix(dest, "https://tenant.sharepoint.com/") {
				if e != nil || filepath.Ext(got) != ".wav" || calls != 2 {
					t.Fatal(got, e, calls)
				}
				other := cloudReady(t, OneDrive, nil)
				if _, e = other.DownloadTrack(t.Context(), tr.ID, dir); e == nil {
					t.Fatal("reused a different account's cache")
				}
				_, e = c.DownloadTrack(t.Context(), tr.ID, dir)
				if e != nil || calls != 2 {
					t.Fatal(e, calls)
				}
			} else {
				files, _ := os.ReadDir(dir)
				if e == nil || calls != 1 || len(files) != 0 {
					t.Fatal(e, calls, files)
				}
			}
		})
	}
}
func TestCloudBoundsAndRetryAfter(t *testing.T) {
	if _, e := readCloud(strings.NewReader("123"), 2); e == nil {
		t.Fatal("accepted too much")
	}
	for _, code := range []int{403, 428, 429} {
		c := cloudReady(t, OneDrive, func(*http.Request) (*http.Response, error) {
			r := cloudResponse(code, "")
			r.Header.Set("Retry-After", "17")
			return r, nil
		})
		_, e := c.Tracks(context.Background(), "root")
		if !errors.Is(e, StatusError(code)) {
			t.Fatal(code, e)
		}
		if code == 429 {
			var r *RateLimited
			if !errors.As(e, &r) || r.RetryAfter != 17*time.Second {
				t.Fatal(e)
			}
		}
	}
	for _, ext := range []string{"mp3", "flac", "wav", "aiff", "aif", "m4a", "aac", "ogg", "alac"} {
		if x := cloudExt("Set."+strings.ToUpper(ext), ""); x != "."+ext {
			t.Fatal(ext, x)
		}
	}
	for _, name := range []string{"../track.wav", `sub\track.mp3`, "\x00x.wav", ".", "..", "run.exe"} {
		if x := cloudExt(name, "audio/mpeg"); x != "" {
			t.Fatal(name, x)
		}
	}
	if cloudAudioHeader([]byte("<html>denied</html>"), ".mp3") {
		t.Fatal("invalid content")
	}
}

func TestCloudCacheConfinementCodecAndCancel(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	wav := "RIFFxxxxWAVEdata"
	os.WriteFile(filepath.Join(other, "outside"), []byte(wav), 0600)
	if e := os.Symlink(filepath.Join(other, "outside"), filepath.Join(dir, "cloud-x.wav")); e != nil {
		t.Fatal(e)
	}
	if f, _, e := OpenCloudAudio(dir, "cloud-x.wav"); e == nil {
		f.Close()
		t.Fatal("followed a symlink")
	}
	if f, _, e := OpenCloudAudio(dir, "../outside"); e == nil {
		f.Close()
		t.Fatal("path escaped")
	}
	box := func(k string, b []byte) []byte {
		h := make([]byte, 8)
		binary.BigEndian.PutUint32(h, uint32(8+len(b)))
		copy(h[4:], k)
		return append(h, b...)
	}
	for _, k := range []string{"alac", "mp4a"} {
		payload := make([]byte, 8)
		binary.BigEndian.PutUint32(payload[4:], 1)
		container := box("stsd", append(payload, box(k, nil)...))
		for _, path := range []string{"stbl", "minf", "mdia", "trak", "moov"} {
			container = box(path, container)
		}
		name := "cloud-m4a" + k + ".m4a"
		os.WriteFile(filepath.Join(dir, name), append(box("ftyp", []byte("M4A ")), container...), 0600)
		c, ext, e := CloudCodec(dir, name)
		want := k
		if k == "mp4a" {
			want = "mp4a.40.2"
		}
		if e != nil || c != want || ext != "mp4" {
			t.Fatal(c, ext, e)
		}
	}
	os.WriteFile(filepath.Join(dir, "cloud-a.aac"), append([]byte{0xff, 0xf1, 0x50}, make([]byte, 12)...), 0600)
	if c, s, e := CloudCodec(dir, "cloud-a.aac"); e != nil || c != "mp4a.40.2" || s != "aac" {
		t.Fatal(c, s, e)
	}
	entered := make(chan struct{})
	c := cloudReady(t, OneDrive, func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, e := c.Tracks(ctx, "root"); done <- e }()
	<-entered
	cancel()
	select {
	case e := <-done:
		if !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("request did not cancel")
	}
}
func TestCloudGraphNextLinkCannotChangeResource(t *testing.T) {
	for _, link := range []string{"https://graph.microsoft.com/v1.0/me/messages", "https://graph.microsoft.com/v1.0/me/drive/root/children?skip=" + strings.Repeat("s", 20000)} {
		calls := 0
		c := cloudReady(t, OneDrive, func(*http.Request) (*http.Response, error) {
			calls++
			b, _ := json.Marshal(map[string]any{"@odata.nextLink": link})
			return cloudResponse(200, string(b)), nil
		})
		if _, e := c.Tracks(t.Context(), "root"); e == nil || calls != 1 {
			t.Fatal(calls, e)
		}
	}
}

func TestCloudTaggedADTSAndAuthenticatedCompletion(t *testing.T) {
	dir := t.TempDir()
	valid := append([]byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 3, 'a', 'b', 'c'}, []byte{0xff, 0xf1, 0x50, 0x40, 0, 0xff, 0xfc}...)
	name := "cloud-adts.aac"
	if err := os.WriteFile(filepath.Join(dir, name), valid, 0600); err != nil {
		t.Fatal(err)
	}
	if codec, ext, err := CloudCodec(dir, name); err != nil || codec != "mp4a.40.2" || ext != "aac" {
		t.Fatal(codec, ext, err)
	}
	valid[9] = 0x80
	if err := os.WriteFile(filepath.Join(dir, name), valid, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CloudCodec(dir, name); err == nil {
		t.Fatal("accepted invalid synchsafe size")
	}
	c := cloudReady(t, OneDrive, func(*http.Request) (*http.Response, error) {
		t.Fatal("polled network for completed grant")
		return nil, nil
	})
	c.done = true
	c.handoff.Expires = c.now()
	if done, err := c.PollDeviceAuth(t.Context()); !done || err != nil {
		t.Fatal(done, err)
	}
	c.retired = true
	if _, err := c.PollDeviceAuth(t.Context()); err == nil {
		t.Fatal("retired account advertised a completed grant")
	}
}
