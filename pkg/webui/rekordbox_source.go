package webui

// rekordbox on a computer as a deck source. With Pro DJ Link on and rekordbox's LINK
// seen on the network, the deck's browser lists "rekordbox (<computer name>)": its
// tracks and playlists, read over dbserver (prolink.RekordboxLink). A row's audio file
// is found next to the deck, then plays like a drive track (/v1/stream, with Range):
//   - a network share of the computer's music folder (mounts), with the setting
//     rekordbox_share naming which folder of the computer that share shows;
//   - else that configured share over SMB2/3 in Go, copied under the same staging budget;
//   - else the computer's own NFS export, copied under the Pro DJ Link staging budget;
//   - else the deck says the computer does not share its files.

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/Cd1s/EngineX-OS/internal/smbclient"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"golang.org/x/text/unicode/norm"
)

// rbxAnalysisWait is how long a load's answer waits for its analysis. A variable for tests.
var rbxAnalysisWait = 3 * time.Second

const (
	rekordboxScope   = "rekordbox" // the deck's source id, its playlists' and its tracks' provider
	rbxCacheDir      = ".rekordbox-cache"
	rbxMaxFile       = 1 << 30
	rbxProbeTime     = 3 * time.Second
	rbxPresenceEvery = 2 * time.Second  // shorter than the UI poll, so timer jitter never skips a check
	rbxPresenceKeep  = 30 * time.Second // a player that is on the link and too busy to answer keeps its medium for so long
	rbxCopyTime      = 15 * time.Minute
	rbxPortmap       = 50111
	rbxArtTime       = 3 * time.Second
)

// uiScopes are the sources the deck's browser can show: the services, rekordbox
// while a computer with rekordbox is on the link, and nas when configured.
var uiScopes = append(slices.Clone(uiServices), rekordboxScope, nasScope) // and each server's "<kind>:<id>"

type rbxLink interface {
	Tracks() ([]prolink.RekordboxTrack, error)
	Playlists(uint32) ([]prolink.RekordboxItem, error)
	PlaylistTracks(uint32) ([]prolink.RekordboxTrack, error)
	Path(uint32) (string, error)
	Close()
}

// Hooks for the tests.
var (
	dialRekordbox = func(ctx context.Context, ip net.IP, player byte) (rbxLink, error) {
		return prolink.DialRekordbox(ctx, ip, player)
	}
	// deckPlayer is the deck's own Pro DJ Link player number, so two decks ask the computer as
	// two players; 0 while it has none (not announcing), and the client then asks as 5.
	deckPlayer = func(s *Server) byte { return s.prolinkExport.Status().Number }
	lookupAddr = net.DefaultResolver.LookupAddr
	rbxExport  = "/"
	rbxRoom    = prolink.StageRoom
	rbxNFS     = func(ip net.IP) *prolink.NFSClient {
		c := &prolink.NFSClient{IP: ip, Portmap: rbxPortmap, Timeout: 400 * time.Millisecond}
		if os.Geteuid() == 0 {
			c.SourcePort = 1023 // some NFS servers only answer privileged ports
		}
		return c
	}
	rbxSession sync.Mutex // the computer serves one session per asking player: ours run one at a time
	rbxNames   = struct {
		sync.Mutex
		m map[string]string
	}{m: map[string]string{}}
)

// rbxTexts are the deck's words for this source, by uiLanguages order: en, zh-Hans, zh-Hant, es.
var rbxTexts = map[string][4]string{
	"tracks":     {"Tracks", "曲目", "曲目", "Pistas"},
	"back":       {"Back", "返回上一级", "返回上一層", "Atrás"},
	"none":       {"No computer with rekordbox found on Pro DJ Link", "Pro DJ Link 上没有找到运行 rekordbox 的电脑", "Pro DJ Link 上沒有找到執行 rekordbox 的電腦", "No se encontró ningún ordenador con rekordbox en Pro DJ Link"},
	"unreadable": {"Could not read the rekordbox library", "无法读取 rekordbox 资料库", "無法讀取 rekordbox 資料庫", "No se pudo leer la biblioteca de rekordbox"},
	"noshare":    {"This computer does not share files with EngineX; set up a network share of your music folder", "这台电脑没有向 EngineX 共享文件；请把音乐文件夹设为网络共享", "這台電腦沒有向 EngineX 分享檔案；請把音樂資料夾設為網路共用", "Este ordenador no comparte archivos con EngineX; configura una carpeta de red compartida con tu música"},
	"format":     {"This file type cannot be loaded from rekordbox (MP3, FLAC, AAC, WAV and AIFF only)", "无法从 rekordbox 加载这种文件（仅支持 MP3、FLAC、AAC、WAV、AIFF）", "無法從 rekordbox 載入這種檔案（僅支援 MP3、FLAC、AAC、WAV、AIFF）", "Este tipo de archivo no se puede cargar desde rekordbox (solo MP3, FLAC, AAC, WAV y AIFF)"},
	"noroom":     {"No room on the drive to copy this track", "存储空间不足，无法复制这首曲目", "儲存空間不足，無法複製這首曲目", "No hay espacio en la unidad para copiar esta pista"},
}

func (s *Server) rbxText(key string) string {
	s.uiMu.Lock()
	lang := s.loadUI().Language
	s.uiMu.Unlock()
	return rbxTexts[key][max(0, slices.Index(uiLanguages, lang))]
}

type rbxHost struct{ IP, Name string }

// rekordboxHost is the computer with rekordbox on the link, once Pro DJ Link is on.
func (s *Server) rekordboxHost() *rbxHost {
	s.uiMu.Lock()
	on := s.loadUI().ProlinkShare
	s.uiMu.Unlock()
	return s.rekordboxHostIf(on)
}

func (s *Server) rekordboxHostIf(on bool) *rbxHost {
	if !on {
		return nil
	}
	for _, d := range s.mergedDevices() {
		if prolink.IsRekordbox(d) && time.Since(d.LastSeen) <= prolink.DeviceTimeout && net.ParseIP(d.Address) != nil {
			if !s.rekordboxReady(d.Address) {
				continue
			}
			return &rbxHost{d.Address, rbxName(d.Address)}
		}
	}
	return nil
}

func (s *Server) rekordboxAvailable(ip string) bool {
	host := s.rekordboxHost()
	return host != nil && host.IP == ip
}

// A computer keeps announcing even with LINK off. Only a successful library-port
// query confirms the source; this memory is never restored from a snapshot at boot.
type rbxPresence struct {
	checked, seen time.Time
	checking      bool
	found         bool // at the last look that got an answer
	silent        bool // the last look got none
}

// rekordboxReady never waits on the network in a UI/browse request. Polls refresh
// one bounded query, without opening a dbserver session or disturbing a load.
func (s *Server) rekordboxReady(ip string) bool {
	s.rbxPresenceMu.Lock()
	defer s.rbxPresenceMu.Unlock()
	now := time.Now()
	// Drop abandoned IPs without discarding a recent reply or an in-flight query.
	for addr, p := range s.rbxPresence {
		if !p.checking && now.Sub(p.checked) > prolink.DeviceTimeout && now.Sub(p.seen) > prolink.DeviceTimeout {
			delete(s.rbxPresence, addr)
		}
	}
	if s.rbxPresence == nil {
		s.rbxPresence = make(map[string]*rbxPresence)
	}
	p := s.rbxPresence[ip]
	if p == nil {
		p = &rbxPresence{}
		s.rbxPresence[ip] = p
	}
	if !p.checking && now.Sub(p.checked) >= rbxPresenceEvery {
		p.checked, p.checking = now, true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), rbxProbeTime)
			defer cancel()
			_, err := prolink.RekordboxPort(ctx, net.ParseIP(ip))
			s.rbxPresenceMu.Lock()
			defer s.rbxPresenceMu.Unlock()
			if err == nil {
				p.seen = time.Now()
			}
			p.found, p.checking = err == nil, false
		}()
	}
	// Nobody asks while Engine starts again: a computer that answered last time keeps its place until this look is back.
	return !p.seen.IsZero() && (now.Sub(p.seen) <= prolink.DeviceTimeout || p.checking && p.found)
}

// rbxName is the computer's name, from the network's reverse lookup of its address. The
// address stands in until that answers: the status poll never waits for it.
func rbxName(ip string) string {
	rbxNames.Lock()
	defer rbxNames.Unlock()
	if name, ok := rbxNames.m[ip]; ok {
		return name
	}
	rbxNames.m[ip] = ip
	lookup := lookupAddr
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if names, err := lookup(ctx, ip); err == nil && len(names) > 0 {
			rbxNames.Lock()
			rbxNames.m[ip], _, _ = strings.Cut(strings.TrimSuffix(names[0], "."), ".")
			rbxNames.Unlock()
		}
	}()
	return ip
}

func rbxListID(ip, list string) string { return "rbx\x00" + ip + "\x00" + list }

// rbxPlaylistsPage answers a playlists request while the deck shows rekordbox: the level the
// browse is at (rbxLocation), never the folders below it. A row that moves the browse (a folder
// or the one that goes back up) is marked "enginexFolder" for clients that read the page.
func (g *tidalGateway) rbxPlaylistsPage(w http.ResponseWriter, r *http.Request) {
	favorites := strings.HasSuffix(r.URL.Path, "/favorites/playlists")
	items := []any{}
	var rows []rbxNavRow
	here, gen := g.rbxPlace()
	loc := g.rbxPlaylists(r.Context(), here, func(v map[string]any, leads *rbxLocation) {
		if leads != nil {
			title, _ := v["title"].(string)
			rows = append(rows, rbxNavRow{index: len(items), title: title, target: *leads})
			v["enginexFolder"] = true
		}
		if favorites { // as for the services: the playlist wrapped in "item", its fields repeated flat
			flat := map[string]any{"item": v}
			for k, f := range v {
				flat[k] = f
			}
			v = flat
		}
		items = append(items, v)
	})
	// A client that went away leaves a page that may be cut short (the dial failed with it), and
	// one the browse has moved on from is out of date: neither may change where the browse is.
	if r.Context().Err() == nil {
		g.setRbxPage(loc, rows, gen)
	}
	respond(w, page(r, 100, items))
}

// rbxLib is a library on the link: the computer's, or a player's medium. Its top level shows
// with prefix before each title, so the libraries stay apart on one page.
type rbxLib struct {
	key, prefix string
	medium      bool
}

// rbxPlaylists lists one level: at the top, the first level of every library on the link (its
// tracks, its folders and its playlists); inside a folder, that folder's own, below a row that
// goes back up. Folders are read when a DJ opens them, so the page never waits for the tree.
// leads is given the place a row moves the browse to. It returns the place the page is for.
func (g *tidalGateway) rbxPlaylists(ctx context.Context, loc rbxLocation, add func(v map[string]any, leads *rbxLocation)) rbxLocation {
	row := func(id, title string) {
		ref := playlistRef{provider: rekordboxScope, list: providers.Playlist{ID: id, Title: title}}
		add(g.refJSON(g.addPlaylist(ref), ref), nil)
	}
	leading := func(id, title string, leads rbxLocation) {
		ref := playlistRef{provider: rekordboxScope, list: providers.Playlist{ID: id, Title: title}}
		add(g.refJSON(g.addPlaylist(ref), ref), &leads)
	}
	notice := func(key string) {
		ref := playlistRef{provider: listNoticeProvider, list: providers.Playlist{ID: rekordboxScope, Title: g.s.rbxText(key)}}
		add(g.refJSON(g.addPlaylist(ref), ref), nil)
	}
	host, players := g.s.rekordboxHost(), g.s.rbxPlayers()
	if host == nil && len(players) == 0 {
		notice("none")
		return rbxLocation{}
	}
	if host != nil { // for a search, once the page is answered (#580)
		defer g.rbxIndexStart(host.IP)
	}
	defer rbxClaim()()
	rbxSession.Lock()
	defer rbxSession.Unlock()
	var libs []rbxLib
	if host != nil {
		libs = append(libs, rbxLib{key: host.IP})
	}
	// The players' media: what a CDJ would browse over Pro DJ Link.
	for _, d := range players {
		for _, slot := range []byte{3, 2} {
			libs = append(libs, rbxLib{key: rbxMediaKey(d.Address, slot), prefix: rbxMediaName(d, slot) + " / ", medium: true})
		}
	}
	open := func(lib rbxLib) (rbxLink, func()) {
		dial, cancel := ctx, func() {}
		if lib.medium {
			dial, cancel = context.WithTimeout(ctx, rbxProbeTime)
		}
		link, err := g.s.rbxDial(dial, lib.key)
		if err != nil {
			cancel()
			return nil, nil
		}
		return link, func() { link.Close(); cancel() }
	}
	// level lists the folders and playlists inside the folders of path, outermost first (none:
	// the library's top).
	level := func(lib rbxLib, link rbxLink, path []uint32) {
		var folder uint32
		if len(path) > 0 {
			folder = path[len(path)-1]
		}
		here := rbxLocation{key: lib.key, path: path}
		prefix := lib.prefix
		if len(path) == 0 {
			row(rbxListID(lib.key, "all"), prefix+g.s.rbxText("tracks"))
		} else {
			prefix = "" // inside a folder the page is of one library
			up := here.up()
			var parent uint32
			if len(up.path) > 0 {
				parent = up.path[len(up.path)-1]
			}
			leading(rbxNavUpList(lib.key, parent), rbxUpMark+g.s.rbxText("back"), up)
		}
		items, err := link.Playlists(folder)
		for _, it := range items {
			switch it.Kind {
			case prolink.RekordboxPlaylist:
				row(rbxListID(lib.key, strconv.FormatUint(uint64(it.ID), 10)), rbxPlaylistTitle(prefix, it.Label))
			case prolink.RekordboxFolder:
				if len(path) < rbxNavDepth && !slices.Contains(path, it.ID) {
					leading(rbxNavFolderList(lib.key, it.ID), rbxFolderMark+prefix+it.Label, here.in(it.ID))
				}
			}
		}
		if err != nil {
			notice("unreadable")
		}
	}
	if loc.key != "" {
		for _, lib := range libs {
			if lib.key != loc.key {
				continue
			}
			if link, closeLink := open(lib); link != nil {
				level(lib, link, loc.path)
				closeLink()
			} else {
				leading(rbxNavUpList(lib.key, 0), rbxUpMark+g.s.rbxText("back"), rbxLocation{})
				notice("unreadable")
			}
			return loc
		}
		// The library left the link since the page the DJ opened it from: the top it is.
	}
	for _, lib := range libs {
		if link, closeLink := open(lib); link != nil {
			level(lib, link, nil)
			closeLink()
		} else if !lib.medium {
			notice("unreadable")
		}
	}
	return rbxLocation{}
}

// rbxPlaylistTitle is a playlist's title as the page shows it. A name that starts like a row
// that moves the browse gets a space first, so a playlist is never taken for one.
func rbxPlaylistTitle(prefix, label string) string {
	title := prefix + label
	if strings.HasPrefix(title, rbxFolderMark) || strings.HasPrefix(title, rbxUpMark) {
		title = " " + title
	}
	return title
}

// rbxRows reads a list of the computer's tracks, and where the first one's file is. role is what the list will be sorted
// by: a computer is only asked for the ratings, or one of the values of rbxFillColumn, when it is that.
func (g *tidalGateway) rbxRows(ctx context.Context, ip, list, role string) ([]prolink.RekordboxTrack, string, error) {
	rbxSession.Lock()
	defer rbxSession.Unlock()
	link, err := g.s.rbxDial(ctx, ip)
	if err != nil {
		return nil, "", err
	}
	defer link.Close()
	var rows []prolink.RekordboxTrack
	if list == "all" {
		rows, err = link.Tracks()
	} else {
		id, perr := strconv.ParseUint(list, 10, 32)
		if perr != nil || id > 1<<32-1 {
			return nil, "", errors.New("rekordbox: invalid playlist id")
		}
		rows, err = link.PlaylistTracks(uint32(id))
	}
	if len(rows) == 0 {
		return nil, "", err
	}
	first, _ := link.Path(rows[0].ID)
	if l, ok := link.(interface {
		Ratings(playlist uint32, collection bool) (map[uint32]int, error)
	}); ok && role == "rating" { // a player's medium has them in its rows
		id, _ := strconv.ParseUint(list, 10, 32)
		stars, _ := l.Ratings(uint32(id), list == "all")
		for i := range rows {
			rows[i].Rating = stars[rows[i].ID]
		}
	}
	if l, ok := link.(rbxColumnLink); ok {
		rbxFillColumn(l, list, role, rows)
	}
	return rows, first, err
}

// sortRbxRows puts the rows of a player's or a computer's list in the order chosen in the sort menu (#579). Its own order can be turned round
// as well, as Engine does it with a playlist of a drive.
func sortRbxRows(ip string, slot byte, rows []prolink.RekordboxTrack, role, order string) []prolink.RekordboxTrack {
	switch role {
	case "default", "playorder":
		if order == "desc" {
			slices.Reverse(rows)
		}
		return rows
	case "genre", "comment", "year", "dateimported":
		sortRbxValues(rows, role, order == "desc")
		return rows
	}
	refs, byID := make([]trackRef, len(rows)), make(map[string]prolink.RekordboxTrack, len(rows))
	for i, t := range rows {
		refs[i] = rbxTrackRef(ip, slot, t)
		byID[refs[i].track.ID] = t
	}
	sortStreamingTracks(refs, role, order)
	for i := range refs {
		rows[i] = byID[refs[i].track.ID]
	}
	return rows
}

// rbxBackgroundPrefetchMax bounds how many tracks a browse's background analysis
// prefetch registers and analyses, so >40k collections never evict page 1 from the
// gateway map (maxTracks = 40000) or churn /run tmpfs.
const rbxBackgroundPrefetchMax = 1000

type rbxPrefetchTarget struct {
	id  int64
	tid uint32
}

func rbxTrackRef(ip string, slot byte, t prolink.RekordboxTrack) trackRef {
	// The list shows the key as the wheel notation or not at all: its tempo column reads nothing else.
	key := ""
	if n, mode, ok := enginedb.Camelot(t.Key); ok {
		key = fmt.Sprintf("%d%c", n, mode)
	}
	ref := trackRef{track: providers.Track{
		ID:         "rbx\x00" + ip + "\x00" + strconv.FormatUint(uint64(t.ID), 10),
		Title:      t.Title,
		Artist:     t.Artist,
		BPM:        t.BPM,
		Key:        key,
		DurationMS: t.DurationMS,
		Rating:     t.Rating,
		Provider:   rekordboxScope,
	}}
	if slot == 0 && t.Art != 0 { // a computer's cover; a player's medium is left as it was
		ref.track.CoverURL = rbxCoverScheme + ip + "/" + strconv.FormatUint(uint64(t.Art), 10)
	}
	return ref
}

func (g *tidalGateway) rbxRegisterRows(ip string, slot byte, rows []prolink.RekordboxTrack) ([]any, []rbxPrefetchTarget) {
	items := make([]any, 0, len(rows))
	targets := make([]rbxPrefetchTarget, 0, len(rows))
	admitted := make([]trackRef, 0, len(rows))
	for _, t := range rows {
		ref := rbxTrackRef(ip, slot, t)
		id := g.addTrack(ref)
		if id == 0 {
			continue
		}
		admitted = append(admitted, ref)
		targets = append(targets, rbxPrefetchTarget{id: id, tid: t.ID})
		v := g.rowJSON(id, ref.track)
		flat := map[string]any{"item": v, "type": "track"}
		for k, f := range v {
			flat[k] = f
		}
		items = append(items, flat)
	}
	g.prewarmArt(admitted)
	return items, targets
}

// rbxTracks answers a rekordbox list's tracks. When none of the computer's files can be
// reached, the first row says so: better than a load that fails.
func (g *tidalGateway) rbxTracks(w http.ResponseWriter, r *http.Request, ref playlistRef) {
	_, rest, _ := strings.Cut(ref.list.ID, "\x00")
	ip, list, _ := strings.Cut(rest, "\x00")
	if rbxNavList(list) { // a row that opens a folder or goes back up holds no tracks
		respond(w, page(r, 500, []any{}))
		return
	}
	defer rbxClaim()() // the rows, the file check and the analysis prefetch go before covers
	prefetch := g.rbxBrowse.begin()
	role, order := g.streamSort(r)
	rows, first, err := g.rbxRows(r.Context(), ip, list, role)
	if err != nil && len(rows) == 0 {
		openErr := errors.New(g.s.rbxText("unreadable"))
		g.logPlaylistOpenFailure(r, http.StatusBadGateway, ref.list.ID, &ref, openErr)
		fail(w, http.StatusBadGateway, openErr)
		return
	}
	var notice []any
	if first != "" {
		if _, _, _, err := g.rbxFind(r.Context(), ip, first); err != nil {
			notice = g.trackItems("", false, []providers.Track{{Provider: listNoticeProvider, ID: "rekordbox-files", Title: g.s.rbxText("noshare")}})
		}
	}
	noticeCount := len(notice)
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, lerr := strconv.Atoi(q.Get("limit"))
	if lerr != nil || limit <= 0 {
		limit = 500
	}
	total := noticeCount + len(rows)
	offset = max(0, min(offset, total))
	end := min(total, offset+min(limit, 10000))

	pageItems := make([]any, 0, end-offset)
	if offset < noticeCount {
		pageItems = append(pageItems, notice[offset:min(end, noticeCount)]...)
	}
	rowStart := max(0, offset-noticeCount)
	rowEnd := max(rowStart, end-noticeCount)
	_, slot := rbxMedia(ip)
	rows = sortRbxRows(ip, slot, rows, role, order)
	trackItems, pageTargets := g.rbxRegisterRows(ip, slot, rows[rowStart:rowEnd])
	g.rbxShown.note(ip+"\x00"+list, list != "all", slot != 0, role, rbxShownRows(rows[rowStart:rowEnd], pageTargets))
	pageItems = append(pageItems, trackItems...)
	dropped := (rowEnd - rowStart) - len(pageTargets)
	result := map[string]any{
		"limit":              limit,
		"offset":             offset,
		"totalNumberOfItems": total - dropped,
		"items":              pageItems,
	}

	front, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(prefetch, cancel)
	if g.rbxPrefetch(front, ip, pageTargets) {
		rbxMarkLoading()
	}
	stop()
	cancel()
	respond(w, result)
	if slot == 0 && len(rows) != 0 {
		var extraRows []prolink.RekordboxTrack
		if rem := rbxBackgroundPrefetchMax - (rowEnd - rowStart); rem > 0 {
			after := rows[rowEnd:min(len(rows), rowEnd+rem)]
			extraRows = append(extraRows, after...)
			if rem -= len(after); rem > 0 && rowStart > 0 {
				extraRows = append(extraRows, rows[:min(rowStart, rem)]...)
			}
		}
		bgTargets := pageTargets
		if len(bgTargets) > rbxBackgroundPrefetchMax {
			bgTargets = bgTargets[:rbxBackgroundPrefetchMax]
		}
		if len(bgTargets) > 0 || len(extraRows) > 0 {
			g.rbxBrowse.enqueue(prefetch, func() {
				release := rbxClaim()
				defer release()
				g.rbxPrefetchContinue(prefetch, ip, bgTargets, extraRows)
			})
		}
	}
}

// rbxCoverScheme marks a cover the computer's rekordbox holds: rekordbox-art://<ip>/<artwork id>.
// The gateway's art cache and /v1/enginex/art serve it like a service's cover link.
const rbxCoverScheme = "rekordbox-art://"

// rbxArtTurn lets covers use the dbserver session only when nothing else wants it: a list,
// a load or an analysis read claims it, which ends a cover being read at once (its context is
// cancelled, closing the connection) and keeps new ones out until released.
var rbxArtTurn struct {
	sync.Mutex
	claims int
	cancel context.CancelFunc
}

func rbxClaim() (release func()) {
	rbxArtTurn.Lock()
	rbxArtTurn.claims++
	if rbxArtTurn.cancel != nil {
		rbxArtTurn.cancel()
	}
	rbxArtTurn.Unlock()
	return func() {
		rbxArtTurn.Lock()
		rbxArtTurn.claims--
		rbxArtTurn.Unlock()
	}
}

// rbxArtTake takes the session for a cover when it is free and unclaimed.
func rbxArtTake(cancel context.CancelFunc) bool {
	rbxArtTurn.Lock()
	defer rbxArtTurn.Unlock()
	if rbxArtTurn.claims > 0 || !rbxSession.TryLock() {
		return false
	}
	rbxArtTurn.cancel = cancel
	return true
}

func rbxArtRelease() {
	rbxArtTurn.Lock()
	rbxArtTurn.cancel = nil
	rbxArtTurn.Unlock()
	rbxSession.Unlock()
}

// rbxArtPixels bounds a cover's decoded size; rekordbox's own are far smaller.
const rbxArtPixels = 1600 * 1600

// rbxArt reads a cover over dbserver (0x2003) from the computer on the link now, waiting at
// most rbxArtTime for a free session. Only a JPEG, or a PNG it re-encodes as JPEG (Engine's
// stm.db covers are JPEG), within maxArtBytes and rbxArtPixels is a cover.
func (g *tidalGateway) rbxArt(ctx context.Context, address string) []byte {
	ip, n, _ := strings.Cut(strings.TrimPrefix(address, rbxCoverScheme), "/")
	art, err := strconv.ParseUint(n, 10, 32)
	if host := g.s.rekordboxHost(); err != nil || art == 0 || art > 1<<32-1 || host == nil || host.IP != ip {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, rbxArtTime)
	defer cancel()
	// Reserve before reading any payload, not after: slow decodes must not
	// accumulate a separate full cover for every waiting HTTP request.
	if !rekordboxCovers.take(ctx) {
		return nil
	}
	defer rekordboxCovers.release()
	for waits := false; !rbxArtTake(cancel); {
		if !waits { // the search's read of the collection steps aside for a cover too
			waits = true
			rbxArtWaiters.Add(1)
			defer rbxArtWaiters.Add(-1)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(20 * time.Millisecond):
		}
	}
	link, err := g.s.rbxDial(ctx, ip)
	var data []byte
	if err == nil {
		if a, ok := link.(interface{ Artwork(uint32) ([]byte, error) }); ok {
			data, err = a.Artwork(uint32(art))
		}
		link.Close()
	}
	rbxArtRelease()
	if err != nil || len(data) > maxArtBytes {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width*cfg.Height > rbxArtPixels || format != "jpeg" && format != "png" {
		return nil
	}
	if format == "jpeg" {
		if !validCompleteJPEG(data) {
			return nil
		}
		return data
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var b bytes.Buffer
	if jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}) != nil || b.Len() > maxArtBytes {
		return nil
	}
	return b.Bytes()
}

// validCompleteJPEG verifies a JPEG stream's segment framing and trailing EOI
// marker (FF D9) without decoding a full RGBA pixel buffer in RAM.
func validCompleteJPEG(data []byte) bool {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return false
	}
	i := 2
	sawSOS := false
	for i < len(data) {
		if data[i] != 0xff {
			return false
		}
		for i < len(data) && data[i] == 0xff {
			i++
		}
		if i >= len(data) {
			return false
		}
		marker := data[i]
		i++
		if marker == 0xd9 { // EOI
			return sawSOS
		}
		if marker == 0x00 || (marker >= 0xd0 && marker <= 0xd8) || marker == 0x01 {
			continue
		}
		if i+2 > len(data) {
			return false
		}
		segLen := int(data[i])<<8 | int(data[i+1])
		if segLen < 2 || i+segLen > len(data) {
			return false
		}
		i += segLen
		if marker == 0xda { // SOS: scan entropy-coded data until next non-stuffed, non-RST marker
			sawSOS = true
			for i < len(data) {
				if data[i] != 0xff {
					i++
					continue
				}
				j := i + 1
				for j < len(data) && data[j] == 0xff {
					j++
				}
				if j >= len(data) {
					return false
				}
				next := data[j]
				if next == 0x00 || (next >= 0xd0 && next <= 0xd7) {
					i = j + 1
					continue
				}
				// Reached a real marker (EOI or next segment header).
				i = j - 1
				break
			}
		}
	}
	return false
}

// rbxPath is a path of the computer as one slash-separated absolute path, whichever its system.
func rbxPath(p string) string {
	return path.Clean("/" + strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"))
}

// validRekordboxShare accepts the setting: a folder of the computer, or empty.
func validRekordboxShare(p string) bool {
	return len(p) <= 512 && !strings.ContainsFunc(p, unicode.IsControl)
}

// rbxSplitDrive extracts a Windows drive letter ("J:\Music\a.mp3", "J:/Music/a.mp3",
// or "/J:/Music/a.mp3") as uppercase ASCII letter ('J') and clean slash-rooted relative
// path ("/Music/a.mp3"). Non-Windows paths return hasDrive=false.
func rbxSplitDrive(p string) (drive byte, rel string, hasDrive bool) {
	s := strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	s = strings.TrimLeft(s, "/")
	if len(s) >= 2 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) && s[1] == ':' && (len(s) == 2 || s[2] == '/') {
		d := s[0]
		if d >= 'a' && d <= 'z' {
			d -= 'a' - 'A'
		}
		return d, path.Clean("/" + s[2:]), true
	}
	return 0, rbxPath(p), false
}

// rbxExportDrive returns the Windows drive letter represented by an NFS export directory
// such as "/J/", "/J", "/J:/", "J:/", "J:\", or "J:" (case-insensitive).
func rbxExportDrive(ex string) (byte, bool) {
	s := strings.TrimSpace(strings.ReplaceAll(ex, `\`, "/"))
	s = strings.Trim(s, "/")
	if len(s) == 2 && s[1] == ':' {
		s = s[:1]
	}
	if len(s) == 1 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) {
		d := s[0]
		if d >= 'a' && d <= 'z' {
			d -= 'a' - 'A'
		}
		return d, true
	}
	return 0, false
}

// rbxCanonicalDrivePath normalizes a Windows drive letter in a cleaned rbxPath to uppercase
// ("/j:/Music/a.mp3" -> "/J:/Music/a.mp3") so prefix comparisons do not fail on drive case.
func rbxCanonicalDrivePath(p string) string {
	if d, rel, ok := rbxSplitDrive(p); ok {
		if rel == "/" {
			return fmt.Sprintf("/%c:", d)
		}
		return fmt.Sprintf("/%c:%s", d, rel)
	}
	return rbxPath(p)
}

// rbxCutSharePrefix strips one configured folder prefix from rbPath, allowing Windows
// drive-letter case differences ("j:\Music" vs "J:\Music").
func rbxCutSharePrefix(rbPath, rawPrefix string) (string, bool) {
	prefix := rbxCanonicalDrivePath(rawPrefix)
	p := rbxCanonicalDrivePath(rbPath)
	if prefix != "/" {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok || !strings.HasPrefix(rest, "/") {
			return "", false
		}
		p = rest
	}
	return prolink.SafeRel(p)
}

// rbxShareRels maps a computer path into candidate relative paths inside configured shares.
// Multiple folders may be separated with ';' (for example "J:\Music; C:\Music" on Windows);
// the full setting is tried verbatim first so a folder containing ';' keeps working.
func (s *Server) rbxShareRels(rbPath string) []string {
	s.uiMu.Lock()
	raw := strings.TrimSpace(s.loadUI().RekordboxShare)
	s.uiMu.Unlock()
	var out []string
	add := func(prefix string) {
		if rel, ok := rbxCutSharePrefix(rbPath, prefix); ok && !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	if raw == "" {
		add("")
		return out
	}
	add(raw)
	if strings.Contains(raw, ";") {
		for _, part := range strings.Split(raw, ";") {
			if part = strings.TrimSpace(part); part != "" {
				add(part)
			}
		}
	}
	return out
}

// rbxShareRel maps a computer path into the folder shown by its configured share.
func (s *Server) rbxShareRel(rbPath string) (string, bool) {
	rels := s.rbxShareRels(rbPath)
	if len(rels) == 0 {
		return "", false
	}
	return rels[0], true
}

func (s *Server) rbxShareFile(rbPath string) (file, root string) {
	rels := s.rbxShareRels(rbPath)
	if len(rels) == 0 {
		return "", ""
	}
	mounts := s.loadMounts()
	for _, rel := range rels {
		for _, m := range mounts {
			if !mountedAt(m.MountPoint) {
				continue
			}
			// macOS keeps names in either Unicode form; the share may show the other one.
			for _, name := range []string{rel, norm.NFC.String(rel), norm.NFD.String(rel)} {
				if st, err := os.Stat(filepath.Join(m.MountPoint, name)); err == nil && st.Mode().IsRegular() {
					return filepath.Join(m.MountPoint, name), m.MountPoint
				}
			}
		}
	}
	return "", ""
}

type rbxNFSTarget struct {
	export string
	path   string
	utf8   bool
}

type rbxRemote struct {
	nfs     *prolink.NFSClient
	export  string
	utf8    bool
	nfsInfo *prolink.NFSFile
	mount   RemoteMount
	path    string
	info    os.FileInfo
}

// rbxMatchExport checks whether an NFS export from MOUNTPROC_EXPORT covers rbPath, returning
// the relative lookup path inside that export and a specificity score (higher = more specific).
func rbxMatchExport(rbPath string, ex prolink.NFSExport) (rel string, score int, ok bool) {
	dir := strings.TrimSpace(ex.Dir)
	if dir == "" {
		return "", 0, false
	}
	drive, driveRel, hasDrive := rbxSplitDrive(rbPath)
	if dir == "/" {
		return rbxPath(rbPath), 1, true
	}
	if hasDrive {
		if exDrive, isDriveRoot := rbxExportDrive(dir); isDriveRoot {
			if exDrive == drive {
				return driveRel, 10, true
			}
			return "", 0, false
		}
	}
	// Subdirectory export, e.g. "/Users/dj/Music", "J:\Music", or "/J/Music".
	normEx := rbxCanonicalDrivePath(dir)
	normPath := rbxCanonicalDrivePath(rbPath)
	if rest, matched := strings.CutPrefix(normPath, normEx); matched && strings.HasPrefix(rest, "/") {
		return rest, len(normEx) + 100, true
	}
	// Pioneer-style "/J/Music" export matched against "J:\Music\track.mp3".
	if hasDrive {
		slashEx := path.Clean("/" + strings.ReplaceAll(dir, `\`, "/"))
		drivePrefix := fmt.Sprintf("/%c/", drive)
		if len(slashEx) > 3 && strings.EqualFold(slashEx[:3], drivePrefix) {
			sub := slashEx[2:] // "/Music"
			if rest, matched := strings.CutPrefix(driveRel, sub); matched && strings.HasPrefix(rest, "/") {
				return rest, len(slashEx) + 100, true
			}
		}
	}
	return "", 0, false
}

// rbxResolveNFS finds the NFS export, lookup path, and wire encoding (UTF-16LE vs UTF-8)
// that reach rbPath on a rekordbox computer. macOS rekordbox exports "/"; Windows rekordbox
// (e.g. 7.3.0) rejects MOUNT "/" with NFS error 13 (EACCES) and exports per-drive roots (#512).
func rbxResolveNFS(ctx context.Context, c *prolink.NFSClient, rbPath string) (rbxNFSTarget, prolink.NFSFile, error) {
	p := rbxPath(rbPath)
	// Explicit non-root export override (e.g. tests mounting "/C/"): try it first.
	if rbxExport != "/" {
		if _, info, err := c.Lookup(ctx, rbxExport, p); err == nil {
			return rbxNFSTarget{export: rbxExport, path: p, utf8: c.UTF8}, info, nil
		} else {
			return rbxNFSTarget{}, prolink.NFSFile{}, err
		}
	}
	drive, driveRel, hasDrive := rbxSplitDrive(rbPath)
	var candidates []rbxNFSTarget
	seen := map[rbxNFSTarget]bool{}
	add := func(t rbxNFSTarget) {
		if t.export == "" || t.path == "" || t.path == "/" || seen[t] {
			return
		}
		seen[t] = true
		candidates = append(candidates, t)
	}

	// Ask MOUNTPROC_EXPORT first so we match the server's exact export strings and encoding.
	var exportedNames []string
	exports, expErr := c.Exports(ctx)
	if expErr == nil && len(exports) > 0 {
		type scored struct {
			t     rbxNFSTarget
			score int
		}
		var matched []scored
		for _, ex := range exports {
			exportedNames = append(exportedNames, ex.Dir)
			if rel, sc, ok := rbxMatchExport(rbPath, ex); ok {
				matched = append(matched, scored{rbxNFSTarget{export: ex.Dir, path: rel, utf8: ex.UTF8}, sc})
			}
		}
		slices.SortStableFunc(matched, func(a, b scored) int { return b.score - a.score })
		for _, m := range matched {
			add(m.t)
		}
	} else if expErr != nil {
		// Fall through to drive-letter / root candidates when mountd answered proc 5 with an
		// RPC error (e.g. PROC_UNAVAIL) or an unparseable export list, but abort immediately
		// when portmapper or mountd did not reply at all (network unreachable / host silent).
		msg := expErr.Error()
		if !strings.Contains(msg, "RPC program 100005") &&
			!strings.Contains(msg, "NFS call rejected") &&
			!strings.Contains(msg, "short NFS reply") &&
			!strings.Contains(msg, "oversized NFS field") {
			return rbxNFSTarget{}, prolink.NFSFile{}, expErr
		}
	}

	// Fallback candidates when MOUNTPROC_EXPORT is unimplemented, empty, or did not match.
	addFallback := func(utf8 bool) {
		if hasDrive {
			for _, ex := range []string{
				fmt.Sprintf("/%c/", drive),
				fmt.Sprintf("/%c:/", drive),
				fmt.Sprintf("%c:/", drive),
				fmt.Sprintf(`%c:\`, drive),
				fmt.Sprintf("%c:", drive),
				fmt.Sprintf("/%c/", drive+'a'-'A'),
			} {
				add(rbxNFSTarget{export: ex, path: driveRel, utf8: utf8})
			}
			add(rbxNFSTarget{export: "/", path: p, utf8: utf8})
			add(rbxNFSTarget{export: "/", path: fmt.Sprintf("/%c%s", drive, driveRel), utf8: utf8})
		} else {
			add(rbxNFSTarget{export: "/", path: p, utf8: utf8})
		}
	}
	addFallback(false)
	// Keep UTF-8 fallbacks behind UTF-16LE so Pioneer servers are queried natively first.
	utf16Count := len(candidates)
	addFallback(true)

	var lastErr error
	mountAnswered := false
	for i, cand := range candidates {
		if i >= utf16Count && !mountAnswered && len(exports) == 0 {
			break
		}
		c.UTF8 = cand.utf8
		_, info, err := c.Lookup(ctx, cand.export, cand.path)
		if err == nil {
			return cand, info, nil
		}
		lastErr = err
		var me *prolink.NFSMountError
		if errors.As(err, &me) {
			mountAnswered = true
			continue
		}
		// LOOKUP returned an NFS error (e.g. ENOENT inside a mounted export): try other candidates
		// in case a more specific export or alternative path layout succeeds, but abort immediately
		// on network/timeout/portmap errors.
		if strings.Contains(err.Error(), ": NFS error ") {
			mountAnswered = true
			continue
		}
		break
	}
	if lastErr == nil {
		lastErr = errors.New("prolink: no matching NFS export")
	}
	if len(exportedNames) > 0 {
		lastErr = fmt.Errorf("%w (exports: %s)", lastErr, strings.Join(exportedNames, ", "))
	}
	return rbxNFSTarget{}, prolink.NFSFile{}, lastErr
}

// rbxFind checks a kernel-mounted share, Go SMB, then the computer's NFS export.
func (g *tidalGateway) rbxFind(ctx context.Context, ip, rbPath string) (file, root string, remote *rbxRemote, err error) {
	if host, slot := rbxMedia(ip); slot != 0 { // a player's medium: its own NFS export
		export, err := prolink.SlotExport(slot)
		if err != nil {
			return "", "", nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, rbxProbeTime)
		defer cancel()
		c := rbxPlayerNFS(net.ParseIP(host))
		p := rbxPath(rbPath)
		_, info, err := c.Lookup(ctx, export, p)
		if err != nil {
			return "", "", nil, err
		}
		return "", "", &rbxRemote{nfs: c, export: export, path: p, nfsInfo: &info}, nil
	}
	if file, root = g.s.rbxShareFile(rbPath); file != "" {
		return file, root, nil, nil
	}
	if smb := g.rbxFindSMB(ctx, rbPath); smb != nil {
		return "", "", smb, nil
	}
	ctx, cancel := context.WithTimeout(ctx, rbxProbeTime)
	defer cancel()
	c := rbxNFS(net.ParseIP(ip))
	target, info, err := rbxResolveNFS(ctx, c, rbPath)
	if err != nil {
		return "", "", nil, err
	}
	return "", "", &rbxRemote{nfs: c, export: target.export, path: target.path, utf8: target.utf8, nfsInfo: &info}, nil
}

func (g *tidalGateway) rbxFindSMB(ctx context.Context, rbPath string) *rbxRemote {
	rels := g.s.rbxShareRels(rbPath)
	if len(rels) == 0 {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, rbxProbeTime)
	defer cancel()
	for _, m := range g.s.loadMounts() {
		if !m.Enabled || (m.Protocol != "smb" && m.Protocol != "cifs") || mountedAt(m.MountPoint) {
			continue
		}
		c, e := smbclient.Dial(probe, m.smbURL(), m.Username, m.Password, nil)
		if e != nil {
			log.Printf("stream-sync: provider=rekordbox step=find via=smb result=failed error=%v", e)
			continue
		}
		for _, rel := range rels {
			for _, name := range []string{rel, norm.NFC.String(rel), norm.NFD.String(rel)} {
				p := path.Join(c.Root, name)
				if info, e := c.Share.Stat(p); e == nil && info.Mode().IsRegular() {
					c.Close()
					return &rbxRemote{mount: m, path: p, info: info}
				}
			}
		}
		c.Close()
	}
	return nil
}

// rbxPrepare gives a rekordbox row the audio file it plays from, as a drive row has one.
func (g *tidalGateway) rbxPrepare(ctx context.Context, id int64, ref trackRef) (trackRef, error) {
	if st, err := os.Stat(ref.file); err == nil && st.Mode().IsRegular() {
		if !g.rbxOwnerKindStale(ctx, id, ref) {
			g.rbxLoadAgain(ctx, id, ref)
			return ref, nil
		}
		// The owner's library row changed grid kind since this track was analysed: prepare again
		// (the copy is reused) so this load gets the row's grid (rekordbox_owner_grid.go).
	}
	parts := strings.Split(ref.track.ID, "\x00")
	tid, err := strconv.ParseUint(parts[len(parts)-1], 10, 32)
	if err != nil || tid > 1<<32-1 || len(parts) != 3 {
		return ref, errors.New("rekordbox: bad track")
	}
	rbxMarkLoading()
	release := rbxClaim()
	rbxSession.Lock()
	link, err := g.s.rbxDial(ctx, parts[1])
	var rbPath string
	if err == nil {
		rbPath, err = link.Path(uint32(tid))
		link.Close()
	}
	rbxSession.Unlock()
	release()
	if err != nil {
		return ref, err
	}
	if _, ok := localCodecs[strings.ToLower(path.Ext(rbxPath(rbPath)))]; !ok {
		return ref, errors.New(g.s.rbxText("format"))
	}
	file, root, remote, err := g.rbxFind(ctx, parts[1], rbPath)
	if err != nil {
		log.Printf("stream-sync: load track=%d provider=rekordbox step=find result=unreachable error=%v", id, err)
		return ref, errors.New(g.s.rbxText("noshare"))
	}
	via := "share"
	if remote != nil {
		if remote.nfs != nil {
			via = "nfs"
			file, root, err = g.rbxStageRemote(ctx, remote, parts[1], rbPath)
		} else {
			via = "smb"
			file, root, err = g.rbxStageCopy(remote.mount.smbURL()+" "+remote.mount.Username, rbPath, remote.info.Size(), remote.info.ModTime().Unix(), func(ctx context.Context, w io.Writer) error {
				c, err := smbclient.Dial(ctx, remote.mount.smbURL(), remote.mount.Username, remote.mount.Password, nil)
				if err != nil {
					return err
				}
				defer c.Close()
				f, err := c.Share.Open(remote.path)
				if err != nil {
					return err
				}
				defer f.Close()
				_, err = io.CopyN(w, f, remote.info.Size())
				return err
			})
		}
		if err != nil {
			log.Printf("stream-sync: load track=%d provider=rekordbox step=copy result=failed error=%v", id, err)
			return ref, err
		}
	}
	log.Printf("stream-sync: load track=%d provider=rekordbox step=find result=ready via=%s", id, via)
	if _, slot := rbxMedia(parts[1]); slot == 0 {
		rbxIndexReplay(id, rbPath, file)
	}
	// Engine reads the track's row as soon as it has this answer, and the hook fills the row
	// then and not again: an analysis written later left the deck without overview and with
	// Engine's own grid until the track was loaded once more. The list's prefetch has it
	// ready for most tracks; a load it did not reach waits for its own, within bounds.
	rbxAnalysisJobs.Add(1)
	written := make(chan struct{})
	overNFS := via == "nfs" // decided here: the job never reads the share and mount state
	go func() {
		defer close(written)
		g.rbxWriteAnalysis(id, parts[1], uint32(tid), rbPath, file, overNFS)
	}()
	rbxAwaitAnalysis(ctx, written)
	ref.file, ref.drive = file, root
	g.mu.Lock()
	g.tracks[id] = ref
	g.mu.Unlock()
	return ref, nil
}

// rbxAwaitAnalysis holds a load's answer for its analysis, within bounds.
func rbxAwaitAnalysis(ctx context.Context, written <-chan struct{}) {
	select {
	case <-written:
	case <-time.After(rbxAnalysisWait):
	case <-ctx.Done():
	}
}

// rbxLoadAgain is the load of a track whose audio is already here. The hook is let in again
// (Engine's row may still be empty, and a player's track has no other mark), and a track with no
// analysis at all, because its first read failed or is still running, is read now (#434). One
// that is cached stays as it is: Engine fills only an empty row. The load never fails here.
func (g *tidalGateway) rbxLoadAgain(ctx context.Context, id int64, ref trackRef) {
	parts := strings.Split(ref.track.ID, "\x00")
	if len(parts) != 3 {
		return
	}
	tid, err := strconv.ParseUint(parts[2], 10, 32)
	if err != nil {
		return
	}
	rbxMarkLoading()
	if rbxAnalysisReady(id) || rbxRunning(ref.file) != nil { // a copy still arriving has its own read
		return
	}
	key := parts[1]
	if ip, slot := rbxMedia(key); slot == 0 && !g.s.rekordboxReady(ip) || slot != 0 && !rbxMediaReady(ip) {
		return // the source is gone: nothing to wait for
	}
	rbxAnalysisJobs.Add(1) // rbxWriteAnalysis takes it over
	written := make(chan struct{})
	go func() {
		defer close(written)
		dial, cancel := context.WithTimeout(context.Background(), rbxProbeTime)
		defer cancel()
		release := rbxClaim()
		rbxSession.Lock()
		link, err := g.s.rbxDial(dial, key)
		var rbPath string
		if err == nil {
			rbPath, err = link.Path(uint32(tid))
			link.Close()
		}
		rbxSession.Unlock()
		release()
		if err != nil {
			rbxAnalysisJobs.Done()
			return
		}
		_, slot := rbxMedia(key)
		g.rbxWriteAnalysis(id, key, uint32(tid), rbPath, ref.file, slot != 0)
	}()
	rbxAwaitAnalysis(ctx, written)
}

// rbxStage starts the copy of a track from the computer's NFS export into a drive's cache
// folder, within the Pro DJ Link staging budget (the oldest copies make room), and returns
// the file it will be: the copy goes on while the manifest and stream requests are answered.
func (g *tidalGateway) rbxStage(ctx context.Context, c *prolink.NFSClient, ip, rbPath string) (file, root string, err error) {
	return g.rbxStageRemote(ctx, &rbxRemote{nfs: c}, ip, rbPath)
}

func (g *tidalGateway) rbxStageRemote(ctx context.Context, remote *rbxRemote, ip, rbPath string) (file, root string, err error) {
	c := remote.nfs
	export, p := remote.export, remote.path
	var info prolink.NFSFile
	if export != "" && p != "" && remote.nfsInfo != nil {
		c.UTF8 = remote.utf8
		info = *remote.nfsInfo
	} else if _, slot := rbxMedia(ip); slot != 0 {
		export, _ = prolink.SlotExport(slot)
		p = rbxPath(rbPath)
		_, info, err = c.Lookup(ctx, export, p)
		if err != nil {
			return "", "", err
		}
	} else {
		target, got, rerr := rbxResolveNFS(ctx, c, rbPath)
		if rerr != nil {
			return "", "", rerr
		}
		export, p, info = target.export, target.path, got
		c.UTF8 = target.utf8
	}
	return g.rbxStageCopy(ip, rbxPath(rbPath), int64(info.Size), int64(info.MTime), func(ctx context.Context, w io.Writer) error {
		_, err := c.FetchTo(ctx, export, p, w, rbxMaxFile)
		return err
	})
}

func (g *tidalGateway) rbxStageCopy(ip, p string, size, mtime int64, fetch func(context.Context, io.Writer) error) (file, root string, err error) {
	if size < 0 || size > rbxMaxFile {
		return "", "", errors.New(g.s.rbxText("noroom"))
	}
	skip := map[string]bool{}
	for _, m := range g.s.loadMounts() {
		skip[m.MountPoint] = true
	}
	entries, _ := os.ReadDir(g.s.mediaRoot())
	for _, e := range entries {
		dir := filepath.Join(g.s.mediaRoot(), e.Name())
		cache := filepath.Join(dir, rbxCacheDir)
		var fs syscall.Statfs_t
		if skip[dir] || syscall.Statfs(dir, &fs) != nil || fs.Flags&1 != 0 || !rbxOwnCache(dir, cache) { // ST_RDONLY
			continue
		}
		// Budget for on-demand rekordbox playback copies (.rekordbox-cache). Leftover
		// .prolink-cache directories are untouched and already reflected in fs.Bavail.
		room := func() int64 {
			return rbxRoom(&fs, prolink.DirSize(cache))
		}
		for room() < size && dropOldest(cache) {
			_ = syscall.Statfs(dir, &fs)
		}
		if room() < size {
			continue
		}
		if err := os.MkdirAll(cache, 0o755); err != nil {
			continue
		}
		name := fmt.Sprintf("%x%s", sha1.Sum(fmt.Appendf(nil, "%s %s %d %d", ip, p, size, mtime)), strings.ToLower(path.Ext(p)))
		file = filepath.Join(cache, name)
		// A copy that finished is a file; one that runs is joined. Both are decided under the lock
		// a finishing copy takes to leave the table, after it has moved its file into place.
		rbxCopies.Lock()
		if rbxCopies.m[file] == nil {
			if st, err := os.Stat(file); err == nil && st.Size() == size {
				rbxCopies.Unlock()
				return file, dir, nil
			}
			tmp, err := os.CreateTemp(cache, ".fetch-*")
			if err != nil {
				rbxCopies.Unlock()
				continue
			}
			cp := &rbxCopy{file: file, tmp: tmp.Name(), size: size}
			cp.more = sync.NewCond(&cp.mu)
			rbxCopies.m[file] = cp
			go cp.run(fetch, tmp)
		}
		rbxCopies.Unlock()
		return file, dir, nil
	}
	return "", "", errors.New(g.s.rbxText("noroom"))
}

// rbxOwnCache reports whether cache is not there yet or is a folder of the drive's own
// volume. A link, a file or another volume in its place could lead anywhere: nothing is
// listed, removed or written through it.
func rbxOwnCache(dir, cache string) bool {
	st, err := os.Lstat(cache)
	if os.IsNotExist(err) {
		return true
	}
	root, rerr := os.Stat(dir)
	return err == nil && rerr == nil && st.IsDir() && st.Sys().(*syscall.Stat_t).Dev == root.Sys().(*syscall.Stat_t).Dev
}

// rbxCopy is a track being copied over SMB or NFS into the cache. It goes on
// when the request that started it gives up (the next try finds the file there), and a stream
// request is answered from what has arrived while the rest comes.
type rbxCopy struct {
	file, tmp string
	size      int64
	mu        sync.Mutex
	more      *sync.Cond
	got       int64
	done      bool
	err       error
}

var rbxCopies = struct {
	sync.Mutex
	m map[string]*rbxCopy
}{m: map[string]*rbxCopy{}}

// rbxRunning is the copy still running into file, or nil.
func rbxRunning(file string) *rbxCopy {
	rbxCopies.Lock()
	defer rbxCopies.Unlock()
	return rbxCopies.m[file]
}

// rbxWriter counts what reached the file, for the readers waiting on it.
type rbxWriter struct {
	cp *rbxCopy
	f  *os.File
}

func (w rbxWriter) Write(b []byte) (int, error) {
	n, err := w.f.Write(b)
	w.cp.mu.Lock()
	w.cp.got += int64(n)
	w.cp.mu.Unlock()
	w.cp.more.Broadcast()
	return n, err
}

func (cp *rbxCopy) run(fetch func(context.Context, io.Writer) error, tmp *os.File) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), rbxCopyTime)
	defer cancel()
	err := fetch(ctx, rbxWriter{cp, tmp})
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(cp.tmp, cp.file)
	}
	if err != nil {
		os.Remove(cp.tmp)
	}
	cp.mu.Lock()
	cp.done, cp.err = true, err
	got := cp.got
	cp.mu.Unlock()
	cp.more.Broadcast()
	log.Printf("stream-sync: provider=rekordbox step=copy ok=%t bytes=%d of=%d elapsed=%s", err == nil, got, cp.size, time.Since(started).Round(time.Millisecond))
	rbxCopies.Lock()
	delete(rbxCopies.m, cp.file)
	rbxCopies.Unlock()
}

// serve answers a stream request, Range included, as bytes arrive.
func (cp *rbxCopy) serve(w http.ResponseWriter, r *http.Request) {
	f, err := os.Open(cp.tmp)
	if err != nil { // it finished and moved into place meanwhile
		http.ServeFile(w, r, cp.file)
		return
	}
	defer f.Close()
	defer context.AfterFunc(r.Context(), func() {
		cp.mu.Lock() // a reader is before its check or already waiting, never between
		cp.mu.Unlock()
		cp.more.Broadcast()
	})()
	http.ServeContent(w, r, "", time.Time{}, &rbxReader{cp: cp, f: f, ctx: r.Context()})
}

// rbxReader reads a copy that is still running: a read past what has arrived waits for it.
type rbxReader struct {
	cp  *rbxCopy
	f   *os.File
	ctx context.Context
	pos int64
}

func (r *rbxReader) Read(p []byte) (int, error) {
	cp := r.cp
	if r.pos >= cp.size {
		return 0, io.EOF
	}
	cp.mu.Lock()
	for r.pos >= cp.got && !cp.done && r.ctx.Err() == nil {
		cp.more.Wait()
	}
	got, err := cp.got, cp.err
	cp.mu.Unlock()
	if r.pos >= got {
		if err == nil {
			err = r.ctx.Err()
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	n, err := r.f.ReadAt(p[:min(int64(len(p)), got-r.pos)], r.pos)
	r.pos += int64(n)
	if n > 0 {
		err = nil
	}
	return n, err
}

func (r *rbxReader) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += r.pos
	case io.SeekEnd:
		off += r.cp.size
	}
	if off < 0 {
		return 0, errors.New("negative position")
	}
	r.pos = off
	return off, nil
}

// dropOldest removes the oldest copy in cache; false when there is none.
func dropOldest(cache string) bool {
	entries, _ := os.ReadDir(cache)
	var oldest string
	var at time.Time
	for _, e := range entries {
		// A copy still running is not the oldest of anything.
		if st, err := e.Info(); err == nil && e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".fetch-") && (oldest == "" || st.ModTime().Before(at)) {
			oldest, at = filepath.Join(cache, e.Name()), st.ModTime()
		}
	}
	return oldest != "" && os.Remove(oldest) == nil
}
