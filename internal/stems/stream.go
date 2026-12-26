package stems

// A way for a session through a server that hands a request on only when it is complete. A session answers while it still sends, for minutes, and
// Cloudflare (a tunnel to the computer at home, a relay behind its proxy) holds back every ordinary request until its last byte: neither side ever heard
// the other, and the deck separated each song itself after half a minute (discussion 554). A WebSocket passes in both directions at once. In it the
// deck speaks the same HTTP as always, one request on a connection of its own, so nothing else about a session is different.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	StreamPath   = "/v1/stream"
	StreamHeader = "X-Stems-Stream" // "1" on the answer to a health question: this server itself has StreamPath
)

var (
	streamPing  = 25 * time.Second // Cloudflare closes a WebSocket that says nothing for 100 seconds
	streamQuiet = 90 * time.Second // nothing from the other side, not even an answer to a ping

	streamFor = "https" // tests have no certificate
)

type streamKey struct{}

// WithStream: the renderer said that it has StreamPath (Offer.Stream).
func WithStream(ctx context.Context, has bool) context.Context {
	return context.WithValue(ctx, streamKey{}, has)
}

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

// wayTo is how a session reaches a renderer: the address of its request, and how to connect. Only an encrypted address can lead past somebody who holds
// requests back; a computer in the network is spoken to directly.
func wayTo(ctx context.Context, endpoint, secret string) (string, dialFunc) {
	u, err := url.Parse(endpoint)
	if has, _ := ctx.Value(streamKey{}).(bool); !has || err != nil || u.Scheme != streamFor {
		return endpoint, func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialStems(ctx, network, addr)
		}
	}
	inside := *u
	inside.Scheme = "http" // what is encrypted is the WebSocket around it
	return inside.String(), func(ctx context.Context, _, _ string) (net.Conn, error) { return dialStream(ctx, u, secret) }
}

func dialStream(ctx context.Context, u *url.URL, secret string) (net.Conn, error) {
	to := *u
	to.Scheme, to.Path = "ws"+strings.TrimPrefix(u.Scheme, "http"), strings.TrimRight(u.Path, "/")+StreamPath
	d := websocket.Dialer{NetDialContext: dialStems, HandshakeTimeout: 15 * time.Second, ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10}
	ws, resp, err := d.DialContext(ctx, to.String(), http.Header{"Authorization": {"Bearer " + secret}}) // it follows no redirect
	if err != nil {
		if resp != nil {
			err = fmt.Errorf("backend status %d", resp.StatusCode)
		}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: err} // nothing of the song has been sent
	}
	return streamConn(ws), nil
}

// StreamHandler takes a WebSocket and lets h answer what comes through it as if it had connected itself. The caller has checked who it is.
func StreamHandler(h http.Handler) http.Handler {
	upgrade := websocket.Upgrader{HandshakeTimeout: 10 * time.Second, ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10} // refuses the page of another site
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrade.Upgrade(ownWriter(w), r, nil)
		if err != nil {
			return // it has answered
		}
		l := &oneConn{over: make(chan struct{})}
		l.conn = &heldConn{Conn: streamConn(ws), over: l.over}
		defer l.conn.Close()
		defer context.AfterFunc(r.Context(), func() { l.conn.Close() })()
		inside := http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384,
			BaseContext: func(net.Listener) context.Context { return r.Context() }}
		inside.Serve(l)
	})
}

// ownWriter is the server's own writer inside those that a program put around it for its log: only that one gives the connection away.
func ownWriter(w http.ResponseWriter) http.ResponseWriter {
	for {
		if _, ok := w.(http.Hijacker); ok {
			return w
		}
		around, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return w
		}
		w = around.Unwrap()
	}
}

// oneConn is a listener that has one connection, and ends with it.
type oneConn struct {
	conn  net.Conn
	given bool
	over  chan struct{}
}

func (l *oneConn) Accept() (net.Conn, error) {
	if !l.given {
		l.given = true
		return l.conn, nil
	}
	<-l.over
	return nil, net.ErrClosed
}
func (l *oneConn) Close() error   { return nil }
func (l *oneConn) Addr() net.Addr { return l.conn.LocalAddr() }

type heldConn struct {
	net.Conn
	once sync.Once
	over chan struct{}
}

func (c *heldConn) Close() error {
	defer c.once.Do(func() { close(c.over) })
	return c.Conn.Close()
}

// wsConn is the near end of a pipe; behind the far one two loops carry its bytes as binary messages. The pipe has deadlines as a connection has them: one
// that has passed on the WebSocket itself would end it for good.
type wsConn struct {
	net.Conn
	local, remote net.Addr
}

func (c wsConn) LocalAddr() net.Addr  { return c.local }
func (c wsConn) RemoteAddr() net.Addr { return c.remote }

func streamConn(ws *websocket.Conn) net.Conn {
	near, far := net.Pipe()
	heard := make(chan struct{}) // closed when nothing more can come from the other side
	ping, quiet := streamPing, streamQuiet
	alive := func() { ws.SetReadDeadline(time.Now().Add(quiet)) }
	answer := ws.PingHandler()
	ws.SetPingHandler(func(s string) error { alive(); return answer(s) })
	ws.SetPongHandler(func(string) error { alive(); return nil })
	go func() {
		defer far.Close()
		defer close(heard)
		buf := make([]byte, 32<<10)
		for {
			alive()
			kind, r, err := ws.NextReader()
			if err != nil {
				return
			}
			if kind != websocket.BinaryMessage {
				continue
			}
			if _, err := io.CopyBuffer(struct{ io.Writer }{far}, r, buf); err != nil {
				return
			}
		}
	}()
	go func() {
		defer ws.Close()
		buf := make([]byte, 32<<10)
		for {
			n, err := far.Read(buf)
			if n > 0 {
				ws.SetWriteDeadline(time.Now().Add(uploadWriteIdle))
				if e := ws.WriteMessage(websocket.BinaryMessage, buf[:n]); e != nil {
					err = e
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) { // ours is through: say so, and let the other side take the rest before the line is cut
					ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(5*time.Second))
					select {
					case <-heard:
					case <-time.After(5 * time.Second):
					}
				}
				far.Close()
				return
			}
		}
	}()
	go func() {
		t := time.NewTicker(ping)
		defer t.Stop()
		for {
			select {
			case <-heard:
				return
			case <-t.C:
				ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
			}
		}
	}()
	return wsConn{near, ws.LocalAddr(), ws.RemoteAddr()}
}
