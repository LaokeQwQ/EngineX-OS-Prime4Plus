package webui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/internal/stems"
	"golang.org/x/text/unicode/norm"
)

// Stems Manager. The Web Console lists the .stems files on every drive and the
// deck's internal library, and posts Recalculate / Delete requests for single
// tracks. The server never touches the stem file of a track (a left-over file without one: stems_manager_leftover.go): the requests sit in a small
// in-memory list that the deck UI polls, and the deck runs each one through
// Engine's own removal and render calls. Nothing is durable: a restart drops
// the list. The list carries an epoch that names this server process, so a page
// that still had requests waiting sees the epoch change and says how many were
// lost. It also carries when the deck last asked for a request, so a page whose
// requests are not picked up can say the deck is not asking.

const (
	stemsActionRecalc    = "recalculate"
	stemsActionDelete    = "delete"
	stemsActionRender    = "render" // the first Stems of a song that has none (stems_missing.go)
	maxStemsRequests     = 200
	maxStemsPostItems    = 200
	stemsRunningDeadline = 3 * time.Minute
)

type stemsRequest struct {
	ID          string `json:"id"`
	Action      string `json:"action"`
	LibraryUUID string `json:"libraryUuid"`
	TrackID     int64  `json:"trackId"`
	Title       string `json:"title,omitempty"`
	Status      string `json:"status"` // pending, running, done, failed, skipped
	Reason      string `json:"reason,omitempty"`
	// Detail names where the deck's last check of this request stopped (stemsVerifyProblem), for a report (#593).
	Detail string `json:"detail,omitempty"`
	At     int64  `json:"at"`
	// Making: the deck has a song's first Stems in Engine's queue, and how that ends is still to come (stemsManagerState.endFirst).
	Making bool `json:"making,omitempty"`
	// The track number and library UUID in the Stems file's own name, when they name another library (a Stems file
	// exported by Engine DJ Desktop). Engine names its render queue entry after that file, so the deck needs them to
	// recognise its own job. Absent when the file is named after this track and library.
	OriginTrackID int64  `json:"originTrackId,omitempty"`
	OriginUUID    string `json:"originUuid,omitempty"`
	// Pin is the track as it was verified when the request was made. The server checks it again when it hands the request to
	// the deck, and the deck acts only on a track that is still exactly this one (scMgrMaps and scReBegin in build_packs.py).
	Pin *stemsPin `json:"pin,omitempty"`
	// noted is the last refusal written to the log (stemsNoteCheck).
	noted string
	// seq numbers the request in this process: the hand-off judges only requests made before its scan began.
	seq int64
	// token is the identity token of the track when the request was made (stemsTokenOf): the hand-off and the deck's verify
	// recompute it and act only on the same value.
	token string
	// Original basename from the catalog, never supplied by the client.
	outputName string
	// asked counts how often the deck could not look at it because a song was being loaded, notBefore is the next look (askAgain).
	asked     int
	notBefore time.Time
	// Computer is the one that has the song, or made it (stems_computers.go, #548); with: it has it now, not the deck. engine: only Engine can make
	// it. tried are the computers it should not go to again, tries how many could not make it, gone how many went away with it, stolen how often a
	// quicker one got it, seconds its length.
	Computer            string `json:"computer,omitempty"`
	with, engine        bool
	tried               []string
	tries, gone, stolen int
	seconds             float64
}

// onDeck: the deck has the request, and is to say how it ends.
func (q *stemsRequest) onDeck() bool { return q.Status == "running" && !q.with }

// stemsPin is the full identity of a requested track: its library, its own number, the library's folder and drive, and its audio
// file (the path as the library lists it, that path made absolute, its size and modification time). A drive that reuses the
// library UUID and track number (a copied stick, a stick swapped in for another) differs in at least one of the other fields.
type stemsPin struct {
	LibraryUUID string `json:"libraryUuid"`
	TrackID     int64  `json:"trackId"`
	Drive       string `json:"drive"`       // the drive's mount path
	LibraryRoot string `json:"libraryRoot"` // the library folder, which holds Database2/m.db
	StoredPath  string `json:"storedPath"`  // the track's file as the library lists it
	TrackPath   string `json:"trackPath"`   // that file's absolute path
	AudioSize   int64  `json:"audioSize"`   // -1 when the file was not there
	AudioMTime  int64  `json:"audioMtime"`  // Unix milliseconds; 0 when the file was not there
	AudioCTime  int64  `json:"audioCtime"`  // filesystem-reported status-change time in ns; 0 when not there
	// MountStamp names the mount the drive was when the track was verified (stemsMountStamp): the device, the drive root's inode,
	// the kernel's mount id and the volume's UUID where the system lists one. A drive moved away and another one in its place,
	// at the same path and with the same library, differs here.
	MountStamp string `json:"mountStamp"`
	// AudioFingerprint is a hash of the audio file's size and its first and last 64 KiB (stemsAudioFingerprint), read when the
	// request was made and again when it is handed to the deck: another file with the same name, size and time differs here.
	AudioFingerprint string `json:"audioFingerprint,omitempty"`
	// Places are the spellings of (library folder, audio file) under which Engine may name this very track: the drive's own,
	// and for the deck's internal library the other mount path of the same directory. The deck accepts only one of them.
	Places []stemsPlace `json:"places"`
}

type stemsPlace struct {
	Root string `json:"root"`
	File string `json:"file"`
}

// Final reasons of a request that the server ends at hand-off, because the track is no longer what was verified when the
// request was made. The page shows each in the Console's language (stemsMgrWhy_<code> in index.html).
const (
	stemsWhyDriveGone     = "drive_gone"     // the drive is no longer mounted
	stemsWhyReadOnly      = "read_only"      // the drive is mounted read-only now
	stemsWhyTargetGone    = "target_gone"    // the track or its Stems are gone
	stemsWhySharedOrigin  = "shared_origin"  // another track carries the same origin now
	stemsWhyOriginChanged = "origin_changed" // the track's newest Stems file is another one now
	stemsWhyChanged       = "changed"        // the drive or the track changed (row token, mount, folder, file, size, time or content)
	stemsWhyStillPresent  = "still_present"  // Engine left the old Stems where they are (#593)
	// stemsWhyNotIdentified refuses a request for a track that is not found again, or not actionable, when it is made.
	stemsWhyNotIdentified = "not_identified"
	// stemsWhyAudioUnreadable refuses a request whose track's audio file cannot be read for its fingerprint when it is made.
	stemsWhyAudioUnreadable = "audio_unreadable"
	// stemsWhyNotMade ends a Recalculate that Engine had taken into its queue and is through with, without new Stems (#549).
	stemsWhyNotMade = "not_made"
	// How a request for a song's first Stems ended (stems_old.go, endFirst; has_stems: it got them some other way meanwhile).
	stemsWhyHasStems = stems.BlockedHasStems
	stemsWhyMade     = "made"
	stemsWhyNoneMade = "none_made"
)

type stemsManagerState struct {
	look stemsLook // has a lock of its own
	mu   sync.Mutex
	reqs []stemsRequest
	seq  int64
	// epoch names this server process (as stemsSources does): a restart empties the list, and the page compares the
	// epoch to tell "nothing left" from "the Console restarted and its requests are gone".
	epoch string
	// deckPolled is when the deck UI last asked for a request (GET /v1/enginex/stems/requests/next); zero until it has.
	deckPolled time.Time
	// waiting are the Recalculates whose new Stems may still be in Engine's queue, the oldest first, and sweptMounts what was mounted
	// when the libraries were last looked through for old Stems (stems_old.go).
	waiting     []stemsWaiting
	sweptMounts *string
	// run counts the songs of what the deck is making now (stems_progress.go).
	run stemsRun
	// marked is what the deck's Stems helper was last told about the list (markList); nil: nothing since the start. yields: the DJ's own
	// songs stand behind one that waits for its computer.
	marked    *bool
	yields    bool
	computers stemsComputers
	// leftoverMu lets one delete of left-over files run at a time.
	leftoverMu sync.Mutex

	// readOnly is a test hook: when set, it says whether a drive root is mounted read-only instead of statfs.
	readOnly func(driveRoot string) bool
	// mountStamp is a test hook: when set, it names a drive root's mount instead of stemsMountStamp.
	mountStamp func(driveRoot string) string
	// openAudio is a test hook: when set, it opens a track's audio file for its fingerprint instead of os.Open.
	openAudio func(path string) (*os.File, error)
}

type stemsLibrary struct {
	DriveName string
	DriveKind string
	DriveRoot string
	LibRoot   string
	ReadOnly  bool
	Internal  bool
}

func (s *Server) stemsStateDir() string {
	if s.cfg.StateDir != "" {
		return s.cfg.StateDir
	}
	if s.cfg.MediaRoot != "" || s.cfg.DataRoot != "" {
		return ""
	}
	return "/data/enginex/state"
}

func (s *Server) stemsInternalRoot() string {
	if s.cfg.DataRoot != "" {
		return s.cfg.DataRoot
	}
	if s.cfg.MediaRoot != "" {
		return ""
	}
	return shadowDataRoot
}

// stemsLibraries enumerates all mounted drives (including read-only volumes)
// and internal Engine storage that contain an Engine Library directory.
func (s *Server) stemsLibraries() []stemsLibrary {
	var out []stemsLibrary
	var seen []os.FileInfo
	addLib := func(lib stemsLibrary) {
		fi, err := os.Lstat(lib.LibRoot)
		if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return
		}
		for _, prev := range seen {
			if os.SameFile(prev, fi) {
				return
			}
		}
		seen = append(seen, fi)
		out = append(out, lib)
	}

	root := s.mediaRoot()
	entries, _ := os.ReadDir(root)
	devs := mountDevices()
	dataDir := s.stemsInternalRoot()
	var dataInfo os.FileInfo
	if dataDir != "" {
		if st, err := os.Lstat(dataDir); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			dataInfo = st
		}
	}

	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(root, e.Name())
		_, _, ro, err := freeSpace(p)
		if err != nil {
			continue
		}
		if h := s.stemsMgr.readOnly; h != nil {
			ro = h(p)
		}
		dev := devs[p]
		sys, _ := filepath.EvalSymlinks(filepath.Join("/sys/class/block", filepath.Base(dev)))
		kind := driveKind(dev, sys)
		internal := false
		if dataInfo != nil {
			if fi, err := os.Lstat(p); err == nil && os.SameFile(fi, dataInfo) {
				kind = "internal"
				internal = true
			}
		}
		if internal {
			addLib(stemsLibrary{
				DriveName: e.Name(),
				DriveKind: "internal",
				DriveRoot: p,
				LibRoot:   filepath.Join(p, "AppDataUser", "AIR Music Technology", "Engine", "Engine Library"),
				ReadOnly:  ro,
				Internal:  true,
			})
		}
		addLib(stemsLibrary{
			DriveName: e.Name(),
			DriveKind: kind,
			DriveRoot: p,
			LibRoot:   filepath.Join(p, "Engine Library"),
			ReadOnly:  ro,
			Internal:  internal,
		})
	}

	if dataInfo != nil {
		_, _, ro, err := freeSpace(dataDir)
		if h := s.stemsMgr.readOnly; h != nil {
			ro = h(dataDir)
		}
		if err == nil {
			addLib(stemsLibrary{
				DriveName: internalDriveName,
				DriveKind: "internal",
				DriveRoot: dataDir,
				LibRoot:   filepath.Join(dataDir, "AppDataUser", "AIR Music Technology", "Engine", "Engine Library"),
				ReadOnly:  ro,
				Internal:  true,
			})
			addLib(stemsLibrary{
				DriveName: internalDriveName,
				DriveKind: "internal",
				DriveRoot: dataDir,
				LibRoot:   filepath.Join(dataDir, "Engine Library"),
				ReadOnly:  ro,
				Internal:  true,
			})
		}
	}
	return out
}

func stemTrackAbsPath(driveRoot, trackPath string) string {
	trackPath = strings.TrimSpace(trackPath)
	if trackPath == "" {
		return ""
	}
	clean := filepath.Clean(filepath.FromSlash(trackPath))
	if filepath.IsAbs(clean) {
		return clean
	}
	if driveRoot != "" {
		return filepath.Clean(filepath.Join(driveRoot, clean))
	}
	return clean
}

func (s *Server) streamingStemFallbackMap() map[string]stems.TrackMeta {
	out := map[string]stems.TrackMeta{}
	s.stemsMu.Lock()
	all := s.loadStemmed()
	s.stemsMu.Unlock()
	for _, list := range all {
		for _, e := range list {
			if e.Path == "" {
				continue
			}
			clean := filepath.Clean(e.Path)
			meta := stems.TrackMeta{
				Title:     e.Track.Title,
				Artist:    e.Track.Artist,
				Album:     e.Track.Album,
				TrackPath: filepath.ToSlash(clean),
			}
			out[clean] = meta
			out[filepath.ToSlash(clean)] = meta
		}
	}
	return out
}

func stemsScanOptions(lib stemsLibrary, fallbackMeta map[string]stems.TrackMeta) stems.ScanOptions {
	return stems.ScanOptions{
		LibraryRoot: lib.LibRoot,
		DriveName:   lib.DriveName,
		DriveKind:   lib.DriveKind,
		DriveRoot:   lib.DriveRoot,
		FallbackTrackMeta: func(info stems.StemFileInfo) (stems.TrackMeta, bool) {
			if !lib.Internal || info.TrackPath == "" {
				return stems.TrackMeta{}, false
			}
			abs := stemTrackAbsPath(lib.DriveRoot, info.TrackPath)
			if tm, ok := fallbackMeta[abs]; ok {
				return tm, true
			}
			tm, ok := fallbackMeta[filepath.Clean(info.TrackPath)]
			return tm, ok
		},
	}
}

// scanAllStemFiles lists every stem file with its resolved track.
func (s *Server) scanAllStemFiles(ctx context.Context) ([]stems.StemFileInfo, []stemsLibrary) {
	all, libs, _ := s.scanAllStemFilesStatus(ctx)
	return all, libs
}

// scanAllStemFilesStatus is scanAllStemFiles that also says whether a library could not be scanned at all (the third
// result): its rows are then missing from the list, which a caller that caches the list must not take for "no Stems".
func (s *Server) scanAllStemFilesStatus(ctx context.Context) ([]stems.StemFileInfo, []stemsLibrary, bool) {
	return s.scanStemFiles(ctx, nil)
}

// stemsWanted names tracks to look up: lower-cased library UUID -> track numbers.
type stemsWanted map[string][]int64

func (w stemsWanted) add(uuid string, ids ...int64) {
	uuid = strings.ToLower(strings.TrimSpace(uuid))
	for _, id := range ids {
		if uuid != "" && id > 0 && !slices.Contains(w[uuid], id) {
			w[uuid] = append(w[uuid], id)
		}
	}
}

// scanStemFiles scans every listed library or, when want is not nil, only the wanted tracks of the libraries that hold
// them (#507: with two large drives a full scan took 95 to 105 s for one track). The other libraries are still asked for
// their database UUID, so that a copied stick is still recognized.
func (s *Server) scanStemFiles(ctx context.Context, want stemsWanted) ([]stems.StemFileInfo, []stemsLibrary, bool) {
	libs := s.stemsLibraries()
	failed := false
	receipts := stems.LoadRenderReceipts(s.stemsStateDir())
	fallbackMeta := s.streamingStemFallbackMap()
	var all []stems.StemFileInfo
	libUUIDs := map[string][]int{} // lower-cased library UUID -> indexes of the listed libraries reporting it
	for li, lib := range libs {
		libCopy := lib
		// A twin without any Stems lists no row, yet the deck can resolve (UUID, track id) to it: count every mounted
		// library by its own database UUID, not only those that listed a row.
		u := strings.ToLower(strings.TrimSpace(stems.ReadLibraryUUID(ctx, libCopy.LibRoot)))
		if u != "" && !slices.Contains(libUUIDs[u], li) {
			libUUIDs[u] = append(libUUIDs[u], li)
		}
		if want != nil && len(want[u]) == 0 {
			continue
		}
		opts := stemsScanOptions(libCopy, fallbackMeta)
		opts.OnlyTracks = want[u]
		if want == nil {
			opts.Progress = s.stemsMgr.look.part(lib.DriveName, stemsLookListed*float64(li)/float64(len(libs)), stemsLookListed*float64(li+1)/float64(len(libs)))
		}
		opts.Receipts = receipts
		files, err := stems.ScanLibrary(ctx, opts)
		if err != nil {
			failed = true
			continue
		}
		for _, f := range files {
			if u := strings.ToLower(strings.TrimSpace(f.LibraryUUID)); u != "" && !slices.Contains(libUUIDs[u], li) {
				libUUIDs[u] = append(libUUIDs[u], li)
			}
		}
		all = append(all, files...)
	}
	blockTwinLibraries(all, libUUIDs)
	sortStemRows(all)
	return all, libs, failed
}

// blockTwinLibraries: two listed libraries with one database UUID (a copied stick) cannot be told
// apart by (UUID, track id): their rows stay visible but are not actionable.
func blockTwinLibraries(all []stems.StemFileInfo, libUUIDs map[string][]int) {
	for i := range all {
		u := strings.ToLower(strings.TrimSpace(all[i].LibraryUUID))
		if u != "" && len(libUUIDs[u]) > 1 {
			all[i].Renderable = false
			if all[i].BlockedReason == "" {
				all[i].BlockedReason = stems.BlockedTwinLibrary
			}
		}
	}
}

func sortStemRows(all []stems.StemFileInfo) {
	slices.SortFunc(all, func(a, b stems.StemFileInfo) int {
		if c := strings.Compare(a.Drive, b.Drive); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(a.Artist+a.Title), strings.ToLower(b.Artist+b.Title)); c != 0 {
			return c
		}
		return strings.Compare(a.Filename, b.Filename)
	})
}

// blockReadOnlyStems makes the rows of a library on a read-only drive not actionable: Engine can neither delete nor
// write Stems there, so a Recalculate or Delete would only end in a confusing failure on the deck. It runs only where the
// Stems Manager offers actions; the deck's source labels still read those rows.
func blockReadOnlyStems(files []stems.StemFileInfo, libs []stemsLibrary) {
	ro := map[string]bool{}
	for _, lib := range libs {
		if lib.ReadOnly {
			ro[filepath.Clean(lib.LibRoot)] = true
		}
	}
	if len(ro) == 0 {
		return
	}
	for i := range files {
		if ro[filepath.Clean(files[i].LibraryRoot)] {
			files[i].Renderable = false
			if files[i].BlockedReason == "" {
				files[i].BlockedReason = stems.BlockedReadOnly
			}
		}
	}
}

// blockSharedOriginStems makes a row not actionable when its Stems file belongs to two or more tracks of its library (the
// same Engine DJ Desktop track exported twice: both rows carry one origin, so the file's name points at both). Which track
// the row shows depends on row order, and a Delete or Recalculate would change the other track's Stems too. Like the
// read-only rule it runs only where the Stems Manager offers actions; the deck's labels still read the row.
// Every row of a track that one such file resolved to is blocked too: Engine's removal acts on the track, so it would
// still reach the shared file.
func blockSharedOriginStems(files []stems.StemFileInfo) {
	shared := map[string]bool{}
	for _, f := range files {
		if f.SharedOrigin && f.TrackID > 0 {
			shared[stemsKey(f.LibraryUUID, f.TrackID)] = true
		}
	}
	for i := range files {
		f := &files[i]
		if f.SharedOrigin || (f.TrackID > 0 && shared[stemsKey(f.LibraryUUID, f.TrackID)]) {
			f.Renderable = false
			if f.BlockedReason == "" {
				f.BlockedReason = stems.BlockedSharedOrigin
			}
		}
	}
}

// applyStemSourceMemory gives the Stems Manager the same "what made it" the deck's labels show: a file whose render
// receipt rolled over keeps the maker remembered in stems-source-memory.json (same name, size and time). It only reads
// that file; the background scan of the deck's labels is what writes it.
func (s *Server) applyStemSourceMemory(files []stems.StemFileInfo) {
	dir := s.stemsStateDir()
	if dir == "" {
		return
	}
	if loadStemSourceMemory(dir).fill(files) {
		for i := range files {
			f := &files[i]
			f.EngineLabel = stems.EngineLabel(f.Engine, f.Model, f.Target, f.Host, f.Fallback)
		}
	}
}

// rejectCrossOrigin refuses a deck-gateway POST that carries an Origin header:
// the deck's own UI sends none, a web page does. The console routes get the
// same-origin and login checks in Server.ServeHTTP.
func rejectCrossOrigin(w http.ResponseWriter, r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		fail(w, http.StatusForbidden, errors.New("cross-origin request forbidden"))
		return true
	}
	return false
}

func (s *Server) stemsFilesGet(w http.ResponseWriter, r *http.Request) {
	defer s.stemsMgr.look.begin()()
	q := r.URL.Query()
	drive := strings.TrimSpace(q.Get("drive"))
	engine := strings.ToLower(strings.TrimSpace(q.Get("engine")))
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	all, libs := s.scanAllStemFiles(r.Context())
	s.applyStemSourceMemory(all)
	blockReadOnlyStems(all, libs)
	blockSharedOriginStems(all)
	s.stampStemRows(all, libs)
	s.stampLeftoverRows(r.Context(), all, libs)
	var drives, engines []string
	for _, lib := range libs {
		if !slices.Contains(drives, lib.DriveName) {
			drives = append(drives, lib.DriveName)
		}
	}
	files := make([]stems.StemFileInfo, 0, len(all))
	var total int64
	for _, f := range all {
		if !slices.Contains(engines, f.Engine) {
			engines = append(engines, f.Engine)
		}
		if drive != "" && f.Drive != drive || engine != "" && strings.ToLower(f.Engine) != engine {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(f.Title+" "+f.Artist+" "+f.Album+" "+f.TrackPath+" "+f.Filename+" "+f.EngineLabel), search) {
			continue
		}
		files = append(files, f)
		total += f.SizeBytes
	}
	slices.Sort(engines)
	respond(w, map[string]any{"files": files, "drives": drives, "engines": engines, "totalBytes": total})
}

type stemsPostItem struct {
	LibraryUUID string `json:"libraryUuid"`
	TrackID     int64  `json:"trackId"`
	// Token is the identity token of the row the DJ chose (StemFileInfo.Token from GET /api/stems/files). A request is queued only
	// while the track still yields the same token: a row that changed since the list was read is refused as "changed".
	Token string `json:"token"`
}

type stemsPostBody struct {
	Action string          `json:"action"`
	Items  []stemsPostItem `json:"items"`
}

// stemsRequestsPost queues one request per exactly identified track: the library's database UUID and the track id, both found
// again in a fresh scan, with the identity token of the row the DJ chose, which the track must still yield. The track is then
// pinned with a fingerprint of its audio file. Nothing is deleted or rendered here.
func (s *Server) stemsRequestsPost(w http.ResponseWriter, r *http.Request) {
	var body stemsPostBody
	if !inputBounded(w, r, &body, 64<<10) {
		return
	}
	if body.Action != stemsActionRecalc && body.Action != stemsActionDelete && body.Action != stemsActionRender {
		fail(w, http.StatusBadRequest, errors.New("action must be recalculate, render or delete"))
		return
	}
	if body.Action != stemsActionDelete && PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		fail(w, http.StatusConflict, errPerfModeBlocked)
		return
	}
	if len(body.Items) == 0 || len(body.Items) > maxStemsPostItems {
		fail(w, http.StatusBadRequest, fmt.Errorf("send 1 to %d items", maxStemsPostItems))
		return
	}
	want := stemsWanted{}
	for _, it := range body.Items {
		want.add(it.LibraryUUID, it.TrackID)
	}
	sc := s.stemsActionableFor(r.Context(), body.Action, want)
	// Each item is judged and its audio file read before the list is locked: reading the files must not hold up the deck's polls.
	type judged struct {
		it     stemsPostItem
		f      stems.StemFileInfo
		pin    stemsPin
		reason string
	}
	items := make([]judged, 0, len(body.Items))
	for _, it := range body.Items {
		// A rejected item carries a stable reason code, never English prose: the page turns it into text in the
		// Console's language (`stemsMgrWhy_<code>` in pkg/webui/index.html). Codes: not_identified, changed,
		// audio_unreadable, already_queued, has_stems.
		j := judged{it: it}
		key := stemsKey(it.LibraryUUID, it.TrackID)
		f, ok := sc.known[key]
		pin, pinned := sc.pins[key]
		switch {
		case !ok || !pinned:
			j.reason = stemsWhyNotIdentified
			if sc.hasStems(it.LibraryUUID, it.TrackID) {
				j.reason = stemsWhyHasStems
			}
		case strings.TrimSpace(it.Token) == "" || it.Token != f.Token:
			// The row the DJ saw is not this track any more (or the page sent no token): never act on what is there now.
			j.reason = stemsWhyChanged
		default:
			pin.AudioFingerprint = s.stemsAudioFingerprint(pin.TrackPath)
			if pin.AudioFingerprint == "" {
				j.reason = stemsWhyAudioUnreadable
			}
		}
		j.f, j.pin = f, pin
		items = append(items, j)
	}
	st := &s.stemsMgr
	defer s.wakeStemsComputers()
	st.mu.Lock()
	defer st.mu.Unlock()
	queued := []stemsRequest{}
	rejected := []map[string]any{}
	for _, j := range items {
		it, f := j.it, j.f
		reject := func(reason string) {
			rejected = append(rejected, map[string]any{"libraryUuid": it.LibraryUUID, "trackId": it.TrackID, "reason": reason})
		}
		if j.reason != "" {
			reject(j.reason)
			continue
		}
		dup := false
		for _, q := range st.reqs {
			if q.LibraryUUID == strings.ToLower(f.LibraryUUID) && q.TrackID == f.TrackID && (q.Status == "pending" || q.Status == "running") {
				dup = true
			}
		}
		if dup {
			reject("already_queued")
			continue
		}
		if body.Action != stemsActionDelete {
			st.beginRun()
		}
		st.seq++
		req := stemsRequest{ID: fmt.Sprintf("r%d-%d", time.Now().UnixNano(), st.seq), seq: st.seq, Action: body.Action,
			LibraryUUID: strings.ToLower(f.LibraryUUID), TrackID: f.TrackID,
			Title: strings.TrimSpace(strings.Trim(f.Artist+" - "+f.Title, " -")), Status: "pending", At: time.Now().Unix(), token: f.Token}
		req.OriginTrackID, req.OriginUUID = stemFileOrigin(f)
		req.outputName, req.seconds = f.Filename, float64(f.Seconds)
		pin := j.pin
		req.Pin = &pin
		st.reqs = append(st.reqs, req)
		queued = append(queued, req)
	}
	st.trim()
	// The epoch names the list these requests went into: a page that sees another epoch before it has listed them knows they
	// were lost to a restart.
	respond(w, map[string]any{"queued": queued, "rejected": rejected, "epoch": st.epochLocked()})
}

// stemsScan is what stemsActionable found: the tracks the Stems Manager may act on (keyed by stemsKey), each with its pin (no
// fingerprint: that is read only for the one track acted on), every row with its blocked reason, and the listed libraries.
type stemsScan struct {
	known map[string]stems.StemFileInfo
	pins  map[string]stemsPin
	all   []stems.StemFileInfo
	libs  []stemsLibrary
	// unread are libraries that could not be read just now; only a look for songs without Stems tells (stemsActionableFor).
	unread []stemsLibrary
}

// stemsActionable looks the wanted tracks up and returns the ones the Stems Manager may act on: one row per track, the same file the
// deck's labels and origins use (newestStemFiles), so with two Stems files of one track a request carries the newest file's
// origin. Rows on a read-only drive, rows of a shared origin and rows whose audio file or drive cannot be checked are left out.
// The POST, the hand-off to the deck and the deck's verify use it alike.
func (s *Server) stemsActionable(ctx context.Context, want stemsWanted) stemsScan {
	all, libs, _ := s.scanStemFiles(ctx, want)
	blockReadOnlyStems(all, libs)
	blockSharedOriginStems(all)
	pins := s.stampStemRows(all, libs)
	sc := stemsScan{known: map[string]stems.StemFileInfo{}, pins: map[string]stemsPin{}, all: all, libs: libs}
	for uuid, tracks := range newestStemFiles(all) {
		for id, f := range tracks {
			key := stemsKey(uuid, id)
			if p, ok := pins[stemsRowKey(f)]; ok && f.Renderable && f.Token != "" {
				sc.known[key] = f
				sc.pins[key] = p
			}
		}
	}
	return sc
}

// stemsRowKey names a row's track within one listed library: its UUID, number and library folder.
func stemsRowKey(f stems.StemFileInfo) string {
	return stemsKey(f.LibraryUUID, f.TrackID) + "\x00" + filepath.Clean(f.LibraryRoot)
}

// stampStemRows gives every actionable row the identity token of its track (stemsTokenOf), and makes a row not actionable when
// its track cannot be pinned: its audio file is not there (audio_missing) or its drive's mount cannot be named
// (drive_unverified). Each track's file and each drive is looked at once. It returns the pins by stemsRowKey.
func (s *Server) stampStemRows(files []stems.StemFileInfo, libs []stemsLibrary) map[string]stemsPin {
	mounts := map[string]string{}
	pins := map[string]stemsPin{}
	why := map[string]string{}
	var ask []string
	for _, f := range files {
		if lib, ok := stemsLibraryOf(libs, f.LibraryRoot); ok && f.Renderable && f.TrackID > 0 {
			if abs := stemTrackAbsPath(lib.DriveRoot, f.TrackPath); abs != "" {
				ask = append(ask, abs)
			}
		}
	}
	looked, look := 0, s.stemsMgr.look.part("", stemsLookListed, 100)
	stems.LookUpInPlace(ask, func() {
		if looked++; looked&63 == 0 {
			look(looked, len(ask))
		}
	})
	for i := range files {
		f := &files[i]
		if !f.Renderable || f.TrackID <= 0 || strings.TrimSpace(f.LibraryUUID) == "" {
			continue
		}
		k := stemsRowKey(*f)
		if _, done := pins[k]; !done && why[k] == "" {
			pin, ok := s.stemsPinFor(*f, libs, mounts)
			switch {
			case !ok:
				why[k] = "-"
			case pin.MountStamp == "":
				why[k] = stems.BlockedDriveUnverified
			case pin.AudioSize < 0:
				why[k] = stems.BlockedAudioMissing
			default:
				pins[k] = pin
			}
		}
		if p, ok := pins[k]; ok {
			f.Token = stemsTokenOf(p, *f)
			continue
		}
		f.Renderable = false
		if f.BlockedReason == "" && why[k] != "-" {
			f.BlockedReason = why[k]
		}
	}
	return pins
}

// stemsTokenOf is the opaque identity token of a track: a hash of everything that names it and its audio file (the library, its
// number, the drive's mount instance, the library folder, the file as listed and as found, its size, modification time and
// status-change time) and of the title and artist the DJ was shown. It is cheap (no file is read), so every listed row carries one; the audio file's content is checked
// with its fingerprint only for the track acted on.
func stemsTokenOf(p stemsPin, f stems.StemFileInfo) string {
	h := sha256.New()
	for _, v := range []string{"stems-track-v1", p.LibraryUUID, fmt.Sprint(p.TrackID), p.Drive, p.MountStamp, p.LibraryRoot, p.StoredPath,
		p.TrackPath, fmt.Sprint(p.AudioSize), fmt.Sprint(p.AudioMTime), fmt.Sprint(p.AudioCTime), f.Title, f.Artist,
		fmt.Sprint(f.TrackOriginID), f.TrackOriginUUID} {
		fmt.Fprintf(h, "%d:%s\x00", len(v), v)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// stemsMountStamp names the mount a drive root is now (stemsMountInstance) and, where the system lists one, the UUID of the volume
// mounted there (/dev/disk/by-uuid). "" when the mount cannot be named: such a drive's tracks are never acted on.
func (s *Server) stemsMountStamp(driveRoot string) string {
	if h := s.stemsMgr.mountStamp; h != nil {
		return h(driveRoot)
	}
	inst := stemsMountInstance(driveRoot)
	if inst == "" {
		return ""
	}
	return inst + " vol=" + stemsVolumeID(mountDevices()[filepath.Clean(driveRoot)])
}

// stemsVolumeID is the UUID the system lists for a block device (the volume serial of a FAT or exFAT stick, the UUID of other
// filesystems), or "" when it lists none.
func stemsVolumeID(dev string) string {
	if !strings.HasPrefix(dev, "/dev/") {
		return ""
	}
	want, err := filepath.EvalSymlinks(dev)
	if err != nil {
		return ""
	}
	const dir = "/dev/disk/by-uuid"
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if p, err := filepath.EvalSymlinks(filepath.Join(dir, e.Name())); err == nil && p == want {
			return e.Name()
		}
	}
	return ""
}

// stemsAudioFingerprintSpan is how much of each end of an audio file its fingerprint reads.
const stemsAudioFingerprintSpan = 64 << 10

// stemsAudioFingerprint is a short content fingerprint of a track's audio file: a hash of its size and its first and last
// 64 KiB. "" when the file cannot be opened or read in full: an unreadable file never matches anything.
func (s *Server) stemsAudioFingerprint(path string) string {
	open := os.Open
	if h := s.stemsMgr.openAudio; h != nil {
		open = h
	}
	f, err := open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	size := fi.Size()
	h := sha256.New()
	fmt.Fprintf(h, "stems-audio-v1 %d\n", size)
	head := min(size, stemsAudioFingerprintSpan)
	if n, err := io.Copy(h, io.NewSectionReader(f, 0, head)); err != nil || n != head {
		return ""
	}
	if tail := max(head, size-stemsAudioFingerprintSpan); tail < size {
		if n, err := io.Copy(h, io.NewSectionReader(f, tail, size-tail)); err != nil || n != size-tail {
			return ""
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// stemsLibraryOf is the listed library that holds a Stems row, matched by its folder.
func stemsLibraryOf(libs []stemsLibrary, libRoot string) (stemsLibrary, bool) {
	want := filepath.Clean(libRoot)
	for _, lib := range libs {
		if filepath.Clean(lib.LibRoot) == want {
			return lib, true
		}
	}
	return stemsLibrary{}, false
}

// stemsAudioStamp is the size, modification time (Unix ms) and status-change time (ns) of a track's audio file, or -1, 0 and 0 when
// it is not there.
func stemsAudioStamp(path string) (int64, int64, int64) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return -1, 0, 0
	}
	return fi.Size(), fi.ModTime().UnixMilli(), stemsFileCTime(fi)
}

// stemsPinFor pins the track of an actionable row, without its audio fingerprint. false when its library or audio path cannot be
// named. mounts caches each drive's mount stamp for one scan.
func (s *Server) stemsPinFor(f stems.StemFileInfo, libs []stemsLibrary, mounts map[string]string) (stemsPin, bool) {
	lib, ok := stemsLibraryOf(libs, f.LibraryRoot)
	if !ok || f.TrackID <= 0 || strings.TrimSpace(f.LibraryUUID) == "" {
		return stemsPin{}, false
	}
	abs := stemTrackAbsPath(lib.DriveRoot, f.TrackPath)
	if abs == "" {
		return stemsPin{}, false
	}
	root := filepath.Clean(lib.LibRoot)
	pin := stemsPin{
		LibraryUUID: strings.ToLower(strings.TrimSpace(f.LibraryUUID)),
		TrackID:     f.TrackID,
		Drive:       filepath.Clean(lib.DriveRoot),
		LibraryRoot: root,
		StoredPath:  f.TrackPath,
		TrackPath:   abs,
		Places:      []stemsPlace{{Root: filepath.ToSlash(root), File: filepath.ToSlash(abs)}},
	}
	pin.AudioSize, pin.AudioMTime, pin.AudioCTime = stemsAudioStamp(abs)
	stamp, ok := mounts[pin.Drive]
	if !ok {
		stamp = s.stemsMountStamp(pin.Drive)
		mounts[pin.Drive] = stamp
	}
	pin.MountStamp = stamp
	if lib.Internal {
		// The deck's internal library can be listed under two mount paths of one directory (/data and its /media name). Engine
		// names it under one of them: both spellings are this track, and only these two.
		relRoot, err1 := filepath.Rel(pin.Drive, root)
		relFile, err2 := filepath.Rel(pin.Drive, abs)
		if err1 == nil && err2 == nil && !strings.HasPrefix(relRoot, "..") && !strings.HasPrefix(relFile, "..") {
			for _, alt := range s.stemsInternalAliases() {
				if alt == pin.Drive {
					continue
				}
				pin.Places = append(pin.Places, stemsPlace{Root: filepath.ToSlash(filepath.Join(alt, relRoot)), File: filepath.ToSlash(filepath.Join(alt, relFile))})
			}
		}
	}
	return pin, true
}

// stemsInternalAliases lists the mount paths of the deck's internal data directory: the data root itself and every entry of the
// media root that is the same directory.
func (s *Server) stemsInternalAliases() []string {
	dataDir := s.stemsInternalRoot()
	if dataDir == "" {
		return nil
	}
	dataInfo, err := os.Lstat(dataDir)
	if err != nil || !dataInfo.IsDir() || dataInfo.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	out := []string{filepath.Clean(dataDir)}
	entries, _ := os.ReadDir(s.mediaRoot())
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(s.mediaRoot(), e.Name())
		if fi, err := os.Lstat(p); err == nil && os.SameFile(fi, dataInfo) && !slices.Contains(out, filepath.Clean(p)) {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// stemsHandOffProblem checks a request right before the deck is given it, and when the deck still has the output before
// its render: the drive is still mounted and writable, the track and its Stems are still there, its origin is still unique and
// still the newest file's, the track still yields the identity token the request was made with (mount instance, folder, audio file,
// size, time, title), and its audio file still has the fingerprint read then. "" when it may go; otherwise the request's final
// reason.
func (s *Server) stemsHandOffProblem(q stemsRequest, sc stemsScan) string {
	p := q.Pin
	if p == nil || p.LibraryRoot == "" || q.token == "" || p.AudioFingerprint == "" || p.MountStamp == "" {
		return stemsWhyChanged
	}
	lib, ok := stemsLibraryOf(sc.libs, p.LibraryRoot)
	if !ok || filepath.Clean(lib.DriveRoot) != p.Drive {
		return stemsWhyDriveGone
	}
	if lib.ReadOnly {
		return stemsWhyReadOnly
	}
	key := stemsKey(q.LibraryUUID, q.TrackID)
	f, ok := sc.known[key]
	if !ok {
		// Why the track is no longer actionable: the most specific reason its rows give, or the rows of the Stems file it was
		// requested through (a file named after a shared origin now resolves to the other track).
		why := stemsWhyTargetGone
		for _, r := range sc.all {
			mine := r.TrackID == q.TrackID
			if id, uuid := stemFileOrigin(r); q.OriginTrackID > 0 && id == q.OriginTrackID && uuid == q.OriginUUID {
				mine = true
			}
			if strings.EqualFold(strings.TrimSpace(r.LibraryUUID), q.LibraryUUID) && mine {
				switch r.BlockedReason {
				case stems.BlockedSharedOrigin:
					return stemsWhySharedOrigin
				case stems.BlockedReadOnly:
					return stemsWhyReadOnly
				case stems.BlockedHasStems:
					return stemsWhyHasStems
				case "":
				default:
					why = stemsWhyChanged
				}
			}
		}
		return why
	}
	if filepath.Clean(f.LibraryRoot) != p.LibraryRoot {
		return stemsWhyChanged
	}
	if id, uuid := stemFileOrigin(f); id != q.OriginTrackID || uuid != q.OriginUUID {
		return stemsWhyOriginChanged
	}
	now, ok := sc.pins[key]
	if !ok {
		return stemsWhyChanged
	}
	return s.stemsPinProblem(q, now, f.Token)
}

func (s *Server) stemsPinProblem(q stemsRequest, now stemsPin, token string) string {
	p := q.Pin
	if token != q.token || now.LibraryUUID != p.LibraryUUID || now.TrackID != p.TrackID || now.StoredPath != p.StoredPath ||
		now.TrackPath != p.TrackPath || now.AudioSize != p.AudioSize || now.AudioMTime != p.AudioMTime || now.AudioCTime != p.AudioCTime ||
		now.MountStamp != p.MountStamp {
		return stemsWhyChanged
	}
	// The content, read only for this one track: another file with the same name, size and time, or one that cannot be read now,
	// is not the verified track.
	if fp := s.stemsAudioFingerprint(now.TrackPath); fp == "" || fp != p.AudioFingerprint {
		return stemsWhyChanged
	}
	return ""
}

func stemsKey(uuid string, id int64) string {
	return fmt.Sprintf("%s\x00%d", strings.ToLower(strings.TrimSpace(uuid)), id)
}

// trim keeps the list at maxStemsRequests. Finished requests go oldest first, but a request that did not complete (failed or
// skipped) outlives one that is done: the page lists every one of them, so a failure of an early row of a big batch is not
// pushed out by the rows that followed. Pending and running requests are never dropped. The caller holds st.mu.
func (st *stemsManagerState) trim() {
	over := len(st.reqs) - maxStemsRequests
	for _, pass := range [][]string{{"done"}, {"failed", "skipped"}} {
		if over <= 0 {
			return
		}
		kept := st.reqs[:0]
		for _, q := range st.reqs {
			if over > 0 && slices.Contains(pass, q.Status) {
				over--
				continue
			}
			kept = append(kept, q)
		}
		st.reqs = kept
	}
}

// stemFileOrigin is the origin identity of a Stems file when it differs from the track's own library and number: what Engine
// uses to name that track's render job. 0 and "" when the file is named after its own track and library.
func stemFileOrigin(f stems.StemFileInfo) (int64, string) {
	uuid := strings.ToLower(strings.TrimSpace(f.OriginDatabaseUUID))
	if f.OriginTrackID <= 0 || uuid == "" {
		return 0, ""
	}
	if f.OriginTrackID == f.TrackID && uuid == strings.ToLower(strings.TrimSpace(f.LibraryUUID)) {
		return 0, ""
	}
	return f.OriginTrackID, uuid
}

// expireStemsRunning marks a request the deck took but never reported as failed.
// The caller holds st.mu.
func (st *stemsManagerState) expireRunning(now time.Time) {
	for i := range st.reqs {
		if st.reqs[i].onDeck() && now.Sub(time.Unix(st.reqs[i].At, 0)) > stemsRunningDeadline {
			st.reqs[i].Status, st.reqs[i].Reason = "failed", "no_answer"
			st.endAgain(st.reqs[i].ID, false, now) // nobody knows whether Engine has it: its old Stems come back when Engine's queue is empty
		}
	}
}

// stemsRequestsGet lists the requests with the process epoch, the time the deck last asked for one (deckPolledAt, Unix
// seconds, 0 when it has not since this process started) and the server's own clock (now), so the page measures the gap
// on one clock.
func (s *Server) stemsRequestsGet(w http.ResponseWriter, r *http.Request) {
	st := &s.stemsMgr
	s.uiMu.Lock()
	high := stems.NormalizeQuality(s.loadUI().StemsQuality) == stems.QualityHigh
	s.uiMu.Unlock()
	now := time.Now()
	st.mu.Lock()
	st.expireRunning(now)
	out := slices.Clone(st.reqs)
	// The page polls this list every few seconds and does not use the pins: only the deck's hand-out carries them.
	for i := range out {
		out[i].Pin = nil
		out[i].Making = slices.ContainsFunc(st.waiting, func(w stemsWaiting) bool { return w.id == out[i].ID && w.first && !w.removing })
	}
	epoch, progress := st.epochLocked(), st.progress()
	computers := st.computers.rows(now, high)
	var alone time.Time
	var last string
	if progress != nil {
		if progress.SecondsLeft = st.secondsLeft(now); st.computers.runs {
			alone, last = st.computers.alone, st.computers.last
		}
	}
	var polled int64
	if !st.deckPolled.IsZero() {
		polled = st.deckPolled.Unix()
	}
	st.mu.Unlock()
	resp := map[string]any{"requests": out, "epoch": epoch, "deckPolledAt": polled, "now": now.Unix()}
	if progress != nil {
		resp["progress"] = progress
	}
	if computers != nil {
		resp["computers"] = computers
	}
	if a := stems.WaitsFor(); a != nil {
		resp["waitsFor"] = map[string]any{"who": a.Who, "since": a.Since}
	} else if !alone.IsZero() {
		resp["waitsFor"] = map[string]any{"who": last, "since": alone.Unix()}
	}
	respond(w, resp)
}

// epochLocked names this process's request list, made on first use. The caller holds st.mu.
func (st *stemsManagerState) epochLocked() string {
	if st.epoch == "" {
		st.epoch = newStemsSourcesEpoch()
	}
	return st.epoch
}

// stemsDeckNext hands the deck UI the oldest pending request, once. The deck
// asks only while it is idle, so at most one request runs at a time.
// Before it hands one over, it checks the request again against a fresh scan (stemsHandOffProblem); a request whose track
// changed since it was made ends there with its reason, and the next waiting one is checked.
// The deck says how many tracks Engine still has to make Stems of (?left=): while there are two or more, only a Delete is handed
// over, so that a track loses its old Stems only when its turn has come (#549, stems_old.go).
func (s *Server) stemsDeckNext(w http.ResponseWriter, r *http.Request) {
	st := &s.stemsMgr
	left := stemsLeft(r)
	st.mu.Lock()
	idle := !st.computers.runs && slices.ContainsFunc(st.reqs, stemsForComputers)
	st.mu.Unlock()
	if idle {
		s.wakeStemsComputers() // before Engine gets a song that is the computers'
	}
	st.mu.Lock()
	now := time.Now()
	st.deckPolled = now
	st.expireRunning(now)
	waiting := false
	// A song was being loaded at the last look: that is so for the next song of the list, too.
	loading := slices.ContainsFunc(st.reqs, func(q stemsRequest) bool { return q.Status == "pending" && now.Before(q.notBefore) })
	held := func(q stemsRequest) bool {
		return loading || left > 1 && q.Action != stemsActionDelete || st.computers.keeps(q, now)
	}
	want := stemsWanted{}
	first, firsts := stemsWanted{}, map[string]bool{} // the next songs without Stems, not a whole library of them for each one handed over
	for i := range st.reqs {
		if st.reqs[i].onDeck() {
			st.mu.Unlock()
			respond(w, map[string]any{"request": nil})
			return
		}
		if q := st.reqs[i]; q.Status == "pending" && !held(q) {
			if q.Action == stemsActionRender {
				if len(firsts) < stemsFirstsAtOnce && !st.making(q) {
					waiting, firsts[q.ID] = true, true
					first.add(q.LibraryUUID, q.TrackID)
				}
				continue
			}
			waiting = true
			want.add(q.LibraryUUID, q.TrackID, q.OriginTrackID)
		}
	}
	scanned := st.seq
	st.mu.Unlock()
	s.settleWaiting(left, now)
	st.mu.Lock()
	st.markList(left)
	st.mu.Unlock()
	if !waiting {
		respond(w, map[string]any{"request": nil})
		return
	}
	// The scan reads the drives: it runs without the lock, and the list is looked at again afterwards.
	scans := map[bool]stemsScan{}
	if len(want) > 0 {
		scans[false] = s.stemsActionable(r.Context(), want)
	}
	if len(first) > 0 {
		scans[true] = s.stemsActionableFor(r.Context(), stemsActionRender, first)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	now = time.Now()
	for i := range st.reqs {
		if st.reqs[i].onDeck() {
			// Another poll handed one out meanwhile: one at a time.
			respond(w, map[string]any{"request": nil})
			return
		}
	}
	for i := range st.reqs {
		// A request made while the scan ran waits for the next poll: its pin may be newer than the scan.
		if st.reqs[i].Status != "pending" || st.reqs[i].seq > scanned || held(st.reqs[i]) {
			continue
		}
		render := st.reqs[i].Action == stemsActionRender
		if render && (!firsts[st.reqs[i].ID] || scans[true].unreadFor(st.reqs[i])) {
			continue // not looked at this time, or Engine is writing in its library: at the next poll
		}
		if why := s.stemsHandOffProblem(st.reqs[i], scans[render]); why != "" {
			if why == stemsWhyHasStems {
				st.reqs[i].Status, st.reqs[i].Reason, st.reqs[i].At = "done", why, now.Unix()
				continue
			}
			st.reqs[i].Status, st.reqs[i].Reason, st.reqs[i].At = "failed", why, now.Unix()
			continue
		}
		st.reqs[i].Status, st.reqs[i].At = "running", now.Unix()
		st.beginAgain(st.reqs[i])
		respond(w, map[string]any{"request": st.reqs[i]})
		return
	}
	respond(w, map[string]any{"request": nil})
}

// stemsDeckPlayer pins a confirmed player action for the same removal proof
// as the Console. It can only reserve a running request, never enqueue work
// for a later poll. The player checks its selection again before acting.
func (s *Server) stemsDeckPlayer(w http.ResponseWriter, r *http.Request) {
	if rejectCrossOrigin(w, r) {
		return
	}
	var b struct {
		LibraryUUID string `json:"libraryUuid"`
		TrackID     int64  `json:"trackId"`
		Action      string `json:"action"`
		Root        string `json:"root"`
		File        string `json:"file"`
	}
	if !inputBounded(w, r, &b, 8<<10) {
		return
	}
	if b.TrackID <= 0 || b.LibraryUUID == "" || (b.Action != stemsActionDelete && b.Action != stemsActionRecalc) {
		fail(w, http.StatusBadRequest, errors.New("invalid player request"))
		return
	}
	want := stemsWanted{}
	want.add(b.LibraryUUID, b.TrackID)
	sc := s.stemsActionable(r.Context(), want)
	key := stemsKey(b.LibraryUUID, b.TrackID)
	pin, ok := sc.pins[key]
	f := sc.known[key]
	if !ok || f.Token == "" || !slices.ContainsFunc(pin.Places, func(p stemsPlace) bool {
		return norm.NFC.String(p.Root) == b.Root && norm.NFC.String(p.File) == b.File
	}) {
		fail(w, http.StatusConflict, errors.New(stemsWhyNotIdentified))
		return
	}
	pin.AudioFingerprint = s.stemsAudioFingerprint(pin.TrackPath)
	if pin.AudioFingerprint == "" || r.Context().Err() != nil {
		fail(w, http.StatusConflict, errors.New(stemsWhyAudioUnreadable))
		return
	}
	st := &s.stemsMgr
	st.mu.Lock()
	now := time.Now()
	st.expireRunning(now)
	for _, q := range st.reqs {
		if q.onDeck() || (q.Status == "pending" || q.with) && stemsKey(q.LibraryUUID, q.TrackID) == key {
			st.mu.Unlock()
			fail(w, http.StatusConflict, errors.New("busy"))
			return
		}
	}
	st.seq++
	q := stemsRequest{ID: fmt.Sprintf("player-%d-%d", now.UnixNano(), st.seq), seq: st.seq,
		Action: b.Action, LibraryUUID: pin.LibraryUUID, TrackID: pin.TrackID, Title: f.Title,
		Status: "running", At: now.Unix(), Pin: &pin, token: f.Token, outputName: f.Filename}
	q.OriginTrackID, q.OriginUUID = stemFileOrigin(f)
	st.reqs = append(st.reqs, q)
	st.trim()
	st.beginAgain(q)
	st.mu.Unlock()
	respond(w, map[string]any{"request": q})
}

// Some Engines unlink the file without a tracksRemoved signal. A removal
// probe must prove both absence of the exact output and identity of its
// source. A failed catalog scan or a missing drive proves neither.
// why is "" or the reason's stable code; at names the check that gave it, for the log and the request (#593).
func (s *Server) stemsVerifyProblem(ctx context.Context, q stemsRequest, requireRemoved bool) (why, at string) {
	p := q.Pin
	if p == nil || !stems.IsSafeStemFilename(q.outputName) {
		return stemsWhyChanged, "pin"
	}
	want := stemsWanted{}
	want.add(q.LibraryUUID, q.TrackID, q.OriginTrackID)
	if !requireRemoved && q.Action != stemsActionRecalc {
		return s.stemsHandOffProblem(q, s.stemsActionableFor(ctx, q.Action, want)), "hand_off"
	}
	libs := s.stemsLibraries()
	lib, ok := stemsLibraryOf(libs, p.LibraryRoot)
	if !ok || filepath.Clean(lib.DriveRoot) != p.Drive {
		return stemsWhyDriveGone, "library"
	}
	if lib.ReadOnly {
		return stemsWhyReadOnly, "library"
	}
	for _, ours := range []bool{false, true} { // gone means gone from both places (#545)
		dir := stems.Dir(lib.LibRoot, ours)
		if err := stems.VerifyStemsDir(lib.LibRoot, dir); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return stemsWhyChanged, "stems_folder"
		}
		if _, err := os.Lstat(filepath.Join(dir, q.outputName)); err == nil {
			if requireRemoved {
				if ours {
					return stemsWhyStillPresent, "own_folder"
				}
				return stemsWhyStillPresent, "stems_folder"
			}
			return s.stemsHandOffProblem(q, s.stemsActionable(ctx, want)), "hand_off"
		} else if !os.IsNotExist(err) {
			return stemsWhyChanged, "stems_file"
		}
	}

	// Use the same deduplicated roots and metadata fallback as the listing.
	// A copied database with no Stems directory is still a second possible slot.
	for _, other := range libs {
		if other.LibRoot != lib.LibRoot && stems.ReadLibraryUUID(ctx, other.LibRoot) == q.LibraryUUID {
			return stemsWhyChanged, "second_library_same_uuid"
		}
	}
	opts := stemsScanOptions(lib, s.streamingStemFallbackMap())
	f, ok := stems.ResolveRemovedStem(ctx, opts, q.outputName, q.TrackID)
	if !ok {
		if stems.ReadLibraryUUID(ctx, lib.LibRoot) == "" {
			return stemsWhyChanged, "library_database_unread"
		}
		return stemsWhyChanged, "track_not_resolved"
	}
	if f.LibraryUUID != q.LibraryUUID {
		return stemsWhyChanged, "library_uuid"
	}
	if f.SharedOrigin {
		return stemsWhySharedOrigin, "track"
	}
	if f.TrackID != q.TrackID {
		return stemsWhyChanged, "other_track"
	}
	now, ok := s.stemsPinFor(f, libs, make(map[string]string))
	if !ok || now.MountStamp == "" {
		return stemsWhyChanged, "drive_unnamed"
	}
	token := stemsTokenOf(now, f)
	if why := s.stemsPinProblem(q, now, token); why != "" {
		return why, stemsPinDiffers(q, now, token)
	}
	return "", ""
}

// stemsPinDiffers names what stemsPinProblem found to be different, for the log only.
func stemsPinDiffers(q stemsRequest, now stemsPin, token string) string {
	p := q.Pin
	switch {
	case now.MountStamp != p.MountStamp:
		return "mount_stamp"
	case now.AudioSize != p.AudioSize:
		return "audio_size"
	case now.AudioMTime != p.AudioMTime:
		return "audio_mtime"
	case now.AudioCTime != p.AudioCTime:
		return "audio_ctime"
	case now.StoredPath != p.StoredPath || now.TrackPath != p.TrackPath:
		return "audio_path"
	case token != q.token:
		return "track_row"
	}
	return "audio_content"
}

// stemsNoteCheck keeps where a running request's check stopped and writes it to the log, once per change: the deck asks every
// second, and without this a refusal was seen nowhere (#593).
func (s *Server) stemsNoteCheck(q stemsRequest, requireRemoved bool, why, at string) {
	st := &s.stemsMgr
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.reqs {
		if r := &st.reqs[i]; r.ID == q.ID && r.onDeck() {
			note := why + "/" + at
			if r.noted == note {
				return
			}
			r.noted, r.Detail = note, at
			what := "verified"
			if requireRemoved {
				what = "removed"
			}
			log.Printf("EngineX stems %s request=%s track=%d %s=no reason=%s at=%s", q.Action, q.ID, q.TrackID, what, why, at)
			return
		}
	}
}

// stemsDeckVerify answers the deck right before it starts the render of a Recalculate whose Stems it has removed: is the request's
// track still exactly the one verified when it was made, its drive's mount instance and its audio file's content included (QML can
// read neither)? {"ok": true} only then; otherwise {"ok": false, "reason": <code>} and the deck renders nothing. The request stays
// running: the deck reports its end as for any other request.
func (s *Server) stemsDeckVerify(w http.ResponseWriter, r *http.Request) {
	if rejectCrossOrigin(w, r) {
		return
	}
	var body struct {
		ID             string `json:"id"`
		RequireRemoved bool   `json:"requireRemoved"`
	}
	if !inputBounded(w, r, &body, 4<<10) {
		return
	}
	st := &s.stemsMgr
	st.mu.Lock()
	var q stemsRequest
	found := false
	for _, x := range st.reqs {
		if x.ID == body.ID && x.onDeck() {
			q, found = x, true
			if x.Pin != nil {
				pin := *x.Pin
				q.Pin = &pin
			}
		}
	}
	st.mu.Unlock()
	if !found {
		fail(w, http.StatusNotFound, errors.New("no running request with that id"))
		return
	}
	if why, at := s.stemsVerifyProblem(r.Context(), q, body.RequireRemoved); why != "" {
		s.stemsNoteCheck(q, body.RequireRemoved, why, at)
		respond(w, map[string]any{"ok": false, "reason": why, "at": at})
		return
	}
	if body.RequireRemoved {
		respond(w, map[string]any{"ok": true, "removed": true})
		return
	}
	respond(w, map[string]any{"ok": true})
}

// stemsEngineWords is what the deck may say about Engine's jobs: Engine's own job names and numbers, no path and no file name.
var stemsEngineWords = lazyre.New(`^[A-Za-z0-9 =_(),?-]{1,200}$`)

// stemsDeckResult records the deck's answer: done, failed or skipped.
func (s *Server) stemsDeckResult(w http.ResponseWriter, r *http.Request) {
	if rejectCrossOrigin(w, r) {
		return
	}
	var body struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Reason string `json:"reason"`
		Detail string `json:"detail"` // what Engine was doing with its jobs when a removal never came (#593)
	}
	if !inputBounded(w, r, &body, 4<<10) {
		return
	}
	if body.Status != "done" && body.Status != "failed" && body.Status != "skipped" {
		fail(w, http.StatusBadRequest, errors.New("status must be done, failed or skipped"))
		return
	}
	st := &s.stemsMgr
	var back []stemsWaiting
	var deleted string // the song whose Stems this deleted: its file
	defer func() {     // without the lock
		for _, w := range back {
			settleOldStems(w.lib, w.name)
		}
		if deleted != "" { // the copy of a streamed song is in that service's Stems list (#545)
			s.forgetStemmed(context.WithoutCancel(r.Context()), deleted)
			s.carryBackLater(deleted) // what the DJ set on the copy goes back to the streamed song (#470)
		}
	}()
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.reqs {
		if st.reqs[i].ID == body.ID && st.reqs[i].onDeck() {
			st.reqs[i].Status = body.Status
			st.reqs[i].Reason = stems.SanitizeProvenanceTag(body.Reason)
			if body.Status == "done" {
				st.reqs[i].Detail = ""
			} else {
				if !stemsEngineWords.MatchString(body.Detail) {
					body.Detail = ""
				}
				log.Printf("EngineX stems %s request=%s track=%d status=%s reason=%s %s", st.reqs[i].Action, body.ID, st.reqs[i].TrackID, body.Status, st.reqs[i].Reason, body.Detail)
				st.reqs[i].Detail = strings.Trim(st.reqs[i].Detail+"; "+body.Detail, "; ")
			}
			back = st.endAgain(body.ID, body.Status == "done", time.Now())
			st.reqs[i].askAgain(body.Status, body.Reason, time.Now())
			if body.Status == "done" && st.reqs[i].Action == stemsActionDelete && st.reqs[i].Pin != nil {
				deleted = st.reqs[i].Pin.TrackPath
			}
			respond(w, map[string]any{"ok": true})
			return
		}
	}
	fail(w, http.StatusNotFound, errors.New("no running request with that id"))
}
