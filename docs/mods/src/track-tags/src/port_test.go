package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"track-tags/web"
)

// 0.41.0: the first free port, who holds the others, waiting until one is free, and every answer marked as ours.
func TestPorts(t *testing.T) {
	old := ports
	defer func() { ports = old }()
	for _, p := range old {
		if p >= 32768 || (p >= 17834 && p <= 17847) || p == 17890 || p == 17899 || p == 28461 || p == 23461 || p == 19461 || p == 14861 {
			t.Errorf("port %d is one to stay away from", p)
		}
	}
	var held []net.Listener
	ports = nil
	for range 3 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	if h := portHolder(ports[0]); !strings.Contains(h, "pid "+strconv.Itoa(os.Getpid())) {
		t.Errorf("holder: %s", h)
	}
	defer func() { // also keeps them from being closed by the garbage collector
		for _, ln := range held {
			ln.Close()
		}
	}()
	told := make(chan int, 9)
	quit := make(chan struct{})
	got := make(chan net.Listener, 1)
	go func() { ln, _ := listen(quit, 20*time.Millisecond, func(p int) { told <- p }); got <- ln }()
	if p := <-told; p != 0 {
		t.Fatalf("all taken: told %d", p)
	}
	held[1].Close()
	if p := <-told; p != ports[1] {
		t.Fatalf("the one set free: told %d", p)
	}
	ln := <-got
	if len(told) > 0 {
		t.Error("told more than once")
	}
	s := &state{dir: t.TempDir()}
	go (&web.Server{Handler: s.localMux(), Mark: markHeader}).Serve(ln)
	for _, path := range []string{"/status", "/nothing-here"} {
		r, err := http.Get("http://" + ln.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.Header.Get("X-Track-Tags") != "1" {
			t.Errorf("%s: no mark", path)
		}
		var v map[string]any
		if json.Unmarshal(b, &v); path == "/status" && (v["app"] != "track-tags" || v["ok"] != true) {
			t.Errorf("status: %s", b)
		}
	}
	// quit while every port is taken
	ln2, _ := net.Listen("tcp", ln.Addr().String()) // still held by ours
	if ln2 != nil {
		t.Fatal("port was free")
	}
	go func() { ln, _ := listen(quit, time.Hour, func(int) {}); got <- ln }()
	time.Sleep(20 * time.Millisecond)
	close(quit)
	if l := <-got; l != nil {
		t.Error("quit gave a port")
	}
}

func TestOneHelperPerFolder(t *testing.T) {
	d := t.TempDir()
	a, err := lockState(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockState(d); err == nil {
		t.Error("two helpers on one folder")
	}
	a.Close()
	b, err := lockState(d)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
}
