package deemixclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const (
	// An audio host may take this long to start sending.
	mediaFirstByte = 90 * time.Second
	maxMediaBytes  = 2 << 30
	maxPartBytes   = 64 << 20
	// The deck's link fills at about 16 requests; 8 in lockstep got half of it.
	partsAtOnce = 16
)

// A media or cover body read that makes no forward progress for this long is
// cancelled so a half-open CDN connection cannot wedge a track load for 30 min.
var mediaStallTimeout = 30 * time.Second

type stallReader struct {
	r       io.Reader
	timeout time.Duration
	mu      sync.Mutex
	timer   *time.Timer
	stopped bool
}

func newStallReader(r io.Reader, timeout time.Duration, cancel context.CancelFunc) *stallReader {
	sr := &stallReader{r: r, timeout: timeout}
	if timeout > 0 {
		sr.timer = time.AfterFunc(timeout, func() {
			sr.mu.Lock()
			stopped := sr.stopped
			sr.stopped = true
			sr.mu.Unlock()
			if !stopped {
				cancel()
			}
		})
	}
	return sr
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 && s.timer != nil {
		s.mu.Lock()
		if !s.stopped {
			s.timer.Reset(s.timeout)
		}
		s.mu.Unlock()
	}
	return n, err
}

func (s *stallReader) Stop() {
	if s.timer == nil {
		return
	}
	s.mu.Lock()
	s.stopped = true
	s.timer.Stop()
	s.mu.Unlock()
}

// Only downloads this pipeline named are ever evicted: Save's and Deemix's <id>.
// subsonic-<id> is the name Subsonic downloads had up to 5.3.0.5; they are nas-<hash> now.
var evictable = regexp.MustCompile(`^((netease-|soundcloud-|beatport-)?\d+\.(flac|mp3|mp4)|spotify-[A-Za-z0-9]+\.(ogg|flac|mp3|mp4)|applemusic-(i\.)?[A-Za-z0-9]+\.flac|official-[a-z0-9]+-[A-Za-z0-9._]+\.(ogg|flac|mp3|mp4)|cloud-[0-9a-f]{64}\.(flac|mp3|ogg|m4a|aac|wav|aif|aiff|alac)|nas-[0-9a-f]{64}\.[^/]*|subsonic-[A-Za-z0-9_-]*\.[^/]*)$`)

// A cache name is one plain file name. It is built from a track ID that came from outside,
// so a name with a path in it is never joined to the cache directory.
var errBadName = errors.New("audio: invalid file name")

func badName(name string) bool {
	return name == "" || filepath.Base(name) != name || strings.HasPrefix(name, ".")
}

// defaultMedia sends no Referer on a redirect, and a request marked as carrying a
// credential (providers.WithCredential: a signed NAS cover) follows redirects only
// within its own origin.
var defaultMedia = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = mediaFirstByte
	t.MaxIdleConnsPerHost = partsAtOnce
	return &http.Client{Transport: t, CheckRedirect: providers.CheckRedirect(false, nil)}
}()

var chmodFile = os.Chmod

func chmodPerm(path string, mode os.FileMode) error {
	err := chmodFile(path, mode)
	if err == nil || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
		return nil
	}
	return err
}

// removeOtherFormats keeps only keep among name's audio extensions so Cached always finds the latest download.
func (c *Client) removeOtherFormats(name, keep string) {
	if badName(name) || strings.Contains(name, "..") {
		return
	}
	baseDir := filepath.Clean(c.DownloadDir)
	for _, ext := range []string{".flac", ".mp3", ".mp4", ".ogg"} {
		other := filepath.Clean(filepath.Join(baseDir, name+ext))
		if !strings.HasPrefix(other, baseDir+string(filepath.Separator)) || other == filepath.Clean(keep) {
			continue
		}
		if os.Remove(other) == nil {
			canon := canonicalCachePath(other)
			c.mu.Lock()
			delete(c.lastUsed, canon)
			c.mu.Unlock()
		}
	}
}

func (c *Client) media() *http.Client {
	if c.Media != nil {
		return c.Media
	}
	return defaultMedia
}

func (c *Client) accept(path string) (*Download, error) {
	q, err := Inspect(path)
	if err != nil {
		return nil, err
	}
	if !q.Lossless && !c.lossyAllowed() {
		return nil, errors.New("deemix: MP3 fallback needs explicit --allow-320k")
	}
	return &Download{Path: path, Quality: q}, nil
}

// Cached returns an earlier Save under name, so a restart does not fetch it again.
func (c *Client) Cached(name string) *Download {
	dl := c.cachedLookup(name)
	if dl != nil {
		c.rememberActive(dl.Path)
	}
	return dl
}

func (c *Client) cachedLookup(name string) *Download {
	if badName(name) || strings.Contains(name, "..") {
		return nil
	}
	baseDir := filepath.Clean(c.DownloadDir)
	for _, ext := range []string{".flac", ".mp3"} {
		cand := filepath.Clean(filepath.Join(baseDir, name+ext))
		if !strings.HasPrefix(cand, baseDir+string(filepath.Separator)) {
			continue
		}
		if dl, err := c.accept(cand); err == nil {
			return dl
		}
	}
	path := filepath.Clean(filepath.Join(baseDir, name+".mp4"))
	if strings.HasPrefix(path, baseDir+string(filepath.Separator)) && isMP4(path) {
		return &Download{Path: path, Quality: Quality{Label: "[AAC]", Format: "mp4"}}
	}

	return c.cachedOgg(name)
}

func (c *Client) cachedOgg(name string) *Download {
	if badName(name) || strings.Contains(name, "..") {
		return nil
	}
	baseDir := filepath.Clean(c.DownloadDir)
	oggPath := filepath.Clean(filepath.Join(baseDir, name+".ogg"))
	if !strings.HasPrefix(oggPath, baseDir+string(filepath.Separator)) {
		return nil
	}
	if st, err := os.Stat(oggPath); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		if q, err := Inspect(oggPath); err == nil {
			return &Download{Path: oggPath, Quality: q}
		}
		// Keep synthetic/offline cache entries usable; decoding still validates audio.
		return &Download{Path: oggPath, Quality: Quality{Label: "[320k]", Format: "ogg", SampleRate: 44100, Lossless: false}}
	}
	return nil
}

func isMP4(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [8]byte
	_, err = io.ReadFull(f, head[:])
	return err == nil && string(head[4:]) == "ftyp"
}

// SaveParts joins the segments of one stream into name.ext, keeping what is checked
// to be whole audio. Long DJ sets come this way, so a segment gets a few attempts.
func (c *Client) SaveParts(ctx context.Context, name, ext string, urls []string) (*Download, error) {
	if badName(name) {
		return nil, errBadName
	}
	if ext != "mp3" && ext != "mp4" {
		return nil, errors.New("audio: unsupported format")
	}
	if len(urls) == 0 {
		return nil, errors.New("audio: no segments")
	}
	if err := os.MkdirAll(c.DownloadDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(c.DownloadDir, ".part-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if len(urls) == 1 {
		err = c.fetchSingle(ctx, f, urls[0])
	} else {
		err = c.fetchParts(ctx, f, wholeParts(urls))
	}
	if err != nil {
		return nil, err
	}
	if err = f.Sync(); err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	var dl *Download
	if ext == "mp4" {
		if !isMP4(f.Name()) {
			return nil, errors.New("audio: not an MP4 file")
		}
		dl = &Download{Quality: Quality{Label: "[AAC]", Format: "mp4"}}
	} else {
		q, err := Inspect(f.Name())
		if err != nil {
			return nil, err
		}
		if q.Format != "mp3" {
			return nil, errors.New("audio: not an MP3 file")
		}
		dl = &Download{Quality: q}
	}
	dl.Path = filepath.Join(c.DownloadDir, name+"."+ext)
	if err = chmodPerm(f.Name(), 0o644); err != nil {
		return nil, err
	}
	if err = os.Rename(f.Name(), dl.Path); err != nil {
		return nil, err
	}
	c.removeOtherFormats(name, dl.Path)
	c.rememberActive(dl.Path)
	c.Trim(dl.Path)
	return dl, nil
}

func retryablePartStatus(code int) bool {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return false
	default:
		return true
	}
}

func waitRetryBackoff(ctx context.Context, attempt int) error {
	if attempt <= 0 {
		return nil
	}
	delay := time.Duration(100<<(attempt-1)) * time.Millisecond
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// fetchSingle streams one whole-file URL directly to f with retries and no 64 MiB RAM buffer.
func (c *Client) fetchSingle(ctx context.Context, f *os.File, address string) error {
	var last error
	buf := make([]byte, 64<<10)
	for attempt := 0; attempt < 3; attempt++ {
		if err := waitRetryBackoff(ctx, attempt); err != nil {
			return err
		}
		if attempt > 0 {
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			if err := f.Truncate(0); err != nil {
				return err
			}
		}
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return errors.New("audio: invalid address")
		}
		resp, err := c.media().Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = errors.New("audio: transfer failed")
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			last = fmt.Errorf("audio: HTTP %d", resp.StatusCode)
			if !retryablePartStatus(resp.StatusCode) {
				return last
			}
			continue
		}
		if resp.ContentLength > maxMediaBytes {
			resp.Body.Close()
			return errors.New("audio: incomplete or oversized transfer")
		}
		n, copyErr := io.CopyBuffer(f, io.LimitReader(resp.Body, maxMediaBytes+1), buf)
		resp.Body.Close()
		if copyErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = errors.New("audio: transfer interrupted")
			continue
		}
		if n > maxMediaBytes {
			return errors.New("audio: incomplete or oversized transfer")
		}
		if resp.ContentLength >= 0 && n != resp.ContentLength {
			last = errors.New("audio: transfer interrupted")
			continue
		}
		return nil
	}
	return last
}

// part is one request of a download: a whole address, or bytes from..to of it.
type part struct {
	url      string
	from, to int64 // to is inclusive; from < 0 asks for the whole response
}

func wholeParts(urls []string) []part {
	parts := make([]part, len(urls))
	for i, u := range urls {
		parts[i] = part{u, -1, -1}
	}
	return parts
}

// fetchParts keeps partsAtOnce requests going and writes the answers in order. A
// slow part holds back only its own slot, never a whole batch, and no more than
// partsAtOnce answers wait in memory.
func (c *Client) fetchParts(ctx context.Context, f io.Writer, parts []part) error {
	return c.fetchPartsFor(ctx, f, parts, 0, "")
}

func (c *Client) fetchPartsFor(ctx context.Context, f io.Writer, parts []part, total int64, etag string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		data []byte
		err  error
	}
	answers := make([]chan answer, len(parts))
	for i := range answers {
		answers[i] = make(chan answer, 1)
	}
	slots := make(chan struct{}, partsAtOnce)
	go func() {
		for i, p := range parts {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			go func() {
				data, err := c.fetchPart(ctx, p, total, etag)
				answers[i] <- answer{data, err}
			}()
		}
	}()
	for i := range parts {
		var a answer
		select {
		case a = <-answers[i]:
		case <-ctx.Done():
			return ctx.Err()
		}
		if a.err != nil {
			return a.err
		}
		if _, err := f.Write(a.data); err != nil {
			return err
		}
		<-slots
	}
	return nil
}

var byteRange = regexp.MustCompile(`(?i)^bytes ([0-9]+)-([0-9]+)/([0-9]+)$`)

func mediaRange(s string) (from, to, total int64, ok bool) {
	m := byteRange.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return
	}
	from, e1 := strconv.ParseInt(m[1], 10, 64)
	to, e2 := strconv.ParseInt(m[2], 10, 64)
	total, e3 := strconv.ParseInt(m[3], 10, 64)
	return from, to, total, e1 == nil && e2 == nil && e3 == nil && from <= to && to < total && total <= maxMediaBytes
}

// lineCut is a transfer that broke on the way, as opposed to one the host refused.
type lineCut string

func (e lineCut) Error() string { return string(e) }

func (c *Client) fetchPart(ctx context.Context, p part, total int64, etag string) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, again, err := c.tryPart(ctx, p, total, etag)
		if err == nil {
			providers.LineBack(ctx)
			return data, nil
		}
		// A part the host refuses, garbles or stalls gets three tries. One the line cut gets
		// as many as fit into the seconds a deck needs to be back on the network.
		var cut lineCut
		if !again || attempt >= 2 && !errors.As(err, &cut) || !providers.LinePause(ctx, attempt) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
	}
}

// tryPart asks for a part once; again says that another try makes sense.
func (c *Client) tryPart(ctx context.Context, p part, total int64, etag string) (data []byte, again bool, err error) {
	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", p.url, nil)
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return nil, false, errors.New("audio: invalid address")
	}
	want := http.StatusOK
	if p.from >= 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", p.from, p.to))
		if etag != "" {
			req.Header.Set("If-Range", etag)
		}
		want = http.StatusPartialContent
	}
	resp, err := c.media().Do(req)
	if err != nil {
		return nil, true, transferErr(err, "audio: transfer failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		return nil, true, fmt.Errorf("audio: HTTP %d", resp.StatusCode)
	}
	limit := int64(maxPartBytes)
	if p.from >= 0 {
		// A stale CDN response can be exactly the right length but repeat
		// an earlier section. Never splice it into the cached recording.
		from, to, size, ok := mediaRange(resp.Header.Get("Content-Range"))
		got := resp.Header.Get("ETag")
		if !ok || from != p.from || to != p.to || size != total || (etag != "" && got != "" && got != etag) {
			return nil, true, errors.New("audio: unexpected byte range")
		}
		limit = p.to - p.from + 1
	}
	sr := newStallReader(resp.Body, mediaStallTimeout, reqCancel)
	data, err = io.ReadAll(io.LimitReader(sr, limit+1))
	sr.Stop()
	switch {
	case err != nil && reqCtx.Err() == nil:
		return nil, true, transferErr(err, "audio: transfer interrupted")
	case err != nil || len(data) == 0 || int64(len(data)) > limit || (resp.ContentLength >= 0 && int64(len(data)) != resp.ContentLength),
		p.from >= 0 && int64(len(data)) != p.to-p.from+1:
		return nil, true, errors.New("audio: transfer interrupted")
	}
	return data, true, nil
}

// transferErr says what broke without quoting the address. A timeout has cost its time
// already, so only a line that is really gone is a lineCut.
func transferErr(err error, text string) error {
	var late interface{ Timeout() bool }
	if errors.As(err, &late) && late.Timeout() {
		return errors.New(text)
	}
	return lineCut(text)
}

// overCuts runs fetch, which writes to f from its start, again when the line cut it.
func overCuts(ctx context.Context, f *os.File, fetch func() error) error {
	for attempt := 0; ; attempt++ {
		err := fetch()
		if err == nil {
			providers.LineBack(ctx)
			return nil
		}
		var cut lineCut
		if !errors.As(err, &cut) || !providers.LinePause(ctx, attempt) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if err := f.Truncate(0); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
}

// coming tells whoever reads along where the file is and how long it will be.
func coming(ctx context.Context, f io.Writer, size int64) {
	if file, ok := f.(*os.File); ok {
		providers.Incoming(ctx, file.Name(), size)
	}
}

// splitBytes is the size of one ranged request; partsAtOnce of them fit in memory.
const splitBytes = 2 << 20

// fetchSplit downloads one file as parallel byte ranges. A host that ignores
// Range just sends it whole, which is kept as it comes.
func (c *Client) fetchSplit(ctx context.Context, f io.Writer, address string) error {
	reqCtx, reqCancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(reqCtx, "GET", address, nil)
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		reqCancel()
		return errors.New("audio: invalid address")
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", splitBytes-1))
	resp, err := c.media().Do(req)
	if err != nil {
		reqCancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return transferErr(err, "audio: transfer failed")
	}
	sr := newStallReader(resp.Body, mediaStallTimeout, reqCancel)
	cleanup := func() {
		sr.Stop()
		resp.Body.Close()
		reqCancel()
	}
	switch resp.StatusCode {
	case http.StatusOK:
		coming(ctx, f, resp.ContentLength)
		n, err := io.Copy(f, io.LimitReader(sr, maxMediaBytes+1))
		stalled := reqCtx.Err() != nil
		cleanup()
		if err != nil {
			return bodyErr(ctx, err, stalled)
		}
		if n > maxMediaBytes || (resp.ContentLength >= 0 && n != resp.ContentLength) {
			return errors.New("audio: incomplete or oversized transfer")
		}
		return nil
	case http.StatusPartialContent:
	default:
		code := resp.StatusCode
		cleanup()
		return fmt.Errorf("audio: HTTP %d", code)
	}
	from, to, total, ok := mediaRange(resp.Header.Get("Content-Range"))
	if !ok || from != 0 {
		cleanup()
		return errors.New("audio: unexpected byte range")
	}
	coming(ctx, f, total)
	n, err := io.Copy(f, io.LimitReader(sr, to+2))
	stalled := reqCtx.Err() != nil
	cleanup()
	if err != nil {
		return bodyErr(ctx, err, stalled)
	}
	if n != to+1 {
		return errors.New("audio: transfer interrupted")
	}
	var parts []part
	for at := to + 1; at < total; at += splitBytes {
		parts = append(parts, part{address, at, min(at+splitBytes, total) - 1})
	}
	// If-Range requires a strong validator; an untagged host still gets the
	// same offset, total and body-length checks.
	etag := resp.Header.Get("ETag")
	if len(etag) < 2 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		etag = ""
	}
	if err := c.fetchPartsFor(ctx, f, parts, total, etag); err != nil {
		var cut lineCut
		if errors.As(err, &cut) {
			return errors.New(string(cut)) // it had its tries: not the whole file once more
		}
		return err
	}
	return nil
}

// bodyErr is a body that did not arrive: cut by the line, unless ctx is over, the host stalled
// or the file could not be written (a full disk is not a reason to fetch the song again).
func bodyErr(ctx context.Context, err error, stalled bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if stalled || errors.As(err, new(*fs.PathError)) {
		return errors.New("audio: transfer interrupted")
	}
	return transferErr(err, "audio: transfer interrupted")
}

// SaveSplit stores the file at address as name.flac or name.mp3, fetched as
// parallel byte ranges. WAV and AIFF are re-encoded to FLAC with the same samples.
// The caller decides whether MP3 is acceptable; this keeps whichever arrived.
func (c *Client) SaveSplit(ctx context.Context, name, address string) (*Download, error) {
	if badName(name) {
		return nil, errBadName
	}
	if err := os.MkdirAll(c.DownloadDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(c.DownloadDir, ".part-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = overCuts(ctx, f, func() error { return c.fetchSplit(ctx, f, address) }); err != nil {
		return nil, err
	}
	if err = f.Sync(); err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	path := f.Name()
	if converted, err := pcmToFLAC(path); err == nil {
		defer os.Remove(converted)
		path = converted
	} else if !errors.Is(err, errNotPCM) {
		return nil, err
	}
	q, err := Inspect(path)
	if err != nil {
		return nil, err
	}
	final := filepath.Join(c.DownloadDir, name+"."+q.Format)
	if err = chmodPerm(path, 0o644); err != nil {
		return nil, err
	}
	if err = os.Rename(path, final); err != nil {
		return nil, err
	}
	c.removeOtherFormats(name, final)
	c.rememberActive(final)
	c.Trim(final)
	return &Download{Path: final, Quality: q}, nil
}

// RemoveStaleParts clears unfinished downloads left by a previous run. Every writer of
// the cache has its own temporary name: a NAS download, a cloud drive's and a tag
// rewrite too. Trim counts them against the cache budget and never evicts them.
// deemixd clears its own (.deemix-*.part) when it starts.
func (c *Client) RemoveStaleParts() {
	for _, pattern := range []string{".part-*", ".tmp-download-*", ".cloud-*.part", ".*.tag.tmp"} {
		parts, _ := filepath.Glob(filepath.Join(c.DownloadDir, pattern))
		for _, p := range parts {
			os.Remove(p)
		}
	}
}

// Save stores the audio at address as name.flac or name.mp3, after checking what
// actually arrived. Addresses can carry access tokens, so errors never quote them.
func (c *Client) Save(ctx context.Context, name, address string) (*Download, error) {
	if badName(name) {
		return nil, errBadName
	}
	if err := os.MkdirAll(c.DownloadDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(c.DownloadDir, ".part-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	err = overCuts(ctx, f, func() error { return c.fetchWhole(ctx, f, address) })
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	dl, err := c.accept(f.Name())
	if err != nil {
		return nil, err
	}
	final := filepath.Join(c.DownloadDir, name+"."+dl.Quality.Format)
	if err = chmodPerm(f.Name(), 0o644); err != nil {
		return nil, err
	}
	if err = os.Rename(f.Name(), final); err != nil {
		return nil, err
	}
	dl.Path = final
	c.removeOtherFormats(name, final)
	c.rememberActive(final)
	c.Trim(final)
	return dl, nil
}

// resolvedDir is dir with symlinks resolved, or dir itself when it cannot be resolved.
func resolvedDir(dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		if a, err := filepath.Abs(r); err == nil {
			return a
		}
	}
	return filepath.Clean(dir)
}

func canonicalCachePath(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Join(resolvedDir(filepath.Dir(path)), filepath.Base(path))
}

func (c *Client) rememberActive(path string) {
	canon := canonicalCachePath(path)
	if canon == "" {
		return
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastUsed == nil {
		c.lastUsed = make(map[string]time.Time)
	}
	c.lastUsed[canon] = now
	if len(c.lastUsed) > maxTrackedLRU {
		var oldestKey string
		var oldestTime time.Time
		for k, t := range c.lastUsed {
			if oldestKey == "" || t.Before(oldestTime) {
				oldestKey, oldestTime = k, t
			}
		}
		delete(c.lastUsed, oldestKey)
	}
}

// OpenFiles is openFilesInDir for others that clean the folder up. Taking an open file away frees nothing and leaves a player without it.
func OpenFiles(dir string) map[string]bool { return openFilesInDir(resolvedDir(dir)) }

// openFilesInDir lists the files in dir that any process holds open: this one
// serving a deck, and Engine or a helper reading a cache file by its path.
func openFilesInDir(dir string) map[string]bool {
	pids, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	prefix := dir + string(filepath.Separator)
	out := map[string]bool{}
	for _, pid := range pids {
		if _, err := strconv.Atoi(pid.Name()); err != nil {
			continue
		}
		base := filepath.Join("/proc", pid.Name(), "fd")
		fds, err := os.ReadDir(base)
		if err != nil {
			continue // gone, or another user's
		}
		for _, fd := range fds {
			if target, err := os.Readlink(filepath.Join(base, fd.Name())); err == nil && strings.HasPrefix(target, prefix) {
				out[target] = true
			}
		}
	}
	return out
}

// MarkUsed records that the file at path was just handed out, so that Trim takes
// it last and the timer leaves it for a while.
func (c *Client) MarkUsed(path string) { c.rememberActive(path) }

// Trim removes the least recently used downloads while they exceed MaxCache or
// the volume has less than MinFree left, never evicting open or kept files.
// Names that share one file (LinkAs) go together: one alone frees nothing. A file
// another folder also names (a Stems source, an Offline Library load) is neither
// counted nor evicted: removing the name here frees nothing and takes the track
// off its list.
func (c *Client) Trim(keep ...string) { c.trim(0, keep) }

// TrimIdle is Trim for a timer: it also leaves what was saved or handed out less
// than grace ago, so that a track on its way to a deck is not taken from under it.
func (c *Client) TrimIdle(grace time.Duration) { c.trim(grace, nil) }

func (c *Client) trim(grace time.Duration, keep []string) {
	if c.MaxCache <= 0 {
		return
	}
	c.trimMu.Lock() // two sweeps at once would each count what the other removed
	defer c.trimMu.Unlock()
	short := func() bool { return false }
	if c.MinFree > 0 {
		short = func() bool {
			free, ok := statfsFreeBytes(c.DownloadDir)
			return ok && free < c.MinFree
		}
	}
	entries, err := os.ReadDir(c.DownloadDir)
	if err != nil {
		return
	}
	// keep may be symlink-resolved (SafePath) while DownloadDir is not: on a deck without SD
	// it may be the legacy data directory/Stream, a link to /data/enginex since #103. Compare both resolved.
	dir := resolvedDir(c.DownloadDir)

	c.mu.Lock()
	usedSnapshot := make(map[string]time.Time, len(c.lastUsed))
	for k, t := range c.lastUsed {
		usedSnapshot[k] = t
	}
	c.mu.Unlock()

	type name struct{ path, canon string }
	type file struct {
		names  []name
		links  uint64 // names the file has anywhere on the volume
		size   int64
		used   time.Time
		recent bool
		pinned bool // a name here that is not a cache name
	}
	var all []*file
	byInode := map[[2]uint64]*file{}
	now := time.Now()
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		var f *file
		links := uint64(1)
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			key := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
			links = uint64(st.Nlink)
			if f = byInode[key]; f == nil {
				f = &file{}
				byInode[key] = f
				all = append(all, f)
			}
		} else {
			f = &file{}
			all = append(all, f)
		}
		canon := filepath.Join(dir, e.Name())
		f.names = append(f.names, name{filepath.Join(c.DownloadDir, e.Name()), canon})
		f.links, f.size = links, info.Size()
		f.pinned = f.pinned || !evictable.MatchString(e.Name())
		used := info.ModTime()
		// A file dated after now (the deck's clock went back) is not recent.
		if age := now.Sub(used); age >= 0 && age < grace {
			f.recent = true
		}
		if t, ok := usedSnapshot[canon]; ok {
			if now.Sub(t) < grace {
				f.recent = true
			}
			if t.After(used) {
				used = t
			}
		}
		if used.After(f.used) {
			f.used = used
		}
	}
	var total int64
	files := all[:0]
	for _, f := range all {
		if f.links > uint64(len(f.names)) {
			continue
		}
		total += f.size
		if !f.pinned && !f.recent {
			files = append(files, f)
		}
	}
	if total <= c.MaxCache && !short() {
		return
	}
	protected := openFilesInDir(dir)
	if protected == nil {
		protected = map[string]bool{}
	}
	for _, k := range keep {
		if canon := canonicalCachePath(k); canon != "" {
			protected[canon] = true
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].used.Before(files[j].used) })
next:
	for _, f := range files {
		if (c.MaxCache <= 0 || total <= c.MaxCache) && !short() {
			return
		}
		for _, n := range f.names {
			if protected[n.canon] {
				continue next
			}
		}
		gone := true
		for _, n := range f.names {
			if err := os.Remove(n.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				gone = false
				continue
			}
			c.mu.Lock()
			delete(c.lastUsed, n.canon)
			c.mu.Unlock()
		}
		if gone {
			total -= f.size
		}
	}
}

func (c *Client) fetchWhole(ctx context.Context, f io.Writer, address string) error {
	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", address, nil)
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return errors.New("audio: invalid address")
	}
	resp, err := c.media().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return transferErr(err, "audio: transfer failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("audio: HTTP %d", resp.StatusCode)
	}
	coming(ctx, f, resp.ContentLength)
	sr := newStallReader(resp.Body, mediaStallTimeout, reqCancel)
	n, err := io.Copy(f, io.LimitReader(sr, maxMediaBytes+1))
	sr.Stop()
	if err != nil {
		return bodyErr(ctx, err, reqCtx.Err() != nil)
	}
	if n > maxMediaBytes || (resp.ContentLength >= 0 && n != resp.ContentLength) {
		return errors.New("audio: incomplete or oversized transfer")
	}
	return nil
}
