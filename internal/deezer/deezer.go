// Package deezer implements direct Deezer login and streaming track decryption.
package deezer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/redirect"
	"golang.org/x/crypto/blowfish"
)

const (
	deezerGW  = "https://www.deezer.com/ajax/gw-light.php"
	userAgent = "Mozilla/5.0 (X11; Linux armv7l) AppleWebKit/537.36 Chrome/130.0 Safari/537.36"
)

// ErrSessionExpired marks errors indicating a cached Deezer session token or license
// token is no longer accepted and warrants a fresh Login.
var ErrSessionExpired = errors.New("deezer: session expired")

// IsAuthError reports whether err indicates an expired or rejected Deezer session.
func IsAuthError(err error) bool {
	return errors.Is(err, ErrSessionExpired)
}

var arlRe = regexp.MustCompile(`^[0-9a-fA-F]{120,300}$`)

func ValidARL(a string) bool { return arlRe.MatchString(a) }

// Session is a logged-in Deezer web session derived from an ARL cookie.
type Session struct {
	hc           *http.Client
	apiToken     string
	licenseToken string
	UserID       string
	UserName     string
	Lossless     bool
	HQ           bool
}

// CloseIdleConnections releases idle HTTP connections owned by this session.
func (s *Session) CloseIdleConnections() {
	if s != nil && s.hc != nil {
		s.hc.CloseIdleConnections()
	}
}

func Login(ctx context.Context, arl string) (*Session, error) {
	if !ValidARL(arl) {
		return nil, errors.New("ARL 格式不对（应为 120~300 位十六进制）")
	}
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse("https://www.deezer.com/")
	jar.SetCookies(u, []*http.Cookie{{Name: "arl", Value: arl, Path: "/", Domain: ".deezer.com"}})
	// The account client: every request of it carries the account (the ARL cookie of the
	// jar, the API token in the query, the licence and track tokens in a body), so a
	// redirect is followed only within the origin that was asked (#335 round 13).
	s := &Session{hc: &http.Client{Timeout: 30 * time.Second, Jar: jar, CheckRedirect: redirect.SameOrigin}}
	var r struct {
		Results struct {
			CheckForm string `json:"checkForm"`
			USER      struct {
				USERID   json.Number `json:"USER_ID"`
				BLOGNAME string      `json:"BLOG_NAME"`
				OPTIONS  struct {
					LicenseToken   string `json:"license_token"`
					WebHQ          bool   `json:"web_hq"`
					WebLossless    bool   `json:"web_lossless"`
					MobileLossless bool   `json:"mobile_lossless"`
				} `json:"OPTIONS"`
			} `json:"USER"`
		} `json:"results"`
	}
	q := url.Values{"method": {"deezer.getUserData"}, "input": {"3"}, "api_version": {"1.0"}, "api_token": {"null"}}
	if err := s.gw(ctx, q, nil, &r); err != nil {
		return nil, err
	}
	id, _ := r.Results.USER.USERID.Int64()
	if id <= 0 {
		return nil, errors.New("ARL 无效或已过期（Deezer 返回 USER_ID=0）")
	}
	s.UserID = strconv.FormatInt(id, 10)
	s.UserName = r.Results.USER.BLOGNAME
	s.apiToken = r.Results.CheckForm
	s.licenseToken = r.Results.USER.OPTIONS.LicenseToken
	s.Lossless = r.Results.USER.OPTIONS.WebLossless || r.Results.USER.OPTIONS.MobileLossless
	s.HQ = r.Results.USER.OPTIONS.WebHQ
	return s, nil
}

// ask sends a question of the account to Deezer. They change nothing there, so one that is lost on weak Wi-Fi is asked
// again after askTimeout; together that is no longer than the 30 s one try used to wait. The answer is read to its end.
const (
	askTries   = 3
	askTimeout = 10 * time.Second
)

func (s *Session) ask(ctx context.Context, method, address string, body []byte, most int64) (*http.Response, error) {
	var failed error
	for range askTries {
		resp, err := func() (*http.Response, error) {
			ctx, cancel := context.WithTimeout(ctx, askTimeout)
			defer cancel()
			var rd io.Reader
			if body != nil {
				rd = bytes.NewReader(body)
			}
			req, err := http.NewRequestWithContext(ctx, method, address, rd)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", userAgent)
			if body != nil {
				req.Header.Set("Content-Type", "application/json")
			}
			resp, err := s.hc.Do(req)
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			b, err := io.ReadAll(io.LimitReader(resp.Body, most))
			if err != nil {
				return nil, &url.Error{Op: method, URL: deezerGW, Err: err}
			}
			resp.Body = io.NopCloser(bytes.NewReader(b))
			return resp, nil
		}()
		if err == nil || ctx.Err() != nil {
			return resp, err
		}
		failed = err
	}
	return nil, failed
}

func (s *Session) gw(ctx context.Context, q url.Values, body any, out any) error {
	var b []byte
	method := "GET"
	if body != nil {
		b, _ = json.Marshal(body)
		method = "POST"
	}
	resp, err := s.ask(ctx, method, deezerGW+"?"+q.Encode(), b, 4<<20)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("deezer gw: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// download fetches and decrypts trackID into dst, best format first.
// It returns "flac" or "mp3".
func (s *Session) DownloadTrack(ctx context.Context, trackID, dst string, opts DownloadOptions) (string, error) {
	var song struct {
		Error   json.RawMessage `json:"error"`
		Results struct {
			SNGID      json.Number `json:"SNG_ID"`
			TrackToken string      `json:"TRACK_TOKEN"`
			Fallback   *struct {
				SNGID      json.Number `json:"SNG_ID"`
				TrackToken string      `json:"TRACK_TOKEN"`
			} `json:"FALLBACK"`
		} `json:"results"`
	}
	q := url.Values{"method": {"song.getData"}, "input": {"3"}, "api_version": {"1.0"}, "api_token": {s.apiToken}}
	if err := s.gw(ctx, q, map[string]string{"sng_id": trackID}, &song); err != nil {
		return "", err
	}
	sngID, token := song.Results.SNGID.String(), song.Results.TrackToken
	try := func(sngID, token string) (string, error) {
		if token == "" || sngID == "" {
			if len(song.Error) > 0 && string(song.Error) != "[]" && string(song.Error) != "{}" && string(song.Error) != "null" {
				return "", fmt.Errorf("deezer: no track token: %w", ErrSessionExpired)
			}
			return "", errors.New("deezer: no track token")
		}
		srcURL, format, err := s.mediaURL(ctx, token, opts)
		if err != nil {
			return "", err
		}
		return format, s.fetchDecrypt(ctx, srcURL, sngID, dst)
	}
	format, err := try(sngID, token)
	if err != nil && song.Results.Fallback != nil && song.Results.Fallback.TrackToken != "" {
		format, err = try(song.Results.Fallback.SNGID.String(), song.Results.Fallback.TrackToken)
	}
	return format, err
}

func (s *Session) mediaURL(ctx context.Context, trackToken string, opts DownloadOptions) (string, string, error) {
	formats := s.formats(opts)
	if len(formats) == 0 {
		return "", "", errors.New("deezer: account lacks requested audio quality")
	}
	body, _ := json.Marshal(map[string]any{
		"license_token": s.licenseToken,
		"media":         []any{map[string]any{"type": "FULL", "formats": formats}},
		"track_tokens":  []string{trackToken},
	})
	resp, err := s.ask(ctx, "POST", "https://media.deezer.com/v1/get_url", body, 1<<20)
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("deezer media: HTTP %d", resp.StatusCode)
	}
	var r struct {
		Data []struct {
			Media []struct {
				Format  string `json:"format"`
				Sources []struct {
					URL string `json:"url"`
				} `json:"sources"`
			} `json:"media"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", "", fmt.Errorf("deezer media: %v", err)
	}
	for _, d := range r.Data {
		for _, m := range d.Media {
			allowed := false
			for _, wanted := range formats {
				if wanted["format"] == m.Format {
					allowed = true
					break
				}
			}
			if !allowed {
				continue
			}
			if len(m.Sources) > 0 {
				f := "mp3"
				if m.Format == "FLAC" {
					f = "flac"
				}
				return m.Sources[0].URL, f, nil
			}
		}
		if len(d.Errors) > 0 {
			msg := d.Errors[0].Message
			lower := strings.ToLower(msg)
			if strings.Contains(lower, "token") || strings.Contains(lower, "license") || strings.Contains(lower, "auth") || strings.Contains(lower, "expired") || strings.Contains(lower, "unauthorized") {
				return "", "", fmt.Errorf("deezer media: %s: %w", msg, ErrSessionExpired)
			}
			return "", "", fmt.Errorf("deezer media: %s", msg)
		}
	}
	return "", "", fmt.Errorf("deezer media: no source (ARL lacks rights?): %w", ErrSessionExpired)
}

func blowfishKey(sngID string) []byte {
	const secret = "g4el58wc0zvf9na1"
	sum := md5.Sum([]byte(sngID))
	h := hex.EncodeToString(sum[:])
	key := make([]byte, 16)
	for i := range key {
		key[i] = h[i] ^ h[i+16] ^ secret[i]
	}
	return key
}

// Bound a stalled body, not the duration of a progressing track (#336 S24).
// The downloader has one slot shared by all pending tracks.
const mediaIdleTimeout = 30 * time.Second

// On weak Wi-Fi a song comes in pieces (#475): a connection that is cut or stands still is replaced after
// mediaReconnect by one that goes on where the last one stopped, as long as something still arrives. A song used to
// start from its first byte again on every LOAD, so one that needed longer than the line held never arrived.
const (
	mediaReconnect = 10 * time.Second
	mediaGiveUp    = time.Minute // without a line
	mediaFruitless = 3           // answers in a row that brought nothing new
	mediaStripe    = 3 * 2048    // where decryptStripe can begin
)

// TransferError is a song that did not come through although the account got it: no fault of the sign-in.
type TransferError struct{ error }

func (e TransferError) Unwrap() error { return e.error }

// errMediaAgain marks a transfer that can go on where it stopped; answered: the host was reached.
type errMediaAgain struct {
	error
	answered bool
}

func (e errMediaAgain) Unwrap() error { return e.error }

func (s *Session) fetchDecrypt(ctx context.Context, srcURL, sngID, dst string) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".part-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	var done, total int64 // whole stripes in f, and the song's size once the host has said it
	moved, pause, fruitless := time.Now(), 200*time.Millisecond, 0
	for {
		got, err := s.fetchFrom(ctx, srcURL, blowfishKey(sngID), f, done, &total)
		if err == nil {
			break
		}
		var again errMediaAgain
		if !errors.As(err, &again) || ctx.Err() != nil {
			return TransferError{err}
		}
		if again.answered {
			fruitless++
		}
		if got > done {
			done, moved, pause, fruitless = got, time.Now(), 200*time.Millisecond, 0
		} else if fruitless >= mediaFruitless || time.Since(moved) >= mediaGiveUp {
			return TransferError{again.error}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
			pause = min(2*pause, 2*time.Second)
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// fetchFrom writes the song to f from byte from on, in one connection, and says how many bytes of it f holds then, in
// whole stripes. total is 0 until the host has said how large the song is; without that a transfer cannot be continued.
func (s *Session) fetchFrom(ctx context.Context, srcURL string, key []byte, f *os.File, from int64, total *int64) (int64, error) {
	// Cancel only this attempt: a fallback must still have the parent budget.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, "GET", srcURL, nil)
	if err != nil {
		return 0, errors.New("deezer: invalid media URL")
	}
	req.Header.Set("User-Agent", userAgent)
	if from > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", from))
	}
	again := func(err error) error {
		if *total > 0 {
			return errMediaAgain{err, true}
		}
		return err
	}
	stalled := errors.New("deezer: media transfer stalled")
	idle := time.AfterFunc(mediaReconnect, func() { cancel(stalled) })
	defer idle.Stop()
	// The media client has no cookie jar: the CDN gets the signed URL and nothing of the
	// account, and may redirect to another host, without the signed URL as a Referer.
	hc := &http.Client{Timeout: 5 * time.Minute, Transport: s.hc.Transport, CheckRedirect: redirect.NoReferer}
	resp, err := hc.Do(req)
	if err != nil {
		return from, errMediaAgain{err, false} // nothing of the song came: ask again, whatever is known of it
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		from = 0 // the whole song, also from a host that does not know Range
	case from > 0 && resp.StatusCode == http.StatusPartialContent:
		if want := fmt.Sprintf("bytes %d-%d/%d", from, *total-1, *total); resp.Header.Get("Content-Range") != want {
			return 0, errors.New("deezer: unexpected byte range")
		}
	case from > 0 && (resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests):
		return from, again(fmt.Errorf("deezer cdn: HTTP %d", resp.StatusCode))
	default:
		return 0, fmt.Errorf("deezer cdn: HTTP %d", resp.StatusCode)
	}
	patience := mediaIdleTimeout
	if resp.ContentLength > 0 {
		*total, patience = from+resp.ContentLength, mediaReconnect
	} else {
		*total = 0
	}
	if err := f.Truncate(from); err != nil {
		return 0, err
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return 0, err
	}
	cw := &countWriter{w: f}
	idle.Reset(patience)
	err = decryptStripe(transportReader{resp.Body, idle, patience}, cw, key)
	idle.Stop()
	got := from + cw.n
	if context.Cause(ctx) == stalled {
		err = stalled
	}
	if cw.err != nil {
		return 0, cw.err // a full disk is no reason to ask for the song again
	}
	if err == nil && (cw.n == 0 || (resp.ContentLength >= 0 && cw.n != resp.ContentLength)) {
		err = errors.New("deezer: empty or truncated audio")
	}
	if err != nil {
		return got - got%mediaStripe, again(err)
	}
	return got, nil
}

// decryptStripe undoes Deezer's BF_CBC_STRIPE: every third 2048-byte chunk
// is Blowfish-CBC encrypted with a fixed IV.
func decryptStripe(r io.Reader, w io.Writer, key []byte) error {
	bf, err := blowfish.NewCipher(key)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	iv := []byte{0, 1, 2, 3, 4, 5, 6, 7}
	dec := cipher.NewCBCDecrypter(bf, iv)
	setIV, canResetIV := dec.(interface{ SetIV([]byte) })
	buf := make([]byte, 2048)
	for i := 0; ; i++ {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			chunk := buf[:n]
			if i%3 == 0 && n == 2048 {
				if i > 0 {
					if canResetIV {
						setIV.SetIV(iv)
					} else {
						dec = cipher.NewCBCDecrypter(bf, iv)
					}
				}
				dec.CryptBlocks(chunk, chunk)
			}
			if _, werr := bw.Write(chunk); werr != nil {
				return werr
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return bw.Flush()
		}
		if err != nil {
			return err
		}
	}
}

// DownloadOptions chooses the source format without transcoding. Bitrate uses
// Deemix values 9 (FLAC), 3 (MP3 320), and 1 (MP3 128); zero selects FLAC.
type DownloadOptions struct {
	Bitrate    int
	AllowLossy bool
}

func (s *Session) formats(opts DownloadOptions) []map[string]string {
	var out []map[string]string
	add := func(f string) { out = append(out, map[string]string{"cipher": "BF_CBC_STRIPE", "format": f}) }
	if opts.Bitrate == 0 || opts.Bitrate == 9 {
		if s.Lossless {
			add("FLAC")
		}
		if !opts.AllowLossy {
			return out
		}
	}
	if opts.Bitrate != 1 && s.HQ {
		add("MP3_320")
	}
	if opts.Bitrate == 3 && !opts.AllowLossy {
		return out
	}
	add("MP3_128")
	return out
}

type countWriter struct {
	w   io.Writer
	n   int64
	err error
}

func (w *countWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.n += int64(n)
	w.err = err
	return n, err
}

// io.ReadFull also uses ErrUnexpectedEOF for a legitimate final partial
// stripe. Preserve a transport's own ErrUnexpectedEOF as a hard failure.
type transportReader struct {
	io.Reader
	idle     *time.Timer
	patience time.Duration
}

func (r transportReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	// A slow reader may make progress without filling an entire stripe.
	if n > 0 {
		r.idle.Reset(r.patience)
	}
	if err == io.ErrUnexpectedEOF {
		err = errors.New("deezer: truncated audio stream")
	}
	return n, err
}
