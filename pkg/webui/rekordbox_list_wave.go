package webui

// The small waveforms in the list of a rekordbox stick that is in another deck (Engine Link).
//
// Engine draws a list row's waveform from the library's own row, and a rekordbox stick's rows carry none: on the deck with
// the stick the UI hook draws them from the stick's ANLZ files (tools/ui-mod/rekordbox_browse.h). The linked deck has no
// such files. Its hook asks this deck's service on the local socket, row by row as Engine's list reads them; this asks the
// deck with the stick (RekordboxPeerListWavesRoute), which answers with the same picture its own list shows
// (pkg/bridge/listwave.go), and keeps the answers. Nothing is written anywhere, and nothing here ever makes a LOAD wait: a
// question that is not answered in time leaves the row as Engine draws it, and one is never asked for a track that is
// loading.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

const (
	// RekordboxListWavesRoute is the hook's question, on the local socket only.
	RekordboxListWavesRoute = "/v1/enginex/rekordbox/list-waves"
	// RekordboxPeerListWavesRoute answers another EngineX deck about the stick in this one.
	RekordboxPeerListWavesRoute = "/peer/rekordbox/list-waves"

	rbListMagic = "RBLW1"
	// How long the hook's question is held before it is told to ask again, a little less than the hook waits
	// (SC_RBB_LINK_WAIT_MS). The question to the other deck goes on, and its answer is kept for the next time.
	rbListAnswerWait = 200 * time.Millisecond
	rbListPeerBudget = 600 * time.Millisecond // the other deck's own limit for one question
	rbListKeepCap    = 512                    // pictures of linked decks' sticks, about 1.6 MB
	rbListKeep       = 10 * time.Minute
	rbListKeepNone   = 30 * time.Second
	rbListKeepNoLib  = 10 * time.Second
	rbListPeerSlots  = 2
	rbListDownFor    = 2 * time.Second // a deck that did not answer is not asked again for this long
)

var (
	errListLater       = errors.New("not answered yet")
	errListNoLibrary   = errors.New("no rekordbox library there")
	errListUnsupported = errors.New("the other deck has no list pictures")
	errListSilent      = errors.New("the other deck does not answer")
)

type rbListRequest struct {
	DB    string  `json:"db,omitempty"`    // the hook: Engine's address of the linked library (net://.../m.db)
	Epoch string  `json:"epoch,omitempty"` // the hook: changes when Engine opens that library again
	Owner string  `json:"owner,omitempty"` // between decks: the Engine Link id of the deck asked
	Vol   string  `json:"vol,omitempty"`
	UUID  string  `json:"uuid"` // the library's own id
	IDs   []int64 `json:"ids"`
}

// A newly opened overlay can have the same UUID and row IDs but different pictures.
type rbListLibrary struct{ owner, uuid, epoch string }

type rbListKey struct {
	lib rbListLibrary
	id  int64
}

type rbListEntry struct {
	raw   []byte // nil: that row has no picture
	until time.Time
	used  uint64
}

type rbListFlight struct {
	done chan struct{}
	err  error
}

// rbListState is what the service keeps for both sides of the question.
type rbListState struct {
	mu      sync.Mutex
	tick    uint64
	kept    map[rbListKey]*rbListEntry
	noLib   map[rbListLibrary]time.Time
	heard   map[string]time.Time // by owner: the deck's last answer
	silent  map[string]time.Time // by owner: the last question it did not answer, since that answer
	flights map[rbListKey]*rbListFlight
	serving atomic.Int32 // questions of other decks being answered
	loads   atomic.Int32 // questions of a LOAD being answered
}

// noteRBLoad marks a question a LOAD waits for, until the returned function is called: list pictures wait meanwhile.
func (s *Server) noteRBLoad() func() {
	s.rbList.loads.Add(1)
	return func() { s.rbList.loads.Add(-1) }
}

func (s *Server) rbLoadRunning() bool {
	if s.rbList.loads.Load() > 0 {
		return true
	}
	s.rbOnDemandCacheMu.Lock()
	defer s.rbOnDemandCacheMu.Unlock()
	return len(s.rbOnDemandFlights) > 0
}

func writeListWaves(w http.ResponseWriter, waves []bridge.ListWave) {
	b := append(make([]byte, 0, 6+len(waves)*(9+bridge.ListWaveLen)), rbListMagic...)
	b = append(b, byte(len(waves)))
	for _, v := range waves {
		b = binary.LittleEndian.AppendUint64(b, uint64(v.ID))
		b = append(b, byte(v.State))
		if v.State == bridge.ListWavePicture {
			b = append(b, v.Raw...)
		}
	}
	writeRekordboxFile(w, b)
}

func parseListWaves(b []byte) ([]bridge.ListWave, bool) {
	if len(b) < 6 || string(b[:5]) != rbListMagic || int(b[5]) > bridge.ListWaveMaxIDs {
		return nil, false
	}
	out := make([]bridge.ListWave, b[5])
	b = b[6:]
	for i := range out {
		if len(b) < 9 {
			return nil, false
		}
		out[i] = bridge.ListWave{ID: int64(binary.LittleEndian.Uint64(b)), State: bridge.ListWaveState(b[8])}
		b = b[9:]
		if out[i].State == bridge.ListWavePicture {
			if len(b) < bridge.ListWaveLen {
				return nil, false
			}
			out[i].Raw, b = b[:bridge.ListWaveLen:bridge.ListWaveLen], b[bridge.ListWaveLen:]
		}
	}
	return out, len(b) == 0
}

func validListIDs(ids []int64) bool {
	if len(ids) == 0 || len(ids) > bridge.ListWaveMaxIDs {
		return false
	}
	for _, id := range ids {
		if id <= 0 || id > math.MaxInt64/2 {
			return false
		}
	}
	return true
}

// handlePeerRekordboxListWaves answers a linked deck about the stick in this one.
func (s *Server) handlePeerRekordboxListWaves(w http.ResponseWriter, r *http.Request) {
	if !isLANPeerRequest(r) {
		fail(w, http.StatusForbidden, errors.New("LAN peers only"))
		return
	}
	own := s.ownLinkUUID()
	if own == "" {
		writeOnDemandError(w, bridge.ErrOnDemandUnavailable)
		return
	}
	w.Header().Set("X-RB-Owner", own)
	// Never more than a couple at a time, and none waits in a queue: a list asks again when it is read again.
	if s.rbList.serving.Add(1) > rbListPeerSlots {
		s.rbList.serving.Add(-1)
		w.Header().Set("X-RB-Status", "busy")
		fail(w, http.StatusServiceUnavailable, errLinkLANBusy)
		return
	}
	defer s.rbList.serving.Add(-1)
	ctx, cancel := context.WithTimeout(r.Context(), rbListPeerBudget)
	defer cancel()
	var req rbListRequest
	if !decodePeerJSON(ctx, w, r, &req) {
		return
	}
	if normalizeLinkUUID(req.Owner) != own || !validRBStageUUID(req.UUID) || !validListIDs(req.IDs) {
		w.Header().Set("X-RB-Status", "bad_request")
		fail(w, http.StatusBadRequest, errors.New("owner, library and ids required"))
		return
	}
	mount, ok := s.findMountedStickByUUID(req.UUID, req.Vol)
	if !ok {
		writeOnDemandError(w, bridge.ErrOnDemandNotFound)
		return
	}
	waves, err := s.rbOnDemandBuilder().ListWaves(ctx, mount, req.UUID, req.IDs, s.rbLoadRunning)
	if err != nil {
		writeOnDemandError(w, err)
		return
	}
	writeListWaves(w, waves)
}

// serveRekordboxListWaves answers this deck's hook about rows of a library in a linked deck.
func (s *Server) serveRekordboxListWaves(w http.ResponseWriter, r *http.Request) {
	var req rbListRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	owner, vol, ok := parseNetDBPath(req.DB)
	if !ok || !validRBStageUUID(req.UUID) || !validListIDs(req.IDs) {
		w.Header().Set("X-RB-Status", "bad_request")
		fail(w, http.StatusBadRequest, errors.New("a linked library, its id and row ids required"))
		return
	}
	if s.isLinkPeerNegCached(listPeerKey(owner), time.Now()) {
		w.Header().Set("X-RB-Status", "peer_unsupported")
		fail(w, http.StatusNotFound, errListUnsupported)
		return
	}
	lib := rbListLibrary{owner, req.UUID, req.Epoch}
	l := &s.rbList
	out := make([]bridge.ListWave, len(req.IDs))
	var wanted []int64
	var waits []*rbListFlight
	now := time.Now()
	l.mu.Lock()
	if until, gone := l.noLib[lib]; gone && now.Before(until) {
		l.mu.Unlock()
		w.Header().Set("X-RB-Status", "no_library")
		fail(w, http.StatusNotFound, errListNoLibrary)
		return
	}
	// A deck that has just not answered: the hook hears so at once and leaves it alone, instead of waiting for it again.
	down := now.Sub(l.silent[owner]) < rbListDownFor
	for _, id := range req.IDs {
		k := rbListKey{lib, id}
		if e := l.kept[k]; e != nil && now.Before(e.until) || down {
			continue
		}
		if f := l.flights[k]; f != nil {
			waits = append(waits, f)
			continue
		}
		wanted = append(wanted, id)
	}
	if len(wanted) > 0 {
		f := &rbListFlight{done: make(chan struct{})}
		if l.flights == nil {
			l.flights = map[rbListKey]*rbListFlight{}
		}
		for _, id := range wanted {
			l.flights[rbListKey{lib, id}] = f
		}
		waits = append(waits, f)
		go s.fetchListWaves(f, lib, rbListRequest{Owner: owner, Vol: vol, UUID: req.UUID, IDs: wanted})
	}
	l.mu.Unlock()

	wait := time.NewTimer(rbListAnswerWait)
	defer wait.Stop()
	var failed error
	if down {
		failed = errListSilent
	}
	for _, f := range waits {
		select {
		case <-f.done:
			if f.err != nil {
				failed = f.err
			}
		case <-wait.C:
			// The first question finds the other deck, which takes its time: ask again. One that has answered before and
			// does not now is not answering.
			failed = errListLater
			l.mu.Lock()
			if _, known := l.heard[owner]; known {
				failed = errListSilent
			}
			l.mu.Unlock()
		case <-r.Context().Done():
			return
		}
		if errors.Is(failed, errListLater) || errors.Is(failed, errListSilent) {
			break
		}
	}

	found := false
	now = time.Now()
	l.mu.Lock()
	for i, id := range req.IDs {
		out[i] = bridge.ListWave{ID: id, State: bridge.ListWaveLater}
		if e := l.kept[rbListKey{lib, id}]; e != nil && now.Before(e.until) {
			l.tick++
			e.used = l.tick
			out[i].State = bridge.ListWaveNone
			if e.raw != nil {
				out[i].State, out[i].Raw = bridge.ListWavePicture, e.raw
			}
			found = true
		}
	}
	l.mu.Unlock()
	switch {
	case found || failed == nil:
		writeListWaves(w, out)
	case errors.Is(failed, errListUnsupported):
		w.Header().Set("X-RB-Status", "peer_unsupported")
		fail(w, http.StatusNotFound, failed)
	case errors.Is(failed, errListNoLibrary):
		w.Header().Set("X-RB-Status", "no_library")
		fail(w, http.StatusNotFound, failed)
	case errors.Is(failed, errListLater):
		w.Header().Set("X-RB-Status", "later")
		fail(w, http.StatusTooManyRequests, failed) // the hook asks again soon and holds it against nobody
	default:
		w.Header().Set("X-RB-Status", "unavailable")
		fail(w, http.StatusServiceUnavailable, failed)
	}
}

func listPeerKey(owner string) string { return owner + " " + RekordboxPeerListWavesRoute }

// fetchListWaves asks the deck with the stick once and keeps what it says. It has a time limit of its own: the hook's
// question may have been answered "later" long before.
func (s *Server) fetchListWaves(f *rbListFlight, lib rbListLibrary, req rbListRequest) {
	owner := lib.owner
	ctx, cancel := context.WithTimeout(context.Background(), s.rbLinkBudget())
	defer cancel()
	waves, err := s.askListWaves(ctx, owner, req)
	l := &s.rbList
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range req.IDs {
		delete(l.flights, rbListKey{lib, id})
	}
	switch {
	case err == nil || errors.Is(err, errListNoLibrary) || errors.Is(err, errListLater) || errors.Is(err, errListUnsupported):
		if l.heard == nil || len(l.heard) >= 16 {
			l.heard = map[string]time.Time{}
		}
		l.heard[owner] = now
		delete(l.silent, owner)
	default:
		if l.silent == nil || len(l.silent) >= 16 {
			l.silent = map[string]time.Time{}
		}
		if _, was := l.silent[owner]; !was { // once for each time it stops answering
			log.Printf("stream-sync: list pictures of a linked deck: %v", err)
		}
		l.silent[owner] = now
	}
	switch {
	case errors.Is(err, errListNoLibrary):
		if l.noLib == nil || len(l.noLib) >= 16 {
			l.noLib = map[rbListLibrary]time.Time{}
		}
		l.noLib[lib] = now.Add(rbListKeepNoLib)
	case err == nil:
		for _, v := range waves {
			switch v.State {
			case bridge.ListWavePicture:
				l.keep(rbListKey{lib, v.ID}, bytes.Clone(v.Raw), now.Add(rbListKeep))
			case bridge.ListWaveNone:
				l.keep(rbListKey{lib, v.ID}, nil, now.Add(rbListKeepNone))
			}
		}
	}
	f.err = err
	close(f.done)
}

// keep is called with mu held.
func (l *rbListState) keep(k rbListKey, raw []byte, until time.Time) {
	if l.kept == nil {
		l.kept = map[rbListKey]*rbListEntry{}
	}
	if l.kept[k] == nil && len(l.kept) >= rbListKeepCap {
		var oldest rbListKey
		var used uint64 = math.MaxUint64
		for key, e := range l.kept {
			if e.used < used {
				oldest, used = key, e.used
			}
		}
		delete(l.kept, oldest)
	}
	l.tick++
	l.kept[k] = &rbListEntry{raw: raw, until: until, used: l.tick}
}

// askListWaves is one question to the deck that has the library's stick.
func (s *Server) askListWaves(ctx context.Context, owner string, req rbListRequest) ([]bridge.ListWave, error) {
	if owner == s.ownLinkUUID() {
		mount, ok := s.findMountedStickByUUID(req.UUID, req.Vol)
		if !ok {
			return nil, errListNoLibrary
		}
		return s.rbOnDemandBuilder().ListWaves(ctx, mount, req.UUID, req.IDs, s.rbLoadRunning)
	}
	// Without the library's id the deck is looked for on the route for files (every EngineX with Engine Link loads has
	// it), never on the LOAD's: browsing changes nothing about what a LOAD asks.
	deck := s.resolveLinkOwner(ctx, owner, "", req.Vol, "")
	switch {
	case deck.unsupported && deck.verified:
		s.setLinkPeerNegCached(listPeerKey(owner), time.Now())
		return nil, errListUnsupported
	case deck.endpoint == "":
		return nil, errors.New("the other deck does not answer")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	s.rbLinkPeerHTTPCount.Add(1)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, s.linkPeerURL(deck.endpoint, RekordboxPeerListWavesRoute), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := s.rbLinkHTTPClient().Do(hr)
	if err != nil {
		s.clearCachedLinkPeer(owner, deck.endpoint) // the next question looks for the deck again
		return nil, err
	}
	defer resp.Body.Close()
	answerOwner := normalizeLinkUUID(resp.Header.Get("X-RB-Owner"))
	if answerOwner != "" && answerOwner != owner {
		s.clearCachedLinkPeer(owner, deck.endpoint)
		return nil, errListLater // resolve the owner again on the very next request
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(6+bridge.ListWaveMaxIDs*(9+bridge.ListWaveLen))+1))
	if err != nil {
		return nil, err
	}
	answered := answerOwner == owner
	status := resp.Header.Get("X-RB-Status")
	if waves, ok := parseListWaves(body); ok && answered && resp.StatusCode == http.StatusOK {
		return waves, nil
	}
	switch {
	case answered && (status == "not_found" || status == "uuid_mismatch"):
		return nil, errListNoLibrary
	case status != "":
		return nil, errListLater
	case s.peerDecksHasLink(ctx, deck.endpoint, owner):
		// That deck, and no such question: an older EngineX.
		s.setLinkPeerNegCached(listPeerKey(owner), time.Now())
		return nil, errListUnsupported
	}
	s.clearCachedLinkPeer(owner, deck.endpoint)
	return nil, errors.New("another deck has that address now")
}
