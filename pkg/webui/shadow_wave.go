package webui

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

// A shadow deck's copy is a track of its own to this deck's Engine: it reads the whole copy at every load to draw the large
// waveform. Where the source is on a rekordbox stick, or the source's Engine has drawn it (shadow_engine_wave.go), the picture
// exists. It is fetched with the copy and kept beside it, in a form the hook takes (bridge.OnDemandWave.Encode, or the hook's own
// file), and goes with the copy.
const (
	shadowWaveExt  = ".rbwave"
	shadowWavePart = ".rbwave.part" // it is on its way: the hook waits a moment for it (sc_rbw_read_copy)
)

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
	mount, enginePath, found := fileOnStick(filepath.Join(s.onDemandMediaRoot(), volume, inside), s.onDemandMediaRoot())
	if !found || bridge.Off(mount) {
		return nil
	}
	b, err := s.rekordboxWave(ctx, bridge.OnDemandRequest{Mount: mount, EnginePath: enginePath, EngineKey: -1})
	if err != nil {
		return nil
	}
	return b
}

// fetchCopyWave is the large waveform for a copy of peer p's song: rekordbox's, else the one the source's Engine made.
func (s *Server) fetchCopyWave(ctx context.Context, p peerDeck, port int) []byte {
	own := make(chan []byte, 1)
	go func() { own <- s.fetchEngineWaveFile(ctx, p, port) }()
	if b := s.fetchShadowWave(ctx, p.Net); b != nil {
		return b
	}
	return <-own
}

// saveShadowWave puts the waveform beside the copy local, which is not published yet. One that is not here by now is saved
// when it comes: the copy does not wait for it.
func saveShadowWave(local string, wave <-chan []byte) {
	save := func(b []byte) {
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
			_ = os.Remove(filepath.Dir(local))
		}()
	}
}
