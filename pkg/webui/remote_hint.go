package webui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
)

// Caps for a Remote Load hint, in Unicode code points.
const (
	remoteHintShortMax = 300
	remoteHintLongMax  = 600
	remoteHintLangMax  = 35
)

// cleanHintText makes a hint line plain single-line text: control characters
// are dropped, whitespace runs become one space. Text over max code points is
// cut at the last space before the cap (hard at the cap without one) and ends
// in "…": a too long hint is shown shortened, never refused.
func cleanHintText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	cut := r[:max]
	for i := len(cut) - 1; i > 0; i-- {
		if cut[i] == ' ' {
			cut = cut[:i]
			break
		}
	}
	return strings.TrimRight(string(cut), " ") + "…"
}

// remoteHint is the crowd announcement a Remote Load client sends with a
// track. Rev counts every change, ShowRev the changes to the text: the deck
// shows the hint again when ShowRev moves.
type remoteHint struct {
	Short, Long, Lang string
	Wish              bool
	Rev, ShowRev      int
}

// hintPatch is the hint part of a POST or PATCH body: a missing field keeps
// the old value.
type hintPatch struct {
	Transition *struct {
		Short *string `json:"short"`
		Long  *string `json:"long"`
	} `json:"transition"`
	Wish *bool   `json:"wish"`
	Lang *string `json:"lang"`
}

func (h *remoteHint) apply(p hintPatch) {
	changed := false
	if t := p.Transition; t != nil && (t.Short != nil || t.Long != nil) {
		if t.Short != nil {
			h.Short = cleanHintText(*t.Short, remoteHintShortMax)
		}
		if t.Long != nil {
			h.Long = cleanHintText(*t.Long, remoteHintLongMax)
		}
		h.ShowRev++
		changed = true
	}
	if p.Wish != nil {
		h.Wish, changed = *p.Wish, true
	}
	if p.Lang != nil {
		h.Lang = cleanHintText(*p.Lang, remoteHintLangMax)
		if *p.Lang != h.Lang {
			h.Lang = "" // over the cap or not plain: dropped, not cut
		}
		changed = true
	}
	if changed {
		h.Rev++
	}
}

// patchHint sets the hint of request id. A loaded request takes it only while
// its track is still on the deck: QML names the request whose track a deck
// holds (remoteDeck.Hint), and right after the confirmation, before such a
// report, the request counts as on the deck.
func (l *remoteLoader) patchHint(id string, p hintPatch, enabled bool) (int, string, string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(enabled)
	if !enabled {
		return http.StatusForbidden, "", "", errors.New("remote load is switched off")
	}
	now := l.now()
	for i := range l.reqs {
		r := &l.reqs[i]
		if r.ID != id {
			continue
		}
		if !l.hintOnDeck(r, now) {
			return http.StatusConflict, r.ID, r.Status, errors.New("track no longer on deck")
		}
		r.Hint.apply(p)
		return http.StatusOK, r.ID, r.Status, nil
	}
	return http.StatusNotFound, "", "", errors.New("unknown request")
}

func (s *Server) remoteLoadPatch(w http.ResponseWriter, r *http.Request) {
	if refuseTunnel(w, r) {
		return
	}
	var p hintPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&p); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid JSON"))
		return
	}
	id := r.PathValue("id")
	enabled := s.remoteLoadEnabled()
	code, reqID, reqStatus, err := s.remote.patchHint(id, p, enabled)
	if err != nil {
		fail(w, code, err)
		return
	}
	respond(w, map[string]string{"id": reqID, "status": reqStatus})
}

// validHintSeconds: the Hint Duration choices (0: until dismissed).
func validHintSeconds(n int) bool {
	switch n {
	case 0, 5, 10, 15, 30, 60:
		return true
	}
	return false
}
