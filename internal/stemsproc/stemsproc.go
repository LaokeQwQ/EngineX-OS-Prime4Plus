// Package stemsproc is stems-processor. It stands in for Engine 5.0.4's native Stems child
// process on SC5000. It forwards the child's stdin/stdout byte stream to a
// remote renderer, by default through the cloud relay the deck already uses
// for logins (see internal/stems.ResolveClient for the override variables).
// With no relay set up, or one it cannot reach, it looks for legacy-stemsd
// on a computer in the same LAN (stems.FindLAN); failing that, or when the
// renderer it found has no neural model, the deck separates the stems itself
// (stems.LocalRender). enginex-suite runs Main.
package stemsproc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// applyStemsResourceGuard is how the deck's own separator is moved to the background
// core at the lowest priority (#236). A variable so tests can see when it runs.
var applyStemsResourceGuard = func(cfg resourceguard.Config) error {
	_, err := resourceguard.New(cfg).ApplyToProcess(0)
	return err
}

// lanFinder looks for a home renderer; a variable so a test can stand one in.
var lanFinder = defaultFindLAN

const (
	defaultUISettingsPath = "/data/enginex/ui/settings.conf"
	defaultStateDir       = "/data/enginex/state"
	stemsTargetOfficial   = "official"
	stemsTargetAuto       = "auto"
	stemsTargetLAN        = "lan"
	stemsTargetServer     = "server"
	stemsTargetLocal      = "local"
)

func stemsStateDir(getenv func(string) string) string {
	if getenv != nil {
		if v := strings.TrimSpace(getenv("ENGINEX_STEMS_STATE_DIR")); v != "" {
			return v
		}
		if v := strings.TrimSpace(getenv("ENGINEX_STATE_DIR")); v != "" {
			return v
		}
	}
	return defaultStateDir
}

func normalizeStemsTarget(val string) string {
	switch strings.TrimSpace(val) {
	case stemsTargetAuto, stemsTargetLAN, stemsTargetServer, stemsTargetLocal:
		return strings.TrimSpace(val)
	default:
		return stemsTargetAuto
	}
}

func readStemsTarget(getenv func(string) string) string {
	val, ok := readUISetting(getenv, "stems_target")
	if !ok {
		return stemsTargetOfficial
	}
	return normalizeStemsTarget(val)
}

// readStemsQuality is the Web Console's Stems quality (#507): high, or standard when absent or anything else.
func readStemsQuality(getenv func(string) string) string {
	val, _ := readUISetting(getenv, "stems_quality")
	return stems.NormalizeQuality(val)
}

// readUISetting returns the last value of key in the deck's UI settings file.
func readUISetting(getenv func(string) string, key string) (string, bool) {
	path := defaultUISettingsPath
	if getenv != nil {
		path = cmp.Or(strings.TrimSpace(getenv("ENGINEX_UI_SETTINGS")), defaultUISettingsPath)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	val, found := "", false
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		val, found = v, true
	}
	return val, found
}

type wantedQualityKey struct{}

// withWantedQuality carries the Web Console's Stems quality to every renderer this session tries.
func withWantedQuality(ctx context.Context, q string) context.Context {
	return context.WithValue(ctx, wantedQualityKey{}, stems.NormalizeQuality(q))
}

// qualityFor asks a renderer for High only when the DJ chose High and the renderer offers it (#507). The deck's own
// separator has one quality; a renderer that does not list High renders Standard, as it always did.
func qualityFor(ctx context.Context, offersHigh bool, who string) *stems.QualityChoice {
	want, _ := ctx.Value(wantedQualityKey{}).(string)
	if want != stems.QualityHigh {
		return &stems.QualityChoice{}
	}
	if !offersHigh {
		fmt.Fprintf(os.Stderr, "%s does not offer the High Stems quality; it renders Standard\n", who)
		return &stems.QualityChoice{}
	}
	return &stems.QualityChoice{Want: stems.QualityHigh}
}

func parseChildVersions(args []string) (hv, pv string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-hv" && i+1 < len(args):
			hv = args[i+1]
			i++
		case strings.HasPrefix(a, "-hv="):
			hv = strings.TrimPrefix(a, "-hv=")
		case a == "-pv" && i+1 < len(args):
			pv = args[i+1]
			i++
		case strings.HasPrefix(a, "-pv="):
			pv = strings.TrimPrefix(a, "-pv=")
		}
	}
	return hv, pv
}

// Main is stems-processor. Engine passes -s -hv 1.0.0 -pv <version>; -hv and
// -pv are forwarded as HTTP headers for official Engine renderers, and no
// secret is ever taken from argv.
func Main(args []string) int {
	hv, pv := parseChildVersions(args)
	target := readStemsTarget(os.Getenv)
	var client stems.Client
	if target == stemsTargetAuto || target == stemsTargetServer {
		var err error
		client, err = stems.ResolveClient(os.Getenv)
		if err != nil {
			fmt.Fprintln(os.Stderr, "stems backend:", err)
			return 1
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx = stems.WithVersions(ctx, hv, pv)
	ctx = withWantedQuality(ctx, readStemsQuality(os.Getenv))
	local := func(in io.Reader, out io.Writer) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Only the deck's own separator is CPU-heavy: split it off on the deck, never at the audio's expense.
		// The relay and LAN paths run unguarded on purpose, as in v5.3.0.5-r1. They only forward Engine's
		// bytes (decode and resampling stay in Engine), and Engine's audio threads are real-time (SCHED_RR
		// or FIFO), which always preempt a normal-priority task, so the proxy cannot delay them. Pinned to
		// CPU 3 at SCHED_IDLE it only gets the time another task on CPU 3 leaves: with one normal-priority
		// loop there, a LAN render ran at 0.24x real time against 44x unguarded (build-host replica).
		if err := applyStemsResourceGuard(resourceguard.DefaultConfig()); err != nil {
			fmt.Fprintln(os.Stderr, "local stems: resource guard:", err)
		}
		return stems.LocalRenderContext(ctx, in, out)
	}
	record := func(r stems.RenderReceipt) {
		if err := stems.AppendRenderReceipt(stemsStateDir(os.Getenv), r); err != nil {
			fmt.Fprintln(os.Stderr, "stems receipt:", err)
		}
	}
	a := newAway(os.Getenv)
	defer a.back()
	ctx = withAway(ctx, a)
	if err := runTargetWithReceipt(ctx, target, client, lanFinder, local, os.Stdin, os.Stdout, record); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// proxyStems forwards the session to a renderer on one runtime thread. The proxy moves a few
// kilobytes per 23 ms block between a handful of goroutines; with several threads every hand-off wakes
// another one (a futex and, on the deck, a wake-up on another core), which was about 40 % of the
// helper's CPU (#197). Nothing here is CPU-bound enough to want a second thread, and the deck's own
// separator, which may follow if the renderer fails, gets its threads back.
//
// #197 round 4: should the renderer fail or stall once Engine's stream is committed to it, the deck's own
// separator finishes the same render (a Stems job must never vanish). It then runs as a render that never left
// the deck: on the background core at the lowest priority, on this one thread (the separator uses one).
func proxyStems(ctx context.Context, endpoint, secret string, aac2 bool, in io.Reader, out io.Writer) error {
	_, err := proxyStemsTracked(ctx, endpoint, secret, aac2, in, out)
	return err
}

func proxyStemsTracked(ctx context.Context, endpoint, secret string, aac2 bool, in io.Reader, out io.Writer) (bool, error) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	fellBack := false
	stems.Fallback = func() {
		fellBack = true
		if err := applyStemsResourceGuard(resourceguard.DefaultConfig()); err != nil {
			fmt.Fprintln(os.Stderr, "local stems: resource guard:", err)
		}
	}
	var err error
	if aac2 {
		err = stems.ProxyAAC2(ctx, endpoint, secret, in, out)
	} else {
		err = stems.Proxy(ctx, endpoint, secret, in, out)
	}
	return fellBack, err
}

// lanDiscoveryTimeout accommodates 802.11 Wi-Fi DTIM multicast buffering and
// TCP/HTTP handshake jitter on Wi-Fi-only decks such as PRIME GO and Mixstream Pro Go.
const lanDiscoveryTimeout = 1200 * time.Millisecond

func defaultFindLAN(ctx context.Context) (stems.LANState, bool) {
	return findLANAt(ctx, stems.DefaultLANState)
}

func findLANAt(ctx context.Context, statePath string) (stems.LANState, bool) {
	return stems.FindLANRenderer(ctx, statePath, lanDiscoveryTimeout)
}

// run tries the configured renderer, then a LAN renderer, then local. A
// renderer is used only when it offers the neural model: the deck's own
// separator measured better than a renderer's hpss (#238). It moves
// on only while the next renderer can still be given the whole stream: the
// renderer could not be dialled, or answered 502/503/504 having read no more than
// the replayable prefix (the greeting header, #41). So the stream is never split
// between two renderers.
func run(ctx context.Context, client stems.Client, findLAN func(context.Context) (stems.LANState, bool), local func(io.Reader, io.Writer) error, in io.Reader, out io.Writer) error {
	return runTarget(ctx, stemsTargetAuto, client, findLAN, local, in, out)
}

// runTarget runs stems separation using the selected target policy:
// auto (Server -> LAN -> On Deck), lan (LAN -> On Deck), server (Server -> On Deck),
// or local (On Deck directly without probing Server or LAN).
func runTarget(ctx context.Context, target string, client stems.Client, findLAN func(context.Context) (stems.LANState, bool), local func(io.Reader, io.Writer) error, in io.Reader, out io.Writer) error {
	return runTargetWithReceipt(ctx, target, client, findLAN, local, in, out, nil)
}

func runTargetWithReceipt(ctx context.Context, target string, client stems.Client, findLAN func(context.Context) (stems.LANState, bool), local func(io.Reader, io.Writer) error, in io.Reader, out io.Writer, onDone func(stems.RenderReceipt)) error {
	startedAt := time.Now().UTC().Unix()
	emit := func(engine, backend, model, usedTarget, host string, fallback bool) {
		if onDone == nil {
			return
		}
		reqBackend := ""
		if fallback {
			reqBackend = stems.SanitizeProvenanceTag(backend)
			engine = stems.EngineHPSS
			backend = stems.BackendLocalFallback
			model = "local-stft"
		}
		onDone(stems.RenderReceipt{
			Engine:           stems.NormalizeEngine(engine),
			Backend:          stems.SanitizeProvenanceTag(backend),
			RequestedBackend: reqBackend,
			Model:            stems.SanitizeProvenanceTag(model),
			Target:           stems.SanitizeProvenanceTag(usedTarget),
			Host:             stems.RedactHost(host),
			Fallback:         fallback,
			StartedAt:        startedAt,
			CompletedAt:      time.Now().UTC().Unix(),
		})
	}
	target = normalizeStemsTarget(target)
	if target == stemsTargetLocal {
		if err := local(in, out); err != nil {
			return fmt.Errorf("local stems: %w", err)
		}
		emit(stems.EngineHPSS, stems.EngineHPSS, "local-stft", stemsTargetLocal, "deck", false)
		return nil
	}
	src := newStdinMux(in)
	next := func(err error, v *view) bool {
		v.abandon()
		if ctx.Err() != nil {
			return false
		}
		if errors.Is(err, stems.ErrUnreachable) {
			return true
		}
		if err == nil || !v.replayable() {
			return false
		}
		return errors.Is(err, stems.ErrUnavailable) || strings.HasPrefix(err.Error(), "backend status ") || err.Error() == "backend protocol mismatch"
	}
	basic := func(backend string) error {
		if stems.IsNeural(backend) {
			return nil
		}
		return fmt.Errorf("it only offers %s, the deck's own separator is better", cmp.Or(backend, "hpss"))
	}
	waits, _ := ctx.Value(awayKey{}).(*away)
	// remote has a renderer make the song. done: that was it, err says how it ended; otherwise err says why there is none.
	remote := func(ctx context.Context) (done bool, err error) {
		err = errors.New("no computer answers")
		tryServer := target == stemsTargetOfficial || target == stemsTargetAuto || target == stemsTargetServer
		tryLAN := target == stemsTargetAuto || target == stemsTargetLAN || target == stemsTargetOfficial
		nextStep := "rendering locally"
		if waits != nil && waits.wouldWait() {
			nextStep = "the song waits for it"
		}
		if tryServer && client.Endpoint != "" {
			offer, e := client.Probe(ctx)
			if e == nil {
				e = basic(offer.Backend)
			} else if ctx.Err() != nil {
				return true, fmt.Errorf("remote stems (%s): %w", client.Source, e)
			}
			if e == nil {
				v := src.view()
				var fellBack bool
				choice := qualityFor(ctx, offer.HighQuality, "remote stems ("+client.Source+")")
				ctx := stems.WithStream(stems.WithQuality(ctx, choice), offer.Stream)
				if waits != nil {
					ctx = stems.WithReturn(ctx, waits.returning(nil))
				}
				fellBack, e = proxyStemsTracked(ctx, client.Endpoint, client.Secret, offer.AAC2, v, out)
				if !next(e, v) {
					if e != nil {
						return true, fmt.Errorf("remote stems (%s): %w", client.Source, e)
					}
					emit(offer.Backend, offer.Backend, cmp.Or(choice.Model, offer.Backend), stemsTargetServer, client.Endpoint, fellBack)
					return true, nil
				}
			}
			step := nextStep
			if tryLAN {
				step = "trying the LAN"
			}
			err = fmt.Errorf("remote stems (%s): %w", client.Source, e)
			if waits == nil || !waits.said {
				fmt.Fprintf(os.Stderr, "%v; %s\n", err, step)
			}
		}
		if tryLAN && findLAN != nil {
			if st, ok := findLAN(ctx); ok {
				e := basic(st.Backend)
				if e == nil {
					v := src.view()
					var fellBack bool
					choice := qualityFor(ctx, stems.OffersQuality(st.Qualities, stems.QualityHigh), "LAN stems ("+st.Endpoint+")")
					ctx := stems.WithQuality(ctx, choice)
					if waits != nil {
						waits.named(st.Hostname)
						waits.back()
						ctx = stems.WithReturn(ctx, waits.returning(func(ctx context.Context) (string, bool) {
							now, ok := findLAN(ctx)
							return now.Endpoint, ok && stems.IsNeural(now.Backend)
						}))
					}
					fellBack, e = proxyStemsTracked(ctx, st.Endpoint, "", st.AAC2, v, out)
					if !next(e, v) {
						if e != nil {
							return true, fmt.Errorf("LAN stems (%s): %w", st.Endpoint, e)
						}
						emit(st.Backend, st.Backend, cmp.Or(choice.Model, st.Backend), stemsTargetLAN, cmp.Or(st.Hostname, st.Endpoint), fellBack)
						return true, nil
					}
				}
				err = fmt.Errorf("LAN stems (%s): %w", st.Endpoint, e)
				if waits == nil || !waits.said {
					fmt.Fprintf(os.Stderr, "%v; %s\n", err, nextStep)
				}
			} else if waits != nil {
				waits.named(st.Hostname)
			}
		}
		return false, err
	}
	for began := time.Now(); ; {
		done, err := remote(ctx)
		if done {
			return err
		}
		if waits == nil || !waits.begin(time.Since(began), err) {
			break
		}
		if !waits.pause(ctx) {
			return ctx.Err()
		}
		if target = readStemsTarget(waits.getenv); target == stemsTargetLocal {
			break
		}
		if client.Endpoint == "" && target != stemsTargetLAN { // the DJ has chosen another way meanwhile
			client, _ = stems.ResolveClient(waits.getenv)
		}
	}
	if waits != nil {
		waits.back()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := local(src.view(), out); err != nil {
		return fmt.Errorf("local stems: %w", err)
	}
	emit(stems.EngineHPSS, stems.EngineHPSS, "local-stft", stemsTargetLocal, "deck", false)
	return nil
}

// stdinMux hands Engine's stdin to one renderer at a time. A renderer that is
// given up may still have a read in flight (its HTTP upload); whatever that
// read brings in is kept for the next renderer instead of being lost. The first
// replayLimit bytes are retained and replayed to every new view; once a view
// reads past them the stream is committed and consumed bytes are dropped.
type stdinMux struct {
	mu        sync.Mutex
	cond      *sync.Cond
	src       io.Reader
	rb        []byte // fill's read buffer, allocated once: only one fill runs at a time
	buf       []byte
	store     []byte // buf's backing array from its start, so a drained buf is refilled in place
	base      int64  // stream offset of buf[0]
	committed bool
	err       error
	reading   bool
}

func newStdinMux(src io.Reader) *stdinMux {
	m := &stdinMux{src: src}
	m.cond = sync.NewCond(&m.mu)
	return m
}

func (m *stdinMux) fill() {
	if m.rb == nil {
		m.rb = make([]byte, 64<<10)
	}
	b := m.rb
	n, err := m.src.Read(b)
	m.mu.Lock()
	was := cap(m.buf)
	m.buf = append(m.buf, b[:n]...)
	if cap(m.buf) != was { // a new backing array
		m.store = m.buf[:0:cap(m.buf)]
	}
	if err != nil {
		m.err = err
	}
	m.reading = false
	m.cond.Broadcast()
	m.mu.Unlock()
}

// replayLimit covers Engine's greeting header with room for the first block.
const replayLimit = 1 << 20

func (m *stdinMux) view() *view { return &view{m: m} }

var errAbandoned = errors.New("stems: renderer given up")

type view struct {
	m    *stdinMux
	dead bool  // guarded by m.mu
	pos  int64 // stream offset of the next byte for this renderer, guarded by m.mu
}

func (v *view) Read(p []byte) (int, error) {
	m := v.m
	m.mu.Lock()
	defer m.mu.Unlock()
	for v.pos >= m.base+int64(len(m.buf)) && m.err == nil && !v.dead {
		if !m.reading {
			m.reading = true
			go m.fill()
		}
		m.cond.Wait()
	}
	if v.dead {
		return 0, errAbandoned
	}
	if v.pos < m.base {
		return 0, errAbandoned
	}
	if v.pos < m.base+int64(len(m.buf)) {
		n := copy(p, m.buf[v.pos-m.base:])
		v.pos += int64(n)
		if v.pos > replayLimit {
			m.committed = true
		}
		if m.committed { // nobody can restart the stream now
			m.buf = m.buf[v.pos-m.base:]
			m.base = v.pos
			if len(m.buf) == 0 {
				m.buf = m.store[:0]
			}
		}
		return n, nil
	}
	return 0, m.err
}

func (v *view) abandon() {
	v.m.mu.Lock()
	v.dead = true
	v.m.cond.Broadcast()
	v.m.mu.Unlock()
}

// replayable reports whether a fresh view would still see the stream from byte 0.
func (v *view) replayable() bool {
	v.m.mu.Lock()
	defer v.m.mu.Unlock()
	return !v.m.committed
}
