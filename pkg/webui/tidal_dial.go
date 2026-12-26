package webui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// On Wi-Fi that leads nowhere a name lookup is never answered. Engine asks for TIDAL one thing after the other, so
// while the renewal of a stored TIDAL login waited for that (20 s at a time, as long as Engine asked again), nothing
// else in TIDAL's place went on: a CDJ on the cable or a NAS opened half a minute late or not at all (#570).
var (
	// tidalConnectTimeout bounds the lookup and the connection together. A packet lost on weak Wi-Fi is made up for by
	// asking anew, which the callers do.
	tidalConnectTimeout = 4 * time.Second
	// tidalDeadRest is how long requests are refused at once after two such waits in a row; then one may try again.
	tidalDeadRest = 5 * time.Second
)

var errTidalNoWay = errors.New("no way to TIDAL at the moment")

type tidalDialer struct {
	dial func(ctx context.Context, network, addr string) (net.Conn, error)

	mu    sync.Mutex
	waits int // connections in a row that ran into the time limit
	rest  time.Time
}

func (d *tidalDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d.mu.Lock()
	resting := time.Now().Before(d.rest)
	d.mu.Unlock()
	if resting {
		return nil, errTidalNoWay
	}
	limited, cancel := context.WithTimeout(ctx, tidalConnectTimeout)
	defer cancel()
	c, err := d.dial(limited, network, addr)
	d.mu.Lock()
	defer d.mu.Unlock()
	var timeout net.Error
	switch {
	case err == nil:
		d.waits, d.rest = 0, time.Time{}
	case ctx.Err() == nil && (limited.Err() != nil || errors.As(err, &timeout) && timeout.Timeout()):
		if d.waits++; d.waits >= 2 {
			d.rest = time.Now().Add(tidalDeadRest)
		}
		err = fmt.Errorf("%w: %w", errTidalNoWay, err)
	}
	return c, err
}
