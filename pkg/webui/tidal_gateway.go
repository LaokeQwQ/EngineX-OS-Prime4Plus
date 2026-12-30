package webui

// The patched Engine sends its built-in TidalAPI requests to
// http://127.0.0.1:8080/v1/ and /au//. This gateway answers them with the
// playlists of the logged-in NetEase/Spotify/Deezer sessions, so the deck's
// native TIDAL browser plays them. Audio comes from the Deemix pipeline.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"github.com/Cd1s/EngineX-OS/internal/stems"
	"hash/crc32"
	"io"
	"io/fs"
	"log"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
)

const hintPlaylist = "00000000-0000-5000-8000-000000005000"
const listNoticeProvider = "enginex-list-status"

func (g *tidalGateway) incompleteMessage(provider string, err error) (string, string) {
	return g.failedMessage(provider, err, false)
}

func (g *tidalGateway) failedMessage(provider string, err error, search bool) (string, string) {
	title, hint := "List incomplete", "Wait a few seconds, then go back and reopen to retry."
	action, login := "go back and reopen to retry", "sign in again"
	if search {
		title, hint, action = "Search failed", "The service did not answer. Wait a few seconds, then search again.", "search again"
	}
	g.s.uiMu.Lock()
	lang := g.s.loadUI().Language
	g.s.uiMu.Unlock()
	switch lang {
	case "zh-Hans":
		title, hint = "列表未完成", "请稍等几秒，然后返回并重新打开列表。"
		action, login = "返回后重新打开重试", "请重新登录"
		if search {
			title, hint, action = "搜索失败", "服务没有响应。请稍等几秒，然后重新搜索。", "请重新搜索"
		}
	case "zh-Hant":
		title, hint = "清單未完成", "請稍等幾秒，然後返回並重新開啟清單。"
		action, login = "返回後重新開啟重試", "請重新登入"
		if search {
			title, hint, action = "搜尋失敗", "服務沒有回應。請稍等幾秒，然後重新搜尋。", "請重新搜尋"
		}
	case "es":
		title, hint = "Lista incompleta", "Espera unos segundos, vuelve atrás y abre la lista de nuevo."
		action, login = "vuelve atrás y ábrela de nuevo", "inicia sesión de nuevo"
		if search {
			title, hint, action = "La búsqueda falló", "El servicio no respondió. Espera unos segundos y busca de nuevo.", "busca de nuevo"
		}
	}
	var status providers.StatusError
	if errors.As(err, &status) && (status == 401 || status == 403) {
		title += fmt.Sprintf(" (%d)", status)
		action = login
		hint = sourceFailedTitle(lang, provider, err) + ": http://" + lanHost() + ":8080"
	}
	return title + " — " + action, hint
}

// Stock renders this as an unavailable track row. It is metadata, never audio;
// reopening the list after the existing failure backoff explicitly retries it.
func (g *tidalGateway) incompleteTrack(provider, key string, err error) any {
	title, hint := g.incompleteMessage(provider, err)
	return g.trackItems("", false, []providers.Track{{Provider: listNoticeProvider, ID: key, Title: title, Artist: hint}})[0]
}

// failedSearch is the row a search shows when the service did not answer: an empty
// result would say that the song does not exist.
func (g *tidalGateway) failedSearch(provider string, err error) any {
	title, hint := g.failedMessage(provider, err, true)
	return g.trackItems("", false, []providers.Track{{Provider: listNoticeProvider, ID: "search", Title: title, Artist: hint}})[0]
}

// The deck shows NetEase, Spotify and Deezer as separate sources. They share
// Engine's single TIDAL client, so the source the user last opened (the UI
// "scope") decides what this gateway answers. Loaded tracks keep working after
// a switch because track IDs are global.
// The deck shows these hints; they name its LAN address, which phones can reach (#218).
func hintTitle(lang string) string {
	return inLanguage(lang, "Sign in at ", "请登录：", "請登入：", "Inicia sesión en ") + lanHost() + ":8080"
}

func hintText(lang string) string {
	return fmt.Sprintf(inLanguage(lang, "Open http://%s:8080 on your phone and sign in: the playlists appear here", "手机打开 http://%s:8080 登录后，歌单会出现在这里",
		"用手機開啟 http://%s:8080 登入後，歌單會出現在這裡", "Abre http://%s:8080 en el teléfono e inicia sesión: las listas aparecerán aquí"), lanHost())
}

// sourceFailedTitle stands in for a logged-in source whose playlists failed,
// so the menu says why instead of being empty. #70: Spotify answers 403 for an
// account the app is not allowed to serve. In the deck's language, lang.
func sourceFailedTitle(lang, provider string, err error) string {
	label := providerLabels[provider]
	if label == "" {
		label = provider
	}
	if provider == "netease" && lang == "zh-Hant" {
		label = "網易雲音樂"
	}
	say := func(en, hans, hant, es string) string { return label + ": " + inLanguage(lang, en, hans, hant, es) }
	if errors.Is(err, providers.ErrNotWebDAV) {
		return say("not a WebDAV address (try /dav/)", "不是 WebDAV 地址（试试 /dav/）", "不是 WebDAV 位址（試試 /dav/）", "no es una dirección WebDAV (prueba /dav/)")
	}
	var st providers.StatusError
	if !errors.As(err, &st) {
		return say("failed to load", "加载失败", "載入失敗", "no se pudo cargar")
	}
	switch st {
	case 401:
		return say("log in again (401)", "请重新登录 (401)", "請重新登入 (401)", "inicia sesión de nuevo (401)")
	case 403:
		return say("account not allowed (403)", "账号未获授权 (403)", "帳號未獲授權 (403)", "cuenta no autorizada (403)")
	case 429:
		// A limit the provider already waited on and that still holds (#227).
		var limited *providers.RateLimited
		if errors.As(err, &limited) && limited.RetryAfter > time.Minute {
			m := int(math.Ceil(limited.RetryAfter.Minutes()))
			return fmt.Sprintf(say("busy, try again in %d min", "繁忙，请 %d 分钟后再试", "繁忙，請 %d 分鐘後再試", "ocupado, inténtalo en %d min"), m)
		}
		return say("busy, try again in a minute", "繁忙，请一分钟后再试", "繁忙，請一分鐘後再試", "ocupado, inténtalo en un minuto")
	}
	return fmt.Sprintf(say("failed to load (HTTP %d)", "加载失败 (HTTP %d)", "載入失敗 (HTTP %d)", "no se pudo cargar (HTTP %d)"), int(st))
}

var (
	tidalNS        = uuid.MustParse("6f1c5a52-3c55-4c2e-9d0b-5c5000000000")
	providerLabels = map[string]string{"netease": "网易云音乐", "spotify": "Spotify", "deezer": "Deezer", "soundcloud": "SoundCloud", "beatport": "Beatport", localProvider: "USB/SD", "applemusic": "Apple Music", "googledrive": "Google Drive", "onedrive": "OneDrive", rekordboxScope: "rekordbox", "nas": "NAS", "webdav": "WebDAV"}
	providerOrder  = map[string]int{"netease": 0, "spotify": 1, "deezer": 2, "soundcloud": 3, "beatport": 4, "applemusic": 5, providers.GoogleDrive: 6, providers.OneDrive: 7}
)

type trackRef struct {
	track   providers.Track
	session string // empty for the built-in Deezer catalog
	guest   bool
	// file is a drive track's audio on its drive (OmniSource, #62), drive the volume.
	file, drive string
	gen         uint64 // NAS generation when listed (#335)
	// listing is 1 + the NAS generation when the NAS listing this row comes from
	// began, 0 if it is not from one: addTrack makes no row if the NAS changed since.
	listing uint64
}
type playlistRef struct {
	session  string // empty for the built-in Deezer catalog
	provider string
	list     providers.Playlist
	guest    bool
}
type albumRef struct {
	session  string
	provider string
	listID   string
	guest    bool
}
type trackSearcher interface {
	Search(context.Context, string) ([]providers.Track, error)
}
type playlistSearcher interface {
	SearchPlaylists(context.Context, string) ([]providers.Playlist, error)
}
type tidalGateway struct {
	authMu           sync.Mutex
	authLoaded       bool
	authCache        tidalAuth
	authInfo         os.FileInfo
	uncertainGrant   string
	asked            map[string]grantAsked                // by grant digest, under authMu: when it was last sent in this run
	persistUncertain func(path, digest string) error      // nil except in tests injecting marker write failures
	persistAuth      func(path string, data []byte) error // optional writer for the login and spent history
	refreshMu        sync.Mutex                           // serializes rotating-token grants, including Engine requests
	takeover         tidalTakeover                        // the grant of a newer login Engine is renewing now, under refreshMu
	loginSeen        []string                             // seenPath in memory, under authMu
	loginSeenLoaded  bool
	refusedLogin     string // the access token of the last login without a refresh grant that TIDAL refused, under authMu
	browse           *browseCache
	searches         *searchCache
	s                *Server
	catalog          *providers.Deezer
	mux              *http.ServeMux
	mu               sync.Mutex
	ids              map[string]int64
	tracks           map[int64]trackRef
	tidalRows        map[int64]int64 // numbers in tracks that TIDAL listed last (tidal_slot.go), under mu with the two below
	slotLoads        map[int64]bool  // whose track a load got: true for TIDAL's
	slotLoadSeen     map[int64]int64
	listedNow        map[int64]struct{} // numbers below idFirst the gateway listed in this run
	loadRows         loadRows           // which row a load is of (old_numbers.go)
	lists            map[string]playlistRef
	albums           map[int64]albumRef
	albumIDs         map[string]int64
	next             int64
	// ceiling is the highest track ID both copies of the ceiling reserve, under mu: no
	// ID above it is handed out before they say so (gateway_ids.go, #335).
	ceiling   int64
	idReserve int64 // how many IDs the last reservation covered
	// idsUnknown: the IDs still in use cannot be read yet; no new ID is handed out until
	// they can (retryBound, #335).
	idsUnknown bool
	// ceilingFailing: the last reservation could not be saved (logged once).
	ceilingFailing bool
	// webdavGridFix tracks whether pre-grid-fix WebDAV IDs have been retired.
	webdavGridFix int

	rbxBrowse rbxPrefetchQueue
	rbxShown  rbxShownList     // of the rekordbox list shown last, for the sort menu and its column (#579)
	rbxIndex  rbxComputerIndex // the computer's collection, for the search (#580)
	rbxFound  rbxSearchKept    // the last search's answer
	// rbxNav is where the rekordbox browse is, one folder level at a time (#434).
	rbxNav rbxNavState

	// pause is nil except in tests that pause a load at a point.
	pause func(point string)

	// nasRoot is the NAS root (nasRootID) the NAS rows belong to, under mu; the
	// saved file records it (#335).
	nasRoot string

	// Artwork for list rows, by what the row knows: title and artist.
	artURLs map[string]string
	// artGen moves whenever a title gets a cover it did not have: a row the gateway had
	// none for may have one now. The UI pack asks again only then (/v1/enginex/art/gen).
	artGen        atomic.Int64
	artMu         sync.Mutex
	artCache      map[string][]byte
	artUnderWay   map[string]*artFetch // covers on their way to a row, by address (artSoon)
	artAge        []string
	artCacheBytes int
	warming       atomic.Bool // a prewarmArt run is going
	coverRetryMu  sync.Mutex
	coverRetrying map[int64]struct{}
	coverRefused  map[[sha1.Size]byte]struct{} // pictures that gave no cover for the jog wheel: not decoded again

	// Last-use sequence numbers for evicting the least recently used refs.
	seq       int64
	trackSeen map[int64]int64
	listSeen  map[string]int64
	albumSeen map[int64]int64

	saveTimer   *time.Timer    // guarded by mu
	savesClosed bool           // guarded by mu
	saveMu      sync.Mutex     // keeps saves in order
	journal     gatewayJournal // the changes since the last whole write (gateway_journal.go)

	proxyTransport     *http.Transport
	proxyHeaderTimeout time.Duration

	tidalPlay url.Values // guarded by mu: the query of Engine's last TIDAL stream request (notePlay)
}

// savedRef is a trackRef on disk. Engine keeps a listing's IDs while stream-sync
// restarts, so without them its next load is a 404, "Track not found" (#73).
type savedRef struct {
	ID      int64           `json:"id"`
	Track   providers.Track `json:"track"`
	Session string          `json:"session,omitempty"`
	Guest   bool            `json:"guest,omitempty"`
	File    string          `json:"file,omitempty"`
	Drive   string          `json:"drive,omitempty"`
}
type savedList struct {
	ID       string             `json:"id"`
	Session  string             `json:"session,omitempty"`
	Provider string             `json:"provider"`
	List     providers.Playlist `json:"list"`
	Guest    bool               `json:"guest,omitempty"`
}
type savedAlbum struct {
	ID       int64  `json:"id"`
	Session  string `json:"session,omitempty"`
	Provider string `json:"provider"`
	ListID   string `json:"listId"`
	Guest    bool   `json:"guest,omitempty"`
}
type savedTracks struct {
	Next   int64        `json:"next"`
	Tracks []savedRef   `json:"tracks"` // least recently used first
	Lists  []savedList  `json:"lists"`  // least recently used first
	Albums []savedAlbum `json:"albums,omitempty"`
	// Root is the NAS root (nasRootID) of its NAS rows (#335).
	Root string `json:"nasRoot,omitempty"`
	// WebDAVGridFix records that pre-grid-fix WebDAV gateway IDs were retired.
	WebDAVGridFix int `json:"webdavGridFix,omitempty"`
	// Journal names the journal that belongs to this file (gateway_journal.go).
	Journal int64 `json:"journal,omitempty"`
}

const trackSaveDelay = 3 * time.Second

// owner names a ref's login for its stable ID. An owner session gets a new
// random ID at every start, so it is named by its service; a guest by its session.
func owner(session string, guest bool) string {
	if session != "" && !guest {
		return "owner"
	}
	return session
}
func refKey(ref trackRef) string {
	return owner(ref.session, ref.guest) + "\x00" + ref.track.Provider + "\x00" + ref.track.ID
}

func (g *tidalGateway) tracksPath() string {
	if g.s.cfg.StateDir == "" {
		return ""
	}
	return filepath.Join(g.s.cfg.StateDir, "gateway-tracks.json")
}

// loadTracks restores the IDs of the previous run and the counter (gateway_ids.go), so
// an old ID never names a different track. When the NAS slot's root is not known
// (nas.json could not be read, or names no server in the slot: known is false), its
// rows are kept with the root they were saved under, and none of them is served until
// a save names the slot's server (WebDAV rounds 4 and 5).
func (g *tidalGateway) loadTracks(root string, known bool) {
	g.nasRoot = root
	path := g.tracksPath()
	if path == "" {
		return
	}
	b, err := readState(path)
	var v savedTracks
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	journal := readGatewayJournal(gatewayJournalPath(path))
	belongs := err == nil && v.Journal != 0 && journal.gen == v.Journal
	if belongs {
		mergeGatewayJournal(&v, journal.lines)
	}
	tableMax := int64(0)
	for _, l := range journal.lines { // its numbers bound the counter also when it is not laid over the file
		if l.Track != nil && !anotherPlayers(l.Track.Track) {
			tableMax = countID(tableMax, l.Track.ID)
		}
	}
	if err == nil {
		tableMax = countID(tableMax, v.Next)
		for _, r := range v.Tracks {
			if !anotherPlayers(r.Track) {
				tableMax = countID(tableMax, r.ID)
			}
		}
		if v.Next < 0 || v.Next > maxTrackID || slices.ContainsFunc(v.Tracks, func(r savedRef) bool { return r.ID <= 0 || r.ID > maxTrackID }) {
			log.Printf("stream-sync: the gateway file holds a track ID or counter out of range: ignored") // it bounds nothing (#335)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		log.Printf("stream-sync: gateway track IDs cannot be read (%T)", err)
	}
	g.loadCeiling(tableMax) // the file is one input of the bound, never the bound (#335 round 13)
	if err != nil {
		if !g.idsUnknown {
			g.webdavGridFix = 1
		}
		return
	}
	g.webdavGridFix = v.WebDAVGridFix
	// What the file on disk says, before anything below changes it: the journal goes on only while it still holds.
	g.journal.gen, g.journal.root, g.journal.gridFix, g.journal.fileSize = v.Journal, v.Root, v.WebDAVGridFix, int64(len(b))
	switch {
	case belongs && journal.size > 0:
		g.journal.size = journal.size
		g.journal.idle = time.AfterFunc(gatewayJournalIdle, g.tidyJournal)
	case journal.gen == v.Journal: // torn: written whole before anything is appended
		g.journal.gen = 0
	}
	// NAS rows of another root, or of a file from before the root was recorded, are
	// not used (#335; maintainer, 2026-11-27: browse the NAS again once).
	stale := v.Root == "" || v.Root != root
	if !known {
		g.nasRoot, stale = v.Root, false
	}
	retirePreFixWebDAV := !g.idsUnknown && g.webdavGridFix < 1
	var shortWebDAV map[int64]bool
	if !g.idsUnknown && !retirePreFixWebDAV {
		candidates := make(map[int64]int64)
		for _, r := range v.Tracks {
			if r.Track.Provider == webdavScope && !(stale && isNASTrackRef(trackRef{track: r.Track, session: r.Session})) {
				candidates[r.ID] = r.Track.DurationMS
			}
		}
		shortWebDAV = libraryShortAnalyzedWebDAV(engineLibraryDir(), candidates)
	}
	retiredWebDAV := false
	var secrets []string // cover URLs a released file saved with the NAS's auth
	for _, r := range v.Tracks {
		if clean := stripTrackAuth(r.Track); clean.CoverURL != r.Track.CoverURL {
			secrets = append(secrets, r.Track.CoverURL)
			r.Track = clean
		}
		ref := trackRef{track: r.Track, session: r.Session, guest: r.Guest, file: r.File, drive: r.Drive}
		if stale && isNASTrackRef(ref) {
			continue
		}
		if ref.track.Provider == webdavScope && (retirePreFixWebDAV || shortWebDAV[r.ID]) {
			retiredWebDAV = true
			continue
		}
		g.tracks[r.ID] = ref
		if r.ID >= idFirst || g.ids[refKey(ref)] < idFirst { // a song that has a new number keeps it (newNumber)
			g.ids[refKey(ref)] = r.ID
		}
		g.seq++
		g.trackSeen[r.ID] = g.seq
	}
	if retirePreFixWebDAV {
		g.webdavGridFix = 1
	}
	for _, l := range v.Lists {
		ref := playlistRef{l.Session, l.Provider, l.List, l.Guest}
		if stale && isNASListRef(ref) {
			continue
		}
		g.lists[l.ID] = ref
		g.seq++
		g.listSeen[l.ID] = g.seq
	}
	for _, al := range v.Albums {
		ref := albumRef{al.Session, al.Provider, al.ListID, al.Guest}
		g.albums[al.ID] = ref
		g.albumIDs[albumKey(ref)] = al.ID
		g.seq++
		g.albumSeen[al.ID] = g.seq
	}
	if len(secrets) > 0 {
		g.scrubTracks(path, b, secrets)
	} else if retiredWebDAV {
		g.saveTracks()
	}
}

// scrubTracks rewrites, at start-up, a gateway file whose rows hold NAS credentials
// without them (released versions saved cover URLs with the NAS's auth; #335). The
// write is atomic. When it fails (a full disk), the credentials are overwritten in
// place with as many 'x' (blankSecrets, no new space needed): the file keeps its rows
// and IDs, so it still bounds the IDs in use. Only when that fails too is the file
// emptied, which needs no space either: an empty file reads as one that cannot be
// read, and the ceiling (or, without one, the floor of IDs in use) keeps IDs from
// repeating. The rows stay in memory and are saved again.
func (g *tidalGateway) scrubTracks(path string, raw []byte, secrets []string) {
	err := g.writeTracks()
	if err == nil {
		return
	}
	if berr := blankSecrets(path, raw, secrets); berr == nil {
		log.Printf("stream-sync: gateway track IDs holding NAS credentials not rewritten (%T): credentials blanked in place", err)
	} else {
		log.Printf("stream-sync: gateway track IDs holding NAS credentials not rewritten (%T) nor blanked (%v): emptied", err, berr)
		if terr := os.Truncate(path, 0); terr != nil && !errors.Is(terr, fs.ErrNotExist) {
			log.Printf("stream-sync: gateway track IDs holding NAS credentials not emptied (%T)", terr)
		}
	}
	g.mu.Lock()
	g.scheduleSave()
	g.mu.Unlock()
}

// scheduleSave must be called with g.mu held.
func (g *tidalGateway) scheduleSave() {
	if g.saveTimer == nil && !g.savesClosed && g.tracksPath() != "" {
		g.saveTimer = time.AfterFunc(trackSaveDelay, g.saveChanged)
	}
}

// changed is scheduleSave when a row changed, or when the file cannot take a journal yet. Caller holds g.mu.
func (g *tidalGateway) changed(row bool) {
	if row || !g.inStep() {
		g.scheduleSave()
	}
}

// saveTracks writes the track IDs. Called directly or by a timer after changes.
func (g *tidalGateway) saveTracks() {
	if err := g.writeTracks(); err != nil {
		log.Printf("stream-sync: save gateway track IDs: %v", err)
	}
}

// writeTracks is saveTracks, reporting a failed write.
func (g *tidalGateway) writeTracks() error {
	return g.flushTracks(false)
}

// A callback that has already started cannot be stopped by Timer.Stop.
// Serialize its closed check and write with Close's final snapshot.
func (g *tidalGateway) flushTracks(final bool) error {
	path := g.tracksPath()
	if path == "" {
		return nil
	}
	g.saveMu.Lock()
	defer g.saveMu.Unlock()
	g.mu.Lock()
	if g.savesClosed {
		g.mu.Unlock()
		return nil
	}
	g.savesClosed = final
	if g.saveTimer != nil {
		g.saveTimer.Stop()
		g.saveTimer = nil
	}
	j := &g.journal
	if j.idle != nil {
		j.idle.Stop()
		j.idle = nil
	}
	snapshot := g.snapshotLocked()
	// The snapshot holds every change up to here. Until it is on disk there is no file for a journal to belong to.
	clear(j.tracks)
	clear(j.lists)
	clear(j.albums)
	j.gen, j.compact = 0, false
	g.mu.Unlock()
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return nil // the state dir is gone (a test that ended)
	}
	slices.SortFunc(snapshot.tracks, func(a, b seenRow) int { return cmp.Compare(a.seen, b.seen) })
	size, err := writeTable(path, snapshot)
	if err != nil {
		return err
	}
	// The file names another journal than the one there is, so a cut before this removal changes nothing.
	if err := os.Remove(gatewayJournalPath(path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("stream-sync: the old gateway journal stays (%T)", err)
	}
	g.mu.Lock()
	j.gen, j.root, j.gridFix, j.size, j.fileSize = snapshot.gen, snapshot.root, snapshot.gridFix, 0, size
	g.mu.Unlock()
	return nil
}

// resetNAS forgets the NAS rows (standalone NAS and OmniSource's [NAS] lists)
// and every cached search. IDs keep increasing, so an old track ID answers 404
// instead of naming another file (#335).
func (g *tidalGateway) resetNAS(root string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.nasRoot = root
	changed := false
	for id, ref := range g.tracks {
		if isNASTrackRef(ref) {
			delete(g.ids, refKey(ref))
			delete(g.tracks, id)
			delete(g.trackSeen, id)
			changed = true
		}
	}
	for id, ref := range g.lists {
		if isNASListRef(ref) {
			delete(g.lists, id)
			delete(g.listSeen, id)
			changed = true
		}
	}
	g.mu.Unlock()
	if g.searches != nil {
		g.searches.clear()
	}
	if changed {
		g.saveTracks()
	}
}

// adoptNAS ends a run that kept the NAS slot's rows under the root they were saved with
// (loadTracks, nas.json unreadable at start-up) once the root is read: they stay when
// that is root, as at a start-up with it, and go otherwise (WebDAV round 4).
func (g *tidalGateway) adoptNAS(root string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	same := g.nasRoot == root
	g.mu.Unlock()
	if !same {
		g.resetNAS(root)
		return
	}
	if g.searches != nil {
		g.searches.clear() // searches made while the slot was off
	}
}

// stripTrackAuth is t as it is saved: its cover URL without credentials (#335).
func stripTrackAuth(t providers.Track) providers.Track {
	t.CoverURL = providers.StripURLAuth(t.CoverURL, t.Provider == "subsonic")
	return t
}

func isNASTrackRef(ref trackRef) bool {
	return isNASTrack(ref.track.Provider, ref.track.ID) || ref.session == nasScope
}

// dropServers forgets the rows and lists of the WebDAV and NAS servers in gone
// (removed, or moved to another address): such an ID answers 404 and is browsed
// again.
func (g *tidalGateway) dropServers(gone map[string]bool) {
	if g == nil {
		return
	}
	g.mu.Lock()
	changed := false
	for id, ref := range g.tracks {
		if _, server, ok := rowServer(ref.track); ok && gone[server] {
			delete(g.ids, refKey(ref))
			delete(g.tracks, id)
			delete(g.trackSeen, id)
			changed = true
		}
	}
	for id, ref := range g.lists {
		_, isServer := kindOfProvider(ref.provider)
		if server, _, named := splitServerID(ref.list.ID); isServer && named && gone[server] {
			delete(g.lists, id)
			delete(g.listSeen, id)
			changed = true
		}
	}
	g.mu.Unlock()
	if changed {
		g.saveTracks()
	}
}

func isNASListRef(ref playlistRef) bool {
	return ref.provider == nasScope || (ref.provider == localProvider && strings.HasPrefix(ref.list.ID, "nas\x00"))
}

// Browse state is bounded. When full, the least recently used tenth is
// dropped; IDs keep increasing so a stale ID never names a different track.
// The track bound holds two of the largest accepted playlists, so a listing
// never evicts its own tracks.
const (
	maxPlaylistTracks = 20000
	maxLists          = 10000
	maxTracks         = 2 * maxPlaylistTracks
)

// evict must be called with g.mu held.
func evict[K comparable](seen map[K]int64, limit int, drop func(K)) {
	if len(seen) <= limit {
		return
	}
	keys := make([]K, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool { return seen[keys[a]] < seen[keys[b]] })
	for _, k := range keys[:len(keys)-limit*9/10] {
		drop(k)
		delete(seen, k)
	}
}

func newTidalGateway(s *Server) *tidalGateway {
	g := &tidalGateway{browse: newBrowseCache(s.cfg.StateDir), artURLs: map[string]string{}, artCache: map[string][]byte{}, s: s, catalog: &providers.Deezer{BaseURL: s.cfg.DeezerURL, HTTP: s.cfg.HTTP}, mux: http.NewServeMux(), ids: map[string]int64{}, tracks: map[int64]trackRef{}, lists: map[string]playlistRef{}, albums: map[int64]albumRef{}, albumIDs: map[string]int64{}, trackSeen: map[int64]int64{}, listSeen: map[string]int64{}, albumSeen: map[int64]int64{}}
	g.searches = newSearchCache()
	loaded := g.rbxLoadedIDs
	rbxLoadedProvider.Store(&loaded)
	g.seedFromStreamingAccounts()
	_ = g.realAuth()
	s.stemsMu.Lock()
	root := s.stemsRoot // New's start-up read of nas.json
	s.stemsMu.Unlock()
	g.loadTracks(root, !s.slotUnknown.Load())
	g.mux.HandleFunc("POST /au/oauth2/device_authorization", g.deviceAuthorization)
	g.mux.HandleFunc("POST /au/oauth2/token", g.token)
	g.mux.HandleFunc("POST /v1/enginex/login", s.loginStart)
	g.mux.HandleFunc("GET /v1/enginex/login", s.loginStatus)
	g.mux.HandleFunc("GET /v1/enginex/login/qr", s.loginQR)
	g.mux.HandleFunc("GET /v1/enginex/console-qr", s.consoleQR)
	g.mux.HandleFunc("GET /v1/enginex/boot", s.bootGet)
	g.mux.HandleFunc("POST /v1/enginex/boot/ready", s.bootReady)
	s.registerAppleMusicHelper(g.mux, "/v1/enginex/applemusic")
	g.mux.HandleFunc("GET /v1/enginex/ui", s.uiStatus)
	g.mux.HandleFunc("POST /v1/enginex/ui-busy", s.handleUIBusy)
	g.mux.HandleFunc("POST /v1/enginex/load-row", g.handleLoadRow)
	g.mux.HandleFunc("POST /v1/enginex/mic-fx/tempo", s.micFXTempo)
	g.mux.HandleFunc("GET /v1/enginex/audio-xruns", s.audioXruns)
	g.mux.HandleFunc("POST /v1/enginex/library/analyze", s.handleLibraryAnalyze)
	g.mux.HandleFunc("GET /v1/enginex/library/analyze/{id}", s.handleLibraryAnalyzeStatus)
	g.mux.HandleFunc("GET /v1/enginex/library/analyze", s.handleLibraryAnalyzeCount)
	g.mux.HandleFunc("POST /v1/enginex/analyzer/deck-state", s.serveAnalyzerDeckState)
	g.mux.HandleFunc("GET /v1/enginex/settings-copy", s.settingsCopyStatus)
	g.mux.HandleFunc("POST /v1/enginex/settings-copy", s.settingsCopyControl)
	g.mux.HandleFunc("POST /v1/enginex/settings-copy/prestart", s.settingsCopyPrestart)
	g.mux.HandleFunc("GET /v1/enginex/deck-share", s.deckShareStatus)
	g.mux.HandleFunc("POST /v1/enginex/deck-share", s.deckShareControl)
	g.mux.HandleFunc("GET /v1/enginex/update", s.update)
	g.mux.HandleFunc("POST /v1/enginex/ui", s.uiUpdate)
	g.mux.HandleFunc("POST /v1/enginex/remote-load", s.remoteLoadPoll)
	g.mux.HandleFunc("GET /v1/enginex/views", s.viewsGet)
	g.mux.HandleFunc("POST /v1/enginex/views", s.viewsPost)
	g.mux.HandleFunc("POST /v1/enginex/rekordbox/nav", g.rbxNavigate) // a folder row of the rekordbox browse (#434)
	g.mux.HandleFunc("GET /v1/enginex/rekordbox/list", g.rbxShownGet) // what the sort menu and column of its list need (#579)
	g.mux.HandleFunc("POST /v1/enginex/relocate", s.relocate)
	g.mux.HandleFunc("GET /v1/enginex/bpm", s.bpmConfigGet)
	g.mux.HandleFunc("POST /v1/enginex/bpm", s.bpmConfigPost)
	g.mux.HandleFunc("GET /v1/enginex/art", g.art)
	g.mux.HandleFunc("GET /v1/enginex/art/gen", g.artGenGet)
	g.mux.HandleFunc("GET /v1/enginex/hotcues", s.handleHotCues)
	g.mux.HandleFunc("POST /v1/enginex/hotcues", s.handleHotCues)
	g.mux.HandleFunc("POST /v1/enginex/track-metadata", s.handleTrackMetadata)
	g.mux.HandleFunc("GET /v1/enginex/bluetooth", s.handleBluetooth)
	g.mux.HandleFunc("POST /v1/enginex/bluetooth", s.handleBluetooth)
	g.mux.HandleFunc("GET /v1/enginex/nas", s.handleNASConfig)
	g.mux.HandleFunc("POST /v1/enginex/nas", s.handleNASConfig)
	g.mux.HandleFunc("POST /v1/enginex/nas/test", s.handleNASTest)
	g.mux.HandleFunc("GET /v1/enginex/servers/{kind}", s.handleServers)
	g.mux.HandleFunc("POST /v1/enginex/servers/{kind}", s.handleServers)
	g.mux.HandleFunc("GET /v1/enginex/mods", s.handleMods)
	g.mux.HandleFunc("POST /v1/enginex/mods", s.handleMods)
	g.mux.HandleFunc("POST /v1/enginex/mods/upload", s.handleModsUpload)
	g.mux.HandleFunc("GET /v1/enginex/ssh", s.handleSSH)
	g.mux.HandleFunc("POST /v1/enginex/ssh", s.handleSSH)
	// Every /v1/ path reaches this mux only (Server.ServeHTTP): a route
	// registered on s.mux alone answered with emptyPage (BH-GC2-3).
	g.mux.HandleFunc("GET /v1/enginex/unlock-gen2", s.handleUnlockGen2)
	g.mux.HandleFunc("POST /v1/enginex/unlock-gen2", s.handleUnlockGen2)
	g.mux.HandleFunc("POST /v1/enginex/uninstall-gen2", s.handleUninstallGen2)
	g.mux.HandleFunc("GET /v1/enginex/tailscale", s.handleTailscale)
	g.mux.HandleFunc("POST /v1/enginex/tailscale", s.handleTailscale)
	g.mux.HandleFunc("GET /v1/enginex/mounts", s.handleMounts)
	g.mux.HandleFunc("POST /v1/enginex/mounts", s.handleMounts)
	g.mux.HandleFunc("DELETE /v1/enginex/mounts", s.handleMounts)
	g.mux.HandleFunc("DELETE /v1/enginex/mounts/{id}", s.handleMounts)
	g.mux.HandleFunc("POST /v1/enginex/sampler/loop-to-pad", s.handleSamplerLoopToPad)
	g.mux.HandleFunc("POST /v1/enginex/rekordbox/writeback", s.handleRekordboxWriteback)
	g.mux.HandleFunc("POST /v1/enginex/library/save-queued", s.saveQueued)
	g.mux.HandleFunc("GET /v1/enginex/traktor", s.handleTraktorSettings)
	g.mux.HandleFunc("POST /v1/enginex/traktor", s.handleTraktorSettings)
	g.mux.HandleFunc("POST /v1/enginex/traktor/import", s.handleTraktorImport)
	g.mux.HandleFunc("POST /v1/enginex/media/prompt", s.handleMediaPrompt)
	g.mux.HandleFunc("GET /v1/enginex/media/prompt/wait", s.handleMediaPromptWait)
	g.mux.HandleFunc("POST /v1/enginex/media/prompt/reply", s.handleMediaPromptReply)
	g.mux.HandleFunc("GET /v1/enginex/media/read-only", s.handleMediaReadOnly)
	g.mux.HandleFunc("GET /v1/enginex/beatgrid/audit", s.handleBeatgridAudit)
	g.mux.HandleFunc("POST /v1/enginex/beatgrid/repair", s.handleBeatgridRepair)
	g.mux.HandleFunc("POST /v1/enginex/rekordbox/priority", s.handleRekordboxPriority)
	g.mux.HandleFunc("POST /v1/enginex/preview/read", s.handlePreviewRead)
	g.mux.HandleFunc("POST "+RekordboxOnDemandRoute, s.handleRekordboxOnDemand)
	g.mux.HandleFunc("POST "+RekordboxOnDemandFilledRoute, s.handleRekordboxOnDemandFilled)
	g.mux.HandleFunc("GET /v1/enginex/usb-audio", s.handleUSBAudio)
	g.mux.HandleFunc("POST /v1/enginex/usb-audio", s.handleUSBAudio)
	g.mux.HandleFunc("GET /v1/enginex/stems/source", g.stemsSource)
	g.mux.HandleFunc("GET /v1/enginex/stems/official", g.stemsOfficial)
	g.mux.HandleFunc("GET /v1/enginex/stems/local", g.stemsLocal)
	g.mux.HandleFunc("GET /v1/enginex/stems/streamed", g.stemsStreamed)
	g.mux.HandleFunc("GET /v1/enginex/stems/track-id", g.stemsTrackID)
	g.mux.HandleFunc("GET /v1/enginex/stems/requests/next", s.stemsDeckNext)
	g.mux.HandleFunc("POST /v1/enginex/stems/requests/result", s.stemsDeckResult)
	g.mux.HandleFunc("POST /v1/enginex/stems/requests/verify", s.stemsDeckVerify)
	g.mux.HandleFunc("POST /v1/enginex/stems/requests/player", s.stemsDeckPlayer)
	g.mux.HandleFunc("GET /v1/enginex/stems/sources", s.stemsSources)
	g.mux.HandleFunc("GET /v1/enginex/offline", s.handleOfflineOverview)
	g.mux.HandleFunc("GET /v1/enginex/offline/tracks", s.handleOfflineTracks)
	g.mux.HandleFunc("POST /v1/enginex/offline/remove", s.handleOfflineRemove)
	g.mux.HandleFunc("POST /v1/enginex/offline/download", s.handleOfflineDownload)
	g.mux.HandleFunc("POST /v1/enginex/offline/prepare", s.handleOfflinePrepare)
	g.mux.HandleFunc("GET /v1/enginex/relay", s.relayConfigGet)
	g.mux.HandleFunc("POST /v1/enginex/relay", s.relayConfigPost)
	g.mux.HandleFunc("GET /v1/enginex/prolink", s.prolinkGet)
	g.mux.HandleFunc("GET /v1/enginex/prolink/diag", s.prolinkDiagGet)
	g.mux.HandleFunc("POST /v1/enginex/prolink", s.prolinkPost)
	g.mux.HandleFunc("POST /v1/enginex/decks", s.decksPost)
	g.mux.HandleFunc("POST /v1/enginex/shadow/position-feed", s.shadowPositionFeedPost)
	g.mux.HandleFunc("POST /v1/enginex/trackgain", s.trackGainPost)
	g.mux.HandleFunc("GET /v1/enginex/trackgain/status", s.trackGainStatusGet)
	g.mux.HandleFunc("GET /v1/enginex/automix/song", s.autoMixSongGet)
	g.mux.HandleFunc("POST /v1/enginex/automix/fade", s.autoMixFadePost)
	g.mux.HandleFunc("GET /v1/enginex/dvs/status", s.dvsStatusGet)
	g.mux.HandleFunc("POST /v1/enginex/trackgain/backfill", s.trackGainBackfillPost)
	g.mux.HandleFunc("GET /v1/enginex/trackgain/backfill", s.trackGainBackfillGet)
	g.mux.HandleFunc("DELETE /v1/enginex/trackgain/backfill", s.trackGainBackfillDelete)
	g.mux.HandleFunc("POST /v1/enginex/decks/alive", s.decksAlive)
	g.mux.HandleFunc("GET /v1/enginex/clock", s.deckClockGet)
	g.mux.HandleFunc("POST /v1/enginex/clock", s.deckClockPost)
	g.mux.HandleFunc("GET /v1/enginex/shadow", s.shadowGet)
	g.mux.HandleFunc("GET /v1/enginex/consolesend", s.consoleSendGet)
	g.mux.HandleFunc("GET /v1/enginex/line-keep", s.serveLineKeep) // the file behind a deck's track, to load it again after a LINE switch
	g.mux.HandleFunc("GET /v1/enginex/shadow/display", s.shadowDisplayGet)
	g.mux.HandleFunc("GET /v1/enginex/shadow/waveform.png", s.shadowWaveformGet)
	g.mux.HandleFunc("GET /v1/enginex/shadow/artwork", s.shadowArtworkGet)
	g.mux.HandleFunc("GET /v1/enginex/debug/shadow", s.shadowDebugGet)
	g.mux.HandleFunc("POST /v1/enginex/debug/shadow", s.shadowDebugPost)
	g.mux.HandleFunc("GET /v1/enginex/broadcast", s.broadcastGet)
	g.mux.HandleFunc("POST /v1/enginex/broadcast", s.broadcastPost)
	g.mux.HandleFunc("POST /v1/enginex/broadcast/metadata", s.broadcastMetadataPost)
	g.mux.HandleFunc("GET /v1/enginex/tracklist", s.handleTracklist)
	g.mux.HandleFunc("POST /v1/enginex/tracklist", s.handleTracklist)
	g.mux.HandleFunc("GET /v1/ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("OK")) })
	g.mux.HandleFunc("GET /v1/sessions", g.session)
	g.mux.HandleFunc("GET /v1/users/{id}/subscription", g.subscription)
	g.mux.HandleFunc("POST /v1/users/{id}/clients/offline", g.authorizeOffline)
	g.mux.HandleFunc("DELETE /v1/users/{id}/clients/offline", g.authorizeOffline)
	g.mux.HandleFunc("GET /v1/users/{id}/playlists", g.playlists)
	g.mux.HandleFunc("GET /v1/users/{id}/favorites/playlists", g.playlists)
	g.mux.HandleFunc("GET /v1/users/{id}/favorites/tracks", g.favoriteTracks)
	g.mux.HandleFunc("GET /v1/users/{id}/favorites/albums", g.favoriteAlbums)
	g.mux.HandleFunc("GET /v1/albums/{id}/tracks", g.albumTracks)
	g.mux.HandleFunc("GET /v1/albums/{id}/items", g.albumTracks)
	g.mux.HandleFunc("GET /v1/playlists/{uuid}", g.playlist)
	g.mux.HandleFunc("GET /v1/playlists/{uuid}/tracks", g.playlistTracks)
	g.mux.HandleFunc("GET /v1/playlists/{uuid}/items", g.playlistTracks)
	g.mux.HandleFunc("GET /v1/search", g.search)
	g.mux.HandleFunc("GET /v1/tracks/{id}", g.trackInfo)
	g.mux.HandleFunc("GET /v1/tracks/{id}/playbackinfopostpaywall", g.playbackInfo)
	g.mux.HandleFunc("GET /v1/tracks/{id}/playbackinfopostpaywall/v4", g.playbackInfo)
	g.mux.HandleFunc("GET /v1/tracks/{id}/streamurl", g.streamURL)
	g.mux.HandleFunc("POST /v1/report/offlineplays", g.reportOfflinePlays)
	g.mux.HandleFunc("GET /v1/stream/{file}", g.stream)
	// Engine reads a category list as a JSON array and fails on anything else.
	// Beatport exposes Featured (Charts, Curated Playlists, Top 100) and Genres (#459);
	// other scopes keep returning empty arrays/pages.
	g.mux.HandleFunc("GET /v1/featured", g.categoryList)
	g.mux.HandleFunc("GET /v1/featured/{path}", g.categoryDetail)
	g.mux.HandleFunc("GET /v1/featured/{path}/playlists", g.categoryPlaylists)
	g.mux.HandleFunc("GET /v1/featured/{path}/tracks", g.categoryTracks)
	g.mux.HandleFunc("GET /v1/genres", g.categoryList)
	g.mux.HandleFunc("GET /v1/genres/{path}", g.categoryDetail)
	g.mux.HandleFunc("GET /v1/genres/{path}/playlists", g.categoryPlaylists)
	g.mux.HandleFunc("GET /v1/genres/{path}/tracks", g.categoryTracks)
	for _, category := range []string{"moods", "rising"} {
		g.mux.HandleFunc("GET /v1/"+category, func(w http.ResponseWriter, r *http.Request) { respond(w, []any{}) })
	}
	g.mux.HandleFunc("/v1/", g.emptyPage)
	return g
}

// emptyPage answers what this gateway has no content for (albums, artists,
// category items). Engine reports any body it cannot parse as "Failed to parse
// server response", which interrupts the browser, so every other /v1 path is a
// valid empty listing.
func (g *tidalGateway) emptyPage(w http.ResponseWriter, r *http.Request) {
	// The removed legacy route must stay an actual 404 instead of
	// falling through the generic TIDAL empty-page response.
	dead := string([]byte{'a', 'u', 't', 'o', 'm', 'i', 'x'})
	if r.URL.Path == "/v1/enginex/"+dead {
		http.NotFound(w, r)
		return
	}
	log.Printf("stream-sync: gateway has no content for %s %s", r.Method, r.URL.Path)
	respond(w, page(r, 100, []any{}))
}

var (
	// Real TIDAL API/auth requests are small JSON payloads (never audio files).
	// Bound headers and total duration so a stalled upstream returns 502 instead
	// of leaving Engine stuck waiting on track info.
	tidalProxyTimeout       = 45 * time.Second
	tidalProxyHeaderTimeout = 20 * time.Second
	// Keep manifest-phase cold downloads under Engine 5.3.0's 60 s curl timeout
	// so the deck receives a clean 502 instead of hanging on PreparingDownload.
	manifestFetchTimeout = 50 * time.Second
)

func (g *tidalGateway) closeIdleConnections() {
	g.mu.Lock()
	tr := g.proxyTransport
	g.mu.Unlock()
	if tr != nil {
		tr.CloseIdleConnections()
	}
}

type tidalRetryTransport struct {
	base    http.RoundTripper
	backoff time.Duration
}

func (t *tidalRetryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	idempotent := req.Method == http.MethodGet || req.Method == http.MethodHead
	tokenGrant := req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/oauth2/token") && req.GetBody != nil
	maxAttempts := 1
	if idempotent {
		maxAttempts = 2
	} else if tokenGrant {
		base = tidalGrantTransport{base}
		maxAttempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		out := req
		if attempt > 0 {
			if !sleepContext(req.Context(), t.backoff*time.Duration(attempt)) {
				if lastErr != nil {
					return nil, lastErr
				}
				return nil, req.Context().Err()
			}
			out = req.Clone(req.Context())
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				out.Body = body
			}
		}
		resp, err := base.RoundTrip(out)
		if err != nil {
			lastErr = err
			if attempt+1 < maxAttempts && req.Context().Err() == nil && (idempotent || errors.Is(err, errTidalNotSent)) {
				continue
			}
			return nil, err
		}
		// Only idempotent GET/HEAD requests may retry after receiving an HTTP
		// response. Rotating/single-use /oauth2/token grants must never retry on
		// 429/502/503/504 because the issuer may already have consumed the grant.
		if idempotent && attempt+1 < maxAttempts && isTransientUpstreamStatus(resp.StatusCode) {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
	return nil, errors.New("could not reach TIDAL")
}

// proxyToTidal passes a request on untouched when the deck is showing TIDAL itself,
// so Engine talks to TIDAL's own servers with its own login and playback.
// With elsewhere another service is open, and one TIDAL track loads (tidal_slot.go).
func (g *tidalGateway) proxyToTidal(w http.ResponseWriter, r *http.Request, clean string, elsewhere bool) {
	target := g.s.cfg.TidalAPIURL
	if target == "" {
		target = "https://api.tidal.com"
	}
	upstream := clean
	if rest, ok := strings.CutPrefix(clean, "/au"); ok {
		target = g.s.cfg.TidalAuthURL
		if target == "" {
			target = "https://auth.tidal.com"
		}
		upstream = "/v1" + rest
	}
	if strings.HasSuffix(r.URL.Path, "/") {
		upstream += "/"
	}
	base, err := url.Parse(target)
	if err != nil {
		fail(w, 500, errors.New("invalid upstream"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tidalProxyTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	isDeviceAuth := r.Method == http.MethodPost && clean == "/au/oauth2/device_authorization"
	if isDeviceAuth {
		// Media streaming disables the downstream write deadline. Unlike media,
		// a one-shot pairing request must not strand the dialog on a stalled issuer.
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
	}
	isRefreshGrant := r.Method == http.MethodPost && strings.HasSuffix(clean, "/oauth2/token") && r.Form.Get("grant_type") == "refresh_token"
	refreshTok := r.Form.Get("refresh_token")
	var refreshResponseReceived atomic.Bool
	if isRefreshGrant {
		if !g.mayAskWith(refreshTok) {
			tidalTemporarilyUnavailable(w, "never-send")
			return
		}
		// Durably persist the in-flight/uncertain marker BEFORE transmitting the
		// rotating grant so a mid-refresh crash or SIGKILL cannot replay a consumed
		// grant on restart. Fail closed if persistence fails.
		if err := g.markRefreshUncertain(refreshTok); err != nil {
			log.Print("stream-sync: could not persist TIDAL refresh marker")
			tidalTemporarilyUnavailable(w, "temporary")
			return
		}
	}
	transport := g.tidalOrder(r, clean, &tidalRetryTransport{base: g.tidalTransport(), backoff: tidalRetryBackoff})
	listing := tidalListRequest(r.Method, clean)
	number, loading := trackRequest(r.Method, clean)
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(out *httputil.ProxyRequest) {
			out.SetURL(base)
			out.Out.URL.Path, out.Out.URL.RawPath = upstream, ""
			out.Out.Host = base.Host
			if isDeviceAuth {
				out.Out.Header.Set("Accept-Encoding", "identity")
			} else if (listing || loading) && strings.Contains(out.Out.Header.Get("Accept-Encoding"), "gzip") {
				out.Out.Header.Set("Accept-Encoding", "gzip") // what readAlong reads
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if isDeviceAuth {
				// Pairing is unauthenticated. Its failures are not expired sessions.
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					return normalizeTidalPairing(resp)
				}
				return nil
			}
			if strings.HasSuffix(clean, "/oauth2/token") {
				if isRefreshGrant {
					refreshResponseReceived.Store(true)
				}
				oauthErr, saved, err := g.tokenResponse(resp, r.Form.Get("grant_type"), refreshTok, r.Form.Get("client_id"))
				if err != nil {
					if isRefreshGrant {
						// Unreadable answers stay in flight. Unstored rotations are spent.
						return fmt.Errorf("%v: %w", err, errTidalTransient)
					}
					return err
				}
				if isRefreshGrant {
					if resp.StatusCode == http.StatusOK {
						if !saved {
							// The answer did not publish a usable login.
							return errTidalTransient
						}
						// Confirmed safe outcome: the refreshed login is stored.
						return nil
					}
					// For rotating refresh_token grants, only a confirmed invalid_grant
					// (400/401) on a clean first attempt indicates session revocation;
					// normalize it to HTTP 401 to match the internal clear-and-401
					// contract. Any other non-200 reply (429/5xx ambiguity, invalid_client,
					// malformed 400, transient 401) keeps stored credentials, keeps the
					// pre-request marker, and returns non-logout 503.
					if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
						if oauthErr == "invalid_grant" {
							logTidalSignOut("revoked")
							resp.StatusCode = http.StatusUnauthorized
							resp.Status = fmt.Sprintf("%d %s", http.StatusUnauthorized, http.StatusText(http.StatusUnauthorized))
							return nil
						}
						logNonRevocationOAuthError(resp.StatusCode, oauthErr)
						return errTidalTransient
					}
					return errTidalTransient
				}
				return nil
			}
			// Handle session/token 401s without leaking transient Wi-Fi refresh
			// failures as 401: Engine's TidalAPI::handleErrors turns 401 + failed
			// refresh into StreamingLogoutEvent -> onLoggedOut -> unloadFromProvider,
			// ejecting all loaded TIDAL decks mid-playback (Forum #336 S10).
			sent := strings.TrimSpace(strings.TrimPrefix(resp.Request.Header.Get("Authorization"), "Bearer "))
			if resp.StatusCode < 300 {
				g.takeEngineLogin(sent)
			}
			if resp.StatusCode == http.StatusUnauthorized {
				b, readErr := io.ReadAll(io.LimitReader(resp.Body, 65537))
				resp.Body.Close()
				if readErr != nil || len(b) > 65536 {
					return errTidalTransient
				}
				resp.Body = io.NopCloser(bytes.NewReader(b))
				if isTidalSessionLogout401(b) {
					cur, state := g.loadRealAuth()
					if state == authStoreError {
						return errTidalTransient
					}
					if state == authStoreLoaded && (!isSyntheticTidalToken(cur.RefreshToken) || !isSyntheticTidalToken(cur.AccessToken)) {
						// Engine's own token was sent, not the stored one: it displaces nothing and is not tried again.
						own := !isSyntheticTidalToken(cur.AccessToken) && sent != cur.AccessToken
						if own {
							g.noteEngineToken(sent)
						}
						a, err := g.refreshRealAuth(r.Context(), sent)
						if err != nil {
							if errors.Is(err, errTidalAuthInvalid) {
								logTidalSignOut(tidalReason(err))
								return nil // genuine invalid_grant / confirmed missing refresh -> let Engine see 401
							}
							return err
						}
						for r.Method == http.MethodGet || r.Method == http.MethodHead {
							retry := resp.Request.Clone(r.Context())
							retry.Header.Set("Authorization", "Bearer "+a.AccessToken)
							next, err := transport.RoundTrip(retry)
							if err != nil {
								return errors.New("could not retry TIDAL request")
							}
							if next.StatusCode == http.StatusUnauthorized {
								nb, nextReadErr := io.ReadAll(io.LimitReader(next.Body, 65537))
								next.Body.Close()
								if nextReadErr != nil || len(nb) > 65536 {
									return errTidalTransient
								}
								next.Body = io.NopCloser(bytes.NewReader(nb))
								if isTidalSessionLogout401(nb) {
									if own { // the stored token has expired too: renew it once
										own = false
										if a, err = g.refreshRealAuth(r.Context(), a.AccessToken); err == nil {
											continue
										}
										if errors.Is(err, errTidalAuthInvalid) {
											logTidalSignOut(tidalReason(err))
											return nil
										}
										return err
									}
									// Replay after a fresh rotation still returned a session
									// 401 (or a bodyless HEAD 401 per RFC 9110 §9.3.2 where
									// track subStatus is unobservable): return non-logout 503
									// without looping or deleting the newly stored token pair.
									return errTidalTransient
								}
							}
							*resp = *next
							return nil
						}
						// Non-idempotent API request got a session 401 and we rotated to a
						// fresh token; return 503 so Engine stays logged in and keeps decks.
						return errTidalTransient
					}
					logTidalSignOut("no-grant") // no login is stored: TIDAL's own 401 goes to Engine
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if isDeviceAuth {
				w.Header().Set("Cache-Control", "no-store")
				fail(w, http.StatusBadGateway, errors.New("TIDAL pairing unavailable; check the connection and reopen TIDAL sign-in"))
				return
			}
			if isRefreshGrant && !refreshResponseReceived.Load() && !errors.Is(err, errTidalTransient) && errors.Is(err, errTidalNotSent) {
				// Confirmed pre-connect failure on every attempt: grant never reached upstream.
				g.clearUncertainIfGrant(refreshTok)
			}
			if errors.Is(err, errTidalTransient) || isRefreshGrant {
				tidalTemporarilyUnavailable(w, tidalReason(err))
				return
			}
			if errors.Is(err, errTidalSignIn) {
				g.tidalSignInNotice(w)
				return
			}
			log.Print("stream-sync: TIDAL upstream request failed")
			fail(w, 502, errors.New("could not reach TIDAL"))
		},
	}
	answer := proxy.ModifyResponse
	proxy.ModifyResponse = func(resp *http.Response) error {
		if elsewhere && isSyntheticTidalToken(g.realAuth().RefreshToken) {
			// The Engine DJ profile's login: only Engine renews it, with TIDAL open. A refresh here would throw it away.
			if out, err := signedOut(resp); out || err != nil {
				return cmp.Or(err, errTidalSignIn)
			}
		}
		if err := answer(resp); err != nil {
			return err
		}
		if elsewhere {
			if out, err := signedOut(resp); out || err != nil {
				return cmp.Or(err, errTidalSignIn)
			}
		} else if listing {
			g.noteTidalList(resp)
		}
		if loading {
			g.noteTidalLevel(number, resp)
		}
		return nil
	}
	proxy.ServeHTTP(w, r)
}

// labelWithBPM carries tempo and key to each list row. Engine's TIDAL client reads
// no tempo field, and it copies a list row's title to the deck when a track loads,
// so they travel in the copyright field, which it only keeps for the list. The track
// list QML moves them to its BPM and Key columns. Display text only: this reaches
// neither the beat grid nor the library.
func labelWithBPM(t providers.Track) string {
	label := providerLabels[gatewayProvider(t.Provider)]
	if t.BPM <= 0 {
		if t.Key != "" {
			return label + " [" + t.Key + "]"
		}
		return label
	}
	bpm := strconv.Itoa(int(math.Round(t.BPM)))
	if t.Provider == rekordboxScope {
		bpm = strconv.FormatFloat(t.BPM, 'f', -1, 64)
	}
	tempo := bpm + " BPM"
	if t.Key != "" {
		tempo += " " + t.Key
	}
	return label + " [" + tempo + "]"
}

// tidalNumericID hashes a name to an ID Engine can read: it parses them as signed
// 32-bit integers.
func tidalNumericID(name string) uint32 { return crc32.ChecksumIEEE([]byte(name)) & 0x7fffffff }

func isTidal(p string) bool { return strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/au/") }

// relayedFromOutside reports a request a tunnel on the deck carried in from elsewhere: it
// arrives from loopback, but with headers the tunnel's edge always adds and a caller cannot
// remove. Engine and the deck's own tools never send them.
func relayedFromOutside(r *http.Request) bool {
	for _, h := range []string{"Cf-Connecting-Ip", "Cf-Ray", "Cdn-Loop", "Tailscale-User-Login"} {
		if _, ok := r.Header[h]; ok {
			return true
		}
	}
	return false
}

// ServeHTTP folds the "/au//" and "/v1//" joins produced by the patched base
// URLs. The gateway has no console login, so only the deck itself may use it.
func (g *tidalGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() || relayedFromOutside(r) {
		if g.s != nil && isUIServicesRoute(path.Clean(r.URL.Path)) {
			g.s.failUI(w, 403, errors.New("the streaming gateway is local to the deck"))
		} else {
			fail(w, 403, errors.New("the streaming gateway is local to the deck"))
		}
		return
	}
	clean := path.Clean(r.URL.Path)
	if clean == migration.APIPrefix || strings.HasPrefix(clean, migration.APIPrefix+"/") {
		http.NotFound(w, r)
		return
	}
	if !isTidal(clean + "/") {
		http.NotFound(w, r)
		return
	}
	if !strings.HasPrefix(clean, "/v1/enginex/") && !strings.HasPrefix(clean, "/v1/stream/") {
		// Clone before changing headers or form bodies used by Engine.
		r = r.Clone(r.Context())
		form, err := g.captureAuth(r, clean)
		if err != nil {
			fail(w, 500, err)
			return
		}
		g.s.uiMu.Lock()
		v := g.s.loadUI()
		g.s.uiMu.Unlock()
		tidalOpen := v.Scope == "tidal" && slices.Contains(v.Sources, "tidal")
		// A load goes by whose track it is, not by the open service (ownRow). A gateway row must not become an authentication failure in an
		// unpaired TIDAL browser (#269), and a paired one plays TIDAL's track under a number both have when TIDAL listed it.
		toTidal := tidalOpen
		if id, load := trackRequest(r.Method, clean); load {
			start := clean == "/v1/tracks/"+strconv.FormatInt(id, 10)
			if start {
				w = &trackInfoWriter{ResponseWriter: w, row: func() any { return g.libraryTrack(r.Context(), id) }}
			}
			ref, own := g.ownRow(id)
			if own && ref.track.Provider == listNoticeProvider {
				fail(w, 404, errors.New("list notice is not audio"))
				return
			}
			number, own, err := g.settleRow(r.Context(), id, tidalOpen, start)
			log.Printf("stream-sync: load track=%d scope=%s step=request local=%t", id, v.Scope, own)
			toTidal = !own && (tidalOpen || g.hasRealAuth())
			if a := g.realAuth(); err == nil && toTidal && !tidalOpen && isSyntheticTidalToken(a.AccessToken) {
				_, err = g.stemsLogin(r.Context(), a.AccessToken) // renewed here: prepareRealAuth would answer a failure with a 401
			}
			if err != nil {
				log.Printf("stream-sync: load track=%d scope=%s step=owner: %v", id, v.Scope, err)
				g.failTidalLoad(w, err)
				return
			}
			if own || toTidal {
				g.noteLoad(id, toTidal)
			}
			if start {
				clean = "/v1/tracks/" + strconv.FormatInt(number, 10)
			}
		}
		if toTidal {
			// Only real TIDAL grants rotate tokens. Keep synthetic logins independent.
			if r.Method == http.MethodPost && strings.HasSuffix(clean, "/oauth2/token") {
				g.refreshMu.Lock()
				defer g.refreshMu.Unlock()
				parent := r.Context()
				if form.Get("grant_type") == "refresh_token" {
					// Finish storing a rotated token pair even if Engine times out mid-flight.
					parent = context.WithoutCancel(parent)
				}
				ctx, cancel := context.WithTimeout(parent, 30*time.Second)
				defer cancel()
				r = r.WithContext(ctx)
			}
			if !g.prepareRealAuth(w, r, clean, form) {
				return
			}
			r.Form = form
			g.notePlay(r, clean)
			g.proxyToTidal(w, r, clean, !tidalOpen)
			return
		}
	}
	u := *r.URL
	u.Path, u.RawPath = clean, ""
	r2 := r.Clone(r.Context())
	r2.URL = &u
	g.mux.ServeHTTP(w, r2)
}
func (g *tidalGateway) deviceAuthorization(w http.ResponseWriter, r *http.Request) {
	respond(w, map[string]any{"deviceCode": "enginex-local", "userCode": "ENGINEX", "verificationUri": lanHost() + ":8080", "verificationUriComplete": "http://" + lanHost() + ":8080", "expiresIn": 600, "interval": 1})
}
func (g *tidalGateway) token(w http.ResponseWriter, r *http.Request) {
	respond(w, map[string]any{"access_token": "enginex", "refresh_token": "enginex", "token_type": "Bearer", "expires_in": 86400, "user": map[string]any{"userId": 1, "countryCode": "US"}})
}
func (g *tidalGateway) session(w http.ResponseWriter, r *http.Request) {
	respond(w, map[string]any{
		"sessionId":   "enginex-session",
		"userId":      1,
		"countryCode": "US",
		"client": map[string]any{
			"id":                   1,
			"authorizedForOffline": true,
		},
	})
}
func (g *tidalGateway) authorizeOffline(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
func (g *tidalGateway) reportOfflinePlays(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
func (g *tidalGateway) subscription(w http.ResponseWriter, r *http.Request) {
	respond(w, map[string]any{"status": "ACTIVE", "subscription": map[string]any{"type": "PREMIUM_PLUS"}, "highestSoundQuality": "LOSSLESS"})
}

// sources returns ready sessions, restoring persisted owner logins after a
// restart so the deck works without opening the phone console first.
func (g *tidalGateway) sources() []*Session {
	return g.sourcesFor("")
}

// Tests may run a concurrent cloud-config mutation between provider restoration
// (outside s.mu) and session insertion (under s.mu).
var testSourcesForBeforeInsertHook func()

// A search only needs the selected service. Do not restore unrelated accounts
// (or their credentials) on its critical path.
func (g *tidalGateway) sourcesFor(scope string) []*Session {
	s := g.s
	// Restoring a login can refresh tokens over the network (ready), so it runs
	// outside s.mu; only the session map is touched under the lock.
	s.prune()
	s.mu.Lock()
	cloudGen := s.cloudCfgGen
	var restore []string
	var pendingAM []*Session
	for _, name := range loginServices {
		if scope != "" && name != scope {
			continue
		}
		owned := false
		for _, v := range s.sessions {
			if !v.Guest && v.Provider == name {
				owned = true
				if name == "applemusic" && !v.Ready && !s.ownerDeleted[name] {
					pendingAM = append(pendingAM, v)
				}
			}
		}
		if !(owned || s.ownerDeleted[name] || s.cloudOwnerClosing[name]) {
			restore = append(restore, name)
		}
	}
	s.mu.Unlock()
	for _, v := range pendingAM {
		if am, ok := v.p.(*providers.AppleMusic); ok && !am.Ready() && am.HelperConfig().URL != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			_ = am.ProbeHelper(ctx, 30*time.Second)
			cancel()
		}
		if ready(v.p) {
			s.mu.Lock()
			if !s.ownerDeleted[v.Provider] {
				v.Ready = true
			}
			s.mu.Unlock()
		}
	}
	type restored struct {
		name string
		p    providers.Provider
	}
	var found []restored
	for _, name := range restore {
		if p, err := s.makeProvider(name, false, ""); err == nil {
			if am, ok := p.(*providers.AppleMusic); ok && !am.Ready() && am.HelperConfig().URL != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
				_ = am.ProbeHelper(ctx, 30*time.Second)
				cancel()
			}
			if ready(p) {
				found = append(found, restored{name, p})
			}
		}
	}
	if testSourcesForBeforeInsertHook != nil {
		testSourcesForBeforeInsertHook()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range found {
		if isCloud(f.name) && s.cloudCfgGen != cloudGen {
			continue
		}
		owned := s.ownerDeleted[f.name] || s.cloudOwnerClosing[f.name]
		for _, v := range s.sessions {
			owned = owned || (!v.Guest && v.Provider == f.name)
		}
		if owned || len(s.sessions) >= 16 {
			continue
		}
		id := providers.RandomID()
		s.sessions[id] = &Session{ID: id, Provider: f.name, Ready: true, p: f.p, tracks: map[string]providers.Track{}, expires: time.Now().Add(8 * time.Hour)}
	}
	var out []*Session
	for _, v := range s.sessions {
		if v.Ready && (!isCloud(v.Provider) || ready(v.p)) && (scope == "" || v.Provider == scope) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Provider != b.Provider {
			return providerOrder[a.Provider] < providerOrder[b.Provider]
		}
		if a.Guest != b.Guest {
			return !a.Guest
		}
		return a.ID < b.ID
	})
	return out
}
func ready(p providers.Provider) bool {
	switch v := p.(type) {
	case *providers.Cloud:
		return v.Ready()
	case *providers.Spotify:
		return v.HasToken() || v.HasStoredCredentials() || v.HasLinks()
	case *providers.Netease:
		return v.LoggedIn()
	case *providers.Deezer:
		return v.Ready()
	case *providers.SoundCloud:
		// Searching needs no account, so only a bound profile or a user's token is a
		// login: until then the deck still offers the QR code.
		return v.UserID != 0 || v.Token != ""
	case *providers.Beatport:
		return v.Ready()
	case *providers.AppleMusic:
		return v.Ready()
	}
	return false
}
func (g *tidalGateway) sessionByID(id string) *Session {
	g.s.prune()
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.s.sessions[id]
}

// eachWait is how long a page waits for a service. A variable for tests.
var eachWait = 15 * time.Second

// each runs fn for every input concurrently and keeps the successful results in
// input order. One provider failing must not empty the deck's browser.
func each[T, R any](ctx context.Context, in []T, fn func(context.Context, T) ([]R, error)) [][]R {
	ctx, cancel := context.WithTimeout(ctx, eachWait)
	defer cancel()
	out := make([][]R, len(in))
	var wg sync.WaitGroup
	for i, v := range in {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					log.Printf("gateway: provider panic: %v", r)
				}
			}()
			r, err := fn(ctx, v)
			out[i] = r
			if err != nil {
				log.Printf("stream-sync: gateway source failed: %v", err)
			}
		}()
	}
	wg.Wait()
	return out
}
func (g *tidalGateway) addPlaylist(ref playlistRef) string { return g.addPlaylistAt(ref, 0) }

// addPlaylistAt is addPlaylist for a list from a NAS listing begun at NAS generation
// listing-1 (0: not from one). It keeps no list and returns "" if the NAS changed since.
func (g *tidalGateway) addPlaylistAt(ref playlistRef, listing uint64) string {
	id := uuid.NewSHA1(tidalNS, []byte(owner(ref.session, ref.guest)+"\x00"+ref.provider+"\x00"+ref.list.ID)).String()
	g.mu.Lock()
	defer g.mu.Unlock()
	if listing != 0 && g.s != nil && listing-1 != g.s.jobs.NASGen() {
		return ""
	}
	old, had := g.lists[id]
	g.lists[id] = ref
	if !had || old != ref {
		g.journal.list(id)
	}
	g.changed(!had || old != ref)
	g.seq++
	g.listSeen[id] = g.seq
	evict(g.listSeen, maxLists, func(id string) { delete(g.lists, id); g.journal.compact = true })
	return id
}
func (g *tidalGateway) list(id string) (playlistRef, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ref, ok := g.lists[id]
	if ok {
		g.seq++
		g.listSeen[id] = g.seq
	}
	return ref, ok
}

func albumKey(ref albumRef) string {
	return owner(ref.session, ref.guest) + "\x00" + ref.provider + "\x00" + ref.listID
}

func (g *tidalGateway) addAlbum(ref albumRef) int64 {
	key := albumKey(ref)
	g.mu.Lock()
	defer g.mu.Unlock()
	id := g.albumIDs[key]
	if id == 0 {
		id = int64(tidalNumericID(key))
		if id == 0 {
			id = 1
		}
		for {
			existing, taken := g.albums[id]
			if !taken || existing == ref {
				break
			}
			id++
			if id > 1<<31-1 {
				id = 1
			}
		}
		g.albumIDs[key] = id
	}
	old, had := g.albums[id]
	g.albums[id] = ref
	if !had || old != ref {
		g.journal.album(id)
	}
	g.changed(!had || old != ref)
	g.seq++
	g.albumSeen[id] = g.seq
	evict(g.albumSeen, maxLists, func(id int64) {
		r := g.albums[id]
		delete(g.albumIDs, albumKey(r))
		delete(g.albums, id)
		g.journal.compact = true
	})
	return id
}

func (g *tidalGateway) album(id int64) (albumRef, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ref, ok := g.albums[id]
	if ok {
		g.seq++
		g.albumSeen[id] = g.seq
	}
	return ref, ok
}

func (g *tidalGateway) dropAppleMusicBrowse(sessionID string) {
	if g == nil || g.browse == nil || sessionID == "" {
		return
	}
	for _, whose := range []string{sessionID, cloudCacheSession(sessionID, g.s.appleMusic)} {
		g.browse.drop(browseKey("applemusic", whose, "lists", ""))
		g.browse.drop(browseKey("applemusic", whose, "tracks", providers.AppleMusicLikedID))
	}
}

// addTrack assigns stable positive IDs per source track, kept across restarts.
func (g *tidalGateway) addTrack(ref trackRef) int64 {
	httpsCover(&ref.track)
	src := "" // a rekordbox row's cover has its own keys: it never replaces a service's
	if ref.track.Provider == rekordboxScope {
		src = rekordboxScope
	} else { // only the gateway's own rekordbox rows reach a computer
		for _, p := range []*string{&ref.track.CoverURL, &ref.track.ThumbURL} {
			if strings.HasPrefix(*p, rbxCoverScheme) {
				*p = ""
			}
		}
	}
	key := refKey(ref)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.s != nil {
		ref.gen = g.s.jobs.NASGen()
	}
	if ref.listing != 0 && ref.listing-1 != ref.gen {
		return 0 // no row: the NAS changed while its listing ran (#335)
	}
	id := g.ids[key]
	if id == 0 {
		id = g.nextID()
		g.ids[key] = id
	} else if ref.track.Provider == webdavScope && ref.track.DurationMS == 0 {
		if prev, ok := g.tracks[id]; ok && prev.track.DurationMS > 0 {
			ref.track.DurationMS = prev.track.DurationMS
		}
	}
	old, had := g.tracks[id]
	g.tracks[id] = ref
	row := !had || !sameSavedRow(old, ref)
	if row {
		g.journal.track(id)
	}
	g.changed(row)
	if address := thumbURL(ref.track); address != "" {
		if len(g.artURLs) > maxTracks {
			g.artURLs = map[string]string{}
		}
		learnt := false
		for _, k := range []string{artKey(src, ref.track.Title, ref.track.Artist), artKey(src, ref.track.Title, "")} {
			if g.artURLs[k] != address {
				g.artURLs[k], learnt = address, true
			}
		}
		if learnt {
			g.artGen.Add(1)
		}
	}
	g.seq++
	g.trackSeen[id] = g.seq
	evict(g.trackSeen, maxTracks, func(id int64) {
		if k := refKey(g.tracks[id]); g.ids[k] == id {
			delete(g.ids, k)
		}
		delete(g.tracks, id)
		g.journal.compact = true
	})
	return id
}
func artKey(src, title, artist string) string { return src + "\x00" + title + "\x00" + artist }

// thumbURL asks each service for its small size, so a list stays quick and light.
func thumbURL(t providers.Track) string {
	if t.ThumbURL != "" {
		return t.ThumbURL
	}
	address := strings.Replace(t.CoverURL, "?param=500y500", "?param=120y120", 1)
	address = strings.Replace(address, "/500x500-", "/120x120-", 1)
	return strings.Replace(address, "-t500x500.", "-t120x120.", 1)
}

const (
	maxArtEntries    = 64
	maxArtBytes      = 512 << 10
	maxArtCacheBytes = 4 << 20
	// The hook hex-encodes staged covers in one SQLite statement; keep that
	// statement below SQLite's default 1,000,000-byte SQL limit.
	maxStagedArtBytes = 480 << 10
)

// art serves a list row's thumbnail, keeping the most recently fetched in memory.
func (g *tidalGateway) art(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	order := []string{"", rekordboxScope} // the browsed source's cover first
	if g.s.scope() == rekordboxScope {
		order = []string{rekordboxScope, ""}
	}
	address := ""
	g.mu.Lock()
	for _, src := range order {
		if address = g.artURLs[artKey(src, q.Get("song"), q.Get("artist"))]; address == "" {
			address = g.artURLs[artKey(src, q.Get("song"), "")]
		}
		if address != "" {
			break
		}
	}
	g.mu.Unlock()
	wait := artLate
	if q.Get("wait") != "" {
		wait = artFetchMost
	}
	data := g.artSoon(r.Context(), address, wait)
	if data == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Write(data)
}

// artGenGet is how many times a title got a cover it did not have (artGen). A list
// remembers the rows the gateway answered 404 for and asks for them again only when
// this moved (the UI pack's AlbumArt.qml, scRowArt): Engine makes a list's rows again
// at every refresh, and each ask of a row with no cover was a request and a log line.
func (g *tidalGateway) artGenGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, "{\"gen\":%d}\n", g.artGen.Load())
}

// artClient pools connections: a list opens a dozen covers from one CDN at once. No
// redirect carries a Referer, and a cover URL that carries a credential (a signed NAS
// cover, marked by artBytes) follows redirects only within its own origin (#335).
var artClient = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 8
	return &http.Client{Timeout: 6 * time.Second, Transport: t, CheckRedirect: providers.CheckRedirect(false, nil)}
}()

// artLate is how long a row waits for its cover. The screen loads eight pictures at a time, those of the shadow decks among them, and a slow
// cover server held all eight places, six seconds each. A deck whose cover was not there in that time asks once more with wait=1 (scDeckArtUrl):
// nothing makes a deck ask again as a list's rows do, and a track stays for minutes, so it gets the cover whenever the fetch ends.
var artLate = 1500 * time.Millisecond

const artFetchMost = 10 * time.Second // the longest a fetch goes on

type artFetch struct {
	done chan struct{}
	data []byte
	late bool // a row was told there is none (404)
}

// artSoon is artBytes for a picture on screen: a cover that takes longer than wait goes on being fetched, once however many rows ask, and
// moves artGen when it has come, so the rows that were told there is none ask again.
func (g *tidalGateway) artSoon(ctx context.Context, address string, wait time.Duration) []byte {
	if address == "" {
		return nil
	}
	g.artMu.Lock()
	data, f := g.artCache[address], g.artUnderWay[address]
	if data == nil && f == nil {
		f = &artFetch{done: make(chan struct{})}
		if g.artUnderWay == nil {
			g.artUnderWay = map[string]*artFetch{}
		}
		g.artUnderWay[address] = f
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), artFetchMost)
			defer cancel()
			data := g.artBytes(ctx, address)
			g.artMu.Lock()
			f.data = data
			delete(g.artUnderWay, address)
			late := f.late && data != nil
			g.artMu.Unlock()
			close(f.done)
			if late {
				g.artGen.Add(1)
			}
		}()
	}
	g.artMu.Unlock()
	if data != nil {
		return data
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-f.done:
		return f.data
	case <-ctx.Done():
		return nil
	case <-t.C:
	}
	g.artMu.Lock()
	defer g.artMu.Unlock()
	f.late = true
	return f.data // it may have come in this moment
}

// artBytes is the cover at address (https, the configured NAS's own origin, or a
// rekordbox computer's), from memory or fetched; nil on any failure.
func (g *tidalGateway) artBytes(ctx context.Context, address string) []byte {
	rbx := strings.HasPrefix(address, rbxCoverScheme)
	if !rbx && !strings.HasPrefix(address, "https://") && !g.s.onNASOrigin(address) {
		return nil
	}
	g.artMu.Lock()
	data := g.artCache[address]
	g.artMu.Unlock()
	if data != nil {
		return data
	}
	if rbx {
		data = g.rbxArt(ctx, address)
	} else {
		signed := g.s.nasAuthorize(address) // a saved row's NAS cover holds no credentials (#335)
		data = fetchArt(credentialContext(ctx, signed), signed)
	}
	if data == nil {
		return nil
	}
	g.artMu.Lock()
	defer g.artMu.Unlock()
	if _, ok := g.artCache[address]; !ok {
		for len(g.artAge) > 0 && (len(g.artCache) >= maxArtEntries || g.artCacheBytes+len(data) > maxArtCacheBytes) {
			victim := g.artAge[0]
			g.artAge = append(g.artAge[:0], g.artAge[1:]...) // keep the backing array bounded
			if old, exists := g.artCache[victim]; exists {
				g.artCacheBytes -= len(old)
				delete(g.artCache, victim)
			}
		}
		if g.artCacheBytes < 0 || len(g.artCache) == 0 {
			g.artCacheBytes = 0
		}
		g.artCache[address] = data
		g.artAge = append(g.artAge, address)
		g.artCacheBytes += len(data)
	}
	return data
}

func (g *tidalGateway) clearArtCache() {
	if g == nil {
		return
	}
	g.artMu.Lock()
	clear(g.artCache)
	g.artAge = nil
	g.artCacheBytes = 0
	g.artMu.Unlock()
}

// credentialContext marks ctx (providers.WithCredential) when address carries a
// credential, so its redirects stay within its origin.
func credentialContext(ctx context.Context, address string) context.Context {
	if providers.StripURLAuth(address, true) != address {
		return providers.WithCredential(ctx)
	}
	return ctx
}

func fetchArt(ctx context.Context, address string) []byte {
	// Bound the whole wait (including admission). Cached art bypasses this
	// path, and a slow CDN does not hold the Link CPU/decode slot.
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if !networkCovers.take(ctx) {
		return nil
	}
	defer networkCovers.release()
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil
	}
	resp, err := artClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxArtBytes {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxArtBytes+1))
	if err != nil || ctx.Err() != nil || len(data) > maxArtBytes || networkCoverOversized(data) {
		return nil
	}
	return data
}

// prewarmArt fetches the first covers of a listing in the background so the rows
// and the jog wheel find them cached. One run at a time: a busy deck skips it.
func (g *tidalGateway) prewarmArt(refs []trackRef) {
	if !g.warming.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer g.warming.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, ref := range refs[:min(len(refs), 12)] {
			// Never a rekordbox computer's cover: its session goes to the analysis prefetch first,
			// and another source's row naming one is not the gateway's own (addTrack drops it).
			if address := thumbURL(ref.track); !strings.HasPrefix(address, rbxCoverScheme) {
				g.artBytes(ctx, address)
			}
		}
	}()
}

// rbxCoverMagic heads <gateway id>.cover in the analysis cache: then the JPEG's SHA-1
// (20 bytes, Engine's AlbumArt.hash) and the JPEG.
const (
	rbxCoverMagic       = "RBXC1"
	stageAlbumArtBudget = 1200 * time.Millisecond
)

func touchCoverLoading() {
	mark := filepath.Join(rbxAnalysisDir, ".cover-loading")
	if err := os.MkdirAll(rbxAnalysisDir, 0o755); err != nil {
		return
	}
	now := time.Now()
	if os.Chtimes(mark, now, now) != nil {
		_ = os.WriteFile(mark, nil, 0o644)
	}
}

// wheelCoverURL asks NetEase for a JPEG. One cover in four comes as a PNG under a JPEG's name otherwise, some of them larger
// than maxArtBytes, and the jog wheel had none (#584). Seen at its cover server on 2026-12-26.
func wheelCoverURL(address string) string {
	if u, err := url.Parse(address); err != nil || !strings.HasSuffix(u.Hostname(), ".music.126.net") {
		return address
	}
	return strings.Replace(address, "?param=500y500", "?imageView&thumbnail=500y500&type=jpg", 1)
}

// wheelJPEG makes a JPEG of a picture that is none, whatever its name says (#584); nil when that cannot be. A picture that is
// broken or too large is decoded once: the stages of a load and its retries ask up to six times.
func (g *tidalGateway) wheelJPEG(ctx context.Context, data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	sum := sha1.Sum(data)
	g.coverRetryMu.Lock()
	_, refused := g.coverRefused[sum]
	g.coverRetryMu.Unlock()
	if refused {
		return nil
	}
	out := decodeLinkCover(ctx, data)
	if len(out) > 0 && len(out) <= maxStagedArtBytes {
		return out
	}
	if ctx.Err() == nil { // out of time says nothing about the picture
		g.coverRetryMu.Lock()
		if g.coverRefused == nil || len(g.coverRefused) >= maxRefusedCovers {
			g.coverRefused = map[[sha1.Size]byte]struct{}{}
		}
		g.coverRefused[sum] = struct{}{}
		g.coverRetryMu.Unlock()
	}
	return nil
}

const maxRefusedCovers = 512

func (g *tidalGateway) coverStaged(id int64) bool {
	if id <= 0 {
		return false
	}
	st, err := os.Stat(filepath.Join(rbxAnalysisDir, strconv.FormatInt(id, 10)+".cover"))
	return err == nil && st.Mode().IsRegular() && st.Size() > int64(len(rbxCoverMagic)+sha1.Size)
}

func (g *tidalGateway) shouldStageAlbumArtSync(ref trackRef) bool {
	address := ref.track.CoverURL
	if address == "" && ref.file == "" {
		address = thumbURL(ref.track)
	}
	return address != "" && !strings.HasPrefix(address, rbxCoverScheme)
}

// stageAlbumArt leaves a streaming track's cover for the row Engine inserted into stm.db:
// the picture as an Artwork file, and <gateway id>.cover for the UI hook to set on
// Engine's own connection. Engine writes the row as hash "image://streaming/" with no
// image and never reads the file's embedded picture for a row that already has an
// AlbumArt id, so the jog wheel (GET_ALBUM_ART) shows nothing. stream-sync used to
// UPDATE stm.db itself: Engine takes no lock on its library, and a deck's stm.db ended
// up with one track's analysis inside another's (LEFT, 2026-11-18).
// Returns true when <id>.cover is staged on disk (including if already identical).
func (g *tidalGateway) stageAlbumArt(ctx context.Context, id int64, t providers.Track) bool {
	address := t.CoverURL
	if address == "" {
		address = thumbURL(t)
	}
	data := g.artBytes(ctx, wheelCoverURL(address))
	if data == nil && wheelCoverURL(address) != address {
		data = g.artBytes(ctx, address)
	}
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8}) {
		data = g.wheelJPEG(ctx, data)
	}
	if len(data) < 3 || len(data) > maxStagedArtBytes || data[0] != 0xff || data[1] != 0xd8 { // Engine's Artwork files are JPEG
		return false
	}
	sum := sha1.Sum(data)
	lib := filepath.Join(shadowDataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library")
	if _, err := os.Stat(filepath.Join(lib, "Database2", "stm.db")); err != nil {
		return false
	}
	file := filepath.Join(lib, "Artwork", base64.RawURLEncoding.EncodeToString(sum[:])+".jpg")
	if _, err := os.Stat(file); err != nil {
		if os.MkdirAll(filepath.Dir(file), 0o755) != nil {
			return false
		}
		tmp := file + ".part"
		if os.WriteFile(tmp, data, 0o644) != nil || os.Rename(tmp, file) != nil {
			os.Remove(tmp)
			return false
		}
	}
	staged := append(append([]byte(rbxCoverMagic), sum[:]...), data...)
	out := filepath.Join(rbxAnalysisDir, strconv.FormatInt(id, 10)+".cover")
	if old, _ := os.ReadFile(out); bytes.Equal(old, staged) {
		touchCoverLoading()
		return true
	}
	if os.MkdirAll(rbxAnalysisDir, 0o755) == nil && rbxWriteCache(out, staged) {
		touchCoverLoading()
		log.Printf("stream-sync: cover staged for track %d", id)
		return true
	}
	return false
}

// stageAlbumArtSync stages <id>.cover within budget before returning playback
// metadata to Engine so first-load jog-wheel cover reads succeed immediately.
// When warmArt already cached the JPEG in memory, this finishes in <2ms. On a
// cold timeout or transient fetch failure it falls back to stageAlbumArtLater.
func (g *tidalGateway) stageAlbumArtSync(ctx context.Context, id int64, t providers.Track, budget time.Duration) bool {
	address := t.CoverURL
	if address == "" {
		address = thumbURL(t)
	}
	if address == "" || strings.HasPrefix(address, rbxCoverScheme) {
		return false
	}
	lib := filepath.Join(shadowDataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library")
	if _, err := os.Stat(filepath.Join(lib, "Database2", "stm.db")); err != nil {
		return false
	}
	if budget <= 0 {
		budget = stageAlbumArtBudget
	}
	tctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if g.stageAlbumArt(tctx, id, t) {
		return true
	}
	if ctx.Err() == nil {
		g.stageAlbumArtLater(id, t)
	}
	return false
}

// stageAlbumArtAhead begins stageAlbumArtSync while the song itself is still being fetched, so that the two do not take their time one after
// the other. The answer waits with the function it gives back.
func (g *tidalGateway) stageAlbumArtAhead(ctx context.Context, id int64, ref trackRef) (wait func()) {
	if !g.shouldStageAlbumArtSync(ref) {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.stageAlbumArtSync(ctx, id, ref.track, stageAlbumArtBudget)
	}()
	return func() { <-done }
}

// httpsCover upgrades http:// cover links (NetEase serves them on both): the
// cover embed and the thumbnail proxy accept https only. A NAS track's cover keeps
// its scheme: it is a URL of the NAS the DJ configured, its credentials go to that
// exact origin only, and https on an http NAS's address can be another service (#335).
func httpsCover(t *providers.Track) {
	if isNASProvider(t.Provider) {
		return
	}
	for _, p := range []*string{&t.CoverURL, &t.ThumbURL} {
		if rest, ok := strings.CutPrefix(*p, "http://"); ok {
			*p = "https://" + rest
		}
	}
}

func tidalTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000-0700") }
func playlistJSON(id, title, description string, count int) map[string]any {
	now := tidalTime(time.Now())
	return map[string]any{"uuid": id, "title": title, "numberOfTracks": count, "numberOfVideos": 0, "description": description, "duration": 0, "lastUpdated": now, "created": now, "type": "USER", "publicPlaylist": false, "url": "http://enginex.lan:8080", "image": "", "squareImage": "", "popularity": 0}
}
func (g *tidalGateway) refJSON(id string, ref playlistRef) map[string]any {
	if _, server := kindOfProvider(ref.provider); server || isPeerServerProvider(ref.provider) || ref.provider == listNoticeProvider || ref.provider == rekordboxScope || ref.provider == nasScope {
		return playlistJSON(id, ref.list.Title, "", ref.list.Count)
	}
	label := providerLabels[ref.provider]
	return playlistJSON(id, ref.list.Title, label+" 歌单，经 EngineX OS 下载播放", ref.list.Count)
}
func page(r *http.Request, def int, items []any) map[string]any {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		limit = def
	}
	offset = max(0, min(offset, len(items)))
	end := min(len(items), offset+min(limit, 10000))
	return map[string]any{"limit": limit, "offset": offset, "totalNumberOfItems": len(items), "items": items[offset:end]}
}
func (g *tidalGateway) playlists(w http.ResponseWriter, r *http.Request) {
	scope := g.s.scope()
	if scope == rekordboxScope { // a computer on the link: no service login to restore first
		g.rbxPlaylistsPage(w, r)
		return
	}
	if scope == nasScope {
		g.nasPlaylistsPage(w, r)
		return
	}
	if _, _, ok := serverScopeOf(scope); ok {
		g.serverPlaylistsPage(w, r, scope)
		return
	}
	if isPeerServerScope(scope) {
		g.peerServerPlaylistsPage(w, r, scope)
		return
	}
	sessions := []*Session{}
	for _, v := range g.sources() {
		if v.Provider == scope {
			sessions = append(sessions, v)
		}
	}
	// The services are asked at the same time and share one limit, so the drives' lists of OmniSource never stand behind several of them.
	services, cancel := context.WithTimeout(r.Context(), eachWait)
	defer cancel()
	g.askTogether(services, scope)
	var failedMu sync.Mutex
	failed := map[*Session]error{}
	lists := each(services, sessions, func(ctx context.Context, v *Session) ([]providers.Playlist, error) {
		l, err := g.browseLists(ctx, v)
		if err != nil {
			failedMu.Lock()
			failed[v] = err
			failedMu.Unlock()
		}
		return l, err
	})
	favorites := strings.HasSuffix(r.URL.Path, "/favorites/playlists")
	items := []any{}
	var partialErr error
	partialProvider := scope
	markPartial := func(provider string, err error) {
		if err != nil && (partialErr == nil || errors.Is(err, providers.StatusError(401)) || errors.Is(err, providers.StatusError(403))) {
			partialProvider, partialErr = provider, err
		}
	}
	add := func(v map[string]any) {
		if favorites {
			// Favourites wrap the playlist in "item"; flat fields also satisfy flat parsers.
			flat := map[string]any{"item": v}
			for k, f := range v {
				flat[k] = f
			}
			v = flat
		}
		items = append(items, v)
	}
	if n := len(g.s.stemmed(scope)); n > 0 {
		add(playlistJSON(stemsListID(scope), "Stems", "", n))
	}
	lang := sync.OnceValue(g.uiLang)
	for i, v := range sessions {
		if err := failed[v]; err != nil && len(lists[i]) == 0 {
			add(playlistJSON(hintPlaylist, sourceFailedTitle(g.uiLang(), v.Provider, err), err.Error(), 0))
		} else {
			markPartial(v.Provider, err)
		}
		for _, p := range lists[i] {
			ref := playlistRef{v.ID, v.Provider, p, v.Guest}
			add(g.namedJSON(g.addPlaylist(ref), ref, lang))
		}
	}
	// Deezer's public charts need no login; the others explain how to log in.
	if scope == "deezer" {
		var chartErr error
		defaults := each(services, []*providers.Deezer{g.catalog}, func(ctx context.Context, d *providers.Deezer) ([]providers.Playlist, error) {
			data, err := g.browseCharts(ctx, d)
			chartErr = err
			return data.Lists, err
		})
		for _, p := range defaults[0] {
			ref := playlistRef{"", "deezer", p, false}
			add(g.refJSON(g.addPlaylist(ref), ref))
		}
		if len(defaults[0]) > 0 {
			markPartial("deezer", chartErr)
		}
	}
	if g.s.omniSource() && !favorites && scope != "applemusic" {
		provider, err := g.omniPlaylists(r.Context(), services, scope, add)
		markPartial(provider, err)
	}
	if scope != "deezer" && len(sessions) == 0 {
		add(playlistJSON(hintPlaylist, hintTitle(lang()), hintText(lang()), 0))
	}
	if scope == "beatport" && len(sessions) > 0 && len(items) == 0 && partialErr == nil {
		title, desc := g.beatportEmptyNotice(r.Context(), sessions)
		ref := playlistRef{provider: listNoticeProvider, list: providers.Playlist{ID: "beatport:empty", Title: title}}
		v := g.refJSON(g.addPlaylist(ref), ref)
		v["description"] = desc
		add(v)
	}
	if partialErr != nil {
		title, hint := g.incompleteMessage(partialProvider, partialErr)
		ref := playlistRef{provider: listNoticeProvider, list: providers.Playlist{ID: scope, Title: title}}
		v := g.refJSON(g.addPlaylist(ref), ref)
		v["description"] = hint
		add(v)
	}
	respond(w, page(r, 100, items))
}
func (g *tidalGateway) browseCharts(ctx context.Context, d *providers.Deezer) (browseData, error) {
	return g.browse.get(ctx, browseKey("deezer", "public", "charts", ""), func(ctx context.Context) (browseData, error) {
		lists, err := d.ChartPlaylists(ctx)
		return browseData{Lists: lists}, err
	})
}

// askTogether starts what a page of playlists asks the services besides the open one: Deezer's charts, and with OmniSource the other
// services. The page then asks for them in turn and finds them under way (browse.get shares a request). On Wi-Fi without internet each
// one waits about ten seconds for a name lookup, and the lists of the drives stood behind all of them in a row (#570).
func (g *tidalGateway) askTogether(ctx context.Context, scope string) {
	if scope == "deezer" && g.catalog != nil {
		go g.browseCharts(ctx, g.catalog)
	}
	if !g.s.omniSource() || scope == "applemusic" || scope == "deezer" {
		return
	}
	for _, v := range g.sources() {
		if v.Provider != scope {
			go g.browseLists(ctx, v)
		}
	}
}
func (g *tidalGateway) playlist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("uuid")
	if id == hintPlaylist {
		respond(w, playlistJSON(hintPlaylist, hintTitle(g.uiLang()), "", 0))
		return
	}
	if scope := g.s.scope(); isStemsListID(id, scope) {
		respond(w, playlistJSON(id, "Stems", "", len(g.s.stemmed(scope))))
		return
	}
	ref, ok := g.list(id)
	if !ok {
		err := errors.New("playlist not found")
		g.logPlaylistOpenFailure(r, http.StatusNotFound, id, nil, err)
		fail(w, http.StatusNotFound, err)
		return
	}
	respond(w, g.namedJSON(id, ref, g.uiLang))
}

func playlistOpenSession(ref *playlistRef) string {
	if ref == nil || ref.session == "" {
		return "none"
	}
	if ref.guest {
		return "guest"
	}
	return "owner"
}

func safeSourceLogID(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	if idx := strings.Index(raw, "://"); idx >= 0 {
		if u, err := url.Parse(raw); err == nil {
			raw = u.Path
		} else {
			rest := raw[idx+3:]
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				raw = rest[slash:]
			} else {
				raw = ""
			}
		}
	}
	base := path.Base(raw)
	if base == "" || base == "." || base == "/" {
		return "root"
	}
	return base
}

func playlistOpenSourceID(ref *playlistRef) string {
	if ref == nil {
		return "unresolved"
	}
	id := ref.list.ID
	if ref.provider == nasScope {
		return fmt.Sprintf("nas:%q", safeSourceLogID(id))
	}
	if k, ok := kindOfProvider(ref.provider); ok {
		return fmt.Sprintf("%s:%q", k.scope, safeSourceLogID(id))
	}
	if k, ok := kindOfPeerProvider(ref.provider); ok {
		if _, _, raw, ok := splitPeerServerScopedID(id); ok && isOpaquePeerPlaylistID(raw) {
			return fmt.Sprintf("link%s:%q", k.scope, raw)
		}
		return fmt.Sprintf("link%s:%q", k.scope, safeSourceLogID(id))
	}
	if ref.provider != localProvider {
		return safeSourceLogID(id)
	}
	parts := strings.Split(id, "\x00")
	if len(parts) == 1 {
		return "local"
	}
	switch parts[0] {
	case "nas", "mount", "djay":
		return fmt.Sprintf("%s:%q", parts[0], parts[len(parts)-1])
	default:
		return fmt.Sprintf("usb:%q", parts[len(parts)-1])
	}
}

func (g *tidalGateway) logPlaylistOpenFailure(r *http.Request, status int, id string, ref *playlistRef, err error) {
	provider := "unresolved"
	if ref != nil {
		provider = ref.provider
	}
	errText := sanitizeLogErr(err)
	log.Printf("stream-sync: playlist open failed route=%s status=%d scope=%s playlist=%s provider=%s session=%s source_id=%s error=%s", r.URL.Path, status, g.s.scope(), id, provider, playlistOpenSession(ref), playlistOpenSourceID(ref), errText)
}

// rowJSON is trackJSON for a row of a list: Engine shows the number as the gateway's from here on (ownRow, settleRow).
func (g *tidalGateway) rowJSON(id int64, t providers.Track) map[string]any {
	g.mu.Lock()
	delete(g.tidalRows, id)
	if id < idFirst {
		if g.listedNow == nil {
			g.listedNow = map[int64]struct{}{}
		}
		g.listedNow[id] = struct{}{}
	}
	g.mu.Unlock()
	return g.trackJSON(id, t)
}

func (g *tidalGateway) trackJSON(id int64, t providers.Track) map[string]any {
	// Engine shows the BPM it is given for the track and builds its grid on it. A service's
	// tempo is metadata, often another than the audio's (Supermanera: 84 here, 140 analysed),
	// and a shadow copy, a local file, gets Engine's own analysis: the two units showed
	// different BPMs and grids (2026-11-20). Engine analyses the stream instead, as it does
	// the copy; the row label and the gateway's sort keep the service's tempo. A rekordbox
	// Link track keeps its BPM: its analysis is replayed (#301).
	var bpm any = 0
	if t.Provider == rekordboxScope {
		bpm = t.BPM
	}
	names := t.Artists
	if len(names) == 0 && t.Artist != "" {
		names = []string{t.Artist}
	}
	artists := []any{}
	for i, name := range names {
		kind := "FEATURED"
		if i == 0 {
			kind = "MAIN"
		}
		artists = append(artists, map[string]any{"id": tidalNumericID(name), "name": name, "type": kind, "picture": nil})
	}
	var artist any
	if len(artists) > 0 {
		artist = artists[0]
	}
	return map[string]any{"id": id, "title": t.Title, "bpm": bpm, "duration": t.DurationMS / 1000, "replayGain": 0, "peak": 1, "allowStreaming": t.Provider != listNoticeProvider, "streamReady": t.Provider != listNoticeProvider, "premiumStreamingOnly": false, "trackNumber": 1, "volumeNumber": 1, "version": nil, "popularity": 0, "copyright": labelWithBPM(t), "url": "http://enginex.lan:8080", "isrc": t.ISRC, "editable": false, "explicit": false, "audioQuality": "LOSSLESS", "audioModes": []string{"STEREO"}, "artist": artist, "artists": artists, "album": map[string]any{"id": tidalNumericID(t.Album), "title": t.Album, "cover": nil, "vibrantColor": nil, "videoCover": nil}, "mixes": map[string]any{}}
}

// trackItems wraps each track as {"item":…,"type":"track"} (playlist items and
// favourites) and repeats its fields flat, as plain /tracks listings return them.
func (g *tidalGateway) trackItems(session string, guest bool, tracks []providers.Track) []any {
	refs := make([]trackRef, 0, len(tracks))
	for _, t := range tracks {
		refs = append(refs, trackRef{track: t, session: session, guest: guest})
	}
	return g.refItems(refs)
}
func (g *tidalGateway) refItems(refs []trackRef) []any {
	items := make([]any, 0, len(refs))
	for _, ref := range refs {
		id := g.addTrack(ref)
		if id == 0 {
			continue
		}
		v := g.rowJSON(id, ref.track)
		flat := map[string]any{"item": v, "type": "track"}
		for k, f := range v {
			flat[k] = f
		}
		items = append(items, flat)
	}
	g.prewarmArt(refs)
	return items
}
func camelotRank(k string) (int, bool) {
	n, m, ok := enginedb.Camelot(k)
	if !ok || n < 1 || n > 12 {
		return -1, false
	}
	offset := 0
	if m == 'B' {
		offset = 1
	}
	return (n-1)*2 + offset, true
}

// streamSortRoleKnown names what a list can be sorted by (lower case): the sort menu's roles, with
// the aliases some callers use.
var streamSortRoleKnown = map[string]bool{
	"default": true, "playorder": true, "dateimported": true, "genre": true, "comment": true, "year": true,
	"bpm": true, "key": true, "rating": true, "song": true, "title": true, "artist": true, "length": true, "duration": true,
}

// streamSortRequest says how a list is to be ordered: the sort a request names, else the one chosen in
// the deck's sort menu (uiRole, uiOrder, from the settings).
//
// Engine's TIDAL client puts order=INDEX (playlist items) or order=NAME / DATE (liked tracks) and
// orderDirection=ASC on every list request. They are TIDAL's own paging order, fixed in Engine 5.0.4, 5.3.0
// and 5.4.0 alike (found in the code that builds the request's query), and say nothing about the
// sort menu. Reading "INDEX" as a sort role made every list unsorted and skipped the menu's choice (#438).
// Only sort=<role>, or order=<role> as older callers wrote it, is a request.
func streamSortRequest(q url.Values, uiRole, uiOrder string) (role, order string) {
	role = strings.ToLower(strings.TrimSpace(q.Get("sort")))
	switch o := strings.ToLower(strings.TrimSpace(q.Get("order"))); {
	case o == "asc" || o == "desc":
		order = o
	case role == "" && streamSortRoleKnown[o]:
		role = o
	}
	fromMenu := role == ""
	if fromMenu {
		role = strings.ToLower(strings.TrimSpace(uiRole))
		if role == "" {
			role = "default"
		}
	}
	if order == "" && (fromMenu || role == "default") {
		order = strings.ToLower(strings.TrimSpace(uiOrder))
	}
	if order != "desc" {
		order = "asc"
	}
	return role, order
}

// streamSort is streamSortRequest for a request on the gateway, with the menu's choice from the settings.
func (g *tidalGateway) streamSort(r *http.Request) (role, order string) {
	g.s.uiMu.Lock()
	ui := g.s.loadUI()
	g.s.uiMu.Unlock()
	return streamSortRequest(r.URL.Query(), ui.StreamSortRole, ui.StreamSortOrder)
}

// sortProviderTracks sorts a list of tracks the way sortStreamingTracks sorts refs.
func sortProviderTracks(tracks []providers.Track, role, order string) {
	refs := make([]trackRef, len(tracks))
	for i := range tracks {
		refs[i] = trackRef{track: tracks[i]}
	}
	sortStreamingTracks(refs, role, order)
	for i := range refs {
		tracks[i] = refs[i].track
	}
}

// sortListTracks orders a list the sort menu offers (liked tracks, an album) as the menu was set. A rating
// is only read from the library when the list is sorted by it.
func (g *tidalGateway) sortListTracks(r *http.Request, tracks []providers.Track) {
	role, order := g.streamSort(r)
	if role == "rating" {
		g.enrichRatingsFromDB(r.Context(), tracks)
	}
	sortProviderTracks(tracks, role, order)
}

func sortStreamingTracks(refs []trackRef, role, order string) {
	role = strings.ToLower(strings.TrimSpace(role))
	order = strings.ToLower(strings.TrimSpace(order))
	desc := order == "desc"
	// "default" and "playOrder" are the list's own order, which has no direction, and a service gives no
	// date for "dateImported": none of the three reorders anything.
	switch role {
	case "bpm":
		sort.SliceStable(refs, func(i, j int) bool {
			a, b := refs[i].track.BPM, refs[j].track.BPM
			validA, validB := a > 0, b > 0
			if !validA && !validB {
				return false
			}
			if !validA {
				return false
			}
			if !validB {
				return true
			}
			if desc {
				return a > b
			}
			return a < b
		})
	case "key":
		sort.SliceStable(refs, func(i, j int) bool {
			rankA, okA := camelotRank(refs[i].track.Key)
			rankB, okB := camelotRank(refs[j].track.Key)
			if !okA && !okB {
				return false
			}
			if !okA {
				return false
			}
			if !okB {
				return true
			}
			if desc {
				return rankA > rankB
			}
			return rankA < rankB
		})
	case "rating":
		sort.SliceStable(refs, func(i, j int) bool {
			a, b := refs[i].track.Rating, refs[j].track.Rating
			if a == b {
				return strings.ToLower(refs[i].track.Title) < strings.ToLower(refs[j].track.Title)
			}
			if desc {
				return a > b
			}
			return a < b
		})
	case "length", "duration":
		sort.SliceStable(refs, func(i, j int) bool {
			a, b := refs[i].track.DurationMS, refs[j].track.DurationMS
			if desc {
				return a > b
			}
			return a < b
		})
	case "song", "title":
		sort.SliceStable(refs, func(i, j int) bool {
			a, b := strings.ToLower(refs[i].track.Title), strings.ToLower(refs[j].track.Title)
			if desc {
				return a > b
			}
			return a < b
		})
	case "artist":
		sort.SliceStable(refs, func(i, j int) bool {
			a, b := strings.ToLower(refs[i].track.Artist), strings.ToLower(refs[j].track.Artist)
			if desc {
				return a > b
			}
			return a < b
		})
	}
}

// ratingCacheTTL bounds how stale a rating may be; playlistTracks runs on every
// browse, and the two libraries are scanned in full (all rated rows), so the
// result is reused for a short while. Tests set it to 0.
var ratingCacheTTL = 30 * time.Second

var ratingCache struct {
	sync.Mutex
	dir          string
	at           time.Time
	ids, byNames map[string]int
}

// loadRatings reads every rated row of stm.db (by origin id and uri, then by
// title+artist) and m.db (by title+artist). ok is false when a library could
// not be read to the end, so the partial result is not cached.
func loadRatings(ctx context.Context, libDir string) (idRatings, nameRatings map[string]int, ok bool) {
	idRatings = make(map[string]int)
	nameRatings = make(map[string]int)
	ok = true

	readDB := func(dbName string, isStm bool) {
		p := filepath.Join(libDir, dbName)
		if _, err := os.Stat(p); err != nil {
			return
		}
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)")
		if err != nil {
			ok = false
			return
		}
		defer db.Close()

		if isStm {
			rows, err := db.QueryContext(ctx, `SELECT COALESCE(originTrackId, 0), COALESCE(uri, ''), COALESCE(title, ''), COALESCE(artist, ''), rating FROM Track WHERE rating > 0`)
			if err != nil {
				ok = false
			} else {
				defer rows.Close()
				for rows.Next() {
					var origID int64
					var uri, title, artist string
					var rating int
					if err := rows.Scan(&origID, &uri, &title, &artist, &rating); err == nil && rating > 0 {
						if origID > 0 {
							idRatings[strconv.FormatInt(origID, 10)] = rating
						}
						if uri != "" {
							idRatings[uri] = rating
						}
						key := strings.ToLower(strings.TrimSpace(title)) + "\x00" + strings.ToLower(strings.TrimSpace(artist))
						nameRatings[key] = rating
					}
				}
				if rows.Err() != nil {
					ok = false
				}
			}
		} else {
			rows, err := db.QueryContext(ctx, `SELECT title, artist, rating FROM Track WHERE rating > 0`)
			if err != nil {
				ok = false
			} else {
				defer rows.Close()
				for rows.Next() {
					var title, artist string
					var rating int
					if err := rows.Scan(&title, &artist, &rating); err == nil && rating > 0 {
						key := strings.ToLower(strings.TrimSpace(title)) + "\x00" + strings.ToLower(strings.TrimSpace(artist))
						// A streaming track's own rating (stm.db) wins over a local file of the same name.
						if _, has := nameRatings[key]; !has {
							nameRatings[key] = rating
						}
					}
				}
				if rows.Err() != nil {
					ok = false
				}
			}
		}
	}

	readDB("stm.db", true)
	readDB("m.db", false)
	return idRatings, nameRatings, ok
}

func cachedRatings(ctx context.Context) (map[string]int, map[string]int) {
	libDir := filepath.Join(shadowDataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2")
	ratingCache.Lock()
	defer ratingCache.Unlock()
	if ratingCache.dir == libDir && time.Since(ratingCache.at) < ratingCacheTTL {
		return ratingCache.ids, ratingCache.byNames
	}
	ids, names, ok := loadRatings(ctx, libDir)
	if ok {
		ratingCache.dir, ratingCache.at, ratingCache.ids, ratingCache.byNames = libDir, time.Now(), ids, names
	}
	return ids, names
}

func (g *tidalGateway) enrichRatingsFromDB(ctx context.Context, tracks []providers.Track) {
	idRatings, nameRatings := cachedRatings(ctx)
	for i := range tracks {
		if tracks[i].Rating > 0 {
			continue
		}
		if r, ok := idRatings[tracks[i].ID]; ok {
			tracks[i].Rating = r
			continue
		}
		uri := "streaming://TIDAL/Track/" + tracks[i].ID
		if r, ok := idRatings[uri]; ok {
			tracks[i].Rating = r
			continue
		}
		key := strings.ToLower(strings.TrimSpace(tracks[i].Title)) + "\x00" + strings.ToLower(strings.TrimSpace(tracks[i].Artist))
		if r, ok := nameRatings[key]; ok {
			tracks[i].Rating = r
		}
	}
}

func (g *tidalGateway) playlistTracks(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("uuid")
	if id == hintPlaylist {
		respond(w, page(r, 500, []any{}))
		return
	}
	if scope := g.s.scope(); isStemsListID(id, scope) {
		g.stemsListTracks(w, r, scope)
		return
	}
	ref, ok := g.list(id)
	if !ok {
		err := errors.New("playlist not found")
		g.logPlaylistOpenFailure(r, http.StatusNotFound, id, nil, err)
		fail(w, http.StatusNotFound, err)
		return
	}
	if ref.provider == listNoticeProvider {
		respond(w, page(r, 500, []any{}))
		return
	}
	if ref.provider == rekordboxScope {
		g.rbxTracks(w, r, ref)
		return
	}

	role, order := g.streamSort(r)

	if ref.provider == nasScope {
		g.nasTracks(w, r, id, ref, role, order)
		return
	}
	if _, ok := kindOfProvider(ref.provider); ok {
		g.serverTracks(w, r, id, ref, role, order)
		return
	}
	if isPeerServerProvider(ref.provider) {
		g.peerServerTracks(w, r, id, ref, role, order)
		return
	}
	if ref.provider == localProvider {
		refs, err := g.s.driveListTracks(r.Context(), ref.list.ID)
		if err != nil {
			g.logPlaylistOpenFailure(r, http.StatusNotFound, id, &ref, err)
			fail(w, http.StatusNotFound, err)
			return
		}
		localTracks := make([]providers.Track, len(refs))
		for i := range refs {
			localTracks[i] = refs[i].track
		}
		g.enrichRatingsFromDB(r.Context(), localTracks)
		for i := range refs {
			refs[i].track.Rating = localTracks[i].Rating
		}
		sortStreamingTracks(refs, role, order)
		respond(w, page(r, 500, g.refItems(refs)))
		return
	}
	var p providers.Provider = g.catalog
	guest, session := false, ref.session
	if ref.session == "" && ref.provider == "soundcloud" {
		sc := g.s.ownerSoundCloud()
		if sc == nil {
			err := errors.New("soundcloud: not connected")
			g.logPlaylistOpenFailure(r, http.StatusNotFound, id, &ref, err)
			fail(w, http.StatusNotFound, err)
			return
		}
		p = sc
	} else if ref.session != "" {
		v := g.sessionByID(ref.session)
		if v == nil && !ref.guest { // the owner's login after a restart (#73)
			for _, o := range g.sources() {
				if !o.Guest && o.Provider == ref.provider {
					v = o
				}
			}
		}
		if v == nil {
			err := errors.New("login expired; sign in again at " + lanHost() + ":8080")
			g.logPlaylistOpenFailure(r, http.StatusNotFound, id, &ref, err)
			fail(w, http.StatusNotFound, err)
			return
		}
		p, guest, session = v.p, v.Guest, v.ID
	}
	tracks, err := g.browseTracks(r.Context(), ref.provider, session, p, ref.list.ID)
	if err != nil && len(tracks) == 0 {
		status := 502
		if errors.Is(err, errBrowseTooLarge) {
			status = 400
		}
		g.logPlaylistOpenFailure(r, status, id, &ref, err)
		fail(w, status, err)
		return
	}
	if len(tracks) > maxPlaylistTracks {
		err := errors.New("playlist too large")
		g.logPlaylistOpenFailure(r, http.StatusBadRequest, id, &ref, err)
		fail(w, http.StatusBadRequest, err)
		return
	}
	g.s.cfg.BPM.Enrich(r.Context(), tracks)
	g.enrichRatingsFromDB(r.Context(), tracks)

	refs := make([]trackRef, 0, len(tracks))
	for _, t := range tracks {
		refs = append(refs, trackRef{track: t, session: session, guest: guest})
	}
	sortStreamingTracks(refs, role, order)
	items := g.refItems(refs)
	if err != nil {
		items = append(items, g.incompleteTrack(ref.provider, browseKey(ref.provider, session, "tracks", ref.list.ID), err))
	}
	respond(w, page(r, 500, items))
}

// favoriteTracks maps to the owner's NetEase "liked songs", which NetEase
// always returns as the first playlist of /user/playlist.
func (g *tidalGateway) favoriteTracks(w http.ResponseWriter, r *http.Request) {
	items := []any{}
	scope := g.s.scope()
	for _, v := range g.sources() {
		if v.Guest || v.Provider != scope {
			continue
		}
		var tracks []providers.Track
		var err error
		switch scope {
		case "netease":
			var lists []providers.Playlist
			if lists, err = g.browseLists(r.Context(), v); len(lists) > 0 {
				tracks, err = g.browseTracks(r.Context(), scope, v.ID, v.p, lists[0].ID)
			}
		case "spotify":
			tracks, err = g.browseTracks(r.Context(), scope, v.ID, v.p, providers.SpotifyLikedID)
		case "soundcloud":
			tracks, err = g.browseTracks(r.Context(), scope, v.ID, v.p, "likes")
		case "applemusic":
			tracks, err = g.browseTracks(r.Context(), scope, v.ID, v.p, providers.AppleMusicLikedID)
		}
		if err != nil && len(tracks) == 0 {
			status := 502
			if errors.Is(err, errBrowseTooLarge) {
				status = 400
			}
			fail(w, status, err)
			return
		}
		if len(tracks) > maxPlaylistTracks {
			fail(w, 400, errors.New("playlist too large"))
			return
		}
		if len(tracks) > 0 {
			g.s.cfg.BPM.Enrich(r.Context(), tracks)
			g.sortListTracks(r, tracks)
			items = g.trackItems(v.ID, false, tracks)
			if err != nil {
				items = append(items, g.incompleteTrack(scope, browseKey(scope, v.ID, "favorites", ""), err))
			}
		}
		break
	}
	respond(w, page(r, 500, items))
}

// ownerNetease is the owner's NetEase session while the deck is showing NetEase.
func (g *tidalGateway) ownerNetease() (*Session, *providers.Netease) {
	if g.s.scope() != "netease" {
		return nil, nil
	}
	for _, v := range g.sources() {
		if n, ok := v.p.(*providers.Netease); ok && !v.Guest {
			return v, n
		}
	}
	return nil, nil
}

// ownerBeatportSession returns the active Beatport session while the deck is
// showing Beatport (#459).
func (g *tidalGateway) ownerBeatportSession() (*Session, *providers.Beatport) {
	if g.s.scope() != "beatport" {
		return nil, nil
	}
	for _, v := range g.sourcesFor("beatport") {
		if b, ok := v.p.(*providers.Beatport); ok {
			return v, b
		}
	}
	return nil, nil
}

func (g *tidalGateway) uiLang() string {
	g.s.uiMu.Lock()
	lang := g.s.loadUI().Language
	g.s.uiMu.Unlock()
	return lang
}

func (g *tidalGateway) beatportSubscriptionMessage() string {
	return inLanguage(g.uiLang(),
		"Beatport Streaming subscription required to play tracks (Essential, Advanced, or Professional).",
		"播放 Beatport 曲目需要 Beatport Streaming 订阅（Essential、Advanced 或 Professional）。",
		"播放 Beatport 曲目需要 Beatport Streaming 訂閱（Essential、Advanced 或 Professional）。",
		"Para reproducir pistas de Beatport hace falta una suscripción a Beatport Streaming (Essential, Advanced o Professional).")
}

func (g *tidalGateway) soundCloudPlaybackMessage(err error) string {
	lang := g.uiLang()
	switch {
	case errors.Is(err, providers.ErrSoundCloudTokenExpired):
		switch lang {
		case "zh-Hans":
			return "SoundCloud 登录令牌已过期。播放 Go+ 曲目请使用系统自带的 SoundCloud，或扫码重新粘贴新的 oauth_token。"
		case "zh-Hant":
			return "SoundCloud 登入權杖已過期。播放 Go+ 曲目請使用系統內建的 SoundCloud，或掃碼重新貼上新的 oauth_token。"
		case "es":
			return "El token de SoundCloud ha caducado. Para pistas Go+, usa el SoundCloud integrado o pega un oauth_token nuevo por QR."
		default:
			return "SoundCloud token expired. For Go+ tracks, use the built-in SoundCloud source (Sources -> SoundCloud) or paste a fresh oauth_token via QR login."
		}
	case errors.Is(err, providers.ErrSoundCloudEncryptedStream):
		switch lang {
		case "zh-Hans":
			return "此 SoundCloud Go+ 曲目在网页接口仅提供加密流（DRM）。请在音源列表使用系统自带的 SoundCloud 播放 Go+ 曲目。"
		case "zh-Hant":
			return "此 SoundCloud Go+ 曲目在網頁介面僅提供加密串流（DRM）。請在音源列表使用系統內建的 SoundCloud 播放 Go+ 曲目。"
		case "es":
			return "Esta pista de SoundCloud Go+ está cifrada (DRM) en la API web. Usa el SoundCloud integrado (Fuentes -> SoundCloud) para reproducir pistas Go+."
		default:
			return "SoundCloud Go+ track is DRM-encrypted on the web API. Use the built-in SoundCloud source (Sources -> SoundCloud) to play Go+ tracks."
		}
	case errors.Is(err, providers.ErrNoFullStream):
		switch lang {
		case "zh-Hans":
			return "此 SoundCloud Go+ 曲目仅提供 30 秒试听。请在音源列表使用系统自带的 SoundCloud 播放 Go+，或登录 Deezer、Beatport、Apple Music。"
		case "zh-Hant":
			return "此 SoundCloud Go+ 曲目僅提供 30 秒試聽。請在音源列表使用系統內建的 SoundCloud 播放 Go+，或登入 Deezer、Beatport、Apple Music。"
		case "es":
			return "Esta pista de SoundCloud Go+ solo ofrece vista previa en la API web. Usa el SoundCloud integrado para Go+ o conecta Deezer, Beatport o Apple Music."
		default:
			return "SoundCloud Go+ track is preview-only on the web API. Use the built-in SoundCloud source (Sources -> SoundCloud) for Go+, or connect Deezer, Beatport, or Apple Music."
		}
	default:
		return ""
	}
}

func (g *tidalGateway) logManifestError(id int64, track providers.Track, err error) {
	if err == nil {
		return
	}
	var scErr *providers.SoundCloudMediaError
	if errors.As(err, &scErr) {
		log.Printf("stream-sync: load track=%d provider=%s scope=%s step=manifest result=error %s", id, track.Provider, g.s.scope(), scErr.LogSummary())
		return
	}
	var st providers.StatusError
	status := 0
	if errors.As(err, &st) {
		status = int(st)
	}
	log.Printf("stream-sync: load track=%d provider=%s scope=%s step=manifest result=error http_status=%d reason=%q", id, track.Provider, g.s.scope(), status, providers.SanitizeSoundCloudLog(err.Error()))
}

func (g *tidalGateway) beatportEmptyNotice(ctx context.Context, sessions []*Session) (string, string) {
	canStream, known := false, false
	for _, s := range sessions {
		if b, ok := s.p.(*providers.Beatport); ok {
			canStream, known = b.AccountCanStream(ctx)
			break
		}
	}
	lang := g.uiLang()
	if known && !canStream {
		return inLanguage(lang, "Beatport Streaming subscription required to play tracks", "需要 Beatport Streaming 订阅才能播放曲目",
				"需要 Beatport Streaming 訂閱才能播放曲目", "Hace falta una suscripción a Beatport Streaming para reproducir pistas"),
			inLanguage(lang, "Essential, Advanced, or Professional plan required", "请开通 Essential、Advanced 或 Professional 订阅",
				"請開通 Essential、Advanced 或 Professional 訂閱", "Se necesita el plan Essential, Advanced o Professional")
	}
	return inLanguage(lang, "No Beatport playlists yet — browse Featured or Genres", "暂无个人歌单 — 请浏览 Featured 或 Genres",
			"暫無個人清單 — 請瀏覽 Featured 或 Genres", "Todavía no tienes listas de Beatport — explora Featured o Genres"),
		inLanguage(lang, "Browse Charts, Curated Playlists, and Top 100 under Featured or Genres", "可在 Featured（榜单/精选/Top 100）或 Genres 中浏览曲库",
			"可在 Featured（榜單/精選/Top 100）或 Genres 中瀏覽曲庫", "Listas, selecciones y Top 100 en Featured o Genres")
}

func tidalCategoryEntry(name, path string, hasPlaylists, hasTracks bool) map[string]any {
	return map[string]any{
		"name":         name,
		"path":         path,
		"hasPlaylists": hasPlaylists,
		"hasArtists":   false,
		"hasAlbums":    false,
		"hasTracks":    hasTracks,
		"hasVideos":    false,
	}
}

func (g *tidalGateway) categoryList(w http.ResponseWriter, r *http.Request) {
	v, b := g.ownerBeatportSession()
	if b == nil {
		respond(w, []any{})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/featured") {
		respond(w, []any{
			tidalCategoryEntry("Charts", "charts", true, false),
			tidalCategoryEntry("Curated Playlists", "curated", true, false),
			tidalCategoryEntry("Top 100 Tracks", "top100", false, true),
		})
		return
	}
	data, err := g.browse.get(r.Context(), browseKey("beatport", cloudCacheSession(v.ID, v.p), "genres", ""), func(ctx context.Context) (browseData, error) {
		genres, err := b.Genres(ctx)
		lists := make([]providers.Playlist, 0, len(genres))
		for _, genre := range genres {
			lists = append(lists, providers.Playlist{ID: genre.ID, Title: genre.Name})
		}
		return browseData{Lists: lists}, err
	})
	if err != nil && len(data.Lists) == 0 {
		log.Printf("stream-sync: beatport genres failed: %v", err)
		respond(w, []any{})
		return
	}
	out := make([]any, 0, len(data.Lists))
	for _, genre := range data.Lists {
		out = append(out, tidalCategoryEntry(genre.Title, genre.ID, true, true))
	}
	respond(w, out)
}

func (g *tidalGateway) categoryDetail(w http.ResponseWriter, r *http.Request) {
	_, b := g.ownerBeatportSession()
	if b == nil {
		g.emptyPage(w, r)
		return
	}
	catPath := r.PathValue("path")
	if strings.HasPrefix(r.URL.Path, "/v1/featured/") {
		switch catPath {
		case "charts", "curated":
			respond(w, tidalCategoryEntry(catPath, catPath, true, false))
			return
		case "top100":
			respond(w, tidalCategoryEntry("Top 100 Tracks", "top100", false, true))
			return
		default:
			g.emptyPage(w, r)
			return
		}
	}
	respond(w, tidalCategoryEntry(catPath, catPath, true, true))
}

func (g *tidalGateway) categoryPlaylists(w http.ResponseWriter, r *http.Request) {
	v, b := g.ownerBeatportSession()
	if b == nil {
		g.emptyPage(w, r)
		return
	}
	catPath := r.PathValue("path")
	isFeatured := strings.HasPrefix(r.URL.Path, "/v1/featured/")
	var (
		data browseData
		err  error
	)
	switch {
	case isFeatured && catPath == "charts":
		data, err = g.browse.get(r.Context(), browseKey("beatport", cloudCacheSession(v.ID, v.p), "charts", ""), func(ctx context.Context) (browseData, error) {
			lists, err := b.Charts(ctx, "")
			return browseData{Lists: lists}, err
		})
	case isFeatured && catPath == "curated":
		data, err = g.browse.get(r.Context(), browseKey("beatport", cloudCacheSession(v.ID, v.p), "curated", ""), func(ctx context.Context) (browseData, error) {
			lists, err := b.CuratedPlaylists(ctx)
			return browseData{Lists: lists}, err
		})
	case !isFeatured:
		data, err = g.browse.get(r.Context(), browseKey("beatport", cloudCacheSession(v.ID, v.p), "genre-charts", catPath), func(ctx context.Context) (browseData, error) {
			lists, err := b.Charts(ctx, catPath)
			return browseData{Lists: lists}, err
		})
	default:
		respond(w, page(r, 100, []any{}))
		return
	}
	if err != nil && len(data.Lists) == 0 {
		fail(w, 502, err)
		return
	}
	items := make([]any, 0, len(data.Lists))
	for _, p := range data.Lists {
		ref := playlistRef{v.ID, "beatport", p, v.Guest}
		items = append(items, g.refJSON(g.addPlaylist(ref), ref))
	}
	respond(w, page(r, 100, items))
}

func (g *tidalGateway) categoryTracks(w http.ResponseWriter, r *http.Request) {
	v, b := g.ownerBeatportSession()
	if b == nil {
		g.emptyPage(w, r)
		return
	}
	catPath := r.PathValue("path")
	genreID := ""
	op := "top100"
	if strings.HasPrefix(r.URL.Path, "/v1/featured/") {
		if catPath != "top100" {
			respond(w, page(r, 500, []any{}))
			return
		}
	} else {
		genreID = catPath
		op = "genre-top100"
	}
	data, err := g.browse.get(r.Context(), browseKey("beatport", cloudCacheSession(v.ID, v.p), op, genreID), func(ctx context.Context) (browseData, error) {
		tracks, err := b.TopTracks(ctx, genreID)
		if len(tracks) > maxPlaylistTracks {
			return browseData{}, errBrowseTooLarge
		}
		packed := make([]browseTrack, len(tracks))
		for i, t := range tracks {
			packed[i] = browseTrack{t, t.ThumbURL, t.Preview}
		}
		return browseData{Tracks: packed}, err
	})
	if err != nil && len(data.Tracks) == 0 {
		fail(w, 502, err)
		return
	}
	tracks := make([]providers.Track, len(data.Tracks))
	for i, t := range data.Tracks {
		tracks[i] = t.Track
		tracks[i].ThumbURL, tracks[i].Preview = t.Thumb, t.PreviewURL
	}
	g.s.cfg.BPM.Enrich(r.Context(), tracks)
	g.enrichRatingsFromDB(r.Context(), tracks)
	role, order := g.streamSort(r)
	refs := make([]trackRef, 0, len(tracks))
	for _, t := range tracks {
		refs = append(refs, trackRef{track: t, session: v.ID, guest: v.Guest})
	}
	sortStreamingTracks(refs, role, order)
	items := g.refItems(refs)
	if err != nil {
		items = append(items, g.incompleteTrack("beatport", browseKey("beatport", cloudCacheSession(v.ID, v.p), op, genreID), err))
	}
	respond(w, page(r, 500, items))
}

func albumJSON(id any, title, copyright string, count int, artistNames []string) map[string]any {
	names := []any{}
	for i, name := range artistNames {
		if name == "" {
			continue
		}
		kind := "FEATURED"
		if len(names) == 0 && i == 0 {
			kind = "MAIN"
		}
		names = append(names, map[string]any{"id": tidalNumericID(name), "name": name, "type": kind, "picture": nil})
	}
	var main any
	if len(names) > 0 {
		main = names[0]
	}
	v := map[string]any{"id": id, "title": title, "numberOfTracks": count, "numberOfVideos": 0, "numberOfVolumes": 1, "duration": 0, "releaseDate": "2000-01-01", "streamStartDate": "2000-01-01T00:00:00.000+0000", "cover": nil, "streamReady": true, "allowStreaming": true, "premiumStreamingOnly": false, "copyright": copyright, "explicit": false, "popularity": 0, "audioQuality": "LOSSLESS", "audioModes": []string{"STEREO"}, "type": "ALBUM", "url": "http://enginex.lan:8080", "artist": main, "artists": names}
	flat := map[string]any{"item": v, "created": tidalTime(time.Now())}
	for k, f := range v {
		flat[k] = f
	}
	return flat
}

func (g *tidalGateway) favoriteAlbums(w http.ResponseWriter, r *http.Request) {
	items := []any{}
	if _, n := g.ownerNetease(); n != nil {
		albums, err := n.FavoriteAlbums(r.Context())
		if err != nil {
			log.Printf("stream-sync: gateway source failed: %v", err)
			if len(albums) == 0 {
				fail(w, 502, err)
				return
			}
		}
		for _, a := range albums {
			artists := make([]string, 0, len(a.Artists))
			for _, artist := range a.Artists {
				artists = append(artists, artist.Name)
			}
			items = append(items, albumJSON(a.ID, a.Name, providerLabels["netease"], a.Size, artists))
		}
	} else if g.s.scope() == "applemusic" {
		for _, v := range g.sourcesFor("applemusic") {
			am, ok := v.p.(*providers.AppleMusic)
			if !ok || v.Guest {
				continue
			}
			albums, err := am.FavoriteAlbums(r.Context())
			if err != nil {
				log.Printf("stream-sync: gateway source failed: %v", err)
				if len(albums) == 0 {
					fail(w, 502, err)
					return
				}
			}
			for _, al := range albums {
				id := g.addAlbum(albumRef{session: v.ID, provider: "applemusic", listID: al.ListID, guest: v.Guest})
				items = append(items, albumJSON(id, al.Name, providerLabels["applemusic"], al.TrackCount, []string{al.ArtistName}))
			}
			break
		}
	}
	respond(w, page(r, 100, items))
}

func (g *tidalGateway) albumTracks(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	if numID, parseErr := strconv.ParseInt(idStr, 10, 64); parseErr == nil {
		if ref, ok := g.album(numID); ok {
			v := g.sessionByID(ref.session)
			if v == nil && !ref.guest {
				for _, o := range g.sourcesFor(ref.provider) {
					if !o.Guest && o.Provider == ref.provider {
						v = o
					}
				}
			}
			if v == nil {
				fail(w, 404, errors.New("login expired; sign in again at "+lanHost()+":8080"))
				return
			}
			tracks, err := g.browseTracks(r.Context(), ref.provider, v.ID, v.p, ref.listID)
			if err != nil && len(tracks) == 0 {
				fail(w, 502, err)
				return
			}
			g.s.cfg.BPM.Enrich(r.Context(), tracks)
			g.enrichRatingsFromDB(r.Context(), tracks)
			g.sortListTracks(r, tracks)
			items := g.trackItems(v.ID, v.Guest, tracks)
			if err != nil {
				items = append(items, g.incompleteTrack(ref.provider, browseKey(ref.provider, v.ID, "tracks", ref.listID), err))
			}
			respond(w, page(r, 500, items))
			return
		}
	}
	session, n := g.ownerNetease()
	if n == nil {
		respond(w, page(r, 100, []any{}))
		return
	}
	tracks, err := g.browseTracks(r.Context(), "netease", session.ID, n, "album:"+idStr)
	if err != nil && len(tracks) == 0 {
		fail(w, 502, err)
		return
	}
	g.s.cfg.BPM.Enrich(r.Context(), tracks)
	g.sortListTracks(r, tracks)
	items := g.trackItems(session.ID, false, tracks)
	if err != nil {
		items = append(items, g.incompleteTrack("netease", browseKey("netease", session.ID, "tracks", "album:"+idStr), err))
	}
	respond(w, page(r, 500, items))
}

func (g *tidalGateway) search(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	if query == "" || len(query) > 200 {
		fail(w, 400, errors.New("query required"))
		return
	}
	// #580: a linked player's and a computer's libraries, searched here: every page of what was found.
	if g.s.scope() == rekordboxScope && !g.s.omniSource() {
		g.rbxSearch(w, r, query)
		return
	}
	// Providers return one page, but Engine asks for six per keystroke. Answering
	// the rest locally keeps fast typing from tripping NetEase's rate limit, which
	// would empty the results of the query that counts.
	if offset, _ := strconv.Atoi(r.URL.Query().Get("offset")); offset > 0 {
		none := page(r, 50, []any{})
		respond(w, map[string]any{"tracks": none, "playlists": none, "albums": none, "artists": none})
		return
	}
	scope := g.s.scope()
	empty := map[string]any{"limit": 10, "offset": 0, "totalNumberOfItems": 0, "items": []any{}}
	if !g.s.omniSource() { // the selected source alone, as before
		trackItems, listItems := g.selectedSearch(r.Context(), query, scope)
		respond(w, map[string]any{"tracks": page(r, 50, trackItems), "playlists": page(r, 50, listItems), "albums": empty, "artists": empty})
		return
	}
	// OmniSource: the selected source is what the DJ searched. It is searched beside the
	// drives, djay and servers and is never cut: the answer waits for it, as without
	// OmniSource (WebDAV round 11b). OmniSource's extras add no time: the answer goes out
	// at the later of "selected source done" and OmniSource's deadline, and an extra still
	// running or waiting then (a drive, djay or a server) is left out (omniSearch).
	selected := make(chan struct{})
	var trackItems, listItems []any
	go func() {
		defer close(selected)
		trackItems, listItems = g.selectedSearch(r.Context(), query, scope)
	}()
	omni := g.omniSearch(r.Context(), query, selected) // returns once selected is done
	trackItems = append(omni, trackItems...)           // the DJ's own drives first
	respond(w, map[string]any{"tracks": page(r, 50, trackItems), "playlists": page(r, 50, listItems), "albums": empty, "artists": empty})
}

// selectedSearch searches the selected source (scope): a streaming service, the NAS
// slot's SMB server, or a server's own entry, within each source's own budget.
func (g *tidalGateway) selectedSearch(ctx context.Context, query, scope string) (trackItems, listItems []any) {
	type source struct {
		session, provider string
		guest             bool
		p                 any
	}
	sources := []source{}
	listing := uint64(0) // set for a NAS search, the only source then
	var slot *serverConn
	if scope == nasScope {
		listing = g.s.jobs.NASGen() + 1 // before the NAS settings are read (#335)
		// Through the slot's connection: switching NAS off, or another slot, drops it,
		// which cancels this search and closes its SMB connections (WebDAV round 4).
		if slot = g.s.ownerSMBConn(); slot != nil {
			sources = append(sources, source{session: nasScope, provider: nasScope, p: connSearcher{slot}})
		}
	} else {
		// Gateway search deliberately requires a login, including services whose
		// provider APIs also support anonymous/public search.
		for _, v := range g.sourcesFor(scope) {
			if v.Provider == scope {
				sources = append(sources, source{v.ID, v.Provider, v.Guest, v.p})
			}
		}
	}
	var tracks [][]providers.Track
	var lists [][]providers.Playlist
	if g.pause != nil {
		g.pause("search")
	}
	// A NAS search is cached under its generation: one begun before a NAS change is
	// never served after it, even when its load began after the reset cleared the cache.
	cacheSession := func(v source) string {
		if listing != 0 {
			return fmt.Sprintf("%s@%d", v.session, listing-1)
		}
		return v.session
	}
	var searches sync.WaitGroup
	failed := make([]error, len(sources)) // of the track searches
	order := make([]int, len(sources))
	for i := range order {
		order[i] = i
	}
	searches.Add(2)
	go func() {
		defer searches.Done()
		tracks = each(ctx, order, func(ctx context.Context, i int) ([]providers.Track, error) {
			v := sources[i]
			if p, ok := v.p.(trackSearcher); ok {
				found, err := g.searchTracks(ctx, v.provider, cacheSession(v), p, query)
				failed[i] = err
				return found, err
			}
			return nil, nil
		})
	}()
	go func() {
		defer searches.Done()
		lists = each(ctx, sources, func(ctx context.Context, v source) ([]providers.Playlist, error) {
			if p, ok := v.p.(playlistSearcher); ok {
				return g.searchLists(ctx, v.provider, cacheSession(v), p, query)
			}
			return nil, nil
		})
	}()
	searches.Wait()
	if slot != nil && slot.ctx.Err() != nil {
		return []any{}, []any{} // NAS switched off (or the slot changed) during the search: nothing of it
	}
	trackItems, listItems = []any{}, []any{}
	if scope == rekordboxScope { // with OmniSource on, beside the drives (#580)
		hits, _ := g.rbxSearchHits(ctx, query, "default", "asc")
		trackItems = g.rbxSearchPage("default", hits[:min(len(hits), 50)], hits, true)
	}
	for i, v := range sources {
		g.s.cfg.BPM.Enrich(ctx, tracks[i])
		for _, t := range tracks[i] {
			if id := g.addTrack(trackRef{track: t, session: v.session, guest: v.guest, listing: listing}); id != 0 {
				trackItems = append(trackItems, g.rowJSON(id, t))
			}
		}
		for _, p := range lists[i] {
			ref := playlistRef{v.session, v.provider, p, v.guest}
			if id := g.addPlaylistAt(ref, listing); id != "" {
				listItems = append(listItems, g.refJSON(id, ref))
			}
		}
	}
	if i := slices.IndexFunc(failed, func(err error) bool { return err != nil }); i >= 0 && len(trackItems)+len(listItems) == 0 && ctx.Err() == nil {
		trackItems = append(trackItems, g.failedSearch(sources[i].provider, failed[i]))
	}
	if k, _, ok := serverScopeOf(scope); ok { // that server, in the NAS search's time budget
		var own []trackRef // one server: its rows are given once, before serverSearch returns
		err := g.serverSearch(ctx, query, scope, "", func(_, _ int, refs []trackRef, live func() bool) {
			if live() {
				own = refs
			}
		})
		for _, ref := range own {
			if id := g.addTrack(ref); id != 0 {
				trackItems = append(trackItems, g.rowJSON(id, ref.track))
			}
		}
		if err != nil && len(trackItems) == 0 && ctx.Err() == nil {
			trackItems = append(trackItems, g.failedSearch(k.scope, err))
		}
	}
	if k, peerKey, serverID, ok := parsePeerServerScope(scope); ok {
		for _, ref := range g.peerServerSearchOne(ctx, query, k, peerKey, serverID) {
			if id := g.addTrack(ref); id != 0 {
				trackItems = append(trackItems, g.rowJSON(id, ref.track))
			}
		}
	}
	return trackItems, listItems
}
func (g *tidalGateway) lookup(w http.ResponseWriter, raw string) (int64, trackRef, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	g.mu.Lock()
	ref, ok := g.tracks[id]
	if ok {
		g.seq++
		g.trackSeen[id] = g.seq
	}
	g.mu.Unlock()
	if err != nil || !ok || ref.track.Provider == listNoticeProvider {
		fail(w, 404, errors.New("track not found; browse it on the deck first"))
		return 0, trackRef{}, false
	}
	if g.pause != nil {
		g.pause("lookup")
	}
	return id, ref, true
}

// gatewayTrackID returns the numeric track ID when net is a TIDAL gateway URI
// (streaming://TIDAL/Track/<id>, matching the prefix case-insensitively),
// rejecting other built-in streaming providers (Beatport, SoundCloud, Dropbox,
// Apple Music, etc.) so their IDs never collide with gateway track IDs.
func gatewayTrackID(net string) (int64, bool) {
	if len(net) <= len(streamingTrackURI) || !strings.EqualFold(net[:len(streamingTrackURI)], streamingTrackURI) {
		return 0, false
	}
	rest := net[len(streamingTrackURI):]
	if rest == "" || strings.ContainsAny(rest, "/?#") {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// streamedFile is the local file of a row Engine loaded from the gateway
// (streaming://TIDAL/Track/<id>): the drive file of an OmniSource row, or the
// finished download. "" when there is none yet.
func (g *tidalGateway) streamedFile(net string) string {
	_, ref, ok := g.loadedRow(net)
	switch {
	case !ok:
		return ""
	case ref.file != "":
		p, _ := localFile(ref)
		return p
	case g.s.jobs != nil:
		return g.s.jobs.FileAt(ref.track, ref.gen)
	}
	return ""
}

// streamedTitle is the title this gateway gave Engine for a deck's streaming uri, "" when the ID is not one of its own.
// Engine stores it in the track's row, and IDs are per player, so it tells this player's row from another player's
// under the same ID.
func (g *tidalGateway) streamedTitle(net string) string {
	_, ref, _ := g.loadedRow(net)
	return ref.track.Title
}

// streamedMeta returns the gateway ID, provider, and whether the track is a local drive file
// for a streaming:// URI registered on this gateway.
func (g *tidalGateway) streamedMeta(net string) (id int64, provider string, isLocal bool, ok bool) {
	id, ref, ok := g.loadedRow(net)
	return id, ref.track.Provider, ref.file != "", ok
}

// rekordboxLoaded is the computer's address and rekordbox track id behind a deck's
// streaming uri when that row came from the rekordbox source.
func (g *tidalGateway) rekordboxLoaded(net string) (ip string, id uint32, ok bool) {
	_, ref, found := g.loadedRow(net)
	parts := strings.Split(ref.track.ID, "\x00")
	if !found || ref.track.Provider != rekordboxScope || len(parts) != 3 {
		return "", 0, false
	}
	n, err := strconv.ParseUint(parts[2], 10, 32)
	return parts[1], uint32(n), err == nil
}

// playable is lookup for a row about to play: a rekordbox row first gets its audio file on
// the deck, which can take a while (a copy over the network), then it is a drive row.
func (g *tidalGateway) playable(w http.ResponseWriter, r *http.Request, raw string) (int64, trackRef, bool) {
	id, ref, ok := g.lookup(w, raw)
	if ok && isCloud(ref.track.Provider) {
		p := g.s.cloudFor(ref.session, ref.track.Provider, ref.guest)
		if p == nil || !p.Owns(ref.track.ID) {
			fail(w, 404, providers.ErrCloudSignIn)
			return 0, trackRef{}, false
		}
	}
	if ok && ref.track.Provider == rekordboxScope {
		http.NewResponseController(w).SetWriteDeadline(time.Time{})
		var err error
		if ref, err = g.rbxPrepare(r.Context(), id, ref); err != nil {
			fail(w, 502, err)
			return 0, trackRef{}, false
		}
	}
	return id, ref, ok
}
func (g *tidalGateway) setWebDAVDuration(id int64, ref trackRef, durMS, fileSize int64, rawID string, sh *providers.SelfHostedProvider) trackRef {
	if durMS <= 0 {
		return ref
	}
	ref.track.DurationMS = durMS
	key := refKey(ref)
	g.mu.Lock()
	if cur, ok := g.tracks[id]; ok && refKey(cur) == key {
		cur.track.DurationMS = durMS
		g.tracks[id] = cur
		g.journal.track(id)
		g.scheduleSave()
	}
	g.mu.Unlock()
	if sh != nil && rawID != "" {
		sh.CacheWebDAVDuration(rawID, durMS, fileSize)
	}
	return ref
}

func (g *tidalGateway) ensureWebDAVDuration(ctx context.Context, id int64, ref trackRef) trackRef {
	if ref.track.Provider != webdavScope || ref.track.DurationMS > 0 || g.s == nil || g.s.jobs == nil {
		return ref
	}
	rawID := ref.track.ID
	if _, _, ok := rowServer(ref.track); ok {
		_, rawID, _ = splitServerID(ref.track.ID)
	}
	sh := g.s.jobs.selfHostedFor(ref.track)
	if local := g.s.jobs.FileAt(ref.track, ref.gen); local != "" {
		if durMS := compat.AudioDurationFile(local); durMS > 0 {
			var fileSize int64
			if st, err := os.Stat(local); err == nil {
				fileSize = st.Size()
			}
			return g.setWebDAVDuration(id, ref, durMS, fileSize, rawID, sh)
		}
	}
	if sh == nil {
		return ref
	}
	if durMS := sh.ProbeWebDAVDurationMS(ctx, rawID); durMS > 0 {
		// ProbeWebDAVDurationMS already recorded both durMS and the GET Content-Range/Length size.
		return g.setWebDAVDuration(id, ref, durMS, 0, rawID, nil)
	}
	return ref
}

func (g *tidalGateway) trackInfo(w http.ResponseWriter, r *http.Request) {
	if id, ref, ok := g.lookup(w, r.PathValue("id")); ok {
		ref = g.ensureWebDAVDuration(r.Context(), id, ref)
		// Lists preview a catalog tempo. A track on a deck is Engine's to analyse.
		t := ref.track
		if t.Provider != rekordboxScope {
			t.BPM, t.Key = 0, ""
		}
		respond(w, g.trackJSON(id, t))
	}
}

// carrierCodec is the name a file goes to Engine under. Engine 5.4.0 names the file it plays after the codecs it knows, which are these three (the
// hook makes its "aac" an mp3). Any other one gets a name without an ending, and Engine then finds no reader for it: the deck stays empty. Under a
// name it knows it looks into the file, whatever is in it, as for a legacy Vorbis one (#277).
func carrierCodec(codec, ext string) (string, string) {
	switch codec {
	case "flac", "mp3", "mp4a.40.2":
		return codec, ext
	case "alac":
		return "mp4a.40.2", "mp4"
	}
	return "mp3", "mp3" // wav, aiff, vorbis
}

// streamTarget returns the media URL, the manifest codec Engine takes, and what the file really is.
func (g *tidalGateway) streamTarget(r *http.Request, id int64, ref trackRef) (address, codec, mime string) {
	codec = "flac"
	ext := "flac"
	// A cold Spotify match has no known format yet, nor has one of Apple Music without a download helper. Keep #269's nonblocking
	// carrier filename; once cached, advertise the actual file format.
	if ref.track.Provider == "spotify" || ref.track.Provider == "applemusic" && !g.s.jobs.appleMusicHelper() {
		codec, ext = "mp3", "mp3"
	}
	if ref.file != "" {
		suffix := strings.ToLower(path.Ext(ref.file))
		codec = localCodecs[suffix]
		switch codec {
		case "mp3", "wav", "aiff":
			ext = strings.TrimPrefix(suffix, ".")
		case "flac":
		default:
			ext = "mp4"
		}
	} else if g.s.jobs != nil {
		kind := path.Ext(g.s.jobs.FileAt(ref.track, ref.gen))
		if x := g.s.along.coming(ref); kind == "" && x != nil {
			kind = "." + x.kind()
		}
		switch strings.ToLower(kind) {
		case ".flac":
			codec, ext = "flac", "flac"
		case ".mp3":
			codec, ext = "mp3", "mp3"
		case ".ogg":
			codec, ext = "vorbis", "ogg"
			if ref.track.Provider == "spotify" {
				// #277: the recognized mp3 naming tag retains a filename; the
				// native reader still probes the legacy Vorbis bytes.
				codec, ext = "mp3", "mp3"
			}
		case ".mp4", ".m4a", ".aac":
			// Engine saves this codec as .mp4, which its AAC reader opens.
			codec, ext = "mp4a.40.2", "mp4"
		case ".aif", ".aiff":
			codec, ext = "aiff", "aiff"
		case ".alac":
			codec, ext = "alac", "mp4"
		case ".wav":
			codec, ext = "wav", "wav"
		}
	}
	if isCloud(ref.track.Provider) && g.s.jobs != nil && g.s.jobs.p.Deemix != nil {
		p := g.s.jobs.FileAt(ref.track, ref.gen)
		if actual, suffix, e := providers.CloudCodec(g.s.jobs.p.Deemix.DownloadDir, filepath.Base(p)); e == nil {
			codec, ext = actual, suffix
		}
	}
	mime = streamAudioMIME("." + ext)
	if codec == "mp3" {
		mime = "audio/mpeg"
	}
	codec, ext = carrierCodec(codec, ext)
	host := r.Host
	if host == "" {
		host = "127.0.0.1:8080"
	}
	return "http://" + host + "/v1/stream/" + strconv.FormatInt(id, 10) + "." + ext, codec, mime
}

// Spotify defers a cold match to the media request to preserve #269 carrier
// isolation. Apple Music has a fixed FLAC carrier and can stream its cold body
// progressively. Other variable-codec sources download before returning a manifest.
// fetchFailStatus: a NAS track listed before the NAS changed is gone (#335).
func fetchFailStatus(err error) int {
	if errors.Is(err, errNASChanged) || errors.Is(err, errServerGone) {
		return http.StatusNotFound
	}
	if errors.Is(err, providers.ErrBeatportSubscriptionRequired) ||
		errors.Is(err, providers.ErrSoundCloudTokenExpired) ||
		errors.Is(err, providers.ErrSoundCloudEncryptedStream) ||
		errors.Is(err, providers.ErrNoFullStream) {
		return http.StatusForbidden
	}
	return http.StatusBadGateway
}

// failFetch writes a playback fetch failure. For non-streaming Beatport accounts
// (#459) and SoundCloud Go+/token failures (#484) it answers HTTP 403 with
// TIDAL's native userMessage JSON so Engine shows a clear on-screen message
// without logging the session out (401 triggers logout).
func (g *tidalGateway) failFetch(w http.ResponseWriter, err error) {
	var msg string
	if errors.Is(err, providers.ErrBeatportSubscriptionRequired) {
		msg = g.beatportSubscriptionMessage()
	} else {
		msg = g.soundCloudPlaybackMessage(err)
	}
	if msg != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":      http.StatusForbidden,
			"subStatus":   5002,
			"userMessage": msg,
			"error":       msg,
		})
		return
	}
	fail(w, fetchFailStatus(err), err)
}

func (g *tidalGateway) knownCodec(w http.ResponseWriter, r *http.Request, ref trackRef) bool {
	return g.knownCodecAt(w, r, 0, ref)
}

func (g *tidalGateway) knownCodecAt(w http.ResponseWriter, r *http.Request, id int64, ref trackRef) bool {
	j := g.s.jobs
	if isNASKey(trackKey(ref.track)) && ref.gen != j.NASGen() { // also for a cached file (#335)
		fail(w, http.StatusNotFound, errNASChanged)
		return false
	}
	if !g.s.peerTrackLive(ref.track) {
		fail(w, http.StatusNotFound, errServerGone)
		return false
	}
	if g.pause != nil {
		g.pause("codec")
	}
	if ref.file != "" || ref.track.Provider == "spotify" || ref.track.Provider == "applemusic" || j == nil {
		return true
	}
	if local := j.FileAt(ref.track, ref.gen); local != "" {
		if isCloud(ref.track.Provider) {
			if _, _, e := providers.CloudCodec(j.p.Deemix.DownloadDir, filepath.Base(local)); e != nil {
				fail(w, 422, e)
				return false
			}
		}
		if ref.track.Provider == webdavScope && ref.track.DurationMS == 0 {
			if id == 0 {
				g.mu.Lock()
				id = g.ids[refKey(ref)]
				g.mu.Unlock()
			}
			if id != 0 {
				g.ensureWebDAVDuration(r.Context(), id, ref)
			}
		}
		return true
	}
	// These providers can deliver different codecs regardless of the quality setting.
	switch ref.track.Provider {
	case providers.GoogleDrive, providers.OneDrive, officialProvider, "soundcloud", "beatport", "webdav", "subsonic", "plex", "smb", peerWebDAVProvider, peerSMBProvider:
	default:
		if !j.Lossy() {
			return true
		}
	}
	timeout := manifestFetchTimeout
	fetchCtx, cancel := context.WithTimeout(forDeck(r.Context()), timeout)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout + 5*time.Second))
	local, along, err := g.fetchFor(fetchCtx, r, ref)
	if err != nil {
		g.logManifestError(id, ref.track, err)
		if anotherPlayers(ref.track) { // no service signed in here has it
			g.failTidalLoad(w, errAnotherPlayer)
			return false
		}
		g.failFetch(w, err)
		return false
	}
	if isCloud(ref.track.Provider) {
		if _, _, e := providers.CloudCodec(j.p.Deemix.DownloadDir, filepath.Base(local)); e != nil {
			fail(w, 422, e)
			return false
		}
	}
	if ref.track.Provider == webdavScope && ref.track.DurationMS == 0 && (local != "" || along != nil) {
		if id == 0 {
			g.mu.Lock()
			id = g.ids[refKey(ref)]
			g.mu.Unlock()
		}
		if id != 0 {
			rawID := ref.track.ID
			if _, _, ok := rowServer(ref.track); ok {
				_, rawID, _ = splitServerID(ref.track.ID)
			}
			var durMS, fileSize int64
			if along != nil {
				durMS, fileSize = along.lasts()
			} else {
				if st, statErr := os.Stat(local); statErr == nil {
					fileSize = st.Size()
				}
				durMS = compat.AudioDurationFile(local)
			}
			g.setWebDAVDuration(id, ref, durMS, fileSize, rawID, j.selfHostedFor(ref.track))
		}
	}
	return true
}
func streamAudioMIME(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp3":
		return "audio/mpeg"
	case ".mp4", ".alac", ".m4a":
		return "audio/mp4"
	case ".aif", ".aiff":
		return "audio/aiff"
	case ".wav":
		return "audio/wav"
	case ".aac":
		return "audio/aac"
	case ".ogg":
		return "audio/ogg"
	default:
		return "audio/flac"
	}
}
func (g *tidalGateway) playbackInfo(w http.ResponseWriter, r *http.Request) {
	id, ref, ok := g.playable(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if ref.track.Provider == rekordboxScope {
		g.rbxRefreshLoad(r.Context(), id)
	}
	log.Printf("stream-sync: load track=%d provider=%s scope=%s step=request api=manifest", id, ref.track.Provider, g.s.scope())
	cover := g.stageAlbumArtAhead(r.Context(), id, ref)
	if !g.knownCodecAt(w, r, id, ref) {
		return
	}
	address, codec, mime := g.streamTarget(r, id, ref)
	if ref.track.Provider == "spotify" && g.s.jobs != nil && strings.EqualFold(path.Ext(g.s.jobs.File(ref.track)), ".ogg") {
		mime = "audio/ogg" // #277: the naming tag does not change legacy Ogg bytes.
	}
	if ref.file != "" {
		mime = localMIMEs[localCodecs[strings.ToLower(path.Ext(ref.file))]]
	}
	manifest, _ := json.Marshal(map[string]any{"mimeType": mime, "codecs": codec, "encryptionType": "NONE", "urls": []string{address}})
	if ref.file == "" && ref.track.Provider != rekordboxScope && ref.track.Provider != localProvider && g.s.jobs != nil {
		if p := g.s.jobs.FileAt(ref.track, ref.gen); p != "" {
			g.s.enqueueStreamOverviewStep(id, ref.track.Provider, p, fmt.Sprintf("streaming://TIDAL/Track/%d", id), "manifest")
		} else {
			log.Printf("stream-sync: stream-overview track=%d provider=%s step=manifest result=skip reason=no-local-file", id, ref.track.Provider)
		}
	}
	cover()
	log.Printf("stream-sync: load track=%d provider=%s step=manifest codec=%s mime=%s", id, ref.track.Provider, codec, mime)
	sum := sha256.Sum256(manifest)
	payload := map[string]any{
		"trackId":            id,
		"assetPresentation":  "FULL",
		"audioMode":          "STEREO",
		"audioQuality":       "LOSSLESS",
		"manifestMimeType":   "application/vnd.tidal.bts",
		"manifestHash":       hex.EncodeToString(sum[:]),
		"manifest":           base64.StdEncoding.EncodeToString(manifest),
		"albumReplayGain":    0,
		"albumPeakAmplitude": 1,
		"trackReplayGain":    0,
		"trackPeakAmplitude": 1,
	}
	if strings.HasSuffix(r.URL.Path, "/v4") || strings.EqualFold(r.URL.Query().Get("playbackmode"), "OFFLINE") {
		now := time.Now().UTC()
		// Unix seconds, as the gateway test and the checklist gap 30 pin; Engine 5.4.0 treats them as epoch seconds
		// (still to be confirmed on a real deck, gap 30).
		payload["offlineValidUntil"] = now.Add(365 * 24 * time.Hour).Unix()
		payload["offlineRevalidateAt"] = now.Add(30 * 24 * time.Hour).Unix()
		payload["licenseSecurityToken"] = ""
	}
	respond(w, payload)
}
func (g *tidalGateway) streamURL(w http.ResponseWriter, r *http.Request) {
	id, ref, ok := g.playable(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	cover := g.stageAlbumArtAhead(r.Context(), id, ref)
	if g.knownCodecAt(w, r, id, ref) {
		address, codec, _ := g.streamTarget(r, id, ref)
		if ref.file == "" && ref.track.Provider != rekordboxScope && ref.track.Provider != localProvider && g.s.jobs != nil {
			if p := g.s.jobs.FileAt(ref.track, ref.gen); p != "" {
				g.s.enqueueStreamOverviewStep(id, ref.track.Provider, p, fmt.Sprintf("streaming://TIDAL/Track/%d", id), "streamurl")
			} else {
				log.Printf("stream-sync: stream-overview track=%d provider=%s step=streamurl result=skip reason=no-local-file", id, ref.track.Provider)
			}
		}
		cover()
		log.Printf("stream-sync: load track=%d provider=%s scope=%s step=manifest api=streamurl codec=%s", id, ref.track.Provider, g.s.scope(), codec)
		respond(w, map[string]any{"url": address, "codec": codec, "soundQuality": "LOSSLESS", "trackId": id})
	}
}

// stemsSource returns the local file of a streamed row, downloading it if needed,
// so the deck can stem it as a local track. Only a Stems request calls this;
// playback keeps using stream.
func (g *tidalGateway) stemsSource(w http.ResponseWriter, r *http.Request) {
	if id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64); err == nil && !g.tidalSignedIn() { // with a TIDAL login the row was told apart by its title (rowOfTidalSlot)
		if _, _, err := g.settleRow(r.Context(), id, false, false); errors.Is(err, errAnotherPlayer) {
			g.failTidalLoad(w, err)
			return
		}
	}
	_, ref, ok := g.playable(w, r, r.URL.Query().Get("id"))
	if !ok {
		return
	}
	if ref.file != "" { // a drive track is already local
		if p, err := localFile(ref); err != nil {
			fail(w, 404, err)
		} else {
			ids, err := internalTrackIDsSettled(r.Context(), p)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				fail(w, http.StatusServiceUnavailable, err)
				return
			}
			respond(w, map[string]any{"path": p, "trackId": ids[p]})
		}
		return
	}
	if g.s.jobs == nil {
		fail(w, 503, errors.New("worker unavailable"))
		return
	}
	if !g.s.peerTrackLive(ref.track) {
		fail(w, http.StatusNotFound, errServerGone)
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Time{})
	p, err := g.s.jobs.FetchAt(r.Context(), ref.session, ref.track, ref.guest, ref.gen)
	if err != nil {
		fail(w, fetchFailStatus(err), err)
		return
	}
	if g.pause != nil {
		g.pause("stems-write")
	}
	// One import at a time: the sweep below must not meet another request's
	// file before its record is written.
	g.s.stemsImportMu.Lock()
	defer g.s.stemsImportMu.Unlock()
	cacheDir := filepath.Dir(p)
	var reserve int64
	if d := g.s.jobs.p.Deemix; d != nil {
		reserve = d.MinFree
	}
	p = stemsImportFile(p, ref.track, reserve)
	// The row joins the Stems list of the service it was stemmed from (a server's
	// row: that server's entry in Sources).
	stemsScope := gatewayProvider(ref.track.Provider)
	if scope := rowScope(ref.track); scope != "" {
		stemsScope = scope
	}
	if v := g.sessionByID(ref.session); v != nil && v.Provider != "" {
		stemsScope = v.Provider
	}
	if stemsScope == "" || stemsScope == officialProvider {
		stemsScope = g.s.scope() // an official track (#513) has no list of its own: the list the DJ sees
	}
	if err = g.s.addStemmedAt(stemsScope, stemmedTrack{Track: ref.track, Session: ref.session, Guest: ref.guest, Path: p}, ref.gen); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errNASChanged) {
			status = http.StatusNotFound
		}
		fail(w, status, err)
		return
	}
	g.s.sweepStemsSources(r.Context(), filepath.Join(cacheDir, "Stems"))
	ids, err := internalTrackIDsSettled(r.Context(), p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		// A busy m.db is not "not imported": trackId 0 would start a second import. The UI retries.
		fail(w, http.StatusServiceUnavailable, err)
		return
	}
	// "row" is the id of this track's "Stems not ready" row in its service's
	// Stems list: the UI draws the render's progress on that row and on the
	// row that was tapped.
	respond(w, map[string]any{"path": p, "row": g.addTrack(trackRef{track: g.stemsNotice(ref.track)}), "trackId": ids[p]})
}

// stemsTrackID answers the library row of a file: in the drive's library for a file on a drive, else in the unit's own
// (engineLibrary). The UI cannot resolve it itself: while a streaming collection is open, its collectionController does not
// see the internal m.db, and a row of the Folder view is a row of Engine's temporary list, which is no library (#592).
// Read-only (#49); trackId 0 = not imported yet. With it: the library's uuid (the UI finds Engine's id of the row by it),
// whether the row has its Stems already, and why none can be written (the library's file system is read-only or full).
// The song on a deck is asked for with net=, the only name Engine gives a file there; 404 when that is no file of this unit.
func (g *tidalGateway) stemsTrackID(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if net := r.URL.Query().Get("net"); p == "" && net != "" {
		if p = g.s.deckSongFile(net); p == "" {
			http.NotFound(w, r)
			return
		}
	}
	if !filepath.IsAbs(p) || filepath.Base(p) == string(filepath.Separator) {
		fail(w, 400, errors.New("path required"))
		return
	}
	p = filepath.Clean(p)
	lib := engineLibrary(p, shadowDataRoot, g.s.mediaRoot())
	row, err := libraryRow(r.Context(), lib, p)
	row.Drive = lib != internalLibrary()
	// A drive has no library before the first song of it is loaded: that is "not imported yet", not an error.
	if errors.Is(err, os.ErrNotExist) && lib != internalLibrary() {
		err = nil
	}
	if err != nil {
		fail(w, 500, err)
		return
	}
	// The library's folder, or what will hold it.
	at := lib
	for at != filepath.Dir(at) {
		if _, err := os.Stat(at); err == nil {
			break
		}
		at = filepath.Dir(at)
	}
	free, _, readOnly, err := freeSpace(at)
	row.ReadOnly = err == nil && readOnly
	row.Full = err == nil && free < 32<<20
	respond(w, row)
}

type stemsLibraryRow struct {
	TrackID  int64  `json:"trackId"`
	UUID     string `json:"uuid,omitempty"`
	Origin   string `json:"origin,omitempty"` // "<number> <uuid>", when the row came from another library
	Stems    bool   `json:"stems,omitempty"`
	Drive    bool   `json:"drive,omitempty"` // the library is a drive's: its number is not Engine's id of the song
	ReadOnly bool   `json:"readOnly,omitempty"`
	Full     bool   `json:"full,omitempty"`
}

// libraryRow finds p's row in the library folder lib. Its Stems file is named after the row it came from (an Engine DJ
// Desktop export), else after itself.
func libraryRow(ctx context.Context, lib, p string) (row stemsLibraryRow, err error) {
	db, err := openLibraryRows(lib)
	if err != nil {
		return row, err
	}
	defer db.Close()
	if row.TrackID, err = internalTrackID(ctx, db, lib, p); err != nil || row.TrackID == 0 {
		return row, err
	}
	// A library without these tables or columns names no uuid and no origin.
	_ = db.QueryRowContext(ctx, `SELECT lower(uuid) FROM Information`).Scan(&row.UUID)
	var id sql.NullInt64
	var uuid sql.NullString
	_ = db.QueryRowContext(ctx, `SELECT originTrackId, originDatabaseUuid FROM Track WHERE id=?`, row.TrackID).Scan(&id, &uuid)
	if id.Int64 <= 0 || uuid.String == "" {
		id.Int64, uuid.String = row.TrackID, row.UUID
	}
	if uuid.String != "" {
		origin := fmt.Sprintf("%d %s", id.Int64, strings.ToLower(uuid.String))
		if origin != fmt.Sprintf("%d %s", row.TrackID, row.UUID) {
			row.Origin = origin
		}
		for _, ours := range []bool{false, true} { // Engine's folder, or ours (#545): the deck plays a file of either
			if _, err := os.Stat(filepath.Join(stems.Dir(lib, ours), origin+".stems")); err == nil {
				row.Stems = true
			}
		}
	}
	return row, nil
}

func openLibraryRows(lib string) (*sql.DB, error) {
	mdb := filepath.Join(lib, "Database2/m.db")
	if _, err := os.Stat(mdb); err != nil {
		return nil, err // os.ErrNotExist: no library there yet
	}
	return sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)")
}

// internalLibrary is Engine's library on the deck's own storage: a file under
// /data is imported there, and its Stems are written next to it.
func internalLibrary() string {
	return filepath.Join(shadowDataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library")
}

// internalTrackIDs looks up the internal library row of each imported file:
// the newest row whose own path is that file. A file name alone does not say
// which track it is, since two imports can both be "Artist - Title.flac" in
// different directories. Engine keeps a row's path relative to the library
// directory. Read-only (#49); a file that was not imported is absent from the
// answer.
func internalTrackIDs(ctx context.Context, paths ...string) (map[string]int64, error) {
	lib := internalLibrary()
	db, err := openLibraryRows(lib)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ids := map[string]int64{}
	for _, p := range paths {
		id, err := internalTrackID(ctx, db, lib, p)
		if err != nil {
			return nil, err
		}
		if id != 0 {
			ids[p] = id
		}
	}
	return ids, nil
}

// internalTrackIDsSettled retries internalTrackIDs a few times: Engine holds m.db's write
// lock while it imports or renders Stems. A missing m.db is final and comes back at once.
func internalTrackIDsSettled(ctx context.Context, paths ...string) (map[string]int64, error) {
	for try := 1; ; try++ {
		ids, err := internalTrackIDs(ctx, paths...)
		if err == nil || try == 3 || errors.Is(err, os.ErrNotExist) {
			return ids, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func internalTrackID(ctx context.Context, db *sql.DB, lib, p string) (int64, error) {
	base := filepath.Base(p)
	rows, err := db.QueryContext(ctx, `SELECT id, path FROM Track WHERE filename IN (?,?,?) ORDER BY id DESC`,
		base, norm.NFC.String(base), norm.NFD.String(base))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	want, wantErr := os.Stat(p)
	clean := filepath.Clean(p)
	var fallback int64
	for rows.Next() {
		var id int64
		var rel sql.NullString
		if err = rows.Scan(&id, &rel); err != nil {
			return 0, err
		}
		file := rel.String
		if !filepath.IsAbs(file) {
			file = filepath.Join(lib, file)
		}
		if file == clean {
			return id, nil
		}
		if wantErr != nil {
			continue
		}
		st, err := os.Stat(file)
		if err == nil && os.SameFile(want, st) {
			return id, nil
		}
		// Engine can record a different Unicode normalization. Only use
		// a missing spelling as fallback: two existing names can identify
		// different files. Prefer a later exact path or same-file hit.
		if fallback == 0 && errors.Is(err, os.ErrNotExist) && norm.NFC.String(file) == norm.NFC.String(clean) {
			fallback = id
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return fallback, nil
}

// stemsPending tells which of the imported files have no Stems yet: Engine has
// that file in its internal library and has not written "<id> <library>.stems"
// for its row. A file it cannot find out about counts as done, so a deck whose
// library it cannot read keeps the list it had.
func stemsPending(ctx context.Context, paths []string) map[string]bool {
	ids, err := internalTrackIDs(ctx, paths...)
	pending := map[string]bool{}
	if err != nil {
		return pending
	}
	for p, id := range ids {
		done, _ := filepath.Glob(filepath.Join(internalLibrary(), "Stems", fmt.Sprintf("%d *.stems", id)))
		pending[p] = len(done) == 0
	}
	return pending
}

// stemsReady reports whether p already has a rendered "<id> *.stems" file in
// Engine's internal library. With no m.db at all (non-deck storage) it returns
// true to keep the swap behaviour; an m.db it cannot read (locked during an import
// or render) is "not ready": a premature true reloads a loaded track before its Stems exist.
func stemsReady(ctx context.Context, p string) bool {
	ids, err := internalTrackIDsSettled(ctx, p)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	id := ids[p]
	if id == 0 {
		return false
	}
	done, _ := filepath.Glob(filepath.Join(internalLibrary(), "Stems", fmt.Sprintf("%d *.stems", id)))
	return len(done) > 0
}

// A download kept on a card or a drive (SD cache) is imported into that drive's library and its Stems lie there;
// stemsReady and stemsPending above know the unit's own library only. These two ask the library of each file (#592).
func (s *Server) stemsReadyAt(ctx context.Context, p string) bool {
	lib := engineLibrary(p, shadowDataRoot, s.mediaRoot())
	if lib == internalLibrary() {
		return stemsReady(ctx, p)
	}
	row, err := libraryRow(ctx, lib, p)
	return err == nil && row.Stems
}

func (s *Server) stemsPendingAt(ctx context.Context, paths []string) map[string]bool {
	var own []string
	drives := map[string]bool{}
	for _, p := range paths {
		if lib := engineLibrary(p, shadowDataRoot, s.mediaRoot()); lib == internalLibrary() {
			own = append(own, p)
		} else if row, err := libraryRow(ctx, lib, p); err == nil && row.TrackID != 0 {
			drives[p] = !row.Stems
		}
	}
	pending := stemsPending(ctx, own)
	maps.Copy(pending, drives)
	return pending
}

// stream serves a finished download (with Range support) or downloads it now;
// the CPU3 analysis/import job is queued by Jobs.Fetch and runs afterwards.
func (g *tidalGateway) stream(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	suffix := path.Ext(file)
	switch suffix {
	case ".flac", ".mp3", ".mp4", ".ogg", ".wav", ".aif", ".aiff", ".aifc", ".aac":
	default:
		http.NotFound(w, r)
		return
	}
	id, ref, ok := g.playable(w, r, strings.TrimSuffix(file, suffix))
	if !ok {
		return
	}
	started := time.Now()
	log.Printf("stream-sync: load track=%d provider=%s scope=%s step=stream result=request", id, ref.track.Provider, g.s.scope())
	if ref.file != "" { // OmniSource: straight from the drive, with Range
		mime := localMIMEs[localCodecs[strings.ToLower(path.Ext(ref.file))]]
		w.Header().Set("Content-Type", mime)
		if ref.track.CoverURL != "" { // a rekordbox computer's cover
			g.stageAlbumArtLater(id, ref.track)
		}
		if cp := rbxRunning(ref.file); cp != nil { // a rekordbox track still being copied
			cp.serve(w, r)
			return
		}
		p, err := localFile(ref)
		if err != nil {
			fail(w, 404, err)
			return
		}
		http.ServeFile(w, r, p)
		return
	}
	if g.s.jobs == nil {
		fail(w, 503, errors.New("worker unavailable"))
		return
	}
	if !g.s.peerTrackLive(ref.track) {
		fail(w, http.StatusNotFound, errServerGone)
		return
	}
	// A first play waits for Deemix; lift the server's 2-minute write limit.
	http.NewResponseController(w).SetWriteDeadline(time.Time{})
	if ref.track.Provider == "applemusic" && r.Method == http.MethodGet && r.Header.Get("Range") == "" && g.s.jobs.appleMusicHelper() {
		w.Header().Set("Content-Type", "audio/flac")
		wrote := false
		flush := func() {
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		write := func(chunk []byte) error {
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			n, err := w.Write(chunk)
			if n > 0 {
				wrote = true
			}
			return err
		}
		p, err := g.s.jobs.StreamAppleMusic(r.Context(), ref.session, ref.track, ref.guest, ref.gen, write, flush)
		if err != nil {
			log.Printf("stream-sync: load track=%d provider=%s step=stream result=failed elapsed=%s canceled=%t error_type=%T", id, ref.track.Provider, time.Since(started).Round(time.Millisecond), r.Context().Err() != nil, err)
			if wrote {
				// The answer is chunked: ending it normally would hand the deck a cut-off track as a
				// whole one. Break the connection so Engine sees the transfer fail.
				panic(http.ErrAbortHandler)
			}
			fail(w, fetchFailStatus(err), err)
			return
		}
		if !wrote {
			w.Header().Set("Content-Type", streamAudioMIME(p))
			http.ServeFile(w, r, p)
		}
		log.Printf("stream-sync: load track=%d provider=%s step=stream result=ready elapsed=%s canceled=%t mime=%s", id, ref.track.Provider, time.Since(started).Round(time.Millisecond), r.Context().Err() != nil, w.Header().Get("Content-Type"))
		g.s.enqueueStreamOverviewStep(id, ref.track.Provider, p, fmt.Sprintf("streaming://TIDAL/Track/%d", id), "stream")
		g.s.recordOfflineTrack(ref.track, p)
		if g.coverStaged(id) {
			touchCoverLoading()
		} else {
			g.stageAlbumArtLater(id, ref.track)
		}
		return
	}
	p, along, err := g.fetchFor(r.Context(), r, ref)
	if err != nil {
		log.Printf("stream-sync: load track=%d provider=%s step=stream result=failed elapsed=%s canceled=%t error_type=%T", id, ref.track.Provider, time.Since(started).Round(time.Millisecond), r.Context().Err() != nil, err)
		g.failFetch(w, err)
		return
	}
	if along != nil { // a deck can have it before it is whole (play_along.go)
		if !along.handOver(w, r, id) {
			panic(http.ErrAbortHandler) // Engine asks again at once, and gets the whole song
		}
		log.Printf("stream-sync: load track=%d provider=%s step=stream result=along elapsed=%s", id, ref.track.Provider, time.Since(started).Round(time.Millisecond))
		if g.coverStaged(id) {
			touchCoverLoading()
		} else {
			g.stageAlbumArtLater(id, ref.track)
		}
		return
	}
	w.Header().Set("Content-Type", streamAudioMIME(p))
	serve := func() { http.ServeFile(w, r, p) }
	if isCloud(ref.track.Provider) {
		if !g.s.jobs.cloudAllowed(ref.session, ref.track, ref.guest) {
			fail(w, 404, providers.ErrCloudSignIn)
			return
		}
		f, st, e := providers.OpenCloudAudio(g.s.jobs.p.Deemix.DownloadDir, filepath.Base(p))
		if e != nil {
			fail(w, 404, e)
			return
		}
		defer f.Close()
		serve = func() { http.ServeContent(w, r, filepath.Base(p), st.ModTime(), f) }
	}
	log.Printf("stream-sync: load track=%d provider=%s step=stream result=ready elapsed=%s canceled=%t mime=%s", id, ref.track.Provider, time.Since(started).Round(time.Millisecond), r.Context().Err() != nil, w.Header().Get("Content-Type"))
	g.s.enqueueStreamOverviewStep(id, ref.track.Provider, p, fmt.Sprintf("streaming://TIDAL/Track/%d", id), "stream")
	g.s.recordOfflineTrack(ref.track, p)
	if g.coverStaged(id) {
		touchCoverLoading()
	} else {
		g.stageAlbumArtLater(id, ref.track)
	}
	serve()
}

const maxConcurrentCoverRetries = 16

// stageAlbumArtLater runs stageAlbumArt by the stream request. It retries a few times:
// a rekordbox computer's cover waits for the load to give the dbserver session back.
// Coalesced per track ID and bounded so repeated cold playbackInfo/streamURL calls
// cannot fan out unbounded retry goroutines.
func (g *tidalGateway) stageAlbumArtLater(id int64, t providers.Track) {
	if t.CoverURL == "" && thumbURL(t) == "" {
		return
	}
	g.coverRetryMu.Lock()
	if g.coverRetrying == nil {
		g.coverRetrying = make(map[int64]struct{})
	}
	if _, busy := g.coverRetrying[id]; busy || len(g.coverRetrying) >= maxConcurrentCoverRetries {
		g.coverRetryMu.Unlock()
		return
	}
	g.coverRetrying[id] = struct{}{}
	g.coverRetryMu.Unlock()

	var closed <-chan struct{}
	if g.s != nil {
		closed = g.s.closed
	}
	go func() {
		defer func() {
			g.coverRetryMu.Lock()
			delete(g.coverRetrying, id)
			g.coverRetryMu.Unlock()
		}()
		for _, wait := range []time.Duration{0, 800 * time.Millisecond, 1700 * time.Millisecond, 3500 * time.Millisecond} {
			if wait > 0 {
				select {
				case <-time.After(wait):
				case <-closed:
					return
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			ok := g.stageAlbumArt(ctx, id, t)
			cancel()
			if ok {
				return
			}
		}
	}()
}
