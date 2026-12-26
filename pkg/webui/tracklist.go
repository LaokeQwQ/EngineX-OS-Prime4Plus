package webui

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/stagelinq"
	"github.com/Cd1s/EngineX-OS/pkg/tracklist"
)

type tracklistRuntime struct {
	mgr       *tracklist.Manager
	stageLinQ *stagelinq.Monitor
	mu        sync.Mutex
	stopObs   context.CancelFunc
	obsDone   chan struct{}
}

var (
	tracklistRuntimes sync.Map // map[*Server]*tracklistRuntime
	tracklistInitMu   sync.Mutex
)

// opensDiscoveryPort: only a real unit listens for mixers. A variable for the test of it.
var opensDiscoveryPort = isDeckStateDir

func boolPtr(v bool) *bool { return &v }

func (s *Server) hasInternalMixer() bool {
	return boardCapabilities(imagePrefix(deviceCompatible())).Mixer
}

func (s *Server) tracklistState() *tracklistRuntime {
	if v, ok := tracklistRuntimes.Load(s); ok {
		return v.(*tracklistRuntime)
	}
	tracklistInitMu.Lock()
	defer tracklistInitMu.Unlock()
	if v, ok := tracklistRuntimes.Load(s); ok {
		return v.(*tracklistRuntime)
	}
	rt := &tracklistRuntime{
		mgr:       tracklist.NewManager(tracklist.Config{StateDir: s.cfg.StateDir}),
		stageLinQ: stagelinq.NewMonitor(),
	}
	tracklistRuntimes.Store(s, rt)
	return rt
}

// startStandaloneObserver follows a set on a player without a mixer. Only while one runs does it also connect to an
// X1800 / X1850: Engine has its own connection to the mixer for Engine Connect, and opening the Web Console used to
// add ours beside it for good (#583).
func (s *Server) startStandaloneObserver(rt *tracklistRuntime) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.stopObs != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	rt.stopObs = cancel
	rt.obsDone = done
	var both sync.WaitGroup // stopStandaloneObserver waits for the two of them
	both.Go(func() { s.tracklistObserverLoop(ctx) })
	if opensDiscoveryPort(s.cfg.StateDir) {
		both.Go(func() { _ = rt.stageLinQ.ListenAndServe(ctx, "") })
	}
	go func() { both.Wait(); close(done) }()
}

func (s *Server) stopStandaloneObserver(rt *tracklistRuntime) {
	rt.mu.Lock()
	cancel := rt.stopObs
	done := rt.obsDone
	rt.stopObs = nil
	rt.obsDone = nil
	rt.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (s *Server) closeTracklist() {
	if v, ok := tracklistRuntimes.LoadAndDelete(s); ok {
		rt := v.(*tracklistRuntime)
		s.stopStandaloneObserver(rt)
	}
}

// TracklistManager exposes the server's tracklist.Manager for diagnostics and tests.
func (s *Server) TracklistManager() *tracklist.Manager {
	return s.tracklistState().mgr
}

// StageLinQMonitor exposes the server's external StageLinQ mixer monitor.
func (s *Server) StageLinQMonitor() *stagelinq.Monitor {
	return s.tracklistState().stageLinQ
}

func (s *Server) tracklistObserverLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.closed:
			return
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.ObserveStandaloneTracklist(now)
		}
	}
}

func isStreamingRef(uri, path string) bool {
	for _, s := range []string{uri, path} {
		low := strings.ToLower(s)
		if strings.Contains(low, "/stream/") || strings.Contains(low, "tidal") ||
			strings.Contains(low, "deezer") || strings.Contains(low, "soundcloud") ||
			strings.Contains(low, "netease") || strings.Contains(low, "spotify") ||
			strings.Contains(low, "beatport") {
			return true
		}
	}
	return false
}

func localAndPeerPlayerNums(role string) (localPlayer, peerPlayer int) {
	switch role {
	case "24", "2", "34":
		return 2, 1
	default:
		return 1, 2
	}
}

// ObserveStandaloneTracklist evaluates this standalone player's own physical decks
// and its linked partner's physical decks (excluding shadow copies), applying
// StageLinQ X1800/X1850, Engine Connect ExternalMixerVolume, Pioneer DJM On-Air,
// or sustained play-duration fallback (#199).
func (s *Server) ObserveStandaloneTracklist(now time.Time) {
	rt := s.tracklistState()
	if _, active := rt.mgr.Active(); !active {
		return
	}

	s.uiMu.Lock()
	role := s.loadUI().FourDeckRole
	s.uiMu.Unlock()
	localP, peerP := localAndPeerPlayerNums(role)

	// Snapshot Pioneer DJM On-Air states if fresh (< 8s)
	djmOnAir := map[int]bool{}
	djmKnown := false
	for _, dev := range s.mergedDevices() {
		if !dev.LastSeen.IsZero() && now.Sub(dev.LastSeen) < 8*time.Second && dev.Number >= 1 && dev.Number <= 4 {
			if dev.PacketType != 0 {
				djmOnAir[int(dev.Number)] = dev.OnAir
				// Mark DJM known only when at least one device explicitly carries OnAir or a DJM mixer is on the link
				if dev.OnAir || strings.Contains(strings.ToUpper(dev.Name), "DJM") {
					djmKnown = true
				}
			}
		}
	}

	s.shadow.mu.Lock()
	ownDecks := make([]deckState, len(s.shadow.own))
	copy(ownDecks, s.shadow.own)
	var remoteDecks []deckState
	for _, pd := range s.shadow.peerDecks {
		if !now.IsZero() && !pd.at.IsZero() && now.Sub(pd.at) > 15*time.Second {
			continue
		}
		remoteDecks = append(remoteDecks, pd.deckState)
	}
	s.shadow.mu.Unlock()

	buildCand := func(playerNum int, d deckState) (tracklist.DeckCandidate, bool) {
		// Exclude held CUE previews and unloaded/untitled decks.
		title := strings.TrimSpace(d.Title)
		if title == "" {
			title = strings.TrimSpace(d.Name)
		}
		artist := strings.TrimSpace(d.Artist)
		realPlay := d.Playing && !d.Cue && !d.Loading && !d.Stale
		ch := d.Deck
		if ch < 1 || ch > 4 {
			ch = 1
		}
		bpm := d.CurrentBPM
		if bpm <= 0 {
			bpm = d.BPM
		}
		label := fmt.Sprintf("Player %d · Deck %d", playerNum, d.Deck)

		onAir, mixerKnown := rt.stageLinQ.ChannelOnAir(ch, now)
		if !mixerKnown && d.ExtVol != nil {
			mixerKnown = true
			onAir = *d.ExtVol > stagelinq.FaderAudibleThreshold
		}
		if !mixerKnown && djmKnown {
			if v, ok := djmOnAir[ch]; ok {
				mixerKnown = true
				onAir = v
			}
		}
		return tracklist.DeckCandidate{
			Player:      playerNum,
			Deck:        d.Deck,
			Channel:     ch,
			SourceLabel: label,
			Artist:      artist,
			Title:       title,
			BPM:         bpm,
			Key:         d.KeyName,
			Playing:     realPlay,
			OnAir:       onAir,
			MixerKnown:  mixerKnown,
			Streaming:   isStreamingRef(d.Net, d.Path),
		}, true
	}

	var cands []tracklist.DeckCandidate
	for _, d := range ownDecks {
		if c, ok := buildCand(localP, d); ok {
			cands = append(cands, c)
		}
	}
	for _, d := range remoteDecks {
		if c, ok := buildCand(peerP, d); ok {
			cands = append(cands, c)
		}
	}

	added, sess, changed := rt.mgr.ObserveCandidates(now, cands)
	if changed {
		last := added[len(added)-1]
		_ = s.broadcaster().UpdateMetadata(last.Artist, last.Title)
		go s.pushTracklistToPeers(tracklist.PeerSyncMessage{Action: "sync", Session: sess})
	}
}

func lanPeerRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func peerBaseURL(peerKey string) string {
	if strings.HasPrefix(peerKey, "http://") || strings.HasPrefix(peerKey, "https://") {
		return strings.TrimRight(peerKey, "/")
	}
	if _, _, err := net.SplitHostPort(peerKey); err == nil {
		return "http://" + peerKey
	}
	return "http://" + net.JoinHostPort(peerKey, "8080")
}

func (s *Server) pushTracklistToPeers(msg tracklist.PeerSyncMessage) {
	now := time.Now()
	s.shadow.mu.Lock()
	var targets []string
	for addr, seen := range s.shadow.peers {
		if now.Sub(seen) < 30*time.Second {
			targets = append(targets, peerBaseURL(addr))
		}
	}
	s.shadow.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	client := s.cfg.HTTP
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	for _, base := range targets {
		req, err := http.NewRequest("POST", base+"/peer/tracklist", bytes.NewReader(raw))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}
	}
}

func (s *Server) peerTracklistHandler(w http.ResponseWriter, r *http.Request) {
	if !lanPeerRequest(r) {
		fail(w, http.StatusForbidden, errors.New("LAN peers only"))
		return
	}
	rt := s.tracklistState()
	if r.Method == http.MethodGet {
		sess, _ := rt.mgr.Latest()
		respond(w, tracklist.PeerSyncMessage{Action: "sync", Session: sess})
		return
	}
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	var msg tracklist.PeerSyncMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&msg); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid peer tracklist payload"))
		return
	}
	merged := rt.mgr.ApplyPeerSync(msg)
	if !s.hasInternalMixer() {
		if merged.Active {
			s.startStandaloneObserver(rt)
		} else {
			s.stopStandaloneObserver(rt)
		}
	}
	if np := tracklist.NowPlayingLine(merged); np != "" {
		artist, title, ok := strings.Cut(np, " - ")
		if !ok {
			title, artist = np, ""
		}
		_ = s.broadcaster().UpdateMetadata(artist, title)
	}
	respond(w, map[string]any{"ok": true, "revision": merged.Revision})
}

func (s *Server) tracklistStatusPayload() map[string]any {
	rt := s.tracklistState()
	hasMixer := s.hasInternalMixer()
	mode := "tracklist_only"
	if hasMixer {
		mode = "stream_and_tracklist"
	}
	sess, hasSess := rt.mgr.Latest()
	activeSess, isActive := rt.mgr.Active()
	if isActive {
		sess, hasSess = activeSess, true
	}
	mx := rt.stageLinQ.Snapshot()
	s.uiMu.Lock()
	autoTL := s.loadUI().AutoTracklist
	s.uiMu.Unlock()

	var sessPtr *tracklist.Session
	nowPlaying := s.broadcaster().Status().CurrentTrack
	if hasSess {
		sessPtr = &sess
		if np := tracklist.NowPlayingLine(sess); np != "" {
			nowPlaying = np
		}
	}
	return map[string]any{
		"active":         isActive,
		"audioSupported": hasMixer,
		"mode":           mode,
		"autoTracklist":  autoTL,
		"minPlaySec":     int(rt.mgr.FallbackHold().Seconds()),
		"mixerConnected": mx.Connected,
		"mixerName":      mx.DeviceName,
		"nowPlaying":     nowPlaying,
		"session":        sessPtr,
		"sessions":       rt.mgr.Sessions(),
	}
}

func (s *Server) handleTracklist(w http.ResponseWriter, r *http.Request) {
	rt := s.tracklistState()
	if r.Method == http.MethodGet {
		respond(w, s.tracklistStatusPayload())
		return
	}
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}

	q := r.URL.Query()
	var (
		wantActive     *bool
		recorderActive *bool
		title          string
		minPlaySec     *int
		recordingPath  string // exact stock recorder WAV, when the recorder reports it
		recording      = strings.TrimSpace(q.Get("recording"))
	)
	if v := q.Get("active"); v != "" {
		if b, ok := parseBoolParam(v); ok {
			wantActive = &b
		}
	}
	if v := q.Get("recorderActive"); v != "" {
		if b, ok := parseBoolParam(v); ok {
			recorderActive = &b
		}
	}
	recordingPath = strings.TrimSpace(q.Get("audioFile"))
	if v := q.Get("minPlaySec"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			minPlaySec = &n
		}
	}
	if r.Body != nil {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
		if err != nil {
			fail(w, http.StatusBadRequest, errors.New("request body too large"))
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			var in struct {
				Active         *bool  `json:"active"`
				RecorderActive *bool  `json:"recorderActive"`
				Title          string `json:"title"`
				MinPlaySec     *int   `json:"minPlaySec"`
				AudioFile      string `json:"audioFile"`
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			if err := d.Decode(&in); err != nil {
				fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
				return
			}
			if in.Active != nil {
				wantActive = in.Active
			}
			if in.RecorderActive != nil {
				recorderActive = in.RecorderActive
			}
			if in.Title != "" {
				title = in.Title
			}
			if in.MinPlaySec != nil {
				minPlaySec = in.MinPlaySec
			}
			if v := strings.TrimSpace(in.AudioFile); v != "" {
				recordingPath = v
			}
		}
	}
	if minPlaySec != nil {
		if *minPlaySec < 1 || *minPlaySec > 300 {
			fail(w, http.StatusBadRequest, errors.New("minPlaySec must be between 1 and 300"))
			return
		}
		rt.mgr.SetFallbackHold(time.Duration(*minPlaySec) * time.Second)
	}

	// Stock Engine recorder trigger (all-in-one consoles when autoTracklist is enabled)
	if recorderActive != nil {
		s.uiMu.Lock()
		autoOn := s.loadUI().AutoTracklist
		s.uiMu.Unlock()
		// The set belongs to this unit's own WAV, so it never goes to linked players: their tracks are not in it.
		if *recorderActive {
			if autoOn {
				rt.mgr.StartRecording(recordingStart(recording, time.Now()), recording, title, cmp.Or(recordingPath, engineRecordingWAV(s.recordingRoot())))
			}
		} else if done, ok := rt.mgr.StopRecording(time.Now(), recording); ok {
			wavs := []string{recordingPath}
			if saved, _ := parseBoolParam(q.Get("saved")); recordingPath == "" && (saved || recording == "") {
				// The DJ's name for it, then the name Engine wrote it under. An Engine that went away (no recording named)
				// leaves the latter.
				if name := q.Get("name"); name != "" && filepath.Base(name) == name && done.AudioFile != "" {
					wavs = append(wavs, filepath.Join(filepath.Dir(done.AudioFile), strings.TrimSuffix(name, ".wav")+".wav"))
				}
				wavs = append(wavs, done.AudioFile)
			}
			s.writeMediaSessionSidecars(done, wavs...)
		}
	}

	if wantActive != nil {
		mode := "tracklist_only"
		if s.hasInternalMixer() {
			mode = "stream_and_tracklist"
		}
		if *wantActive {
			sess := rt.mgr.Start(time.Now(), title, mode, "")
			if !s.hasInternalMixer() {
				s.startStandaloneObserver(rt)
				s.ObserveStandaloneTracklist(time.Now())
			}
			go s.pushTracklistToPeers(tracklist.PeerSyncMessage{Action: "sync", Session: sess})
		} else {
			s.stopStandaloneObserver(rt)
			if done, ok := rt.mgr.Stop(time.Now()); ok {
				s.writeMediaSessionSidecars(done, "")
				go s.pushTracklistToPeers(tracklist.PeerSyncMessage{Action: "stop", Session: done})
			}
		}
	}
	respond(w, s.tracklistStatusPayload())
}

// recordingStart is 00:00 of the WAV: the pack names a recording by that time, in milliseconds.
func recordingStart(recording string, now time.Time) time.Time {
	ms, err := strconv.ParseInt(recording, 10, 64)
	if at := time.UnixMilli(ms); err == nil && at.Before(now) && now.Sub(at) < 48*time.Hour {
		return at
	}
	return now
}

// recordRecordingTrack puts a track of the running stock recording into its set. It opens the set again when
// stream-sync restarted in the middle of the recording.
func (s *Server) recordRecordingTrack(recording string, offsetSec float64, e tracklist.Entry) {
	s.uiMu.Lock()
	autoOn := s.loadUI().AutoTracklist
	s.uiMu.Unlock()
	if !autoOn {
		return
	}
	mgr := s.tracklistState().mgr
	mgr.StartRecording(recordingStart(recording, time.Now()), recording, "", engineRecordingWAV(s.recordingRoot()))
	mgr.RecordRecordingTrack(offsetSec, e)
}

// recordingRoot is where the stock recorder's drives are.
func (s *Server) recordingRoot() string {
	return cmp.Or(s.cfg.MediaRoot, stockRecordingRoot) // a normal deck boot passes no --media-root
}

// writeMediaSessionSidecars writes a finished stock-recorder set's sidecars next to the WAV of that set, the first of wavs
// that is one, and nowhere else (#199). wavs are the names the recorder itself gave: guessing by file times can pick
// another drive's unrelated WAV. The set stays in the console export either way. Live Stream sets write next to their own
// recording instead.
func (s *Server) writeMediaSessionSidecars(done tracklist.Session, wavs ...string) {
	if done.Mode != "recorder" || len(done.Entries) == 0 {
		return
	}
	for _, wav := range wavs {
		parts := recordingParts(s.recordingRoot(), wav, done.StartedAt)
		if len(parts) == 0 {
			continue
		}
		if saved, ok := s.tracklistState().mgr.SetAudioFile(done.ID, filepath.Base(parts[0].path)); ok {
			done = saved
		}
		for _, p := range parts {
			part, name := done.Part(p.from, p.to), filepath.Base(p.path)
			part.AudioFile = name
			_ = tracklist.WriteSidecars(part, filepath.Dir(p.path), strings.TrimSuffix(name, filepath.Ext(name)), name)
		}
		return
	}
}

// stockRecordingRoot is where the deck mounts drives; a variable so tests can move it.
var stockRecordingRoot = defaultMediaRoot

// stockRecordingPath accepts only an existing regular .wav file directly in
// <mediaRoot>/<drive>/Sessions/.
func stockRecordingPath(mediaRoot, p string) (string, bool) {
	if !inSessions(mediaRoot, p) {
		return "", false
	}
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 44 {
		return "", false
	}
	return p, true
}

func (s *Server) handleTracklistExport(w http.ResponseWriter, r *http.Request) {
	rt := s.tracklistState()
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	sess, ok := rt.mgr.SessionByID(id)
	if !ok {
		fail(w, http.StatusNotFound, errors.New("no set tracklist recorded yet"))
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "txt"
	}
	base := sess.ID
	if base == "" {
		base = "enginex-tracklist"
	}
	switch format {
	case "txt", "text":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", base+".txt"))
		_, _ = w.Write([]byte(tracklist.FormatText(sess)))
	case "cue":
		w.Header().Set("Content-Type", "application/x-cue; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", base+".cue"))
		_, _ = w.Write([]byte(tracklist.FormatCUE(sess, sess.AudioFile)))
	case "mixcloud":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", base+".mixcloud.txt"))
		_, _ = w.Write([]byte(tracklist.FormatMixcloud(sess)))
	case "json":
		secs, form := tracklist.MixcloudSections(sess)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", base+".json"))
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"session":          sess,
			"mixcloudSections": secs,
			"mixcloudForm":     form,
		})
	default:
		fail(w, http.StatusBadRequest, errors.New("unsupported format (use txt, cue, mixcloud, or json)"))
	}
}

// handleNowPlayingText serves GET /live/nowplaying.txt publicly for OBS overlays.
func (s *Server) handleNowPlayingText(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	rt := s.tracklistState()
	if sess, ok := rt.mgr.Active(); ok {
		if np := tracklist.NowPlayingLine(sess); np != "" {
			_, _ = w.Write([]byte(np + "\n"))
			return
		}
	}
	if cur := strings.TrimSpace(s.broadcaster().Status().CurrentTrack); cur != "" {
		_, _ = w.Write([]byte(cur + "\n"))
		return
	}
	_, _ = w.Write([]byte("\n"))
}

type recordedSet struct {
	ID        int64  `json:"id"`
	Drive     string `json:"drive"`
	Title     string `json:"title"`
	StartTime string `json:"startTime"`
	Timezone  string `json:"timezone"`
}

func openHistory(d drive) (*sql.DB, error) {
	d.db = filepath.Join(filepath.Dir(d.db), "hm.db")
	st, err := os.Stat(d.db)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("history is not a database file")
	}
	return openDrive(d) // mode=ro, query_only; Engine remains the only writer.
}

func historyTime(value string) string {
	if epoch, err := strconv.ParseInt(value, 10, 64); err == nil {
		return time.Unix(epoch, 0).UTC().Format(time.RFC3339)
	}
	return value
}

func driveRecordedSets(ctx context.Context, d drive) ([]recordedSet, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	db, err := openHistory(d)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(title,''),
		CASE WHEN timezone IS NULL THEN '' ELSE COALESCE(startTime,'') END,
		COALESCE(timezone,'') FROM Historylist WHERE COALESCE(isDeleted,0)=0
		ORDER BY startTime DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sets []recordedSet
	for rows.Next() {
		set := recordedSet{Drive: d.name}
		if err := rows.Scan(&set.ID, &set.Title, &set.StartTime, &set.Timezone); err != nil {
			return nil, err
		}
		set.StartTime = historyTime(set.StartTime)
		sets = append(sets, set)
	}
	return sets, rows.Err()
}

func (s *Server) tracklists(w http.ResponseWriter, r *http.Request) {
	sets := []recordedSet{}
	unavailable := []string{}
	for _, d := range s.drives() {
		found, err := driveRecordedSets(r.Context(), d)
		if err != nil {
			unavailable = append(unavailable, d.name)
			continue
		}
		sets = append(sets, found...)
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, struct {
		Sets        []recordedSet `json:"sets"`
		Unavailable []string      `json:"unavailable"`
	}{sets, unavailable})
}

// CSV metadata comes from user libraries. Quoting alone does not prevent a
// spreadsheet from evaluating a title/artist as a formula.
func tracklistCSVCell(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if value != "" && (strings.ContainsAny(value[:1], "\t\r\n") || trimmed != "" && strings.ContainsAny(trimmed[:1], "=+-@")) {
		return "'" + value
	}
	return value
}

func (s *Server) exportTracklist(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name, format := q.Get("drive"), q.Get("format")
	id, err := strconv.ParseInt(q.Get("id"), 10, 64)
	if err != nil || id <= 0 || (format != "csv" && format != "txt") {
		fail(w, 400, errors.New("a recorded set and csv or txt format are required"))
		return
	}
	if _, err := validateDrive(s.mediaRoot(), name); err != nil {
		fail(w, 400, err)
		return
	}
	var selected drive
	for _, d := range s.drives() {
		if d.name == name {
			selected = d
			break
		}
	}
	if selected.db == "" {
		http.NotFound(w, r)
		return
	}
	db, err := openHistory(selected)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, 500, errors.New("could not read recorded set"))
		return
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	body, err := recordedSetExport(ctx, db, id, format)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, 500, errors.New("could not read recorded set"))
		return
	}
	contentType := "text/plain; charset=utf-8"
	if format == "csv" {
		contentType = "text/csv; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="enginex-set-%d.%s"`, id, format))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(body)
}

func recordedSetExport(ctx context.Context, db *sql.DB, id int64, format string) ([]byte, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var zone sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT timezone FROM Historylist WHERE id=? AND COALESCE(isDeleted,0)=0`, id).Scan(&zone); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(e.startTime,''), COALESCE(t.artist,''), COALESCE(t.title,'')
		FROM HistorylistEntity e LEFT JOIN Track t ON t.id=e.trackId
		WHERE e.listId=? ORDER BY e.startTime, e.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var body bytes.Buffer
	csvOut := csv.NewWriter(&body)
	oneLine := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")
	if format == "csv" {
		body.WriteString("\ufeff") // Let spreadsheet apps recognize UTF-8 metadata.
		csvOut.Write([]string{"played_at", "timezone", "artist", "title"})
	}
	for rows.Next() {
		var played, artist, title string
		if err := rows.Scan(&played, &artist, &title); err != nil {
			return nil, err
		}
		// Stock treats history timestamps without a timezone as unknown (for
		// example sets made before the clock was set); do not invent a date.
		if zone.Valid {
			played = historyTime(played)
		} else {
			played = ""
		}
		if format == "csv" {
			csvOut.Write([]string{tracklistCSVCell(played), tracklistCSVCell(zone.String), tracklistCSVCell(artist), tracklistCSVCell(title)})
		} else {
			// One play per line, even if the metadata contains line breaks.
			fmt.Fprintf(&body, "%s\t%s\t%s - %s\n", oneLine.Replace(played), oneLine.Replace(zone.String), oneLine.Replace(artist), oneLine.Replace(title))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	csvOut.Flush()
	return body.Bytes(), csvOut.Error()
}
