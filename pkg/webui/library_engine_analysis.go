package webui

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// Analyze Playlist on the player: Engine analyzes the tracks itself, with the analyzer chosen in
// Settings > Library, and stores the result in the drive's library, exactly as when a deck loads
// them. This job only names the tracks, one at a time, and only while no deck plays or loads and
// nobody touches the browser. It never writes a library.
//
// The UI hook owns the socket (tools/ui-mod/library_analyze.h). No socket: this Engine build cannot
// be asked, and the button is not offered.
const libraryAnalyzeSockPath = "/run/enginex/library-analyze.sock"

var (
	errEngineAnalyzeHidden = errors.New("Analyze Playlist is off in Settings > Library")
	errEngineAnalyzeOff    = errors.New("this player cannot analyze a playlist in the background; it analyzes each track when it is loaded")
	errEngineAnalyzeList   = errors.New("the selected list is not in this drive's library")
)

// engineTrackLibrary is what the job reads: the playlist, and whether Engine has stored a track's analysis.
type engineTrackLibrary interface {
	playlistAnalyzer
	TrackAnalysisState(ctx context.Context, id int64) (analyzed bool, seconds int, err error)
}

func (s *Server) engineAnalyzeAvailable() bool {
	st, err := os.Lstat(s.engineAnalyzeSock())
	return err == nil && st.Mode()&os.ModeSocket != 0
}

// analyzePlaylistOn is Settings > Library > Analyze Playlist, off unless the DJ switched it on.
func (s *Server) analyzePlaylistOn() bool {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	return s.loadUI().AnalyzePlaylist
}

func (s *Server) engineAnalyzeSock() string {
	if s.libraryAnalysis.engineSock != "" {
		return s.libraryAnalysis.engineSock
	}
	return libraryAnalyzeSockPath
}

func sendEngineAnalyze(sock string, id int64) error {
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err = conn.Write(strconv.AppendInt(nil, id, 10))
	return err
}

// Engine's universal track id: the drive's place in Engine's list of libraries << 48 | Track.id.
const engineIDBits = 48

// engineTracks lists the members of the selected playlist that Engine would analyze at their next
// load: files on this drive without an analysis. Rekordbox rows, locked grids and streaming rows are
// left out (protectedTrackSQL).
func engineTracks(ctx context.Context, lib playlistAnalyzer, path []string) (todo []analyzer.PlaylistTrack, all []analyzer.PlaylistTrack, err error) {
	all, err = lib.PlaylistTracksByPath(ctx, path)
	for _, t := range all {
		if !t.Analyzed && t.File != "" {
			todo = append(todo, t)
		}
	}
	return todo, all, err
}

// handleLibraryAnalyzeCount says how many tracks of the selected playlist the button would analyze.
// The player asks once a playlist has been selected for a moment, and shows no button for 0.
func (s *Server) handleLibraryAnalyzeCount(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query()["list"]
	device := r.URL.Query().Get("path")
	if !filepath.IsAbs(device) || len(path) == 0 {
		fail(w, http.StatusBadRequest, errors.New("path and list are required"))
		return
	}
	n := 0
	if s.analyzePlaylistOn() && s.engineAnalyzeAvailable() && !PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		lib, closeLib, err := s.jobsLibraryAnalyzer(filepath.Clean(device))
		if err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
		defer closeLib()
		if pl, ok := lib.(engineTrackLibrary); ok {
			todo, _, err := engineTracks(r.Context(), pl, path)
			if err != nil {
				fail(w, http.StatusNotFound, err)
				return
			}
			n = len(todo)
		}
	}
	respond(w, map[string]int{"tracks": n})
}

// engineTrackLimit bounds the wait for one track. A player needs about a tenth of the track's length;
// a track Engine cannot read, or one that was loaded on a deck meanwhile, never gets a stored analysis
// from the queue.
func engineTrackLimit(seconds int) time.Duration {
	return 30*time.Second + time.Duration(max(seconds, 0))*time.Second/4
}

func (s *Server) runEngineAnalysis(j *libraryAnalyzeJob, req libraryAnalyzeRequest) {
	m := s.libraryAnalysis
	ctx := j.ctx
	end := func(state, reason string, err error) {
		m.update(j, func(st *libraryAnalyzeStatus) {
			st.State, st.Reason, st.Current = state, reason, ""
			if err != nil {
				st.Error = err.Error()
			}
		})
	}
	canceled := func() { end("canceled", "", errors.New("server is stopping")) }
	m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason = "running", "checking" })
	any, closeLib, err := s.jobsLibraryAnalyzer(req.Path)
	if err != nil {
		end("error", "drive", err)
		return
	}
	defer closeLib()
	lib, ok := any.(engineTrackLibrary)
	if !ok {
		end("error", "drive", errEngineAnalyzeOff)
		return
	}
	todo, all, err := engineTracks(ctx, lib, req.PlaylistPath)
	if err != nil {
		end("error", "playlist", err)
		return
	}
	// The row on screen tells the drive's place in Engine's list. It must be a row of this playlist:
	// anything else would name a track of another drive.
	low := req.trackID & (1<<engineIDBits - 1)
	base, member := req.trackID-low, false
	for _, t := range all {
		member = member || t.ID == low && t.EnginePath != ""
	}
	if !member {
		end("error", "playlist", errEngineAnalyzeList)
		return
	}
	m.update(j, func(st *libraryAnalyzeStatus) {
		st.Total, st.Analyzer = len(todo), analyzerName(s.jobs != nil && s.jobs.beatGridXSelected())
		for _, t := range all {
			if t.File == "" {
				st.Unreachable++
			}
		}
		st.Skipped = len(all) - len(todo) - st.Unreachable
	})
	for i, t := range todo {
		if err := s.engineIdle(ctx, j); err != nil {
			canceled()
			return
		}
		if !s.analyzePlaylistOn() {
			end("canceled", "", errEngineAnalyzeHidden)
			return
		}
		done, seconds, err := lib.TrackAnalysisState(ctx, t.ID)
		if err != nil {
			end("error", "drive", err)
			return
		}
		m.update(j, func(st *libraryAnalyzeStatus) {
			st.State, st.Reason, st.Current, st.Progress = "running", "", t.File, float64(i)/float64(len(todo))
		})
		if !done {
			if err := sendEngineAnalyze(s.engineAnalyzeSock(), base|t.ID); err != nil {
				end("error", "engine", errEngineAnalyzeOff)
				return
			}
			for limit := time.Now().Add(engineTrackLimit(seconds)); !done && time.Now().Before(limit); {
				if err := waitLibraryAnalysis(ctx, m.enginePollEvery()); err != nil {
					canceled()
					return
				}
				if done, _, err = lib.TrackAnalysisState(ctx, t.ID); err != nil {
					end("error", "drive", err) // the drive was ejected
					return
				}
			}
		}
		m.update(j, func(st *libraryAnalyzeStatus) {
			st.Completed++
			if done {
				st.Analyzed++
			} else {
				st.LeftForPlayer++
			}
		})
	}
	m.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason, st.Current, st.Progress = "done", "", "", 1 })
}

func (m *libraryAnalysisManager) enginePollEvery() time.Duration {
	if m.enginePoll > 0 {
		return m.enginePoll
	}
	return time.Second
}

// engineIdle waits until no deck plays or loads and nobody has touched the browser for two seconds.
func (s *Server) engineIdle(ctx context.Context, j *libraryAnalyzeJob) error {
	for {
		playing, loading := s.deckBusy("")
		reason := ""
		switch {
		case loading:
			reason = "deck"
		case playing:
			reason = "playing"
		case !s.uiBusy():
			return ctx.Err()
		}
		if reason != "" {
			s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.State, st.Reason = "waiting", reason })
		}
		if err := waitLibraryAnalysis(ctx, 250*time.Millisecond); err != nil {
			return err
		}
	}
}
