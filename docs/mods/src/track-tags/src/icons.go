package main

// Icon groups (0.21.0): a group can show icons at the end of a row's title instead of tinting it.
// An icon is one of the drawn icons (iconDefs), a number badge n1..n5, or a letter badge l:X (A-Z, 0-9).

import (
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"track-tags/web"
)

const maxRecentIcons = 8

var iconByID = func() map[string]bool {
	m := map[string]bool{}
	for _, d := range iconDefs {
		m[d.ID] = true
	}
	return m
}()

// 0.21.6 (new icons must never break icons already assigned): icon ids are permanent. An id is never
// given to another drawing (the new hourglass kept "timeless"); iconids.txt lists every id ever shipped and
// TestIconIDsPermanent fails if one goes missing without being in iconRemoved. A renamed icon goes in iconAliases (old -> new).
// An id this build doesn't know (a newer build's, or a typo) is KEPT in the rule rather than wiped, and the deck
// shows "?" for it, so going back a version loses nothing.
var iconAliases = map[string]string{}

// 0.21.9 (too small / hard to tell apart): retired icons. They keep their id and drawing, so rules that
// use them still show them, but the deck's picker and Recent row no longer offer them.
var iconRetired = map[string]bool{"penguin": true, "sausage": true, "carrot": true}

// 0.21.19 (near-doubles and player buttons "can be fully removed"): ids whose drawing is gone. A rule that
// still has one keeps the id and shows "?". Never give one of these ids to another drawing.
var iconRemoved = map[string]bool{"stop": true, "record": true, "volume": true, "sparkle": true, "pause": true,
	"eject": true, "previous": true, "shuffle": true, "mute": true}

// iconsServed: every drawn icon for GET /icons, retired ones marked hidden (the picker leaves them out).
func iconsServed() []any {
	out := make([]any, 0, len(iconDefs))
	for _, d := range iconDefs {
		if iconRetired[d.ID] {
			out = append(out, struct {
				iconDef
				Hidden bool `json:"hidden"`
			}{d, true})
			continue
		}
		out = append(out, d)
	}
	return out
}

var iconIDForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// cleanIcon: the icon id as stored: a known icon (aliases followed), a badge, or an unknown id kept as it is;
// "" only for something that can't be an id.
func cleanIcon(id string) string {
	id = strings.TrimSpace(id)
	if a, ok := iconAliases[id]; ok {
		id = a
	}
	switch {
	case iconByID[id]:
		return id
	case len(id) == 2 && id[0] == 'n' && id[1] >= '1' && id[1] <= '5':
		return id
	case strings.HasPrefix(id, "l:") && len(id) == 3:
		c := strings.ToUpper(id[2:])[0]
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			return "l:" + string(c)
		}
		return ""
	case iconIDForm.MatchString(id):
		return id // unknown here: kept (see above)
	}
	return ""
}

// iconKnown: a drawn icon or a badge this build can show.
func iconKnown(id string) bool {
	return iconByID[id] || (len(id) == 2 && id[0] == 'n' && id[1] >= '1' && id[1] <= '5') || (strings.HasPrefix(id, "l:") && len(id) == 3)
}

// cleanRecent: valid icons, each once, newest first, at most maxRecentIcons.
func cleanRecent(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range in {
		if id = cleanIcon(id); id != "" && iconKnown(id) && !iconRetired[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
			if len(out) == maxRecentIcons {
				break
			}
		}
	}
	return out
}

// setRecent puts an icon first in the deck's Recent row: POST {icon}.
func (s *state) setRecent(w *web.Writer, r *web.Request) {
	var req struct {
		Icon string `json:"icon"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || cleanIcon(req.Icon) == "" {
		reply(w, 400, map[string]string{"error": "expected JSON {icon}"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dk := s.deck
	dk.RecentIcons = cleanRecent(append([]string{cleanIcon(req.Icon)}, s.deck.RecentIcons...))
	if strings.Join(dk.RecentIcons, ",") != strings.Join(s.deck.RecentIcons, ",") {
		if err := writeJSON(filepath.Join(s.dir, "config.json"), dk); err != nil {
			reply(w, 500, map[string]string{"error": "could not save on the deck: " + err.Error()})
			return
		}
		s.deck = dk
		s.recomputeLocked()
	}
	reply(w, 200, map[string]any{"ok": true, "recentIcons": s.deck.RecentIcons, "rev": s.rev})
}
