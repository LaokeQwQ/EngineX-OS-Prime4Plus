package stemsd

// With -tunnel a computer at home makes Stems for a unit that is somewhere else (discussion 554): Cloudflare's own program gives it an address in the
// internet for as long as it runs (a Quick Tunnel: no account, no domain, no open port in the router). Units in the same network find the computer as
// always and need no password; what comes through the tunnel has its own door on this computer, and that one asks for it.

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

var (
	tunnelDownloads = "https://github.com/cloudflare/cloudflared/releases/latest/download/" // tests put their own here
	tunnelAddress   = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)
	tunnelAgain     = 5 * time.Second      // from its end to its next start; twice as long each time, five minutes at most
	tunnelOld       = 180 * 24 * time.Hour // Cloudflare serves a program for a year after it came out
	tunnelLook      = 2 * time.Second      // from one look for the address to the next
	tunnelPatience  = 90 * time.Second     // for an address that does not exist yet
	tunnelBlocked   = 15 * time.Second     // for one that this network does not let us ask about
	tunnelLookup    = askCloudflare
)

// tunnelAsset is Cloudflare's name for its program on this kind of computer.
func tunnelAsset(goos, arch string) (string, error) {
	switch goos + "/" + arch {
	case "linux/amd64", "linux/arm64", "linux/arm":
		return "cloudflared-linux-" + arch, nil
	case "darwin/amd64", "darwin/arm64":
		return "cloudflared-darwin-" + arch + ".tgz", nil
	case "windows/amd64", "windows/arm64": // Windows on ARM runs the other kind
		return "cloudflared-windows-amd64.exe", nil
	}
	return "", fmt.Errorf("Cloudflare has no program for %s/%s", goos, arch)
}

// tunnelProgram is cloudflared: the one that is installed here, else the one in dir/bin, which is fetched the first time (20 to 60 MB) and twice a year.
func tunnelProgram(ctx context.Context, dir string, log io.Writer) (string, error) {
	if p, err := exec.LookPath("cloudflared"); err == nil {
		return p, nil
	}
	name := "cloudflared"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, "bin", name)
	st, err := os.Lstat(path) // a link leads to a program that nobody fetched
	there := err == nil && st.Mode().IsRegular() && st.Size() > 0 && (runtime.GOOS == "windows" || st.Mode().Perm()&0o100 != 0)
	if there && time.Since(st.ModTime()) < tunnelOld {
		return path, nil
	}
	asset, err := tunnelAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	fmt.Fprintln(log, "EngineX OS: fetching Cloudflare's program for the tunnel ("+asset+")")
	if err = fetchTunnel(ctx, asset, path); err != nil && there {
		return path, nil // the old one may still do
	}
	return path, err
}

// fetchTunnel puts Cloudflare's program at path; it is there as a whole or not at all.
func fetchTunnel(ctx context.Context, asset, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tunnelDownloads+asset, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", asset, resp.StatusCode)
	}
	in := io.Reader(resp.Body)
	if strings.HasSuffix(asset, ".tgz") { // for a Mac
		z, err := gzip.NewReader(in)
		if err != nil {
			return fmt.Errorf("%s: %w", asset, err)
		}
		t := tar.NewReader(z)
		for {
			h, err := t.Next()
			if err != nil {
				return fmt.Errorf("%s: %w", asset, err)
			}
			if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == "cloudflared" {
				break
			}
		}
		in = t
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".cloudflared-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	const most = 256 << 20
	n, err := io.Copy(f, io.LimitReader(in, most+1))
	if err == nil {
		err = f.Sync() // the name comes when all of it is on the disk
	}
	if e := f.Close(); err == nil {
		err = e
	}
	switch {
	case err != nil:
		return fmt.Errorf("%s: %w", asset, err)
	case n == 0 || n > most || resp.ContentLength > 0 && in == io.Reader(resp.Body) && n != resp.ContentLength:
		return fmt.Errorf("%s: %d bytes of %d", asset, n, resp.ContentLength)
	}
	if err := os.Chmod(f.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// tunnelPassword is made once per computer and stays the same, so that only the address has to be entered again.
func tunnelPassword(dir string) (string, error) {
	path := filepath.Join(dir, "stems-token")
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 16 {
		return strings.TrimSpace(string(b)), nil
	}
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	word := hex.EncodeToString(b)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return word, os.WriteFile(path, []byte(word+"\n"), 0o600)
}

// tunnelDoor lets in who knows the password. Behind it the renderer sees a caller of this computer.
func tunnelDoor(password string, b *stems.Backend) http.Handler {
	var door http.Handler
	door = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+password)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == stems.StreamPath { // the songs come this way: Cloudflare holds back every ordinary request until it is complete
			stems.StreamHandler(door).ServeHTTP(w, r)
			return
		}
		if r.Header.Del("Authorization"); b.Secret != "" {
			r.Header.Set("Authorization", "Bearer "+b.Secret)
		}
		b.ServeHTTP(w, r)
	})
	return door
}

// openTunnel opens the door and keeps the tunnel to it running until ctx ends. say is told the address each time there is a new one.
func openTunnel(ctx context.Context, dir string, b *stems.Backend, log io.Writer, say func(address, password string)) error {
	password, err := tunnelPassword(dir)
	if err != nil {
		return err
	}
	program, err := tunnelProgram(ctx, dir, log)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	server := &http.Server{Handler: tunnelDoor(password, b), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16384,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	go server.Serve(ln)
	go func() {
		defer server.Close()
		wait := tunnelAgain
		for {
			began := time.Now()
			err := runTunnel(ctx, program, "http://"+ln.Addr().String(), func(address string, known bool) {
				if say(address, password); !known {
					fmt.Fprint(log, tunnelUnknown)
				}
			})
			if ctx.Err() != nil {
				return
			}
			if time.Since(began) > 10*time.Minute {
				wait = tunnelAgain
			}
			fmt.Fprintf(log, "EngineX OS: the tunnel ended (%v); it starts again in %s, with another address\n", err, wait)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(2*wait, 5*time.Minute)
		}
	}()
	return nil
}

// tunnelKnown waits until the new address can be found. Who asks for it earlier is told that it does not exist, and keeps that for a minute or longer: the
// unit, and the router for everybody behind it. So the question goes past both, to Cloudflare's own name servers. It gives up after a minute and a half.
// false: they still say that there is no such address.
func tunnelKnown(ctx context.Context, address string) bool {
	host, blocked := strings.TrimPrefix(address, "https://"), false
	for end := time.Now().Add(tunnelPatience); ctx.Err() == nil && time.Now().Before(end); {
		var missing *net.DNSError
		err := tunnelLookup(ctx, host)
		if err == nil {
			return true
		}
		if !errors.As(err, &missing) || !missing.IsNotFound { // this network does not let the question through: a moment, and then it has to do
			if soon := time.Now().Add(tunnelBlocked); !blocked {
				blocked, end = true, soon
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(tunnelLook):
		}
	}
	return blocked || ctx.Err() != nil
}

// askCloudflare asks one of the name servers that hold the address.
func askCloudflare(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	servers, err := net.DefaultResolver.LookupNS(ctx, "trycloudflare.com")
	if err != nil || len(servers) == 0 {
		return errors.New("no name server")
	}
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, net.JoinHostPort(strings.TrimSuffix(servers[0].Host, "."), "53"))
	}}
	_, err = r.LookupHost(ctx, host+".")
	return err
}

// runTunnel runs Cloudflare's program until it ends, and says its address as soon as it can be used, or that nobody knows it.
func runTunnel(ctx context.Context, program, to string, say func(address string, known bool)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "tunnel", "--no-autoupdate", "--url", to)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	last, said := "", false
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line != "" {
			last = line
		}
		if a := tunnelAddress.FindString(line); a != "" && !said && a != "https://api.trycloudflare.com" {
			said = true
			go func() {
				if known := tunnelKnown(ctx, a); ctx.Err() == nil {
					say(a, known)
				}
			}()
		}
	}
	io.Copy(io.Discard, out) // a line that is too long ends the scanner, not the program
	err = cmd.Wait()
	if last != "" && !said {
		return errors.New(last)
	}
	return err
}

// tunnelUnknown stands below an address that Cloudflare gave out and does not know. From the evening of 29 December 2026 on that was every new one for hours.
const tunnelUnknown = `  This address can't be found yet, so a unit does not get through to this computer. That lies with
  Cloudflare's free service, not with your network or the password. Leave this window open and try the
  address again later. If it still doesn't work then, close the window and start it once more.

`

// sayTunnel is what the DJ needs, in one place on the screen.
func sayTunnel(w io.Writer) func(address, password string) {
	return func(address, password string) {
		fmt.Fprintf(w, `
======================================================================
  Your unit reaches this computer over the internet at
      %s
  Password
      %s

  Enter both in the unit's Web Console, under Live > Cloud login relay.
  Then choose Server on the unit: Settings > Services > Stems Processing.
  The address is new each time this window is started. Leave it open.
======================================================================

`, address, password)
	}
}
