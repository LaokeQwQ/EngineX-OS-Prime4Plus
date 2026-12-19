package deemixclient

import (
	"context"
	"errors"
	"fmt"
	"io"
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
var evictable = regexp.MustCompile(`^((netease-|soundcloud-|beatport-)?\d+\.(flac|mp3|mp4)|spotify-[A-Za-z0-9]+\.(ogg|flac|mp3|mp4)|applemusic-(i\.)?[A-Za-z0-9]+\.flac|cloud-[0-9a-f]{64}\.(flac|mp3|ogg|m4a|aac|wav|aif|aiff|alac)|nas-[0-9a-f]{64}\.[^/]*|subsonic-[A-Za-z0-9_-]*\.[^/]*)$`)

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

func (c *Client) fetchPart(ctx context.Context, p part, total int64, etag string) ([]byte, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if err := waitRetryBackoff(ctx, attempt); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		reqCtx, reqCancel := context.WithCancel(ctx)
		req, err := http.NewRequestWithContext(reqCtx, "GET", p.url, nil)
		if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			reqCancel()
			return nil, errors.New("audio: invalid address")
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
			reqCancel()
			last = errors.New("audio: transfer failed")
			continue
		}
		if resp.StatusCode != want {
			resp.Body.Close()
			reqCancel()
			last = fmt.Errorf("audio: HTTP %d", resp.StatusCode)
			continue
		}
		limit := int64(maxPartBytes)
		if p.from >= 0 {
			// A stale CDN response can be exactly the right length but repeat
			// an earlier section. Never splice it into the cached recording.
			from, to, size, ok := mediaRange(resp.Header.Get("Content-Range"))
			got := resp.Header.Get("ETag")
			if !ok || from != p.from || to != p.to || size != total || (etag != "" && got != "" && got != etag) {
				resp.Body.Close()
				reqCancel()
				last = errors.New("audio: unexpected byte range")
				continue
			}
			limit = p.to - p.from + 1
		}
		sr := newStallReader(resp.Body, mediaStallTimeout, reqCancel)
		data, err := io.ReadAll(io.LimitReader(sr, limit+1))
		sr.Stop()
		resp.Body.Close()
		reqCancel()
		switch {
		case err != nil || len(data) == 0 || int64(len(data)) > limit || (resp.ContentLength >= 0 && int64(len(data)) != resp.ContentLength):
			last = errors.New("audio: transfer interrupted")
		case p.from >= 0 && int64(len(data)) != wantLen:
			last = errors.New("audio: transfer interrupted")
		default:
			return data, nil
		}
	}
	return nil, last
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
		return errors.New("audio: transfer failed")
	}
	sr := newStallReader(resp.Body, mediaStallTimeout, reqCancel)
	cleanup := func() {
		sr.Stop()
		resp.Body.Close()
		reqCancel()
	}
	switch resp.StatusCode {
	case http.StatusOK:
		n, err := io.Copy(f, io.LimitReader(sr, maxMediaBytes+1))
		cleanup()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("audio: transfer interrupted")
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
	n, err := io.Copy(f, io.LimitReader(sr, to+2))
	cleanup()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("audio: transfer interrupted")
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
	return c.fetchPartsFor(ctx, f, parts, total, etag)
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
	if err = c.fetchSplit(ctx, f, address); err != nil {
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

// RemoveStaleParts clears unfinished downloads left by a previous run.
func (c *Client) RemoveStaleParts() {
	parts, _ := filepath.Glob(filepath.Join(c.DownloadDir, ".part-*"))
	for _, p := range parts {
		os.Remove(p)
	}
}

// Save stores the audio at address as name.flac or name.mp3, after checking what
// actually arrived. Addresses can carry access tokens, so errors never quote them.
func (c *Client) Save(ctx context.Context, name, address string) (*Download, error) {
	if badName(name) {
		return nil, errBadName
	}
	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, "GET", address, nil)
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return nil, errors.New("audio: invalid address")
	}
	resp, err := c.media().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("audio: transfer failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("audio: HTTP %d", resp.StatusCode)
	}
	if err = os.MkdirAll(c.DownloadDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(c.DownloadDir, ".part-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	sr := newStallReader(resp.Body, mediaStallTimeout, reqCancel)
	n, err := io.Copy(f, io.LimitReader(sr, maxMediaBytes+1))
	sr.Stop()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("audio: transfer interrupted")
	}
	if n > maxMediaBytes || (resp.ContentLength >= 0 && n != resp.ContentLength) {
		return nil, errors.New("audio: incomplete or oversized transfer")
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

func openFilesInDir(dir string) map[string]bool {
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return nil
	}
	prefix := dir + string(filepath.Separator)
	var out map[string]bool
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
		if err != nil || !strings.HasPrefix(target, prefix) {
			continue
		}
		if out == nil {
			out = make(map[string]bool)
		}
		out[target] = true
	}
	return out
}

// statfsFreeBytes returns the unprivileged free bytes on the filesystem of dir.
// Overridable in tests for deterministic MinFree eviction verification.
var statfsFreeBytes = func(dir string) (int64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false
	}
	return int64(st.Bavail) * int64(st.Bsize), true
}

// Trim removes the least recently used downloads while they exceed MaxCache or
// the volume has less than MinFree left, never evicting open or kept files.
func (c *Client) Trim(keep ...string) {
	if c.MaxCache <= 0 && c.MinFree <= 0 {
		return
	}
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
	hardProtected := openFilesInDir(dir)
	if hardProtected == nil {
		hardProtected = make(map[string]bool)
	}
	for _, k := range keep {
		if canon := canonicalCachePath(k); canon != "" {
			hardProtected[canon] = true
		}
	}

	c.mu.Lock()
	usedSnapshot := make(map[string]time.Time, len(c.lastUsed))
	for k, t := range c.lastUsed {
		usedSnapshot[k] = t
	}
	c.mu.Unlock()

	type file struct {
		path  string
		canon string
		size  int64
		used  time.Time
	}
	var files []file
	var total int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		total += info.Size()
		canon := filepath.Join(dir, e.Name())
		path := filepath.Join(c.DownloadDir, e.Name())
		if evictable.MatchString(e.Name()) && !hardProtected[canon] {
			used := info.ModTime()
			if t := usedSnapshot[canon]; t.After(used) {
				used = t
			}
			files = append(files, file{path, canon, info.Size(), used})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].used.Before(files[j].used) })
	for _, f := range files {
		if (c.MaxCache <= 0 || total <= c.MaxCache) && !short() {
			return
		}
		if os.Remove(f.path) == nil {
			total -= f.size
			c.mu.Lock()
			delete(c.lastUsed, f.canon)
			c.mu.Unlock()
		}
	}
}
