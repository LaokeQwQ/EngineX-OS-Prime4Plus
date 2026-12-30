package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

const libraryAnalyzeRoute = "/v1/enginex/library/analyze"

const (
	maxLibraryAnalysisJobs           = 100
	maxLibraryAnalysisHistory        = 100
	maxAnalysisWalkDepth             = 16
	maxAnalysisVisited               = 10000
	defaultLibraryAnalyzeInUseWindow = 2 * time.Minute
)

var (
	errLibraryAnalysisClosed    = errors.New("server is stopping")
	errLibraryAnalysisQueueFull = errors.New("library analysis queue is full")
	// Our own analyzer's grid is not Engine's, and Engine never analyzes a track again that has one. So with
	// Engine selected this job must not exist.
	errEngineSelected = errors.New("the Analysis Engine is Engine: the player analyzes each track itself when it is loaded")
)

// libraryJobNeedsBeatGridX is false only in the tests of the job's mechanics, which run it with the quick DSP
// analyzer. Tests of the rule itself set it.
var libraryJobNeedsBeatGridX = true

type existingLibraryAnalyzer interface {
	Root() string
	ExistingTrackAnalyzed(context.Context, string) (bool, error)
	PrepareExisting(context.Context, string, analyzer.Options) (*analyzer.PreparedAnalysis, error)
	CommitExisting(context.Context, *analyzer.PreparedAnalysis, analyzer.Options) (int64, *analyzer.Result, bool, error)
}

// playlistAnalyzer is what a library offers for one-click playlist Analyze: a playlist by its exact
// title, or by its id. A title is never read as an id.
type playlistAnalyzer interface {
	PlaylistTracks(ctx context.Context, title string) ([]analyzer.PlaylistTrack, error)
	PlaylistTracksByID(ctx context.Context, id int64) ([]analyzer.PlaylistTrack, error)
	PlaylistTracksByPath(ctx context.Context, path []string) ([]analyzer.PlaylistTrack, error)
}

// preparingAnalyzer prepares a track with a caller-supplied analysis (BeatGridX).
type preparingAnalyzer interface {
	PrepareExistingWith(context.Context, string, analyzer.Options, analyzer.AnalyzeFunc) (*analyzer.PreparedAnalysis, error)
}

type libraryAnalyzeRequest struct {
	// Path is a folder or file to analyze; for a playlist job it is any path on the drive that
	// holds the playlist (the drive's mount point works).
	Path      string     `json:"path"`
	Mount     mountParam `json:"mount,omitempty"`
	mountRoot string
	Force     bool `json:"force"`
	// Playlist is the exact title (letter case ignored) of a playlist whose never-analyzed tracks
	// are analyzed; PlaylistID is its Engine playlist id instead. A title is only ever a title, so a
	// playlist named "128" is found by "128", and the id goes in PlaylistID. Send one of the two.
	// Force is accepted for old clients but never applied by batch Analyze.
	Playlist     string   `json:"playlist,omitempty"`
	PlaylistID   *int64   `json:"playlist_id,omitempty"`
	PlaylistPath []string `json:"playlist_path,omitempty"` // Exact deck breadcrumb, without the drive.
	// TrackID is Engine's id of any row of that playlist as the player's track list shows it. With it,
	// Engine analyzes the tracks (library_engine_analysis.go) and nothing here writes a library.
	TrackID string `json:"track_id,omitempty"`
	trackID int64
}

func (r libraryAnalyzeRequest) isPlaylist() bool {
	return r.Playlist != "" || r.PlaylistID != nil || r.PlaylistPath != nil
}

type libraryAnalyzeError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type libraryAnalyzeStatus struct {
	ID         string                `json:"id"`
	Path       string                `json:"path"`
	State      string                `json:"state"`
	Reason     string                `json:"reason,omitempty"` // Stable deck label key; never parse localized errors.
	Current    string                `json:"current,omitempty"`
	Progress   float64               `json:"progress"`
	Total      int                   `json:"total"`
	Completed  int                   `json:"completed"`
	Analyzed   int                   `json:"analyzed"`
	Pending    int                   `json:"pending"`
	Playing    int                   `json:"playing"`
	Skipped    int                   `json:"skipped"`
	Errors     []string              `json:"errors,omitempty"`
	ErrorItems []libraryAnalyzeError `json:"errorItems,omitempty"`
	Error      string                `json:"error,omitempty"`
	// Analyzer is the engine this job used: "beatgridx" or "engine".
	Analyzer string `json:"analyzer,omitempty"`
	// Unreachable counts playlist rows the job cannot analyze (streaming rows, files missing
	// from this drive); Note says so in words.
	Unreachable int    `json:"unreachable,omitempty"`
	Note        string `json:"note,omitempty"`
	// LeftForPlayer counts tracks in which neither BeatGridX nor the DSP analyzer found a beat grid. Nothing
	// is written for them (no BPM, no grid, no analyzed flag): the player analyzes them itself the first
	// time they load.
	LeftForPlayer int `json:"left_for_player,omitempty"`
}

type libraryAnalyzeJob struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	status  libraryAnalyzeStatus
	pending map[string]bool
}

type libraryAnalysisManager struct {
	ctx           context.Context
	cancel        context.CancelFunc
	sem           chan struct{}
	wg            sync.WaitGroup
	mu            sync.Mutex
	closed        bool
	inUseTimeout  time.Duration
	jobs          map[string]*libraryAnalyzeJob
	order         []string
	active        int
	replayStarted bool
	queue         batchQueue
	activity      batchActivity
	engineSock    string        // the hook's socket; "": libraryAnalyzeSockPath
	enginePoll    time.Duration // how often a queued track is looked up; 0: a second
}

func newLibraryAnalysisManager() *libraryAnalysisManager {
	ctx, cancel := context.WithCancel(context.Background())
	return &libraryAnalysisManager{
		ctx:          ctx,
		cancel:       cancel,
		sem:          make(chan struct{}, 1),
		inUseTimeout: defaultLibraryAnalyzeInUseWindow,
		jobs:         make(map[string]*libraryAnalyzeJob),
	}
}

func (m *libraryAnalysisManager) setInUseTimeout(d time.Duration) {
	m.mu.Lock()
	m.inUseTimeout = d
	m.mu.Unlock()
}

func (m *libraryAnalysisManager) inUseWaitTimeout() time.Duration {
	m.mu.Lock()
	d := m.inUseTimeout
	m.mu.Unlock()
	if d <= 0 {
		return defaultLibraryAnalyzeInUseWindow
	}
	return d
}

func (m *libraryAnalysisManager) close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
}

func (m *libraryAnalysisManager) create(path string) (*libraryAnalyzeJob, libraryAnalyzeStatus, bool) {
	j, st, err := m.createJob(path, false)
	return j, st, err == nil
}

func (m *libraryAnalysisManager) start(path string) (*libraryAnalyzeJob, libraryAnalyzeStatus, error) {
	return m.createJob(path, true)
}

func (m *libraryAnalysisManager) createJob(path string, trackWG bool) (*libraryAnalyzeJob, libraryAnalyzeStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, libraryAnalyzeStatus{}, errLibraryAnalysisClosed
	}
	if m.active >= maxLibraryAnalysisJobs {
		return nil, libraryAnalyzeStatus{}, errLibraryAnalysisQueueFull
	}
	id := providers.RandomID()
	jobCtx, jobCancel := context.WithCancel(m.ctx)
	j := &libraryAnalyzeJob{ctx: jobCtx, cancel: jobCancel, status: libraryAnalyzeStatus{ID: id, Path: path, State: "queued", Reason: "queue"}}
	m.jobs[id] = j
	m.order = append(m.order, id)
	m.active++
	if trackWG {
		m.wg.Add(1)
	}
	return j, j.status, nil
}

func (m *libraryAnalysisManager) finish(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job := m.jobs[id]; job != nil && job.cancel != nil {
		job.cancel()
	}
	if m.active > 0 {
		m.active--
	}
	finished := 0
	for _, jobID := range m.order {
		if job := m.jobs[jobID]; job != nil {
			job.mu.Lock()
			state := job.status.State
			job.mu.Unlock()
			if state == "done" || state == "done-with-errors" || state == "error" || state == "canceled" {
				finished++
			}
		}
	}
	for finished > maxLibraryAnalysisHistory && len(m.order) > 0 {
		id := m.order[0]
		m.order = m.order[1:]
		job := m.jobs[id]
		if job == nil {
			continue
		}
		job.mu.Lock()
		terminal := job.status.State == "done" || job.status.State == "done-with-errors" || job.status.State == "error" || job.status.State == "canceled"
		job.mu.Unlock()
		if terminal {
			delete(m.jobs, id)
			finished--
		} else {
			m.order = append(m.order, id)
		}
	}
}

func (m *libraryAnalysisManager) get(id string) (libraryAnalyzeStatus, bool) {
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return libraryAnalyzeStatus{}, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.status
	st.Errors = append([]string(nil), st.Errors...)
	st.ErrorItems = append([]libraryAnalyzeError(nil), st.ErrorItems...)
	return st, true
}

func (m *libraryAnalysisManager) update(j *libraryAnalyzeJob, fn func(*libraryAnalyzeStatus)) {
	j.mu.Lock()
	fn(&j.status)
	j.mu.Unlock()
}

func (s *Server) handleLibraryAnalyze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	if PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		fail(w, http.StatusConflict, errPerfModeBlocked)
		return
	}
	var req libraryAnalyzeRequest
	if !input(w, r, &req) {
		return
	}
	req.Path = strings.TrimSpace(req.Path)
	if req.Mount.value != nil {
		for _, d := range s.dropDrives() {
			if pathWithin(d.Path, req.Path) && len(d.Path) > len(req.mountRoot) {
				req.mountRoot = d.Path
			}
		}
		if _, err := s.guardMount(r.Context(), req.mountRoot, req.Mount.value); err != nil {
			refuseChangedDrive(w)
			return
		}
	}
	// A playlist of only blanks is a mistake: trimmed to "" it would read as no playlist and analyze the
	// whole path as a folder. (An empty string is the same as leaving the field out.)
	if req.Playlist != "" && strings.TrimSpace(req.Playlist) == "" {
		fail(w, http.StatusBadRequest, errors.New("playlist is blank: send the playlist's title, or playlist_id, or leave playlist out for a folder job"))
		return
	}
	req.Playlist = strings.TrimSpace(req.Playlist)
	if req.PlaylistPath != nil {
		if len(req.PlaylistPath) == 0 || req.Playlist != "" || req.PlaylistID != nil {
			fail(w, http.StatusBadRequest, errors.New("send one nonempty playlist path without another selector"))
			return
		}
		for _, part := range req.PlaylistPath {
			if strings.TrimSpace(part) == "" {
				fail(w, http.StatusBadRequest, errors.New("empty playlist path component"))
				return
			}
		}
	}
	if req.Playlist != "" && req.PlaylistID != nil {
		fail(w, http.StatusBadRequest, errors.New("send playlist (a title) or playlist_id, not both"))
		return
	}
	if req.PlaylistID != nil && *req.PlaylistID <= 0 {
		fail(w, http.StatusBadRequest, errors.New("playlist_id must be a positive Engine playlist id"))
		return
	}
	req.Force = false
	if req.TrackID != "" {
		id, err := strconv.ParseInt(req.TrackID, 10, 64)
		if err != nil || id&(1<<engineIDBits-1) == 0 || id < 0 || req.PlaylistPath == nil {
			fail(w, http.StatusBadRequest, errors.New("track_id needs playlist_path and Engine's id of one of its tracks"))
			return
		}
		if !s.analyzePlaylistOn() {
			fail(w, http.StatusConflict, errEngineAnalyzeHidden)
			return
		}
		if !s.engineAnalyzeAvailable() {
			fail(w, http.StatusConflict, errEngineAnalyzeOff)
			return
		}
		req.trackID = id
	} else if s.jobs != nil && libraryJobNeedsBeatGridX && !s.jobs.beatGridXSelected() {
		fail(w, http.StatusConflict, errEngineSelected)
		return
	}
	if req.Path == "" {
		fail(w, http.StatusBadRequest, errors.New("path is required"))
		return
	}
	if !filepath.IsAbs(req.Path) {
		fail(w, http.StatusBadRequest, errors.New("path must be absolute"))
		return
	}
	s.observeBatchDecks(r)
	if req.trackID == 0 {
		s.startBatchReplay()
	}
	j, st, startErr := s.libraryAnalysis.start(filepath.Clean(req.Path))
	if startErr != nil {
		code := http.StatusTooManyRequests
		if errors.Is(startErr, errLibraryAnalysisClosed) {
			code = http.StatusServiceUnavailable
		}
		fail(w, code, startErr)
		return
	}
	go func() {
		defer s.libraryAnalysis.wg.Done()
		defer s.libraryAnalysis.finish(st.ID)
		jobCtx := j.ctx
		if jobCtx == nil {
			jobCtx = s.libraryAnalysis.ctx
		}
		select {
		case s.libraryAnalysis.sem <- struct{}{}:
			defer func() { <-s.libraryAnalysis.sem }()
		case <-jobCtx.Done():
			s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Error = "canceled", "server is stopping" })
			return
		}
		if req.trackID != 0 {
			s.runEngineAnalysis(j, req)
			return
		}
		run := func(t *resourceguard.Throttle) error {
			s.runLibraryAnalysis(j, req, t)
			return nil
		}
		if s.jobs != nil && s.jobs.p.Guard != nil {
			if err := s.jobs.p.Guard.Run(jobCtx, run); err != nil {
				s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Error = "canceled", err.Error() })
			}
		} else if err := run(nil); err != nil {
			s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Error = "error", err.Error() })
		}
	}()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(st)
}

func (s *Server) handleLibraryAnalyzeStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		fail(w, http.StatusMethodNotAllowed, errors.New("GET required"))
		return
	}
	st, ok := s.libraryAnalysis.get(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.observeBatchDecks(r)
	respond(w, st)
}

func (s *Server) runLibraryAnalysis(j *libraryAnalyzeJob, req libraryAnalyzeRequest, ticker analyzer.Ticker) {
	m := s.libraryAnalysis
	jobCtx := j.ctx
	if jobCtx == nil {
		jobCtx = m.ctx
	}
	m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason = "running", "checking" })
	lib, closeLib, resolveErr := s.jobsLibraryAnalyzer(req.Path)
	if resolveErr != nil {
		m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason, st.Error = "error", "drive", resolveErr.Error() })
		return
	}
	defer closeLib()
	// This job can spend time waiting for a slot before it even opens
	// the library. Keep its original mount check for each track commit.
	if req.Mount.value != nil {
		var err error
		jobCtx, err = s.guardMount(jobCtx, req.mountRoot, req.Mount.value)
		if err != nil || !pathWithin(req.mountRoot, lib.Root()) {
			m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Error = "error", errDriveChanged.Error() })
			return
		}
	}
	// The analyzer is chosen once per job, from the one setting the deck and the console share.
	// Engine keeps the analyzer EngineX has always used here; BeatGridX takes the grid and BPM
	// from the single-pass import path and keeps the key, waveform and peaks.
	useBGX := s.jobs != nil && s.jobs.beatGridXSelected()
	m.update(j, func(st *libraryAnalyzeStatus) { st.Analyzer = analyzerName(useBGX) })
	throttle, _ := ticker.(*resourceguard.Throttle)
	prepare := func(path string, opts analyzer.Options) (*analyzer.PreparedAnalysis, error) {
		if pl, ok := lib.(preparingAnalyzer); ok && useBGX {
			return pl.PrepareExistingWith(jobCtx, path, opts, func(p string) (*analyzer.Result, error) {
				_, res, err := s.jobs.analyzeLocalFile(p, throttle, true)
				return res, err
			})
		}
		return lib.PrepareExisting(jobCtx, path, opts)
	}
	var paths []string
	var memberIDs []int64
	if req.isPlaylist() {
		pl, ok := lib.(playlistAnalyzer)
		if !ok {
			m.update(j, func(st *libraryAnalyzeStatus) {
				st.State, st.Error = "error", "playlist analysis is not available for this library"
			})
			return
		}
		var tracks []analyzer.PlaylistTrack
		var err error
		if req.PlaylistPath != nil {
			tracks, err = pl.PlaylistTracksByPath(m.ctx, req.PlaylistPath)
		} else if req.PlaylistID != nil {
			tracks, err = pl.PlaylistTracksByID(m.ctx, *req.PlaylistID)
		} else {
			tracks, err = pl.PlaylistTracks(m.ctx, req.Playlist)
		}
		if err != nil {
			m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason, st.Error = "error", "playlist", err.Error() })
			return
		}
		unreachable, kept := 0, 0
		for _, t := range tracks {
			if t.Analyzed {
				kept++
				continue
			}
			if t.File == "" || !localPlaylistFile(t.File) {
				unreachable++
				continue
			}
			paths = append(paths, t.File)
			memberIDs = append(memberIDs, t.ID)
		}
		m.update(j, func(st *libraryAnalyzeStatus) {
			st.Unreachable = unreachable
			st.Skipped += kept
			if unreachable > 0 {
				st.Note = fmt.Sprintf("%d streaming or unreachable track(s) skipped: they are analyzed when loaded on the deck", unreachable)
			}
		})
	} else {
		var err error
		paths, err = analysisPaths(req.Path, lib.Root())
		if err != nil {
			m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason, st.Error = "error", "folder", err.Error() })
			return
		}
	}
	m.update(j, func(st *libraryAnalyzeStatus) { st.Reason, st.Total = "", len(paths) })
tracks:
	for i, path := range paths {
		if err := jobCtx.Err(); err != nil {
			m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Error = "canceled", "server is stopping" })
			return
		}
		if s.batchLoading() {
			m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason = "waiting", "deck" })
		}
		if err := s.yieldBatch(jobCtx); err != nil {
			m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Error = "canceled", "server is stopping" })
			return
		}
		m.update(j, func(st *libraryAnalyzeStatus) {
			st.State, st.Reason = "running", ""
			st.Current, st.Progress = path, float64(i)/float64(len(paths))
		})
		if s.batchPlaying(path) {
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.Playing++ })
			continue
		}
		analyzed, stateErr := lib.ExistingTrackAnalyzed(jobCtx, path)
		if stateErr != nil {
			s.recordLibraryAnalysisError(j, path, stateErr)
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++ })
			continue
		}
		if analyzed {
			if _, durable := lib.(*analyzer.Library); durable {
				s.dropBatchKey(batchKey(path))
			}
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.Skipped++ })
			continue
		}
		opts := analyzer.Options{Ticker: ticker}
		if req.isPlaylist() {
			opts.PlaylistTrackID = memberIDs[i]
		}
		real, durable := lib.(*analyzer.Library)
		if durable && s.reuseBatch(j, real, path, useBGX, opts.PlaylistTrackID) {
			continue
		}
		if !s.waitForEject(jobCtx, path) {
			m.update(j, func(st *libraryAnalyzeStatus) {
				st.Current, st.State, st.Reason, st.Error = "", "canceled", "drive", "the drive was ejected"
			})
			return
		}
		// A decoder can tick on every short read. Check the load slot every
		// time, but pace playback by elapsed work, never by read count.
		var nextActivity time.Time
		throttle.SetHold(func(ctx context.Context) error {
			if s.analyzerDeckLoads.Load() == 0 && time.Now().Before(nextActivity) {
				return ctx.Err()
			}
			if err := s.yieldBatch(ctx); err != nil {
				return err
			}
			if s.batchPlaying(path) {
				return errBatchPlaying
			}
			if s.onEjectingDrive(path) {
				return errBatchEject
			}
			nextActivity = time.Now().Add(8 * time.Millisecond)
			return nil
		})
		prepared, prepareErr := prepare(path, opts)
		for errors.Is(prepareErr, errBatchEject) { // the file is closed; the song is read again when the drive stays
			if !s.waitForEject(jobCtx, path) {
				m.update(j, func(st *libraryAnalyzeStatus) {
					st.Current, st.State, st.Reason, st.Error = "", "canceled", "drive", "the drive was ejected"
				})
				return
			}
			prepared, prepareErr = prepare(path, opts)
		}
		if errors.Is(prepareErr, errBatchPlaying) || s.batchPlaying(path) {
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.Playing++ })
			continue
		}
		if errors.Is(prepareErr, errNoGrid) {
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.LeftForPlayer++ })
			continue
		}
		if prepareErr != nil {
			s.recordLibraryAnalysisError(j, path, prepareErr)
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++ })
			continue
		}
		var result *analyzer.Result
		var skipped bool
		failed, leftForPlayer := false, false
		reprepared := false
		var waitStart time.Time
		waitLimit := m.inUseWaitTimeout()
		for delay := 100 * time.Millisecond; ; {
			if err := jobCtx.Err(); err != nil {
				m.update(j, func(st *libraryAnalyzeStatus) { st.Current, st.State, st.Error = "", "canceled", "server is stopping" })
				return
			}
			if err := s.yieldBatch(jobCtx); err != nil {
				continue
			}
			if s.batchPlaying(path) {
				m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.Playing++ })
				continue tracks
			}
			_, res, wasSkipped, analyzeErr := lib.CommitExisting(jobCtx, prepared, opts)
			if errors.Is(analyzeErr, errDriveChanged) {
				m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Error = "error", errDriveChanged.Error() })
				return
			}
			if analyzeErr == nil {
				result = res
				skipped = wasSkipped
				break
			}
			if errors.Is(analyzeErr, analyzer.ErrAnalysisNotPrepared) && !opts.Force && !reprepared {
				prepared, analyzeErr = prepare(path, opts)
				if errors.Is(analyzeErr, errNoGrid) {
					leftForPlayer = true
					break
				}
				if analyzeErr != nil {
					s.recordLibraryAnalysisError(j, path, analyzeErr)
					failed = true
					break
				}
				reprepared = true
				continue
			}
			if !errors.Is(analyzeErr, enginedb.ErrLibraryBusy) && !errors.Is(analyzeErr, enginedb.ErrLibraryInUse) {
				s.recordLibraryAnalysisError(j, path, analyzeErr)
				failed = true
				break
			}
			if durable {
				s.stageBatch(j, real, prepared, path, useBGX)
				continue tracks
			}
			if waitStart.IsZero() {
				waitStart = time.Now()
			}
			remaining := waitLimit - time.Since(waitStart)
			if remaining <= 0 {
				msg := analyzeErr.Error()
				if errors.Is(analyzeErr, enginedb.ErrLibraryInUse) {
					msg = "Engine still has this drive's library open"
				}
				m.update(j, func(st *libraryAnalyzeStatus) { st.Current, st.State, st.Error = "", "error", msg })
				return
			}
			sleep := delay
			if sleep > remaining {
				sleep = remaining
			}
			m.update(j, func(st *libraryAnalyzeStatus) {
				st.State, st.Reason = "waiting", "busy"
				if errors.Is(analyzeErr, enginedb.ErrLibraryInUse) {
					st.Reason = "open"
				}
			})
			if err := waitLibraryAnalysis(m.ctx, sleep); err != nil {
				m.update(j, func(st *libraryAnalyzeStatus) { st.Current, st.State, st.Error = "", "canceled", "server is stopping" })
				return
			}
			if delay < 2*time.Second {
				delay *= 2
			}
		}
		if leftForPlayer {
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.LeftForPlayer++ })
		} else if failed {
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++ })
		} else if skipped || result == nil {
			m.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.Skipped++ })
		} else {
			m.update(j, func(st *libraryAnalyzeStatus) { st.Analyzed++; st.Completed++ })
		}
		m.update(j, func(st *libraryAnalyzeStatus) {
			st.Progress = float64(st.Completed) / float64(max(1, st.Total))
			st.State, st.Reason = "running", ""
		})
	}
	m.update(j, func(st *libraryAnalyzeStatus) {
		st.Current = ""
		st.Progress = 1
		if len(st.Errors) > 0 {
			st.State = "done-with-errors"
		} else {
			st.State = "done"
		}
	})
}

func localPlaylistFile(path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// deckLoadPoll is how often a paused library job looks whether the deck loads are done.
var deckLoadPoll = 50 * time.Millisecond

func waitLibraryAnalysis(ctx context.Context, delay time.Duration) error {
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *Server) jobsLibraryAnalyzer(path string) (existingLibraryAnalyzer, func(), error) {
	abs, err := filepath.EvalSymlinks(path)
	if err == nil {
		abs, err = filepath.Abs(abs)
	}
	if err != nil {
		return nil, func() {}, err
	}
	type mountedDrive struct {
		d    drive
		root string
	}
	var candidates []mountedDrive
	for _, d := range s.drives() {
		root, rootErr := filepath.EvalSymlinks(d.root)
		if rootErr == nil && pathWithin(root, abs) {
			candidates = append(candidates, mountedDrive{d: d, root: root})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return len(candidates[i].root) > len(candidates[j].root) })
	for _, candidate := range candidates {
		d := candidate.d
		lib, openErr := analyzer.OpenBatchLibrary(d.db)
		if openErr != nil {
			return nil, func() {}, openErr
		}
		return lib, func() { _ = lib.Close() }, nil
	}
	if s.jobs == nil || s.jobs.p.Library == nil {
		return nil, func() {}, errors.New("library analysis is not configured")
	}
	lib, ok := s.jobs.p.Library.(existingLibraryAnalyzer)
	if !ok || !pathWithin(lib.Root(), abs) {
		return nil, func() {}, errors.New("library analysis is not configured")
	}
	return lib, func() {}, nil
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (s *Server) recordLibraryAnalysisError(j *libraryAnalyzeJob, path string, err error) {
	s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) {
		if len(st.Errors) < 32 {
			st.Errors = append(st.Errors, fmt.Sprintf("%s: %v", path, err))
			st.ErrorItems = append(st.ErrorItems, libraryAnalyzeError{Path: path, Message: err.Error()})
		}
	})
}

func analysisPaths(path, root string) ([]string, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("path must be absolute")
	}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, errors.New("path must be inside the Engine library volume")
	}
	firstSeg := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
	if strings.EqualFold(firstSeg, "Engine Library") {
		return nil, errors.New("path must not be inside Engine Library")
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() {
		if !analyzer.IsAudioExt(p) {
			return nil, fmt.Errorf("%w: %s is not an audio file EngineX can analyze (%s; the extension may be in any letter case)", analyzer.ErrUnsupportedAudio, filepath.Base(p), analyzer.AudioFormatsText)
		}
		return []string{p}, nil
	}
	if !info.IsDir() {
		return nil, errors.New("path must be a regular audio file or folder")
	}
	var paths []string
	visited := 0
	err = filepath.WalkDir(p, func(current string, d os.DirEntry, walkErr error) error {
		visited++
		if visited > maxAnalysisVisited {
			return errors.New("folder contains more than 10000 entries")
		}
		if walkErr != nil || d == nil {
			return nil
		}
		rel, relErr := filepath.Rel(p, current)
		if relErr != nil {
			return nil
		}
		depth := 0
		if rel != "." {
			depth = strings.Count(rel, string(filepath.Separator)) + 1
		}
		if depth > maxAnalysisWalkDepth {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.EqualFold(d.Name(), "Engine Library") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		// Every format Engine plays that the analyzer decodes, whatever the extension's letter case.
		if analyzer.IsAudioExt(current) {
			paths = append(paths, current)
		}
		return nil
	})
	return paths, err
}
