// Package webui provides the optional touch console without modifying Engine's
// deck UI. OAuth/cookie state is scoped to a single owner or guest session.
package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/history"
	"github.com/Cd1s/EngineX-OS/pkg/pinyin"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/skip2/go-qrcode"
)

//go:embed index.html performance_panel.js performance_scenes.js skin_editor.html dreamskins/*.jpg audio/index.html audio/worker.js audio/preview.js audio/preview.wasm
var assets embed.FS

func audioPreviewFS() fs.FS {
	dir, err := fs.Sub(assets, "audio")
	if err != nil {
		panic(err)
	}
	return dir
}

type Session struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"`
	Guest      bool   `json:"guest"`
	Ready      bool   `json:"ready"`
	p          providers.Provider
	cloudState string
	qr         providers.QRLogin
	tracks     map[string]providers.Track
	expires    time.Time
}
type pending struct {
	session, verifier, redirect string
	expires                     time.Time
}
type Config struct {
	AccessToken                                                           string
	PublicURL                                                             string
	SpotifyRedirectURL                                                    string
	SpotifyClientID, SpotifyTokenPath, SpotifyBaseURL, SpotifyAccountsURL string
	NeteaseURL, StateDir, DeezerURL, DeezerGatewayURL                     string
	SoundCloudURL, SoundCloudTokenURL                                     string
	BeatportURL                                                           string // tests; empty is Beatport's API
	AppleMusicURL, AppleMusicWebURL                                       string // tests; empty is Apple's API and web player
	AppleMusicHelperURL, AppleMusicHelperToken                            string // enginex-amd helper; empty disables Apple Music downloads
	HTTP                                                                  *http.Client
	GitHubURL, VersionFile                                                string // tests; defaults are api.github.com and versionFile
	// UIDir holds the deck UI settings; empty means the on-device default.
	UIDir string
	// StreamDir optionally overrides the cached streaming audio directory (tests).
	StreamDir string
	// USBPreparingPath is the mount hook runtime flag; empty uses /run.
	USBPreparingPath string
	// FXSelectorReadyFile overrides the tmpfs heartbeat path in sandbox tests.
	FXSelectorReadyFile string
	// ColorFXReadyFile overrides the channel-knob Color FX heartbeat path in sandbox tests.
	ColorFXReadyFile string
	// ZoneinfoDir overrides /usr/share/zoneinfo in tests.
	ZoneinfoDir string
	// RelayURL is the cloud login service; it passes credentials and never audio.
	// Empty keeps phone logins on the LAN, where the phone must reach this deck.
	RelayURL string
	// TidalAPIURL and TidalAuthURL override TIDAL's servers in tests.
	TidalAPIURL, TidalAuthURL string
	// StageLinQAddr overrides the passive StageLinQ UDP listener in tests.
	StageLinQAddr string
	// StreamingAccountsPath is Engine's read-only account map for upgrade migration.
	StreamingAccountsPath string
	// BPM looks up tempo and key for browsed tracks; nil turns that off.
	BPM *providers.BPMStore
	// MediaRoot is where drives mount for OmniSource (#62); empty means /media.
	MediaRoot string
	// DataRoot is the deck's internal /data partition fallback for Wi-Fi Drop
	// when firmware does not bind-mount /data under MediaRoot (e.g. AZ04).
	// Empty uses /data when MediaRoot is empty, and stays off when MediaRoot is
	// overridden in tests.
	DataRoot string
	// RestartEngine replaces "systemctl restart engine.service" in tests.
	RestartEngine func() error
	// SDHighSpeedRunDir overrides /run/enginex for SD high-speed state in tests.
	SDHighSpeedRunDir string
	// RekordboxOnDemandSock overrides /run/enginex/rb-ondemand.sock for the hook's local Unix socket ("-" disables).
	RekordboxOnDemandSock string
	// AnalyzerSock overrides /run/enginex/analyzer.sock, the single-track analyzer socket of the Engine hook ("-" disables).
	AnalyzerSock string
	// LiveStemsIndexPath overrides /dev/shm/enginex-live-stems-index shared with libengine-ui-hook.so ("-" disables; tests).
	LiveStemsIndexPath string
	// AnalyzerRoots adds roots the analyzer socket may read audio from, besides the media root and /data (tests).
	AnalyzerRoots []string
	// RBStageRoot overrides /data/enginex/rb-stage for filled.jsonl writes in tests.
	RBStageRoot string
	// LinkUUID optionally overrides this unit's Engine Link UUID (/Network/NetworkId) in tests.
	LinkUUID string
	// RequireOnDemandMountpoint enforces that resolved volumes are real mountpoints (used under /media or tests).
	RequireOnDemandMountpoint bool
	// ApplySDHighSpeed overrides invoking enginex-sd-highspeed in tests.
	ApplySDHighSpeed func(enabled, playing bool) (pending bool, err error)
	// ProlinkExport selects the optional read-only CDJ export; zero uses the
	// mounted USB and standard ports. It stays inert until explicitly enabled.
	ProlinkExport prolink.ExportConfig
	// HTTPSAddr enables the optional self-signed HTTPS listener (e.g. ":8443") when
	// consoleHttps is turned on. Empty disables listener binding (used in unit tests).
	HTTPSAddr string
	// TLSCertDir overrides where the self-signed cert/key are stored (tests).
	TLSCertDir string
	// Factory is useful for embedded integrations and deterministic tests.
	Factory func(provider string, guest bool, userID string) (providers.Provider, error)

	// Optional in-process callbacks used by stream-sync when hosting embedded services.
	OnProlinkChange      func(bool)
	OnHookFeaturesChange func()
	OnModsChange         func()
}
type Server struct {
	cfg          Config
	beatFx       beatFxState // #509: the board's Beat FX list the deck's UI pack reports
	jobs         *Jobs
	cueWatch     atomic.Pointer[bridge.CueWatcher] // #321: set by WatchCues
	stemsSrc     stemsSourceCache                  // per-track stem source labels for the deck
	rbPriorityMu sync.Mutex
	rbPriority   *bridge.PriorityQueue
	rbDeckLoaded [5]string // per deck: last prioritized file path
	rbDeckCue    [5]bool   // per deck: last CUE preview state

	previewNewest atomic.Uint64 // counts preview reads: only the newest one goes on

	analyzerMu            sync.Mutex
	analyzer              *analyzerService
	analyzerDeckLoads     atomic.Int32 // deck loads holding the analysis slot; folder and playlist Analyze pause meanwhile
	rbOnDemandMu          sync.Mutex
	rbOnDemand            *bridge.OnDemandBuilder
	rbOnDemandSrv         *http.Server
	rbOnDemandLn          net.Listener
	rbOnDemandSock        string
	rbOnDemandWG          sync.WaitGroup
	rbOnDemandCacheMu     sync.Mutex
	rbOnDemandCache       map[onDemandVerifiedID]*rbOnDemandCacheEntry
	rbOnDemandFlights     map[onDemandVerifiedID]*rbOnDemandFlight
	rbOnDemandDBMeta      map[rbOnDemandDBKey]*rbOnDemandDBSnap
	rbOnDemandBuildCount  atomic.Int64
	rbOnDemandEncodeCount atomic.Int64
	rbUUIDCacheMu         sync.Mutex
	rbUUIDCache           map[string]rbMountUUIDCacheEntry
	rbStickCache          map[string]rbStickSnapCacheEntry

	rbLinkMu             sync.Mutex
	rbLinkPeers          map[string]rbLinkPeerEntry // normalized Engine Link peer UUID -> IP/host:port
	rbLinkPeerNeg        map[string]time.Time       // peer UUID -> negative-cache expiry (verified unsupported owner)
	rbLinkPeerClient     *http.Client
	rbLinkAnswerBudget   time.Duration                  // test override; 0 uses rbLinkAnswerBudgetDefault, or rbLinkRowBudgetDefault for a row
	rbLinkPeerCandidates func(context.Context) []string // test override for 2-deck TCP peer discovery
	rbLinkARPCandidates  func(context.Context) []string // test override for 2-deck ARP peer discovery
	rbLinkProcReadFile   func(string) ([]byte, error)   // test override for /proc file reads
	rbLinkJournalMu      sync.Mutex                     // guards rbLinkJournals map lookup/eviction only (never held across I/O)
	rbLinkJournals       map[string]*rbLinkStickJournal // per-stick bounded filled.jsonl dedup & append lock
	rbLinkJournalCap     int                            // test override; 0 uses rbLinkMaxDedupPerStick
	rbLinkLANQueued      atomic.Int32                   // bounded queued+active LAN /peer/rekordbox/* admission
	rbLinkLANSem         chan struct{}                  // bounded concurrent active LAN /peer/rekordbox/* slots
	rbLinkFileQueued     atomic.Int32                   // as rbLinkLANQueued, for RekordboxPeerFileRoute
	rbLinkFileSem        chan struct{}                  // as rbLinkLANSem, for RekordboxPeerFileRoute
	rbLinkPeerHTTPCount  atomic.Int64                   // outbound LAN HTTP probes/fetches made by Link relay
	rbLinkFilledCount    atomic.Int64                   // new remote filled.jsonl entries recorded on stick owner
	rbList               rbListState                    // the list pictures of linked decks' rekordbox sticks

	mu              sync.Mutex
	sessions        map[string]*Session
	pending         map[string]pending
	mux             *http.ServeMux
	tidal           *tidalGateway
	along           *alongSongs // songs that a deck plays while they come in (play_along.go)
	uiMu            sync.Mutex
	copyMu          sync.Mutex
	copyIncoming    *copyPeerRequest
	copyOutgoing    *copyPeerRequest
	copyReceived    *copyBundle
	logsMu          sync.Mutex
	fxMu            sync.Mutex // transient FX commands never hold the settings lock
	stemsMu         sync.Mutex // streaming-stems.json
	stemsRoot       string     // under stemsMu: the NAS root whose NAS Stems entries are served (#335)
	stemsImportMu   sync.Mutex // one streamed row at a time is named, recorded and swept
	stemsEar        stemsEar   // #470: comparisons of a copy with Stems and its stream, one at a time
	stemsMgr        stemsManagerState
	mediaPrompt     mediaPromptBroker
	dvs             dvsSupervisor
	rkbSwitchMu     sync.Mutex
	rkbActiveFile   string
	rkbSwitchBin    string
	rkbHelperURL    string
	rkbSwitchRunner func(context.Context, string) ([]byte, error)
	rkbModEnabledFn func() bool
	serverState     // the WebDAV and NAS servers' connections
	// slotUnknown: at start-up nas.json could not be read, or named no server in the
	// NAS slot, so nothing says which root the slot's saved rows, downloads and Stems
	// belong to. They are kept as saved and the slot is not served, until a save names
	// its server (resetNASIfMoved); the next start reads the file again (WebDAV rounds
	// 4 and 5).
	slotUnknown atomic.Bool
	// nasFileErrLogged: an unreadable nas.json was logged once.
	nasFileErrLogged atomic.Bool
	rbxPresenceMu    sync.Mutex
	rbxPresence      map[string]*rbxPresence

	uiWriteSeq       writeSeqTracker
	btWriteSeq       writeSeqTracker
	tunnelWriteMu    sync.Mutex
	tunnelWriteSeq   writeSeqTracker
	uiEpoch          string
	uiEpochOnce      sync.Once
	uiLiveMu         sync.Mutex
	uiRevMu          sync.Mutex
	uiRevInit        atomic.Bool
	uiRev            atomic.Int64
	uiLiveInit       bool
	uiLiveRev        int64
	uiLiveMembership string
	uiMutActive      atomic.Int64
	uiMutGen         atomic.Uint64

	prolinkExport  *prolink.Exporter
	prolinkWake    chan struct{}
	prolinkRetryWG sync.WaitGroup
	// PRIME 4+ thermal, memory and scheduler controls. These are optional on
	// host/test instances and stay inert unless the corresponding runtime paths
	// are available.
	fan             *fanController
	reclaim         *memReclaimer
	sched           *autoScheduler
	closeMu         sync.Mutex
	isClosed        bool
	perfTuneMu      sync.Mutex
	perfTuneRunning bool
	perfTunePending bool
	perfTuneWG      sync.WaitGroup
	// PRIME 4+ UI adapters that remain optional on non-deck hosts.
	imeOnce          sync.Once
	imeEngine        *pinyin.Engine
	imeFuzzyDisabled atomic.Bool
	stageLinq        *stageLinqMonitor
	stageLinqRelayOn atomic.Bool
	bootPreviewSeq   atomic.Int64
	themeRev         atomic.Int64
	themeMu          sync.Mutex
	themeNotifyMu    sync.Mutex
	themeNotifyCh    chan struct{}
	cdjStreams       *cdjStreams // the streaming songs for the CDJs on the link
	closed           chan struct{}
	closeOnce        sync.Once
	dropStop         chan struct{} // closed when a server with an upload starts to shut down
	dropStopOnce     sync.Once
	dropServers      sync.Map // *http.Server -> true once its shutdown hook is registered
	dropSwept        sync.Map // drive -> when sweepDropParts looked through it
	lanProbeWG       sync.WaitGroup
	spotifyMDNSMu    sync.Mutex
	spotifyMDNSStop  chan struct{}

	callbacksMu            sync.RWMutex
	onProlinkChange        func(bool)
	onHookFeaturesChange   func()
	onModsChange           func()
	onPerfModeChange       func(string)
	ensureDeemixd          func() error
	deezerSignIn           func()    // SetDeezerSignIn
	deezerSignedIn         time.Time // when it was last asked for
	inputBoost             inputBooster
	embeddedProlinkManaged atomic.Bool
	prolinkShareOn         atomic.Bool
	// The epoch of the latest request to stop Pro DJ Link (prolinkstop.go); 0: none yet.
	prolinkEpoch atomic.Uint64
	// <StateDir>/prolink.json: whether this process wrote it, and the epoch its content belongs to.
	prolinkFileMu    sync.Mutex
	prolinkFileOurs  bool
	prolinkFileEpoch uint64

	streamOvMu sync.Mutex
	streamOv   *streamOverviewQueue
	streamOvWG sync.WaitGroup

	updateMu       sync.Mutex
	updateCache    updateStatus
	updateChecking chan struct{} // closed when the current release check completes; guarded by updateMu

	// Owner logins ended in the console; the deck must not restore them.
	cloudCfgMu          sync.Mutex      // leaf lock: serializes cloud-config.json read/modify/write only
	cloudCfgGen         uint64          // protected by mu; incremented on cloud config eviction to block stale restores
	cloudExtras         atomic.Uint32   // immutable per-search enabled, unselected owner drives
	cloudOwnerClosing   map[string]bool // protected by mu; disk credential is being deleted
	spotifyOwnerClosing bool
	ownerDeleted        map[string]bool
	signOuts            atomic.Uint64 // counted before a login goes; see loadFor
	logins              map[string]*loginFlow

	soundCloudAuth *providers.SoundCloudAuth
	// beatport is the owner's account, shared because each refresh rotates its token.
	beatport                     *providers.Beatport
	appleMusic                   *providers.AppleMusic
	appleMusicHelperMu           sync.Mutex
	appleMusicHelperTokenCleared bool
	shadow                       *shadowState // #49 shadow decks
	remote                       *remoteLoader
	offline                      *offlineLibrary
	prepare                      *prepareStore
	historyMu                    sync.Mutex
	historyStore                 *history.Store
	historyStores                map[string]*history.Store
	historyDir                   string
	historySessions              map[string]string
	historyDecks                 map[string][5]historyDeckState
	historyQueue                 chan historyObservation
	historyWG                    sync.WaitGroup
	historyStarted               bool
	historyClosed                bool
	historyQueueMu               sync.Mutex
	historyQueueClosed           bool
	// board is this deck's image prefix (SC5000, PRIME4, ...; "" off a deck), read once in New: the
	// device tree never changes while running, and background loadUI calls must not read it again.
	board string

	addUserBusy    atomic.Bool
	addUserRetryAt atomic.Int64
	authMu         sync.Mutex
	authFails      map[string]*authStrike // wrong access codes per client network
	authSweepAfter time.Time
	authOverflow   authStrike      // shared penalty for untracked networks at capacity
	signInSaid     time.Time       // when the log last said why a browser is asked for the code
	signInBack     time.Time       // the same for a page whose browser was signed in after all
	consoles       consoleSessions // console sign-ins; the cookie carries one of these, not the code
	pin            consolePIN      // the owner's own PIN, for the sign-in page only
	relayRefresh   relayRefresher  // status probes, off the request path (BH-GC2-12)
	relaySeen      lanStemsSeen    // their last answer, when stems-lan.json could not keep it
	relayMissed    atomic.Int32    // questions in a row that the relay did not answer

	httpsMu   sync.Mutex
	httpsSrv  *http.Server
	httpsLn   net.Listener
	httpsPort int
	httpsWG   sync.WaitGroup

	shareApplyMu         sync.Mutex
	shareMu              sync.Mutex
	sharePeersMap        map[string]time.Time
	shareBeaconConn      *net.UDPConn
	shareChallenges      map[string]deckShareChallenge
	shareVerifier        *deckShareVerifier // SRP verifier of the current access code, memory only
	shareGrants          map[string]deckShareGrant
	sharePeerPorts       map[string]int
	shareLastProbe       time.Time
	shareNeighborProbing bool
	shareEnginePeers     map[string]time.Time
	shareEnginePeersAt   time.Time
	verifiedEngineXPeers map[string]time.Time
	verifiedEngineXNeg   map[string]time.Time
	peerSubnets          []*net.IPNet
	peerTransportOnce    sync.Once
	peerTransport        *http.Transport
	peerTrackMaxBytes    int64
	peerServers          peerServersState
	peerTrackSem         chan struct{}
	scopeAtom            atomic.Value
	libraryAnalysis      *libraryAnalysisManager
	liveStems            *liveStemsService
	streamStems          streamStemsQueue
	performanceMix       performanceMixMemory
	nextTracks           performanceNextIndex
	radar                performanceRadar
	trackGainQMu         sync.Mutex
	trackGainQ           *trackGainQueue      // Track Gain on Load: the loudness-only measurements (track_gain_queue.go)
	loudDrive            loudnessDriveState   // Track Gain readings on the library drive (track_gain_drive.go, #504)
	refind               trackGainRefindState // readings of a library that was written anew (track_gain_refind.go)
	lostCovers           lostCoverState       // covers the official software lost (lost_covers.go, #584)
	instantStemsOn       atomic.Bool          // the saved Instant Stems switch, for the settings view (no lock)
}

func New(cfg Config, jobs *Jobs) *Server {
	if cfg.StreamingAccountsPath == "" {
		if cfg.StateDir != "" && !strings.HasPrefix(filepath.Clean(cfg.StateDir), "/data/") && filepath.Clean(cfg.StateDir) != "/data" {
			cfg.StreamingAccountsPath = filepath.Join(cfg.StateDir, "StreamingAccounts.json")
		} else {
			cfg.StreamingAccountsPath = "/data/StreamingAccounts.json"
		}
	}
	if cfg.AccessToken == "" {
		cfg.AccessToken = GenerateAccessCode()
	}
	s := &Server{
		cfg:                  cfg,
		jobs:                 jobs,
		sessions:             map[string]*Session{},
		pending:              map[string]pending{},
		mux:                  http.NewServeMux(),
		ownerDeleted:         map[string]bool{},
		logins:               map[string]*loginFlow{},
		authFails:            map[string]*authStrike{},
		prolinkWake:          make(chan struct{}, 1),
		closed:               make(chan struct{}),
		dropStop:             make(chan struct{}),
		onProlinkChange:      cfg.OnProlinkChange,
		onHookFeaturesChange: cfg.OnHookFeaturesChange,
		onModsChange:         cfg.OnModsChange,
	}
	s.libraryAnalysis = newLibraryAnalysisManager()
	s.uiEpoch = newUIEpoch()
	s.initUIRev()
	// A login copy cut off by a power loss is rolled back before anything reads
	// the logins. One that cannot be rolled back keeps its file and blocks copies.
	if _, err := s.recoverDeckSharePull(); err != nil {
		log.Printf("stream-sync: an unfinished login copy could not be rolled back: %v", err)
	}
	s.shadow = newShadowState()
	s.remote = newRemoteLoader(time.Now)
	s.offline = newOfflineLibrary()
	// The board never changes while running: read it once.
	s.board = imagePrefix(deviceCompatible())
	s.remote.setBoard(s.board)
	s.uiMu.Lock()
	s.migrateLinkedViewLocked()
	initUI := s.loadUI()
	s.syncBootSplashConfigLocked(initUI.BootAnim)
	s.uiMu.Unlock()
	if isDeckStateDir(cfg.StateDir) && slices.Contains(initUI.Sources, "spotify") && !HookFeatureOff("gateway") { // on the deck, not in tests
		go ensureSpotifyConnectService("/etc/avahi/services")
	}
	exportCfg := cfg.ProlinkExport
	if exportCfg.Name == "" {
		exportCfg.Name = linkName(s.board)
	}
	if exportCfg.MediaCache == nil {
		// saveUI holds uiMu while disabling the exporter and waiting for
		// observeLoop. The observer must not reacquire that lock. loadUI
		// publishes the initial value; saveUI also restores it on failure.
		exportCfg.MediaCache = &prolink.MediaCache{Dir: prolink.SharedMediaCacheDir(), Enabled: s.prolinkShareOn.Load}
	}
	if exportCfg.Observe == nil {
		exportCfg.Observe = func(d prolink.Device) {
			if d.Number < 1 || d.Number > 6 {
				return
			}
			s.ObserveProlinkDevice(d)
		}
	}
	if exportCfg.Peers == nil {
		exportCfg.Peers = func() []net.IP {
			var ips []net.IP
			for _, d := range prolink.BuildSnapshot(s.mergedDevices()).Devices {
				if ip := net.ParseIP(d.Address); ip != nil {
					ips = append(ips, ip)
				}
			}
			return ips
		}
	}
	if exportCfg.Streams == nil {
		s.cdjStreams = newCDJStreams(s)
		exportCfg.Streams = s.cdjStreams
	}
	s.prolinkExport = prolink.NewExporter(exportCfg)
	s.applyShadowFlags(initUI)
	s.startDeckShareBeacon()
	s.syncSpotifyMDNS(initUI)
	s.prolinkRetryWG.Add(1)
	go s.retryExport(10*time.Second, initUI.ProlinkShare)
	if s.prolinkExportWant(initUI.ProlinkShare) {
		// A missing drive or occupied port must not prevent the normal console
		// from starting. The export status reports whether it actually started.
		if err := s.prolinkExport.SetEnabled(true); err != nil {
			log.Printf("stream-sync: experimental Pro DJ Link export not started: %v", err)
		}
	}
	if cfg.StateDir != "" {
		os.MkdirAll(cfg.StateDir, 0o700)
	}
	s.prepare = newPrepareStore(cfg.StateDir)
	s.openPlaybackHistory()
	s.mux.HandleFunc("GET /", s.index)
	for _, name := range []string{"performance_panel.js", "performance_scenes.js"} {
		s.mux.HandleFunc("GET /"+name, s.consoleScript(name))
	}
	s.mux.HandleFunc("POST /login", s.login)
	s.mux.HandleFunc("GET /oauth/spotify/callback", s.callback)
	s.mux.HandleFunc("GET /api/sessions", s.listSessions)
	s.mux.HandleFunc("GET /m/{provider}", s.phoneGet)
	s.mux.HandleFunc("GET /icons/{id}", s.serviceIcon)
	s.mux.HandleFunc("POST /m/{provider}", s.phonePost)
	s.mux.HandleFunc("GET /api/ui", s.uiStatus)
	s.mux.HandleFunc("GET /api/logs", s.downloadLogs)
	// The preview runs in the authenticated browser; no audio is uploaded.
	s.mux.Handle("GET /api/audio-preview/", http.StripPrefix("/api/audio-preview/", http.FileServerFS(audioPreviewFS())))
	s.mux.HandleFunc("GET /api/audio-xruns", s.audioXruns)
	s.mux.HandleFunc("GET /v1/enginex/audio-xruns", s.audioXruns)
	// Keep thermal/reclaim endpoints cheap on hosts without deck hardware;
	// the controllers report unavailable rather than touching /sys or /proc.
	s.sched = newAutoScheduler(s)
	s.fan = newFanController(thermalSysRoot, func() string {
		if s.inSafeMode() {
			return "auto"
		}
		s.uiMu.Lock()
		defer s.uiMu.Unlock()
		return s.loadRuntimeTuning().FanMode
	})
	s.fan.getSchedTier = func() string {
		s.uiMu.Lock()
		v := s.loadRuntimeTuning()
		s.uiMu.Unlock()
		tier, _, _ := s.sched.snapshot(v.PerfProfile, v.AutoSched, s.inSafeMode())
		return tier
	}
	s.reclaim = newMemReclaimer(s)
	s.mux.HandleFunc("GET /api/thermal", s.handleThermalGet)
	s.mux.HandleFunc("GET /api/system/health", s.handleThermalGet)
	s.mux.HandleFunc("POST /api/system/reclaim", s.handleSystemReclaim)
	s.mux.HandleFunc("GET /api/tracklists", s.tracklists)
	s.mux.HandleFunc("GET /api/tracklists/export", s.exportTracklist)
	s.mux.HandleFunc("GET /api/history", s.handleHistory)
	s.mux.HandleFunc("GET /api/performance/next", s.performanceNext)
	s.mux.HandleFunc("GET /api/performance/mix", s.handlePerformanceMix)
	s.mux.HandleFunc("POST /api/performance/mix", s.handlePerformanceMix)
	s.mux.HandleFunc("GET /api/performance/radar", s.handlePerformanceRadar)
	s.mux.HandleFunc("DELETE /api/history", s.handleHistory)
	s.mux.HandleFunc("POST /api/history/clear", s.handleHistory)
	s.mux.HandleFunc("GET /api/history/export", s.handleHistory)
	s.mux.HandleFunc("GET /api/prepare", s.handlePrepare)
	s.mux.HandleFunc("POST /api/prepare", s.handlePrepare)
	s.mux.HandleFunc("DELETE /api/prepare", s.handlePrepare)
	s.mux.HandleFunc("DELETE /api/prepare/{id}", s.handlePrepareItem)
	s.mux.HandleFunc("PATCH /api/prepare/{id}", s.handlePrepareItem)
	s.mux.HandleFunc("POST /api/prepare/{id}/load", s.handlePrepareItem)
	s.mux.HandleFunc("GET /boot-status", s.bootStatus)
	s.mux.HandleFunc("GET /boot-error", serveBootError)
	s.mux.HandleFunc("POST /api/boot-reset", s.bootReset)
	s.mux.HandleFunc("GET /api/boot-reset", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", "POST")
		fail(w, http.StatusMethodNotAllowed, errors.New("POST required"))
	})
	s.mux.HandleFunc("GET /api/boot-report", s.downloadBootReport)
	s.mux.HandleFunc("GET /api/update", s.update)
	s.mux.HandleFunc("POST /api/ui", s.uiUpdate)
	s.mux.HandleFunc("GET /api/settings-copy", s.settingsCopyStatus)
	s.mux.HandleFunc("POST /api/settings-copy", s.settingsCopyControl)
	s.mux.HandleFunc("POST /peer/settings-copy/request", s.settingsCopyRequest)
	s.mux.HandleFunc("GET /api/settings-copy/transfer", s.settingsCopyTransfer)
	s.mux.HandleFunc("GET /api/deck-share", s.deckShareStatus)
	s.mux.HandleFunc("POST /api/deck-share", s.deckShareControl)
	s.mux.HandleFunc("POST /peer/deck-share/challenge", s.handlePeerDeckShareChallenge)
	s.mux.HandleFunc("POST /peer/deck-share/request", s.handlePeerDeckShareRequest)
	s.mux.HandleFunc("GET /peer/deck-share/transfer", s.handlePeerDeckShareTransfer)
	s.mux.HandleFunc("GET /peer/servers", s.handlePeerServersList)
	s.mux.HandleFunc("GET /peer/servers/{kind}/{id}/playlists", s.handlePeerServerPlaylists)
	s.mux.HandleFunc("GET /peer/servers/{kind}/{id}/tracks", s.handlePeerServerTracks)
	s.mux.HandleFunc("GET /peer/servers/{kind}/{id}/search", s.handlePeerServerSearch)
	s.mux.HandleFunc("GET /peer/servers/{kind}/{id}/track", s.handlePeerServerTrack)
	s.mux.HandleFunc("GET /api/console-qr", s.consoleQR)
	s.mux.HandleFunc("GET /api/settings-file", s.settingsFileGet)
	s.mux.HandleFunc("POST /api/settings-file", s.settingsFilePost)
	s.mux.HandleFunc("GET /api/signin", s.handleSignIn)
	s.mux.HandleFunc("POST /api/signin", s.handleSignIn)
	s.mux.HandleFunc("POST /api/sessions", s.createSession)
	s.mux.HandleFunc("DELETE /api/sessions/{id}", s.deleteSession)
	s.mux.HandleFunc("POST /api/sessions/{id}/login", s.beginLogin)
	s.mux.HandleFunc("GET /oauth/google/callback", s.cloudCallback)
	s.mux.HandleFunc("POST /api/sessions/{id}/poll", s.pollLogin)
	s.mux.HandleFunc("GET /api/sessions/{id}/qr", s.qr)
	s.mux.HandleFunc("GET /api/sessions/{id}/playlists", s.playlists)
	s.mux.HandleFunc("GET /api/sessions/{id}/tracks", s.tracks)
	s.mux.HandleFunc("POST /api/jobs", s.submit)
	s.mux.HandleFunc("GET /api/jobs", s.listJobs)
	s.mux.HandleFunc("GET /api/jobs/{id}/waveform", s.waveform)
	s.mux.HandleFunc("POST /v1/enginex/library/analyze", s.handleLibraryAnalyze)
	s.mux.HandleFunc("GET /v1/enginex/library/analyze/{id}", s.handleLibraryAnalyzeStatus)
	s.mux.HandleFunc("GET /v1/enginex/library/analyze", s.handleLibraryAnalyzeCount)
	s.mux.HandleFunc("POST /v1/enginex/analyzer/deck-state", s.serveAnalyzerDeckState)
	s.mux.HandleFunc("POST /api/library/analyze", s.handleLibraryAnalyze)
	s.mux.HandleFunc("GET /api/library/analyze/{id}", s.handleLibraryAnalyzeStatus)
	s.mux.HandleFunc("POST /api/trackgain/backfill", s.trackGainBackfillPost)
	s.mux.HandleFunc("GET /api/trackgain/backfill", s.trackGainBackfillGet)
	s.mux.HandleFunc("DELETE /api/trackgain/backfill", s.trackGainBackfillDelete)
	s.mux.HandleFunc("GET /api/dvs/status", s.dvsStatusGet)
	s.mux.HandleFunc("GET /api/bpm", s.bpmConfigGet)
	s.mux.HandleFunc("POST /api/bpm", s.bpmConfigPost)
	s.mux.HandleFunc("GET /api/cloud/config", s.cloudConfigGet)
	s.mux.HandleFunc("POST /api/cloud/config", s.cloudConfigPost)
	s.mux.HandleFunc("GET /api/relay", s.relayConfigGet)
	s.registerAppleMusicHelper(s.mux, "/api/applemusic")
	s.mux.HandleFunc("GET /m/applemusic/helper-qr", s.appleMusicPhoneHelperQR)
	s.mux.HandleFunc("GET /api/spotify", s.spotifyClientGet)
	s.mux.HandleFunc("POST /api/spotify", s.spotifyClientPost)
	s.mux.HandleFunc("GET /spotify-connect", s.spotifyConnectGet)
	s.mux.HandleFunc("POST /spotify-connect", s.spotifyConnectPost)
	s.mux.HandleFunc("POST /api/relay", s.relayConfigPost)
	s.RegisterBroadcastRoutes()
	s.mux.HandleFunc("GET /api/prolink", s.prolinkGet)
	s.mux.HandleFunc("GET /api/prolink/diag", s.prolinkDiagGet)
	s.mux.HandleFunc("POST /api/prolink", s.prolinkPost)
	s.mux.HandleFunc("GET /api/drives", s.dropDrivesGet)
	s.mux.HandleFunc("POST /api/library/queue/discard", s.queueDiscard)
	s.mux.HandleFunc("GET /peer/decks", s.peerDecksGet)
	s.mux.HandleFunc("GET /peer/decks/{n}/audio", s.peerAudioGet)
	s.mux.HandleFunc("GET /peer/decks/{n}/perf", s.peerPerfGet)
	s.mux.HandleFunc("GET /peer/decks/{n}/display", s.peerDisplayGet)
	s.mux.HandleFunc("GET /peer/decks/{n}/wave", s.peerWaveGet)
	s.mux.HandleFunc("GET /peer/tracklist", s.peerTracklistHandler)
	s.mux.HandleFunc("POST /peer/tracklist", s.peerTracklistHandler)
	s.mux.HandleFunc("GET /api/tracklist", s.handleTracklist)
	s.mux.HandleFunc("POST /api/tracklist", s.handleTracklist)
	s.mux.HandleFunc("GET /api/tracklist/export", s.handleTracklistExport)
	s.mux.HandleFunc("POST /api/drop", s.drop)
	s.mux.HandleFunc("POST /api/relocate", s.relocate)
	s.mux.HandleFunc("GET /api/bluetooth", s.handleBluetooth)
	s.mux.HandleFunc("POST /api/bluetooth", s.handleBluetooth)
	s.mux.HandleFunc("GET /api/nas", s.handleNASConfig)
	s.mux.HandleFunc("POST /api/nas", s.handleNASConfig)
	s.mux.HandleFunc("POST /api/nas/test", s.handleNASTest)
	s.mux.HandleFunc("GET /api/mods", s.handleMods)
	s.mux.HandleFunc("POST /api/mods", s.handleMods)
	s.mux.HandleFunc("POST /api/mods/upload", s.handleModsUpload)
	s.mux.HandleFunc("GET /api/hotcues", s.handleHotCues)
	s.mux.HandleFunc("POST /api/hotcues", s.handleHotCues)
	s.mux.HandleFunc("GET /api/ssh", s.handleSSH)
	s.mux.HandleFunc("POST /api/ssh", s.handleSSH)
	s.mux.HandleFunc("GET /api/unlock-gen2", s.handleUnlockGen2)
	s.mux.HandleFunc("POST /api/unlock-gen2", s.handleUnlockGen2)
	s.mux.HandleFunc("POST /api/uninstall-gen2", s.handleUninstallGen2)
	s.mux.HandleFunc("GET /api/tailscale", s.handleTailscale)
	s.mux.HandleFunc("POST /api/tailscale", s.handleTailscale)
	s.mux.HandleFunc("GET /api/remote-load", s.remoteLoadStatus)
	s.mux.HandleFunc("POST /api/remote-load", s.remoteLoadSubmit)
	s.mux.HandleFunc("GET /api/remote-load/{id}", s.remoteLoadGet)
	s.mux.HandleFunc("PATCH /api/remote-load/{id}", s.remoteLoadPatch)
	s.mux.HandleFunc("PATCH /api/remote-load/deck/{n}", s.remoteLoadDeckPatch)
	s.mux.HandleFunc("GET /peer/decks/{n}/art", s.peerArtGet)
	s.mux.HandleFunc("GET /peer/net/display", s.peerNetDisplayGet)
	s.mux.HandleFunc("POST /peer/analyzer/track", s.servePeerAnalyzerTrack)
	s.mux.HandleFunc("GET /api/stems/files", s.stemsFilesGet)
	s.mux.HandleFunc("GET /api/stems/look", s.stemsLookGet)
	s.mux.HandleFunc("GET /api/stems/missing", s.stemsMissingGet)
	s.mux.HandleFunc("GET /api/stems/requests", s.stemsRequestsGet)
	s.mux.HandleFunc("POST /api/stems/requests", s.stemsRequestsPost)
	s.mux.HandleFunc("POST /api/stems/leftovers", s.stemsLeftoversPost)
	s.mux.HandleFunc("GET /v1/enginex/bluetooth", s.handleBluetooth)
	s.mux.HandleFunc("POST /v1/enginex/bluetooth", s.handleBluetooth)
	s.mux.HandleFunc("DELETE /api/nas", s.handleNASConfig)
	s.mux.HandleFunc("GET /v1/enginex/nas", s.handleNASConfig)
	s.mux.HandleFunc("POST /v1/enginex/nas", s.handleNASConfig)
	s.mux.HandleFunc("POST /v1/enginex/nas/test", s.handleNASTest)
	s.mux.HandleFunc("GET /v1/enginex/servers/{kind}", s.handleServers)
	s.mux.HandleFunc("POST /v1/enginex/servers/{kind}", s.handleServers)
	s.mux.HandleFunc("GET /api/mods/download/{id}", s.downloadCommunityMod)
	s.mux.HandleFunc("GET /api/rkb-switch", s.handleRKBSwitch)
	s.mux.HandleFunc("POST /api/rkb-switch", s.handleRKBSwitch)
	s.mux.HandleFunc("GET /v1/enginex/mods", s.handleMods)
	s.mux.HandleFunc("POST /v1/enginex/mods", s.handleMods)
	s.mux.HandleFunc("POST /v1/enginex/mods/upload", s.handleModsUpload)
	s.mux.HandleFunc("GET /v1/enginex/hotcues", s.handleHotCues)
	s.mux.HandleFunc("POST /v1/enginex/hotcues", s.handleHotCues)
	s.mux.HandleFunc("POST /v1/enginex/track-metadata", s.handleTrackMetadata)
	s.mux.HandleFunc("GET /api/hook-features", s.handleHookFeatures)
	s.mux.HandleFunc("POST /api/hook-features", s.handleHookFeatures)
	s.mux.HandleFunc("GET /v1/enginex/ssh", s.handleSSH)
	s.mux.HandleFunc("POST /v1/enginex/ssh", s.handleSSH)
	s.mux.HandleFunc("GET /v1/enginex/unlock-gen2", s.handleUnlockGen2)
	s.mux.HandleFunc("POST /v1/enginex/unlock-gen2", s.handleUnlockGen2)
	s.mux.HandleFunc("POST /v1/enginex/uninstall-gen2", s.handleUninstallGen2)
	s.mux.HandleFunc("GET /v1/enginex/tailscale", s.handleTailscale)
	s.mux.HandleFunc("POST /v1/enginex/tailscale", s.handleTailscale)
	// Decide whether to resume before publishing the server. A delayed startup
	// goroutine must not treat the first user's enable request as saved boot state
	// and start that service a second time.
	if s.loadTailscaleConfig().Enabled {
		go s.tailscaleResume() // restarts the daemon when it was left on (#130)
	}
	if !PerfModeBlocksOptionalServices(initUI.PerformanceMode) {
		go s.modsResume() // enabled mods' daemons do not survive a reboot on their own
	}
	if isDeckStateDir(cfg.StateDir) { // on the deck, not in tests
		s.startLoudnessDrive()
		s.startLostCovers()
	}
	s.restoreStemsList()
	s.syncDVSProcess(initUI)
	s.mux.HandleFunc("GET /api/mounts", s.handleMounts)
	s.mux.HandleFunc("POST /api/mounts", s.handleMounts)
	s.mux.HandleFunc("DELETE /api/mounts", s.handleMounts)
	s.mux.HandleFunc("DELETE /api/mounts/{id}", s.handleMounts)
	s.mux.HandleFunc("GET /v1/enginex/mounts", s.handleMounts)
	s.mux.HandleFunc("POST /v1/enginex/mounts", s.handleMounts)
	s.mux.HandleFunc("DELETE /v1/enginex/mounts", s.handleMounts)
	s.mux.HandleFunc("DELETE /v1/enginex/mounts/{id}", s.handleMounts)
	s.mux.HandleFunc("POST /api/sampler/loop-to-pad", s.handleSamplerLoopToPad)
	s.mux.HandleFunc("POST /v1/enginex/sampler/loop-to-pad", s.handleSamplerLoopToPad)
	s.mux.HandleFunc("POST /api/rekordbox/writeback", s.handleRekordboxWriteback)
	s.mux.HandleFunc("POST /v1/enginex/rekordbox/writeback", s.handleRekordboxWriteback)
	s.mux.HandleFunc("GET /api/traktor", s.handleTraktorSettings)
	s.mux.HandleFunc("POST /api/traktor", s.handleTraktorSettings)
	s.mux.HandleFunc("GET /v1/enginex/traktor", s.handleTraktorSettings)
	s.mux.HandleFunc("POST /v1/enginex/traktor", s.handleTraktorSettings)
	s.mux.HandleFunc("POST /api/traktor/import", s.handleTraktorImport)
	s.mux.HandleFunc("POST /v1/enginex/traktor/import", s.handleTraktorImport)
	s.mux.HandleFunc("GET /api/traktor/folders", s.handleTraktorFolders)
	s.mux.HandleFunc("POST /v1/enginex/media/prompt", s.handleMediaPrompt)
	s.mux.HandleFunc("GET /v1/enginex/media/prompt/wait", s.handleMediaPromptWait)
	s.mux.HandleFunc("POST /v1/enginex/media/prompt/reply", s.handleMediaPromptReply)
	s.mux.HandleFunc("GET /v1/enginex/media/read-only", s.handleMediaReadOnly)
	s.mux.HandleFunc("GET /v1/enginex/beatgrid/audit", s.handleBeatgridAudit)
	s.mux.HandleFunc("POST /v1/enginex/beatgrid/repair", s.handleBeatgridRepair)
	s.mux.HandleFunc("POST "+RekordboxOnDemandRoute, s.handleRekordboxOnDemand)
	s.mux.HandleFunc("POST "+RekordboxOnDemandFilledRoute, s.handleRekordboxOnDemandFilled)
	s.mux.HandleFunc("GET "+RekordboxPeerOnDemandRoute, s.handlePeerRekordboxOnDemand)
	s.mux.HandleFunc("POST "+RekordboxPeerOnDemandRoute, s.handlePeerRekordboxOnDemand)
	s.mux.HandleFunc("GET "+RekordboxPeerFileRoute, s.handlePeerRekordboxFile)
	s.mux.HandleFunc("POST "+RekordboxPeerFileRoute, s.handlePeerRekordboxFile)
	s.mux.HandleFunc("POST "+RekordboxPeerFilledRoute, s.handlePeerRekordboxFilled)
	s.mux.HandleFunc("POST "+RekordboxPeerListWavesRoute, s.handlePeerRekordboxListWaves)
	s.soundCloudAuth = &providers.SoundCloudAuth{TokenURL: cfg.SoundCloudTokenURL, Path: filepath.Join(cfg.StateDir, "soundcloud-token.json"), HTTP: cfg.HTTP}
	if cfg.BPM != nil {
		cfg.BPM.SoundCloudAuth = s.soundCloudAuth
		cfg.BPM.Spotify = s.ownerSpotify
	}
	s.beatport = &providers.Beatport{BaseURL: cfg.BeatportURL, HTTP: cfg.HTTP, Path: filepath.Join(cfg.StateDir, "beatport-owner.json")}
	s.appleMusic = &providers.AppleMusic{BaseURL: cfg.AppleMusicURL, WebURL: cfg.AppleMusicWebURL, HTTP: cfg.HTTP, HelperURL: cfg.AppleMusicHelperURL, HelperToken: cfg.AppleMusicHelperToken}
	s.loadAppleMusicHelper()
	s.appleMusic.OwnerPath = filepath.Join(cfg.StateDir, "applemusic-owner.json")
	_ = s.appleMusic.Load()
	// The NAS slot's root before any request. Start-up drops nothing of any server,
	// whatever nas.json holds (WebDAV round 5): a server's rows, downloads and Stems
	// entries name its own identity, which no other server gets, so they are served
	// only for that server and need no clean-up; only the action that removes a server
	// clears them (forgetServersLocked). The NAS slot's bare rows (#335: SMB, Subsonic,
	// Plex) name no server but a root: they are kept as saved unless nas.json was read in
	// full and names the slot's server.
	s.uiMu.Lock()
	s.migrateReadOnlyMediaLocked()
	startNAS, startErr := s.readNASFileLocked()
	startUI := s.loadUI()
	s.uiMu.Unlock()
	if startErr == nil {
		s.setPeerLocalTargets(s.localEnabledTargetHashesLocked(startUI, startNAS))
	}
	if startErr != nil {
		log.Printf("webui: %v at start-up: NAS and server state kept as saved, the NAS slot is off in this run", startErr)
	}
	if startErr != nil || !slotNamed(startNAS.NASConfig) {
		s.slotUnknown.Store(true)
		s.stemsRoot = unknownNASRoot
	} else {
		s.stemsRoot = nasRootID(startNAS.NASConfig)
	}
	s.stemsMu.Lock()
	s.scrubStems() // a released file's credentials go before any request
	s.stemsMu.Unlock()
	s.along = &alongSongs{s: s}
	s.along.sweep()
	s.tidal = newTidalGateway(s)
	// ServeHTTP dispatches /v1/ to the loopback gateway, not the console mux.
	s.tidal.mux.HandleFunc("GET /v1/enginex/thermal", s.handleThermalGet)
	s.tidal.mux.HandleFunc("GET /v1/enginex/system/health", s.handleThermalGet)
	s.tidal.mux.HandleFunc("POST /v1/enginex/system/reclaim", s.handleSystemReclaim)
	s.tidal.mux.HandleFunc("POST /v1/enginex/stem-roll", stemRollControls.post)
	s.tidal.mux.HandleFunc("POST /v1/enginex/performance/mix/feed", s.handlePerformanceMixFeed)
	s.tidal.mux.HandleFunc("GET /v1/enginex/performance/radar", s.handlePerformanceRadar)
	s.RegisterIMERoutes()
	s.RegisterThemeRoutes()
	s.RegisterNetworkRoutes()
	s.startStageLinQ()
	s.registerLiveStems()
	s.syncStreamStemsAuto()
	s.startRekordboxOnDemand()
	s.startAnalyzerService()
	s.RegisterTunnelRoutes()
	// Resume before accepting requests: a delayed resume could see a newly
	// enabled tunnel and restart it underneath its first Configure call.
	s.tunnelResume()
	if jobs != nil {
		jobs.mu.Lock()
		jobs.cloud = s.cloudFor
		jobs.cloudActive = s.cloudActive
		jobs.aiBeatgrid = func() bool { return s.loadUI().AIBeatgrid }
		jobs.netease = s.neteaseFor
		jobs.neteaseDirect = s.neteaseDirect
		jobs.spotifySource = s.spotifySource
		jobs.deezerReady = s.deezerARLReady
		jobs.soundcloud = s.ownerSoundCloud
		jobs.beatport = s.ownerBeatport
		jobs.spotify = s.ownerSpotify
		jobs.applemusic = func() *providers.AppleMusic { return s.appleMusic }
		jobs.tidal = s.tidal
		jobs.selfHosted = s.ownerSelfHosted
		jobs.server = s.serverLookup
		jobs.peerServer = s.downloadPeerServerTrack
		jobs.peerAlive = s.peerTrackLive
		jobs.onFetched = s.recordOfflineTrack
		if s.slotUnknown.Load() {
			// The slot's root is not known: the index keeps the root it was filed under
			// (its NAS entries stay on disk) and none of them is used in this run.
			jobs.keepNASAsSavedLocked()
		} else {
			jobs.nasRoot = s.stemsRoot
		}
		jobs.bpm = cfg.BPM
		if jobs.p.Deemix != nil {
			jobs.p.Deemix.PreferMP3 = func() bool { return s.quality() == quality320k }
		}
		jobs.mu.Unlock()
	}
	// The reclaimer can touch both gateway caches on its first tick.
	if isDeckStateDir(cfg.StateDir) || thermalSysRoot != "/sys" {
		s.fan.start()
	}
	if isDeckStateDir(cfg.StateDir) {
		s.reclaim.Start()
		s.sched.start()
	}
	s.startBatchReplay()
	// Serve can dispatch immediately: publish HTTPS only after the gateway,
	// routes and job callbacks are ready, just like the external HTTP listener.
	if initUI.ConsoleHTTPS && cfg.HTTPSAddr != "" {
		if err := s.applyHTTPS(true); err != nil {
			log.Printf("stream-sync: HTTPS listener not started: %v", err)
		}
	}
	if s.cdjStreams != nil {
		s.cdjStreams.begin()
	}
	return s
}

// wakeProlinkExport nudges retryExport when ProlinkShare transitions on.
func (s *Server) wakeProlinkExport() {
	if s == nil || s.prolinkWake == nil {
		return
	}
	select {
	case s.prolinkWake <- struct{}{}:
	default:
	}
}

// retryExport starts a saved-ON export once a Rekordbox USB is mounted (#63),
// staying parked with zero wakeups while ProlinkShare is off.
func (s *Server) retryExport(every time.Duration, initOn bool) {
	defer s.prolinkRetryWG.Done()
	var t *time.Ticker
	var tickC <-chan time.Time
	defer func() {
		if t != nil {
			t.Stop()
		}
	}()
	startTick := func() {
		if t == nil {
			t = time.NewTicker(every)
			tickC = t.C
		}
	}
	stopTick := func() {
		if t != nil {
			t.Stop()
			t = nil
			tickC = nil
		}
	}
	if initOn {
		startTick()
	}
	for {
		select {
		case <-s.closed:
			return
		case <-s.prolinkWake:
			if s.tryExport() {
				startTick()
			} else {
				stopTick()
			}
		case <-tickC:
			if !s.tryExport() {
				stopTick()
			}
		}
	}
}

// SetOnProlinkChange registers a non-blocking callback invoked when prolinkShare changes.
func (s *Server) SetOnProlinkChange(fn func(bool)) {
	s.callbacksMu.Lock()
	s.onProlinkChange = fn
	s.callbacksMu.Unlock()
}

// SetOnHookFeaturesChange registers a non-blocking callback invoked when hook-disable.conf changes.
func (s *Server) SetOnHookFeaturesChange(fn func()) {
	s.callbacksMu.Lock()
	s.onHookFeaturesChange = fn
	s.callbacksMu.Unlock()
}

// SetOnModsChange registers a non-blocking callback invoked when a mod toggles.
func (s *Server) SetOnModsChange(fn func()) {
	s.callbacksMu.Lock()
	s.onModsChange = fn
	s.callbacksMu.Unlock()
}

func (s *Server) notifyProlinkChange(on bool) {
	s.callbacksMu.RLock()
	fn := s.onProlinkChange
	s.callbacksMu.RUnlock()
	if fn != nil {
		fn(on)
	}
}

func (s *Server) notifyHookFeaturesChange() {
	s.wakeProlinkExport()
	s.callbacksMu.RLock()
	fn := s.onHookFeaturesChange
	s.callbacksMu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (s *Server) notifyModsChange() {
	s.callbacksMu.RLock()
	fn := s.onModsChange
	s.callbacksMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// SettingsConfPath returns the active settings.conf file path.
func (s *Server) SettingsConfPath() string {
	return filepath.Join(s.uiDir(), "settings.conf")
}

// ProlinkShareEnabled reports whether Pro DJ Link sharing/discovery is currently enabled.
func (s *Server) ProlinkShareEnabled() bool {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadUI().ProlinkShare
}

// ObserveProlinkDevice records an in-process Pro DJ Link device observation and feeds shadow decks.
func (s *Server) ObserveProlinkDevice(d prolink.Device) {
	if s == nil {
		return
	}
	if d.Number >= 1 && d.Number <= 6 {
		s.shadow.observe(d)
	}
	if d.Number == 0 && d.Address == "" && d.Name == "" {
		return
	}
	prolinkMu.Lock()
	for key, old := range postedDevices[s] {
		if time.Since(old.LastSeen) > postedDeviceTTL {
			deletePostedLocked(s, key)
		}
	}
	if postedDevices[s] == nil {
		postedDevices[s] = make(map[string]prolink.Device)
	}
	key := deviceKey(d)
	if _, ok := postedDevices[s][key]; !ok {
		delete(postedAt[s], key) // a device only the runner reports: never "posted"
	}
	merged := mergeDevice(postedDevices[s][key], d)
	postedDevices[s][key] = merged
	prolinkMu.Unlock()
	if merged.Number >= 1 && merged.Number <= 4 && !strings.HasPrefix(merged.Name, "EngineX") && strings.TrimSpace(merged.Title) != "" {
		s.recordHistory([]deckState{{Deck: int(merged.Number), Net: fmt.Sprintf("%d:%d", merged.Number, merged.TrackID), Title: merged.Title, Artist: merged.Artist, Playing: merged.Playing}}, time.Now(), "prolink", false)
	}
	return
}

// SetEmbeddedProlinkManaged records whether in-process Pro DJ Link management
// owns liveProlinkStatePath, so stale snapshots are ignored when prolink_share=0.
func (s *Server) SetEmbeddedProlinkManaged(on bool) {
	if s == nil {
		return
	}
	s.embeddedProlinkManaged.Store(on)
}

func (s *Server) releaseBrowseCaches() {
	if s == nil || s.tidal == nil {
		return
	}
	if s.tidal.browse != nil {
		s.tidal.browse.clearMemory()
	}
	if s.tidal.searches != nil {
		s.tidal.searches.clear()
	}
	// Release ownership now. Leave collection to Go and the playback-aware
	// reclaimer; callers may be holding uiMu while a deck is playing.
	s.tidal.clearArtCache()
}

func (s *Server) syncSpotifyMDNS(v uiSettings) {
	if s == nil {
		return
	}
	want := isDeckStateDir(s.cfg.StateDir) && slices.Contains(v.Sources, "spotify") && !HookFeatureOff("gateway") && !PerfModeBlocksOptionalServices(v.PerformanceMode)
	s.spotifyMDNSMu.Lock()
	running := s.spotifyMDNSStop != nil
	if want && !running {
		stop := make(chan struct{})
		s.spotifyMDNSStop = stop
		s.spotifyMDNSMu.Unlock()
		go serveSpotifyConnectMDNS(stop)
		return
	}
	if !want && running {
		stop := s.spotifyMDNSStop
		s.spotifyMDNSStop = nil
		s.spotifyMDNSMu.Unlock()
		close(stop)
		return
	}
	s.spotifyMDNSMu.Unlock()
}

func (s *Server) prolinkExportWant(share bool) bool {
	if !share {
		return false
	}
	if s.cfg.ProlinkExport.AllowLinkOnly && HookFeatureOff("rb-bridge") {
		return false
	}
	return true
}

func (s *Server) tryExport() bool {
	if !s.prolinkExportWant(s.ProlinkShareEnabled()) {
		if s.prolinkExport != nil && s.prolinkExport.Status().Enabled {
			_ = s.prolinkExport.SetEnabled(false)
		}
		return false
	}
	if s.prolinkExport.Status().Enabled {
		if err := s.prolinkExport.Rebind(); err != nil {
			log.Printf("stream-sync: Pro DJ Link export rebind: %v", err)
		}
	} else if s.prolinkExport.SetEnabled(true) == nil {
		log.Printf("stream-sync: Pro DJ Link export started")
	}
	return true
}

// Close releases optional network exports, including active dbserver clients.
func (s *Server) Close() {
	s.closeMu.Lock()
	s.isClosed = true
	s.closeMu.Unlock()
	s.closeOnce.Do(func() {
		// Admission closes first: anything that can see s.closed must also find the shadow gate shut.
		s.shadow.beginCopyWorkersClose()
		close(s.closed)
		s.shadow.stopCopyWorkers()
	})
	s.stemsEar.close() // #470
	s.perfTuneWG.Wait()
	if s.sched != nil {
		s.sched.Close()
	}
	if s.reclaim != nil {
		s.reclaim.Close()
	}
	if s.fan != nil {
		s.fan.Close()
	}
	s.historyMu.Lock()
	if !s.historyClosed {
		s.historyClosed = true
	}
	s.historyMu.Unlock()
	s.historyQueueMu.Lock()
	if s.historyStarted && !s.historyQueueClosed {
		s.historyQueueClosed = true
		close(s.historyQueue)
	}
	s.historyQueueMu.Unlock()
	s.historyWG.Wait()
	s.historyMu.Lock()
	for source, store := range s.historyStores {
		_ = store.Close()
		delete(s.historyStores, source)
	}
	s.historyStore = nil
	s.historyMu.Unlock()
	s.prolinkRetryWG.Wait()
	s.spotifyMDNSMu.Lock()
	if s.spotifyMDNSStop != nil {
		close(s.spotifyMDNSStop)
		s.spotifyMDNSStop = nil
	}
	s.spotifyMDNSMu.Unlock()
	s.askClose() // Line In's and Share Decks' listener (#329)
	s.along.close()
	s.stopDVSProcess()
	s.closeDeckShareBeacon()
	s.closeStageLinQ()
	s.lanProbeWG.Wait()
	s.mu.Lock()
	var closers []interface{ Close() }
	for _, v := range s.sessions {
		if p, ok := v.p.(interface{ Close() }); ok {
			closers = append(closers, p)
		}
	}
	s.mu.Unlock()
	for _, p := range closers {
		p.Close()
	}
	if s.tidal != nil {
		// Save the IDs Engine still lists for the next run (#73), then
		// leave that run's snapshot alone.
		if err := s.tidal.flushTracks(true); err != nil {
			log.Printf("stream-sync: save gateway track IDs: %v", err)
		}
		s.tidal.closeIdleConnections()
	}
	if s.prolinkExport != nil {
		s.prolinkExport.Close()
	}
	if s.cdjStreams != nil {
		s.cdjStreams.close()
	}
	s.closeTracklist()
	s.closeBroadcaster()
	prolinkMu.Lock()
	delete(postedDevices, s)
	delete(postedAt, s)
	prolinkMu.Unlock()
	s.inputBoost.close()
	s.closeBroadcast()
	tunnelRoutesRegistered.Delete(s)
	if m, ok := tunnelManagers.LoadAndDelete(s); ok {
		m.(*TunnelManager).Stop() // its helper process does not outlive the server
	}
	s.stopHTTPS(true)
	s.httpsWG.Wait()
	s.stopRekordboxOnDemand()
	s.stopAnalyzerService()
	s.stopStreamOverview()
	s.closePerformanceMix()
	s.closeStreamStems()
	s.closeLiveStems()
	if s.libraryAnalysis != nil {
		s.libraryAnalysis.close()
	}
	s.trackGainQMu.Lock()
	tgq := s.trackGainQ
	s.trackGainQMu.Unlock()
	if tgq != nil {
		tgq.close()
	}
	s.stopLoudnessDrive()
	s.stopLostCovers()
	s.closeStemsComputers()
	s.offline.wait()
}

// isDeckStateDir reports whether dir is the deck's own state dir (not a test's): the default,
// or a pre-5.3.0.5 data directory while its upgrade is being identified (#234).
func isDeckStateDir(dir string) bool {
	return dir == "/data/enginex/state" || dir == migration.DataDir+"/state"
}

// DefaultStateDir keeps logins on the deck's writable partition; its home is read-only.
func DefaultStateDir(home string) string {
	if _, err := os.Stat("/data/enginex"); err == nil {
		return "/data/enginex/state"
	}
	return filepath.Join(home, ".config/stream-sync")
}
func (s *Server) AccessToken() string { return s.cfg.AccessToken }

// LoadAccessToken keeps the console access code in <dir>/access-token (0600), so a
// restart does not log every browser out (#14). created reports a new code.
func LoadAccessToken(dir string) (token string, created bool, err error) {
	path := filepath.Join(dir, "access-token")
	if b, err := os.ReadFile(path); err == nil {
		// A long code from older releases is too long to type on a phone: replace it.
		if t := strings.TrimSpace(string(b)); t != "" && !legacyAccessCode.MatchString(t) {
			return t, false, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", false, err
	}
	token = GenerateAccessCode()
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", false, err
	}
	return token, true, nil
}

// publicConsoleURL shares the public target between QR images and the About URL.
// Only the address/path belongs in a QR: never userinfo, query credentials or a fragment.
func (s *Server) publicConsoleURL() string {
	u, err := url.Parse(s.cfg.PublicURL)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Hostname() != "enginex.lan" && u.Hostname() != migration.PlaceholderHost {
		return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
	}
	return s.PublicTunnelURL()
}

func (s *Server) qrTarget(r *http.Request) string {
	if public := s.publicConsoleURL(); public != "" {
		return public
	}
	target := consoleURL(r)
	if !s.httpsOffered() {
		return target
	}
	port := s.httpsPortStr()
	if r.TLS != nil {
		name, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			name = r.Host
		}
		host := strings.Trim(name, "[]")
		if ip := net.ParseIP(host); host == "" || host == "localhost" || host == "enginex.lan" || host == migration.PlaceholderHost || (ip != nil && ip.IsLoopback()) {
			return "https://" + net.JoinHostPort(lanHost(), port)
		}
		return target
	}
	if strings.HasPrefix(target, "https://") {
		return target
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return target
	}
	host, _, splitErr := net.SplitHostPort(u.Host)
	if splitErr != nil {
		host = strings.Trim(u.Host, "[]")
	}
	u.Scheme = "https"
	u.Host = net.JoinHostPort(host, port)
	return u.String()
}

func (s *Server) consoleQR(w http.ResponseWriter, r *http.Request) {
	png, err := qrcode.Encode(s.qrTarget(r), qrcode.Medium, 320)
	if err != nil {
		fail(w, 400, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(png)
}

// consoleURL is the console address a phone on the same network can open: the host
// this browser reached the console by, unless that only works on this machine. Most
// routers do not resolve the legacy placeholder host (enginex.lan since 5.3.0.5), so a QR code pointing there
// opened a blank page (#218).
func consoleURL(r *http.Request) string {
	name, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		name = r.Host
	}
	host := strings.Trim(name, "[]")
	if ip := net.ParseIP(host); host == "" || host == "localhost" || host == "enginex.lan" || host == migration.PlaceholderHost || (ip != nil && ip.IsLoopback()) {
		return "http://" + lanHost() + ":8080"
	}
	scheme := "http"
	if overHTTPS(r) || strings.HasSuffix(name, ".trycloudflare.com") {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: r.Host}).String()
}

// overHTTPS says whether the browser came by HTTPS, also when that ends in front of the unit (a tunnel). The word of the
// request is enough: only that browser's own cookie and link go by it.
func overHTTPS(r *http.Request) bool {
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return r.TLS != nil || strings.EqualFold(strings.TrimSpace(proto), "https")
}

// legacyAccessCode matches codes from older releases: providers.RandomID (43 base64url) or 32 hex.
var legacyAccessCode = lazyre.New(`^([A-Za-z0-9_-]{43}|[0-9a-f]{32})$`)

// accessCodeAlphabet leaves out 0/O and 1/I, which read alike on the deck screen.
const accessCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// GenerateAccessCode returns a random XXXX-XXXX code: 32^8 (40 bits) choices.
func GenerateAccessCode() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = accessCodeAlphabet[b[i]%32] // 256 % 32 == 0: no modulo bias
	}
	return string(b[:4]) + "-" + string(b[4:])
}

// normalizeAccessCode lets "k7m9 p4x2" and "K7M9-P4X2" match the same code.
func normalizeAccessCode(s string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(s))
}

const (
	authEntryBudget = 4096
	authMaxFails    = 5
	authWindow      = time.Minute
	authLockout     = time.Minute
)

type authStrike struct {
	n            int
	first, until time.Time
}

// authKey groups IPv6 clients by /64, so rotating privacy addresses do not reset the count.
func authKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String()
	}
	return host
}

// isAuthLocked reports whether r's client network is currently locked out for wrong codes.
func (s *Server) isAuthLocked(r *http.Request) bool {
	key, now := authKey(r), time.Now()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	f := s.authFails[key]
	if f != nil {
		return now.Before(f.until)
	}
	return now.Before(s.authOverflow.until)
}

// tryAuthCheck evaluates match under the shared auth rate limiter.
func (s *Server) tryAuthCheck(r *http.Request, match func() bool) (ok, locked bool) {
	key, now := authKey(r), time.Now()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	f := s.authFails[key]
	if f != nil && now.Before(f.until) || f == nil && now.Before(s.authOverflow.until) {
		return false, true
	}
	if match() {
		delete(s.authFails, key) // a success never clears the shared overflow bucket
		return true, false
	}
	if f == nil {
		if len(s.authFails) >= authEntryBudget && !now.Before(s.authSweepAfter) {
			s.authSweepAfter = now.Add(authWindow)
			for k, v := range s.authFails {
				if now.Sub(v.first) > authWindow && !now.Before(v.until) {
					delete(s.authFails, k)
				}
			}
		}
		if len(s.authFails) < authEntryBudget {
			f = &authStrike{first: now}
			s.authFails[key] = f
		} else {
			f = &s.authOverflow
		}
	}
	if now.Sub(f.first) > authWindow {
		*f = authStrike{first: now}
	}
	if f.n++; f.n >= authMaxFails {
		f.until = now.Add(authLockout)
		return false, true
	}
	return false, false
}

// tryCode checks code against the access code. authMaxFails wrong codes from one
// client within authWindow lock it out for authLockout, even with the right code.
func (s *Server) tryCode(r *http.Request, code string) (ok, locked bool) {
	if code == "" { // no credential sent is not a guess
		return false, false
	}
	return s.tryAuthCheck(r, func() bool { return s.isAccessCode(code) })
}

func (s *Server) isAccessCode(code string) bool {
	return subtle.ConstantTimeCompare([]byte(normalizeAccessCode(code)), []byte(normalizeAccessCode(s.cfg.AccessToken))) == 1
}

// consoleCookieNames are the names a console sign-in has in the browser, the one that is given out now first. HTTPS and plain HTTP have one each: a browser does
// not send a cookie of HTTPS to plain HTTP, nor lets plain HTTP put another one of the same name in its place, and it knows no ports. Whoever had signed in
// at :8443 once was asked for the code at :8080 on every visit. The last name is the one both had before.
func consoleCookieNames(r *http.Request) []string {
	if overHTTPS(r) {
		return []string{"stream_sync_https", "stream_sync"}
	}
	return []string{"stream_sync_http", "stream_sync"}
}

// consoleCookie is the sign-in this browser sent: the first one the unit knows, or else the last one there is.
func (s *Server) consoleCookie(r *http.Request) (value string, sent, known bool) {
	for _, name := range consoleCookieNames(r) {
		if c, err := r.Cookie(name); err == nil {
			if value, sent = c.Value, true; s.consoles.valid(s.cfg.StateDir, value) {
				return value, true, true
			}
		}
	}
	return value, sent, false
}

// authorized checks the bearer header or console cookie. A wrong cookie is
// cleared so an open tab with a stale code stops counting toward the lockout.
func (s *Server) authorized(w http.ResponseWriter, r *http.Request) (ok, locked bool) {
	v := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	cookie := false
	if v == "" {
		var known bool
		if v, cookie, known = s.consoleCookie(r); known {
			// The browser keeps the cookie as long as the unit keeps the sign-in, also when it is closed (#470).
			if s.consoles.renew(s.cfg.StateDir, v) || r.URL.Path == "/" {
				sendConsoleCookie(w, r, v)
			}
			return true, false
		}
	}
	if ok, locked = s.tryCode(r, v); !ok && cookie {
		for _, name := range consoleCookieNames(r) {
			http.SetCookie(w, &http.Cookie{Name: name, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: overHTTPS(r)})
		}
	} else if ok && cookie {
		// A cookie from before sign-in sessions carried the code itself: replace it.
		s.setConsoleCookie(w, r)
	}
	return ok, locked
}

// setConsoleCookie signs this browser in with a new session token.
func (s *Server) setConsoleCookie(w http.ResponseWriter, r *http.Request) bool {
	token, err := s.consoles.issue(s.cfg.StateDir)
	if err != nil {
		return false
	}
	sendConsoleCookie(w, r, token)
	return true
}

func sendConsoleCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{Name: consoleCookieNames(r)[0], Value: token, Path: "/", MaxAge: int(consoleSessionTTL / time.Second), HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: overHTTPS(r)})
}

var errAuthLocked = errors.New("too many wrong access codes, try again in a minute")

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	if isTidal(r.URL.Path) {
		s.tidal.ServeHTTP(w, r)
		return
	}
	if lanOnly(r.URL.Path) && relayedFromOutside(r) {
		http.NotFound(w, r) // a tunnel set up to reach this listener: its callers are not on the LAN
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		// Phone pages carry a one-time token instead of a cookie, and iOS web
		// views send "Origin: null". The console cookie is SameSite=Strict, so a
		// null origin cannot ride on it either.
		if !strings.HasPrefix(r.URL.Path, "/m/") && r.URL.Path != "/spotify-connect" {
			origins := r.Header.Values("Origin")
			if len(origins) > 1 || len(origins) == 1 && origins[0] != "null" && !s.matchesBrowserOrigin(r, origins[0]) {
				if isUIServicesRoute(r.URL.Path) {
					s.failUI(w, 403, errors.New("same-origin request required"))
				} else {
					fail(w, 403, errors.New("same-origin request required"))
				}
				return
			}
		}
	}
	// A profile transfer has its own single-use, peer-bound grant, issued only
	// after the source screen authenticates and approves this exact request.
	if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/settings-copy/transfer" {
		if ok, locked := s.authorized(w, r); locked {
			if isUIServicesRoute(r.URL.Path) {
				s.failUI(w, http.StatusTooManyRequests, errAuthLocked)
			} else {
				fail(w, http.StatusTooManyRequests, errAuthLocked)
			}
			return
		} else if !ok {
			if isUIServicesRoute(r.URL.Path) {
				s.failUI(w, 401, errors.New("console login required"))
			} else {
				fail(w, 401, errors.New("console login required"))
			}
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// effectiveAuthority compares the browser origin tuple, including the default port.
// Host is always the request authority, never a client-supplied forwarding header.
func effectiveAuthority(host, scheme string) string {
	u := &url.URL{Host: host}
	if u.Hostname() == "" || strings.HasSuffix(host, ":") {
		return ""
	}
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func (s *Server) matchesBrowserOrigin(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" || strings.Contains(origin, "#") || u.Opaque != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if peer, _, e := net.SplitHostPort(r.RemoteAddr); e == nil && net.ParseIP(peer).IsLoopback() {
		// The deck runs a TLS-terminating Quick/Named Tunnel and a *plain TCP*
		// Tailscale forward on the same local socket. A raw TCP client controls
		// every request header. Use our published authority and listener instead.
		trusted := func(raw string) bool {
			public, e := url.Parse(raw)
			return e == nil && public.Scheme == "https" && public.Host != "" &&
				effectiveAuthority(public.Host, "https") == effectiveAuthority(r.Host, "https")
		}
		if trusted(s.cfg.PublicURL) {
			scheme = "https"
		} else if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && addr.String() == ForwardAddr {
			if v, ok := tunnelManagers.Load(s); ok {
				m := v.(*TunnelManager)
				m.mu.Lock()
				// Unlike Quick Tunnels, named tunnels do not advertise the public
				// hostname here. Do not infer it from forwarding headers. Pin
				// --public-url for browser mutations through such a terminator.
				running := m.enabled && m.status == "running"
				quick := running && trusted(m.publicURL)
				named := running && m.token != ""
				m.mu.Unlock()
				if quick {
					scheme = "https"
				} else if named && (&url.URL{Host: r.Host}).Port() != strconv.Itoa(tailscaleWebPort) {
					return false
				}
			}
		}
	}
	want := effectiveAuthority(r.Host, scheme)
	return u.Scheme == scheme && want != "" && effectiveAuthority(u.Host, scheme) == want
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
func input(w http.ResponseWriter, r *http.Request, v any) bool {
	return inputBounded(w, r, v, 16<<10)
}

func inputBounded(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		var extra any
		if d.Decode(&extra) != io.EOF {
			err = errors.New("extra JSON")
		}
	}
	if err != nil {
		fail(w, 400, errors.New("invalid JSON request"))
		return false
	}
	return true
}

// consoleLoginPage is the console's first sight: the logo under its five stripes, and the code. fontFace stands where
// index puts the console's own @font-face line.
const consoleLoginPage = `<!doctype html><html lang="en" data-light="night"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover"><meta name="theme-color" content="#0b1519"><title>EngineX OS</title><link rel="icon" href="/icons/enginex?v=white1">
<script id="early">try{var m=localStorage.getItem('enginex-console-light');if(m)document.documentElement.setAttribute('data-light',m)}catch(e){}</script>
<style>
/*fontFace*/
:root{color-scheme:dark;--g:#0b1519;--tx:#fbf0cd;--dim:#b9c6bd;--f:#071013;--e:#6f8d92;--c0:#e2a42e;--c1:#efd58a;--c2:#ee8727;--c3:#e25c2c;--c4:#36a89d}
[data-light=day]{color-scheme:light;--g:#f6e9c3;--tx:#0f1a1e;--dim:#4c5b58;--f:#fff;--e:#7d8570;--c0:#e09c1f;--c1:#f7cd58;--c2:#ee8224;--c3:#e0582b;--c4:#2f9f95}
@media(prefers-color-scheme:light){[data-light=auto]{color-scheme:light;--g:#f6e9c3;--tx:#0f1a1e;--dim:#4c5b58;--f:#fff;--e:#7d8570;--c0:#e09c1f;--c1:#f7cd58;--c2:#ee8224;--c3:#e0582b;--c4:#2f9f95}}
*{box-sizing:border-box}[hidden]{display:none!important}body{margin:0;background:var(--g);color:var(--tx);font:16px/1.45 -apple-system,BlinkMacSystemFont,"SF Pro Text",Roboto,"Segoe UI","PingFang SC","PingFang TC","Noto Sans CJK SC","Microsoft YaHei",system-ui,sans-serif;-webkit-font-smoothing:antialiased}
main{max-width:440px;margin:auto;padding:0 0 32px;overflow:hidden}h1,label,button,#token{font-family:Unbounded,system-ui,sans-serif}
.arch{position:relative;width:390px;max-width:100%;max-width:min(100%,50vh);margin:0 auto 18px}.arch svg{display:block;width:100%;height:auto;overflow:visible;fill:none;stroke-width:20.6}
.arch img{position:absolute;left:31.3%;top:42%;width:37.4%;height:auto;border-radius:23%}h1{position:absolute;left:0;right:0;top:80.5%;margin:0;text-align:center;font-size:19px;font-size:min(19px,3.4vh);font-weight:720;letter-spacing:-.03em}
form,main>p{margin:0 20px 14px}label{display:block;font-size:21px;font-weight:720;line-height:1.2;letter-spacing:-.035em;margin:0 0 10px}
#token{display:block;width:100%;height:62px;padding:0 16px;border:2px solid var(--e);border-radius:14px;background:var(--f);color:var(--tx);font-size:23px;font-weight:720;letter-spacing:.02em}#token::placeholder{color:var(--dim);opacity:.75}#token:focus{outline:0;border-color:var(--c0);box-shadow:0 0 0 2px var(--c0)}
button{width:100%;min-height:54px;margin:12px 0 0;border:0;border-radius:16px 16px 34px 16px;background:var(--c0);color:#0f1a1e;font-size:16px;font-weight:720;letter-spacing:-.02em;cursor:pointer}button:focus-visible{outline:3px solid var(--tx);outline-offset:3px}button:disabled{opacity:.5}
#bootErrorLink{display:block;margin:-10px 20px 14px;padding:11px 0;color:var(--tx);font-weight:650;text-underline-offset:.2em}
#loginError,#bootFallback{background:var(--c2);color:#0f1a1e;font-weight:600;border-radius:16px 16px 38px 16px;padding:14px 18px}#loginError{margin:12px 0 0}#hint{color:var(--dim);font-size:15px}#other{background:none;color:var(--tx);border:2px solid var(--e)}
</style>
<main><div class="arch"><svg viewBox="0 0 390 432" aria-hidden="true"><path style="stroke:var(--c0)" d="M-13 432V230a208 208 0 0 1 416 0v202"/><path style="stroke:var(--c1)" d="M11.6 432V230a183.4 183.4 0 0 1 366.8 0v202"/><path style="stroke:var(--c2)" d="M36.2 432V230a158.8 158.8 0 0 1 317.6 0v202"/><path style="stroke:var(--c3)" d="M60.8 432V230a134.2 134.2 0 0 1 268.4 0v202"/><path style="stroke:var(--c4)" d="M85.4 432V230a109.6 109.6 0 0 1 219.2 0v202"/></svg><img src="/icons/enginex?v=white1" width="146" height="146" alt=""><h1>EngineX OS</h1></div>
<p id="bootFallback" role="status" hidden></p><a id="bootErrorLink" href="/boot-error" hidden></a><form id="login" method="post" action="/login"><label for="token" id="label">Console Access Code</label><input id="token" name="token" type="text" placeholder="XXXX-XXXX" autocomplete="off" autocapitalize="characters" spellcheck="false" required><p id="loginError" role="alert" hidden></p><button id="submit">Sign in</button><button id="other" type="button" hidden></button></form><p id="hint">The Console Access Code is shown on the deck screen under Settings → About.</p></main><script>const l=(navigator.language||'en').toLowerCase();const t=l.startsWith('zh')?(l.includes('hant')||/-(tw|hk|mo)/.test(l)?['控制台存取碼','登入','控制台存取碼顯示在碟機螢幕的「設定 → 關於」中。']:['控制台访问码','登录','控制台访问码显示在碟机屏幕的「设置 → 关于」中。']):l.startsWith('es')?['Código de acceso a la consola','Iniciar sesión','El código de acceso a la consola se muestra en la pantalla del deck en Ajustes → Acerca de.']:null;if(t){document.documentElement.lang=l;document.getElementById('label').textContent=t[0];document.getElementById('submit').textContent=t[1];document.getElementById('hint').textContent=t[2]}` + consoleLoginScript + bootLoginNoticeScript + `</script></html>`

// consoleFont is the @font-face line of the console page, so that the sign-in page shows the same letters without a
// second copy of them.
var consoleFont = sync.OnceValue(func() string {
	b, _ := assets.ReadFile("index.html")
	_, rest, found := strings.Cut(string(b), "@font-face{")
	line, _, _ := strings.Cut(rest, "\n")
	if !found {
		return ""
	}
	return "@font-face{" + line
})

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if ok, _ := s.authorized(w, r); !ok {
		s.noteSignIn(r)
		io.WriteString(w, s.signInPage())
		return
	}
	w.Header().Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(consolePacked())
		return
	}
	b, _ := assets.ReadFile("index.html")
	w.Write(b)
}

// noteSignIn says in the log why a browser is asked for the code, at most once a minute (discussion 554). A phone that was signed in may have
// lost its cookie (a private tab), or the unit does not know it any more; nobody could tell which.
func (s *Server) noteSignIn(r *http.Request) {
	if !s.minuteSince(&s.signInSaid) {
		return
	}
	why, by := "it sent no sign-in", "HTTP"
	if _, sent, _ := s.consoleCookie(r); sent {
		why = "this unit does not know its sign-in, or it has ended"
	}
	if overHTTPS(r) {
		by = "HTTPS"
	}
	log.Printf("console: a browser is asked for the code (%s): %s; %d signed in", by, why, s.consoles.count(s.cfg.StateDir))
}

// minuteSince reports whether last is a minute ago, and makes it now.
func (s *Server) minuteSince(last *time.Time) bool {
	now := time.Now()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	if !last.IsZero() && now.Sub(*last) < time.Minute {
		return false
	}
	*last = now
	return true
}

// signInPage is the sign-in page; with a PIN it asks for that first.
func (s *Server) signInPage() string {
	page := strings.Replace(consoleLoginPage, "/*fontFace*/", consoleFont(), 1)
	if set, rests := s.pin.state(s.cfg.StateDir); rests {
		page = strings.Replace(page, `data-light="night"`, `data-light="night" data-pin="rests"`, 1)
	} else if set {
		page = strings.Replace(page, `data-light="night"`, `data-light="night" data-pin="set"`, 1)
	}
	return page
}

// consolePacked is the console page packed, made when the first phone asks: a quarter of the bytes over a booth's Wi-Fi or the relay.
var consolePacked = sync.OnceValue(func() []byte { return packConsoleAsset("index.html") })

func packConsoleAsset(name string) []byte {
	b, _ := assets.ReadFile(name)
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	z.Write(b)
	z.Close()
	return out.Bytes()
}

// Only the two registered modules are visible, never the rest of the embedded FS.
// Lazy compression keeps clients that never open the console off this path.
func (s *Server) consoleScript(name string) http.HandlerFunc {
	packed := sync.OnceValue(func() []byte { return packConsoleAsset(name) })
	return func(w http.ResponseWriter, r *http.Request) {
		if ok, _ := s.authorized(w, r); !ok {
			http.Error(w, "console login required", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(packed())
			return
		}
		data, _ := assets.ReadFile(name)
		w.Write(data)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		fail(w, 400, errors.New("invalid login"))
		return
	}
	typed := r.Form.Get("token")
	if ok, locked := s.trySignIn(r, typed); !ok {
		if set, rests := s.pin.state(s.cfg.StateDir); set && rests && consolePINLike(strings.TrimSpace(typed)) {
			fail(w, http.StatusLocked, errConsolePINRests)
		} else if locked {
			fail(w, http.StatusTooManyRequests, errAuthLocked)
		} else {
			fail(w, 401, errors.New("invalid access code"))
		}
		return
	}
	if !s.setConsoleCookie(w, r) {
		fail(w, 500, errors.New("cannot start a console session"))
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
func (s *Server) makeProvider(name string, guest bool, user string) (providers.Provider, error) {
	if s.cfg.Factory != nil {
		return s.cfg.Factory(name, guest, user)
	}
	switch name {
	case providers.GoogleDrive, providers.OneDrive:
		return s.newCloud(name, guest)
	case "deezer":
		arl := ""
		if user == "" && !guest {
			owner := s.savedDeezerOwner()
			user, arl = owner.UserID, owner.ARL
		}
		return &providers.Deezer{BaseURL: s.cfg.DeezerURL, GatewayURL: s.cfg.DeezerGatewayURL, UserID: user, ARL: arl, HTTP: s.cfg.HTTP}, nil
	case "soundcloud":
		if guest {
			return s.soundCloud(&providers.SoundCloud{Auth: s.soundCloudAuth}), nil
		}
		return s.ownerSoundCloudProvider(), nil
	case "beatport":
		if guest {
			return &providers.Beatport{BaseURL: s.cfg.BeatportURL, HTTP: s.cfg.HTTP}, nil
		}
		return s.beatport, nil
	case "netease":
		n := &providers.Netease{BaseURL: s.cfg.NeteaseURL, HTTP: s.cfg.HTTP}
		if !guest {
			n.CookiePath = filepath.Join(s.cfg.StateDir, "netease-owner.json")
			if b, e := os.ReadFile(n.CookiePath); e == nil {
				var v struct {
					Cookie string
					UserID int64
				}
				if json.Unmarshal(b, &v) == nil {
					n.Cookie = v.Cookie
					n.UserID = v.UserID
				}
			}
		}
		return n, nil
	case "applemusic":
		if !guest {
			return s.appleMusic, nil
		}
		return &providers.AppleMusic{BaseURL: s.cfg.AppleMusicURL, WebURL: s.cfg.AppleMusicWebURL, HTTP: s.cfg.HTTP}, nil
	case "spotify":
		deviceID, err := providers.LoadSpotifyDeviceID(s.cfg.StateDir)
		if err != nil {
			return nil, err
		}
		p := &providers.Spotify{DeviceID: deviceID, ClientID: s.spotifyClientID(), HTTP: s.cfg.HTTP, BaseURL: s.cfg.SpotifyBaseURL, AccountsURL: s.cfg.SpotifyAccountsURL}
		if !guest {
			p.TokenPath = s.cfg.SpotifyTokenPath
			if s.cfg.StateDir != "" {
				p.LinksPath = filepath.Join(s.cfg.StateDir, "spotify-links.json")
				p.CredsPath = filepath.Join(s.cfg.StateDir, "spotify-librespot.json")
			}
			if p.TokenPath == "" && s.cfg.StateDir != "" {
				p.TokenPath = filepath.Join(s.cfg.StateDir, "spotify-token.json")
			}
			if p.TokenPath != "" {
				if err := p.LoadToken(); err != nil && !os.IsNotExist(err) {
					return nil, err
				}
				// Built-in device/desktop grants remain valid when an old custom app
				// ID is still saved. Other app changes still require a fresh login.
				if id := s.spotifyClientID(); p.ClientID != id && p.ClientID != providers.SpotifyBuiltinClientID {
					p.Token, p.ClientID = providers.Token{}, id
				}
			}
		}
		return p, nil
	}
	return nil, errors.New("unsupported provider")
}
func (s *Server) prune() {
	s.mu.Lock()
	now := time.Now()
	var closers []interface{ Close() }
	for id, v := range s.sessions {
		if v.Guest && now.After(v.expires) {
			if p, ok := v.p.(interface{ Close() }); ok {
				closers = append(closers, p)
			}
			delete(s.sessions, id)
		}
	}
	for k, v := range s.pending {
		if now.After(v.expires) {
			delete(s.pending, k)
		}
	}
	s.mu.Unlock()
	for _, p := range closers {
		p.Close()
	}
}
func (s *Server) session(r *http.Request) (*Session, error) {
	s.prune()
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[r.PathValue("id")]
	if v == nil {
		return nil, errors.New("session expired or missing")
	}
	return v, nil
}
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	s.prune()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, 0, len(s.sessions))
	for _, v := range s.sessions {
		out = append(out, *v)
	}
	respond(w, out)
}

var (
	uiEpochCounter  atomic.Uint64
	uiRevDefaultDir = defaultUIDir
)

func newUIEpoch() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("%x-%s", time.Now().UnixNano(), hex.EncodeToString(b[:]))
	}
	return fmt.Sprintf("%x-%x", time.Now().UnixNano(), uiEpochCounter.Add(1))
}

func isUIServicesRoute(path string) bool {
	return path == "/v1/enginex/ui" || path == "/api/ui" || path == "/v1/enginex/login"
}

func (s *Server) currentUIEpoch() string {
	s.uiEpochOnce.Do(func() {
		if s.uiEpoch == "" {
			s.uiEpoch = newUIEpoch()
		}
	})
	return s.uiEpoch
}

func (s *Server) uiRevPath() string {
	if s.cfg.UIDir != "" {
		return filepath.Join(s.cfg.UIDir, "ui.rev")
	}
	if s.cfg.StateDir != "" && !isDeckStateDir(s.cfg.StateDir) {
		return ""
	}
	return filepath.Join(uiRevDefaultDir, "ui.rev")
}

func (s *Server) persistUIRevLocked(rev int64) {
	path := s.uiRevPath()
	if path == "" || rev <= 0 {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".ui-rev-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.WriteString(strconv.FormatInt(rev, 10) + "\n"); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmpName, 0o644)
	}
	if err != nil {
		return
	}
	_ = os.Rename(tmpName, path)
}

func (s *Server) initUIRevLocked() {
	if s.uiRevInit.Load() {
		return
	}
	seed := int64(1)
	persisted := false
	if path := s.uiRevPath(); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			if n, perr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); perr == nil && n > 0 {
				seed = n + 1
				persisted = true
			}
		}
	}
	if cur := s.uiRev.Load(); cur < seed {
		s.uiRev.Store(seed)
	}
	if persisted {
		s.persistUIRevLocked(s.uiRev.Load())
	}
	s.uiRevInit.Store(true)
}

func (s *Server) initUIRev() {
	if s.uiRevInit.Load() {
		return
	}
	s.uiRevMu.Lock()
	s.initUIRevLocked()
	s.uiRevMu.Unlock()
}

func (s *Server) currentUIRev() int64 {
	if !s.uiRevInit.Load() {
		s.initUIRev()
	}
	if cur := s.uiRev.Load(); cur > 0 {
		return cur
	}
	s.uiRevMu.Lock()
	defer s.uiRevMu.Unlock()
	s.initUIRevLocked()
	if cur := s.uiRev.Load(); cur > 0 {
		return cur
	}
	s.uiRev.Store(1)
	return 1
}

func (s *Server) bumpUIRev() int64 {
	s.uiRevMu.Lock()
	defer s.uiRevMu.Unlock()
	s.initUIRevLocked()
	cur := s.uiRev.Load()
	next := cur + 1
	if cur <= 0 {
		next = 2
	}
	s.uiRev.Store(next)
	s.persistUIRevLocked(next)
	return next
}

// beginUIMutation brackets any mutation that changes state visible in uiStatus
// or login replies. Readers retry if a mutation overlaps snapshot collection.
func (s *Server) beginUIMutation() func(commit bool) {
	s.uiMutActive.Add(1)
	s.uiMutGen.Add(1)
	done := false
	return func(commit bool) {
		if done {
			return
		}
		done = true
		if commit {
			s.bumpUIRev()
		}
		s.uiMutGen.Add(1)
		s.uiMutActive.Add(-1)
	}
}

func uiLiveMembershipKey(sources, loggedIn []string) string {
	s := slices.Clone(sources)
	l := slices.Clone(loggedIn)
	slices.Sort(s)
	slices.Sort(l)
	return strings.Join(s, "\x1f") + "\x00" + strings.Join(l, "\x1f")
}

// reconcileUILiveMembership keeps live-discovered source/login membership (such as
// rekordbox peers from prolink.json) strictly ordered under uiRevMu. Steady-state
// unchanged polls do zero revision bump and zero ui.rev disk writes.
func (s *Server) reconcileUILiveMembership(rev int64, g1 uint64, sources, loggedIn []string) (int64, bool) {
	key := uiLiveMembershipKey(sources, loggedIn)
	s.uiRevMu.Lock()
	defer s.uiRevMu.Unlock()
	s.initUIRevLocked()
	if s.uiMutActive.Load() != 0 || s.uiMutGen.Load() != g1 || s.uiRev.Load() != rev {
		return 0, false
	}
	if !s.uiLiveInit {
		s.uiLiveInit = true
		s.uiLiveRev = rev
		s.uiLiveMembership = key
		return rev, true
	}
	if s.uiLiveMembership == key {
		s.uiLiveRev = rev
		return rev, true
	}
	if rev > s.uiLiveRev {
		s.uiLiveRev = rev
		s.uiLiveMembership = key
		return rev, true
	}
	next := rev + 1
	if rev <= 0 {
		next = 2
	}
	s.uiRev.Store(next)
	s.persistUIRevLocked(next)
	s.uiLiveRev = next
	s.uiLiveMembership = key
	return next, true
}

func (s *Server) readUISnapshotWithLive(collect func(epoch string) (sources, loggedIn []string, setRev func(int64))) {
	s.uiLiveMu.Lock()
	defer s.uiLiveMu.Unlock()
	epoch := s.currentUIEpoch()
	for spins := 0; ; spins++ {
		if s.uiMutActive.Load() != 0 {
			if spins < 8 {
				runtime.Gosched()
			} else {
				time.Sleep(time.Millisecond)
			}
			continue
		}
		g1 := s.uiMutGen.Load()
		if s.uiMutActive.Load() != 0 {
			continue
		}
		rev := s.currentUIRev()
		sources, loggedIn, setRev := collect(epoch)
		if s.uiMutActive.Load() != 0 || s.uiMutGen.Load() != g1 {
			if spins < 8 {
				runtime.Gosched()
			} else {
				time.Sleep(time.Millisecond)
			}
			continue
		}
		if finalRev, ok := s.reconcileUILiveMembership(rev, g1, sources, loggedIn); ok {
			setRev(finalRev)
			return
		}
		if spins < 8 {
			runtime.Gosched()
		} else {
			time.Sleep(time.Millisecond)
		}
	}
}

func (s *Server) readUISnapshot(collect func(rev int64, epoch string)) {
	epoch := s.currentUIEpoch()
	for spins := 0; ; spins++ {
		if s.uiMutActive.Load() != 0 {
			if spins < 8 {
				runtime.Gosched()
			} else {
				time.Sleep(time.Millisecond)
			}
			continue
		}
		g1 := s.uiMutGen.Load()
		if s.uiMutActive.Load() != 0 {
			continue
		}
		rev := s.currentUIRev()
		collect(rev, epoch)
		if s.uiMutActive.Load() == 0 && s.uiMutGen.Load() == g1 {
			return
		}
		if spins < 8 {
			runtime.Gosched()
		} else {
			time.Sleep(time.Millisecond)
		}
	}
}

func (s *Server) snapshotUIRevEpoch() (int64, string) {
	var rev int64
	var epoch string
	s.readUISnapshot(func(r int64, e string) {
		rev, epoch = r, e
	})
	return rev, epoch
}

func (s *Server) setUIRevHeaders(w http.ResponseWriter, rev int64, epoch string) {
	w.Header().Set("X-UI-Rev", strconv.FormatInt(rev, 10))
	if epoch != "" {
		w.Header().Set("X-UI-Epoch", epoch)
	}
}

func (s *Server) failUI(w http.ResponseWriter, status int, err error) {
	rev, epoch := s.snapshotUIRevEpoch()
	w.Header().Set("Content-Type", "application/json")
	s.setUIRevHeaders(w, rev, epoch)
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{
		"error": err.Error(),
		"rev":   rev,
		"epoch": epoch,
	})
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Provider string `json:"provider"`
		Guest    bool   `json:"guest"`
		UserID   string `json:"userId"`
	}
	if !input(w, r, &v) {
		return
	}
	if !slices.Contains(loginServices, v.Provider) {
		fail(w, 400, errors.New("unsupported provider"))
		return
	}
	s.prune()
	if !v.Guest && v.Provider == "applemusic" && s.appleMusic != nil && !s.appleMusic.Ready() && s.appleMusic.HelperConfig().URL != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		_ = s.appleMusic.HelperStatus(ctx)
		cancel()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sessions) >= 16 {
		fail(w, 429, errors.New("too many sessions"))
		return
	}
	if !v.Guest && s.cloudOwnerClosing[v.Provider] {
		fail(w, 503, errors.New("cloud: logout in progress"))
		return
	}
	if !v.Guest && v.Provider == "spotify" && s.spotifyOwnerClosing {
		fail(w, 503, errors.New("spotify: logout in progress"))
		return
	}
	// One owner per service prevents concurrent credential replacement; guests
	// are independent and cannot reuse the owner's cookie/token file.
	if !v.Guest {
		endMut := s.beginUIMutation()
		committed := false
		defer func() { endMut(committed) }()
		wasDeleted := s.ownerDeleted[v.Provider]
		delete(s.ownerDeleted, v.Provider)
		for _, old := range s.sessions {
			if !old.Guest && old.Provider == v.Provider {
				wasReady := old.Ready
				if ready(old.p) {
					old.Ready = true
				}
				if (old.Ready && !wasReady) || wasDeleted {
					committed = true
				}
				endMut(committed)
				respond(w, old)
				return
			}
		}
		p, err := s.makeProvider(v.Provider, v.Guest, v.UserID)
		if err != nil {
			if wasDeleted {
				committed = true
			}
			endMut(committed)
			fail(w, 400, err)
			return
		}
		session := &Session{ID: providers.RandomID(), Provider: v.Provider, Guest: v.Guest, p: p, tracks: map[string]providers.Track{}, expires: time.Now().Add(8 * time.Hour), Ready: v.Provider == "deezer"}
		if cp, ok := p.(*providers.Cloud); ok {
			session.Ready = cp.Ready()
		}
		if sp, ok := p.(*providers.Spotify); ok {
			session.Ready = ready(sp)
		}
		if np, ok := p.(*providers.Netease); ok {
			session.Ready = np.LoggedIn()
		}
		if bp, ok := p.(*providers.Beatport); ok {
			session.Ready = bp.Ready()
		}
		if am, ok := p.(*providers.AppleMusic); ok {
			session.Ready = am.Ready()
		}
		s.sessions[session.ID] = session
		if session.Ready || wasDeleted {
			committed = true
		}
		endMut(committed)
		respond(w, session)
		return
	}
	p, err := s.makeProvider(v.Provider, v.Guest, v.UserID)
	if err != nil {
		fail(w, 400, err)
		return
	}
	session := &Session{ID: providers.RandomID(), Provider: v.Provider, Guest: v.Guest, p: p, tracks: map[string]providers.Track{}, expires: time.Now().Add(8 * time.Hour), Ready: v.Provider == "deezer"}
	if cp, ok := p.(*providers.Cloud); ok {
		session.Ready = cp.Ready()
	}
	if sp, ok := p.(*providers.Spotify); ok {
		session.Ready = ready(sp)
	}
	if np, ok := p.(*providers.Netease); ok {
		session.Ready = np.LoggedIn()
	}
	if bp, ok := p.(*providers.Beatport); ok {
		session.Ready = bp.Ready()
	}
	if am, ok := p.(*providers.AppleMusic); ok {
		session.Ready = am.Ready()
	}
	s.sessions[session.ID] = session
	respond(w, session)
}
func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	id := r.PathValue("id")
	session := s.sessions[id]
	var endMut func(bool)
	if session != nil && !session.Guest {
		endMut = s.beginUIMutation()
		s.ownerDeleted[session.Provider] = true
		if isCloud(session.Provider) {
			if s.cloudOwnerClosing == nil {
				s.cloudOwnerClosing = make(map[string]bool)
			}
			s.cloudOwnerClosing[session.Provider] = true
			defer func() { s.mu.Lock(); delete(s.cloudOwnerClosing, session.Provider); s.mu.Unlock() }()
		}
		if session.Provider == "spotify" {
			s.spotifyOwnerClosing = true
		}
	}
	delete(s.sessions, id)
	for provider, flow := range s.logins {
		if flow.session == id {
			delete(s.logins, provider)
		}
	}
	for state, p := range s.pending {
		if p.session == id {
			delete(s.pending, state)
		}
	}
	s.mu.Unlock()
	if endMut != nil {
		defer endMut(true)
	}
	if session != nil && !session.Guest && session.Provider == "spotify" {
		defer func() { s.mu.Lock(); s.spotifyOwnerClosing = false; s.mu.Unlock() }()
	}
	if session != nil {
		if p, ok := session.p.(interface{ Logout() error }); ok && !session.Guest {
			if err := p.Logout(); err != nil {
				fail(w, 500, err)
				return
			}
		} else if p, ok := session.p.(interface{ Close() }); ok {
			p.Close()
		}
		if !session.Guest {
			if err := s.forgetOwner(session.Provider); err != nil {
				fail(w, 500, err)
				return
			}
		}
	}
	respond(w, map[string]bool{"ok": true})
}
func (s *Server) beginLogin(w http.ResponseWriter, r *http.Request) {
	v, err := s.session(r)
	if err != nil {
		fail(w, 404, err)
		return
	}
	switch p := v.p.(type) {
	case *providers.Cloud:
		s.cloudLogin(w, r, v, p)
	case *providers.Netease:
		q, e := p.BeginQR(r.Context())
		if e != nil {
			fail(w, 502, e)
			return
		}
		s.mu.Lock()
		v.qr = q
		s.mu.Unlock()
		respond(w, q)
	case *providers.Spotify:
		if p.ClientID == "" {
			fail(w, 400, errors.New("configure --spotify-client-id"))
			return
		}
		redirect := s.cfg.SpotifyRedirectURL
		if redirect == "" {
			redirect = strings.TrimRight(s.cfg.PublicURL, "/") + "/oauth/spotify/callback"
		}
		state := providers.RandomID()
		auth, verifier := p.BeginPKCE(state, redirect)
		s.prune()
		s.mu.Lock()
		for k, pending := range s.pending {
			if pending.session == v.ID {
				delete(s.pending, k)
			}
		}
		s.pending[state] = pending{v.ID, verifier, redirect, time.Now().Add(10 * time.Minute)}
		v.qr = providers.QRLogin{URL: auth}
		s.mu.Unlock()
		respond(w, map[string]string{"url": auth})
	default:
		fail(w, 400, errors.New("public Deezer playlists need no login"))
	}
}
func (s *Server) pollLogin(w http.ResponseWriter, r *http.Request) {
	v, err := s.session(r)
	if err != nil {
		fail(w, 404, err)
		return
	}
	if p, ok := v.p.(*providers.Cloud); ok {
		s.cloudPoll(w, r, v, p)
		return
	}
	p, ok := v.p.(*providers.Netease)
	if !ok {
		fail(w, 400, errors.New("use Spotify callback"))
		return
	}
	s.mu.Lock()
	key := v.qr.Key
	s.mu.Unlock()
	if key == "" {
		fail(w, 400, errors.New("start QR login first"))
		return
	}
	code, err := p.PollQR(r.Context(), key)
	if err != nil {
		fail(w, 502, err)
		return
	}
	endMut := s.beginUIMutation()
	s.mu.Lock()
	wasReady := v.Ready
	v.Ready = code == 803
	committed := !v.Guest && v.Ready && !wasReady
	s.mu.Unlock()
	endMut(committed)
	respond(w, map[string]int{"code": code})
}
func (s *Server) qr(w http.ResponseWriter, r *http.Request) {
	v, err := s.session(r)
	if err != nil {
		fail(w, 404, err)
		return
	}
	s.mu.Lock()
	text := v.qr.URL
	s.mu.Unlock()
	if text == "" {
		fail(w, 400, errors.New("start login first"))
		return
	}
	png, err := qrcode.Encode(text, qrcode.Medium, 320)
	if err != nil {
		fail(w, 400, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(png)
}
func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	s.prune()
	s.mu.Lock()
	p, ok := s.pending[state]
	delete(s.pending, state)
	v := s.sessions[p.session]
	s.mu.Unlock()
	if !ok || v == nil || r.URL.Query().Get("code") == "" {
		fail(w, 400, errors.New("invalid or expired OAuth state"))
		return
	}
	sp, ok := v.p.(*providers.Spotify)
	if !ok {
		fail(w, 400, errors.New("invalid login session"))
		return
	}
	if err := sp.CompletePKCE(r.Context(), r.URL.Query().Get("code"), p.verifier, p.redirect); err != nil {
		fail(w, 502, err)
		return
	}
	endMut := s.beginUIMutation()
	s.mu.Lock()
	v.Ready = true
	committed := !v.Guest
	s.mu.Unlock()
	endMut(committed)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, "<meta name=viewport content=width=device-width><p>Spotify 已登录，可以回到 EngineX OS 控制台浏览歌单。</p>")
}
func (s *Server) playlists(w http.ResponseWriter, r *http.Request) {
	v, err := s.session(r)
	if err != nil {
		fail(w, 404, err)
		return
	}
	p, err := v.p.Playlists(r.Context())
	if err != nil {
		fail(w, 502, err)
		return
	}
	lang := sync.OnceValue(s.tidal.uiLang)
	if own := r.URL.Query().Get("lang"); slices.Contains(uiLanguages, own) { // the page's
		lang = func() string { return own }
	}
	for i := range p {
		p[i].Title = listName(lang, v.Provider, p[i])
	}
	respond(w, p)
}
func (s *Server) tracks(w http.ResponseWriter, r *http.Request) {
	v, err := s.session(r)
	if err != nil {
		fail(w, 404, err)
		return
	}
	id := r.URL.Query().Get("playlist")
	if id == "" {
		fail(w, 400, errors.New("playlist ID required"))
		return
	}
	tracks, err := v.p.Tracks(r.Context(), id)
	if err != nil {
		fail(w, 502, err)
		return
	}
	if len(tracks) > 20000 {
		fail(w, 400, errors.New("playlist too large"))
		return
	}
	s.mu.Lock()
	if v.tracks == nil {
		v.tracks = make(map[string]providers.Track, len(tracks))
	}
	for _, t := range tracks {
		v.tracks[t.ID] = t
	}
	s.mu.Unlock()
	respond(w, tracks)
}
func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionID string `json:"sessionId"`
		TrackID   string `json:"trackId"`
	}
	if !input(w, r, &in) {
		return
	}
	s.prune()
	s.mu.Lock()
	v := s.sessions[in.SessionID]
	var t providers.Track
	guest := false
	if v != nil {
		t = v.tracks[in.TrackID]
		guest = v.Guest
	}
	s.mu.Unlock()
	if v == nil || t.ID == "" {
		fail(w, 400, errors.New("browse the track in an active session first"))
		return
	}
	if s.jobs == nil {
		fail(w, 503, errors.New("worker unavailable"))
		return
	}
	job, err := s.jobs.Submit(v.ID, t, guest)
	if err != nil {
		fail(w, 429, err)
		return
	}
	respond(w, job)
}
func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		respond(w, []Job{})
		return
	}
	respond(w, map[string]any{"jobs": s.jobs.List(), "resourceGuard": s.jobs.p.Guard.LastReport()})
}
func (s *Server) waveform(w http.ResponseWriter, r *http.Request) {
	if s.jobs == nil {
		http.NotFound(w, r)
		return
	}
	res := s.jobs.Result(r.PathValue("id"))
	if res == nil {
		http.NotFound(w, r)
		return
	}
	respond(w, map[string]any{"analysis": res, "rgb": res.Waveform, "overview": res.Overview})
}

// ShutdownContext supplies a finite deadline for graceful HTTP shutdown.
func ShutdownContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// The sign-in form posts with fetch, so a refused code shows a short message in the page's language instead of
// the API's JSON (#344). /login itself still answers JSON (401 wrong code, 429 too many tries, 5xx deck busy) for
// other clients; a failed request means the deck cannot be reached. Order: en, zh-Hans, zh-Hant, es.
//
// First it asks whether this browser is signed in already. A browser (Safari on an iPhone always) keeps the cookie back for a page that is opened from a QR code,
// a message or another app, because it is SameSite=Strict, but sends it with what the page itself asks and opens: whoever was signed in had to type the code at
// every scan (discussion 554). The console takes the note away again (index.html). If it is still there, the browser kept the cookie back here too: the form
// shows, and nothing goes round in circles.
const consoleLoginScript = `
fetch('/api/signin?page',{cache:'no-store'}).then(function(r){let been;try{been=sessionStorage.getItem('signedIn');if(been)sessionStorage.removeItem('signedIn');else if(r.ok)sessionStorage.setItem('signedIn','1')}catch(e){return}
if(r.ok&&!been)location.replace('/')}).catch(function(){});
const loginPin=(document.documentElement.dataset||{}).pin;
const loginLang=l.startsWith('zh')?(l.includes('hant')||/-(tw|hk|mo)/.test(l)?2:1):l.startsWith('es')?3:0;
const loginErrors={
wrong:['That access code is not right. Check the code on the deck under Settings → About and try again.','访问码不正确。请在碟机的「设置 → 关于」中核对后重试。','存取碼不正確。請在碟機的「設定 → 關於」中核對後重試。','El código de acceso no es correcto. Compruébalo en el deck en Ajustes → Acerca de y vuelve a intentarlo.'],
locked:['Too many wrong codes. Wait a minute, then try again.','错误次数过多，请等一分钟后再试。','錯誤次數過多，請等一分鐘後再試。','Demasiados códigos incorrectos. Espera un minuto y vuelve a intentarlo.'],
busy:['The deck is busy or cannot be reached. Check that it is on and connected, then try again.','碟机正忙或无法连接。请确认碟机已开机并已联网，然后重试。','碟機忙碌中或無法連線。請確認碟機已開機並已連上網路，然後重試。','El deck está ocupado o no responde. Comprueba que está encendido y conectado, y vuelve a intentarlo.'],
failed:['Sign-in failed. Reload the page and try again.','登录失败，请刷新页面后重试。','登入失敗，請重新整理頁面後再試。','No se pudo iniciar sesión. Recarga la página y vuelve a intentarlo.'],
pin:['That PIN is not right. Try again, or use the access code on the deck screen.','PIN 不正确。请重试，或改用碟机屏幕上的访问码。','PIN 不正確。請重試，或改用碟機螢幕上的存取碼。','El PIN no es correcto. Inténtalo de nuevo o usa el código de acceso de la pantalla del deck.'],
rests:['Your PIN rests after ten wrong tries. Sign in with the access code once, then it works again.','PIN 连续输错十次，已暂停使用。请先用访问码登录一次，之后即可继续使用 PIN。','PIN 連續輸錯十次，已暫停使用。請先用存取碼登入一次，之後即可繼續使用 PIN。','Tu PIN está en pausa tras diez intentos fallidos. Entra una vez con el código de acceso y volverá a funcionar.']};
const loginWords={pin:['Your PIN','您的 PIN','您的 PIN','Tu PIN'],code:['Console Access Code','控制台访问码','控制台存取碼','Código de acceso a la consola'],
useCode:['Use the access code','使用访问码','使用存取碼','Usar el código de acceso'],usePin:['Use your PIN','使用 PIN','使用 PIN','Usar tu PIN']};
let byPin=false;
function askFor(pin){byPin=pin;const e=document.getElementById('token'),o=document.getElementById('other');e.value='';e.type=pin?'password':'text';e.inputMode=pin?'numeric':'text';e.placeholder=pin?'':'XXXX-XXXX';document.getElementById('label').textContent=loginWords[pin?'pin':'code'][loginLang];o.textContent=loginWords[pin?'useCode':'usePin'][loginLang];document.getElementById('hint').hidden=pin}
if(loginPin==='set'){const o=document.getElementById('other');o.hidden=false;o.addEventListener('click',function(){document.getElementById('loginError').hidden=true;askFor(!byPin);document.getElementById('token').focus()});askFor(true)}else if(loginPin==='rests')showLoginError('rests');
function showLoginError(kind){const e=document.getElementById('loginError');e.textContent=loginErrors[kind][loginLang];e.hidden=false}
document.getElementById('login').addEventListener('submit',async function(ev){ev.preventDefault();const button=document.getElementById('submit');button.disabled=true;document.getElementById('loginError').hidden=true;
try{const r=await fetch('/login',{method:'POST',body:new URLSearchParams({token:document.getElementById('token').value}),redirect:'manual',cache:'no-store'});
if(r.type==='opaqueredirect'||r.ok){location.replace('/');return}
showLoginError(r.status===401?byPin?'pin':'wrong':r.status===423?'rests':r.status===429?'locked':r.status>=500?'busy':'failed');if(r.status===423&&byPin)askFor(false)}catch(e){showLoginError('busy')}finally{button.disabled=false}});
`

// Public notice uses only the fixed booleans from /boot-status.
const bootLoginNoticeScript = `
const bootNotices=[
['EngineX fell back to stock Engine. A boot report was saved to your USB drive.','EngineX 已回退至原厂 Engine，启动报告已保存到 U 盘。','EngineX 已退回原廠 Engine，啟動報告已儲存至隨身碟。','EngineX ha vuelto al Engine original. Se ha guardado un informe de arranque en tu unidad USB.'],
['EngineX fell back to stock Engine. A boot report was saved locally; a writable USB/SD drive is unavailable. Insert one to export the report.','EngineX 已回退至原厂 Engine。启动报告已保存在本机；当前没有可写的 U 盘或 SD 卡，插入后将自动导出。','EngineX 已退回原廠 Engine。啟動報告已儲存在本機；目前沒有可寫入的隨身碟或 SD 卡，插入後將自動匯出。','EngineX ha vuelto al Engine original. El informe de arranque se ha guardado en el deck; no hay ninguna unidad USB/SD con escritura. Inserta una para exportarlo.'],
['EngineX fell back to stock Engine. The boot report is currently unavailable.','EngineX 已回退至原厂 Engine，启动报告暂不可用。','EngineX 已退回原廠 Engine，啟動報告暫時無法使用。','EngineX ha vuelto al Engine original. El informe de arranque no está disponible ahora mismo.']];
const bootNoCodeHints=['No access code is needed to collect the report from your USB/SD drive.','从 U 盘或 SD 卡拷取报告无需访问码。','從隨身碟或 SD 卡取得報告不需存取碼。','No hace falta código de acceso para recoger el informe de tu unidad USB/SD.'];
const bootErrorLabels=['Startup details','查看启动异常','查看啟動異常','Detalles del arranque'];
const bootNormalHint=document.getElementById('hint').textContent;
async function showBootNotice(){try{const r=await fetch('/boot-status',{cache:'no-store'});if(!r.ok)return;const v=await r.json();const e=document.getElementById('bootFallback'),link=document.getElementById('bootErrorLink');e.hidden=link.hidden=v.fallback!==true;const i=l.startsWith('zh')?(l.includes('hant')||/-(tw|hk|mo)/.test(l)?2:1):l.startsWith('es')?3:0;link.textContent=bootErrorLabels[i];e.textContent=bootNotices[v.driveAvailable?0:v.reportSaved?1:2][i];document.getElementById('hint').textContent=v.fallback?bootNoCodeHints[i]:bootNormalHint}catch{}}
showBootNotice();setInterval(showBootNotice,5000);
`
