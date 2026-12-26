package webui

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// deckHint is a hint for the track a deck holds now, sent by deck number (a
// track the DJ loaded by hand). It belongs to that file when the client named
// it (Path), else to that title and artist.
type deckHint struct {
	ID            string
	Deck          int
	Title, Artist string
	Path          string
	Hint          remoteHint
	// Seen: the deck UI has reported holding it. Until then the deck may still
	// name the hint it replaces as owner.
	Seen bool
}

func sameTrackName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// sameTrackPath compares two Engine track names (TrackNetworkPath, file URI),
// percent-encoded or not, in either Unicode form: the deck reports NFC, a stick
// written on macOS names umlauts decomposed (NFD).
func sameTrackPath(a, b string) bool {
	if x, err := url.PathUnescape(a); err == nil {
		a = x
	}
	if x, err := url.PathUnescape(b); err == nil {
		b = x
	}
	return a != "" && norm.NFC.String(a) == norm.NFC.String(b)
}

// holds: deck d shows the track h was sent for.
func (h *deckHint) holds(d remoteDeck) bool {
	if !d.Loaded {
		return false
	}
	if h.Path != "" {
		return sameTrackPath(d.Path, h.Path)
	}
	return sameTrackName(d.Title, h.Title) && sameTrackName(d.Artist, h.Artist)
}

// hintOnDeck: request r's track is still on its deck. QML names the request
// whose hint belongs to a deck's track; right after the confirmation, before
// such a report, the request counts as on the deck. Caller holds l.mu.
func (l *remoteLoader) hintOnDeck(r *remoteLoadRequest, now time.Time) bool {
	switch r.Status {
	case "pending", "loading":
		return true
	case "loaded":
	default:
		return false
	}
	fresh := !l.stateAt.IsZero() && now.Sub(l.stateAt) <= remoteStateTTL
	for _, d := range l.decks {
		if fresh && d.Deck == r.Deck && d.Hint != "" {
			return d.Hint == r.ID
		}
	}
	// Confirmed, and no deck state since names an owner yet.
	return now.Sub(r.At) < remoteStateTTL && !l.stateAt.After(r.At)
}

// patchDeckHint sets the hint for the track on deck, which must be this file
// (path, when given) or have this title and artist in the latest deck state.
func (l *remoteLoader) patchDeckHint(deck int, title, artist, path string, p hintPatch, enabled bool) (string, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(enabled)
	if !enabled {
		return "", http.StatusForbidden, errors.New("remote load is switched off")
	}
	if deck < 1 || deck > 4 {
		return "", http.StatusBadRequest, errors.New("deck must be 1-4")
	}
	if strings.TrimSpace(path) == "" && strings.TrimSpace(title) == "" {
		return "", http.StatusBadRequest, errors.New("track path or title required")
	}
	if l.stateAt.IsZero() || l.now().Sub(l.stateAt) > remoteStateTTL {
		return "", http.StatusServiceUnavailable, errors.New("deck state unavailable")
	}
	var cur *remoteDeck
	for i := range l.decks {
		if l.decks[i].Deck == deck {
			cur = &l.decks[i]
		}
	}
	want := &deckHint{Title: title, Artist: artist, Path: strings.TrimSpace(path)}
	if cur == nil || !want.holds(*cur) {
		return "", http.StatusConflict, errors.New("track no longer on deck")
	}
	h := l.deckHints[deck]
	samePath := (h != nil && h.Path == "" && want.Path == "") || (h != nil && sameTrackPath(h.Path, want.Path))
	if h == nil || !samePath || !h.holds(*cur) {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		h = &deckHint{ID: "d" + hex.EncodeToString(b), Deck: deck, Title: cur.Title, Artist: cur.Artist, Path: want.Path}
		if l.deckHints == nil {
			l.deckHints = map[int]*deckHint{}
		}
		l.deckHints[deck] = h
	}
	h.Hint.apply(p)
	return h.ID, http.StatusOK, nil
}

// pruneDeckHints drops by-deck hints whose deck now holds another track or
// another hint. Caller holds l.mu, right after fresh deck state came in.
func (l *remoteLoader) pruneDeckHints() {
	for n, h := range l.deckHints {
		keep := false
		for _, d := range l.decks {
			if d.Deck == n {
				// An empty deck that still names this hint is reloading (same file):
				// the deck UI decides when it ends.
				keep = (h.holds(d) && (!h.Seen || d.Hint == "" || d.Hint == h.ID)) || (!d.Loaded && d.Hint == h.ID)
			}
		}
		if !keep {
			delete(l.deckHints, n)
		}
	}
}

func hintJSON(h remoteHint) map[string]any {
	return map[string]any{"short": h.Short, "long": h.Long, "wish": h.Wish, "rev": h.Rev, "showRev": h.ShowRev}
}

// pollHints lists the hints QML does not hold at their current revision; held
// maps a hint id to the revision QML has. The hint of a request still loading
// travels with the request itself.
func (l *remoteLoader) pollHints(held map[string]int) []map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	out := []map[string]any{}
	for i := range l.reqs {
		r := &l.reqs[i]
		if r.Status != "loaded" || !l.hintOnDeck(r, now) {
			continue
		}
		rev, ok := held[r.ID]
		if (ok && rev == r.Hint.Rev) || (!ok && r.Hint.Rev == 0) {
			continue
		}
		e := hintJSON(r.Hint)
		e["id"], e["deck"] = r.ID, r.Deck
		out = append(out, e)
	}
	for n := 1; n <= 4; n++ {
		h := l.deckHints[n]
		if h == nil {
			continue
		}
		rev, ok := held[h.ID]
		if ok {
			h.Seen = true
		} else if h.Seen {
			// The deck UI dropped it (another track, a UI restart): it may have
			// expired or been tapped away there, so it is not sent again.
			delete(l.deckHints, n)
			continue
		}
		if ok && rev == h.Hint.Rev {
			continue
		}
		e := hintJSON(h.Hint)
		e["id"], e["deck"], e["title"], e["artist"] = h.ID, h.Deck, h.Title, h.Artist
		if h.Path != "" {
			e["path"] = h.Path
		}
		out = append(out, e)
	}
	return out
}

func (s *Server) remoteLoadDeckPatch(w http.ResponseWriter, r *http.Request) {
	if refuseTunnel(w, r) {
		return
	}
	var body struct {
		Track *struct {
			Title  string `json:"title"`
			Artist string `json:"artist"`
			Path   string `json:"path"`
		} `json:"track"`
		hintPatch
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&body); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid JSON"))
		return
	}
	deck, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		fail(w, http.StatusBadRequest, errors.New("deck must be 1-4"))
		return
	}
	if body.Track == nil {
		fail(w, http.StatusBadRequest, errors.New("track path or title required"))
		return
	}
	id, code, err := s.remote.patchDeckHint(deck, body.Track.Title, body.Track.Artist, body.Track.Path, body.hintPatch, s.remoteLoadEnabled())
	if err != nil {
		fail(w, code, err)
		return
	}
	respond(w, map[string]any{"id": id, "deck": deck})
}
