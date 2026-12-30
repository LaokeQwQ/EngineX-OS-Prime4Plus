package stemsd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// homeBackend answers like the helper at home: units in the network need no password.
func homeBackend() *stems.Backend {
	return &stems.Backend{Name: stems.Neural, Slot: make(chan struct{}, 1), Log: io.Discard}
}

func TestTunnelAssets(t *testing.T) {
	for system, want := range map[string]string{
		"linux/amd64": "cloudflared-linux-amd64", "linux/arm64": "cloudflared-linux-arm64", "linux/arm": "cloudflared-linux-arm",
		"darwin/arm64": "cloudflared-darwin-arm64.tgz", "darwin/amd64": "cloudflared-darwin-amd64.tgz",
		"windows/amd64": "cloudflared-windows-amd64.exe", "windows/arm64": "cloudflared-windows-amd64.exe",
	} {
		goos, arch, _ := strings.Cut(system, "/")
		if got, err := tunnelAsset(goos, arch); got != want || err != nil {
			t.Errorf("%s: %q %v", system, got, err)
		}
	}
	if _, err := tunnelAsset("freebsd", "amd64"); err == nil {
		t.Error("a program for a system that has none")
	}
}

// A program that is not whole is never kept: it would be started again and again.
func TestTheTunnelProgramIsFetchedWholeOrNotAtAll(t *testing.T) {
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	tw := tar.NewWriter(z)
	for name, body := range map[string]string{"LICENSE": "words", "cloudflared": "the program"} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		io.WriteString(tw, body)
	}
	tw.Close()
	z.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "plain":
			io.WriteString(w, "the program")
		case "mac.tgz":
			w.Write(packed.Bytes())
		case "half.tgz":
			w.Write(packed.Bytes()[:packed.Len()/2])
		case "half":
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "the pro")
		case "empty":
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	before := tunnelDownloads
	tunnelDownloads = srv.URL + "/"
	defer func() { tunnelDownloads = before }()
	for asset, whole := range map[string]bool{"plain": true, "mac.tgz": true, "half.tgz": false, "half": false, "empty": false, "missing": false} {
		dir := t.TempDir()
		path := filepath.Join(dir, "bin", "cloudflared")
		err := fetchTunnel(context.Background(), asset, path)
		b, _ := os.ReadFile(path)
		if whole != (err == nil) || whole != (string(b) == "the program") {
			t.Errorf("%s: %q %v", asset, b, err)
		}
		if st, e := os.Stat(path); whole && (e != nil || runtime.GOOS != "windows" && st.Mode().Perm()&0o100 == 0) {
			t.Errorf("%s: cannot be started: %v %v", asset, st, e)
		}
		if left, _ := os.ReadDir(filepath.Join(dir, "bin")); len(left) != map[bool]int{true: 1, false: 0}[whole] {
			t.Errorf("%s left behind: %v", asset, left)
		}
	}
}

func TestAnOldTunnelProgramIsFetchedAnew(t *testing.T) {
	if _, err := tunnelAsset(runtime.GOOS, runtime.GOARCH); err != nil || runtime.GOOS == "darwin" {
		t.Skip("the stand-in gives a plain file")
	}
	t.Setenv("PATH", t.TempDir())
	asked, there := 0, true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked++; !there {
			http.Error(w, "gone", http.StatusBadGateway)
			return
		}
		fmt.Fprintf(w, "program %d", asked)
	}))
	defer srv.Close()
	before := tunnelDownloads
	tunnelDownloads = srv.URL + "/"
	defer func() { tunnelDownloads = before }()
	dir := t.TempDir()
	get := func(want string, times int) string {
		t.Helper()
		path, err := tunnelProgram(context.Background(), dir, io.Discard)
		b, _ := os.ReadFile(path)
		if err != nil || string(b) != want || asked != times {
			t.Fatalf("%q after %d questions, %v; want %q after %d", b, asked, err, want, times)
		}
		return path
	}
	get("program 1", 1)
	path := get("program 1", 1)
	old := time.Now().Add(-tunnelOld - time.Hour)
	os.Chtimes(path, old, old)
	get("program 2", 2)
	os.Chtimes(path, old, old)
	there = false
	get("program 2", 3) // nobody answers: the old one may still do

	there = true
	if runtime.GOOS == "windows" {
		return
	}
	other := filepath.Join(t.TempDir(), "other")
	os.WriteFile(other, []byte("something else"), 0o755)
	os.Remove(path)
	if err := os.Symlink(other, path); err != nil {
		t.Fatal(err)
	}
	get("program 4", 4) // a link is replaced, and what it led to stays
	if b, _ := os.ReadFile(other); string(b) != "something else" {
		t.Fatalf("%q", b)
	}
	os.Chmod(path, 0o644)
	get("program 5", 5)
}

func TestThePasswordStaysTheSame(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "home")
	first, err := tunnelPassword(dir)
	if err != nil || len(first) < 24 {
		t.Fatalf("%q %v", first, err)
	}
	if again, err := tunnelPassword(dir); again != first || err != nil {
		t.Fatalf("%q %v", again, err)
	}
	if st, err := os.Stat(filepath.Join(dir, "stems-token")); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if other, _ := tunnelPassword(t.TempDir()); other == first {
		t.Fatal("every computer has the same password")
	}
}

// A stand-in for Cloudflare's program: it says an address as the real one does, writes down where it was told to go, and ends when a file says so.
func TestAUnitSomewhereElseReachesTheComputerWithThePasswordOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	bin, notes := t.TempDir(), t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %[1]s/started
n=$(wc -l < %[1]s/started | tr -d ' ')
echo "2026-12-25T21:00:00Z INF Requesting new quick Tunnel on trycloudflare.com... https://api.trycloudflare.com" >&2
echo "2026-12-25T21:00:01Z INF |  https://some-words-here-$n.trycloudflare.com  |" >&2
echo $$ > %[1]s/pid
while [ ! -e %[1]s/end-$n ]; do sleep 0.02; done
`, notes)
	if err := os.WriteFile(filepath.Join(bin, "cloudflared"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	again, look, lookup := tunnelAgain, tunnelLook, tunnelLookup
	defer func() { tunnelAgain, tunnelLook, tunnelLookup = again, look, lookup }()
	tunnelAgain, tunnelLook = 20*time.Millisecond, 10*time.Millisecond
	var looked atomic.Int32
	tunnelLookup = func(_ context.Context, host string) error { // the name is new: it takes a moment until it is known
		if !strings.HasSuffix(host, ".trycloudflare.com") || strings.Contains(host, "/") {
			t.Errorf("looked for %q", host)
		}
		if looked.Add(1) < 4 {
			return &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	said := make(chan [2]string, 4)
	if err := openTunnel(ctx, t.TempDir(), homeBackend(), io.Discard, func(address, password string) { said <- [2]string{address, password} }); err != nil {
		t.Fatal(err)
	}
	next := func() [2]string {
		select {
		case s := <-said:
			return s
		case <-time.After(20 * time.Second):
			t.Fatal("no address was said")
			return [2]string{}
		}
	}
	first := next()
	if looked.Load() != 4 {
		t.Errorf("said after %d looks: whoever is quick asks for an address that nobody knows yet, and the router remembers the no", looked.Load())
	}
	if first[0] != "https://some-words-here-1.trycloudflare.com" || len(first[1]) < 24 {
		t.Fatalf("%q", first)
	}
	started, _ := os.ReadFile(filepath.Join(notes, "started"))
	_, door, ok := strings.Cut(strings.TrimSpace(string(started)), "--url ")
	if !ok || !strings.HasPrefix(door, "http://127.0.0.1:") || !strings.HasPrefix(string(started), "tunnel --no-autoupdate ") {
		t.Fatalf("started with %q", started)
	}
	ask := func(password string) (int, string) {
		req, _ := http.NewRequest("GET", door+"/healthz", nil)
		if password != "" {
			req.Header.Set("Authorization", "Bearer "+password)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for _, wrong := range []string{"", "x", first[1] + "x", first[1][1:]} {
		if code, body := ask(wrong); code != http.StatusUnauthorized || strings.Contains(body, "backend") {
			t.Fatalf("password %q: %d %s", wrong, code, body)
		}
	}
	if st, err := (stems.Client{Endpoint: door, Secret: first[1]}).State(ctx); err != nil || !st.Online || !st.Direct || !st.Realtime || st.Backend != stems.Neural {
		t.Fatalf("%+v %v", st, err)
	}

	// It ends by itself (Cloudflare gave the address up): the next one has another address and the same password.
	os.WriteFile(filepath.Join(notes, "end-1"), nil, 0o644)
	if again := next(); again[0] != "https://some-words-here-2.trycloudflare.com" || again[1] != first[1] {
		t.Fatalf("%q after %q", again, first)
	}
	// The helper ends: so does the program.
	pid, _ := os.ReadFile(filepath.Join(notes, "pid"))
	cancel()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat("/proc/" + strings.TrimSpace(string(pid))); err != nil {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("process %s is still there", pid)
		}
	}
	if resp, err := http.Get(door + "/healthz"); err == nil {
		resp.Body.Close()
		time.Sleep(200 * time.Millisecond)
		if resp, err = http.Get(door + "/healthz"); err == nil {
			t.Fatal("the door is still open")
		}
	}
	select {
	case s := <-said:
		t.Fatalf("a new address after the end: %q", s)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestTheScreenSaysWhereAddressAndPasswordGo(t *testing.T) {
	var out bytes.Buffer
	sayTunnel(&out)("https://a-b.trycloudflare.com", "0123456789abcdef01234567")
	for _, want := range []string{"https://a-b.trycloudflare.com\n", "0123456789abcdef01234567\n", "Live > Cloud login relay", "Settings > Services > Stems Processing", "Server"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
}

// written is a window that the test may read while the program writes to it.
type written struct {
	mu   sync.Mutex
	text strings.Builder
}

func (w *written) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.Write(b)
}

func (w *written) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.String()
}

// Cloudflare gave out addresses that it did not know itself, for hours. The window said "your unit reaches this computer at" all the same.
func TestAnAddressThatNobodyKnowsIsNotCalledAWayToThisComputer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	again, look, lookup, patience, blocked := tunnelAgain, tunnelLook, tunnelLookup, tunnelPatience, tunnelBlocked
	defer func() {
		tunnelAgain, tunnelLook, tunnelLookup, tunnelPatience, tunnelBlocked = again, look, lookup, patience, blocked
	}()
	tunnelLook, tunnelPatience, tunnelBlocked = 5*time.Millisecond, 100*time.Millisecond, 30*time.Millisecond
	for name, c := range map[string]struct {
		answer error
		warned bool
	}{
		"known":                     {nil, false},
		"unknown for good":          {&net.DNSError{Err: "no such host", IsNotFound: true}, true},
		"nobody can be asked about": {errors.New("the network blocks the question"), false},
	} {
		bin := t.TempDir()
		script := "#!/bin/sh\necho '2026-12-29T21:00:01Z INF |  https://some-words-here.trycloudflare.com  |' >&2\nexec sleep 60\n"
		if err := os.WriteFile(filepath.Join(bin, "cloudflared"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":/usr/bin:/bin")
		tunnelLookup = func(context.Context, string) error { return c.answer }
		ctx, cancel := context.WithCancel(context.Background())
		var window written
		if err := openTunnel(ctx, t.TempDir(), homeBackend(), &window, sayTunnel(&window)); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(20 * time.Second); !strings.Contains(window.String(), "some-words-here") && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond) // the line below it comes right after
		if got := window.String(); !strings.Contains(got, "some-words-here") || strings.Contains(got, "can't be found yet") != c.warned {
			t.Errorf("%s: %s", name, got)
		}
		cancel()
		time.Sleep(50 * time.Millisecond) // the stand-in ends
	}
}
