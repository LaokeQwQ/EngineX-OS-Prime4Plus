package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/pinyin"
)

const (
	imeMaxQueryBytes  = 128
	imeMaxTextBytes   = 128
	imeMaxPinyinBytes = 256
	imeMaxBodyBytes   = 4096
)

// RegisterIMERoutes exposes the deck-local 26-key Chinese Pinyin IME HTTP API
// on both s.mux and the streaming gateway mux (s.tidal.mux).
func (s *Server) RegisterIMERoutes() {
	safeRegisterRoute(s.mux, "GET /v1/enginex/ime/candidates", s.handleIMECandidates)
	safeRegisterRoute(s.mux, "GET /v1/enginex/ime/predict", s.handleIMEPredict)
	safeRegisterRoute(s.mux, "POST /v1/enginex/ime/commit", s.handleIMECommit)
	if s.tidal != nil && s.tidal.mux != nil {
		safeRegisterRoute(s.tidal.mux, "GET /v1/enginex/ime/candidates", s.handleIMECandidates)
		safeRegisterRoute(s.tidal.mux, "GET /v1/enginex/ime/predict", s.handleIMEPredict)
		safeRegisterRoute(s.tidal.mux, "POST /v1/enginex/ime/commit", s.handleIMECommit)
	}
}

func (s *Server) imeUserDictPath() string {
	if s.cfg.StateDir != "" {
		return filepath.Join(s.cfg.StateDir, "ime-user-dict.json")
	}
	if s.cfg.UIDir != "" {
		return filepath.Join(s.cfg.UIDir, "ime-user-dict.json")
	}
	return filepath.Join(DefaultStateDir(""), "ime-user-dict.json")
}

// getIMEEngine lazily initializes the server's Chinese Pinyin IME engine so
// startup and memory stay untouched when the IME is never used.
func (s *Server) getIMEEngine() *pinyin.Engine {
	s.imeOnce.Do(func() {
		s.imeEngine = pinyin.NewEngine(s.imeUserDictPath())
	})
	return s.imeEngine
}

func (s *Server) imeFuzzy() bool {
	if s == nil {
		return true
	}
	return !s.imeFuzzyDisabled.Load()
}

func (s *Server) handleIMECandidates(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRequest(r) {
		fail(w, http.StatusForbidden, errors.New("the IME API is local to the deck"))
		return
	}
	q := r.URL.Query()
	raw := q.Get("q")
	if len(raw) > imeMaxQueryBytes {
		raw = raw[:imeMaxQueryBytes]
	}

	fuzzy := s.imeFuzzy()
	if q.Has("fuzzy") {
		b, ok := parseBoolParam(q.Get("fuzzy"))
		if !ok {
			fail(w, http.StatusBadRequest, errors.New("invalid fuzzy parameter"))
			return
		}
		fuzzy = b
	}

	correct := true
	if q.Has("correct") {
		b, ok := parseBoolParam(q.Get("correct"))
		if !ok {
			fail(w, http.StatusBadRequest, errors.New("invalid correct parameter"))
			return
		}
		correct = b
	}

	limit := 24
	if q.Has("limit") {
		n, err := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, errors.New("invalid limit parameter"))
			return
		}
		if n > 64 {
			n = 64
		}
		limit = n
	}

	res := s.getIMEEngine().Query(raw, pinyin.QueryOptions{
		Fuzzy:   fuzzy,
		Correct: correct,
		Limit:   limit,
	})
	respond(w, res)
}

func (s *Server) handleIMEPredict(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRequest(r) {
		fail(w, http.StatusForbidden, errors.New("the IME API is local to the deck"))
		return
	}
	q := r.URL.Query()
	prev := q.Get("prev")
	if len(prev) > imeMaxTextBytes {
		prev = prev[:imeMaxTextBytes]
	}

	limit := 16
	if q.Has("limit") {
		n, err := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, errors.New("invalid limit parameter"))
			return
		}
		if n > 64 {
			n = 64
		}
		limit = n
	}

	preds := s.getIMEEngine().Predict(prev, limit)
	respond(w, map[string]any{
		"prev":        prev,
		"predictions": preds,
	})
}

func (s *Server) handleIMECommit(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRequest(r) {
		fail(w, http.StatusForbidden, errors.New("the IME API is local to the deck"))
		return
	}

	var req struct {
		Text   string `json:"text"`
		Pinyin string `json:"pinyin"`
		Prev   string `json:"prev"`
	}

	if r.Body != nil {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, imeMaxBodyBytes))
		if err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid request body"))
			return
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) > 0 && (strings.Contains(r.Header.Get("Content-Type"), "application/json") || trimmed[0] == '{') {
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
				return
			}
			var extra any
			if dec.Decode(&extra) != io.EOF {
				fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
				return
			}
		}
	}

	q := r.URL.Query()
	if req.Text == "" && q.Has("text") {
		req.Text = q.Get("text")
	}
	if req.Pinyin == "" && q.Has("pinyin") {
		req.Pinyin = q.Get("pinyin")
	}
	if req.Prev == "" && q.Has("prev") {
		req.Prev = q.Get("prev")
	}

	req.Text = strings.TrimSpace(req.Text)
	req.Pinyin = strings.TrimSpace(req.Pinyin)
	req.Prev = strings.TrimSpace(req.Prev)

	if req.Text == "" {
		fail(w, http.StatusBadRequest, errors.New("text is required"))
		return
	}
	if len(req.Text) > imeMaxTextBytes || len(req.Pinyin) > imeMaxPinyinBytes || len(req.Prev) > imeMaxTextBytes {
		fail(w, http.StatusBadRequest, errors.New("IME commit payload too large"))
		return
	}

	s.getIMEEngine().Commit(req.Text, req.Pinyin, req.Prev)
	respond(w, map[string]bool{"ok": true})
}
