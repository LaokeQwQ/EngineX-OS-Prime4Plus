package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type deckLoadEntry struct {
	state string
	file  string
	atMS  int64
	seq   int64
}

type deckStateRequest struct {
	Deck  int    `json:"deck"`
	State string `json:"state"`
	File  string `json:"file"`
	Seq   int64  `json:"seq"`
}

func sanitizeDeckStateBasename(raw string) (string, bool) {
	if len(raw) > 2048 {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b < 0x20 || b == 0x7f {
			return "", false
		}
	}
	if i := strings.LastIndexAny(raw, "/\\"); i >= 0 {
		raw = raw[i+1:]
	}
	if raw == "." || raw == ".." || len(raw) > 512 {
		return "", false
	}
	return raw, true
}

func (svc *analyzerService) resolveDeckStateFile() string {
	if svc == nil {
		return ""
	}
	if svc.deckStateFile != "" {
		return svc.deckStateFile
	}
	if svc.sock == "" || svc.sock == "-" {
		return ""
	}
	return filepath.Join(filepath.Dir(svc.sock), "deck-load-state")
}

func (svc *analyzerService) removeDeckStateFile() {
	if svc == nil {
		return
	}
	svc.deckStateMu.Lock()
	defer svc.deckStateMu.Unlock()
	if p := svc.resolveDeckStateFile(); p != "" {
		_ = os.Remove(p)
	}
}

func (svc *analyzerService) writeDeckLoadStateLocked(nowMS int64) error {
	path := svc.resolveDeckStateFile()
	if path == "" {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ts=%d\n", nowMS)
	for i, e := range svc.deckStates {
		if e.state == "" {
			continue
		}
		fmt.Fprintf(&b, "%d %s %d %s\n", i+1, e.state, e.atMS, e.file)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".deck-load-state-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// serveAnalyzerDeckState receives per-deck load/loaded state updates from QML on
// loopback and persists an atomic CLOCK_MONOTONIC snapshot next to analyzer.sock
// so libengine-ui-hook can tell when the Engine C++ loader has finished settling.
func (s *Server) serveAnalyzerDeckState(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRequest(r) {
		fail(w, http.StatusForbidden, errors.New("forbidden"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req deckStateRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid deck state payload"))
		return
	}
	if req.Deck < 1 || req.Deck > 4 {
		fail(w, http.StatusBadRequest, errors.New("deck must be 1..4"))
		return
	}
	switch req.State {
	case "loading", "loaded", "unloaded":
	default:
		fail(w, http.StatusBadRequest, errors.New("state must be loading, loaded, or unloaded"))
		return
	}
	base, ok := sanitizeDeckStateBasename(req.File)
	if !ok {
		fail(w, http.StatusBadRequest, errors.New("invalid deck file name"))
		return
	}

	if s.tidal != nil {
		s.tidal.loadRows.ui.Store(true) // the UI pack that tells this tells the rows too
	}
	s.analyzerMu.Lock()
	svc := s.analyzer
	s.analyzerMu.Unlock()
	if svc == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	nowMS := monotonicMillis()
	svc.deckStateMu.Lock()
	prev := svc.deckStates[req.Deck-1]
	if req.Seq > 0 && prev.seq > 0 && req.Seq < prev.seq && req.Seq != 1 {
		svc.deckStateMu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if req.State == "unloaded" {
		svc.deckStates[req.Deck-1] = deckLoadEntry{seq: req.Seq}
	} else {
		svc.deckStates[req.Deck-1] = deckLoadEntry{
			state: req.State,
			file:  base,
			atMS:  nowMS,
			seq:   req.Seq,
		}
	}
	err := svc.writeDeckLoadStateLocked(nowMS)
	svc.deckStateMu.Unlock()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
