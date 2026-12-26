package webui

import (
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// Track Gain on Load: what the deck's screen shows in the header badge. GET /v1/enginex/trackgain/status[?deck=N].
//
// The badge must show the gain the hook APPLIED. Only the hook knows it: it takes the board's peak ceiling and the level
// of the setting into account, and the console knows neither. So the hook publishes, from its settings poll thread (never
// the audio callback) and only when it changes, one record per mixer channel in /run/enginex/track-gain-applied
// (tools/ui-mod/trackgain.h, struct sc_tg_applied): 4 records of 32 bytes, little-endian, the same sequence guard as the
// feed: u32 seq, u32 flags (1 a gain is in force, 2 the track's peak ceiling or the floor limited it), u32 channel (1-4),
// u32 serial (the serial of the feed record the gain comes from), f32 applied dB, f32 LUFS, f32 cap dB (the highest gain
// the track's peak allows), u32 unused. This handler pairs that record with the console's own picture of the deck
// (the track's source, the state of its measurement) and answers per deck. The UI tick asks every 2 s while a badge can
// show, every second while one is waiting for a measurement or for the hook.
//
// States:
//
//	measuring  the estimate (or nothing yet) is applied, the file's measurement is queued or running. It stays while the
//	           track's job is in the queue (a long file on a busy deck takes minutes), up to trackGainMeasureMax; with no job
//	           for the track (lost, never queued) it ends after trackGainMeasureWait. A failed measurement is "estimate".
//	measured   the BS.1770 reading of the file is applied (the sidecar's, or the measurement just finished)
//	kept       the measurement arrived while the deck played: the estimate stays, the next load uses the reading
//	estimate   no measurement can come (a file that gave no reading): the estimate is applied
//	hidden     nothing to show; reason says why ("none": no track or nothing known of it, "line": channel on Line/Phono,
//	           "inactive": the hook applies no gain, "hook": the hook did not answer within trackGainAppliedWait)
//
// pending is set while the hook has not yet published the record for the feed's latest post (it polls every 250 ms): the
// badge then keeps what it showed.
var trackGainAppliedPath = "/run/enginex/track-gain-applied"

const (
	trackGainAppliedActive  = 1
	trackGainAppliedLimited = 2
	trackGainAppliedWait    = 3 * time.Second
	trackGainMeasureWait    = 30 * time.Second // with no job in the queue for the track: after this the badge stops saying "measuring"
	trackGainMeasureMax     = 10 * time.Minute // safety limit when a job is in the queue: after this the badge stops anyway (the reading still applies if it arrives)
)

// Badge states.
const (
	trackGainStateHidden    = "hidden"
	trackGainStateMeasuring = "measuring"
	trackGainStateMeasured  = "measured"
	trackGainStateKept      = "kept"
	trackGainStateEstimate  = "estimate"
)

// trackGainApplied is one record of the hook's file.
type trackGainApplied struct {
	flags, channel, serial uint32
	db, lufs, capDB        float32
}

// trackGainReadApplied reads the hook's four records; a record that is missing, being written or not for its channel
// is nil.
func trackGainReadApplied() (out [4]*trackGainApplied) {
	f, err := os.Open(trackGainAppliedPath)
	if err != nil {
		return
	}
	defer f.Close()
	for ch := 0; ch < 4; ch++ {
		off := int64(ch) * trackGainRecordSize
		for try := 0; try < 3; try++ {
			var b [trackGainRecordSize]byte
			if n, _ := f.ReadAt(b[:], off); n != trackGainRecordSize {
				break
			}
			seq := binary.LittleEndian.Uint32(b[:4])
			if seq == 0 {
				break // never written
			}
			if seq&1 != 0 {
				continue // the hook is in it
			}
			var again [4]byte
			if n, _ := f.ReadAt(again[:], off); n != 4 || binary.LittleEndian.Uint32(again[:]) != seq {
				continue
			}
			if binary.LittleEndian.Uint32(b[8:]) != uint32(ch+1) {
				break
			}
			out[ch] = &trackGainApplied{
				flags:   binary.LittleEndian.Uint32(b[4:]),
				channel: uint32(ch + 1),
				serial:  binary.LittleEndian.Uint32(b[12:]),
				db:      math.Float32frombits(binary.LittleEndian.Uint32(b[16:])),
				lufs:    math.Float32frombits(binary.LittleEndian.Uint32(b[20:])),
				capDB:   math.Float32frombits(binary.LittleEndian.Uint32(b[24:])),
			}
			break
		}
	}
	return
}

type trackGainDeckStatus struct {
	Deck         int      `json:"deck"`
	State        string   `json:"state"`
	Reason       string   `json:"reason,omitempty"`
	Source       string   `json:"source,omitempty"`
	LUFS         *float64 `json:"lufs,omitempty"`         // the reading the gain comes from
	AppliedDB    *float64 `json:"appliedDb,omitempty"`    // what the hook applies
	Limited      bool     `json:"limited,omitempty"`      // held back by the board's ceiling, the track's peak or the floor
	MeasuredLUFS *float64 `json:"measuredLufs,omitempty"` // kept: the reading that the next load will use
	Pending      bool     `json:"pending,omitempty"`      // the hook has not yet answered the latest feed record
	Track        string   `json:"track,omitempty"`        // "<library uuid>/<id>" of the deck's track: the badge keeps its value across a pending answer only for the same track
}

func trackGainRound(v float64) *float64 {
	v = math.Round(v*100) / 100
	return &v
}

// trackGainDeckStatusLocked works out the badge of channel ch. Caller holds the state's lock.
// jobActive says whether the track's job is queued or running in the track gain queue.
func trackGainDeckStatusLocked(ch int, hook *trackGainApplied, jobActive bool) trackGainDeckStatus {
	st := &trackGainState
	out := trackGainDeckStatus{Deck: ch + 1, State: trackGainStateHidden}
	if st.line[ch] {
		out.Reason = "line"
		return out
	}
	if st.key[ch].id > 0 {
		out.Track = st.key[ch].uuid + "/" + strconv.FormatInt(st.key[ch].id, 10)
	}
	limit := trackGainMeasureWait
	if jobActive {
		limit = trackGainMeasureMax
	}
	waiting := st.measure[ch] == trackGainMeasureQueued && trackGainNow().Sub(st.loadAt[ch]) <= limit
	cur := st.loud[ch]
	if cur == nil {
		if !waiting {
			out.Reason = "none"
			return out
		}
		// Nothing known yet, the measurement runs: the channel is at its stock gain (0 dB).
		out.State, out.AppliedDB = trackGainStateMeasuring, trackGainRound(0)
		return out
	}
	out.Source, out.LUFS = cur.Source, trackGainRound(cur.LUFS)
	switch {
	case cur.Source == analyzer.LoudnessBS1770:
		out.State = trackGainStateMeasured
	case st.measure[ch] == trackGainMeasureHeld && st.held[ch] != nil:
		out.State, out.MeasuredLUFS = trackGainStateKept, trackGainRound(st.held[ch].LUFS)
	case waiting:
		out.State = trackGainStateMeasuring
	default:
		out.State = trackGainStateEstimate
	}
	// The gain in force: the hook's record, once it answers the feed's latest record.
	if hook == nil || hook.serial != st.serial[ch] {
		if !st.feedAt[ch].IsZero() && trackGainNow().Sub(st.feedAt[ch]) > trackGainAppliedWait {
			out.State, out.Reason, out.Source, out.LUFS, out.MeasuredLUFS = trackGainStateHidden, "hook", "", nil, nil
			return out
		}
		out.Pending = true
		return out
	}
	if hook.flags&trackGainAppliedActive == 0 {
		out.State, out.Reason, out.Source, out.LUFS, out.MeasuredLUFS = trackGainStateHidden, "inactive", "", nil, nil
		return out
	}
	out.AppliedDB, out.Limited = trackGainRound(float64(hook.db)), hook.flags&trackGainAppliedLimited != 0
	return out
}

// trackGainStatusGet: GET /v1/enginex/trackgain/status[?deck=N]. Read only; the hook's file is read, nothing is written.
func (s *Server) trackGainStatusGet(w http.ResponseWriter, r *http.Request) {
	if trackGainRefuse(w) {
		return
	}
	only := 0
	if v := r.URL.Query().Get("deck"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 4 {
			fail(w, http.StatusBadRequest, errors.New("invalid deck"))
			return
		}
		only = n
	}
	hook := trackGainReadApplied()
	if !trackGainHookLive() {
		// The setting was Off as Engine started, so the hook patched nothing and answers nobody: a file in /run is an earlier
		// Engine's. The badge waits for the restart.
		hook = [4]*trackGainApplied{}
	}
	st := &trackGainState
	// Which decks' tracks have a job in the queue. The queue's lock is taken apart from the state's: never nested.
	var active [4]bool
	s.trackGainQMu.Lock()
	q := s.trackGainQ
	s.trackGainQMu.Unlock()
	st.Lock()
	keys := st.key
	st.Unlock()
	for ch := range active {
		active[ch] = q != nil && q.has(keys[ch]) || s.streamedGainPending(keys[ch])
	}
	st.Lock()
	decks := make([]trackGainDeckStatus, 0, 4)
	for ch := 0; ch < 4; ch++ {
		if only == 0 || only == ch+1 {
			decks = append(decks, trackGainDeckStatusLocked(ch, hook[ch], active[ch]))
		}
	}
	st.Unlock()
	respond(w, map[string]any{"decks": decks})
}
