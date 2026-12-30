package webui

// Web Console import of the Traktor data embedded in MP3 files (#505) and of the Serato data (#591):
// one page, one switch, one of the two programs per run. Off by default. Niche
// features get no deck-screen controls, so the switch, the per-drive or per-folder import and its
// report live in the Web Console only. The audio files are only read; the import writes the
// drive's Engine library (or queues the edit while Engine has it open, enginedb.ImportTraktor).

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/traktor"
)

// traktorSettings is traktor-import.json in the UI directory.
type traktorSettings struct {
	Enabled bool   `json:"enabled"`
	Slots   string `json:"slots"` // "after-grid" (default) or "buttons"
	// Program is the choice the page was left on: "" Traktor, "serato". A run names its program itself.
	Program string `json:"program,omitempty"`
}

// importProgram reads a program name; ok is false for anything but Traktor and Serato.
func importProgram(s string) (source string, ok bool) {
	switch s {
	case "", "traktor":
		return "", true
	case enginedb.SourceSerato:
		return enginedb.SourceSerato, true
	}
	return "", false
}

func programName(source string) string {
	if source == enginedb.SourceSerato {
		return "Serato"
	}
	return "Traktor"
}

var (
	traktorSettingsMu sync.Mutex
	traktorImportMu   sync.Mutex // one import at a time
	// traktorImportBudget bounds one request; a larger drive continues with the next one (the
	// record skips what is done).
	traktorImportBudget = 10 * time.Minute
)

const traktorPace = 2 * time.Millisecond

// A NAS file's start is read with these bounds (#505 round 2): at most traktorHeadBudget bytes
// (frame headers, the TRAKTOR4 frame and the first MPEG frames; a cover in between is skipped, not
// read), all of it within traktorHeadTimeout; a few unreadable files in a row stop the NAS part.
var (
	traktorHeadBudget  int64 = 2<<20 + 512<<10
	traktorHeadTimeout       = 8 * time.Second
)

const traktorNASSource = "nas"

func (s *Server) traktorSettingsPath() string { return filepath.Join(s.uiDir(), "traktor-import.json") }

func (s *Server) loadTraktorSettings() traktorSettings {
	traktorSettingsMu.Lock()
	defer traktorSettingsMu.Unlock()
	v := traktorSettings{Slots: string(traktor.SlotsAfterGrid)}
	if b, err := readState(s.traktorSettingsPath()); err == nil {
		_ = json.Unmarshal(b, &v)
	}
	v.Slots = string(traktor.ParseSlotMode(v.Slots))
	v.Program, _ = importProgram(v.Program)
	return v
}

func (s *Server) handleTraktorSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		respond(w, s.loadTraktorSettings())
	case http.MethodPost:
		var v traktorSettings
		if !input(w, r, &v) {
			return
		}
		if v.Slots != "" && v.Slots != string(traktor.SlotsAfterGrid) && v.Slots != string(traktor.SlotsButtons) {
			fail(w, http.StatusBadRequest, errors.New("slots must be after-grid or buttons"))
			return
		}
		v.Slots = string(traktor.ParseSlotMode(v.Slots))
		program, ok := importProgram(v.Program)
		if !ok {
			fail(w, http.StatusBadRequest, errors.New("program must be traktor or serato"))
			return
		}
		v.Program = program
		traktorSettingsMu.Lock()
		err := saveState(s.traktorSettingsPath(), v)
		traktorSettingsMu.Unlock()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		respond(w, v)
	default:
		w.Header().Set("Allow", "GET, POST")
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

type traktorImportResponse struct {
	Drive  string `json:"drive"`
	DryRun bool   `json:"dryRun,omitempty"`
	enginedb.TraktorReport
}

// handleTraktorImport runs one import: ?drive=<name>[&folder=<path on the drive>][&preview=1]
// [&overwrite=1][&program=serato]. The report says what was imported, queued or skipped, and why.
func (s *Server) handleTraktorImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	set := s.loadTraktorSettings()
	q := r.URL.Query()
	source, ok := importProgram(q.Get("program"))
	if !ok {
		fail(w, http.StatusBadRequest, errors.New("program must be traktor or serato"))
		return
	}
	if !set.Enabled {
		fail(w, http.StatusConflict, errors.New("the "+programName(source)+" import is turned off"))
		return
	}
	if PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		fail(w, http.StatusConflict, errPerfModeBlocked)
		return
	}
	if q.Get("source") == traktorNASSource {
		s.handleTraktorImportNAS(w, r, set, source)
		return
	}
	driveDir, driveErr := validateDrive(s.mediaRoot(), strings.TrimSpace(q.Get("drive")))
	ctx, err := s.guardMount(r.Context(), driveDir, queryMount(q))
	if err != nil {
		refuseChangedDrive(w)
		return
	}
	if driveErr != nil {
		fail(w, http.StatusBadRequest, driveErr)
		return
	}
	if st, err := os.Stat(driveDir); err != nil || !st.IsDir() {
		fail(w, http.StatusNotFound, errors.New("drive not found"))
		return
	}
	opts := enginedb.TraktorOptions{
		Source:    source,
		SlotMode:  traktor.ParseSlotMode(set.Slots),
		Overwrite: q.Get("overwrite") == "1",
		DryRun:    q.Get("preview") == "1",
		Budget:    traktorImportBudget,
		Pace:      traktorPace,
	}
	// A Browse choice is exact, even if the folder disappeared. Older clients may still send an untrimmed typed path.
	folder, exactFolder := q.Get("folder"), q.Get("folderExact") == "1"
	if !exactFolder {
		if st, err := os.Stat(filepath.Join(driveDir, folder)); filepath.IsAbs(folder) || err != nil || !st.IsDir() {
			folder = strings.TrimSpace(folder)
		}
	}
	if folder != "" {
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(driveDir, folder)
		}
		folder = filepath.Clean(folder)
		if rel, err := filepath.Rel(driveDir, folder); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			fail(w, http.StatusBadRequest, errors.New("the folder is not on this drive"))
			return
		}
		if exactFolder {
			if st, err := os.Stat(folder); err != nil || !st.IsDir() {
				fail(w, http.StatusNotFound, errFolderGone)
				return
			}
		}
		opts.Folder = folder
	}
	if !opts.DryRun && (s.readOnlyMediaAlways() || isDriveReadOnly(driveDir)) {
		fail(w, http.StatusForbidden, errors.New("read-only media: the import cannot be saved on this drive"))
		return
	}
	if !traktorImportMu.TryLock() {
		fail(w, http.StatusTooManyRequests, errors.New("an import is already running"))
		return
	}
	defer traktorImportMu.Unlock()
	rep, err := enginedb.ImportTraktor(ctx, driveDir, opts)
	if err != nil {
		code := http.StatusConflict
		if isReadOnlyFSError(err) {
			code = http.StatusForbidden
		}
		fail(w, code, err)
		return
	}
	logTraktorImport(source, "a drive", opts.DryRun, rep)
	respond(w, traktorImportResponse{Drive: filepath.Base(driveDir), DryRun: opts.DryRun, TraktorReport: rep})
}

// logTraktorImport leaves one line in the deck's log, so a report shows what an import did and what it could not read. No
// file names in it.
func logTraktorImport(source, from string, preview bool, rep enginedb.TraktorReport) {
	what := "import"
	if preview {
		what = "preview"
	}
	var why []string
	for _, k := range slices.Sorted(maps.Keys(rep.Reasons)) {
		text := fmt.Sprintf("%s %d", k, rep.Reasons[k])
		for _, t := range rep.Tracks {
			if t.Why == k && t.Detail != "" {
				text += fmt.Sprintf(" (track %d: %s)", t.TrackID, t.Detail)
				break
			}
		}
		why = append(why, text)
	}
	name := programName(source)
	log.Printf("stream-sync: %s %s from %s: checked=%d with%sData=%d imported=%d queued=%d wouldImport=%d skipped=%d interrupted=%t reasons: %s",
		strings.ToLower(name), what, from, rep.Checked, name, rep.WithTag, rep.Imported, rep.Queued, rep.Preview, rep.Skipped, rep.Interrupted, cmp.Or(strings.Join(why, ", "), "none"))
}

// handleTraktorImportNAS imports for the tracks EngineX serves from a NAS or WebDAV server, into
// the rows Engine plays them from (enginedb.ImportTraktorStreamed): ?source=nas[&folder=<path on
// the server>][&preview=1][&overwrite=1]. The files are read read-only over the server access the
// gateway uses for them; the rows are queued for Engine's next start.
func (s *Server) handleTraktorImportNAS(w http.ResponseWriter, r *http.Request, set traktorSettings, source string) {
	q := r.URL.Query()
	opts := enginedb.TraktorStreamOptions{
		TraktorOptions: enginedb.TraktorOptions{
			Source:    source,
			SlotMode:  traktor.ParseSlotMode(set.Slots),
			Overwrite: q.Get("overwrite") == "1",
			DryRun:    q.Get("preview") == "1",
			Budget:    traktorImportBudget,
			Pace:      traktorPace,
		},
		PerFile: traktorHeadTimeout,
	}
	if !opts.DryRun && s.readOnlyMediaAlways() {
		fail(w, http.StatusForbidden, errors.New("read-only media: the import cannot be saved"))
		return
	}
	// Not trimmed: a folder picked with Browse may end with a space, and the page trims a typed one.
	folder := strings.Trim(path.Clean("/"+q.Get("folder")), "/")
	remotes := s.traktorNASRemotes(folder)
	libs := s.traktorStreamLibs(opts.DryRun)
	if !traktorImportMu.TryLock() {
		fail(w, http.StatusTooManyRequests, errors.New("an import is already running"))
		return
	}
	defer traktorImportMu.Unlock()
	rep, err := enginedb.ImportTraktorStreamed(r.Context(), libs, remotes, opts)
	if err != nil {
		code := http.StatusConflict
		if isReadOnlyFSError(err) {
			code = http.StatusForbidden
		}
		fail(w, code, err)
		return
	}
	logTraktorImport(source, "the network", opts.DryRun, rep)
	respond(w, traktorImportResponse{Drive: traktorNASSource, DryRun: opts.DryRun, TraktorReport: rep})
}

// traktorStreamLibs are the databases that may hold Engine's streamed rows: the internal
// library's streaming database and m.db, the EngineX save library and mounted drives
// (streamedRowLibraries). Read-only drives are left out unless the run only previews.
func (s *Server) traktorStreamLibs(preview bool) []enginedb.TraktorStreamLib {
	internal := filepath.Join(shadowDataRoot, "AppDataUser/AIR Music Technology/Engine")
	libs := []enginedb.TraktorStreamLib{{Root: internal, DB: enginedb.STMFile}}
	for _, mdb := range streamedRowLibraries(shadowDataRoot, s.mediaRoot()) {
		root := filepath.Dir(filepath.Dir(filepath.Dir(mdb)))
		if !preview && strings.HasPrefix(root, filepath.Clean(s.mediaRoot())+string(filepath.Separator)) && isDriveReadOnly(root) {
			continue
		}
		libs = append(libs, enginedb.TraktorStreamLib{Root: root, DB: "m.db"})
	}
	return libs
}

// traktorNASRemotes are the gateway's SMB and WebDAV tracks (the NAS slot's and named servers'),
// optionally only those under folder on their server. Peer decks' shares, Subsonic and Plex
// (which may transcode) are not offered.
func (s *Server) traktorNASRemotes(folder string) []enginedb.TraktorRemote {
	g := s.tidal
	if g == nil {
		return nil
	}
	type cand struct {
		id int64
		t  providers.Track
	}
	var cands []cand
	g.mu.Lock()
	for id, ref := range g.tracks {
		if ref.track.Provider == kindNAS.protocol || ref.track.Provider == webdavScope {
			cands = append(cands, cand{id, ref.track})
		}
	}
	g.mu.Unlock()
	slices.SortFunc(cands, func(a, b cand) int { return cmp.Compare(a.id, b.id) })
	var out []enginedb.TraktorRemote
	for _, c := range cands {
		t := c.t
		ref := t.ID
		if _, _, ok := rowServer(t); ok {
			_, ref, _ = splitServerID(t.ID) // the path on that server
		}
		shown := ref
		if t.Provider == webdavScope {
			if u, err := url.Parse(ref); err == nil {
				shown = u.Path // decoded: once more would make "Mix%20A" the folder "Mix A"
			}
		}
		if strings.ToLower(path.Ext(shown)) != ".mp3" {
			continue
		}
		if folder != "" && !strings.HasPrefix(strings.TrimPrefix(shown, "/"), folder+"/") {
			continue
		}
		out = append(out, enginedb.TraktorRemote{
			URI:  enginedb.StreamingURIPrefix + strconv.FormatInt(c.id, 10),
			Name: shown,
			Open: func(ctx context.Context) (io.ReaderAt, int64, func(), error) {
				sh := s.traktorProviderFor(t)
				if sh == nil {
					return nil, 0, nil, errors.New("the server is off or gone")
				}
				h, err := sh.OpenHead(ctx, ref, traktorHeadBudget)
				if err != nil {
					return nil, 0, nil, err
				}
				return h, h.Size(), func() { h.Close() }, nil
			},
		})
	}
	return out
}

// traktorProviderFor is the server the gateway streams t from (Jobs.selfHostedFor).
func (s *Server) traktorProviderFor(t providers.Track) *providers.SelfHostedProvider {
	if s.jobs != nil {
		return s.jobs.selfHostedFor(t)
	}
	if _, _, named := rowServer(t); named {
		return nil
	}
	return s.ownerSelfHosted()
}
