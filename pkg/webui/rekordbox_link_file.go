package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

// A deck that loads a track from the stick in another deck (Engine Link) has Engine open "net://<owner>/<volume>/Contents/...".
// What rekordbox calculated for the file is on that stick, beside the deck that has it: this deck's stream-sync asks that
// one's for it, for the same two questions the hook asks about a stick of its own (rekordbox_file.go, rekordbox_wave.go).
// Without it Engine reads the whole track over the network a second time for its small RGB waveform, and once more for the
// large one.

// RekordboxPeerFileRoute answers another EngineX deck: GET says whether this deck is the owner, POST gives rekordbox's
// analysis or large waveform of a file on a drive in this deck.
const RekordboxPeerFileRoute = "/peer/rekordbox/track-file"

const (
	rbFileAnalysis = "analysis"
	rbFileWave     = "wave"

	// How long a question may take, a little less than the hook waits (OA_REKORDBOX_WAIT_MS, WF_REKORDBOX_WAIT_MS). Only a
	// deck that has just answered gets this long, for a slow stick: one that does not is given up after rbLinkBudget, as for
	// a row. The owner stops rbLinkAnswerMargin earlier and says so, which is worth asking again.
	rbLinkAnalysisWait = 3400 * time.Millisecond
	rbLinkWaveWait     = 1430 * time.Millisecond
	rbLinkAnswerMargin = 200 * time.Millisecond
	rbLinkMaxFileBody  = 8 << 20
)

func rbLinkFileWait(what string) time.Duration {
	if what == rbFileWave {
		return rbLinkWaveWait
	}
	return rbLinkAnalysisWait
}

type rbPeerFileRequest struct {
	Owner  string `json:"owner"`
	Volume string `json:"volume"`
	Path   string `json:"path"` // inside the volume
	What   string `json:"what"` // rbFileAnalysis or rbFileWave
	RGB    bool   `json:"rgb,omitempty"`
}

// parseNetFile takes Engine's address of a file on a drive in some deck apart. A deck's internal library ("(Unknown)") has
// no rekordbox data.
func parseNetFile(file string) (owner, volume, inside string, ok bool) {
	rest, isNet := strings.CutPrefix(file, "net://")
	host, rest, more := strings.Cut(rest, "/")
	volume, inside, deeper := strings.Cut(rest, "/")
	owner = normalizeLinkUUID(host)
	return owner, volume, inside, isNet && more && deeper && owner != "" && inside != "" && volumeNameOK(volume)
}

func volumeNameOK(volume string) bool {
	return volume != "" && volume != "." && volume != ".." && volume != "(Unknown)" && !strings.ContainsAny(volume, "/\\")
}

// volumeFile is the file inside a drive of this deck, by the name Engine gives the drive on the network. There a real unit
// writes the socket behind the label ("KDATA (USB 2)"), which the folder of the mount does not have. The folder with just
// that name comes first: a label can end like that itself. Then the one with the label, or of two drives with one label
// (the second one's folder has a number behind it) the one that has the file. Two copies of one stick hold the same file: either will do.
// Two different files by one name: nobody here can tell them apart, and no picture is better than another song's.
func (s *Server) volumeFile(volume, inside string) string {
	root := s.onDemandMediaRoot()
	file := filepath.Join(root, volume, inside)
	i := strings.LastIndex(volume, " (")
	if i <= 0 || !strings.HasSuffix(volume, ")") || !volumeNameOK(volume[:i]) {
		return file
	}
	if _, err := os.Lstat(filepath.Join(root, volume)); !errors.Is(err, fs.ErrNotExist) {
		return file
	}
	label := volume[:i]
	file = ""
	drives, _ := os.ReadDir(root)
	for _, d := range drives {
		number, same := strings.CutPrefix(d.Name(), label)
		if !same || !d.IsDir() || strings.Trim(number, " _-.()0123456789") != "" {
			continue
		}
		other := filepath.Join(root, d.Name(), inside)
		if !regularAudioFile(other) {
			continue
		}
		if file == "" {
			file = other
		} else if !sameSize(file, other) {
			return "" // mount suffixes are not socket IDs, and the request has no track identity
		}
	}
	return file
}

func sameSize(a, b string) bool {
	x, errA := os.Stat(a)
	y, errB := os.Stat(b)
	return errA == nil && errB == nil && x.Size() == y.Size()
}

// peerFileKey is where a deck that has no RekordboxPeerFileRoute is remembered as such, apart from the row fill's note.
func peerFileKey(owner string) string { return owner + " " + RekordboxPeerFileRoute }

// linkFile asks the deck that has the file's drive. A nil body comes with the status to give the hook: below 500 Engine
// does the work itself, at 500 and above, for a deck that is there, it is worth asking again.
func (s *Server) linkFile(ctx context.Context, owner, volume, inside, what string, rgb bool) (body []byte, status int, err error) {
	if s.isLinkPeerNegCached(peerFileKey(owner), time.Now()) {
		return nil, http.StatusNotFound, errors.New("the other deck has no such answer (cached)")
	}
	payload, err := json.Marshal(rbPeerFileRequest{Owner: owner, Volume: volume, Path: inside, What: what, RGB: rgb})
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	ctx, cancel := context.WithTimeout(ctx, rbLinkFileWait(what))
	defer cancel()
	deck := s.liveLinkOwner(ctx, owner, volume)
	if deck.unsupported {
		s.setLinkPeerNegCached(peerFileKey(owner), time.Now())
		return nil, http.StatusNotFound, errors.New("the other deck has no such answer")
	}
	if deck.endpoint == "" || deck.notFound {
		return nil, http.StatusNotFound, errors.New("the other deck does not answer")
	}
	body, status, err = s.fetchLinkFile(ctx, deck.endpoint, owner, payload)
	if status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// It answered a moment ago, so its stick is slow. It goes on with the analysis: the next question finds it done.
		return nil, http.StatusGatewayTimeout, err
	}
	if status == 0 { // it went away in the middle
		s.clearCachedLinkPeer(owner, deck.endpoint)
		status = http.StatusNotFound
	}
	return body, status, err
}

// liveLinkOwner is the deck owner, which has answered just now, within the time a row's question has.
func (s *Server) liveLinkOwner(ctx context.Context, owner, volume string) rbLinkOwnerResult {
	ctx, cancel := context.WithTimeout(ctx, s.rbLinkBudget())
	defer cancel()
	deck := s.resolveLinkOwner(ctx, owner, "", volume, "")
	if deck.endpoint == "" {
		return deck
	}
	live := s.probeLinkOwner(ctx, deck.endpoint, owner, "", volume)
	if !live.verified { // another deck has the address now, or nobody
		s.clearCachedLinkPeer(owner, deck.endpoint)
		return s.resolveLinkOwner(ctx, owner, "", volume, deck.endpoint)
	}
	if !live.unsupported {
		s.setCachedLinkPeer(owner, deck.endpoint, time.Now())
	}
	return live
}

// fetchLinkFile is one request to one deck. status 0: no answer, or one that is not the owner's.
func (s *Server) fetchLinkFile(ctx context.Context, endpoint, owner string, payload []byte) (body []byte, status int, err error) {
	s.rbLinkPeerHTTPCount.Add(1)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.linkPeerURL(endpoint, RekordboxPeerFileRoute), bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.rbLinkHTTPClient().Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if normalizeLinkUUID(resp.Header.Get("X-RB-Owner")) != owner {
		return nil, 0, fmt.Errorf("another deck answered %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, errors.New("the other deck: " + strings.TrimSpace(resp.Header.Get("X-RB-Status")))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, rbLinkMaxFileBody+1))
	if err != nil {
		return nil, 0, err
	}
	if len(b) > rbLinkMaxFileBody || len(b) < 5 || string(b[:3]) != "RBX" {
		return nil, http.StatusNotFound, errors.New("the other deck's answer cannot be used")
	}
	return b, http.StatusOK, nil
}

// serveRekordboxFile answers one question of this deck's hook about a file, on a drive here or in another deck.
func (s *Server) serveRekordboxFile(w http.ResponseWriter, r *http.Request, what string) {
	var req rbFileRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if strings.HasPrefix(req.File, "net://") {
		owner, volume, inside, ok := parseNetFile(req.File)
		if !ok {
			w.Header().Set("X-RB-Status", "not_found")
			fail(w, http.StatusNotFound, errors.New("no drive's file"))
			return
		}
		if owner != s.ownLinkUUID() {
			body, status, err := s.linkFile(r.Context(), owner, volume, inside, what, req.RGB)
			if body == nil {
				w.Header().Set("X-RB-Status", "link")
				fail(w, status, err)
				return
			}
			writeRekordboxFile(w, body)
			return
		}
		req.File = s.volumeFile(volume, inside)
	}
	s.answerRekordboxFile(w, r.Context(), what, req)
}

// answerRekordboxFile answers from a drive in this deck.
func (s *Server) answerRekordboxFile(w http.ResponseWriter, ctx context.Context, what string, req rbFileRequest) {
	defer s.noteRBLoad()()
	mount, enginePath, found := fileOnStick(req.File, s.onDemandMediaRoot())
	if !found || bridge.Off(mount) {
		w.Header().Set("X-RB-Status", "not_found")
		fail(w, http.StatusNotFound, errors.New("volume not found"))
		return
	}
	track := bridge.OnDemandRequest{Mount: mount, EnginePath: enginePath, EngineKey: -1}
	var body []byte
	var err error
	if what == rbFileWave {
		body, err = s.rekordboxWave(ctx, track)
	} else {
		body, err = s.rekordboxAnalysis(ctx, track, req.RGB)
	}
	if err != nil {
		writeOnDemandError(w, err)
		return
	}
	writeRekordboxFile(w, body)
}

func writeRekordboxFile(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

func (s *Server) handlePeerRekordboxFile(w http.ResponseWriter, r *http.Request) {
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
	if r.Method == http.MethodGet {
		if normalizeLinkUUID(r.URL.Query().Get("owner")) != own {
			writeOnDemandError(w, bridge.ErrOnDemandNotFound)
			return
		}
		w.Header().Set("X-RB-Status", "owner")
		w.WriteHeader(http.StatusOK)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), rbLinkAnalysisWait-rbLinkAnswerMargin)
	defer cancel()
	// Slots of their own: a picture of a slow stick must not hold up a load's row, which has the cues and rbLinkBudget.
	release, err := s.acquireLANSlot(ctx, &s.rbLinkFileQueued, &s.rbLinkFileSem)
	if err != nil {
		if errors.Is(err, errLinkLANBusy) {
			w.Header().Set("X-RB-Status", "busy")
			fail(w, http.StatusServiceUnavailable, err)
			return
		}
		writeOnDemandError(w, err)
		return
	}
	defer release()
	var req rbPeerFileRequest
	if !decodePeerJSON(ctx, w, r, &req) {
		return
	}
	if normalizeLinkUUID(req.Owner) != own || !volumeNameOK(req.Volume) || req.What != rbFileAnalysis && req.What != rbFileWave {
		writeOnDemandError(w, bridge.ErrOnDemandNotFound)
		return
	}
	ctx, stop := context.WithTimeout(ctx, rbLinkFileWait(req.What)-rbLinkAnswerMargin)
	defer stop()
	s.answerRekordboxFile(w, ctx, req.What, rbFileRequest{File: s.volumeFile(req.Volume, req.Path), RGB: req.RGB})
}
