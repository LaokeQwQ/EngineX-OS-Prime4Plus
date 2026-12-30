package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// linePauses are the waits between the tries of a load the line cut. A deck that moves
// to another access point, or loses its Wi-Fi for a moment, is back within seconds;
// tries without a pause are all over before that.
var linePauses = []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 3 * time.Second}

// lineGoneLimit is how long a load waits for the network in all, however many requests
// it takes: a deck that is offline says so soon.
const lineGoneLimit = 7 * time.Second

// LineLongLimit is the same for a song that a deck plays already while it comes in: the sooner it goes on, the shorter the silence.
const LineLongLimit = 90 * time.Second

type lineKey struct{}

type linePatience struct {
	mu   sync.Mutex
	gone time.Time   // the first failure since the last answer
	long func() bool // LineLongLimit counts at present; nil: never
}

// WithLinePatience marks ctx as a load: a request that gets no answer because the line is
// gone is sent again for a few seconds. A list the DJ looks at says at once that it failed.
func WithLinePatience(ctx context.Context) context.Context {
	return WithLinePatienceWhile(ctx, nil)
}

// WithLinePatienceWhile is WithLinePatience for a load that is worth a longer wait while long says so.
func WithLinePatienceWhile(ctx context.Context, long func() bool) context.Context {
	return context.WithValue(ctx, lineKey{}, &linePatience{long: long})
}

// LinePause waits before the next try of a load the line cut, attempt (from 0) being the
// one that failed. It reports false when there is no further try, or nobody waits for it.
func LinePause(ctx context.Context, attempt int) bool {
	p, _ := ctx.Value(lineKey{}).(*linePatience)
	limit := lineGoneLimit
	if p != nil && p.long != nil && p.long() {
		limit, attempt = LineLongLimit, min(attempt, len(linePauses)-1)
	}
	if attempt >= len(linePauses) {
		return false
	}
	if p != nil {
		p.mu.Lock()
		if p.gone.IsZero() {
			p.gone = time.Now()
		}
		over := time.Since(p.gone) >= limit
		p.mu.Unlock()
		if over {
			return false
		}
	}
	t := time.NewTimer(linePauses[attempt])
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// LineBack says that a request of the load was answered.
func LineBack(ctx context.Context) {
	if p, _ := ctx.Value(lineKey{}).(*linePatience); p != nil {
		p.mu.Lock()
		p.gone = time.Time{}
		p.mu.Unlock()
	}
}

// patientDo is c.Do for a GET. A load's is sent again while the line is gone, and twice more
// to a server that says it is busy (429, 502, 503, 504).
func patientDo(c *http.Client, req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	load := ctx.Value(lineKey{}) != nil && req.Method == http.MethodGet
	for attempt, busy := 0, 0; ; {
		resp, err := c.Do(req)
		if err == nil {
			LineBack(ctx)
			if load && busy < 2 && busyPause(ctx, resp, busy) {
				busy++
				attempt = 0
				resp.Body.Close()
				continue
			}
			return resp, nil
		}
		if resp != nil || !load || !lineGone(ctx, err) || !LinePause(ctx, attempt) {
			return resp, err
		}
		attempt++
	}
}

// busyPause waits as a busy server asks for (up to 5 s), else half a second and then a
// whole one. It reports false for any other answer, and for one that asks for longer.
func busyPause(ctx context.Context, resp *http.Response, attempt int) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	default:
		return false
	}
	wait := retryAfter(resp.Header.Get("Retry-After"), time.Now())
	if wait > 5*time.Second {
		return false
	}
	t := time.NewTimer(max(wait, 500*time.Millisecond<<attempt))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// lineGone reports whether a request failed on the way: no network, no route, a connection
// refused or cut. A timeout is not: that has cost its time already. Except for a song that
// a deck plays meanwhile: a Wi-Fi that is there and brings nothing lets every connection run
// into its timeout, and whoever gives up then begins the song anew from its first byte.
func lineGone(ctx context.Context, err error) bool {
	var late interface{ Timeout() bool }
	return ctx.Err() == nil && (!(errors.As(err, &late) && late.Timeout()) || LinePlayed(ctx))
}

// lineQuiet is how long a load that is waited for (WithLinePatienceWhile) stays with a connection that brings nothing. A unit that has changed
// its access point meanwhile never hears of that connection again; a new one goes on at once. A variable for tests.
var lineQuiet = 10 * time.Second

// LinePlayed says whether a deck is playing the download already.
func LinePlayed(ctx context.Context) bool {
	p, _ := ctx.Value(lineKey{}).(*linePatience)
	return p != nil && p.long != nil && p.long()
}

// resumeBody goes on with a file where the line cut it.
type resumeBody struct {
	io.ReadCloser
	ctx      context.Context
	at, size int64
	from     func(at int64) (io.ReadCloser, context.CancelFunc, error)
	drop     context.CancelFunc // ends the connection that is open
}

// unlessQuiet runs f, and has drop end what f waits for when that takes longer than lineQuiet and somebody waits for this load. It says whether
// that has happened.
func unlessQuiet(ctx context.Context, drop context.CancelFunc, f func()) bool {
	p, _ := ctx.Value(lineKey{}).(*linePatience)
	if p == nil || p.long == nil || drop == nil {
		f()
		return false
	}
	var dropped atomic.Bool
	over := make(chan struct{})
	t := time.NewTicker(lineQuiet)
	defer t.Stop()
	defer close(over)
	go func() {
		for {
			select {
			case <-over:
				return
			case <-t.C:
				if p.long() {
					dropped.Store(true)
					drop()
					return
				}
			}
		}
	}()
	f()
	return dropped.Load()
}

func (b *resumeBody) Read(p []byte) (n int, err error) {
	quiet := unlessQuiet(b.ctx, b.drop, func() { n, err = b.ReadCloser.Read(p) })
	b.at += int64(n)
	if err == nil || b.at >= b.size || !quiet && !lineGone(b.ctx, err) {
		return n, err
	}
	for attempt := 0; LinePause(b.ctx, attempt); attempt++ {
		rest, drop, e := b.from(b.at)
		if e == nil {
			LineBack(b.ctx)
			b.ReadCloser.Close()
			b.drop()
			b.ReadCloser, b.drop = rest, drop
			return n, nil
		}
		if !lineGone(b.ctx, e) || errors.Is(e, errNotTheRest) {
			break
		}
	}
	return n, err
}

var errNotTheRest = errors.New("the server did not send the rest of the file")

// resumable makes the body of a whole file (200, of a known length) one that goes on after
// a cut. The rest is taken only if the server says it is of the same file and length. drop ends the connection of resp.
func resumable(c *http.Client, req *http.Request, resp *http.Response, drop context.CancelFunc) {
	if resp.StatusCode != http.StatusOK || resp.ContentLength <= 0 || strings.EqualFold(resp.Header.Get("Accept-Ranges"), "none") {
		return
	}
	size, same := resp.ContentLength, resp.Header.Get("ETag")
	if !strings.HasPrefix(same, `"`) { // none, or a weak one, which cannot vouch for bytes
		same = resp.Header.Get("Last-Modified")
	}
	if same == "" { // nothing says it is still the same file
		return
	}
	resp.Body = &resumeBody{ReadCloser: resp.Body, ctx: req.Context(), size: size, drop: drop, from: func(at int64) (io.ReadCloser, context.CancelFunc, error) {
		line, drop := context.WithCancel(req.Context())
		r := req.Clone(line)
		r.Header.Set("Range", fmt.Sprintf("bytes=%d-", at))
		r.Header.Set("If-Range", same)
		var rest *http.Response
		var err error
		unlessQuiet(req.Context(), drop, func() { rest, err = c.Do(r) })
		if err != nil {
			if rest != nil && rest.Body != nil {
				rest.Body.Close()
			}
			drop()
			return nil, nil, err
		}
		if want := fmt.Sprintf("bytes %d-%d/%d", at, size-1, size); rest.StatusCode != http.StatusPartialContent || !strings.EqualFold(strings.TrimSpace(rest.Header.Get("Content-Range")), want) {
			rest.Body.Close()
			drop()
			return nil, nil, errNotTheRest
		}
		return rest.Body, drop, nil
	}}
}
