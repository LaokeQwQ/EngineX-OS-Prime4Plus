package webui

import (
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

var mixVolumeID = lazyre.New(`^[0-9A-Za-z-]{1,64}$`)

// Engine names its own /data volume "(Unknown)". A local snapshot may
// reference it; the generic removable-volume parser excludes it on purpose.
func mixLocalNet(s string) bool {
	if s == "" || len(s) > 1024 || !strings.HasPrefix(s, "net://") || strings.ContainsAny(s, "?#\\") ||
		strings.IndexFunc(s, unicode.IsControl) >= 0 || strings.Contains(s, "=") && mixSecret.MatchString(s) {
		return false
	}
	owner, volume, inside, ok := parseNetFile(s)
	return owner != "" && (ok || volume == "(Unknown)") && filepath.IsLocal(inside) && !slices.Contains(strings.Split(inside, "/"), "..")
}

func (f *mixFeed) valid(at int64) bool {
	if len(f.Decks) > 4 || f.At < at-mixMaxGap.Milliseconds() || f.At > at+1000 || f.At <= 0 ||
		f.RecordingMS != nil && (*f.RecordingMS < 0 || *f.RecordingMS > mixMaxID) {
		return false
	}
	var seen [5]bool
	for i := range f.Decks {
		d := &f.Decks[i]
		if d.Deck < 1 || d.Deck > 4 || seen[d.Deck] || d.Parts != nil && (*d.Parts < 0 || *d.Parts > 15) {
			return false
		}
		seen[d.Deck] = true
		d.Title = mixLabel(d.Title, 160)
		d.Artist = mixLabel(d.Artist, 112)
		d.KeyName = mixLabel(d.KeyName, 24)
		d.FX = mixLabel(d.FX, 48)
		d.Roll = mixLabel(d.Roll, 48)
		if !mixLocalNet(d.Net) {
			d.Net = ""
		}
		if !mixVolumeID.MatchString(d.UUID) {
			d.UUID = ""
		}
		if d.StreamID < 0 || d.StreamID > mixMaxID {
			return false
		}
		if d.StreamID != 0 {
			// Never reinterpret a streaming ID as a library row.
			d.UUID, d.Net = "", ""
		}
		if d.TrackID < 0 || d.TrackID > mixMaxID {
			d.TrackID = 0
		}
		if d.KeyOffset < -12 || d.KeyOffset > 12 {
			d.KeyOffset = 0
		}
		if d.BPM < 0 || d.BPM > 999 {
			d.BPM = 0
		}
		if d.CurrentBPM < 0 || d.CurrentBPM > 999 {
			d.CurrentBPM = 0
		}
		if d.Pitch < -100 || d.Pitch > 100 {
			d.Pitch = 0
		}
		if d.DurationMS < 0 || d.DurationMS > mixMaxID {
			d.DurationMS = 0
		}
		if d.PositionMS < 0 || d.PositionMS > mixMaxID {
			d.PositionMS = 0
		}
	}
	return true
}

type mixIndexReply struct {
	Revision int64 `json:"rev"`
	// nil = index unchanged; [] = clear the old index after a reset.
	Names *[][2]string `json:"names,omitempty"`
}

func localMixRequest(r *http.Request) bool {
	host, _, ok := localControlAuthority(r.Host, 80)
	return isLoopbackRequest(r) && ok && (host == "localhost" || net.ParseIP(host).IsLoopback()) &&
		localControlOriginOK(r) && r.Header.Get("Forwarded") == "" && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == ""
}

func (s *Server) handlePerformanceMixFeed(w http.ResponseWriter, r *http.Request) {
	if !localMixRequest(r) {
		fail(w, http.StatusForbidden, errors.New("local deck control only"))
		return
	}
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, errors.New("expected POST"))
		return
	}
	var f mixFeed
	if !input(w, r, &f) {
		return
	}
	now := time.Now()
	if !f.valid(now.UnixMilli()) {
		fail(w, http.StatusBadRequest, errors.New("invalid deck sample"))
		return
	}
	select {
	case <-s.ensurePerformanceMix():
	default:
		// Restoring a previous session. The next sample retries; do not
		// queue stale snapshots behind filesystem work.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	m := &s.performanceMix
	m.mu.Lock()
	if m.closed || f.At <= m.set.stamp && now.Sub(m.set.last) <= mixMaxGap {
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if m.set.observe(f, now) {
		m.changedLocked()
	}
	var out mixIndexReply
	if f.Gig {
		out.Revision = m.set.revision
		if f.Revision != out.Revision {
			plays := m.set.log.Plays
			names := make([][2]string, 0, len(plays))
			for i := len(plays) - 1; i >= 0; i-- {
				names = append(names, [2]string{plays[i].Title, plays[i].Artist})
			}
			out.Names = &names
		}
	}
	m.mu.Unlock()
	respond(w, out)
}

type mixEdit struct {
	Action  string `json:"action"`
	Session int64  `json:"session"`
	ID      int64  `json:"id"`
}

func (m *mixSet) edit(e mixEdit) int {
	if e.Session != 0 && e.Session != m.log.Session {
		return http.StatusConflict
	}
	switch e.Action {
	case "new":
		m.reset(time.Now())
	case "clearMix":
		m.log.Mixes = []mixCard{}
		m.pairs = [5][5]*mixTransition{}
	case "clearPlay":
		m.log.Plays = []mixPlay{}
		m.revision++
	case "deleteMix":
		i := slices.IndexFunc(m.log.Mixes, func(c mixCard) bool { return c.ID == e.ID })
		if i < 0 {
			return http.StatusNotFound
		}
		m.log.Mixes = slices.Delete(m.log.Mixes, i, i+1)
	case "deletePlay":
		i := slices.IndexFunc(m.log.Plays, func(p mixPlay) bool { return p.ID == e.ID })
		if i < 0 {
			return http.StatusNotFound
		}
		m.log.Plays = slices.Delete(m.log.Plays, i, i+1)
		m.revision++
	default:
		return http.StatusBadRequest
	}
	return http.StatusOK
}

type mixView struct {
	mixJournal
	Persistent bool `json:"persistent"`
	Pending    bool `json:"pending"`
}

func (s *Server) handlePerformanceMix(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var e mixEdit
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if !input(w, r, &e) {
			return
		}
	default:
		fail(w, http.StatusMethodNotAllowed, errors.New("expected GET or POST"))
		return
	}
	select {
	case <-s.ensurePerformanceMix():
	case <-r.Context().Done():
		return
	}
	m := &s.performanceMix
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		fail(w, http.StatusServiceUnavailable, errors.New("memory service is closing"))
		return
	}
	if r.Method == http.MethodGet {
		out := mixView{mixJournal: m.set.snapshot(), Persistent: m.persistent, Pending: m.pending}
		m.mu.Unlock()
		slices.Reverse(out.Plays)
		slices.Reverse(out.Mixes)
		respond(w, out)
		return
	}
	status := m.set.edit(e)
	if status == http.StatusOK {
		if e.Action == "new" {
			m.blocked = false
		}
		m.changedLocked()
	}
	m.mu.Unlock()
	if status != http.StatusOK {
		fail(w, status, errors.New("unknown action, session or record"))
		return
	}
	respond(w, map[string]bool{"ok": true})
}
