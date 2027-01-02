package webui

// This path can only read the real-time scheduler's existing, matched
// telemetry load. It never starts a render, opens audio or fetches a URI.
// Lock order follows feedLiveStemsDecks (service -> controller -> scheduler).
func (s *Server) liveVocalEnvelope(sample radarDeckSample) (*vocalEnvelope, string) {
	svc := s.liveStems
	d := sample.state
	i := d.Deck - 1
	if svc == nil || i < 0 || i >= 4 || sample.fileStems {
		return nil, "missing"
	}
	if !svc.mu.TryLock() {
		return nil, "pending"
	}
	defer svc.mu.Unlock()
	c := svc.ctrl
	if svc.closed || svc.sched == nil || c == nil || !c.Active() {
		return nil, "missing"
	}
	f := &svc.feeds[i]
	if !f.matchesRadar(sample) {
		return nil, "missing"
	}
	if !c.mu.TryLock() {
		return nil, "pending"
	}
	defer c.mu.Unlock()
	if !c.Active() || c.ClearEpoch() != f.owner.epoch {
		return nil, "missing"
	}
	if !f.owner.claimed && c.active[i] == "" && c.pending[i] == nil {
		return nil, "rendering"
	}
	// A manual load can replace telemetry, even at the same path.
	if c.automatic[i] != f.owner {
		return nil, "missing"
	}
	if c.pending[i] != nil || f.stream != nil && f.path == "" {
		return nil, "rendering"
	}
	// An owned local load without a pending request or active track
	// has already failed. Do not leave the player waiting indefinitely.
	if c.active[i] == "" || c.active[i] != f.path {
		return nil, "missing"
	}
	ms, levels := svc.sched.VocalActivity(d.Deck)
	if ms <= 0 || len(levels) == 0 {
		return nil, "rendering"
	}
	return &vocalEnvelope{ms: ms, levels: levels}, ""
}

// An equal duration, title, basename or deck number is not a track ID.
// A stream's local download path is not an identifier for a different feed.
func (f *liveDeckFeed) matchesRadar(sample radarDeckSample) bool {
	if f.owner == nil {
		return false
	}
	if f.stream != nil {
		return !f.stream.stopped && sample.streamID > 0 && sample.streamID == f.stream.id
	}
	return sample.streamID == 0 && sample.state.Net != "" && sample.state.Net == f.net
}
