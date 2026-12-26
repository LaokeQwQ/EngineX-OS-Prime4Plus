package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

var errMediaStalled = errors.New("the server stopped sending")

// mediaDo sends the request for a whole media file. c.Timeout is made for API calls and
// covers the body too: with it a large file on a slow link never finished. Here it bounds
// the wait for the answer and for each next piece of the body instead (30 s when c has
// none), so a transfer that keeps moving goes on and a stalled one still ends. One that
// the line cuts goes on where it was once the deck is back on the network.
func mediaDo(c *http.Client, req *http.Request) (*http.Response, error) {
	idle := c.Timeout
	if idle <= 0 {
		idle = 30 * time.Second
	}
	mc := *c
	mc.Timeout = 0
	ctx, cancel := context.WithCancel(req.Context())
	b := &idleBody{idle: idle, cancel: cancel}
	b.timer = time.AfterFunc(idle, func() {
		b.stalled.Store(true)
		cancel()
	})
	req = req.WithContext(ctx)
	resp, err := patientDo(&mc, req)
	if err != nil {
		b.timer.Stop()
		cancel()
		if b.stalled.Load() {
			err = errMediaStalled
		}
		return resp, err // a refused redirect comes with its response
	}
	resumable(&mc, req, resp)
	b.ReadCloser = resp.Body
	resp.Body = b
	return resp, nil
}

type idleBody struct {
	io.ReadCloser
	idle    time.Duration
	timer   *time.Timer
	stalled atomic.Bool
	cancel  context.CancelFunc
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.stalled.Load() && err != nil {
		return n, errMediaStalled
	}
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}
