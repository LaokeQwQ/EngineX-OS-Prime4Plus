package providers

// Bounded, read-only access to the start of a NAS file (#505: the Traktor import reads an MP3's
// ID3 tag on the share). Only SMB and WebDAV give the file's own bytes; Subsonic and Plex may
// transcode, so they are not offered. The share is opened read-only (SMB) or read with ranged
// GETs (WebDAV); nothing is ever written to it, and no write access is needed.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/Cd1s/EngineX-OS/internal/smbclient"
	smb2 "github.com/hirochachacha/go-smb2"
)

// ErrHeadBudget: a reader asked for more of the file than the caller allowed.
var ErrHeadBudget = errors.New("nas: read past the allowed start of the file")

// ErrHeadUnsupported: this NAS protocol does not serve the file's own bytes.
var ErrHeadUnsupported = errors.New("nas: this server type does not give the original file")

// headBlock is the unit of network reads; small reads (frame headers) share one block.
const headBlock = 32 << 10

// HeadReader is the start of a remote file: io.ReaderAt over at most Budget bytes of it in
// total, read on demand in blocks and kept in memory. Close releases the connection.
type HeadReader struct {
	size   int64
	budget int64
	fetch  func(ctx context.Context, off int64, n int) ([]byte, error)
	close  func()
	ctx    context.Context

	mu     sync.Mutex
	blocks map[int64][]byte
	read   int64
}

// Size is the file's size on the server.
func (h *HeadReader) Size() int64 { return h.size }

// Fetched is how many bytes came over the network.
func (h *HeadReader) Fetched() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.read
}

// Close ends the connection; the reader is unusable afterwards.
func (h *HeadReader) Close() error {
	if h.close != nil {
		h.close()
	}
	return nil
}

// ReadAt serves p from cached blocks, fetching the missing ones, within the budget.
func (h *HeadReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("nas: negative offset")
	}
	if off >= h.size {
		return 0, io.EOF
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for n < len(p) && off+int64(n) < h.size {
		at := off + int64(n)
		start := at / headBlock * headBlock
		b, ok := h.blocks[start]
		if !ok {
			want := min(int64(headBlock), h.size-start)
			if h.read+want > h.budget {
				return n, ErrHeadBudget
			}
			if err := h.ctx.Err(); err != nil {
				return n, err
			}
			got, err := h.fetch(h.ctx, start, int(want))
			h.read += int64(len(got))
			if err != nil {
				return n, err
			}
			if int64(len(got)) != want {
				return n, io.ErrUnexpectedEOF
			}
			h.blocks[start] = got
			b = got
		}
		n += copy(p[n:], b[at-start:])
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// OpenHead opens trackID (as listed by this provider) for reading its first budget bytes.
// Every network operation follows ctx: the caller bounds the whole read with a deadline.
func (p *SelfHostedProvider) OpenHead(ctx context.Context, trackID string, budget int64) (*HeadReader, error) {
	if budget < headBlock {
		return nil, ErrHeadBudget
	}
	switch strings.ToLower(p.cfg.Protocol) {
	case "smb":
		return p.smbOpenHead(ctx, trackID, budget)
	case "webdav":
		return p.webdavOpenHead(ctx, trackID, budget)
	default:
		return nil, ErrHeadUnsupported
	}
}

func (p *SelfHostedProvider) smbOpenHead(ctx context.Context, id string, budget int64) (*HeadReader, error) {
	rel, err := smbclient.Relative(id)
	if err != nil {
		return nil, err
	}
	c, err := p.smbConnect(ctx)
	if err != nil {
		return nil, err
	}
	f, err := c.Share.Open(path.Join(c.Root, rel)) // read-only open
	if err != nil {
		c.Close()
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		c.Close()
		if err == nil {
			err = errors.New("smb: not a regular file")
		}
		return nil, err
	}
	return &HeadReader{
		size: info.Size(), budget: budget, ctx: ctx, blocks: map[int64][]byte{},
		fetch: func(_ context.Context, off int64, n int) ([]byte, error) { return smbReadFull(f, off, n) },
		close: func() { f.Close(); c.Close() },
	}, nil
}

func smbReadFull(f *smb2.File, off int64, n int) ([]byte, error) {
	b := make([]byte, n)
	got := 0
	for got < n {
		k, err := f.ReadAt(b[got:], off+int64(got))
		got += k
		if err != nil {
			if errors.Is(err, io.EOF) && got == n {
				break
			}
			return b[:got], err
		}
		if k == 0 {
			return b[:got], io.ErrUnexpectedEOF
		}
	}
	return b, nil
}

func (p *SelfHostedProvider) webdavOpenHead(ctx context.Context, id string, budget int64) (*HeadReader, error) {
	baseU, err := validateBaseURL("webdav", p.cfg.URL)
	if err != nil {
		return nil, err
	}
	targetU, err := resolveWebDAVURL(p.cfg.URL, id)
	if err != nil {
		return nil, err
	}
	client := p.webdavHTTPClient(baseU) // refuses redirects off the configured origin
	get := func(ctx context.Context, off int64, n int) ([]byte, int64, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetU.String(), nil)
		if err != nil {
			return nil, 0, redactURLError(err)
		}
		p.setWebDAVAuth(req)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+int64(n)-1))
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, fmt.Errorf("webdav: %w", redactURLError(err))
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusPartialContent {
			// A server that ignores Range would send the whole file: never read it.
			return nil, 0, fmt.Errorf("webdav: ranged read HTTP %d", resp.StatusCode)
		}
		size := int64(-1)
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			if i := strings.LastIndexByte(cr, '/'); i >= 0 {
				if v, err := strconv.ParseInt(cr[i+1:], 10, 64); err == nil {
					size = v
				}
			}
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, int64(n)+1))
		if err != nil {
			return nil, size, err
		}
		if len(b) > n {
			return nil, size, errors.New("webdav: ranged read sent more than asked")
		}
		return b, size, nil
	}
	first, size, err := get(ctx, 0, headBlock)
	if err != nil {
		return nil, err
	}
	if size < 0 {
		return nil, errors.New("webdav: no file size in the ranged reply")
	}
	h := &HeadReader{
		size: size, budget: budget, ctx: ctx, blocks: map[int64][]byte{}, read: int64(len(first)),
		fetch: func(ctx context.Context, off int64, n int) ([]byte, error) {
			b, _, err := get(ctx, off, n)
			return b, err
		},
	}
	if len(first) > 0 {
		if int64(len(first)) != min(int64(headBlock), size) {
			return nil, io.ErrUnexpectedEOF
		}
		h.blocks[0] = first
	}
	return h, nil
}
