package cli

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/driverest"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
	"github.com/Cd1s/EngineX-OS/pkg/webui"
)

// Downloads go to the front SD when present, otherwise to internal storage.
const (
	defaultDownloads  = "/media/enginex-sd-cache/Music/Stream"
	fallbackDownloads = "/data/enginex/Stream"
	// Internal storage is shared with Engine and TIDAL's Offline Library; the SD card
	// has room to spare. The cache limit is an eighth of the disk, within these two.
	minInternalCache = 512 << 20
	maxInternalCache = 3 << 30
	// Engine needs room on /data for its databases and its own temp copies.
	internalMinFree = 1 << 30
	// Others fill the disk too, so room is given back on a timer. What was saved or
	// loaded within the grace time stays.
	internalCacheEvery = time.Minute
	internalCacheGrace = 10 * time.Minute
	defaultDeemixd     = "/usr/local/bin/enginex-deemixd"
)

// internalCacheLimit is the stream cache's limit on internal storage of the given
// size; 0 means the size is not known.
func internalCacheLimit(disk int64) int64 {
	if disk <= 0 {
		return maxInternalCache
	}
	return min(max(disk/8, minInternalCache), maxInternalCache)
}

func diskSize(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Blocks) * int64(st.Bsize)
}

// keepCacheTrimmed gives room back while nothing of ours is being saved: stock
// TIDAL downloads can fill the disk without EngineX noticing.
func keepCacheTrimmed(ctx context.Context, dl *deemixclient.Client, every, grace time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			dl.TrimIdle(grace)
		}
	}
}

// StreamSync runs the on-device playlist/download/analyze console.
func StreamSync(args []string) error {
	fs := flag.NewFlagSet("stream-sync", flag.ContinueOnError)
	settingsCopyPrestart := fs.Bool("settings-copy-prestart", false, "prepare a confirmed settings import before Engine starts")
	cfg := resourceguard.DefaultConfig()
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/root"
	}
	listen := fs.String("listen", ":8080", "touch/LAN HTTP listener")
	httpsListen := fs.String("https-listen", ":8443", "optional touch/LAN HTTPS listener (enabled by consoleHttps setting)")
	public := fs.String("public-url", "http://enginex.lan:8080", "public console URL")
	dbPath := fs.String("database", analyzer.DefaultDatabase, "existing Engine 5.0.4 m.db (back up before use)")
	downloads := fs.String("downloads", defaultDownloads, "Deemix output root on the same SD volume")
	base := fs.String("deemix-url", deemixdURL, "local REST bridge URL")
	queue := fs.String("deemix-queue", "/api/queue", "REST bridge queue path")
	mode := fs.String("deemix-mode", "queue", "queue REST bridge or directory (/api/download + exact ID filenames)")
	socket := fs.String("deemix-socket", "", "optional local Unix HTTP socket")
	pid := fs.Int("deemix-pid", 0, "also isolate all existing threads of this Deemix PID")
	deemixd := fs.String("deemixd", defaultDeemixd, "fallback external enginex-deemixd when --embed-deemixd=false")
	embedDeemixd := fs.Bool("embed-deemixd", true, "run enginex-deemixd in-process inside stream-sync (lazy queue)")
	embedProlink := fs.Bool("embed-prolink", true, "run Pro DJ Link discovery in-process inside stream-sync when enabled")
	prolinkBind := fs.String("prolink-bind", "0.0.0.0", "IPv4 address for embedded Pro DJ Link listeners")
	defaultProlinkState := "/tmp/enginex-prolink.json"
	if env := os.Getenv("ENGINEX_PROLINK_STATE"); env != "" {
		defaultProlinkState = env
	}
	prolinkStateFile := fs.String("prolink-state-file", defaultProlinkState, "path to write Pro DJ Link snapshot state JSON")
	prolinkAnlzRoot := fs.String("prolink-anlz-root", "/media", "root directory to scan for Rekordbox ANLZ analysis files")
	prolinkMediaCache := fs.String("prolink-media-cache", prolink.SharedMediaCacheDir(), "tmpfs directory for loaded Pioneer track metadata and ANLZ display cache (#59)")
	lossy := fs.Bool("allow-320k", true, "accept verified MP3 when FLAC is unavailable")
	relay := fs.String("relay-url", webui.DefaultRelayURL, "cloud login relay; empty keeps logins on the LAN")
	token := fs.String("access-token", "", "console access code (default: kept in <state-dir>/access-token)")
	state := fs.String("state-dir", webui.DefaultStateDir(home), "private owner cookie state")
	spotifyToken := fs.String("spotify-token", "", "owner OAuth token file; guests never use it (default <state-dir>/spotify-token.json)")
	clientID := fs.String("spotify-client-id", "", "registered Spotify public PKCE client ID")
	redirect := fs.String("spotify-redirect-url", "", "exact registered HTTPS callback URL (or device loopback for local browser)")
	netease := fs.String("netease-url", "", "optional NeteaseCloudMusicApi-compatible service; empty talks to music.163.com")
	deezerURL := fs.String("deezer-url", "", "optional Deezer API base URL (tests)")
	deezerGatewayURL := fs.String("deezer-gateway-url", "", "optional Deezer gateway URL (tests)")
	spotifyBaseURL := fs.String("spotify-api-url", "", "optional Spotify API base URL (tests)")
	spotifyAccountsURL := fs.String("spotify-accounts-url", "", "optional Spotify accounts base URL (tests)")
	soundCloudURL := fs.String("soundcloud-url", "", "optional SoundCloud API base URL (tests)")
	soundCloudTokenURL := fs.String("soundcloud-token-url", "", "optional SoundCloud token URL (tests)")
	appleMusicURL := fs.String("applemusic-url", "", "optional Apple Music API base URL (tests)")
	appleMusicWebURL := fs.String("applemusic-web-url", "", "optional Apple Music web base URL (tests)")
	beatportURL := fs.String("beatport-url", "", "optional Beatport API base URL (tests)")
	tidalAPIURL := fs.String("tidal-api-url", "", "optional TIDAL API base URL (tests)")
	tidalAuthURL := fs.String("tidal-auth-url", "", "optional TIDAL auth base URL (tests)")
	fs.IntVar(&cfg.CPU, "cpu", 3, "dedicated background CPU")
	fs.DurationVar(&cfg.ThrottleWork, "throttle-work", cfg.ThrottleWork, "work interval before cooperative sleep")
	fs.DurationVar(&cfg.ThrottleSleep, "throttle-sleep", cfg.ThrottleSleep, "cooperative sleep interval")
	fs.BoolVar(&cfg.Disabled, "disable-guard", false, "development only: disable OS resource controls")
	fs.BoolVar(&cfg.StrictCPU, "strict-cpu", false, "refuse work when the requested isolated CPU is unavailable")
	if err = fs.Parse(args); err != nil {
		return err
	}
	if *settingsCopyPrestart {
		return webui.SettingsCopyBeforeEngine()
	}
	if *spotifyToken == "" {
		*spotifyToken = filepath.Join(*state, "spotify-token.json") // follows --state-dir (#31)
	}
	if *mode != "queue" && *mode != "directory" {
		return fmt.Errorf("invalid --deemix-mode")
	}
	if cfg.StrictCPU && cfg.Disabled {
		return fmt.Errorf("--strict-cpu conflicts with --disable-guard")
	}
	if cfg.CPU < 0 || cfg.ThrottleWork < 0 || cfg.ThrottleSleep < 0 || *pid < 0 {
		return fmt.Errorf("invalid resource guard configuration")
	}
	var prolinkIP net.IP
	if *embedProlink {
		prolinkIP = net.ParseIP(*prolinkBind)
		if prolinkIP == nil || prolinkIP.To4() == nil {
			return fmt.Errorf("--prolink-bind must be IPv4")
		}
	}
	// CPU-heavy Go workers, runtime/GC helpers and HTTP threads share the same
	// background affinity. Never set affinity for Engine/ALSA/Qt processes here.
	webui.UnblockRadios("/sys/class/rfkill", "/var/lib/connman/settings")
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	defer applyDefaultMemLimit(adaptiveMemLimitBytes())()
	guard := resourceguard.New(cfg)
	reports, err := guard.ApplyToProcess(0)
	if err != nil {
		return err
	}
	for _, r := range reports {
		log.Printf("stream-sync guard: %s", r.String())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var bg sync.WaitGroup
	goBG := func(name string, fn func()) {
		bg.Add(1)
		go func() {
			defer bg.Done()
			runRecovered(name, fn)
		}()
	}
	// After the guard, so its busctl calls stay on the background CPUs like the rest.
	goBG("bluetooth-off", func() { webui.BluetoothOffAsStored(ctx) })
	if *pid > 0 {
		if reports, err = guard.ApplyToProcess(*pid); err != nil {
			return err
		}
		for _, r := range reports {
			log.Printf("Deemix guard: %s", r.String())
		}
	}
	// The TIDAL gateway and console must run without a front SD card; only
	// importing into an Engine library needs one. Prefer internal SATA SSD over
	// eMMC /data so FLAC downloads do not wear the system flash.
	var importer webui.Importer
	var internal bool
	if library, err := analyzer.OpenLibrary(*dbPath); err != nil {
		log.Printf("stream-sync: library import disabled: %v", err)
		if *downloads == defaultDownloads {
			*downloads = fallbackDownloads
			internal = true
		}
	} else {
		defer library.Close()
		importer = library
	}
	if err = os.MkdirAll(*downloads, 0755); err != nil {
		return err
	}
	var internalCache int64
	if internal {
		internalCache = internalCacheLimit(diskSize(*downloads))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dl := &deemixclient.Client{Mode: *mode, BaseURL: *base, QueuePath: *queue, DownloadDir: *downloads, AllowLossy: *lossy, MaxCache: internalCache, MinFree: internalMinFree}
	if *socket != "" {
		dl.HTTP = deemixclient.UnixHTTP(*socket)
	}
	bpm := &providers.BPMStore{Path: filepath.Join(*state, "bpm-cache.json"), ConfigPath: filepath.Join(*state, "bpm-config.json"), PreviewBPM: webui.PreviewAnalyzer(guard)}
	defer bpm.Close()
	if *state != "" {
		providers.SetCloudConfigPath(filepath.Join(*state, "cloud-config.json"))
	}
	jobs := webui.NewJobs(webui.Pipeline{Guard: guard, Catalog: &providers.Deezer{BaseURL: *deezerURL, GatewayURL: *deezerGatewayURL}, Deemix: dl, Library: importer})
	defer jobs.Close()
	newToken, explicitToken := false, *token != ""
	if !explicitToken {
		if *token, newToken, err = webui.LoadAccessToken(*state); err != nil {
			return err
		}
	}
	ui := webui.New(webui.Config{AccessToken: *token, PublicURL: *public, HTTPSAddr: *httpsListen, SpotifyClientID: *clientID, SpotifyRedirectURL: *redirect, SpotifyTokenPath: *spotifyToken, SpotifyBaseURL: *spotifyBaseURL, SpotifyAccountsURL: *spotifyAccountsURL, NeteaseURL: *netease, DeezerURL: *deezerURL, DeezerGatewayURL: *deezerGatewayURL, SoundCloudURL: *soundCloudURL, SoundCloudTokenURL: *soundCloudTokenURL, AppleMusicURL: *appleMusicURL, AppleMusicWebURL: *appleMusicWebURL, BeatportURL: *beatportURL, TidalAPIURL: *tidalAPIURL, TidalAuthURL: *tidalAuthURL, StateDir: *state, RelayURL: *relay, BPM: bpm, AppleMusicHelperURL: os.Getenv("ENGINEX_AM_HELPER"), AppleMusicHelperToken: os.Getenv("ENGINEX_AM_TOKEN"), ProlinkExport: prolink.ExportConfig{AllowLinkOnly: true}}, jobs)
	closeUI := sync.OnceFunc(ui.Close)
	defer closeUI()

	// 3-into-1 single resident daemon: manage embedded deemixd (start-on-first-use by default)
	// and feature-gated Pro DJ Link in-process via event-driven reconciliation (zero polling timers).
	useEmbeddedDeemix := *embedDeemixd && *socket == "" && sameDeemixd(*base)
	deemixMgr := newLazyEmbeddedDeemixd(useEmbeddedDeemix, deemixdAddr, *state, *downloads, func() bool {
		return webui.PerfModeBlocksOptionalServices(ui.PerformanceMode())
	})
	defer deemixMgr.Stop()
	if useEmbeddedDeemix {
		ui.SetEnsureDeemixd(deemixMgr.EnsureStarted)
		ui.SetDeezerSignIn(deemixMgr.SignIn)
		dl.BeforeDownload = ui.EnsureDeemixdOnFirstUse
	}
	prolinkMgr := newEmbeddedProlink(*embedProlink, prolinkIP, *prolinkStateFile, *prolinkAnlzRoot, *prolinkMediaCache, ui.SettingsConfPath(), ui)
	defer prolinkMgr.Stop()
	// Cancel ctx and drain all background workers BEFORE LIFO defers tear down
	// embedded services, ui, jobs, and SQLite library handles.
	defer func() {
		stop()
		bg.Wait()
	}()

	reconcileCh := make(chan struct{}, 1)
	triggerReconcile := func() {
		select {
		case reconcileCh <- struct{}{}:
		default:
		}
	}
	deemixMgr.onRetry = triggerReconcile
	prolinkMgr.onRetry = triggerReconcile
	ui.SetOnProlinkChange(func(bool) { triggerReconcile() })
	ui.SetOnHookFeaturesChange(triggerReconcile)
	ui.SetOnModsChange(triggerReconcile)
	ui.SetOnPerfModeChange(func(string) { triggerReconcile() })
	deemixMgr.Reconcile()
	prolinkMgr.Reconcile()
	goBG("reconcile-loop", func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-reconcileCh:
				runRecovered("deemix-reconcile", deemixMgr.Reconcile)
				runRecovered("prolink-reconcile", prolinkMgr.Reconcile)
			}
		}
	})
	goBG("file-watch", func() {
		watchFileDirs(ctx, []string{deemixdPausedFlag, webui.HookDisablePath(), ui.SettingsConfPath()}, triggerReconcile)
	})
	if !useEmbeddedDeemix && supervisesDeemixd(*deemixd, *socket, *base) {
		goBG("supervise-deemixd", func() {
			superviseDeemixd(ctx, deemixdAddr, *deemixd, "-state-dir", *state, "-download-dir", *downloads)
		})
	}
	// This is the one intentional local credential output: the operator needs
	// it to pair the touch/phone console. No provider credentials are logged.
	// Printed once, when created; afterwards only where to find it.
	switch {
	case newToken:
		fmt.Fprintf(os.Stderr, "Stream Sync: %s\n控制台访问码: %s\n", *public, ui.AccessToken())
	case explicitToken:
		fmt.Fprintf(os.Stderr, "Stream Sync: %s\n控制台访问码: 由 --access-token 指定\n", *public)
	default:
		fmt.Fprintf(os.Stderr, "Stream Sync: %s\n控制台访问码: 见 %s\n", *public, filepath.Join(*state, "access-token"))
	}
	server := &http.Server{Addr: *listen, Handler: ui, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	goBG("sync-relay", func() { ui.SyncRelaySettings(ctx) })
	goBG("restore-ssh", func() { ui.RestoreSSH(ctx) }) // first generation: the console's SSH settings after a boot
	goBG("guard-wifi-ps", func() { webui.GuardWiFiPowerSave(ctx) })
	goBG("guard-routes", func() { webui.GuardRoutes(ctx) })
	dl.RemoveStaleParts()
	dl.Trim("")
	if dl.MaxCache > 0 {
		go keepCacheTrimmed(ctx, dl, internalCacheEvery, internalCacheGrace)
	}
	// A conversion job that was killed left its status behind: a service start clears it.
	_ = bridge.ConversionInProgress(usbLoadingStatusPath())
	// The file itself, not enginex-suite-exec's .id: a binary deployed over it keeps that.
	var build string
	if exe, err := os.Executable(); err == nil {
		if st, err := os.Stat(exe); err == nil {
			build = fmt.Sprintf("%d %d", st.Size(), st.ModTime().UnixNano())
		}
	}
	webui.DropStaleRekordboxAnalysis(build)
	webui.DropStaleStreamOverviews(build)
	go watchEngineTemp(ctx)
	go watchPersistentClock(ctx)
	go ui.WatchCues(ctx)                         // #321: cue edits back to rekordbox sticks, a few seconds after Engine writes them
	go driverest.Watch(ctx, prolink.EjectingNow) // a card pulled at rest is not "in use" for Windows
	// #451: the journal is in RAM, so a compressed copy of this boot's log is saved to /data
	// now and then and when stream-sync stops; the next boot's log download includes it.
	logCopy := make(chan struct{})
	go func() { ui.KeepLogSnapshots(ctx); close(logCopy) }()
	// Tunnels and Tailscale forward to a loopback console listener of their own,
	// which has no route to the deck-local streaming gateway.
	forward := &http.Server{Addr: webui.ForwardAddr, Handler: ui.ForwardHandler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	goBG("forward-listener", func() {
		if err := forward.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "stream-sync: remote console listener %s: %v\n", webui.ForwardAddr, err)
		}
	})
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err = <-done:
		_ = forward.Close()
		if err != http.ErrServerClosed {
			return err
		}
	case <-ctx.Done():
		// The drives first: the screen is dark by now, and the DJ takes the card out.
		letGo, enough := context.WithTimeout(context.Background(), 10*time.Second)
		defer enough()
		drives := make(chan struct{})
		go func() { driverest.Release(letGo, "/media", webui.EngineRuns); close(drives) }()
		defer func() { <-drives }()
		shutdown, cancel := webui.ShutdownContext()
		defer cancel()
		go forward.Shutdown(shutdown)
		err = server.Shutdown(shutdown)
		closeUI() // whoever still reads a song of a drive stops here; saving the log takes longer
		// The last copy of the log is bounded by its own deadline (a few seconds).
		select {
		case <-logCopy:
		case <-time.After(8 * time.Second):
		}
		if err != nil {
			return err
		}
	}
	return nil
}
