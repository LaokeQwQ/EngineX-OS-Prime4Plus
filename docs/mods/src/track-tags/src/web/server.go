package web

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	readWait  = 3 * time.Second  // for a whole request to arrive, and how long a quiet connection stays open
	writeWait = 30 * time.Second // for an answer to be taken, counted from when it is ready (a slow save isn't cut off)
	maxDrain  = 8 << 20          // what a handler left unread of a body is read away up to here, else the connection ends
)

type Request struct {
	Method string
	Host   string
	URL    *url.URL
	Header Header
	Body   io.Reader

	c    *conn
	gone chan struct{}
	quit chan struct{} // closed once the reader behind Gone has stopped
}

// Gone is closed when the asker hangs up, for a handler that waits. Only once the body has been read.
func (r *Request) Gone() <-chan struct{} {
	if r.gone == nil {
		r.gone, r.quit = make(chan struct{}), make(chan struct{})
		_ = r.c.nc.SetReadDeadline(time.Time{})
		go func() {
			defer close(r.quit)
			// A byte that does come belongs to the next request: Peek leaves it there.
			if _, err := r.c.br.Peek(1); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
				close(r.gone)
			}
		}()
	}
	return r.gone
}

// settle stops the reader behind Gone, so that the connection can be read again.
func (r *Request) settle() {
	if r.gone != nil {
		_ = r.c.nc.SetReadDeadline(time.Unix(1, 0))
		<-r.quit
	}
}

// Writer sends the one answer to a request.
type Writer struct {
	c    *conn
	head bool // HEAD: the headers only
	end  bool // the connection ends after this answer
	sent bool
	mark string
	err  error
}

// Send answers with a whole body; extra are more header lines ("Name: value"). Only the first Send counts.
func (w *Writer) Send(code int, contentType string, body []byte, extra ...string) {
	if w.sent {
		return
	}
	w.sent = true
	b := make([]byte, 0, 256+len(body))
	b = fmt.Appendf(b, "HTTP/1.1 %d %s\r\nDate: %s\r\nContent-Length: %d\r\n", code, statusText[code],
		time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT"), len(body))
	if contentType != "" {
		b = append(b, "Content-Type: "+contentType+"\r\n"...)
	}
	if w.mark != "" {
		b = append(b, w.mark+"\r\n"...)
	}
	for _, x := range extra {
		b = append(b, x+"\r\n"...)
	}
	if w.end {
		b = append(b, "Connection: close\r\n"...)
	}
	b = append(b, "\r\n"...)
	if !w.head {
		b = append(b, body...)
	}
	_ = w.c.nc.SetWriteDeadline(time.Now().Add(writeWait))
	_, w.err = w.c.nc.Write(b)
}

func (w *Writer) text(code int, s string, extra ...string) {
	w.Send(code, "text/plain; charset=utf-8", []byte(s+"\n"), append(extra, "X-Content-Type-Options: nosniff")...)
}

type Handler func(w *Writer, r *Request)

// Mux finds the handler by method and exact path. GET answers HEAD too.
type Mux struct{ routes map[string]map[string]Handler }

func NewMux() *Mux { return &Mux{routes: map[string]map[string]Handler{}} }

// Handle adds a route: "GET /config".
func (m *Mux) Handle(route string, h Handler) {
	method, path, ok := strings.Cut(route, " ")
	if !ok || m.routes[path][method] != nil {
		panic("web: bad or double route " + route)
	}
	if m.routes[path] == nil {
		m.routes[path] = map[string]Handler{}
	}
	m.routes[path][method] = h
}

func (m *Mux) Serve(w *Writer, r *Request) {
	methods := m.routes[r.URL.Path]
	if methods == nil {
		w.text(404, "404 page not found")
		return
	}
	h := methods[r.Method]
	if h == nil && r.Method == "HEAD" {
		h = methods["GET"]
	}
	if h == nil {
		var allow []string
		for k := range methods {
			allow = append(allow, k)
			if k == "GET" {
				allow = append(allow, "HEAD")
			}
		}
		sort.Strings(allow)
		w.text(405, "Method Not Allowed", "Allow: "+strings.Join(allow, ", "))
		return
	}
	h(w, r)
}

type Server struct {
	Handler Handler
	Mark    string // a header line on every answer, also on errors ("" none)

	mu     sync.Mutex
	ln     net.Listener
	conns  map[net.Conn]bool
	closed bool
}

// Serve answers on ln until Close; then it returns nil.
func (s *Server) Serve(ln net.Listener) error {
	defer ln.Close()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.ln, s.conns = ln, map[net.Conn]bool{}
	s.mu.Unlock()
	for {
		nc, err := ln.Accept()
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			if err == nil {
				nc.Close()
			}
			return nil
		}
		if err == nil {
			s.conns[nc] = true
		}
		s.mu.Unlock()
		if errors.Is(err, net.ErrClosed) {
			return err
		}
		if err != nil { // out of file handles, or the asker already left: try again
			fmt.Fprintln(os.Stderr, "accept:", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.talk(nc)
	}
}

// Close stops Serve and ends every connection.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.ln != nil {
		s.ln.Close()
	}
	for nc := range s.conns {
		nc.Close()
	}
}

type conn struct {
	nc net.Conn
	br *bufio.Reader
}

func (s *Server) talk(nc net.Conn) {
	defer func() {
		if e := recover(); e != nil { // one bad request must not take the helper down
			fmt.Fprintf(os.Stderr, "panic in a request: %v\n%s", e, debug.Stack())
		}
		nc.Close()
		s.mu.Lock()
		delete(s.conns, nc)
		s.mu.Unlock()
	}()
	c := &conn{nc: nc, br: bufio.NewReader(nc)}
	for s.one(c) {
	}
}

// one answers one request; false = the connection ends.
func (s *Server) one(c *conn) bool {
	_ = c.nc.SetReadDeadline(time.Now().Add(readWait))
	if _, err := c.br.Peek(1); err != nil {
		return false
	}
	_ = c.nc.SetReadDeadline(time.Now().Add(readWait))
	w := &Writer{c: c, mark: s.Mark}
	r, end, err := readRequest(c)
	if err != nil {
		code := 0
		switch err {
		case errHead:
			code = 400
		case errHeadSize:
			code = 431
		case errCoding:
			code = 501
		}
		if code > 0 {
			w.end = true
			w.text(code, strconv.Itoa(code)+" "+statusText[code])
		}
		return false
	}
	w.head, w.end = r.Method == "HEAD", end
	s.Handler(w, r)
	r.settle()
	w.Send(200, "", nil) // a handler that said nothing
	if w.err != nil || w.end {
		return false
	}
	_, err = io.CopyN(io.Discard, r.Body, maxDrain)
	return err == io.EOF
}

// readRequest reads the head; end = the asker wants the connection closed afterwards.
func readRequest(c *conn) (r *Request, end bool, err error) {
	first, h, err := readHead(c.br)
	if err != nil {
		return nil, false, err
	}
	p := strings.Split(first, " ")
	if len(p) != 3 || !token(p[0]) || (p[2] != "HTTP/1.1" && p[2] != "HTTP/1.0") {
		return nil, false, errHead
	}
	u, err := url.ParseRequestURI(p[1])
	if err != nil {
		return nil, false, errHead
	}
	host, named := h["host"]
	if (!named && p[2] == "HTTP/1.1") || strings.ContainsAny(host, ", /@") {
		return nil, false, errHead
	}
	if u.Host != "" {
		host = u.Host
	}
	r = &Request{Method: p[0], Host: host, URL: u, Header: h, c: c}
	if r.Body, err = body(c.br, h, strings.NewReader("")); err != nil {
		return nil, false, err
	}
	if h.has("Expect", "100-continue") {
		_ = c.nc.SetWriteDeadline(time.Now().Add(readWait))
		if _, err := io.WriteString(c.nc, "HTTP/1.1 100 Continue\r\n\r\n"); err != nil {
			return nil, false, err
		}
	}
	end = h.has("Connection", "close") || (p[2] == "HTTP/1.0" && !h.has("Connection", "keep-alive"))
	return r, end, nil
}
