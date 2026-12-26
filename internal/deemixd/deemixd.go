// Package deemixd is enginex-deemixd: it downloads directly from Deezer on the
// deck for a queue on 127.0.0.1:6595. enginex-suite runs Main.
package deemixd

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/deezer"
	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

var (
	applyDeemixResourceGuard = func(cfg resourceguard.Config) error {
		_, err := resourceguard.New(cfg).ApplyToProcess(0)
		return err
	}
	deemixListenAddr    = "127.0.0.1:6595"
	deemixNotifyContext = func() (context.Context, context.CancelFunc) {
		return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	}
)

const (
	defaultStateDir        = "/data/enginex/state"
	defaultDownloadDir     = "/data/enginex/Stream"
	sdDownloadDir          = "/media/enginex-sd-cache/Music/Stream"
	defaultRelay           = ""
	defaultPassword        = "change-me-in-config"
	maxJobs                = 200
	maxPending             = 20
	maxConcurrentDownloads = 2 // 4-deck dual-loads on 2 GB PRIME 4+
	defaultMemLimit        = 48 << 20
	midMemLimit            = 64 << 20
	highMemLimit           = 88 << 20
	memThreshold1GiB       = 1024 << 20
	memThreshold15GiB      = 1536 << 20
)

// Overridable in tests so storage and RAM detection run deterministically off-deck.
var (
	sataDownloadRoot  = "/media/enginex-sata-cache"
	az01InternalRoot  = "/media/az01-internal"
	sdDownloadPath    = sdDownloadDir
	defaultDataPath   = "/data"
	defaultStreamPath = defaultDownloadDir
	mediaRootDir      = "/media"
	procMountsPath    = "/proc/mounts"
	sysBlockRoot      = "/sys/class/block"
	deemixMemInfoPath = "/proc/meminfo"
)

type queueRequest struct {
	URL        string `json:"url"`
	Bitrate    int    `json:"bitrate"`
	Quality    string `json:"quality"`
	AllowLossy bool   `json:"allowLossy"`
	First      bool   `json:"first"` // a deck waits for it: see run
}

type job struct {
	ID       string  `json:"id"`
	State    string  `json:"state"`
	Progress float64 `json:"progress"`
	Path     string  `json:"path,omitempty"`
	Error    string  `json:"error,omitempty"`
}

type downloadFunc func(context.Context, string, string, string, deezer.DownloadOptions) (string, error)

type sessionLoginCall struct {
	done chan struct{}
	s    *deezer.Session
	err  error
}

type daemon struct {
	stateDir, downloadDir string
	hc                    *http.Client
	download              downloadFunc
	sessions              *deezerSessions
	ctx                   context.Context
	sem                   chan struct{}            // the row: one download at a time, in the order they were asked for
	front                 chan struct{}            // one place beside it, for what a deck waits for
	raised                map[string]chan struct{} // by job: closed when a deck waits for it
	mu                    sync.Mutex
	jobs                  map[string]job
	order                 []string
	wg                    sync.WaitGroup
	cleaned               bool
	signingIn             bool
}

func newDaemon(ctx context.Context, stateDir, downloadDir string) *daemon {
	sessions := newDeezerSessions()
	return &daemon{stateDir: stateDir, downloadDir: downloadDir, ctx: ctx, sessions: sessions, download: sessions.track}
}

func (d *daemon) httpClient() *http.Client {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hc == nil {
		d.hc = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return d.hc
}

// ensureActiveLocked allocates worker/queue state only when the first download is enqueued.
func (d *daemon) ensureActiveLocked() {
	if d.sem == nil {
		d.sem, d.front, d.raised = make(chan struct{}, 1), make(chan struct{}, 1), make(map[string]chan struct{})
	}
	if d.jobs == nil {
		d.jobs = make(map[string]job)
	}
}

func (d *daemon) reset() {
	d.mu.Lock()
	if d.hc != nil {
		d.hc.CloseIdleConnections()
		d.hc = nil
	}
	d.sem, d.front, d.raised = nil, nil, nil
	if d.sessions != nil {
		d.sessions.drop(nil)
	}
	d.jobs = nil
	d.order = nil
	d.cleaned = false
	d.mu.Unlock()
	d.sessionMu.Lock()
	if d.session != nil {
		d.session.CloseIdleConnections()
		d.session = nil
	}
	d.sessionARL = ""
	d.sessionWait = nil
	d.sessionMu.Unlock()
}

func (d *daemon) activeAllocations() bool {
	d.mu.Lock()
	active := d.jobs != nil || d.sem != nil || d.hc != nil
	d.mu.Unlock()
	if active {
		return true
	}
	d.sessionMu.Lock()
	defer d.sessionMu.Unlock()
	return d.session != nil
}

// EmbeddedServer is an in-process deemixd instance managed by stream-sync.
// Worker/queue structures are allocated lazily on the first POST /api/queue
// request and released cleanly on Shutdown.
type EmbeddedServer struct {
	d         *daemon
	srv       *http.Server
	ln        net.Listener
	cancel    context.CancelFunc
	serveDone chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// StartEmbedded binds addr immediately and serves /healthz and /api/queue without
// eagerly allocating worker/queue state until a queue request arrives.
func StartEmbedded(addr, stateDir, downloadDir string) (*EmbeddedServer, error) {
	if addr == "" {
		addr = deemixListenAddr
	}
	absDir, err := filepath.Abs(downloadDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	if err := cleanupPartials(absDir); err != nil {
		_ = ln.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := newDaemon(ctx, stateDir, absDir)
	d.cleaned = true
	srv := &http.Server{
		Addr:              ln.Addr().String(),
		Handler:           d.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		_ = srv.Serve(ln)
	}()
	return &EmbeddedServer{
		d:         d,
		srv:       srv,
		ln:        ln,
		cancel:    cancel,
		serveDone: serveDone,
	}, nil
}

// Addr returns the bound listener address.
func (e *EmbeddedServer) Addr() string {
	if e == nil || e.ln == nil {
		return ""
	}
	return e.ln.Addr().String()
}

// ActiveAllocations reports whether the lazy download queue/client has been allocated.
func (e *EmbeddedServer) ActiveAllocations() bool {
	if e == nil || e.d == nil {
		return false
	}
	return e.d.activeAllocations()
}

// SignIn has the Deezer account ready for the first song, in the background, when a DJ opens a list of it. Nothing is asked
// while a session is kept, and a failure says nothing: the song's own sign-in will.
func (e *EmbeddedServer) SignIn() {
	if e == nil || e.d == nil {
		return
	}
	d := e.d
	d.mu.Lock()
	if d.ctx.Err() != nil || d.signingIn {
		d.mu.Unlock()
		return
	}
	d.signingIn = true
	d.wg.Add(1)
	d.mu.Unlock()
	go func() {
		defer d.wg.Done()
		ctx, cancel := context.WithTimeout(d.ctx, 30*time.Second)
		defer cancel()
		if arl, err := d.credentials(ctx); err == nil {
			_, _, _ = d.sessions.get(ctx, arl)
		}
		d.mu.Lock()
		d.signingIn = false
		d.mu.Unlock()
	}()
}

// Shutdown stops the listener, cancels active downloads, releases queue/HTTP buffers,
// and returns unused Go heap pages to the OS.
func (e *EmbeddedServer) Shutdown(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.closeOnce.Do(func() {
		e.cancel()
		e.closeErr = e.srv.Shutdown(ctx)
		<-e.serveDone
		e.d.wg.Wait()
		e.d.reset()
		debug.FreeOSMemory()
	})
	return e.closeErr
}

func readTrimmedSysfs(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(b)))
}

func isWritableDir(dir string) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	var sfs syscall.Statfs_t
	if err := syscall.Statfs(dir, &sfs); err != nil || sfs.Flags&0x1 != 0 {
		return false
	}
	return syscall.Access(dir, 0x2) == nil
}

func isInternalSATADevice(dev, sysPath string) bool {
	if !strings.HasPrefix(dev, "/dev/sd") || sysPath == "" {
		return false
	}
	if !strings.Contains(sysPath, "/usb") {
		return true
	}
	if !strings.Contains(sysPath, "ff500000.usb") {
		return false
	}
	isJMS578 := false
	for dir := sysPath; ; {
		if readTrimmedSysfs(filepath.Join(dir, "idVendor")) == "152d" &&
			readTrimmedSysfs(filepath.Join(dir, "idProduct")) == "0578" {
			isJMS578 = true
			break
		}
		if filepath.Base(dir) == "ff500000.usb" {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if !isJMS578 {
		return false
	}
	if strings.Contains(sysPath, "/1-1.4/") || strings.HasSuffix(sysPath, "/1-1.4") {
		return true
	}
	rem := readTrimmedSysfs(filepath.Join(sysPath, "removable"))
	if rem == "" {
		rem = readTrimmedSysfs(filepath.Join(filepath.Dir(sysPath), "removable"))
	}
	return rem == "0"
}

func readMountsMap(path string) (devs map[string]string, roMounts map[string]bool) {
	devs = map[string]string{}
	roMounts = map[string]bool{}
	f, err := os.Open(path)
	if err != nil {
		return devs, roMounts
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		mnt := strings.ReplaceAll(fields[1], `\040`, " ")
		devs[mnt] = fields[0]
		if len(fields) >= 4 {
			for _, opt := range strings.Split(fields[3], ",") {
				if opt == "ro" {
					roMounts[mnt] = true
					break
				}
			}
		}
	}
	return devs, roMounts
}

func findInternalSATAMount() string {
	devs, roMounts := readMountsMap(procMountsPath)
	prefix := filepath.Clean(mediaRootDir) + string(filepath.Separator)
	var candidates []string
	for mnt, dev := range devs {
		if roMounts[mnt] || !strings.HasPrefix(mnt, prefix) {
			continue
		}
		rel := strings.TrimPrefix(mnt, prefix)
		if rel == "" || strings.HasPrefix(rel, ".") || strings.ContainsRune(rel, filepath.Separator) {
			continue
		}
		if lst, err := os.Lstat(mnt); err != nil || !lst.IsDir() || lst.Mode()&os.ModeSymlink != 0 {
			continue
		}
		sys, _ := filepath.EvalSymlinks(filepath.Join(sysBlockRoot, filepath.Base(dev)))
		if isInternalSATADevice(dev, sys) && isWritableDir(mnt) {
			candidates = append(candidates, mnt)
		}
	}
	sort.Strings(candidates)
	if len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}

func sameDir(a, b string) bool {
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

// PreferredDownloadDir selects the best writable stream cache directory so FLAC
// downloads do not thrash the deck's eMMC /data partition:
//  1. /media/enginex-sata-cache/Music/Stream (explicit SATA cache mount)
//  2. Mounted internal 2.5" SATA bay under /media/<vol>/Music/Stream (JMicron 152d:0578)
//  3. /media/az01-internal/Music/Stream (only when backed by a non-eMMC volume)
//  4. /media/enginex-sd-cache/Music/Stream (SD cache)
//  5. /data/enginex/Stream (eMMC fallback)
func PreferredDownloadDir() string {
	if isWritableDir(sataDownloadRoot) {
		return filepath.Join(sataDownloadRoot, "Music", "Stream")
	}
	if mnt := findInternalSATAMount(); mnt != "" {
		return filepath.Join(mnt, "Music", "Stream")
	}
	if isWritableDir(az01InternalRoot) && !sameDir(az01InternalRoot, defaultDataPath) {
		devs, roMounts := readMountsMap(procMountsPath)
		dev := devs[az01InternalRoot]
		if !roMounts[az01InternalRoot] && !strings.HasPrefix(dev, "/dev/mmcblk0") {
			return filepath.Join(az01InternalRoot, "Music", "Stream")
		}
	}
	if isWritableDir(sdDownloadPath) {
		return sdDownloadPath
	}
	return defaultStreamPath
}

func preferredDownloadDir() string { return PreferredDownloadDir() }

func totalRAMBytes(memInfo string) int64 {
	f, err := os.Open(memInfo)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil && kb > 0 {
				return kb << 10
			}
		}
	}
	return 0
}

func adaptiveMemLimit() int64 {
	total := totalRAMBytes(deemixMemInfoPath)
	switch {
	case total >= memThreshold15GiB:
		return highMemLimit
	case total > memThreshold1GiB:
		return midMemLimit
	default:
		return defaultMemLimit
	}
}

// Main runs the daemon until SIGINT/SIGTERM.
func Main(args []string) error {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	if os.Getenv("GOMEMLIMIT") == "" {
		prevLimit := debug.SetMemoryLimit(adaptiveMemLimit())
		defer debug.SetMemoryLimit(prevLimit)
	}
	fs := flag.NewFlagSet("enginex-deemixd", flag.ContinueOnError)
	downloadDir := fs.String("download-dir", preferredDownloadDir(), "directory for original FLAC/MP3 downloads")
	stateDir := fs.String("state-dir", defaultStateDir, "EngineX state directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	absDir, err := filepath.Abs(*downloadDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDir, 0755); err != nil {
		return err
	}
	ctx, stop := deemixNotifyContext()
	defer stop()
	d := newDaemon(ctx, *stateDir, absDir)
	srv := &http.Server{Addr: deemixListenAddr, Handler: d.routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	listener, err := net.Listen("tcp", srv.Addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		// stream-sync already supervises a downloader here (#159). Exit 0 so
		// systemd's Restart=on-failure does not respawn this every 3 s.
		log.Printf("enginex-deemixd: %s already served; exiting", srv.Addr)
		return nil
	}
	if err != nil {
		return err
	}
	// Once we own the listening socket, isolate this daemon off audio cores.
	if err := applyDeemixResourceGuard(resourceguard.DefaultConfig()); err != nil {
		log.Printf("enginex-deemixd: resource guard: %v", err)
	}
	// Binding first ensures another live daemon cannot have its active partial
	// downloads removed by a second instance starting on the same directory.
	if err := cleanupPartials(absDir); err != nil {
		_ = listener.Close()
		return err
	}
	d.cleaned = true
	shutdownDone := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		close(shutdownDone)
	}()
	log.Printf("enginex-deemixd listening on %s; downloads: %s", srv.Addr, absDir)
	if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-shutdownDone
	// Shutdown has stopped handlers from adding jobs; cancelled workers must
	// finish their deferred file cleanup before the process exits.
	d.wg.Wait()
	return nil
}

func respond(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (d *daemon) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, map[string]bool{"ok": true}) })
	mux.HandleFunc("POST /api/queue", d.enqueue)
	mux.HandleFunc("GET /api/queue/{id}", d.poll)
	mux.HandleFunc("POST /api/queue/{id}/first", d.raise)
	return mux
}

var trackPath = regexp.MustCompile(`^/(?:[a-z]{2}/)?track/([1-9][0-9]{0,19})/?$`)

func parseRequest(req queueRequest) (string, deezer.DownloadOptions, error) {
	u, err := url.Parse(req.URL)
	if err != nil || u.Scheme != "https" || (u.Host != "www.deezer.com" && u.Host != "deezer.com") || u.User != nil {
		return "", deezer.DownloadOptions{}, errors.New("url must be an HTTPS Deezer track URL")
	}
	m := trackPath.FindStringSubmatch(u.Path)
	if m == nil {
		return "", deezer.DownloadOptions{}, errors.New("url must identify a Deezer track")
	}
	bitrate := req.Bitrate
	switch strings.ToUpper(strings.TrimSpace(req.Quality)) {
	case "":
	case "FLAC":
		if bitrate == 0 {
			bitrate = 9
		} else if bitrate != 9 {
			return "", deezer.DownloadOptions{}, errors.New("quality and bitrate disagree")
		}
	case "MP3_320", "320":
		if bitrate == 0 {
			bitrate = 3
		} else if bitrate != 3 {
			return "", deezer.DownloadOptions{}, errors.New("quality and bitrate disagree")
		}
	case "MP3_128", "128":
		if bitrate == 0 {
			bitrate = 1
		} else if bitrate != 1 {
			return "", deezer.DownloadOptions{}, errors.New("quality and bitrate disagree")
		}
	case "MP3":
		if bitrate == 0 {
			bitrate = 3
		} else if bitrate != 1 && bitrate != 3 {
			return "", deezer.DownloadOptions{}, errors.New("quality and bitrate disagree")
		}
	default:
		return "", deezer.DownloadOptions{}, errors.New("unsupported quality")
	}
	if bitrate == 0 {
		bitrate = 9
	}
	if bitrate != 9 && bitrate != 3 && bitrate != 1 {
		return "", deezer.DownloadOptions{}, errors.New("bitrate must be 9, 3, or 1")
	}
	return m[1], deezer.DownloadOptions{Bitrate: bitrate, AllowLossy: req.AllowLossy}, nil
}

func (d *daemon) enqueue(w http.ResponseWriter, r *http.Request) {
	var req queueRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := dec.Decode(&req); err != nil {
		respond(w, 400, map[string]string{"error": "invalid JSON"})
		return
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		respond(w, 400, map[string]string{"error": "expected one JSON object"})
		return
	}
	trackID, opts, err := parseRequest(req)
	if err != nil {
		respond(w, 400, map[string]string{"error": err.Error()})
		return
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		respond(w, 500, map[string]string{"error": "cannot allocate job"})
		return
	}
	j := job{ID: hex.EncodeToString(nonce[:]), State: "downloading", Progress: 0.1}
	d.mu.Lock()
	d.ensureActiveLocked()
	cleanNeeded := !d.cleaned
	d.cleaned = true
	sem, front, raised := d.sem, d.front, make(chan struct{})
	most := maxPending
	if req.First {
		close(raised)
		most += 4 // a full row does not turn a deck away
	}
	pending := 0
	for _, x := range d.jobs {
		if x.State == "downloading" {
			pending++
		}
	}
	if pending >= most {
		d.mu.Unlock()
		respond(w, 429, map[string]string{"error": "download queue full"})
		return
	}
	// Remove only terminal jobs, so all active IDs remain pollable.
	for len(d.jobs) >= maxJobs {
		for i, id := range d.order {
			if d.jobs[id].State != "downloading" {
				delete(d.jobs, id)
				delete(d.raised, id)
				d.order = append(d.order[:i], d.order[i+1:]...)
				break
			}
		}
	}
	d.jobs[j.ID], d.raised[j.ID] = j, raised
	d.order = append(d.order, j.ID)
	d.mu.Unlock()
	d.wg.Add(1)
	go func() { defer d.wg.Done(); d.run(j.ID, trackID, opts, sem, front, raised) }()
	respond(w, http.StatusAccepted, j)
}

func (d *daemon) poll(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	var j job
	var ok bool
	if d.jobs != nil {
		j, ok = d.jobs[r.PathValue("id")]
	}
	d.mu.Unlock()
	if !ok {
		respond(w, 404, map[string]string{"error": "unknown job"})
		return
	}
	respond(w, 200, j)
}

// raise is told when a deck waits for a job that is in the row already (a Stems tap, then LOAD on the same track).
func (d *daemon) raise(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d.mu.Lock()
	defer d.mu.Unlock()
	raised, ok := d.raised[id]
	if !ok {
		respond(w, 404, map[string]string{"error": "unknown job"})
		return
	}
	select {
	case <-raised:
	default:
		close(raised)
	}
	respond(w, 200, d.jobs[id])
}

// run waits for the job's turn and downloads it. Jobs go one at a time, in the order they were asked for. A job a deck waits for has one more
// place: a LOAD used to stand behind every Stems tap and offline download before it, longer than Engine waits for a track.
func (d *daemon) run(id, trackID string, opts deezer.DownloadOptions, sem, front, raised chan struct{}) {
	ctx, cancel := context.WithTimeout(d.ctx, 10*time.Minute)
	defer cancel()
	var path string
	var err error
	turn := sem
	select {
	case sem <- struct{}{}:
	case <-raised:
		select {
		case sem <- struct{}{}:
		case front <- struct{}{}:
			turn = front
		case <-ctx.Done():
			turn, err = nil, ctx.Err()
		}
	case <-ctx.Done():
		turn, err = nil, ctx.Err()
	}
	if turn != nil {
		defer func() { <-turn }()
		path, err = d.fetch(ctx, trackID, opts)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.jobs == nil {
		return
	}
	j := d.jobs[id]
	if err != nil {
		j.State = "error"
		// URL errors can contain signed media URLs or Deezer API tokens.
		var ue *url.Error
		if errors.As(err, &ue) {
			j.Error = "network request failed"
		} else {
			j.Error = err.Error()
		}
	} else {
		j.State = "completed"
		j.Progress = 1
		j.Path = path
	}
	d.jobs[id] = j
}

func (d *daemon) fetch(ctx context.Context, trackID string, opts deezer.DownloadOptions) (string, error) {
	arl, err := d.credentials(ctx)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(d.downloadDir); err != nil || !st.IsDir() {
		return "", errors.New("download directory unavailable")
	}
	f, err := os.CreateTemp(d.downloadDir, ".deemix-"+trackID+"-*.part")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	defer os.Remove(tmp)
	format, err := d.download(ctx, arl, trackID, tmp, opts)
	if err != nil {
		return "", err
	}
	if format != "flac" && format != "mp3" {
		return "", errors.New("unsupported downloaded audio format")
	}
	st, err := os.Stat(tmp)
	if err != nil {
		return "", err
	}
	if st.Size() == 0 {
		return "", errors.New("download produced empty audio")
	}
	if err := os.Chmod(tmp, 0644); err != nil {
		// FAT/exFAT may expose permissions from the mount mask and reject
		// chmod. Accept that only when the file is already player-readable.
		st, statErr := os.Stat(tmp)
		if (!errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EOPNOTSUPP)) || statErr != nil || st.Mode().Perm()&0444 != 0444 {
			return "", err
		}
	}
	path := filepath.Join(d.downloadDir, trackID+"."+format)
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// deezerSessions keeps the account signed in between songs. Every song used to sign in first, one more question to
// Deezer before a LOAD even began (#475).
type deezerSessions struct {
	login    func(context.Context, string) (*deezer.Session, error)
	download func(*deezer.Session, context.Context, string, string, deezer.DownloadOptions) (string, error)

	mu      sync.Mutex
	arl     string
	session *deezer.Session
	since   time.Time
}

// sessionKept is how long a sign-in is used again. Deezer's own tokens in it live for hours.
const sessionKept = 30 * time.Minute

func newDeezerSessions() *deezerSessions {
	return &deezerSessions{login: deezer.Login, download: (*deezer.Session).DownloadTrack}
}

// get is the account's session; kept says that it was signed in before this call.
func (d *deezerSessions) get(ctx context.Context, arl string) (s *deezer.Session, kept bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock() // two songs at once: the second waits for the first one's sign-in
	if d.session != nil && d.arl == arl && time.Since(d.since) < sessionKept {
		return d.session, true, nil
	}
	d.session = nil
	if s, err = d.login(ctx, arl); err != nil {
		return nil, false, err
	}
	d.arl, d.session, d.since = arl, s, time.Now()
	return s, false, nil
}

func (d *deezerSessions) drop(s *deezer.Session) {
	d.mu.Lock()
	if s == nil || d.session == s { // nil: whichever is kept
		d.session = nil
	}
	d.mu.Unlock()
}

func (d *deezerSessions) track(ctx context.Context, arl, trackID, dst string, opts deezer.DownloadOptions) (string, error) {
	s, kept, err := d.get(ctx, arl)
	if err != nil {
		return "", err
	}
	format, err := d.download(s, ctx, trackID, dst, opts)
	var line *url.Error
	var transfer deezer.TransferError
	if err == nil || ctx.Err() != nil || errors.As(err, &line) || errors.As(err, &transfer) {
		return format, err // done, or the line's fault: the session is as good as before
	}
	d.drop(s)
	if !kept {
		return format, err
	}
	// Deezer may have ended the kept session: once more with a new one.
	if s, _, err = d.get(ctx, arl); err != nil {
		return "", err
	}
	return d.download(s, ctx, trackID, dst, opts)
}

func readObject(path string) (map[string]json.RawMessage, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]json.RawMessage), nil
	}
	if err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(b, &obj) != nil || obj == nil {
		return nil, fmt.Errorf("invalid state JSON: %s", filepath.Base(path))
	}
	return obj, nil
}

func (d *daemon) credentials(ctx context.Context) (string, error) {
	ownerPath := filepath.Join(d.stateDir, "deezer-owner.json")
	obj, err := readObject(ownerPath)
	if err != nil {
		return "", err
	}
	var arl string
	if raw, ok := obj["ARL"]; ok {
		if json.Unmarshal(raw, &arl) != nil {
			return "", errors.New("invalid ARL in deezer-owner.json")
		}
	}
	arl = strings.TrimSpace(arl)
	if arl != "" {
		if !deezer.ValidARL(arl) {
			return "", errors.New("invalid ARL in deezer-owner.json")
		}
		return arl, nil
	}
	cfg, err := readObject(filepath.Join(d.stateDir, "deemix-config.json"))
	if err != nil {
		return "", err
	}
	relay, password := defaultRelay, defaultPassword
	for _, key := range []string{"deemixUrl", "relayUrl"} {
		if raw, ok := cfg[key]; ok {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				return "", fmt.Errorf("invalid %s in deemix-config.json", key)
			}
			if s != "" {
				relay = s
			}
		}
	}
	if raw, ok := cfg["deemixPassword"]; ok {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", errors.New("invalid deemixPassword in deemix-config.json")
		}
		if s != "" {
			password = s
		}
	}
	u, err := url.Parse(relay)
	if err != nil || u.Host == "" || u.User != nil {
		return "", errors.New("invalid deemixUrl")
	}
	if !stems.ValidEndpoint(relay) {
		return "", errors.New("deemixUrl must use HTTPS or a private LAN address")
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/config"
	u.RawPath = ""
	u.RawQuery = "secrets=1"
	u.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return "", errors.New("invalid relay request")
	}
	req.Header.Set("X-Deemix-Password", password)
	resp, err := d.httpClient().Do(req)
	if err != nil {
		return "", errors.New("credential relay connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("credential relay: HTTP %d", resp.StatusCode)
	}
	var result struct {
		Config struct {
			ARL    string `json:"deezerArl"`
			UserID string `json:"deezerUserId"`
		} `json:"config"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || !deezer.ValidARL(result.Config.ARL) {
		return "", errors.New("credential relay returned no valid deezerArl")
	}
	// Re-read before publishing to preserve fields written by stream-sync while
	// the relay request was in flight, including a newly supplied local ARL.
	obj, err = readObject(ownerPath)
	if err != nil {
		return "", err
	}
	var current string
	if raw, ok := obj["ARL"]; ok {
		_ = json.Unmarshal(raw, &current)
	}
	if deezer.ValidARL(strings.TrimSpace(current)) {
		return strings.TrimSpace(current), nil
	}
	obj["ARL"], _ = json.Marshal(result.Config.ARL)
	userRaw, hasUser := obj["UserID"]
	if (!hasUser || string(userRaw) == `""` || string(userRaw) == "null") && result.Config.UserID != "" {
		obj["UserID"], _ = json.Marshal(result.Config.UserID)
	}
	b, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return "", err
	}
	if err := writeAtomic(ownerPath, b); err != nil {
		return "", err
	}
	return result.Config.ARL, nil
}

func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".deezer-owner-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

var partialName = regexp.MustCompile(`^(?:\.deemix-[1-9][0-9]{0,19}-[A-Za-z0-9]+\.part|\.part-[A-Za-z0-9]+)$`)

func cleanupPartials(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !partialName.MatchString(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}
