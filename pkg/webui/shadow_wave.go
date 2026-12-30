package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

// A shadow deck's copy is a track of its own to this deck's Engine: it reads the whole copy at every load to draw the large
// waveform, with what its own row says about the song. The source's Engine has drawn that picture already (shadow_engine_wave.go),
// or rekordbox has: it is fetched with the copy and kept beside it, in a form the hook takes (the hook's own file, or
// bridge.OnDemandWave.Encode), and goes with the copy.
//
// A real SC5000 needs 2.4 to 5.1 s for the picture of a song of 3 to 6 minutes, longer than the copy takes. Until it is here the
// copy is not handed to Engine: the deck is as while the copy runs, with the source's own picture on its lane, and nobody hears it.
// Engine loaded at once would calculate another picture. The source's blocks fit a deck with the same Waveform Style; rekordbox's
// picture, where there is one too, is kept beside them for the other style.
const (
	shadowWaveExt  = ".rbwave"
	shadowWavePart = ".rbwave.part" // it is on its way: the hook waits a moment for it (sc_rbw_read_copy)
	shadowWaveMore = ".rb"          // <copy>.rb.rbwave: rekordbox's picture beside the source's Engine's (SC_RBW_COPY_MORE)

	// ShadowCopyWaveRoute is asked by the hook, on its local socket, before Engine calculates a copy that has no picture.
	ShadowCopyWaveRoute = "/v1/enginex/shadow/copy-wave" // SC_RBW_COPY_ASK
)

// How long a copy waits. At about 125 ms for 1,000 blocks a unit draws a song of 10 minutes in 8 s, in the RGB style in 24 s,
// and several times that with its processor busy. Variables so that a test need not wait; production never changes them.
var (
	copyWaveWait  = 2 * time.Minute        // for one song, at most
	copyWaveNone  = 5 * time.Second        // "there is none" is asked again this long: a busy source's job may not have begun
	copyWaveLoad  = 15 * time.Second       // and "not loaded" this long: the source may still be loading the song
	copyWaveAgain = 300 * time.Millisecond // between two questions that are answered at once
)

// copyWave is where the picture of one copy comes from. The shadowState's mu guards it.
type copyWave struct {
	local string   // the copy
	p     peerDeck // the source's deck as it holds the song now
	port  int
	busy  bool     // the picture is being fetched
	hold  bool     // and Engine here has not been given the copy: it waits
	asked []string // the source's loads of the song (deck keys) it has been asked about
}

// fetchShadowWave is rekordbox's large waveform of the track at Engine's address net, from the deck that has its stick: the
// source's, a third one or this one. nil: there is none, or it takes too long.
func (s *Server) fetchShadowWave(ctx context.Context, net string) []byte {
	owner, volume, inside, ok := parseNetFile(net)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rbLinkWaveWait)
	defer cancel()
	if owner != s.ownLinkUUID() {
		b, _, _ := s.linkFile(ctx, owner, volume, inside, rbFileWave, false)
		return b
	}
	mount, enginePath, found := fileOnStick(s.volumeFile(volume, inside), s.onDemandMediaRoot())
	if !found || bridge.Off(mount) {
		return nil
	}
	b, err := s.rekordboxWave(ctx, bridge.OnDemandRequest{Mount: mount, EnginePath: enginePath, EngineKey: -1})
	if err != nil {
		return nil
	}
	return b
}

// fetchCopyWave is the large waveform for a copy of peer p's song: the one the source's Engine made, which is what the source shows,
// else rekordbox's.
func (s *Server) fetchCopyWave(ctx context.Context, p peerDeck, port int) []byte {
	wave, _ := s.fetchCopyWaves(ctx, p, port, nil)
	return wave
}

// fetchCopyWaves is fetchCopyWave, and rekordbox's picture as well where the other is the source's Engine's (more). now: see
// fetchEngineWaveFile.
func (s *Server) fetchCopyWaves(ctx context.Context, p peerDeck, port int, now func() (peerDeck, bool)) (wave, more []byte) {
	rekordbox := make(chan []byte, 1)
	go func() { rekordbox <- s.fetchShadowWave(ctx, p.Net) }()
	wave = s.fetchEngineWaveFile(ctx, p, port, now)
	if wave == nil {
		return <-rekordbox, nil
	}
	return wave, <-rekordbox
}

// noteCopyWave remembers that the copy local is peer p's song. The caller holds sh.mu.
func (sh *shadowState) noteCopyWave(local string, p peerDeck, port int) *copyWave {
	if sh.copyWaves == nil {
		sh.copyWaves = map[string]*copyWave{}
	} else if len(sh.copyWaves) > 32 { // of copies that never came to be
		for path, w := range sh.copyWaves {
			if !w.busy && !regularFile(path) {
				delete(sh.copyWaves, path)
			}
		}
	}
	w := &copyWave{local: local, p: p, port: port}
	sh.copyWaves[local] = w
	return w
}

// copyWaveDeck is the source's deck of copy w as it was last heard of, and whether one of that player's decks holds the song. The
// caller holds sh.mu.
func (sh *shadowState) copyWaveDeck(w *copyWave) (peerDeck, bool) {
	for _, p := range sh.peerDecks {
		if p.ip == w.p.ip && stableTrackKey(p.Key) == stableTrackKey(w.p.Key) {
			return p, true
		}
	}
	return w.p, false
}

// followCopyWaves keeps the source's deck of the pictures under way as the source has it now: it may have loaded the song again, or
// moved it to another deck. The caller holds sh.mu.
func (sh *shadowState) followCopyWaves(p peerDeck) {
	for _, w := range sh.copyWaves {
		if w.busy && w.p.ip == p.ip && stableTrackKey(w.p.Key) == stableTrackKey(p.Key) {
			w.p = p
		}
	}
}

// startCopyWave fetches the picture of copy w beside everything else: wave gets it, after more got the second one (saveShadowWave
// writes both). hold: Engine here has not been given the copy yet and waits, where it takes the source's pictures at all. The caller
// holds sh.mu.
func (s *Server) startCopyWave(w *copyWave, hold bool) (wave, more <-chan []byte) {
	w.busy, w.hold = true, hold && engineSharesWaves()
	if live, ok := s.shadow.copyWaveDeck(w); ok {
		w.p = live
	}
	p, port := w.p, w.port
	if !slices.Contains(w.asked, p.Key) {
		w.asked = append(w.asked[max(0, len(w.asked)-7):], p.Key)
	}
	first, second := make(chan []byte, 1), make(chan []byte, 1)
	go func() {
		own, rekordbox := s.fetchCopyWaves(context.Background(), p, port, func() (peerDeck, bool) {
			s.shadow.mu.Lock()
			defer s.shadow.mu.Unlock()
			return s.shadow.copyWaveDeck(w)
		})
		second <- rekordbox
		first <- own
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		if w.hold && regularFile(w.local) {
			s.shadow.bump() // the copy is there and goes to Engine now
		}
		w.busy, w.hold = false, false
	}()
	return first, second
}

// serveShadowCopyWave: Engine here is about to calculate a copy that has no picture. Its source is asked once more; the hook waits for the
// answer as long as for one that is on its way. 404: not a copy this service knows the source of.
func (s *Server) serveShadowCopyWave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		File string `json:"file"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.shadow.mu.Lock()
	c := s.shadow.copyWaves[req.File]
	var wave, more <-chan []byte
	if c != nil && !c.busy {
		wave, more = s.startCopyWave(c, false) // Engine has the copy already
	}
	s.shadow.mu.Unlock()
	if c == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if wave != nil {
		saveShadowWave(req.File, wave, more) // the picture, or the sign that it comes, is beside the copy when the hook looks
	}
	w.WriteHeader(http.StatusAccepted)
}

// copyAwaitsWave reports whether the copy local is here but Engine is not to load it yet: its picture is still on the way. p: the
// source's deck now. A copy that has no picture asks for it again when the source loads the song again, before Engine here loads the
// copy. The caller holds sh.mu.
func (s *Server) copyAwaitsWave(local string, p peerDeck) bool {
	w := s.shadow.copyWaves[local]
	if w == nil {
		return false
	}
	again := !slices.Contains(w.asked, p.Key) // once for each load: two decks of the source may hold the same file
	w.p = p
	if !w.busy && again {
		if _, err := os.Stat(local + shadowWaveExt); err != nil {
			wave, more := s.startCopyWave(w, true)
			go saveShadowWave(local, wave, more)
		}
	}
	return w.busy && w.hold
}

// saveShadowWave puts the waveform beside the copy local, which may not be published yet. One that is not here by now is saved
// when it comes: the copy does not wait for it. more (optional) has the second picture by then, which goes beside it first.
func saveShadowWave(local string, wave <-chan []byte, more ...<-chan []byte) {
	save := func(b []byte) {
		if len(more) > 0 {
			spare := local + shadowWaveMore + shadowWaveExt
			select {
			case m := <-more[0]:
				if len(m) == 0 || os.WriteFile(spare, m, 0o644) != nil {
					_ = os.Remove(spare)
				}
			default:
			}
		}
		part := local + shadowWavePart
		if len(b) == 0 || os.WriteFile(part, b, 0o644) != nil || os.Rename(part, local+shadowWaveExt) != nil {
			_ = os.Remove(part)
			_ = os.Remove(local + shadowWaveExt)
		}
	}
	select {
	case b := <-wave:
		save(b)
	default:
		_ = os.Remove(local + shadowWaveExt)
		if os.WriteFile(local+shadowWavePart, nil, 0o644) != nil {
			return
		}
		go func() {
			b := <-wave
			save(b)
			// The copy was taken away meanwhile.
			for range 2 {
				if _, err := os.Stat(local); err == nil {
					return
				}
				time.Sleep(2 * time.Second) // or is about to be published
			}
			_ = os.Remove(local + shadowWaveExt)
			_ = os.Remove(local + shadowWaveMore + shadowWaveExt)
			_ = os.Remove(filepath.Dir(local))
		}()
	}
}
