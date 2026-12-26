package webui

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The screen sends each kind of request that can wait to a loopback address of its own (WAITING in tools/ui-mod/build_packs.py: 127.0.1.1
// and up), so Qt's six connections to one address never stand in each other's way. Those addresses are this unit itself and nobody else.
func TestTheScreensOwnLoopbackAddresses(t *testing.T) {
	const addresses = 40 // more than the pack uses
	ui := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer ui.Close()

	t.Run("nobody else", func(t *testing.T) {
		ask := func(method, host, from, path string, head ...string) int {
			r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader("{}"))
			r.RemoteAddr = from
			for i := 0; i < len(head); i += 2 {
				r.Header.Set(head[i], head[i+1])
			}
			w := httptest.NewRecorder()
			ui.ServeHTTP(w, r)
			return w.Code
		}
		for _, host := range []string{"127.0.1.1:8080", "127.0.1.20:8080"} {
			if c := ask("GET", host, "127.0.0.1:40000", "/v1/enginex/ui"); c != http.StatusOK {
				t.Errorf("%s from this unit: %d", host, c)
			}
			for _, from := range []string{"192.168.1.7:40000", "169.254.3.4:40000", "100.64.0.9:40000", "[fe80::1]:40000"} {
				if c := ask("GET", host, from, "/v1/enginex/ui"); c != http.StatusForbidden {
					t.Errorf("%s named by %s: %d", host, from, c)
				}
			}
			for _, h := range []string{"Cf-Connecting-Ip", "Cf-Ray", "Tailscale-User-Login"} {
				if c := ask("GET", host, "127.0.0.1:40000", "/v1/enginex/ui", h, "x"); c != http.StatusForbidden {
					t.Errorf("%s through a tunnel (%s): %d", host, h, c)
				}
			}
			for _, path := range []string{"/v1/enginex/deck-share", "/v1/enginex/stems/requests/verify"} {
				if c := ask("POST", host, "127.0.0.1:40000", path, "Origin", "http://evil.example"); c != http.StatusForbidden {
					t.Errorf("%s%s from another page: %d", host, path, c)
				}
			}
			if c := ask("GET", host, "127.0.0.1:40000", "/api/ui"); c != http.StatusUnauthorized { // the console keeps its login
				t.Errorf("%s: the console without its login: %d", host, c)
			}
		}
	})

	t.Run("all at once", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("only Linux has all of 127.0.0.0/8")
		}
		l, err := net.Listen("tcp", ":0") // as every model's unit does
		if err != nil {
			t.Fatal(err)
		}
		var open atomic.Int32
		srv := &http.Server{Handler: ui, IdleTimeout: 300 * time.Millisecond, ConnState: func(_ net.Conn, s http.ConnState) {
			switch s {
			case http.StateNew:
				open.Add(1)
			case http.StateClosed:
				open.Add(-1)
			}
		}}
		go srv.Serve(l)
		defer srv.Close()
		port := l.Addr().(*net.TCPAddr).Port
		client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}}
		defer client.CloseIdleConnections()
		before := runtime.NumGoroutine()
		for round := range 3 {
			for n := 1; n <= addresses; n++ {
				resp, err := client.Get(fmt.Sprintf("http://127.0.1.%d:%d/v1/enginex/art/gen", n, port))
				if err != nil {
					t.Fatal(err)
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("round %d, 127.0.1.%d: %d", round, n, resp.StatusCode)
				}
			}
		}
		if n := open.Load(); n > addresses {
			t.Errorf("%d connections for %d addresses", n, addresses)
		}
		// One goroutine a connection here, two at the client's end of it.
		if n := runtime.NumGoroutine() - before; n > 3*addresses+5 {
			t.Errorf("%d more goroutines with %d addresses in use", n, addresses)
		}
		for deadline := time.Now().Add(10 * time.Second); open.Load() > 0; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%d connections nobody uses are still open", open.Load())
			}
		}
	})
}
