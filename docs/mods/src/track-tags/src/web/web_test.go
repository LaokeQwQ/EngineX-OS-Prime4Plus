package web

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testServer(t *testing.T) (addr string, gone chan bool) {
	gone = make(chan bool, 1)
	m := NewMux()
	m.Handle("GET /hi", func(w *Writer, r *Request) {
		w.Send(200, "application/json", []byte("{}\n"), "Cache-Control: no-store")
	})
	m.Handle("POST /echo", func(w *Writer, r *Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			w.text(400, err.Error())
			return
		}
		w.Send(200, "", b)
	})
	m.Handle("POST /ignore", func(w *Writer, r *Request) { w.text(422, "no") })
	m.Handle("GET /panic", func(w *Writer, r *Request) { panic("test") })
	m.Handle("GET /big", func(w *Writer, r *Request) { w.Send(200, "", make([]byte, 5<<20)) })
	m.Handle("GET /wait", func(w *Writer, r *Request) {
		d, _ := time.ParseDuration(r.URL.Query().Get("d"))
		select {
		case <-r.Gone():
			gone <- true
		case <-time.After(d):
			w.text(200, r.URL.Query().Get("d"))
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Handler: m.Serve}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	t.Cleanup(func() {
		s.Close()
		if err := <-done; err != nil {
			t.Error("Serve:", err)
		}
	})
	return ln.Addr().String(), gone
}

func dial(t *testing.T, addr string) (net.Conn, *bufio.Reader) {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(10 * time.Second))
	return c, bufio.NewReader(c)
}

func next(t *testing.T, br *bufio.Reader) (int, string) {
	t.Helper()
	r, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return r.StatusCode, string(b)
}

// Raw requests, each on a new connection: the status, and whether the connection stays open.
func TestRequests(t *testing.T) {
	addr, _ := testServer(t)
	const H = "Host: x\r\n"
	for _, c := range []struct {
		name, send string
		code       int
		body       string
		open       bool
	}{
		{"get", "GET /hi HTTP/1.1\r\n" + H + "\r\n", 200, "{}\n", true},
		{"bare line ends", "GET /hi HTTP/1.1\nHost: x\n\n", 200, "{}\n", true},
		{"escaped path", "GET /h%69?a=b HTTP/1.1\r\n" + H + "\r\n", 200, "{}\n", true},
		{"1.0", "GET /hi HTTP/1.0\r\n\r\n", 200, "{}\n", false},
		{"close", "GET /hi HTTP/1.1\r\n" + H + "Connection: Close\r\n\r\n", 200, "{}\n", false},
		{"unknown path", "GET /no HTTP/1.1\r\n" + H + "\r\n", 404, "404 page not found\n", true},
		{"wrong method", "POST /hi HTTP/1.1\r\n" + H + "Content-Length: 0\r\n\r\n", 405, "Method Not Allowed\n", true},
		{"sized", "POST /echo HTTP/1.1\r\n" + H + "Content-Length: 5\r\n\r\nhello", 200, "hello", true},
		{"chunks", "POST /echo HTTP/1.1\r\n" + H + "Transfer-Encoding: chunked\r\n\r\n5;x=1\r\nhello\r\n1\r\n!\r\n0\r\nT: 1\r\n\r\n", 200, "hello!", true},
		{"unread body", "POST /ignore HTTP/1.1\r\n" + H + "Content-Length: 100000\r\n\r\n" + strings.Repeat("x", 100000), 422, "no\n", true},
		{"expect", "POST /echo HTTP/1.1\r\n" + H + "Expect: 100-continue\r\nContent-Length: 2\r\n\r\nok", 100, "", true},
		{"no host", "GET /hi HTTP/1.1\r\n\r\n", 400, "400 Bad Request\n", false},
		{"two hosts", "GET /hi HTTP/1.1\r\n" + H + H + "\r\n", 400, "400 Bad Request\n", false},
		{"two lengths", "POST /echo HTTP/1.1\r\n" + H + "Content-Length: 1\r\nContent-Length: 2\r\n\r\nab", 400, "400 Bad Request\n", false},
		{"length and chunks", "POST /echo HTTP/1.1\r\n" + H + "Content-Length: 1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", 400, "400 Bad Request\n", false},
		{"minus length", "POST /echo HTTP/1.1\r\n" + H + "Content-Length: -1\r\n\r\n", 400, "400 Bad Request\n", false},
		{"gzip", "POST /echo HTTP/1.1\r\n" + H + "Transfer-Encoding: gzip\r\n\r\n", 501, "501 Not Implemented\n", false},
		{"space before colon", "GET /hi HTTP/1.1\r\n" + H + "A : b\r\n\r\n", 400, "400 Bad Request\n", false},
		{"folded header", "GET /hi HTTP/1.1\r\n" + H + " more: b\r\n\r\n", 400, "400 Bad Request\n", false},
		{"not http", "hello\r\n\r\n", 400, "400 Bad Request\n", false},
	} {
		nc, br := dial(t, addr)
		io.WriteString(nc, c.send)
		code, body := next(t, br)
		if code != c.code || body != c.body {
			t.Errorf("%s: %d %q", c.name, code, body)
		}
		if code == 100 {
			if code, body = next(t, br); code != 200 || body != "ok" {
				t.Errorf("%s: %d %q", c.name, code, body)
			}
		}
		io.WriteString(nc, "GET /hi HTTP/1.1\r\nHost: x\r\n\r\n")
		_, err := br.Peek(1)
		if (err == nil) != c.open {
			t.Errorf("%s: open %v, want %v", c.name, err == nil, c.open)
		}
	}
	// Too many headers. The server may hang up while we still send, so only what arrives counts.
	nc, br := dial(t, addr)
	io.WriteString(nc, "GET /hi HTTP/1.1\r\nHost: x\r\nA: "+strings.Repeat("x", maxHead-29))
	if code, _ := next(t, br); code != 431 {
		t.Errorf("big head: %d", code)
	}
}

// Go's own client agrees with the server, on kept connections, also for HEAD and large answers.
func TestWithGoClient(t *testing.T) {
	addr, _ := testServer(t)
	for i := 0; i < 3; i++ {
		for _, m := range []string{"GET", "HEAD"} {
			req, _ := http.NewRequest(m, "http://"+addr+"/big", nil)
			r, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			n, err := io.Copy(io.Discard, r.Body)
			r.Body.Close()
			if want := map[string]int64{"GET": 5 << 20}[m]; err != nil || n != want || r.ContentLength != 5<<20 {
				t.Fatalf("%s: %d %d %v", m, n, r.ContentLength, err)
			}
		}
	}
	r, err := http.Post("http://"+addr+"/hi", "", nil)
	if err != nil || r.StatusCode != 405 || r.Header.Get("Allow") != "GET, HEAD" {
		t.Fatal(r, err)
	}
}

// Waiting requests: longer than the 3 s for reading, many at once, others answered meanwhile, the connection usable after.
func TestWaiting(t *testing.T) {
	addr, gone := testServer(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			nc, br := dial(t, addr)
			t0 := time.Now()
			// Half of them send the next request while the first still waits.
			io.WriteString(nc, "GET /wait?d=3.5s HTTP/1.1\r\nHost: x\r\n\r\n")
			if i%2 == 0 {
				io.WriteString(nc, "GET /hi HTTP/1.1\r\nHost: x\r\n\r\n")
			}
			r, err := http.ReadResponse(br, nil)
			if err != nil {
				t.Error(err)
				return
			}
			b, _ := io.ReadAll(r.Body)
			if string(b) != "3.5s\n" || time.Since(t0) < 3400*time.Millisecond {
				t.Errorf("%q after %v", b, time.Since(t0))
			}
			if i%2 == 1 {
				io.WriteString(nc, "GET /hi HTTP/1.1\r\nHost: x\r\n\r\n")
			}
			if r, err = http.ReadResponse(br, nil); err != nil || r.StatusCode != 200 {
				t.Error("second:", err)
			}
		}()
	}
	time.Sleep(200 * time.Millisecond)
	t0 := time.Now()
	if code, _, _, err := Do("GET", "http://"+addr+"/hi", "", nil, time.Second, 100); code != 200 || time.Since(t0) > 500*time.Millisecond {
		t.Errorf("meanwhile: %d %v %v", code, err, time.Since(t0))
	}
	wg.Wait()
	nc, _ := dial(t, addr)
	io.WriteString(nc, "GET /wait?d=9s HTTP/1.1\r\nHost: x\r\n\r\n")
	time.Sleep(50 * time.Millisecond)
	nc.Close()
	select {
	case <-gone:
	case <-time.After(2 * time.Second):
		t.Error("hang-up not noticed")
	}
}

// A handler that panics ends its own connection only; one that only opens a connection is dropped after 3 s.
func TestBadGuests(t *testing.T) {
	addr, _ := testServer(t)
	_, quiet := dial(t, addr)
	half, hbr := dial(t, addr)
	io.WriteString(half, "POST /echo HTTP/1.1\r\nHost: x\r\nContent-Length: 9\r\n\r\nab")
	nc, br := dial(t, addr)
	io.WriteString(nc, "GET /panic HTTP/1.1\r\nHost: x\r\n\r\n")
	if _, err := br.ReadByte(); err != io.EOF {
		t.Error("panic:", err)
	}
	if code, _, _, err := Do("GET", "http://"+addr+"/hi", "", nil, time.Second, 100); code != 200 {
		t.Error("after a panic:", code, err)
	}
	t0 := time.Now()
	if _, err := quiet.ReadByte(); err != io.EOF || time.Since(t0) > 4*time.Second {
		t.Error("quiet:", err, time.Since(t0))
	}
	if code, _ := next(t, hbr); code != 400 {
		t.Error("half a body:", code)
	}
}

func TestClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/echo":
			fmt.Fprint(w, r.Method, r.Host == r.Context().Value(http.LocalAddrContextKey).(net.Addr).String(), r.Header.Get("Content-Type"), string(b))
		case "/chunks":
			for i := 0; i < 3; i++ {
				fmt.Fprint(w, i, strings.Repeat("x", 3000))
				w.(http.Flusher).Flush()
			}
		case "/busy":
			w.WriteHeader(409)
			fmt.Fprint(w, "busy")
		case "/slow":
			time.Sleep(time.Second)
		case "/none":
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	ask := func(path string, send []byte) (int, string, string, error) {
		code, status, got, err := Do("POST", srv.URL+path, "a/b", send, 500*time.Millisecond, 9000)
		return code, status, string(got), err
	}
	if c, s, b, err := ask("/echo", []byte("hey")); c != 200 || s != "200 OK" || b != "POSTtruea/bhey" || err != nil {
		t.Error(c, s, b, err)
	}
	if c, _, b, err := ask("/chunks", nil); c != 200 || len(b) != 9000 || strings.Count(b, "x") != 8997 || err != nil {
		t.Error(c, len(b), err)
	}
	if c, s, b, err := ask("/busy", nil); c != 409 || s != "409 Conflict" || b != "busy" || err != nil {
		t.Error(c, s, b, err)
	}
	if c, _, b, err := ask("/none", nil); c != 204 || b != "" || err != nil {
		t.Error(c, b, err)
	}
	t0 := time.Now()
	if _, _, _, err := ask("/slow", nil); err == nil || time.Since(t0) > 800*time.Millisecond {
		t.Error("slow:", err, time.Since(t0))
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	shut := ln.Addr().String()
	ln.Close()
	if _, _, _, err := Do("GET", "http://"+shut, "", nil, time.Second, 10); err == nil {
		t.Error("nobody there: no error")
	}
	// Answers no Go server gives: 100 first, no length (until the end), an empty one, nonsense.
	for _, c := range []struct {
		send string
		code int
		body string
	}{
		{"HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok", 200, "ok"},
		{"HTTP/1.0 200\r\n\r\nto the end", 200, "to the end"},
		{"", 0, ""}, {"what\r\n\r\n", 0, ""}, {"HTTP/1.1 200 OK\r\nA", 0, ""},
	} {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		go func() {
			nc, _ := ln.Accept()
			http.ReadRequest(bufio.NewReader(nc))
			io.WriteString(nc, c.send)
			nc.Close()
			ln.Close()
		}()
		code, _, got, err := Do("GET", "http://"+ln.Addr().String()+"/", "", nil, time.Second, 100)
		if code != c.code || string(got) != c.body || (err == nil) != (c.code != 0) {
			t.Errorf("%q: %d %q %v", c.send, code, got, err)
		}
	}
}

// Random bytes never panic the parser, and a body never gives more than it says.
func FuzzHead(f *testing.F) {
	f.Add([]byte("POST /a HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n"))
	f.Add([]byte("POST /a HTTP/1.1\r\nHost: x\r\nContent-Length: 3\r\n\r\nabc"))
	f.Fuzz(func(t *testing.T, in []byte) {
		br := bufio.NewReader(bytes.NewReader(in))
		_, h, err := readHead(br)
		if err != nil {
			return
		}
		b, err := body(br, h, strings.NewReader(""))
		if err != nil {
			return
		}
		if n, _ := io.Copy(io.Discard, b); n > int64(len(in)) {
			t.Fatal(n)
		}
	})
}
