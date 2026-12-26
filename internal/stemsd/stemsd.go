// Package stemsd is enginex-stemsd (alias legacy-stemsd): it runs the Engine 5.0.4 Stems worker for remote decks.
// It listens on loopback by default; legacy-relay is the public entry point
// and forwards authenticated /v1/engine sessions here.
//
// As a home renderer (tools/stems/run-home-worker.sh) it listens on the LAN
// with -token-file "" and answers discovery probes on UDP 17891, so decks in
// the same network find it without any setup.
package stemsd

import (
	"bytes"
	"cmp"
	"context"
	"flag"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

const defaultWorkerPath = "/opt/enginex-stems/worker.py"
const legacyWorkerPath = migration.WorkerPath

func defaultBackend() string {
	return normalizeBackend(cmp.Or(os.Getenv("ENGINEX_STEMS_BACKEND"), "htdemucs"))
}

func normalizeBackend(backend string) string {
	if strings.TrimSpace(backend) == "official" {
		return "engine"
	}
	return strings.TrimSpace(backend)
}

// Main runs the daemon; both cmd/enginex-stemsd and the legacy-stemsd alias call it.
func Main() {
	listen := flag.String("listen", "127.0.0.1:6596", "listen address")
	token := flag.String("token-file", defaultToken(), `internal credential file; "" serves LAN callers without one`)
	worker := flag.String("worker", defaultWorkerPath, "protocol worker")
	python := flag.String("python", "/usr/bin/python3", "Python interpreter for the worker")
	backend := flag.String("backend", defaultBackend(), "separator: engine, htdemucs, demucs, auto or hpss")
	engineBin := flag.String("engine-stems-bin", cmp.Or(os.Getenv("ENGINEX_ENGINE_STEMS_BIN"), os.Getenv("ENGINEX_STEMS_OFFICIAL_BIN"), os.Getenv("ENGINEX_NATIVE_STEMS_BIN")), "official stems-processor binary or directory")
	sessions := flag.Int("sessions", 1, "concurrent Stems sessions")
	announce := flag.Bool("lan-announce", true, "answer LAN discovery probes on UDP 17891 (never when listening on loopback)")
	highQuality := flag.Bool("high-quality", true, "offer the High Stems quality (htdemucs_ft) when its weights are installed on this computer")
	wholeSongs := flag.Bool("songs", true, "make the Stems of whole songs that decks hand out from a list to all computers (needs drive_stems.py beside the worker)")
	tunnel := flag.String("tunnel", "", "also serve units that are somewhere else, through a Cloudflare Quick Tunnel with a password; the value is the folder for the password and Cloudflare's program")
	minFree := flag.Int("min-free-mb", -1, "free memory a render needs to start, in MB (default off on macOS; 2048 for htdemucs and 512 for hpss on other OSes; 0: off)")
	flag.Parse()
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	*backend = normalizeBackend(*backend)
	*listen, *token = resolveListenAndToken(*listen, *token, set, os.Stderr)
	secret := ""
	if *token != "" {
		s, e := stems.Secret(*token)
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		secret = s
	}
	*worker = resolveWorkerPath(*worker, set["worker"], os.Executable, legacyWorkerPath)
	*python = resolvePythonPath(*python, set["python"], runtime.GOOS, os.Getenv("ENGINEX_STEMS_HOME"), os.UserHomeDir, exec.LookPath)
	name, args, err := resolveWorkerWithBin(*python, *worker, *backend, *engineBin, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b := &stems.Backend{Secret: secret, Worker: args, Slot: make(chan struct{}, max(1, *sessions)), Log: os.Stderr, Name: name,
		MinFree: minFreeBytes(*minFree, name, runtime.GOOS)}
	if name == stems.Neural {
		b.Qualities = []string{stems.QualityStandard}
		if *highQuality {
			probe, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			b.Qualities = probeQualities(probe, args[0], *worker)
			cancel()
		}
		fmt.Fprintln(os.Stderr, "Stems quality offered:", strings.Join(b.Qualities, ", "))
		if *wholeSongs {
			probe, cancel := context.WithTimeout(context.Background(), time.Minute)
			if cmd, why := songMaker(probe, args[0], *worker); cmd != nil {
				b.OfferSongs(cmd)
				fmt.Fprintf(os.Stderr, "Makes whole songs from a deck's list, %d at once, together with the other computers of the network\n", b.SongAbility().AtOnce)
			} else {
				fmt.Fprintln(os.Stderr, "Whole songs from a deck's list are not made here:", why)
			}
			cancel()
		}
	}
	noSleep := newAwake(os.Stderr)
	defer noSleep.close()
	b.Working = noSleep.working
	server := &http.Server{Addr: *listen, Handler: b, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	server.BaseContext = func(net.Listener) context.Context { return ctx }
	host, port, _ := net.SplitHostPort(*listen)
	if ip := net.ParseIP(host); *announce && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		p, _ := strconv.Atoi(port)
		device, _ := os.Hostname()
		beacon := stems.Beacon{Port: p, Backend: name, Hostname: device}
		if a := b.SongAbility(); a != nil {
			beacon.Songs, beacon.SongsAtOnce, beacon.Qualities = a.Protocol, a.AtOnce, a.Qualities
		}
		if pc, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", stems.DiscoveryPort)); err != nil {
			fmt.Fprintln(os.Stderr, "enginex-stemsd: LAN discovery off:", err)
		} else {
			go stems.Announce(ctx, pc, beacon)
			fmt.Fprintf(os.Stderr, "answering LAN discovery on udp/%d\n", stems.DiscoveryPort)
		}
		// shortcut: joins the group on the default interface only; per-interface joins need x/net/ipv4 if a multi-homed PC misses it.
		if mc, err := net.ListenMulticastUDP("udp4", nil, stems.MDNSGroup); err != nil {
			fmt.Fprintln(os.Stderr, "mDNS off (UDP 17891 discovery still works):", err)
		} else {
			go stems.Announce(ctx, mc, beacon)
			fmt.Fprintln(os.Stderr, "answering mDNS for _enginex-stems._tcp.local.")
		}
	}
	if *tunnel != "" {
		if err := openTunnel(ctx, *tunnel, b, os.Stderr, sayTunnel(os.Stderr)); err != nil {
			fmt.Fprintln(os.Stderr, "EngineX OS: no tunnel, only the units in this network are served:", err)
		}
	}
	shutdownDone := make(chan struct{})
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(c); err != nil {
			server.Close()
		}
		_ = b.Close()
		close(shutdownDone)
	}()
	fmt.Fprintln(os.Stderr, "enginex-stemsd listening on", *listen, "backend", name)
	if e := server.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if ctx.Err() != nil {
		<-shutdownDone
	}
}

// resolveWorker asks worker.py which separator backend resolves to, once:
// importing torch per session only to pick one would cost seconds.
func resolveWorker(python, worker, backend string) (string, []string, error) {
	return resolveWorkerWithLog(python, worker, backend, os.Stderr)
}

func resolveWorkerPath(flagVal string, flagSet bool, exePath func() (string, error), legacyPath string) string {
	if flagSet {
		return flagVal
	}
	for _, path := range []string{flagVal, legacyPath} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	if exePath != nil {
		if exe, err := exePath(); err == nil && exe != "" {
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				exe = resolved
			}
			cand := filepath.Join(filepath.Dir(exe), "worker.py")
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
		}
	}
	return flagVal
}

func resolvePythonPath(flagVal string, flagSet bool, goos, stemsHomeEnv string, userHome func() (string, error), lookPath func(string) (string, error)) string {
	if flagSet {
		return flagVal
	}
	stemsHome := stemsHomeEnv
	if stemsHome == "" && userHome != nil {
		if home, err := userHome(); err == nil && home != "" {
			stemsHome = filepath.Join(home, ".enginex-stems")
		}
	}
	if stemsHome != "" {
		var cands []string
		if goos == "windows" {
			cands = []string{filepath.Join(stemsHome, "venv", "Scripts", "python.exe")}
		} else {
			cands = []string{
				filepath.Join(stemsHome, "venv", "bin", "python"),
				filepath.Join(stemsHome, "venv", "bin", "python3"),
			}
		}
		for _, cand := range cands {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
		}
	}
	if info, err := os.Stat(flagVal); err == nil && !info.IsDir() {
		return flagVal
	}
	if lookPath != nil {
		names := []string{"python3", "python"}
		if goos == "windows" {
			names = []string{"python.exe", "python3", "python"}
		}
		for _, n := range names {
			if p, err := lookPath(n); err == nil && p != "" {
				return p
			}
		}
	}
	return flagVal
}

func probeBackend(ctx context.Context, python, worker, backend string) (string, string, error) {
	return probeBackendWithBin(ctx, python, worker, backend, "")
}

func probeBackendWithBin(ctx context.Context, python, worker, backend, engineBin string) (string, string, error) {
	args := []string{worker, "--backend", normalizeBackend(backend)}
	if normalizeBackend(backend) == "engine" && engineBin != "" {
		args = append(args, "--engine-stems-bin", engineBin)
	}
	args = append(args, "--print-backend")
	cmd := exec.CommandContext(ctx, python, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return strings.TrimSpace(outBuf.String()), strings.TrimSpace(errBuf.String()), err
}

// probeQualities asks worker.py which Stems qualities it can render now (#507): "standard" or "standard,high", high
// only when the htdemucs_ft weights load from this computer alone (the probe never downloads). An older worker.py has
// no --print-qualities and fails, and so does a probe that runs out of time: Standard only.
func probeQualities(ctx context.Context, python, worker string) []string {
	cmd := exec.CommandContext(ctx, python, worker, "--backend", stems.Neural, "--print-qualities")
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	qs := []string{stems.QualityStandard}
	if err := cmd.Run(); err != nil {
		return qs
	}
	for _, q := range strings.Split(lastLine(out.String()), ",") {
		if strings.TrimSpace(q) == stems.QualityHigh {
			qs = append(qs, stems.QualityHigh)
			break
		}
	}
	if len(qs) == 1 {
		if why := lastLine(errBuf.String()); why != "" {
			fmt.Fprintln(os.Stderr, "High Stems quality not offered:", why)
		}
	}
	return qs
}

// songMaker is the command that makes whole songs (#548): drive_stems.py beside the worker, when it says that everything it needs is here. An older one, or
// a server that was set up without it, does not know the question.
func songMaker(ctx context.Context, python, worker string) (cmd []string, why string) {
	program := filepath.Join(filepath.Dir(worker), "drive_stems.py")
	if _, err := os.Stat(program); err != nil {
		return nil, "drive_stems.py is not there"
	}
	out, err := exec.CommandContext(ctx, python, program, "--songs-check").CombinedOutput()
	if err != nil {
		return nil, cmp.Or(lastLine(string(out)), err.Error())
	}
	return []string{python, "-u", program, "--songs"}, ""
}

func lastLine(s string) string {
	var last string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			last = t
		}
	}
	return last
}

func launcherHint(goos string) string {
	switch goos {
	case "darwin":
		return "run stems/run-home-worker.command (or ./stems/run-home-worker.sh in Terminal) to set up ~/.enginex-stems/venv with the required Python packages"
	case "windows":
		return `run stems\run-home-worker.ps1 (powershell -ExecutionPolicy Bypass -File .\stems\run-home-worker.ps1) to set up %USERPROFILE%\.enginex-stems\venv with the required Python packages`
	default:
		return "run ./stems/run-home-worker.sh to set up ~/.enginex-stems/venv with the required Python packages"
	}
}

func resolveWorkerWithLog(python, worker, backend string, log io.Writer) (string, []string, error) {
	return resolveWorkerWithBin(python, worker, backend, "", log)
}

func resolveWorkerWithBin(python, worker, backend, engineBin string, log io.Writer) (string, []string, error) {
	backend = normalizeBackend(backend)
	if info, err := os.Stat(worker); err != nil || info.IsDir() {
		return "", nil, fmt.Errorf("enginex-stemsd: worker script %q not found (%v); %s", worker, cmp.Or(err, fmt.Errorf("is a directory")), launcherHint(runtime.GOOS))
	}
	probe, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name, stderr, e := probeBackendWithBin(probe, python, worker, backend, engineBin)
	if e == nil && (name == "hpss" || name == "htdemucs" || name == "engine") {
		if backend != "hpss" && name == "hpss" {
			fmt.Fprintln(log, "enginex-stemsd: neural backend (htdemucs) Python dependencies unavailable; falling back to hpss")
		}
		args := []string{python, "-u", worker, "--backend", name}
		if name == "engine" && engineBin != "" {
			args = append(args, "--engine-stems-bin", engineBin)
		}
		return name, args, nil
	}
	var stderr2 string
	if backend != "hpss" && backend != "engine" {
		if gotFallback, s2, e2 := probeBackend(probe, python, worker, "hpss"); e2 == nil && gotFallback == "hpss" {
			fmt.Fprintln(log, "enginex-stemsd: neural backend (htdemucs) Python dependencies unavailable; falling back to hpss")
			return "hpss", []string{python, "-u", worker, "--backend", "hpss"}, nil
		} else {
			stderr2 = s2
		}
	}
	// An older worker.py has no --backend: it only does hpss, so run it as before.
	if strings.Contains(stderr, "unrecognized arguments") || strings.Contains(stderr2, "unrecognized arguments") {
		fmt.Fprintf(log, "warning: worker backend %q: %v; assuming hpss\n", backend, cmp.Or(e, fmt.Errorf("answered %q", name)))
		return "hpss", []string{python, "-u", worker}, nil
	}
	detail := lastLine(cmp.Or(stderr2, stderr))
	if detail == "" {
		if e != nil {
			detail = e.Error()
		} else {
			detail = fmt.Sprintf("answered %q", name)
		}
	}
	return "", nil, fmt.Errorf("enginex-stemsd: Python %q cannot run Stems backend %q with %q (%s); %s", python, backend, worker, detail, launcherHint(runtime.GOOS))
}

func resolveListenAndToken(listen, token string, set map[string]bool, errOut io.Writer) (string, string) {
	if !set["listen"] {
		if token == "" {
			listen = "0.0.0.0:18765"
			fmt.Fprintln(errOut, "enginex-stemsd: empty -token-file without -listen: zero-config Home LAN mode on :18765 (no auth, UDP discovery beacon on)")
		} else if !set["token-file"] {
			if _, e := os.Stat(token); e != nil {
				// Zero-config home PC: serve the LAN without a credential, with discovery.
				listen, token = "0.0.0.0:18765", ""
				fmt.Fprintln(errOut, "enginex-stemsd: no token file and no flags: zero-config Home LAN mode on :18765 (no auth, UDP discovery beacon on)")
			}
		}
	}
	return listen, token
}

// minFreeBytes returns the free memory a render needs before starting (-min-free-mb; -1: OS/backend default).
// On macOS (darwin), dynamic memory compression frees memory as a render starts, so preflight checking is disabled (0)
// by default for all backends; Linux and other OSes keep 2048 MB for htdemucs (1.9 GB resident peak measured) and 512 MB for hpss.
// Explicit -min-free-mb > 0 overrides on every OS; 0 disables.
func minFreeBytes(mb int, backend, goos string) uint64 {
	if mb < 0 {
		if goos == "darwin" {
			return 0
		}
		if backend == "hpss" {
			mb = 512
		} else if backend == "engine" {
			mb = 512
		} else {
			mb = 2048
		}
	}
	return uint64(mb) << 20
}

// defaultToken prefers the EngineX token paths and falls back to the legacy one.
func defaultToken() string {
	for _, p := range []string{"/etc/enginex/stems.token", "/data/enginex/stems.token"} {
		if _, e := os.Stat(p); e == nil {
			return p
		}
	}
	return stems.DefaultTokenFile
}
