package webui

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/history"
)

type historyObservation struct {
	event  history.Event
	source string
	done   chan struct{}
}

type historyDeckState struct {
	identity    string
	generation  uint64
	playing     bool
	songLoading bool
}

func (s *Server) openPlaybackHistory() {
	if s.cfg.StateDir == "" {
		return
	}
	s.historyDir = filepath.Join(s.cfg.StateDir, "history")
}

func (s *Server) ensurePlaybackHistoryLocked(source string) (*history.Store, error) {
	if s.historyStores == nil {
		s.historyStores = make(map[string]*history.Store)
	}
	if store := s.historyStores[source]; store != nil {
		return store, nil
	}
	if s.historyDir == "" {
		return nil, errors.New("playback history is unavailable")
	}
	dir := filepath.Join(s.historyDir, source)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("webui: playback history disabled: %v", err)
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	session := fmt.Sprintf("boot-%d", time.Now().UnixNano())
	st, err := history.Open(dir, session, history.Config{ByteBudget: 1 << 20, MinPlay: time.Second, MaxGap: 5 * time.Second})
	if err != nil {
		log.Printf("webui: playback history disabled: %v", err)
		return nil, err
	}
	s.historyStores[source] = st
	if s.historySessions == nil {
		s.historySessions = make(map[string]string)
	}
	s.historySessions[source] = session
	if source == "local" {
		s.historyStore = st
	}
	return st, nil
}

func (s *Server) startHistoryWorkerLocked() {
	if s.historyStarted || s.historyClosed {
		return
	}
	s.historyQueue = make(chan historyObservation, 512)
	s.historyStarted = true
	s.historyWG.Add(1)
	go s.historyWorker()
}

func (s *Server) historyWorker() {
	defer s.historyWG.Done()
	for observation := range s.historyQueue {
		if observation.done != nil {
			close(observation.done)
			continue
		}
		s.historyMu.Lock()
		store, _ := s.ensurePlaybackHistoryLocked(observation.source)
		s.historyMu.Unlock()
		if store == nil {
			continue
		}
		if _, err := store.Observe(observation.event); err != nil && !errors.Is(err, history.ErrClosed) {
			log.Printf("webui: playback history observation failed: %v", err)
		}
	}
}

func (s *Server) flushHistory() {
	s.historyMu.Lock()
	if !s.historyStarted || s.historyClosed {
		s.historyMu.Unlock()
		return
	}
	done := make(chan struct{})
	queue := s.historyQueue
	s.historyMu.Unlock()
	s.historyQueueMu.Lock()
	if s.historyQueueClosed {
		s.historyQueueMu.Unlock()
		return
	}
	queue <- historyObservation{done: done}
	s.historyQueueMu.Unlock()
	<-done
}

func (s *Server) recordHistory(decks []deckState, at time.Time, source string, clearMissing bool) {
	if s == nil {
		return
	}
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if s.historyClosed {
		return
	}
	s.startHistoryWorkerLocked()
	if s.historyDecks == nil {
		s.historyDecks = make(map[string][5]historyDeckState)
	}
	present := [5]bool{}
	states := s.historyDecks[source]
	for _, d := range decks {
		if d.Deck < 1 || d.Deck > 4 {
			continue
		}
		present[d.Deck] = true
		identity := source + ":" + d.Net
		if d.Net == "" {
			identity = source + ":" + d.Key
		}
		if d.Net == "" && d.Key == "" {
			identity = source + ":" + d.Path
		}
		if d.Net == "" && d.Key == "" && d.Path == "" {
			identity = source + ":" + d.Artist + "\x00" + d.Title
		}
		if strings.TrimSuffix(identity, ":") == source || strings.TrimSpace(d.Title) == "" {
			states[d.Deck].playing = d.Playing
			states[d.Deck].songLoading = d.SongLoading
			continue
		}
		if identity != states[d.Deck].identity || states[d.Deck].generation == 0 || d.SongLoading && !states[d.Deck].songLoading {
			states[d.Deck].generation++
			states[d.Deck].identity = identity
		}
		media := d.Name
		if !history.ValidMedia(media) {
			media = ""
		}
		observation := historyObservation{source: source, event: history.Event{Deck: d.Deck, Generation: states[d.Deck].generation, At: at, Playing: d.Playing, Artist: d.Artist, Title: d.Title, Media: media}}
		s.historyQueueMu.Lock()
		queueClosed := s.historyQueueClosed
		select {
		case s.historyQueue <- observation:
		default:
			if !queueClosed {
				log.Printf("webui: playback history queue full; dropping deck %d observation", d.Deck)
			}
		}
		s.historyQueueMu.Unlock()
		states[d.Deck].playing = d.Playing
		states[d.Deck].songLoading = d.SongLoading
	}
	s.historyDecks[source] = states
	if clearMissing {
		for deck := 1; deck <= 4; deck++ {
			if !present[deck] {
				states[deck] = historyDeckState{}
			}
		}
		s.historyDecks[source] = states
	}
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	s.flushHistory()
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if r.Method == http.MethodDelete || strings.HasSuffix(r.URL.Path, "/clear") {
		if len(s.historyStores) == 0 {
			respond(w, map[string]any{"cleared": true})
			return
		}
		for _, store := range s.historyStores {
			if err := store.Clear(); err != nil {
				fail(w, http.StatusInternalServerError, errors.New("could not clear playback history"))
				return
			}
		}
		respond(w, map[string]any{"cleared": true})
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, DELETE")
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	if len(s.historyStores) == 0 && s.historyDir != "" {
		_, _ = s.ensurePlaybackHistoryLocked("local")
	}
	if len(s.historyStores) == 0 {
		respond(w, map[string]any{"session": "", "plays": []history.Play{}})
		return
	}
	var plays []history.Play
	for _, store := range s.historyStores {
		rows, err := store.SnapshotAll()
		if err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not read playback history"))
			return
		}
		plays = append(plays, rows...)
	}
	slices.SortStableFunc(plays, func(a, b history.Play) int {
		if a.StartedMS < b.StartedMS {
			return -1
		}
		if a.StartedMS > b.StartedMS {
			return 1
		}
		return 0
	})
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		respond(w, map[string]any{"session": s.historySessions["local"], "plays": plays})
		return
	}
	var f history.Format
	contentType := "text/plain; charset=utf-8"
	ext := format
	switch format {
	case "csv":
		f, contentType, ext = history.CSV, "text/csv; charset=utf-8", "csv"
	case "txt":
		f = history.TXT
	case "m3u", "m3u8":
		f, ext = history.M3U8, "m3u8"
	default:
		fail(w, http.StatusBadRequest, errors.New("format must be csv, txt, or m3u"))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="enginex-history.%s"`, ext))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if err := history.ExportPlays(w, plays, f, nil); err != nil {
		return
	}
}
