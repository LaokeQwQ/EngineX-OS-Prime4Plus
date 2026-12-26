package webui

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

const prepareLimit = 64

type prepareItem struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Drive    string `json:"drive,omitempty"`
	Title    string `json:"title,omitempty"`
	Artist   string `json:"artist,omitempty"`
	Provider string `json:"provider,omitempty"`
	AddedMS  int64  `json:"addedMs"`
}

type prepareStore struct {
	mu    sync.Mutex
	path  string
	items []prepareItem
}

func newPrepareStore(stateDir string) *prepareStore {
	p := &prepareStore{path: filepath.Join(stateDir, "prepare-list.json")}
	if stateDir == "" {
		p.path = ""
		return p
	}
	_ = os.Remove(p.path + ".tmp")
	b, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return p
	}
	if err != nil {
		return p
	}
	var items []prepareItem
	if json.Unmarshal(b, &items) == nil {
		p.items = sanitizePrepareItems(items)
	}
	return p
}

func sanitizePrepareItems(items []prepareItem) []prepareItem {
	if len(items) > prepareLimit {
		items = items[:prepareLimit]
	}
	out := make([]prepareItem, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if !validPrepareItem(item) || seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		out = append(out, item)
	}
	return out
}

func validPrepareText(s string, max int) bool {
	if s == "" || len(s) > max || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validPrepareItem(item prepareItem) bool {
	return validPrepareID(item.ID) && validPrepareText(item.Path, 4096) &&
		(item.Drive == "" || validPrepareText(item.Drive, 128)) &&
		(item.Title == "" || validPrepareText(item.Title, 512)) &&
		(item.Artist == "" || validPrepareText(item.Artist, 512)) &&
		(item.Provider == "" || validPrepareText(item.Provider, 128)) && item.AddedMS > 0
}

func validPrepareID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func newPrepareID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err == nil {
		return hex.EncodeToString(b)
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func (p *prepareStore) saveLocked() error {
	if p.path == "" {
		return nil
	}
	b, err := json.Marshal(p.items)
	if p.items == nil {
		b, err = json.Marshal([]prepareItem{})
	}
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p.path), filepath.Base(p.path)+".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err = f.Chmod(0600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, p.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (p *prepareStore) snapshot() []prepareItem {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.items) == 0 {
		return []prepareItem{}
	}
	return append([]prepareItem(nil), p.items...)
}

func (s *Server) handlePrepare(w http.ResponseWriter, r *http.Request) {
	if s.prepare == nil {
		respond(w, map[string]any{"items": []prepareItem{}})
		return
	}
	switch r.Method {
	case http.MethodGet:
		respond(w, map[string]any{"items": s.prepare.snapshot()})
	case http.MethodPost:
		var in struct {
			Path     string `json:"path"`
			Drive    string `json:"drive"`
			Title    string `json:"title"`
			Artist   string `json:"artist"`
			Provider string `json:"provider"`
		}
		if !input(w, r, &in) {
			return
		}
		item := prepareItem{ID: newPrepareID(), Path: in.Path, Drive: in.Drive, Title: in.Title, Artist: in.Artist, Provider: in.Provider, AddedMS: time.Now().UnixMilli()}
		if !validPrepareItem(item) {
			fail(w, http.StatusBadRequest, errors.New("invalid prepare item"))
			return
		}
		s.prepare.mu.Lock()
		if len(s.prepare.items) >= prepareLimit {
			s.prepare.mu.Unlock()
			fail(w, http.StatusRequestEntityTooLarge, errors.New("prepare list is full"))
			return
		}
		before := append([]prepareItem(nil), s.prepare.items...)
		s.prepare.items = append(s.prepare.items, item)
		err := s.prepare.saveLocked()
		if err != nil {
			s.prepare.items = before
		}
		s.prepare.mu.Unlock()
		if err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not save prepare list"))
			return
		}
		respond(w, item)
	case http.MethodDelete:
		s.prepare.mu.Lock()
		before := append([]prepareItem(nil), s.prepare.items...)
		s.prepare.items = nil
		err := s.prepare.saveLocked()
		if err != nil {
			s.prepare.items = before
		}
		s.prepare.mu.Unlock()
		if err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not clear prepare list"))
			return
		}
		respond(w, map[string]any{"items": []prepareItem{}})
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handlePrepareItem(w http.ResponseWriter, r *http.Request) {
	if s.prepare == nil {
		fail(w, http.StatusNotFound, errors.New("prepare list unavailable"))
		return
	}
	id := r.PathValue("id")
	if strings.HasSuffix(r.URL.Path, "/load") {
		s.handlePrepareLoad(w, r, strings.TrimSuffix(id, "/load"))
		return
	}
	switch r.Method {
	case http.MethodDelete:
		s.prepare.mu.Lock()
		for i := range s.prepare.items {
			if s.prepare.items[i].ID == id {
				before := append([]prepareItem(nil), s.prepare.items...)
				s.prepare.items = append(s.prepare.items[:i], s.prepare.items[i+1:]...)
				err := s.prepare.saveLocked()
				if err != nil {
					s.prepare.items = before
				}
				s.prepare.mu.Unlock()
				if err != nil {
					fail(w, http.StatusInternalServerError, errors.New("could not save prepare list"))
					return
				}
				respond(w, map[string]any{"items": s.prepare.snapshot()})
				return
			}
		}
		s.prepare.mu.Unlock()
		fail(w, http.StatusNotFound, errors.New("prepare item not found"))
	case http.MethodPatch:
		var in struct {
			Index int `json:"index"`
		}
		if !input(w, r, &in) {
			return
		}
		s.prepare.mu.Lock()
		from := -1
		for i := range s.prepare.items {
			if s.prepare.items[i].ID == id {
				from = i
				break
			}
		}
		if from < 0 || in.Index < 0 || in.Index >= len(s.prepare.items) {
			s.prepare.mu.Unlock()
			fail(w, http.StatusBadRequest, errors.New("invalid prepare position"))
			return
		}
		item := s.prepare.items[from]
		before := append([]prepareItem(nil), s.prepare.items...)
		s.prepare.items = append(s.prepare.items[:from], s.prepare.items[from+1:]...)
		s.prepare.items = append(s.prepare.items, prepareItem{})
		copy(s.prepare.items[in.Index+1:], s.prepare.items[in.Index:])
		s.prepare.items[in.Index] = item
		err := s.prepare.saveLocked()
		if err != nil {
			s.prepare.items = before
		}
		s.prepare.mu.Unlock()
		if err != nil {
			fail(w, http.StatusInternalServerError, errors.New("could not save prepare list"))
			return
		}
		respond(w, map[string]any{"items": s.prepare.snapshot()})
	default:
		w.Header().Set("Allow", "DELETE, PATCH")
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handlePrepareLoad(w http.ResponseWriter, r *http.Request, id string) {
	if refuseTunnel(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	var in struct {
		Deck int `json:"deck"`
	}
	if !input(w, r, &in) {
		return
	}
	s.prepare.mu.Lock()
	var item prepareItem
	for _, candidate := range s.prepare.items {
		if candidate.ID == id {
			item = candidate
			break
		}
	}
	s.prepare.mu.Unlock()
	if item.ID == "" {
		fail(w, http.StatusNotFound, errors.New("prepare item not found"))
		return
	}
	status, err := s.submitPreparedLoad(in.Deck, item)
	if err != nil {
		fail(w, status, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": item.ID, "deck": in.Deck, "status": "accepted"})
}

func (s *Server) submitPreparedLoad(deck int, item prepareItem) (int, error) {
	if !s.remoteLoadEnabled() {
		return http.StatusForbidden, errors.New("remote load is switched off")
	}
	if strings.Contains(item.Path, "://") {
		return http.StatusBadRequest, errors.New("prepare item must use a removable-drive relative path")
	}
	if status, err := s.remote.precheck(deck, true); err != nil {
		return status, err
	}
	file, drive, rel, candidates, status, err := s.resolveRemoteFile(item.Path, item.Drive)
	if err != nil {
		if status == http.StatusConflict && len(candidates) > 0 {
			return status, fmt.Errorf("track is available on multiple drives")
		}
		return status, err
	}
	_, status, err = s.remote.submitHint(deck, item.Path, drive, rel, file, hintPatch{}, true)
	return status, err
}
