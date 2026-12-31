package webui

// Next Track suggests local metadata only. It cannot enqueue, download,
// stream or load a song, even when the caller supplies a tempo override.

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

type performanceNextPlayed struct{ Title, Artist, Path string }

type performanceNextItem struct {
	Title    string   `json:"title"`
	Artist   string   `json:"artist"`
	BPM      float64  `json:"bpm"`
	Key      string   `json:"key"`
	Delta    float64  `json:"delta"`
	Source   string   `json:"source"`
	Analyzed bool     `json:"analyzed"`
	Reasons  []string `json:"reasons"`
}

type performanceNextReply struct {
	Deck       int                   `json:"deck"`
	Mode       string                `json:"mode"`
	BPM        float64               `json:"bpm"`
	Key        string                `json:"key"`
	TempoProxy bool                  `json:"tempoProxy"`
	Needs      string                `json:"needs,omitempty"`
	Indexing   bool                  `json:"indexing"`
	Partial    bool                  `json:"partial"`
	Scanned    int                   `json:"scanned"`
	Items      []performanceNextItem `json:"items"`
}

func performanceNextTempo(v float64) float64 {
	if v >= 30 && v <= 300 {
		return math.Round(v*100) / 100
	}
	return 0 // also rejects NaN and infinities
}

func performanceNextKey(v string) string {
	if len(v) > 32 {
		return ""
	}
	if n, mode, ok := enginedb.Camelot(v); ok {
		return strconv.Itoa(n) + string(mode)
	}
	return ""
}

func (s *Server) performanceNext(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	deck := 0 // Automatic: the audible or playing deck, then a loaded one.
	if raw := q.Get("deck"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 4 {
			fail(w, 400, errors.New("deck must be 0–4"))
			return
		}
		deck = n
	}
	mode := q.Get("mode")
	switch mode {
	case "":
		mode = "stay"
	case "up", "stay", "down", "key", "local":
	default:
		fail(w, 400, errors.New("unknown Next Track mode"))
		return
	}
	d, played, loaded := s.performanceNextSnapshot(deck)
	if deck == 0 {
		deck = d.Deck
	}
	if d.Path == "" {
		d.Path = netPathFile(d.Net, s.internalDataRoot(), s.mediaRoot())
	}
	out := performanceNextReply{Deck: deck, Mode: mode, BPM: performanceNextTempo(deckEffectiveBPM(d)), Key: performanceNextKey(d.KeyName), TempoProxy: true, Items: []performanceNextItem{}}
	if v := q.Get("bpm"); v != "" {
		bpm, err := strconv.ParseFloat(v, 64)
		if err != nil || performanceNextTempo(bpm) == 0 {
			fail(w, 400, errors.New("invalid BPM"))
			return
		}
		out.BPM = performanceNextTempo(bpm)
	}
	if key := q.Get("key"); key != "" {
		out.Key = performanceNextKey(key)
		if out.Key == "" {
			fail(w, 400, errors.New("invalid key"))
			return
		}
	}
	switch {
	case mode == "key" && out.Key == "":
		out.Needs = "key"
	case mode != "local" && mode != "key" && out.BPM == 0:
		out.Needs = "bpm"
	default:
		ctx, cancel := context.WithTimeout(r.Context(), 900*time.Millisecond)
		defer cancel()
		s.nextTracks.suggest(ctx, s, &out, d, played, loaded)
	}
	respond(w, out)
}

// A single scan slot per server. Never queue a second pass on the same
// storage, or keep a USB drive open between requests. An interrupted scan
// resumes from the last completed small page when the caller polls again.
func (idx *performanceNextIndex) suggest(ctx context.Context, s *Server, out *performanceNextReply, d deckState, played, loaded []performanceNextPlayed) {
	if !idx.mu.TryLock() {
		out.Indexing = true
		return
	}
	defer idx.mu.Unlock()
	if s.performanceNextPaused(ctx) {
		out.Indexing = true
		return
	}
	idx.refresh(ctx, s)
	out.Scanned, out.Partial, out.Indexing = idx.scanned, idx.partial, len(idx.todo) > 0 || idx.expires.IsZero()
	if s.performanceNextPaused(ctx) {
		out.Indexing = true
		return
	}
	choices := idx.rank(out, d, played, loaded)
	seen := make(map[string]bool)
	roots := make(map[string]*os.Root)
	defer func() {
		for _, root := range roots {
			if root != nil {
				root.Close()
			}
		}
	}()
	// Probe only the best matches; no recursive file search or media reads.
	probes := 0
	for _, choice := range choices {
		row := &idx.rows[choice.at]
		if seen[row.track] {
			continue
		}
		if probes >= 32 || ctx.Err() != nil {
			out.Partial = true
			break
		}
		if probes%4 == 0 && s.performanceNextPaused(ctx) {
			out.Indexing = true
			break
		}
		probes++
		vol := idx.volumes[row.volume]
		if s.onEjectingDrive(vol.db) {
			out.Partial = true
			continue
		}
		root, ok := roots[vol.root]
		if !ok {
			root, _ = os.OpenRoot(vol.root)
			roots[vol.root] = root
		}
		if root == nil {
			continue
		}
		st, err := root.Stat(row.rel)
		if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 {
			continue
		}
		seen[row.track] = true
		out.Items = append(out.Items, choice.item(row, out.BPM))
		if len(out.Items) == 5 {
			break
		}
	}
	// A swap or an Engine update while ranking invalidates the whole reply.
	for _, vol := range idx.volumes {
		if ctx.Err() != nil || s.onEjectingDrive(vol.db) || shadowDBIdentity(vol.db) != vol.sig || s.mountOf(vol.root) != vol.mount {
			out.Items = []performanceNextItem{}
			out.Indexing = true
			break
		}
	}
}

type performanceNextChoice struct {
	at                                       int
	score                                    float64
	sameKey, compatible, repeatArtist, remix bool
}

func (c performanceNextChoice) item(row *performanceNextRow, bpm float64) performanceNextItem {
	item := performanceNextItem{Title: row.title, Artist: row.artist, BPM: row.bpm, Key: row.key, Source: "local", Analyzed: true, Reasons: []string{"fileReady"}}
	if bpm > 0 {
		item.Delta = math.Round((row.bpm-bpm)*100) / 100
		reason := "tempoStable"
		if item.Delta >= 0.5 {
			reason = "tempoUp"
		} else if item.Delta <= -0.5 {
			reason = "tempoDown"
		}
		item.Reasons = append(item.Reasons, reason)
	}
	if c.sameKey {
		item.Reasons = append(item.Reasons, "keyMatch")
	} else if c.compatible {
		item.Reasons = append(item.Reasons, "keyCompatible")
	}
	if c.repeatArtist {
		item.Reasons = append(item.Reasons, "repeatArtist")
	}
	if c.remix {
		item.Reasons = append(item.Reasons, "remix")
	}
	return item
}

// Tempo is a proxy, never a claim about measured track energy. Key mode
// requires an actual wheel match, not just a nearby BPM or an unknown key.
func (idx *performanceNextIndex) rank(out *performanceNextReply, d deckState, played, loaded []performanceNextPlayed) []performanceNextChoice {
	tracks, families, artists := map[string]bool{}, map[string]bool{}, map[string]bool{}
	// Resolve the few loaded paths once instead of joining every candidate
	// against its mount on each mode change.
	type localPath struct {
		volume int
		rel    string
	}
	paths := map[localPath]bool{}
	remember := func(title, artist, path string, heard bool) {
		if track := performanceMixTrack(title, artist); track != "" {
			tracks[track] = true
		}
		if heard {
			families[performanceMixFamily(title, artist)] = true
			artists[performanceMixArtist(artist)] = true
		}
		if filepath.IsAbs(path) {
			for i, vol := range idx.volumes {
				if rel, err := filepath.Rel(vol.root, path); err == nil && filepath.IsLocal(rel) {
					paths[localPath{i, rel}] = true
				}
			}
		}
	}
	remember(mixLabel(d.Title, 160), mixLabel(d.Artist, 112), d.Path, true)
	for _, p := range played[:min(mixMaxPlays, len(played))] {
		remember(p.Title, p.Artist, p.Path, true)
	}
	// A cued track is unavailable as the next pick; it has not made
	// its artist or a different edit less suitable.
	for _, p := range loaded {
		remember(p.Title, p.Artist, p.Path, false)
	}
	compatible := map[string]bool{}
	if out.Key != "" {
		for _, k := range performanceNextKeys {
			compatible[k] = enginedb.CompatibleKeys(out.Key, k)
		}
	}
	// Reuse the bounded score buffer across mode changes. Only integer
	// indices, scores and flags live here; never retain a track or user.
	// The caller consumes the slice while it still owns idx.mu.
	if cap(idx.scores) < len(idx.rows) {
		idx.scores = make([]performanceNextChoice, 0, len(idx.rows))
	}
	choices := idx.scores[:0]
	for i := range idx.rows {
		row := &idx.rows[i]
		delta := row.bpm - out.BPM
		target := 0.0
		switch out.Mode {
		case "up":
			if delta < 0.5 || delta > 8 {
				continue
			}
			target = 3
		case "down":
			if delta > -0.5 || delta < -8 {
				continue
			}
			target = -3
		case "stay":
			if math.Abs(delta) > 2 {
				continue
			}
		case "key":
			if !compatible[row.key] || (out.BPM != 0 && math.Abs(delta) > 6) {
				continue
			}
		}
		if tracks[row.track] || paths[localPath{row.volume, row.rel}] {
			continue
		}
		c := performanceNextChoice{at: i, sameKey: out.Key != "" && out.Key == row.key, compatible: compatible[row.key], repeatArtist: row.by != "" && artists[row.by], remix: row.family != "" && families[row.family]}
		if out.BPM > 0 {
			c.score = math.Abs(delta - target)
		}
		if c.sameKey {
			c.score -= 1.5
		} else if c.compatible {
			c.score--
		}
		if c.repeatArtist {
			c.score += 5
		}
		if c.remix {
			c.score += 10
		}
		choices = append(choices, c)
	}
	slices.SortFunc(choices, func(a, b performanceNextChoice) int {
		if d := cmp.Compare(a.score, b.score); d != 0 {
			return d
		}
		return cmp.Compare(a.at, b.at)
	})
	return choices
}
