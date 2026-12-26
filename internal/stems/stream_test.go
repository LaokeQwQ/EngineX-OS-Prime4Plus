package stems

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestStreamWorker is a renderer's worker: the first stem is the song, the others are silent.
func TestStreamWorker(t *testing.T) {
	if os.Args[len(os.Args)-1] != "stream-worker" {
		return
	}
	in, out := bufio.NewReader(os.Stdin), bufio.NewWriter(os.Stdout)
	header := func() map[string]string {
		h := map[string]string{}
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				os.Exit(3)
			}
			if line = strings.TrimSpace(line); line == "" {
				return h
			}
			k, v, _ := strings.Cut(line, "=")
			h[k] = v
		}
	}
	say := func(s string) { out.WriteString(s); out.Flush() }
	say("session=FFFFFFFFFFFFFFFF\n\n")
	header()
	say("preparing=ready\n\npreparing=ready\nnumReturnChannels=4\n\n")
	for {
		h := header()
		if h["action"] == "done" {
			say("returnFrames=0\n\n")
			os.Exit(0)
		}
		n, _ := strconv.Atoi(h["numSamples"])
		block := make([]byte, 4*n)
		if _, err := io.ReadFull(in, block); err != nil {
			os.Exit(4)
		}
		fmt.Fprintf(out, "returnFrames=%d\n\n", n)
		out.Write(block)
		out.Write(make([]byte, 12*n))
		out.Flush()
	}
}

// holdsBack stands in for Cloudflare in front of a renderer, as it was measured: an ordinary request goes on when its last byte has come, a WebSocket is
// open in both directions at once.
func holdsBack(t *testing.T, renderer http.Handler) (address string, requests func() string) {
	t.Helper()
	behind := httptest.NewServer(renderer)
	t.Cleanup(behind.Close)
	to, _ := url.Parse(behind.URL)
	pass := httputil.NewSingleHostReverseProxy(to)
	pass.ErrorLog = nil
	pass.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }
	var mu sync.Mutex
	var list []string
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		list = append(list, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Upgrade") == "" {
			whole, err := io.ReadAll(r.Body)
			if err != nil {
				return
			}
			r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(whole)), int64(len(whole))
		}
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	return front.URL, func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(list, ", ") }
}

func streamForTests(t *testing.T) {
	before := streamFor
	streamFor = "http"
	t.Cleanup(func() { streamFor = before })
}

// The computer at home behind a tunnel (discussion 554): the deck asks what it has, and the song goes there and back while both sides talk.
func TestASongGoesThroughAServerThatHoldsRequestsBack(t *testing.T) {
	streamForTests(t)
	prev := startupTimeout
	startupTimeout = 1500 * time.Millisecond
	t.Cleanup(func() { startupTimeout = prev })
	backend := &Backend{Secret: secret, Name: Neural, Slot: make(chan struct{}, 1), Log: io.Discard,
		Worker: []string{os.Args[0], "-test.run=^TestStreamWorker$", "--", "stream-worker"}}
	address, requests := holdsBack(t, backend)
	offer, err := Client{Endpoint: address, Secret: secret}.Probe(context.Background())
	if err != nil || !offer.Stream {
		t.Fatalf("%+v %v", offer, err)
	}
	const blocks = 400 // more than any buffer on the way holds
	engine, track := fallbackEngine(blocks)
	render := func(ctx context.Context) ([]byte, error) {
		in, send := io.Pipe()
		defer send.Close()
		go send.Write(engine)
		var out syncBuffer
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := Proxy(ctx, address, secret, in, &out)
		return out.Bytes(), err
	}
	if _, err := render(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("the ordinary way: %v; this stand-in does not hold back what Cloudflare does", err)
	}
	got, err := render(WithStream(context.Background(), offer.Stream))
	if err != nil {
		t.Fatal(err)
	}
	if s := requests(); !strings.HasSuffix(s, "GET "+StreamPath) {
		t.Fatalf("it went by %s", s)
	}
	head := bytes.Index(got, []byte("numReturnChannels=4\n\n"))
	streams, _, last := engineReplies(t, got[head+len("numReturnChannels=4\n\n"):], 4, fallbackBlock)
	if last != 0 || len(streams[0]) != len(track) {
		t.Fatalf("Engine got %d of %d frames", len(streams[0]), len(track))
	}
	for k, x := range track {
		if math.Abs(float64(streams[0][k]-x)) > 1e-3 || streams[1][k] != 0 || streams[2][k] != 0 {
			t.Fatalf("frame %d: %v %v %v, the song is %v", k, streams[0][k], streams[1][k], streams[2][k], x)
		}
	}
	for end := time.Now().Add(5 * time.Second); len(backend.Slot) != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the renderer is still taken")
		}
	}
	// An older renderer, or a computer in the network, is spoken to as before.
	if at, _ := wayTo(WithStream(context.Background(), false), "http://a.example", ""); at != "http://a.example" {
		t.Fatal(at)
	}
	streamFor = "https"
	if at, _ := wayTo(WithStream(context.Background(), true), "http://192.168.1.4:17890", ""); at != "http://192.168.1.4:17890" {
		t.Fatal(at)
	}
	if at, _ := wayTo(WithStream(context.Background(), true), "https://a.example/x", ""); at != "http://a.example/x" {
		t.Fatal(at)
	}
}

func TestTheStreamHasTheSameDoor(t *testing.T) {
	streamForTests(t)
	srv := httptest.NewServer(&Backend{Secret: secret, Name: Neural, Slot: make(chan struct{}, 1)})
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	var refused *net.OpError
	if c, err := dialStream(context.Background(), u, "wrong"); err == nil || !errors.As(err, &refused) || refused.Op != "dial" || !strings.Contains(err.Error(), "401") {
		t.Fatalf("%v %v", c, err)
	}
	// Inside, a second request without the password is refused as well.
	c, err := dialStream(context.Background(), u, secret)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET /healthz HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	if resp, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("%+v %v", resp, err)
	}
	// The page of another site gets nothing.
	req, _ := http.NewRequest("GET", srv.URL+StreamPath, nil)
	for k, v := range map[string]string{"Authorization": "Bearer " + secret, "Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Version": "13",
		"Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==", "Origin": "https://elsewhere.example"} {
		req.Header.Set(k, v)
	}
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("%+v %v", resp, err)
	}
}

// Both directions at once with pieces of every size, a deadline that passes, and an end from each side.
func TestTheStreamCarriesEveryByte(t *testing.T) {
	streamForTests(t)
	const size = 6 << 20
	echo := httptest.NewServer(StreamHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NewResponseController(w).EnableFullDuplex()
		w.WriteHeader(200)
		buf := make([]byte, 70000)
		for {
			n, err := r.Body.Read(buf[:1+rand.Intn(len(buf)-1)])
			if n > 0 {
				w.Write(buf[:n])
				http.NewResponseController(w).Flush()
			}
			if err != nil {
				return
			}
		}
	})))
	defer echo.Close()
	u, _ := url.Parse(echo.URL)
	sent := make([]byte, size)
	rand.New(rand.NewSource(7)).Read(sent)
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dialStream(ctx, u, "") }}
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequest("POST", echo.URL, io.NopCloser(bytes.NewReader(sent)))
	req.Close = true
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !bytes.Equal(got, sent) {
		t.Fatalf("%d bytes of %d, %v", len(got), size, err)
	}

	c, err := dialStream(context.Background(), u, "")
	if err != nil {
		t.Fatal(err)
	}
	c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	var late net.Error
	if _, err := c.Read(make([]byte, 1)); !errors.As(err, &late) || !late.Timeout() {
		t.Fatalf("a deadline: %v", err)
	}
	c.SetReadDeadline(time.Time{}) // what a deadline cut off goes on afterwards
	fmt.Fprintf(c, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 5\r\nConnection: close\r\n\r\nhello")
	if resp, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil {
		t.Fatal(err)
	} else if b, err := io.ReadAll(resp.Body); string(b) != "hello" || err != nil {
		t.Fatalf("%q %v", b, err)
	}
	c.Close()
	if _, err := c.Write([]byte("x")); err == nil {
		t.Fatal("written after the end")
	}
}

// A line that says nothing for long stays (Cloudflare cuts one after 100 seconds); one whose other end is gone without a word does not.
func TestAQuietStreamStaysAndADeadOneEnds(t *testing.T) {
	streamForTests(t)
	ping, quiet := streamPing, streamQuiet
	streamPing, streamQuiet = 50*time.Millisecond, 300*time.Millisecond
	defer func() { streamPing, streamQuiet = ping, quiet }()
	over := make(chan struct{}, 2)
	srv := httptest.NewServer(StreamHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NewResponseController(w).EnableFullDuplex()
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()
		b, _ := io.ReadAll(r.Body)
		w.Write(b)
		over <- struct{}{}
	})))
	defer srv.Close()

	// what stands in between, and can stop to pass anything on
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var dead atomic.Bool
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
			if err != nil {
				return
			}
			carry := func(to, from net.Conn) {
				buf := make([]byte, 4096)
				for {
					n, err := from.Read(buf)
					if err != nil {
						to.Close()
						return
					}
					if !dead.Load() {
						to.Write(buf[:n])
					}
				}
			}
			go carry(s, c)
			go carry(c, s)
		}
	}()
	u, _ := url.Parse("http://" + ln.Addr().String())
	open := func() (net.Conn, *bufio.Reader) {
		c, err := dialStream(context.Background(), u, "")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 6\r\nConnection: close\r\n\r\nhel")
		return c, bufio.NewReader(c)
	}
	c, r := open()
	time.Sleep(4 * streamQuiet)
	fmt.Fprint(c, "lo!")
	if resp, err := http.ReadResponse(r, nil); err != nil {
		t.Fatalf("a quiet line was cut: %v", err)
	} else if b, _ := io.ReadAll(resp.Body); string(b) != "hello!" {
		t.Fatalf("%q", b)
	}
	c.Close()
	<-over

	c, _ = open()
	defer c.Close()
	time.Sleep(2 * streamPing)
	dead.Store(true)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		if _, err := c.Read(make([]byte, 512)); err != nil {
			var late net.Error
			if errors.As(err, &late) && late.Timeout() {
				t.Fatal("the deck still waits for a computer that is gone")
			}
			break
		}
	}
	select {
	case <-over:
	case <-time.After(10 * time.Second):
		t.Fatal("the computer still waits for a deck that is gone")
	}
}
