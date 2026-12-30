package webui

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// Track Gain on Load of a streamed track (#470). A deck names such a track streaming://<slot>/Track/<number> (its
// TrackUri) and nothing else: its TrackNetworkPath is net://<unit>/(Unknown), and since Engine 5.4.0 its library row
// names no file either. So the reading of the track's stream-overview pass (stream_overview.go), which measures with
// Track Gain's own meter, is kept under the slot and the number, in a file of its own beside those of the libraries,
// and given to every deck that holds the track when the pass ends. Until then the deck's badge says "measuring".

// streamedGainLib starts the name that stands for the library in a streamed track's key. No library has such a uuid,
// so neither the backfill nor the pruning of a library's readings (track_gain_backfill.go) touches the file.
const streamedGainLib = "streamed-"

var streamedGainSlot = lazyre.New(`^[0-9A-Za-z]{1,40}$`)

// streamedGainKey is the key of a streamed track in the loudness store, from the uri a deck gives.
func streamedGainKey(uri string) (trackGainKey, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(uri), "streaming://")
	if !ok {
		return trackGainKey{}, false
	}
	slot, number, ok := strings.Cut(rest, "/Track/")
	id, err := strconv.ParseInt(number, 10, 64)
	if !ok || err != nil || id <= 0 || !streamedGainSlot.MatchString(slot) {
		return trackGainKey{}, false
	}
	return trackGainKey{streamedGainLib + strings.ToLower(slot), id}, true
}

// streamURI is the uri under which a deck knows the track of the job.
func (j streamOverviewJob) streamURI() string {
	if j.uri == "" && j.id > 0 {
		return "streaming://TIDAL/Track/" + strconv.FormatInt(j.id, 10)
	}
	return j.uri
}

// trackGainByStream finds what is known about the level of a streamed track: the reading of an earlier pass, or that a
// pass is on its way (waits). There is no estimate to fall back on: the row's overview is drawn to its own scale.
func (s *Server) trackGainByStream(key trackGainKey) trackGainFound {
	f := trackGainFound{key: key}
	if l, ok := trackGainReading(key, ""); ok {
		f.loud = l
		return f
	}
	f.waits = s.streamedGainPending(key)
	return f
}

// streamedGainPending says whether the stream-overview pass of a streamed track is queued or running.
func (s *Server) streamedGainPending(key trackGainKey) bool {
	if !strings.HasPrefix(key.uuid, streamedGainLib) {
		return false
	}
	s.streamOvMu.Lock()
	q := s.streamOv
	s.streamOvMu.Unlock()
	return q != nil && q.has(func(j streamOverviewJob) bool {
		k, ok := streamedGainKey(j.streamURI())
		return ok && k == key
	})
}

// has says whether a queued or running job satisfies match.
func (q *streamOverviewQueue) has(match func(streamOverviewJob) bool) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.hasActive && match(q.active) {
		return true
	}
	for _, j := range q.pending {
		if match(j) {
			return true
		}
	}
	return false
}

// streamedGainQueued: a pass was queued for the track of the job. A deck that loaded it before that waits for the
// reading from now on.
func (s *Server) streamedGainQueued(job streamOverviewJob) {
	key, ok := streamedGainKey(job.streamURI())
	if !ok || !s.streamedGainPending(key) {
		return
	}
	st := &trackGainState
	st.Lock()
	defer st.Unlock()
	for ch := range st.key {
		if st.key[ch] == key && st.loud[ch] == nil && st.held[ch] == nil && st.measure[ch] != trackGainMeasureQueued {
			st.measure[ch], st.loadAt[ch] = trackGainMeasureQueued, trackGainNow()
		}
	}
}

// streamedGainMeasured keeps the pass's reading of a streamed track and gives it to the decks that hold the track, as a
// finished measurement of a local file: a deck that stands still changes its gain now, one that plays keeps it, and its
// next load finds the reading. A pass runs for every load of a streamed track; the same reading is written once.
func (s *Server) streamedGainMeasured(uri, audioPath string, fl analyzer.FileLoudness) {
	key, ok := streamedGainKey(uri)
	if !ok || math.IsNaN(fl.LUFS) || math.IsInf(fl.LUFS, 0) || math.IsNaN(fl.PeakDB) {
		return
	}
	reading := &analyzer.TrackLoudness{LUFS: math.Round(fl.LUFS*100) / 100, PeakDB: math.Round(math.Max(fl.PeakDB, -200)*100) / 100, PeakKnown: true, Source: analyzer.LoudnessBS1770}
	if have, ok := trackGainReading(key, ""); !ok || have.LUFS != reading.LUFS || have.PeakDB != reading.PeakDB {
		var stamp analyzer.FileStamp
		if fi, err := os.Stat(audioPath); err == nil {
			stamp = analyzer.StampOf(fi)
		}
		if err := analyzer.RecordOwnFileLoudness(key.uuid, key.id, fl, stamp); err != nil {
			log.Printf("track-gain: %s/%d: the reading is not kept: %v", key.uuid, key.id, err) // it still counts for the decks that hold the track
		}
	}
	s.trackGainJobDone(&trackGainJob{key: key}, reading)
}

// tidalGainReference is the level TIDAL's ReplayGain values refer to, in LUFS: that of ReplayGain 2.0. TIDAL's own players add 4 dB to
// the value to play a track at their -14 LUFS.
const tidalGainReference = -18.0

// noteTidalLevel reads the level of one of TIDAL's own tracks from the answer to its load. No file of such a track can be
// measured here, and TIDAL measured it already: trackReplayGain in dB, trackPeakAmplitude with 1 as full scale.
func (g *tidalGateway) noteTidalLevel(id int64, resp *http.Response) {
	readAlong(resp, func(b []byte, zipped bool) {
		var v struct{ TrackReplayGain, TrackPeakAmplitude *float64 }
		if json.Unmarshal(unpacked(b, zipped), &v) != nil || v.TrackReplayGain == nil {
			return
		}
		peak := 1.0 // not given: a track that is never made louder
		if p := v.TrackPeakAmplitude; p != nil && *p > 0 && *p < 1 {
			peak = *p
		}
		level := tidalGainReference - *v.TrackReplayGain
		if *v.TrackReplayGain == 0 && peak == 1 || level < -60 || level > 0 {
			return // 0 and 1 stand for "not measured"
		}
		s := g.s
		s.streamOvMu.Lock()
		defer s.streamOvMu.Unlock()
		select {
		case <-s.closed:
		default:
			s.streamOvWG.Go(func() { // the last bytes of the answer still wait for this read: Engine does not wait for a write to the disk
				s.streamedGainMeasured("streaming://TIDAL/Track/"+strconv.FormatInt(id, 10), "", analyzer.FileLoudness{LUFS: level, PeakDB: 20 * math.Log10(peak)})
			})
		}
	})
}

// streamedGainEnded: the pass of a streamed track is over. Decks that still wait for its reading get none.
func (s *Server) streamedGainEnded(_ context.Context, job streamOverviewJob) {
	if key, ok := streamedGainKey(job.streamURI()); ok && !s.streamedGainPending(key) {
		s.trackGainJobFailed(&trackGainJob{key: key}, nil)
	}
}
