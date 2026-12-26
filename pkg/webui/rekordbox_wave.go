package webui

import (
	"context"
	"net/http"

	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

// RekordboxWaveRoute serves rekordbox's own detail waveform of the file a deck loads, on the UI hook's local socket
// only. The hook fills Engine's large waveform with it, so that it is whole at once.
const RekordboxWaveRoute = "/v1/enginex/rekordbox/track-wave"

func (s *Server) serveRekordboxWave(w http.ResponseWriter, r *http.Request) {
	s.serveRekordboxFile(w, r, rbFileWave)
}

func (s *Server) rekordboxWave(ctx context.Context, track bridge.OnDemandRequest) ([]byte, error) {
	wave, err := s.rbOnDemandBuilder().Wave(ctx, track)
	if err != nil {
		return nil, err
	}
	return wave.Encode(), nil
}
