package webui

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// #509: the Beat FX the DJ hides from the deck's effects lists (beatfx_hidden=, Web Console only). The deck's
// UI pack reports the board's own list (Engine's effect names, plus the PX entries where the selector runs) with
// beatFxNames=; it lives in memory and the pack sends it again after every Engine start or stream-sync restart.

// uiBeatFxPx are the EngineX PX entries the PX selector adds to the list (tools/ui-mod/build_packs.py).
var uiBeatFxPx = []string{"Spiral (PX)", "Pitch Echo (PX)", "Slip Roll (PX)", "Dub Echo (PX)", "Space (PX)", "Jet Flanger (PX)"}

const (
	beatFxNamesMax = 64 // Engine 5.4.0 has 26 Beat FX; the mask the hardware path reads holds 32
	beatFxNameMax  = 48
)

var errBeatFxNames = errors.New("invalid Beat FX list")

type beatFxState struct {
	mu    sync.Mutex
	names []string
}

// beatFxKey compares names as the pack does: Engine writes "Flanger (–)" with an en dash, the console "-".
func beatFxKey(name string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(name, "–", "-")))
}

func beatFxKnown(name string, reported []string) bool {
	k := beatFxKey(name)
	for _, list := range [][]string{uiMixstreamFxChoices, uiBeatFxPx, reported} {
		for _, n := range list {
			if beatFxKey(n) == k {
				return true
			}
		}
	}
	return false
}

func beatFxNameOK(n string) bool {
	if n == "" || len(n) > beatFxNameMax || strings.ContainsAny(n, ",|\r\n") {
		return false
	}
	for _, r := range n {
		if r < 0x20 {
			return false
		}
	}
	return true
}

// parseBeatFxHidden reads a comma list of names: each a known Beat FX, no duplicates, and never all of the board's
// list (the deck keeps at least one effect to pick). Empty shows all.
func parseBeatFxHidden(val string, reported []string) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.Split(val, ",") {
		n := strings.TrimSpace(part)
		if n == "" {
			continue
		}
		if !beatFxNameOK(n) || !beatFxKnown(n, reported) {
			return nil, false
		}
		if k := beatFxKey(n); !seen[k] {
			seen[k] = true
			out = append(out, n)
		}
	}
	board := reported
	if len(board) == 0 {
		board = uiMixstreamFxChoices
	}
	shown := 0
	for _, n := range board {
		if !seen[beatFxKey(n)] {
			shown++
		}
	}
	if len(out) > 0 && shown == 0 {
		return nil, false
	}
	return out, true
}

// loadBeatFxHidden is the lenient settings.conf reader: malformed names are dropped, never the rest.
func loadBeatFxHidden(val string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.Split(val, ",") {
		n := strings.TrimSpace(part)
		if beatFxNameOK(n) && !seen[beatFxKey(n)] { // a board may name effects the console's lists do not

			seen[beatFxKey(n)] = true
			out = append(out, n)
		}
	}
	return out
}

func (s *Server) beatFxNames() []string {
	s.beatFx.mu.Lock()
	defer s.beatFx.mu.Unlock()
	return slices.Clone(s.beatFx.names)
}

// beatFxNamesUpdate takes the board's list from the deck's UI pack ("|"-separated, Engine's order).
func (s *Server) beatFxNamesUpdate(w http.ResponseWriter, raw string) {
	var names []string
	for _, n := range strings.Split(raw, "|") {
		n = strings.TrimSpace(n)
		if !beatFxNameOK(n) || slices.Contains(names, n) {
			s.failUI(w, http.StatusBadRequest, errBeatFxNames)
			return
		}
		names = append(names, n)
	}
	if len(names) == 0 || len(names) > beatFxNamesMax {
		s.failUI(w, http.StatusBadRequest, errBeatFxNames)
		return
	}
	s.beatFx.mu.Lock()
	s.beatFx.names = names
	s.beatFx.mu.Unlock()
	respond(w, struct {
		OK          bool     `json:"ok"`
		BeatFxNames []string `json:"beatFxNames"`
	}{true, names})
}
