package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

const maxJobResults = 10

const (
	// Streaming BeatGridX + waveform analysis runs in O(1) PCM memory (~15-35 MB RSS),
	// so multi-hour DJ sets and all containers (.mp4/.m4a/.aac/.alac/.flac/.mp3/.wav/.aiff/.ogg)
	// are analyzed directly; only pathological >6-hour streams are skipped.
	maxAnalysedMS = 6 * 60 * 60 * 1000
	maxJobFiles   = 500
)

func tooLongToAnalyse(t providers.Track, _ string) bool {
	return t.DurationMS > maxAnalysedMS
}

// Stores' editions of one recording differ by their fades.
const maxDurationGapMS = 15000

type Importer interface {
	Import(context.Context, analyzer.Import) (int64, error)
}
type Job struct {
	ID        string          `json:"id"`
	SessionID string          `json:"sessionId"`
	Track     providers.Track `json:"track"`
	Playlist  string          `json:"playlist"`
	State     string          `json:"state"`
	Progress  float64         `json:"progress"`
	Quality   string          `json:"quality,omitempty"`
	Error     string          `json:"error,omitempty"`
	TrackID   int64           `json:"trackId,omitempty"`
	Waveform  bool            `json:"waveform,omitempty"` // Result has one: BeatGridX analyzed the file

	// Set when the TIDAL gateway already downloaded the file for playback.
	matched providers.Track
	dl      *deemixclient.Download
	// nasGen is the NAS generation the track was listed at: a NAS job of an older
	// one imports nothing and absorbs no newer job (#335).
	nasGen uint64
}
type Pipeline struct {
	Guard   *resourceguard.Guard
	Catalog deemixclient.Catalog
	Deemix  *deemixclient.Client
	Library Importer
	Timeout time.Duration
}
type Jobs struct {
	p           Pipeline
	ctx         context.Context
	cancel      context.CancelFunc
	queue       chan string
	done        chan struct{}
	mu          sync.Mutex
	items       map[string]Job
	order       []string
	results     map[string]*analyzer.Result
	resultOrder []string
	files       map[string]fetched
	fetches     map[string]*downloadFlight
	fetchWG     sync.WaitGroup // background fetchAt downloads; Close waits for them
	closed      bool
	// sources maps trackKey to the file name it was saved as, kept on disk so a
	// restart finds a Spotify/TIDAL track's Deezer file without asking Deezer.
	sources map[string]string

	// Playlists each streamed track was queued for, so a guest playing a
	// track the owner already downloaded still gets it in the guest playlist.
	queued map[string]bool
	// nasGen counts NAS server, share or root changes: a NAS track listed before
	// one is neither played nor filed (#335).
	nasGen atomic.Uint64
	// importMu is held across a NAS job's last generation check and its library
	// import; the reset takes it too, so no import of the old NAS ends after it.
	importMu sync.Mutex
	// nasRoot is the current NAS root (nasRootID), under mu: the index file records
	// it, and NAS entries the file holds for another root are not used (#335).
	nasRoot string
	// nasUnknown, under mu: the NAS root is not known in this run (nas.json could not
	// be read at start-up). The index keeps the root it was filed under, and none of
	// its NAS entries is used until a NAS reset sets the root (WebDAV round 4).
	nasUnknown bool
	// pause is nil except in tests that order two loads of one track.
	pause func(point string)

	// netease returns the NetEase login a session may fetch audio with, or nil.
	cloud       func(session, kind string, guest bool) *providers.Cloud
	cloudActive func(providers.Track) bool
	// aiBeatgrid reports the analyzer choice, analysis_engine=beatgridx (pkg/beatgrid replaces the analyzer's grid).
	aiBeatgrid func() bool
	netease    func(session string, guest bool) *providers.Netease
	// neteaseDirect reports whether NetEase tracks skip Deemix; nil tries Deemix first.
	neteaseDirect func() bool
	// deezerReady reports whether a Deezer ARL is saved; nil skips the hint.
	deezerReady   func() bool
	spotifySource func() string
	soundcloud    func() *providers.SoundCloud
	beatport      func() *providers.Beatport
	spotify       func() *providers.Spotify
	applemusic    func() *providers.AppleMusic
	tidal         *tidalGateway // the deck's own TIDAL login (stems_tidal.go)
	selfHosted    func() *providers.SelfHostedProvider
	server        func(k serverKind, id string) *providers.SelfHostedProvider // a server a row names
	peerServer    func(ctx context.Context, provider, trackID, destDir string) (string, error)
	peerAlive     func(t providers.Track) bool
	onFetched     func(t providers.Track, path string)
	bpm           *providers.BPMStore
}
type fetched struct {
	matched providers.Track
	dl      *deemixclient.Download
}

type downloadFlight struct {
	done  chan struct{}
	path  string
	err   error
	first chan struct{} // closed when a deck waits for the track; nil: it is not in the downloader's row
	once  sync.Once
	// A download that only players on the link wanted (openFetch) ends when they let go of it. Under Jobs.mu.
	shared  bool // somebody else waits for it too
	dropped bool // it was ended that way, and says nothing about the song
	// The file it is written to and how long it will be, as soon as that is known, and who wants to know. Under Jobs.mu.
	file string
	size int64
	tell []func(path string, size int64)
	// played: a deck plays the song already (play_along.go). Under Jobs.mu.
	played []func() bool
}

// isPlayed: the line gets more time to come back (providers.WithLinePatienceWhile).
func (j *Jobs) isPlayed(f *downloadFlight) bool {
	j.mu.Lock()
	played := slices.Clone(f.played)
	j.mu.Unlock()
	return slices.ContainsFunc(played, func(p func() bool) bool { return p() })
}

func (f *downloadFlight) raise() {
	if f.first != nil {
		f.once.Do(func() { close(f.first) })
	}
}

// comes is what a download says of its file (providers.Incoming), for all players that read it along, whoever began it.
func (j *Jobs) comes(f *downloadFlight, path string, size int64) {
	j.mu.Lock()
	f.file, f.size = path, size
	tell := slices.Clone(f.tell)
	j.mu.Unlock()
	for _, say := range tell {
		say(path, size)
	}
}

type flightKey struct{}

// readAlong lets the download in ctx be read along. Only the sources that hand out plain files (openSource) call it.
func (j *Jobs) readAlong(ctx context.Context) context.Context {
	f, _ := ctx.Value(flightKey{}).(*downloadFlight)
	if f == nil {
		return ctx
	}
	return providers.WithIncoming(ctx, func(path string, size int64) { j.comes(f, path, size) })
}

type comingKey struct{}

type comingTold struct {
	tell   func(path string, size int64)
	played func() bool
}

// withComing has tell hear of the file that a fetch writes, like openFetch, but the fetch is one of our own decks': it takes every source
// that a deck has, and goes on when the one who began it does not wait any more. played says whether a deck has the song already.
func withComing(ctx context.Context, tell func(path string, size int64), played func() bool) context.Context {
	return context.WithValue(ctx, comingKey{}, comingTold{tell, played})
}

type forDeckKey struct{}

// forDeck marks a request behind which a deck waits: its download goes before those of the Stems and the offline library.
func forDeck(ctx context.Context) context.Context { return context.WithValue(ctx, forDeckKey{}, true) }

var coverEmbedTimeout = 8 * time.Second

func NewJobs(p Pipeline) *Jobs {
	if p.Guard == nil {
		p.Guard = resourceguard.New(resourceguard.DefaultConfig())
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &Jobs{p: p, ctx: ctx, cancel: cancel, queue: make(chan string, 16), done: make(chan struct{}), items: make(map[string]Job), results: make(map[string]*analyzer.Result), files: make(map[string]fetched), fetches: make(map[string]*downloadFlight), queued: make(map[string]bool)}
	go j.worker()
	return j
}
func (j *Jobs) Close() {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	j.cancel()
	<-j.done
	j.fetchWG.Wait()
}
func (j *Jobs) timeout() time.Duration {
	if j.p.Timeout > 0 {
		return j.p.Timeout
	}
	return 30 * time.Minute
}
func trackKey(t providers.Track) string { return t.Provider + ":" + t.ID }

// File returns a finished download of t that is still on disk, including one
// saved before a restart.
func (j *Jobs) File(t providers.Track) string {
	return j.FileAt(t, j.NASGen())
}

// FileAt is File for a track listed at NAS generation gen: a NAS track gets
// nothing once the NAS changed since. The check and the lookup are one step
// under j.mu, which the reset takes (#335).
func (j *Jobs) FileAt(t providers.Track, gen uint64) string {
	if isCloud(t.Provider) && (j.cloudActive == nil || !j.cloudActive(t)) {
		return ""
	}
	if j.peerAlive != nil && !j.peerAlive(t) {
		return ""
	}
	key := trackKey(t)
	j.mu.Lock()
	if isNASKey(key) && gen != j.nasGen.Load() {
		j.mu.Unlock()
		return ""
	}
	path := ""
	if isNASKey(key) && j.nasUnknown {
		j.mu.Unlock()
		return ""
	}
	if f, ok := j.files[key]; ok {
		path = f.dl.Path
	} else if name := j.loadSources()[key]; name != "" && j.p.Deemix != nil {
		j.mu.Unlock()
		if !j.reusable(t, name) {
			return ""
		}
		var dl *deemixclient.Download
		if isCloud(t.Provider) {
			p := filepath.Join(j.p.Deemix.DownloadDir, name)
			if f, _, e := providers.OpenCloudAudio(j.p.Deemix.DownloadDir, name); e == nil {
				f.Close()
				dl, _ = j.cloudDownload(p)
			}
		} else if strings.HasPrefix(name, "nas-") { // a NAS or peer-deck download
			// Cached accepts any extension. Validate the saved server answer before
			// putting it back into the in-memory file map.
			p := filepath.Join(j.p.Deemix.DownloadDir, filepath.Base(name))
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
				dl, _ = j.finishDownloadedTrack(p)
			}
		} else {
			dl = j.p.Deemix.Cached(strings.TrimSuffix(name, filepath.Ext(name)))
		}
		if dl == nil {
			return ""
		}
		// Recently used: Trim evicts by modification time.
		now := time.Now()
		os.Chtimes(dl.Path, now, now)
		if !j.putFileIfGen(key, fetched{t, dl}, gen) {
			return ""
		}
		return dl.Path
	} else if j.p.Deemix != nil {
		// A finished provider file may predate the source index (or have been
		// downloaded via Deemix directly). Discover it before knownCodec/Fetch
		// would enter acquisition and synchronously fetch/embed artwork again.
		c := j.p.Deemix
		j.mu.Unlock()
		name := ""
		switch t.Provider {
		case "deezer":
			// Match Download's positive numeric-ID rule without interpreting
			// another provider's numeric ID as a Deezer ID.
			if id, err := strconv.ParseUint(t.ID, 10, 64); err == nil && id > 0 {
				name = t.ID
			}
		case "spotify", "beatport", "netease", "applemusic", officialProvider:
			name = t.Provider + "-" + t.ID
		}
		if name == "" || t.ID == "" || filepath.Base(name) != name || strings.ContainsAny(name, `/\\`) {
			return ""
		}
		if dl := c.Cached(name); dl != nil {
			// Beatport may upgrade an earlier lossy file.
			// Leave that decision to acquisition.
			if t.Provider == "beatport" && c.Lossless() && !dl.Quality.Lossless {
				return ""
			}
			now := time.Now()
			os.Chtimes(dl.Path, now, now)
			j.putFile(key, fetched{t, dl})
			return dl.Path
		}
		return ""
	}
	j.mu.Unlock()
	if st, err := os.Stat(path); path == "" || err != nil || !st.Mode().IsRegular() || !j.reusable(t, path) {
		return ""
	}
	return path
}

// reusable tells whether an earlier file may stand in for t. Every service keeps
// its own names, except that Deezer and NetEase in Deemix mode share the Deezer
// download (<Deezer ID>.flac). Matched Spotify and SoundCloud downloads keep
// their requesting provider prefix, as do Apple Music and Beatport files.
func (j *Jobs) reusable(t providers.Track, path string) bool {
	base := filepath.Base(path)
	if isCloud(t.Provider) {
		if base != providers.CloudCacheName(t.Provider, t.ID)+filepath.Ext(t.ID) || j.p.Deemix == nil {
			return false
		}
		f, _, e := providers.OpenCloudAudio(j.p.Deemix.DownloadDir, base)
		if e != nil {
			return false
		}
		f.Close()
		return true
	}
	switch t.Provider {
	case "spotify":
		return strings.HasPrefix(base, "spotify-")
	case "beatport", "soundcloud", "applemusic", officialProvider:
		return strings.HasPrefix(base, t.Provider+"-")
	case "netease":
		j.mu.Lock()
		direct := j.neteaseDirect
		j.mu.Unlock()
		return direct == nil || !direct() || strings.HasPrefix(base, "netease-")
	}
	return true
}

// dropUnusable forgets an in-memory download that t may no longer reuse.
func (j *Jobs) dropUnusable(t providers.Track) {
	key := trackKey(t)
	j.mu.Lock()
	f, ok := j.files[key]
	j.mu.Unlock()
	if ok && !j.reusable(t, f.dl.Path) {
		j.mu.Lock()
		if j.files[key].dl == f.dl {
			delete(j.files, key)
		}
		j.mu.Unlock()
	}
}

const sourcesFile = ".sources.json"

// sourcesRootKey holds the NAS root in the index file; without a ":" it is
// never a track key.
const sourcesRootKey = "nasRoot"

// loadSources reads the saved index once; j.mu must be held.
func (j *Jobs) loadSources() map[string]string {
	if j.sources == nil {
		j.sources = map[string]string{}
		if j.p.Deemix != nil {
			if b, err := os.ReadFile(filepath.Join(j.p.Deemix.DownloadDir, sourcesFile)); err == nil {
				json.Unmarshal(b, &j.sources)
			}
			// NAS entries of an index filed for another root, or written before the root was
			// recorded, are not used (#335; maintainer, 2026-11-27: browse the NAS again once). A Jobs without
			// a server knows no root and keeps a tagged index as it is.
			if root := j.sources[sourcesRootKey]; root == "" || (j.nasRoot != "" && root != j.nasRoot) {
				for k := range j.sources {
					if isNASKey(k) {
						delete(j.sources, k)
					}
				}
			}
			delete(j.sources, sourcesRootKey)
		}
	}
	return j.sources
}

// saveSource records key's file and drops entries whose file was evicted; j.mu
// must be held. A lost index only costs one catalog lookup per track.
func (j *Jobs) saveSource(key, path string) {
	dir := j.p.Deemix.DownloadDir
	sources := j.loadSources()
	if sources[key] == filepath.Base(path) {
		return
	}
	// Only files directly in the download directory (paths may be symlink-resolved).
	if a, err := os.Stat(path); err != nil {
		return
	} else if b, err := os.Stat(filepath.Join(dir, filepath.Base(path))); err != nil || !os.SameFile(a, b) {
		return
	}
	sources[key] = filepath.Base(path)
	for k, name := range sources {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			delete(sources, k)
		}
	}
	j.writeSources()
}

// writeSources stores the source index owner-only and atomically; j.mu must be held.
func (j *Jobs) writeSources() {
	out := map[string]string{sourcesRootKey: j.nasRoot}
	for k, v := range j.sources {
		out[k] = v
	}
	if err := saveState(filepath.Join(j.p.Deemix.DownloadDir, sourcesFile), out); err != nil {
		log.Printf("webui: source index not saved (%T)", err)
	}
}

// forgetCachedPath drops in-memory and .sources.json references to a removed cached file.
func (j *Jobs) forgetCachedPath(path string) {
	if j == nil || path == "" {
		return
	}
	base := filepath.Base(path)
	j.mu.Lock()
	defer j.mu.Unlock()
	for k, f := range j.files {
		if f.dl != nil && (f.dl.Path == path || filepath.Base(f.dl.Path) == base) {
			delete(j.files, k)
		}
	}
	if j.p.Deemix != nil {
		sources := j.loadSources()
		changed := false
		for k, name := range sources {
			if name == base || filepath.Base(name) == base {
				delete(sources, k)
				changed = true
			}
		}
		if changed {
			j.writeSources()
		}
	}
}

var errNASChanged = errors.New("the NAS changed since this track was listed")

// nasMoved reports whether v is a NAS job and the NAS changed since its track was listed.
func (j *Jobs) nasMoved(v Job) bool {
	return isNASKey(trackKey(v.Track)) && v.nasGen != j.nasGen.Load()
}

// NASGen is the NAS generation; it changes when the NAS server, share or root does.
func (j *Jobs) NASGen() uint64 {
	if j == nil {
		return 0
	}
	return j.nasGen.Load()
}

func isNASKey(key string) bool {
	p, id, ok := strings.Cut(key, ":")
	return ok && isNASTrack(p, id)
}

// resetNAS forgets every NAS download, queue mark and index entry after the NAS
// server, share or root changed: the same track ID may name another file now.
//
// also runs under the same locks right after the bump (the Stems reset), so the
// generation and the state it guards change in one step.
func (j *Jobs) resetNAS(root string, also func()) {
	if j == nil {
		if also != nil {
			also()
		}
		return
	}
	j.importMu.Lock() // waits for an import running now; later ones see the new generation
	defer j.importMu.Unlock()
	j.mu.Lock()
	defer j.mu.Unlock()
	j.nasGen.Add(1)
	j.nasRoot, j.nasUnknown = root, false
	if j.pause != nil {
		j.pause("reset-bumped")
	}
	if also != nil {
		also()
	}
	for k := range j.files {
		if isNASKey(k) {
			delete(j.files, k)
		}
	}
	for k := range j.queued {
		if _, tk, _ := strings.Cut(k, "\x00"); isNASKey(tk) {
			delete(j.queued, k)
		}
	}
	if j.p.Deemix == nil {
		return
	}
	changed := false
	for k := range j.loadSources() {
		if isNASKey(k) {
			delete(j.sources, k)
			changed = true
		}
	}
	if changed {
		j.writeSources()
	}
}

// dropServers forgets the downloads of the WebDAV and NAS servers in gone
// (removed, or moved to another address): their files, queue marks and index
// entries. Their cache files stay until the cache trims them; nothing finds them
// under that server again, and a server added again has a new identity, so work
// still running for the old one cannot hand its audio to the new one (#335).
func (j *Jobs) dropServers(gone map[string]bool) {
	if j == nil {
		return
	}
	dropped := func(key string) bool {
		provider, id, _ := strings.Cut(key, ":")
		_, isServer := kindOfProvider(provider)
		server, _, ok := splitServerID(id)
		return isServer && ok && gone[server]
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for k := range j.files {
		if dropped(k) {
			delete(j.files, k)
		}
	}
	for k := range j.queued {
		if _, tk, _ := strings.Cut(k, "\x00"); dropped(tk) {
			delete(j.queued, k)
		}
	}
	if j.p.Deemix == nil {
		return
	}
	changed := false
	for k := range j.loadSources() {
		if dropped(k) {
			delete(j.sources, k)
			changed = true
		}
	}
	if changed {
		j.writeSources()
	}
}

// keepNASAsSavedLocked is the start-up of a run whose NAS root is not known (nas.json
// could not be read, or names no server in the slot); j.mu must be held. The index
// keeps the root it was filed under, so its NAS entries stay on disk for the next
// start, and none of them is used in this run (FileAt) until adoptNAS.
func (j *Jobs) keepNASAsSavedLocked() {
	j.nasUnknown = true
	j.nasRoot = ""
	if j.p.Deemix == nil {
		return
	}
	if b, err := readState(filepath.Join(j.p.Deemix.DownloadDir, sourcesFile)); err == nil {
		var saved map[string]string
		if json.Unmarshal(b, &saved) == nil {
			j.nasRoot = saved[sourcesRootKey]
		}
	}
}

// adoptNAS ends a run whose NAS root was not known (keepNASAsSavedLocked) once the
// root is read: the index's NAS entries stay when it was filed under root, as at a
// start-up with that root, and go otherwise. No NAS work ran while the root was not
// known, so the generation stays.
func (j *Jobs) adoptNAS(root string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	same := j.nasRoot == root
	j.nasRoot, j.nasUnknown = root, false
	if same || j.p.Deemix == nil {
		return
	}
	changed := false
	for k := range j.loadSources() {
		if isNASKey(k) {
			delete(j.sources, k)
			changed = true
		}
	}
	if changed {
		j.writeSources()
	}
}

// Fetch downloads t for immediate playback and queues CPU3 analysis and import
// of the same file. Playback never waits for analysis. Concurrent requests for
// one track share a download; it continues if the waiting caller gives up.
func (j *Jobs) Fetch(wait context.Context, session string, t providers.Track, guest bool) (string, error) {
	return j.FetchAt(wait, session, t, guest, j.NASGen())
}

// FetchAt is Fetch for a track listed at NAS generation gen: once the NAS server,
// share or root changed since, a NAS track is neither played nor filed (#335).
func (j *Jobs) FetchAt(wait context.Context, session string, t providers.Track, guest bool, gen uint64) (string, error) {
	return j.fetchAt(wait, session, t, guest, gen, false, nil)
}

// FetchNoImport downloads t into the local stream cache without queueing
// Engine library import/SQLite writes (#49).
func (j *Jobs) FetchNoImport(wait context.Context, t providers.Track) (string, error) {
	return j.fetchAt(wait, "", t, false, j.NASGen(), true, nil)
}

// openFetch is a download for a player on the link: only from the source the track is listed at, and only when that hands out plain files.
// coming hears of the file while it comes in (providers.WithIncoming).
type openFetch struct {
	coming func(path string, size int64)
}

var errNotOpen = errors.New("this source hands out no plain files")

// openSource reports that a service hands out plain files of the DJ's own account or server. The others are copy protected, or play what
// another service has: a player on the link is not offered their songs before they are on the unit.
func openSource(provider string) bool {
	switch provider {
	case "soundcloud", "netease", "webdav", "subsonic", "plex", "smb":
		return true
	}
	return false
}

// FetchOpen is FetchNoImport for a player on the link that takes a song which is not on the unit. Unlike the others it does not go on when wait
// ends, unless a deck of ours wants the song too.
func (j *Jobs) FetchOpen(wait context.Context, session string, t providers.Track, gen uint64, coming func(path string, size int64)) (string, error) {
	if !openSource(t.Provider) || t.PreviewOnly {
		return "", errNotOpen
	}
	return j.fetchAt(wait, session, t, false, gen, true, &openFetch{coming})
}

// RaiseOpen puts a song that FetchOpen fetches before the downloads of the Stems and the offline library: a player takes it now.
func (j *Jobs) RaiseOpen(t providers.Track) {
	j.mu.Lock()
	f := j.fetches[trackKey(t)]
	j.mu.Unlock()
	if f != nil {
		f.raise()
	}
}

func (j *Jobs) acquireOpen(ctx context.Context, session string, t providers.Track) (providers.Track, *deemixclient.Download, error) {
	switch t.Provider {
	case "soundcloud":
		dl, err := j.fromSoundCloud(ctx, t)
		return t, dl, err
	case "netease":
		if dl := j.p.Deemix.Cached("netease-" + t.ID); dl != nil {
			return t, dl, nil
		}
		j.mu.Lock()
		lookup := j.netease
		j.mu.Unlock()
		if lookup != nil {
			if n := lookup(session, false); n != nil {
				return j.fromNetease(ctx, n, t)
			}
		}
	case "webdav", "subsonic", "plex", "smb":
		dl, err := j.fromSelfHosted(ctx, t)
		return t, dl, err
	}
	return t, nil, errNotOpen
}

// StreamAppleMusic streams a helper response to write while atomically filling
// the normal Apple Music cache. A second caller joins the same flight and gets
// the completed path, so only one helper download can exist for a track.
func (j *Jobs) StreamAppleMusic(wait context.Context, session string, t providers.Track, guest bool, gen uint64, write func([]byte) error, flush func()) (string, error) {
	if j.p.Deemix == nil {
		return "", errors.New("pipeline is not configured")
	}
	key := trackKey(t)
	j.FileAt(t, gen) // prime a finished file saved before this request
	var ownerFlight *downloadFlight
	for {
		j.mu.Lock()
		f, done := j.files[key]
		flight, ok := j.fetches[key]
		if !ok && !done {
			flight = &downloadFlight{done: make(chan struct{})}
			j.fetches[key] = flight
		}
		j.mu.Unlock()
		if done {
			if st, err := os.Stat(f.dl.Path); err == nil && st.Mode().IsRegular() {
				j.p.Deemix.MarkUsed(f.dl.Path)
				if !j.queueImport(session, t, guest, f, gen) {
					return "", errNASChanged
				}
				return f.dl.Path, nil
			}
			j.mu.Lock()
			if j.files[key].dl == f.dl {
				delete(j.files, key)
			}
			j.mu.Unlock()
			continue
		}
		if !ok {
			ownerFlight = flight
			break
		}
		if j.pause != nil {
			j.pause("wait")
		}
		select {
		case <-flight.done:
			if j.pause != nil {
				j.pause("woke")
			}
			if flight.err != nil {
				return "", flight.err
			}
		case <-wait.Done():
			return "", wait.Err()
		}
	}

	ctx, cancel := context.WithTimeout(j.ctx, j.timeout())
	defer cancel()
	finish := func(path string, err error) (string, error) {
		j.mu.Lock()
		ownerFlight.path, ownerFlight.err = path, err
		if j.fetches[key] == ownerFlight {
			close(ownerFlight.done)
			delete(j.fetches, key)
		}
		j.mu.Unlock()
		return path, err
	}
	var lookup func() *providers.AppleMusic
	j.mu.Lock()
	lookup = j.applemusic
	j.mu.Unlock()
	if lookup == nil {
		return finish("", errors.New("applemusic: download helper is not configured"))
	}
	am := lookup()
	if am == nil {
		return finish("", errors.New("applemusic: download helper is not configured"))
	}
	stream, err := am.OpenDownload(ctx, t)
	if err != nil {
		return finish("", err)
	}
	defer stream.Body.Close()
	name := "applemusic-" + t.ID
	if name == "applemusic-" || filepath.Base(name) != name || strings.ContainsAny(name, `/\\`) {
		return finish("", errors.New("applemusic: invalid cache name"))
	}
	if err := os.MkdirAll(j.p.Deemix.DownloadDir, 0o755); err != nil {
		return finish("", err)
	}
	file, err := os.CreateTemp(j.p.Deemix.DownloadDir, ".part-am-*.flac")
	if err != nil {
		return finish("", err)
	}
	tempName := file.Name()
	defer os.Remove(tempName)
	clientOpen := true
	var size int64
	buf := make([]byte, 32<<10)
	header := make([]byte, 0, 4)
	validated := false
	emit := func(chunk []byte) error {
		if !validated {
			header = append(header, chunk...)
			if len(header) < 4 {
				return nil
			}
			if string(header[:4]) != "fLaC" {
				return errors.New("applemusic: helper stream is not FLAC")
			}
			validated = true
			chunk = header
		}
		if clientOpen && write != nil {
			if err := write(chunk); err != nil {
				clientOpen = false
			}
			if clientOpen && flush != nil {
				flush()
			}
		}
		return nil
	}
	for {
		n, readErr := stream.Body.Read(buf)
		if n > 0 {
			if _, err := file.Write(buf[:n]); err != nil {
				file.Close()
				return finish("", err)
			}
			size += int64(n)
			if size > 1<<30 {
				file.Close()
				return finish("", errors.New("applemusic: helper file exceeds size limit"))
			}
			if err := emit(buf[:n]); err != nil {
				file.Close()
				return finish("", err)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			file.Close()
			return finish("", readErr)
		}
	}
	if !validated {
		file.Close()
		return finish("", errors.New("applemusic: helper stream has no FLAC header"))
	}
	if stream.Size >= 0 && size != stream.Size {
		file.Close()
		return finish("", io.ErrUnexpectedEOF)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return finish("", err)
	}
	if err := file.Close(); err != nil {
		return finish("", err)
	}
	quality, err := deemixclient.Inspect(tempName)
	if err != nil {
		return finish("", err)
	}
	if quality.Format != "flac" {
		return finish("", errors.New("applemusic: helper stream is not FLAC"))
	}
	dl := &deemixclient.Download{Path: tempName, Quality: quality}
	j.tagDownload(t, t, dl)
	j.addCover(ctx, t, dl)
	chmodErr := chmodStreamPerm(tempName, 0o644)
	if chmodErr != nil {
		return finish("", chmodErr)
	}
	finalName := filepath.Join(j.p.Deemix.DownloadDir, name+".flac")
	if err := os.Rename(tempName, finalName); err != nil {
		return finish("", err)
	}
	dl.Path = finalName
	j.p.Deemix.Trim(finalName)
	if !j.putFileIfGen(key, fetched{t, dl}, gen) {
		_ = os.Remove(finalName)
		return finish("", errNASChanged)
	}
	if !j.queueImport(session, t, guest, fetched{t, dl}, gen) {
		return finish("", errNASChanged)
	}
	j.mu.Lock()
	cb := j.onFetched
	j.mu.Unlock()
	if cb != nil {
		cb(t, finalName)
	}
	return finish(finalName, nil)
}

func (j *Jobs) fetchAt(wait context.Context, session string, t providers.Track, guest bool, gen uint64, skipImport bool, open *openFetch) (result string, resultErr error) {
	if j.p.Catalog == nil || j.p.Deemix == nil {
		return "", errors.New("pipeline is not configured")
	}
	if !j.cloudAllowed(session, t, guest) {
		return "", providers.ErrCloudSignIn
	}
	key := trackKey(t)
	j.File(t) // loads a download saved before a restart
	j.dropUnusable(t)
	told, _ := wait.Value(comingKey{}).(comingTold)
	coming := told.tell
	if open != nil {
		coming = open.coming
	}
	var ownerFlight *downloadFlight
	heard := map[*downloadFlight]bool{}
	for {
		// Check the cache and claim the download under one lock so a fetch
		// finishing in between cannot trigger a second download.
		j.mu.Lock()
		moved := isNASKey(key) && gen != j.nasGen.Load()
		f, done := j.files[key]
		busy, ok := j.fetches[key]
		if !ok && !done && !moved {
			if err := wait.Err(); err != nil {
				j.mu.Unlock()
				return "", err
			}
			if j.closed {
				j.mu.Unlock()
				return "", context.Canceled
			}
			busy = &downloadFlight{done: make(chan struct{}), first: make(chan struct{})}
			j.fetches[key] = busy
			j.fetchWG.Add(1)
		} else if ok && !busy.dropped {
			busy.shared = true
		}
		file, size := "", int64(0)
		if busy != nil && coming != nil && !busy.dropped && !heard[busy] {
			heard[busy] = true
			busy.tell = append(busy.tell, coming)
			if told.played != nil {
				busy.played = append(busy.played, told.played)
			}
			file, size = busy.file, busy.size
		}
		j.mu.Unlock()
		if file != "" {
			coming(file, size)
		}
		if busy != nil && wait.Value(forDeckKey{}) != nil {
			busy.raise()
		}
		if moved {
			return "", errNASChanged
		}
		if done {
			if st, err := os.Stat(f.dl.Path); err == nil && st.Mode().IsRegular() {
				j.p.Deemix.MarkUsed(f.dl.Path)
				if !skipImport && !j.queueImport(session, t, guest, f, gen) {
					return "", errNASChanged
				}
				return f.dl.Path, nil
			}
			j.mu.Lock()
			if j.files[key].dl == f.dl {
				delete(j.files, key)
			}
			j.mu.Unlock()
			continue
		}
		if !ok {
			ownerFlight = busy
			break
		}
		if j.pause != nil {
			j.pause("wait")
		}
		select {
		case <-busy.done:
			if j.pause != nil {
				j.pause("woke")
			}
			if busy.err != nil && !busy.dropped {
				return "", busy.err
			}
		case <-wait.Done():
			return "", wait.Err()
		}
	}
	// The download runs on its own goroutine under j.ctx, so the caller that
	// started it still returns when its wait context ends, and the file lands in
	// the cache for the next load (S24).
	run, stop := context.WithCancel(deemixclient.WithFirst(j.ctx, ownerFlight.first))
	go func() {
		defer j.fetchWG.Done()
		defer stop()
		path, err := j.fetchOwned(context.WithValue(run, flightKey{}, ownerFlight), key, session, t, guest, gen, skipImport, open)
		if path == "" && err == nil {
			err = errors.New("fetch aborted")
		}
		j.mu.Lock()
		ownerFlight.path, ownerFlight.err = path, err
		if j.fetches[key] == ownerFlight {
			delete(j.fetches, key)
		}
		j.mu.Unlock()
		close(ownerFlight.done)
	}()
	select {
	case <-ownerFlight.done:
		return ownerFlight.path, ownerFlight.err
	case <-wait.Done():
		if open != nil || told.played != nil {
			j.mu.Lock()
			drop := !ownerFlight.shared && j.fetches[key] == ownerFlight
			if drop {
				ownerFlight.dropped = true
			}
			j.mu.Unlock()
			if drop {
				stop()
				<-ownerFlight.done
				return ownerFlight.path, ownerFlight.err // it can have become whole just now
			}
		}
		return "", wait.Err()
	}
}

// fetchOwned is the download a fetchAt flight owner runs: acquire, tag, file,
// queue the import.
func (j *Jobs) fetchOwned(ctx context.Context, key, session string, t providers.Track, guest bool, gen uint64, skipImport bool, open *openFetch) (string, error) {
	flight, _ := ctx.Value(flightKey{}).(*downloadFlight)
	ctx, cancel := context.WithTimeout(providers.WithLinePatienceWhile(ctx, func() bool { return flight != nil && j.isPlayed(flight) }), j.timeout())
	defer cancel()
	var matched providers.Track
	var dl *deemixclient.Download
	var err error
	if open != nil {
		matched, dl, err = j.acquireOpen(ctx, session, t)
	} else {
		matched, dl, err = j.acquire(ctx, session, t, guest, nil)
	}
	if err != nil {
		return "", err
	}
	j.addCover(ctx, t, dl)
	j.tagDownload(t, matched, dl)
	f := fetched{matched, dl}
	if !j.putFileIfGen(key, f, gen) {
		return "", errNASChanged
	}
	if j.pause != nil {
		j.pause("filed")
	}
	// NetEase in Deemix mode downloaded the Deezer file: Deezer finds it as well.
	if t.Provider == "netease" && matched.Provider == "deezer" {
		j.putFile(trackKey(matched), f)
	}
	if !skipImport && !j.queueImport(session, t, guest, f, gen) {
		return "", errNASChanged
	}
	j.mu.Lock()
	cb := j.onFetched
	j.mu.Unlock()
	if cb != nil {
		cb(t, dl.Path)
	}
	return dl.Path, nil
}

func (j *Jobs) putFile(key string, f fetched) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.putFileLocked(key, f)
}

// putFileIfGen is putFile for a download that began at NAS generation gen.
func (j *Jobs) putFileIfGen(key string, f fetched, gen uint64) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if isNASKey(key) && gen != j.nasGen.Load() {
		return false
	}
	j.putFileLocked(key, f)
	return true
}

func (j *Jobs) putFileLocked(key string, f fetched) {
	if _, ok := j.files[key]; !ok && len(j.files) >= maxJobFiles {
		for k := range j.files {
			if j.fetches[k] == nil {
				delete(j.files, k)
				break
			}
		}
	}
	j.files[key] = f
	if j.p.Deemix != nil {
		j.saveSource(key, f.dl.Path)
	}
}

// acquire tries the deck's own Deemix service first, which costs no NetEase
// download quota, then the session's NetEase login. A NetEase track goes
// straight to NetEase unless the owner chose Deemix first. All audio lands on
// the deck.
func (j *Jobs) acquire(ctx context.Context, session string, t providers.Track, guest bool, progress func(deemixclient.QueueStatus)) (providers.Track, *deemixclient.Download, error) {
	if isCloud(t.Provider) {
		dl, e := j.fromCloud(ctx, session, t, guest)
		return t, dl, e
	}
	// Spotify and SoundCloud may match other connected services.
	switch t.Provider {
	case "soundcloud":
		dl, err := j.acquireSoundCloud(ctx, session, t, guest, progress)
		return t, dl, err
	case "beatport":
		dl, err := j.fromBeatport(ctx, t)
		return t, dl, err
	case "spotify":
		dl, err := j.acquireSpotify(ctx, session, t, guest, progress)
		return t, dl, err
	case officialProvider:
		dl, err := j.acquireOfficial(ctx, session, t, guest, progress)
		return t, dl, err
	case "applemusic":
		dl, err := j.acquireAppleMusic(ctx, session, t, guest, progress)
		return t, dl, err
	case "deezer":
		matched, err := deemixclient.Resolve(ctx, j.p.Catalog, t)
		if err != nil {
			return providers.Track{}, nil, err
		}
		dl, err := j.p.Deemix.Download(ctx, matched, progress)
		if err != nil {
			j.mu.Lock()
			ready := j.deezerReady
			j.mu.Unlock()
			if ready != nil && !ready() {
				return providers.Track{}, nil, errors.New("deezer: please scan QR code on the deck and enter your Deezer ARL first")
			}
			return providers.Track{}, nil, err
		}
		j.p.Deemix.Trim(dl.Path)
		return matched, dl, nil
	case "netease":
		return j.fromNeteaseMode(ctx, session, t, guest, progress)
	case "webdav", "subsonic", "plex", "smb":
		dl, err := j.fromSelfHosted(ctx, t)
		return t, dl, err
	case peerWebDAVProvider, peerSMBProvider:
		dl, err := j.fromPeerServer(ctx, t)
		return t, dl, err
	}
	return providers.Track{}, nil, fmt.Errorf("%s: no audio source for this service", t.Provider)
}

// fromNeteaseMode: official mode goes straight to NetEase; deemix mode tries a
// Deezer match first and falls back to NetEase.
func (j *Jobs) fromNeteaseMode(ctx context.Context, session string, t providers.Track, guest bool, progress func(deemixclient.QueueStatus)) (providers.Track, *deemixclient.Download, error) {
	j.mu.Lock()
	lookup, direct := j.netease, j.neteaseDirect
	j.mu.Unlock()
	var failures []error
	if dl := j.p.Deemix.Cached("netease-" + t.ID); dl != nil {
		return t, dl, nil
	}
	// Official mode never touches Deemix or its shared <Deezer ID> files.
	if direct == nil || !direct() {
		matched, err := deemixclient.Resolve(ctx, j.p.Catalog, t)
		if err == nil {
			var dl *deemixclient.Download
			if dl, err = j.p.Deemix.Download(ctx, matched, progress); err == nil {
				j.p.Deemix.Trim(dl.Path)
				return matched, dl, nil
			}
		}
		failures = append(failures, err)
	}
	var n *providers.Netease
	if lookup != nil {
		n = lookup(session, guest)
	}
	if n == nil {
		if len(failures) == 0 {
			return providers.Track{}, nil, errors.New("netease: log in to NetEase Cloud Music on the deck first")
		}
		return providers.Track{}, nil, errors.Join(failures...)
	}
	matched, dl, err := j.fromNetease(ctx, n, t)
	if err == nil {
		return matched, dl, nil
	}
	return providers.Track{}, nil, errors.Join(append(failures, err)...)
}

const spotifyPlaybackHint = "spotify: direct Spotify playback is temporarily disabled; please log in to another streaming service (Deezer, NetEase, Beatport, Apple Music, or SoundCloud) on the deck to play Spotify tracks / Spotify 原生播放暂不可用，请先在碟机登录其他流媒体账号（Deezer、网易云、Beatport、Apple Music 或 SoundCloud）后再匹配播放"

const appleMusicPlaybackHint = "applemusic: no sound for this track: sign in to Deezer, NetEase, Beatport or SoundCloud under Settings > Services (the same track is taken from there), or enter a download helper in the web console / 没有这首歌的声音来源：请在 设置 → 服务 登录 Deezer、网易云、Beatport 或 SoundCloud（会从那里获取同一首歌），或在网页控制台填写下载助手"

// appleMusicHelper reports whether the owner runs a download helper (enginex-amd). EngineX does not come with one.
func (j *Jobs) appleMusicHelper() bool {
	if j == nil {
		return false
	}
	j.mu.Lock()
	lookup := j.applemusic
	j.mu.Unlock()
	if lookup == nil {
		return false
	}
	am := lookup()
	return am != nil && am.HelperConfig().URL != ""
}

// acquireAppleMusic takes a track from the download helper. Without one it goes the way of Spotify's: the same recording from another service
// the owner is signed in to. The first generation's Engine has no Apple Music of its own, so nothing played there before (#323).
func (j *Jobs) acquireAppleMusic(ctx context.Context, session string, t providers.Track, guest bool, progress func(deemixclient.QueueStatus)) (*deemixclient.Download, error) {
	if j.appleMusicHelper() {
		return j.fromAppleMusic(ctx, t)
	}
	name := "applemusic-" + t.ID
	if cached := j.p.Deemix.Cached(name); cached != nil {
		return cached, nil
	}
	for _, service := range []string{"deezer", "netease", "beatport", "soundcloud"} {
		if dl, err := j.matchAudioSource(ctx, session, t, guest, name, service, progress); err == nil {
			return dl, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return nil, errors.New(appleMusicPlaybackHint)
}

func (j *Jobs) fromAppleMusic(ctx context.Context, t providers.Track) (*deemixclient.Download, error) {
	name := "applemusic-" + t.ID
	if cached := j.p.Deemix.Cached(name); cached != nil {
		return cached, nil
	}
	j.mu.Lock()
	lookup := j.applemusic
	j.mu.Unlock()
	if lookup != nil {
		if am := lookup(); am != nil && am.HelperConfig().URL != "" {
			return j.downloadAppleMusic(ctx, am, t, name)
		}
	}
	return nil, errors.New("applemusic: download helper is not configured")
}

func (j *Jobs) downloadAppleMusic(ctx context.Context, am *providers.AppleMusic, t providers.Track, name string) (*deemixclient.Download, error) {
	audio, err := am.DownloadTo(ctx, t, j.p.Deemix.DownloadDir, name)
	if err != nil {
		return nil, err
	}
	q, err := deemixclient.Inspect(audio.Path)
	if err != nil {
		os.Remove(audio.Path)
		return nil, err
	}
	j.p.Deemix.Trim(audio.Path)
	return &deemixclient.Download{Path: audio.Path, Quality: q}, nil
}

// isSoundCloudSet tells a DJ set, podcast or radio show (played from SoundCloud,
// which is the only place it exists) from a single, which other services carry.
func isSoundCloudSet(t providers.Track) bool {
	if t.DurationMS > 10*60*1000 {
		return true
	}
	if t.DurationMS == 0 {
		title := strings.ToLower(t.Title)
		for _, w := range []string{"dj set", "live set", "boiler room", "podcast", "radio show", "continuous mix"} {
			if strings.Contains(title, w) {
				return true
			}
		}
	}
	return false
}

const soundCloudLoginHint = "soundcloud: Go+ track requires SoundCloud Go+ login or another logged-in streaming service (scan QR code to log in) / 此为 SoundCloud Go+ 专享曲目，请扫码登录 SoundCloud Go+ 或其他流媒体账号"

// acquireSoundCloud plays a SoundCloud single from the best source the owner has:
// SoundCloud itself with Go+, else the same recording on a logged-in service (its
// lossless or 320k beats SoundCloud's stream, and a Go+ track is only a 30 s
// preview without Go+), else SoundCloud. A set always comes from SoundCloud.
func (j *Jobs) acquireSoundCloud(ctx context.Context, session string, t providers.Track, guest bool, progress func(deemixclient.QueueStatus)) (*deemixclient.Download, error) {
	if cached := j.p.Deemix.Cached("soundcloud-" + t.ID); cached != nil && (cached.Quality.Lossless || !j.p.Deemix.Lossless()) {
		return cached, nil
	}
	if isSoundCloudSet(t) {
		return j.fromSoundCloud(ctx, t)
	}
	j.mu.Lock()
	lookup := j.soundcloud
	j.mu.Unlock()
	var sc *providers.SoundCloud
	if lookup != nil {
		sc = lookup()
	}
	if sc != nil && sc.HasGoPlus(ctx) {
		dl, err := j.fromSoundCloud(ctx, t)
		if err == nil {
			return dl, nil
		}
		if other, oerr := j.fromLoggedInServices(ctx, session, t, guest, "soundcloud-"+t.ID, progress); oerr == nil {
			return other, nil
		}
		return nil, err
	}
	if dl, err := j.fromLoggedInServices(ctx, session, t, guest, "soundcloud-"+t.ID, progress); err == nil {
		return dl, nil
	}
	dl, err := j.fromSoundCloud(ctx, t)
	if errors.Is(err, providers.ErrSoundCloudTokenExpired) || errors.Is(err, providers.ErrSoundCloudEncryptedStream) {
		return nil, err
	}
	if errors.Is(err, providers.ErrNoFullStream) {
		return nil, fmt.Errorf("%s: %w", soundCloudLoginHint, err)
	}
	return dl, err
}

var errNoOtherService = errors.New("no other logged-in service has this track")

// fromLoggedInServices matches only services the user has connected, keeping
// the requesting provider's cache identity.
func (j *Jobs) fromLoggedInServices(ctx context.Context, session string, t providers.Track, guest bool, name string, progress func(deemixclient.QueueStatus)) (*deemixclient.Download, error) {
	for _, source := range []string{"deezer", "netease", "beatport", "applemusic"} {
		if dl, err := j.matchAudioSource(ctx, session, t, guest, name, source, progress); err == nil {
			return dl, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return nil, errNoOtherService
}

// acquireSpotify keeps Spotify's cache identity across all matching services.
func (j *Jobs) acquireSpotify(ctx context.Context, session string, t providers.Track, guest bool, progress func(deemixclient.QueueStatus)) (*deemixclient.Download, error) {
	name := "spotify-" + t.ID
	cached := j.p.Deemix.Cached(name)
	if cached != nil {
		return cached, nil
	}
	j.mu.Lock()
	sourceLookup := j.spotifySource
	j.mu.Unlock()
	source := "auto"
	if sourceLookup != nil {
		source = sourceLookup()
	}
	if source == "" {
		source = "auto"
	}
	sources := []string{source}
	if source == "auto" {
		sources = []string{"deezer", "netease", "beatport", "applemusic", "soundcloud"}
	}
	var failure error
	for _, service := range sources {
		dl, err := j.matchAudioSource(ctx, session, t, guest, name, service, progress)
		if err == nil {
			return dl, nil
		}
		failure = err
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if source != "auto" {
		return nil, fmt.Errorf("spotify: %s is not logged in or has no playable match / 所选音源 %s 未登录或没有可播放的匹配曲目: %w", source, source, failure)
	}
	return nil, errors.New(spotifyPlaybackHint)
}

// matchesByRecording: these services name a track's recording (ISRC), which is looked for before its title.
func matchesByRecording(t providers.Track) bool {
	return t.Provider == "spotify" || t.Provider == "applemusic" || t.Provider == officialProvider
}

// matchAudioSource never falls back outside the selected service.
func (j *Jobs) matchAudioSource(ctx context.Context, session string, t providers.Track, guest bool, name, source string, progress func(deemixclient.QueueStatus)) (*deemixclient.Download, error) {
	j.mu.Lock()
	deezerReady, netease, beatport, apple, soundcloud, tidal := j.deezerReady, j.netease, j.beatport, j.applemusic, j.soundcloud, j.tidal
	j.mu.Unlock()
	switch source {
	case "tidal":
		if tidal.tidalSignedIn() {
			matched, err := spotifySearchRecording(ctx, tidal.tidalSearch, t)
			if err != nil {
				return nil, err
			}
			return tidal.tidalSave(ctx, j.p.Deemix, name, matched.ID)
		}
	case "deezer":
		if deezerReady != nil && deezerReady() && j.p.Catalog != nil {
			matched, err := deemixclient.Resolve(ctx, j.p.Catalog, t)
			if err != nil {
				return nil, err
			}
			dl, err := j.p.Deemix.DownloadAs(ctx, matched, name, progress)
			if err == nil {
				j.p.Deemix.Trim(dl.Path)
			}
			return dl, err
		}
	case "netease":
		if netease != nil {
			if n := netease(session, guest); n != nil {
				matched := t
				if matchesByRecording(t) {
					var err error
					matched, err = spotifySearchRecording(ctx, n.Search, t)
					if err != nil {
						return nil, err
					}
				}
				_, dl, err := j.fromNetease(ctx, n, matched)
				if err != nil {
					return nil, err
				}
				return j.p.Deemix.LinkAs(dl, name)
			}
		}
	case "beatport":
		if beatport != nil {
			if b := beatport(); b != nil {
				var matched providers.Track
				var err error
				if matchesByRecording(t) {
					matched, err = spotifySearchRecording(ctx, b.Search, t)
				} else {
					var found []providers.Track
					found, err = b.Search(ctx, soundCloudSearch(t))
					if err == nil {
						matched, err = deemixclient.MatchNearby(t, found, neteaseMatchToleranceMS)
					}
				}
				if err != nil {
					return nil, err
				}
				dl, err := j.fromBeatport(ctx, matched)
				if err != nil {
					return nil, err
				}
				return j.p.Deemix.LinkAs(dl, name)
			}
		}
	case "applemusic":
		if apple != nil {
			if am := apple(); am != nil && am.HelperConfig().URL != "" {
				found, err := am.Search(ctx, soundCloudSearch(t))
				if err != nil {
					return nil, err
				}
				matched, err := deemixclient.MatchNearby(t, found, neteaseMatchToleranceMS)
				if err != nil {
					return nil, err
				}
				return j.downloadAppleMusic(ctx, am, matched, name)
			}
		}
	case "soundcloud":
		if soundcloud != nil {
			if sc := soundcloud(); sc != nil && (sc.UserID != 0 || sc.Username != "" || sc.Token != "" || sc.Auth != nil && sc.Auth.HasUser()) {
				var matched providers.Track
				var err error
				if matchesByRecording(t) {
					matched, err = spotifySearchRecording(ctx, sc.Search, t)
				} else {
					var found []providers.Track
					found, err = sc.Search(ctx, soundCloudSearch(t))
					if err == nil {
						matched, err = deemixclient.MatchNearby(t, found, neteaseMatchToleranceMS)
					}
				}
				if err != nil {
					return nil, err
				}
				dl, err := j.fromSoundCloud(ctx, matched)
				if err != nil {
					return nil, err
				}
				return j.p.Deemix.LinkAs(dl, name)
			}
		}
	}
	return nil, errNoOtherService
}

// Spotify carries ISRC identity across services before trying metadata. A known
// conflicting recording is never a title fallback, even if its duration is closer.
func spotifySearchRecording(ctx context.Context, search func(context.Context, string) ([]providers.Track, error), source providers.Track) (providers.Track, error) {
	if source.ISRC != "" {
		found, err := search(ctx, source.ISRC)
		if err == nil {
			identified := found[:0]
			for _, candidate := range found {
				if candidate.ISRC != "" {
					identified = append(identified, candidate)
				}
			}
			if matched, err := deemixclient.Match(source, identified); err == nil {
				return matched, nil
			}
		}
		if err := ctx.Err(); err != nil {
			return providers.Track{}, err
		}
	}
	found, err := search(ctx, soundCloudSearch(source))
	if err != nil {
		return providers.Track{}, err
	}
	if matched, err := deemixclient.Match(source, found); err == nil {
		return matched, nil
	}
	if source.ISRC != "" {
		unknown := found[:0]
		for _, candidate := range found {
			if candidate.ISRC == "" {
				unknown = append(unknown, candidate)
			}
		}
		found = unknown
	}
	tolerance := int64(neteaseMatchToleranceMS)
	if source.Provider == officialProvider {
		tolerance = officialMatchToleranceMS
	}
	return deemixclient.MatchNearby(source, found, tolerance)
}

// soundCloudSearch is "artist title" as the other services' search wants it.
func soundCloudSearch(t providers.Track) string {
	primary := t.Artist
	if len(t.Artists) > 0 {
		primary = t.Artists[0]
	}
	return strings.TrimSpace(strings.Split(primary, ",")[0] + " " + deemixclient.SearchTitle(t.Title))
}

func lookupNAS(f func() *providers.SelfHostedProvider) *providers.SelfHostedProvider {
	if f == nil {
		return nil
	}
	return f()
}

// addCover embeds the artwork, which Engine reads from the file for its screens. A
// missing or stalled cover is not worth failing or delaying a track load over.
func (j *Jobs) addCover(ctx context.Context, t providers.Track, dl *deemixclient.Download) {
	if t.CoverURL == "" {
		return
	}
	coverCtx, cancel := context.WithTimeout(ctx, coverEmbedTimeout)
	defer cancel()
	ctx = coverCtx
	address := t.CoverURL
	if isNASProvider(t.Provider) { // a saved row's cover holds no credentials: the NAS's are added back (#335)
		if sh := j.selfHostedFor(t); sh != nil {
			address = sh.AuthorizeURL(address)
		}
	}
	// A signed NAS cover follows redirects only within its own origin (#335).
	if err := j.p.Deemix.EmbedCover(credentialContext(ctx, address), dl.Path, address); err != nil {
		log.Printf("stream-sync: no cover for track %s: %v", t.ID, err)
	}
}

func (j *Jobs) tagDownload(t, matched providers.Track, dl *deemixclient.Download) {
	if dl == nil || dl.Path == "" || !isOfflineService(t.Provider) {
		return
	}
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = strings.TrimSpace(matched.Title)
	}
	if title == "" {
		return
	}
	artist := strings.TrimSpace(t.Artist)
	if artist == "" && len(t.Artists) > 0 {
		artist = strings.Join(t.Artists, ", ")
	}
	if artist == "" {
		artist = strings.TrimSpace(matched.Artist)
	}
	if artist == "" && len(matched.Artists) > 0 {
		artist = strings.Join(matched.Artists, ", ")
	}
	album := strings.TrimSpace(t.Album)
	if album == "" {
		album = strings.TrimSpace(matched.Album)
	}
	if _, err := deemixclient.TagInPlace(dl.Path, title, artist, album); err != nil {
		log.Printf("stream-sync: tag failed for track %s: %v", t.ID, err)
	}
}

// fromSoundCloud follows the deck's Streaming Quality. 320kbps takes the stream
// (SoundCloud's own MP3/AAC, the smallest file) straight away. Lossless first
// tries the uploader's original, then falls back to that stream.
func (j *Jobs) fromSoundCloud(ctx context.Context, t providers.Track) (*deemixclient.Download, error) {
	ctx = j.readAlong(ctx)
	name := "soundcloud-" + t.ID
	lossless := j.p.Deemix.Lossless()
	cached := j.p.Deemix.Cached(name)
	if cached != nil && (cached.Quality.Lossless || !lossless) {
		return cached, nil
	}
	j.mu.Lock()
	lookup := j.soundcloud
	j.mu.Unlock()
	var s *providers.SoundCloud
	if lookup != nil {
		s = lookup()
	}
	if s == nil {
		if cached != nil {
			return cached, nil
		}
		return nil, errors.New("soundcloud: not connected")
	}
	media, err := s.Media(ctx, t.ID, lossless)
	if err != nil {
		if cached != nil {
			return cached, nil
		}
		return nil, err
	}
	if media.Original != "" {
		dl, err := j.p.Deemix.SaveSplit(ctx, name, media.Original)
		if err == nil {
			return dl, nil
		}
		log.Printf("stream-sync: SoundCloud original of track %s unusable, using the stream: %v", t.ID, err)
		if cached != nil {
			return cached, nil
		}
		if len(media.URLs) == 0 {
			return nil, err
		}
	}
	if cached != nil {
		// Lossless was asked for, but there is no original: the stream on disk is it.
		return cached, nil
	}
	if media.Ext == "mp3" && len(media.URLs) == 1 {
		return j.p.Deemix.SaveSplit(ctx, name, media.URLs[0])
	}
	return j.p.Deemix.SaveParts(ctx, name, media.Ext, media.URLs)
}

// fromBeatport takes the best file the subscription allows: FLAC on Professional
// when the deck asks for lossless, else AAC. Essential has no file, only a stream.
func (j *Jobs) fromBeatport(ctx context.Context, t providers.Track) (*deemixclient.Download, error) {
	name := "beatport-" + t.ID
	lossless := j.p.Deemix.Lossless()
	cached := j.p.Deemix.Cached(name)
	if cached != nil && (cached.Quality.Lossless || !lossless) {
		return cached, nil
	}
	j.mu.Lock()
	lookup := j.beatport
	j.mu.Unlock()
	var b *providers.Beatport
	if lookup != nil {
		b = lookup()
	}
	if b == nil {
		if cached != nil {
			return cached, nil
		}
		return nil, errors.New("beatport: not connected")
	}
	location, ext, err := b.Download(ctx, t.ID, lossless)
	// AAC again would be no better than the file already on disk.
	if err == nil && (cached == nil || ext == "flac") {
		var dl *deemixclient.Download
		if ext == "flac" {
			dl, err = j.p.Deemix.SaveSplit(ctx, name, location)
		} else {
			dl, err = j.p.Deemix.SaveParts(ctx, name, "mp4", []string{location})
		}
		if err == nil {
			return dl, nil
		}
		log.Printf("stream-sync: Beatport file of track %s unusable: %v", t.ID, err)
	}
	if cached != nil {
		return cached, nil
	}
	return j.saveBeatportStream(ctx, b, name, t.ID)
}

var chmodJobFile = os.Chmod

func chmodStreamPerm(path string, mode os.FileMode) error {
	err := chmodJobFile(path, mode)
	if err == nil || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
		return nil
	}
	return err
}

// saveBeatportStream stores the track's stream as name.mp4.
func (j *Jobs) saveBeatportStream(ctx context.Context, b *providers.Beatport, name, id string) (*deemixclient.Download, error) {
	dir := j.p.Deemix.DownloadDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	final := filepath.Join(dir, name+".mp4")
	if err = b.SaveStream(ctx, id, f); err == nil {
		err = f.Close()
	}
	if err == nil {
		err = chmodStreamPerm(f.Name(), 0o644)
	}
	if err == nil {
		err = os.Rename(f.Name(), final)
	}
	if err != nil {
		return nil, err
	}
	for _, ext := range []string{".flac", ".mp3"} {
		_ = os.Remove(filepath.Join(dir, name+ext))
	}
	j.p.Deemix.Trim(final)
	return &deemixclient.Download{Path: final, Quality: deemixclient.Quality{Label: "[AAC]", Format: "mp4"}}, nil
}

// A NetEase upload of another service's track may differ by fades of a few seconds.
const neteaseMatchToleranceMS = 5000

func (j *Jobs) fromNetease(ctx context.Context, n *providers.Netease, t providers.Track) (providers.Track, *deemixclient.Download, error) {
	ctx = j.readAlong(ctx)
	if t.Provider != "netease" {
		primary := t.Artist
		if len(t.Artists) > 0 {
			primary = t.Artists[0]
		}
		found, err := n.Search(ctx, strings.TrimSpace(strings.Split(primary, ",")[0]+" "+deemixclient.SearchTitle(t.Title)))
		if err != nil {
			return providers.Track{}, nil, err
		}
		if t, err = deemixclient.MatchNearby(t, found, neteaseMatchToleranceMS); err != nil {
			return providers.Track{}, nil, err
		}
	}
	name := "netease-" + t.ID
	if dl := j.p.Deemix.Cached(name); dl != nil {
		return t, dl, nil
	}
	address, err := n.AudioURL(ctx, t.ID, j.p.Deemix.Lossless(), j.p.Deemix.LossyAllowed())
	if err != nil {
		return providers.Track{}, nil, err
	}
	dl, err := j.p.Deemix.Save(ctx, name, address)
	if err != nil {
		return providers.Track{}, nil, err
	}
	return t, dl, nil
}

// selfHostedFor is the server a NAS or WebDAV track is on: a row that names its
// server is on that one; any other is the NAS slot's. nil when that server is gone,
// disabled or switched off.
func (j *Jobs) selfHostedFor(t providers.Track) *providers.SelfHostedProvider {
	j.mu.Lock()
	nas, server := j.selfHosted, j.server
	j.mu.Unlock()
	if k, id, ok := rowServer(t); ok {
		if server == nil {
			return nil
		}
		return server(k, id)
	}
	return lookupNAS(nas)
}

func (j *Jobs) fromSelfHosted(ctx context.Context, t providers.Track) (*deemixclient.Download, error) {
	ctx = j.readAlong(ctx)
	if j.p.Deemix == nil {
		return nil, errors.New("nas: download cache unavailable")
	}
	sh := j.selfHostedFor(t)
	if _, _, ok := rowServer(t); ok && sh == nil {
		return nil, errServerGone
	}
	if sh == nil {
		return nil, fmt.Errorf("%s: NAS server is not enabled", t.Provider)
	}
	ref := t.ID
	if _, _, ok := rowServer(t); ok {
		_, ref, _ = splitServerID(t.ID) // the path on that server
	}
	p, err := sh.DownloadTrack(ctx, ref, j.p.Deemix.DownloadDir)
	if err != nil {
		if t.Provider == webdavScope {
			log.Printf("stream-sync: webdav download failed: track=%s reason=%s", path.Base(ref), classifyLogError(err))
		}
		return nil, err
	}
	return j.finishDownloadedTrack(p)
}

func (j *Jobs) fromPeerServer(ctx context.Context, t providers.Track) (*deemixclient.Download, error) {
	if j.p.Deemix == nil {
		return nil, errors.New("nas: download cache unavailable")
	}
	if j.peerServer == nil {
		return nil, errServerGone
	}
	p, err := j.peerServer(ctx, t.Provider, t.ID, j.p.Deemix.DownloadDir)
	if err != nil {
		return nil, err
	}
	return j.finishDownloadedTrack(p)
}

var errNotASong = errors.New("nas: the server's answer is not a song")

func (j *Jobs) finishDownloadedTrack(p string) (*deemixclient.Download, error) {
	ext := strings.ToLower(filepath.Ext(p))
	q, ierr := deemixclient.Inspect(p)
	if ierr != nil && providers.NotASong(p, ext) {
		_ = os.Remove(p)
		return nil, errNotASong
	}
	if ext == ".m4a" || ext == ".aac" {
		mp4Path := strings.TrimSuffix(p, filepath.Ext(p)) + ".mp4"
		if os.Rename(p, mp4Path) == nil {
			p, ext = mp4Path, ".mp4"
		}
	}
	if ierr != nil {
		fmtName := strings.TrimPrefix(ext, ".")
		if fmtName == "" {
			fmtName = "mp3"
		}
		q = deemixclient.Quality{Label: "[" + strings.ToUpper(fmtName) + "]", Format: fmtName,
			Lossless: fmtName == "flac" || fmtName == "wav" || fmtName == "aif" || fmtName == "aiff"}
	}
	j.p.Deemix.Trim(p)
	return &deemixclient.Download{Path: p, Quality: q}, nil
}

// queueImport analyses and imports a streamed file once per target playlist.
// A full queue only skips library import; the file is still playable.
//
// gen is the NAS generation t was listed at. The check, the playlist mark and the
// job are one step under j.mu, the lock the reset takes: once the NAS changed, a
// NAS track queues nothing and queueImport reports false (#335).
func (j *Jobs) queueImport(session string, t providers.Track, guest bool, f fetched, gen uint64) bool {
	// No library (no front SD Engine Library): nothing to import into, so do not
	// queue a job that can only end in "pipeline is not configured".
	// A DJ set is played, not analysed: decoding hours of audio would exhaust memory.
	playlist := providers.OwnerPlaylist
	if guest {
		playlist = providers.GuestPlaylist
	}
	key := playlist + "\x00" + trackKey(t)
	j.mu.Lock()
	defer j.mu.Unlock()
	if isNASKey(trackKey(t)) && gen != j.nasGen.Load() {
		return false // also when nothing would be imported: the load answers 404
	}
	if j.p.Library == nil || tooLongToAnalyse(t, f.dl.Path) {
		return true
	}
	if j.queued[key] {
		return true
	}
	if len(j.queued) >= maxJobFiles {
		for k := range j.queued {
			delete(j.queued, k)
			break
		}
	}
	if _, err := j.submitLocked(session, t, playlist, f.matched, f.dl, gen); err == nil {
		j.queued[key] = true
	}
	return true
}

// Lossy reports whether Deemix may deliver MP3 instead of FLAC.
func (j *Jobs) Lossy() bool { return j.p.Deemix != nil && j.p.Deemix.LossyAllowed() }
func (j *Jobs) Submit(session string, t providers.Track, guest bool) (Job, error) {
	return j.submit(session, t, guest, providers.Track{}, nil)
}
func (j *Jobs) submit(session string, t providers.Track, guest bool, matched providers.Track, dl *deemixclient.Download) (Job, error) {
	playlist := providers.OwnerPlaylist
	if guest {
		playlist = providers.GuestPlaylist
	}
	return j.submitTo(session, t, playlist, matched, dl)
}

// SubmitFile analyses an audio file already on the library's volume and
// imports it into playlist (#66). ok is false when there is no library, the
// file is on another drive, or it is not FLAC/MP3.
// shortcut: only FLAC/MP3 pass deemixclient.Inspect; WAV/AIFF/M4A are left to Engine's analysis on load.
func (j *Jobs) SubmitFile(path, playlist string) (job Job, ok bool, err error) {
	lib, has := j.p.Library.(interface{ Root() string })
	if !has {
		return Job{}, false, nil
	}
	if real, e := filepath.EvalSymlinks(path); e == nil {
		path = real
	}
	if rel, e := filepath.Rel(lib.Root(), path); e != nil || !filepath.IsLocal(rel) {
		return Job{}, false, nil
	}
	q, err := deemixclient.Inspect(path)
	if err != nil {
		ti, terr := analyzer.ProbeTimeline(path)
		if terr != nil || ti.Format == "" || ti.Format == "unknown" {
			return Job{}, false, nil
		}
		if ti.Format == "wav" {
			if ws, werr := analyzer.OpenWAVStream(path, nil); werr == nil {
				meta := ws.Meta()
				_ = ws.Close()
				if meta.TotalFramesHint > 0 && meta.SampleRate > 0 && float64(meta.TotalFramesHint)/float64(meta.SampleRate) < 4 {
					return Job{}, false, nil
				}
			}
		}
		fmtName := ti.Format
		if ti.Codec == "alac" {
			fmtName = "alac"
		} else if ti.Codec == "aac" {
			fmtName = "aac"
		}
		q = deemixclient.Quality{
			Format:     fmtName,
			Label:      "[" + strings.ToUpper(fmtName) + "]",
			SampleRate: ti.SampleRate,
			Lossless:   fmtName == "wav" || fmtName == "flac" || fmtName == "aiff" || fmtName == "alac",
		}
	}
	t := providers.Track{ID: "drop:" + path, Title: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), Provider: localProvider}
	job, err = j.submitTo("wifi-drop", t, playlist, providers.Track{}, &deemixclient.Download{Path: path, Quality: q})
	return job, err == nil, err
}

func (j *Jobs) submitTo(session string, t providers.Track, playlist string, matched providers.Track, dl *deemixclient.Download) (Job, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.submitLocked(session, t, playlist, matched, dl, j.nasGen.Load())
}

// submitLocked is submitTo with j.mu held, for a track listed at NAS generation gen.
func (j *Jobs) submitLocked(session string, t providers.Track, playlist string, matched providers.Track, dl *deemixclient.Download, gen uint64) (Job, error) {
	if j.ctx.Err() != nil {
		return Job{}, errors.New("worker stopped")
	}
	// Bound retained history and reject duplicate active downloads.
	for _, v := range j.items {
		if v.SessionID == session && v.Track.ID == t.ID && (v.nasGen == gen || !isNASKey(trackKey(t))) && (v.State == "queued" || v.State == "matching" || v.State == "downloading" || v.State == "analyzing" || v.State == "importing") {
			return v, nil
		}
	}
	if len(j.order) >= 100 {
		old := j.order[0]
		s := j.items[old].State
		if s != "done" && s != "error" {
			return Job{}, errors.New("job history full")
		}
		delete(j.items, old)
		delete(j.results, old)
		j.order = j.order[1:]
	}
	job := Job{ID: providers.RandomID(), SessionID: session, Track: t, Playlist: playlist, State: "queued", matched: matched, dl: dl, nasGen: gen}
	j.items[job.ID] = job
	j.order = append(j.order, job.ID)
	select {
	case j.queue <- job.ID:
		return job, nil
	default:
		delete(j.items, job.ID)
		j.order = j.order[:len(j.order)-1]
		return Job{}, errors.New("download queue full")
	}
}
func (j *Jobs) List() []Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]Job, 0, len(j.order))
	for i := len(j.order) - 1; i >= 0; i-- {
		out = append(out, j.items[j.order[i]])
	}
	return out
}
func (j *Jobs) Result(id string) *analyzer.Result {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.results[id]
}
func (j *Jobs) update(id string, fn func(*Job)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := j.items[id]
	fn(&v)
	j.items[id] = v
}
func (j *Jobs) worker() {
	defer close(j.done)
	for {
		select {
		case <-j.ctx.Done():
			return
		case id := <-j.queue:
			j.mu.Lock()
			v := j.items[id]
			j.mu.Unlock()
			ctx, cancel := context.WithTimeout(j.ctx, j.timeout())
			err := j.p.Guard.Run(ctx, func(t *resourceguard.Throttle) error { return j.run(ctx, v, t) })
			cancel()
			if err != nil {
				j.update(id, func(v *Job) { v.State = "error"; v.Error = err.Error() })
				// Nothing was filed: the next load of the track tries again (a busy
				// library, a full disk, a file trimmed before its turn).
				j.mu.Lock()
				delete(j.queued, v.Playlist+"\x00"+trackKey(v.Track))
				j.mu.Unlock()
			}
		}
	}
}
func (j *Jobs) run(ctx context.Context, v Job, t *resourceguard.Throttle) error {
	if j.pause != nil {
		j.pause("run")
	}
	if j.nasMoved(v) {
		return errNASChanged
	}
	if j.p.Catalog == nil || j.p.Deemix == nil || j.p.Library == nil {
		return errors.New("pipeline is not configured")
	}
	if err := t.Tick(); err != nil {
		return err
	}
	if !j.cloudAllowed(v.SessionID, v.Track, v.Playlist == providers.GuestPlaylist) {
		return providers.ErrCloudSignIn
	}
	matched, dl := v.matched, v.dl
	if dl == nil {
		var err error
		j.update(v.ID, func(v *Job) { v.State = "downloading"; v.Progress = .05 })
		matched, dl, err = j.acquire(ctx, v.SessionID, v.Track, v.Playlist == providers.GuestPlaylist, func(q deemixclient.QueueStatus) {
			j.update(v.ID, func(v *Job) { v.Progress = .05 + .55*max(0, min(1, q.Progress)) })
		})
		if err != nil {
			return err
		}
		j.addCover(ctx, v.Track, dl)
		j.putFile(trackKey(v.Track), fetched{matched, dl})
	}
	if tooLongToAnalyse(v.Track, dl.Path) {
		j.update(v.ID, func(v *Job) { v.State = "done"; v.Quality = dl.Quality.Label; v.Progress = 1 })
		return nil
	}
	j.update(v.ID, func(v *Job) { v.State = "analyzing"; v.Quality = dl.Quality.Label; v.Progress = .65 })
	before, err := os.Stat(dl.Path)
	if err != nil {
		return err
	}
	metadataOnly := false
	if isCloud(v.Track.Provider) {
		switch strings.ToLower(filepath.Ext(dl.Path)) {
		case ".m4a", ".aac", ".alac", ".aif", ".aiff":
			metadataOnly = true
		}
	}
	if metadataOnly && !j.beatGridXSelected() {
		return j.cloudMetadataImport(ctx, v, dl)
	}
	meta, res, err := j.analyzeImportFile(dl.Path, t)
	if err != nil {
		if metadataOnly {
			return j.cloudMetadataImport(ctx, v, dl)
		}
		return err
	}
	analyzed := len(res.Beatgrid) >= 2
	if !formatsCompatible(meta.Format, dl.Quality.Format) ||
		(dl.Quality.SampleRate > 0 && meta.SampleRate != dl.Quality.SampleRate) ||
		(dl.Quality.Lossless && dl.Quality.Bits > 0 && meta.BitsPerSample != dl.Quality.Bits) {
		return errors.New("download format changed after quality inspection")
	}
	if matched.DurationMS > 0 && math.Abs(res.Duration*1000-float64(matched.DurationMS)) > maxDurationGapMS {
		return errors.New("download duration differs from matched recording by more than 15 seconds")
	}
	// What the deck measured replaces the preview shown in lists.
	if j.bpm != nil && analyzed {
		j.bpm.Put(v.Track, providers.BPMInfo{BPM: res.BPM, Key: res.Key.Camelot, Measured: true})
	}
	if err = t.Tick(); err != nil {
		return err
	}
	j.update(v.ID, func(v *Job) { v.State = "importing"; v.Progress = .95 })
	after, err := os.Stat(dl.Path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("download changed during analysis; retry after the downloader finishes")
	}
	j.importMu.Lock()
	defer j.importMu.Unlock()
	if j.nasMoved(v) { // the NAS changed during the analysis
		return errNASChanged
	}
	if j.pause != nil {
		j.pause("import")
	}
	// The import writes the library in place: under its volume's lock, like every writer of a
	// volume's library (#336 Go review R13). Busy: the job fails with that message.
	if lib, ok := j.p.Library.(interface{ Root() string }); ok {
		held, release, herr := enginedb.HoldForEdit(ctx, lib.Root())
		if herr != nil {
			return herr
		}
		defer release()
		ctx = held
	}
	comment := dl.Quality.Comment()
	if isCloud(v.Track.Provider) && meta.Format == "wav" {
		comment = dl.Quality.Label
	}
	id, err := j.p.Library.Import(ctx, analyzer.Import{Path: dl.Path, Title: v.Track.Title, Artist: v.Track.Artist, Album: v.Track.Album, Comment: comment, Format: meta.Format, Playlist: v.Playlist, Result: res, Unanalyzed: !analyzed})
	if err != nil {
		return err
	}
	if analyzed {
		j.mu.Lock()
		j.results[v.ID] = res
		j.resultOrder = append(j.resultOrder, v.ID)
		for len(j.resultOrder) > maxJobResults {
			dropID := j.resultOrder[0]
			j.resultOrder = j.resultOrder[1:]
			delete(j.results, dropID)
		}
		j.mu.Unlock()
	}
	j.update(v.ID, func(v *Job) { v.State = "done"; v.Progress = 1; v.TrackID = id; v.Waveform = analyzed })
	return nil
}

// The whole-track DSP analyzer, and the longest track (in samples) the BeatGridX fallback hands
// it: its own PCM limit. Variables only so tests can count the calls and shrink the limit.
var (
	analyzeLocalFileDSP         = analyzer.AnalyzeLocalFile
	dspFallbackMaxSamples int64 = analyzer.MaxDecodedSamples
)

func formatsCompatible(decoded, inspected string) bool {
	a, b := strings.ToLower(strings.TrimSpace(decoded)), strings.ToLower(strings.TrimSpace(inspected))
	if a == b || b == "" {
		return true
	}
	norm := func(f string) string {
		switch f {
		case "wave":
			return "wav"
		case "aif", "aifc":
			return "aiff"
		case "m4a", "mp4", "aac", "alac":
			return "mp4"
		}
		return f
	}
	return norm(a) == norm(b)
}

// analyzeImportFile is analyzeFile with the DJ's choice of analyzer (Settings > Analysis Engine).
func (j *Jobs) analyzeImportFile(path string, t *resourceguard.Throttle) (analyzer.StreamMeta, *analyzer.Result, error) {
	return j.analyzeFile(path, t, j.beatGridXSelected())
}

// beatGridXSelected reports the analyzer choice (Settings > Analysis Engine): true for BeatGridX,
// false for Engine, the default. The deck, the Web Console and every job read this one value.
func (j *Jobs) beatGridXSelected() bool {
	j.mu.Lock()
	onFn := j.aiBeatgrid
	j.mu.Unlock()
	return onFn != nil && onFn()
}

// analyzeFile reads a file EngineX brought to the deck (downloads, Wi-Fi Drop, cloud and NAS tracks) before it is
// filed in the library, in one O(1)-memory streaming pass over any supported format. With BeatGridX selected the
// result has BeatGridX's grid and BPM, on Engine's sample origin, and pkg/analyzer's key, waveform and band peaks in
// Engine's own blob format. With Engine selected, and for a track in which BeatGridX finds no grid, the result has no
// grid (Beatgrid is empty): the player analyzes the track at its first load. Our DSP analyzer is never asked, because
// Engine keeps the grid of a track that has one.
func (j *Jobs) analyzeFile(path string, t *resourceguard.Throttle, useBGX bool) (analyzer.StreamMeta, *analyzer.Result, error) {
	if !useBGX {
		return analyzer.MeasureFile(path, t)
	}
	return j.analyzeFileFormats(path, t, true, true, false, false, 0, nil)
}

// analyzeLocalFile is analyzeFile for a file already on a drive (folder and playlist Analyze): every
// format of analyzer.AudioExtensions decodes in both analyzer modes, AAC/M4A/ALAC/Opus through the libav
// helper. Imports of downloads keep analyzeFile's decoders. A track in which neither BeatGridX nor the
// DSP analyzer finds a grid is errNoGrid, never the neutral grid: the job leaves it unanalyzed, so the
// player analyzes it itself the first time it loads.
func (j *Jobs) analyzeLocalFile(path string, t *resourceguard.Throttle, useBGX bool) (analyzer.StreamMeta, *analyzer.Result, error) {
	return j.analyzeFileFormats(path, t, useBGX, false, false, true, 90, nil)
}

// analyzeTrackFile is analyzeLocalFile for the single-track service: a track with no grid is an error
// (errNoGrid), so the deck analyzes it itself.
func (j *Jobs) analyzeTrackFile(path string, t *resourceguard.Throttle, useBGX bool) (analyzer.StreamMeta, *analyzer.Result, error) {
	return j.analyzeFileFormats(path, t, useBGX, false, false, true, 90, nil)
}

func (j *Jobs) analyzeLocalFileProgress(path string, t *resourceguard.Throttle, onOverview func([]byte) error) (analyzer.StreamMeta, *analyzer.Result, error) {
	return j.analyzeFileFormats(path, t, true, false, true, true, 90, onOverview)
}

// errNoGrid is the answer of the single-track service and of folder and playlist Analyze for a track in which
// neither BeatGridX nor the DSP analyzer finds a beat grid: nothing is written, and the deck falls back to its own
// analysis instead of storing an invented 120 BPM grid.
var errNoGrid = errors.New("analyzer: no beat grid found")

// dspFoundNoGrid reports whether an error of the DSP fallback means the track has no grid to find, rather than a
// failure: no onset energy at all (analyzer.ErrNoOnsets), an onset envelope too short or too flat for a tempo
// (analyzer.ErrTooShort), or a container the whole-track decoder does not read (analyzer.ErrUnsupportedAudio: the
// stream pass decoded it through the helper, so there is simply no DSP fallback for it, like the size skip).
// Anything else (cancellation, a deadline, a read or decoder error) is a failure.
func dspFoundNoGrid(err error) bool {
	return errors.Is(err, analyzer.ErrNoOnsets) || errors.Is(err, analyzer.ErrTooShort) || errors.Is(err, analyzer.ErrUnsupportedAudio)
}

// analyzeFileFormats analyzes one file. For an imported file a track with no grid is the measurement without one
// (Beatgrid empty); for every other caller it is errNoGrid.
func (j *Jobs) analyzeFileFormats(path string, t *resourceguard.Throttle, useBGX, imported, progressive, skipWaveform bool, maxKeySeconds int, onOverview func([]byte) error) (analyzer.StreamMeta, *analyzer.Result, error) {
	var tick func() error
	if t != nil {
		tick = t.Tick
	}
	if !useBGX {
		audio, res, err := analyzeLocalFileDSP(path, analyzer.Options{Ticker: t})
		if err != nil {
			return analyzer.StreamMeta{}, nil, err
		}
		return analyzer.StreamMeta{
			SampleRate:    audio.SampleRate,
			Channels:      audio.Channels,
			BitsPerSample: audio.BitsPerSample,
			Format:        audio.Format,
			Decoder:       audio.Format,
		}, res, nil
	}

	tl, _ := analyzer.ProbeTimeline(path)
	stream, err := analyzer.OpenStreamWithTimeline(path, tl, t)
	if err != nil {
		return analyzer.StreamMeta{}, nil, err
	}
	defer func() {
		if stream != nil {
			_ = stream.Close()
		}
	}()

	// Keep Workers: 1 because stream-sync runs inside enginex-background.slice (AllowedCPUs=3,
	// GOMEMLIMIT=48MiB); extra StreamRunner workers cannot span CPUs, run outside Guard.Run's
	// locked OS thread, and add ~10-14 MB of window/scratch slabs.
	sa, saErr := beatgrid.NewStreamAnalyzer(stream.SampleRate(), beatgrid.Options{
		Workers:     1,
		Tick:        tick,
		AlignEngine: true,
		FastOnset:   false,
	})
	var onChunk func([]float32) error
	if saErr == nil {
		defer sa.Close()
		if h := stream.Meta().TotalFramesHint; h > 0 && stream.SampleRate() > 0 {
			sa.ReserveDuration(float64(h) / float64(stream.SampleRate()))
		}
		onChunk = sa.Push
	} else {
		log.Printf("ai-beatgrid: model unavailable, falling back to DSP analyzer: %v", saErr)
	}

	streamOverview := onOverview
	if onOverview != nil && tl.Exact && tl.FFmpegToEngineSamples != 0 && stream.Meta().Decoder != "mp3" {
		// Progressive EXPV blocks carry unshifted bins that engine_ui_hook.c cannot
		// retroactively overwrite; omit progressive streaming so all 1024 shifted bins
		// from Result.Overview are emitted cleanly by oa_bgx_emit_overview.
		streamOverview = nil
	}
	res, meta, err := analyzer.AnalyzeStream(stream, analyzer.StreamAnalyzeOptions{
		Ticker:        t,
		OnChunk:       onChunk,
		OnOverview:    streamOverview,
		SkipWaveform:  skipWaveform,
		MaxKeySeconds: maxKeySeconds,
	})
	if err != nil {
		return meta, nil, err
	}
	cerr := stream.Close()
	stream = nil
	if cerr != nil {
		return meta, nil, cerr
	}
	if tl.Exact && tl.FFmpegToEngineSamples != 0 && meta.Decoder != "mp3" {
		analyzer.ShiftOverview(res, tl.FFmpegToEngineSamples)
	}

	if sa != nil {
		bgRes, bgErr := sa.Finish()
		if bgErr == nil && bgRes != nil {
			// Apply verified AudioTimeline Engine 5.3/5.4 offset only when Exact is verified
			// for libav/ffmpeg streams (native go-mp3 fallback already trims Engine 5.3 start offset).
			if tl.Exact && tl.FFmpegToEngineSec != 0 && meta.Decoder != "mp3" {
				beatgrid.ApplyTimelineShift(&bgRes.Grid, tl.FFmpegToEngineSec, res.Duration)
				bgRes.TimelineApplied = true
			}
			ms := bgRes.Grid.BeatMarkers(meta.SampleRate)
			if len(ms) >= 2 && bgRes.Grid.BPM > 0 && !math.IsInf(bgRes.Grid.BPM, 0) {
				res.BPM = math.Round(bgRes.Grid.BPM*100) / 100
				if len(bgRes.Grid.Downbeats) > 0 {
					res.FirstBeat = bgRes.Grid.Downbeats[0]
				} else if len(bgRes.Grid.Beats) > 0 {
					res.FirstBeat = bgRes.Grid.Beats[0]
				}
				res.Beatgrid = ms
				log.Printf("ai-beatgrid: stream mode=%s bpm=%.2f decoder=%s timeline=%s(%.1fms) frontend=%s model=%s fit=%s onset=%s",
					bgRes.Grid.Mode, bgRes.Grid.BPM, meta.Decoder, tl.Rule, tl.FFmpegToEngineSec*1000,
					bgRes.Timing.Frontend, bgRes.Timing.Model, bgRes.Timing.Fit, bgRes.Timing.Align)
				return meta, res, nil
			}
		} else if bgErr != nil {
			if t != nil {
				if terr := t.Tick(); terr != nil {
					return meta, nil, terr
				}
			}
			if progressive {
				// The live client can fail open to stock Engine. Do not decode
				// the whole file again or disguise a failure as a beatless track.
				if errors.Is(bgErr, beatgrid.ErrNoGrid) {
					return meta, nil, errNoGrid
				}
				return meta, nil, bgErr
			}
			log.Printf("ai-beatgrid: stream fallback to DSP (%v)", bgErr)
		}
	}

	if imported {
		return meta, res, nil // no grid of ours: the player analyzes the track at its first load
	}
	// Fallback when BeatGridX returned ErrNoGrid (e.g. beatless/ambient/corrupt override):
	// ask the legacy DSP analyzer if within RAM budget, only to tell a failure from a track with no
	// grid: its own grid is never used for a library track. The DSP analyzer decodes
	// the whole track into memory and gives up at analyzer.MaxDecodedSamples, so a track the stream
	// pass measured as longer than that is not decoded a second time: on a long mix that decode
	// used to fill about 128 MB (more while the buffer grows) only to fail.
	//
	// Only a genuine "no grid" from the DSP analyzer (see dspFoundNoGrid) or that size skip counts as a track with
	// no grid. A cancellation, a read or decoder failure is returned as it is, so the job reports it as a failure
	// instead of counting the track as beatless (left_for_player) (#11).
	if res.TotalSamples > dspFallbackMaxSamples {
		log.Printf("ai-beatgrid: %d samples exceed the DSP fallback's PCM budget; no DSP fallback", res.TotalSamples)
	} else {
		if _, _, derr := analyzeLocalFileDSP(path, analyzer.Options{Ticker: t}); derr != nil && !dspFoundNoGrid(derr) {
			return meta, nil, derr
		}
	}
	return meta, nil, errNoGrid
}

// refineBeatgrid runs the AI beatgrid engine when BeatGridX is the chosen analyzer. Its grid replaces the
// analyzer's only when it is valid; otherwise (no beat structure, model unavailable) the analyzer's
// result stays. Only a throttle error (cancel, shutdown) is returned.
func (j *Jobs) refineBeatgrid(audio *analyzer.Audio, res *analyzer.Result, t *resourceguard.Throttle) error {
	j.mu.Lock()
	on := j.aiBeatgrid
	j.mu.Unlock()
	if on == nil || !on() {
		return nil
	}
	var tick func() error
	if t != nil {
		tick = t.Tick
	}
	used, r, err := beatgrid.Refine(audio, res, beatgrid.Options{Tick: tick})
	if err != nil {
		if t != nil {
			if terr := t.Tick(); terr != nil {
				return terr
			}
		}
		log.Printf("ai-beatgrid: kept analyzer grid: %v", err)
		return nil
	}
	if r != nil {
		log.Printf("ai-beatgrid: used=%v mode=%s bpm=%.2f frontend=%s model=%s fit=%s align=%s shift=%.1fms",
			used, r.Grid.Mode, r.Grid.BPM, r.Timing.Frontend, r.Timing.Model, r.Timing.Fit, r.Timing.Align, r.Align.Shift*1000)
	}
	return nil
}
