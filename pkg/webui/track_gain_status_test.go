package webui

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// tgApplied writes channel ch's record of the hook's file as the hook does (seq odd while it writes, then even).
func tgApplied(t *testing.T, ch int, flags, serial uint32, db, lufs, capDB float32) {
	t.Helper()
	f, err := os.OpenFile(trackGainAppliedPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(4 * trackGainRecordSize); err != nil {
		t.Fatal(err)
	}
	var b [trackGainRecordSize]byte
	off := int64(ch) * trackGainRecordSize
	f.ReadAt(b[:4], off)
	seq := binary.LittleEndian.Uint32(b[:4]) | 1
	binary.LittleEndian.PutUint32(b[4:], flags)
	binary.LittleEndian.PutUint32(b[8:], uint32(ch+1))
	binary.LittleEndian.PutUint32(b[12:], serial)
	binary.LittleEndian.PutUint32(b[16:], math.Float32bits(db))
	binary.LittleEndian.PutUint32(b[20:], math.Float32bits(lufs))
	binary.LittleEndian.PutUint32(b[24:], math.Float32bits(capDB))
	binary.LittleEndian.PutUint32(b[:4], seq)
	if _, err := f.WriteAt(b[:], off); err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint32(b[:4], seq+1)
	if _, err := f.WriteAt(b[:4], off); err != nil {
		t.Fatal(err)
	}
}

func tgAppliedFile(t *testing.T) {
	t.Helper()
	old := trackGainAppliedPath
	trackGainAppliedPath = filepath.Join(t.TempDir(), "track-gain-applied")
	t.Cleanup(func() { trackGainAppliedPath = old })
}

func tgStatus(t *testing.T, base string, deck int) trackGainDeckStatus {
	t.Helper()
	resp, err := http.Get(base + "/v1/enginex/trackgain/status?deck=" + strconv.Itoa(deck))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Decks []trackGainDeckStatus }
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&out) != nil || len(out.Decks) != 1 {
		t.Fatalf("status deck %d: code %d %+v", deck, resp.StatusCode, out)
	}
	return out.Decks[0]
}

func tgFeedSerial(t *testing.T, ch int) uint32 { _, s, _, _ := tgFeed(t, ch); return s }

// measuring (estimate applied, grey) -> measured (white): the dB shown is the hook's, not the console's.
func TestTrackGainStatusMeasuringThenMeasured(t *testing.T) {
	tgAppliedFile(t)
	f := newTgFix(t, nil)
	f.gate.Store(true)
	f.post(t, "deck=1&line=0&play=0&"+tgByID(1))

	// The hook has not answered yet: pending, no value.
	st := tgStatus(t, f.srv.URL, 1)
	if st.State != trackGainStateMeasuring || !st.Pending || st.AppliedDB != nil || st.Source != analyzer.LoudnessOverview {
		t.Fatalf("before the hook: %+v", st)
	}
	// The hook applied -1.5 dB (the board's ceiling held back a larger wish): that number is the one shown.
	tgApplied(t, 0, trackGainAppliedActive|trackGainAppliedLimited, tgFeedSerial(t, 0), -1.5, -8, -1.5)
	st = tgStatus(t, f.srv.URL, 1)
	if st.State != trackGainStateMeasuring || st.Pending || st.AppliedDB == nil || *st.AppliedDB != -1.5 || !st.Limited {
		t.Fatalf("applied by the hook: %+v", st)
	}
	if st.Track != tgLibUUID+"/1" {
		t.Fatalf("track key %q", st.Track)
	}
	// A record for an older feed post is not the answer to the latest one.
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0)-1, 4, -8, 4)
	if st = tgStatus(t, f.srv.URL, 1); !st.Pending || st.AppliedDB != nil {
		t.Fatalf("stale hook record accepted: %+v", st)
	}

	f.clock.add(3 * time.Second)
	f.post(t, "deck=1&play=0")
	f.clock.add(2 * time.Second)
	f.gate.Store(false)
	f.waitDone(t, 1)
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0), 2.5, -20, 6)
	st = tgStatus(t, f.srv.URL, 1)
	if st.State != trackGainStateMeasured || st.Source != analyzer.LoudnessBS1770 || st.AppliedDB == nil || *st.AppliedDB != 2.5 || st.Limited || st.Pending {
		t.Fatalf("measured: %+v", st)
	}
	// A track the sidecar already has is "measured" from the load on.
	f.post(t, "deck=2&play=0&"+tgByID(1))
	tgApplied(t, 1, trackGainAppliedActive, tgFeedSerial(t, 1), 2.5, -20, 6)
	if st = tgStatus(t, f.srv.URL, 2); st.State != trackGainStateMeasured {
		t.Fatalf("sidecar track: %+v", st)
	}
}

// The measurement arrives under a deck that plays: the estimate stays (orange), the reading waits for the next load.
func TestTrackGainStatusKeptEstimateUnderAPlayingDeck(t *testing.T) {
	tgAppliedFile(t)
	f := newTgFix(t, nil)
	f.gate.Store(true)
	f.post(t, "deck=1&line=0&play=1&"+tgByID(1))
	serial := tgFeedSerial(t, 0)
	tgApplied(t, 0, trackGainAppliedActive, serial, -2, -8, 6)
	f.gate.Store(false)
	f.waitDone(t, 1)
	st := tgStatus(t, f.srv.URL, 1)
	if st.State != trackGainStateKept || st.Source != analyzer.LoudnessOverview || st.AppliedDB == nil || *st.AppliedDB != -2 ||
		st.MeasuredLUFS == nil || math.Abs(*st.MeasuredLUFS+20) > 0.1 || tgFeedSerial(t, 0) != serial {
		t.Fatalf("kept: %+v (feed serial %d -> %d)", st, serial, tgFeedSerial(t, 0))
	}
	// The next load (same track) finds the reading in the sidecar: measured, nothing kept.
	f.post(t, "deck=1&line=0&play=0&"+tgByID(1))
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0), 3, -20, 6)
	if st = tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasured || st.MeasuredLUFS != nil {
		t.Fatalf("after the reload: %+v", st)
	}
}

// A file that gives no reading (and a track with no file to read) keeps the estimate for good: "estimate".
func TestTrackGainStatusEstimateWhenNoMeasurementCanCome(t *testing.T) {
	tgAppliedFile(t)
	f := newTgFix(t, nil)
	f.gate.Store(true)
	f.post(t, "deck=1&line=0&play=0&"+tgByID(3)) // broken.wav: has an overview, is not audio
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0), -1, -8, 6)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasuring {
		t.Fatalf("before the read: %+v", st)
	}
	f.gate.Store(false)
	select {
	case <-f.failCh:
	case <-time.After(10 * time.Second):
		t.Fatal("the failure was not reported")
	}
	st := tgStatus(t, f.srv.URL, 1)
	if st.State != trackGainStateEstimate || st.AppliedDB == nil || *st.AppliedDB != -1 {
		t.Fatalf("failed read: %+v", st)
	}
	// No local file at all (a streamed track with an estimate): no job, "estimate" at once.
	trackGainState.Lock()
	trackGainState.loud[1] = &analyzer.TrackLoudness{LUFS: -9, Source: analyzer.LoudnessOverview}
	trackGainState.measure[1] = trackGainMeasureNone
	trackGainState.serial[1], trackGainState.feedAt[1] = 5, trackGainNow()
	trackGainState.Unlock()
	tgApplied(t, 1, trackGainAppliedActive, 5, 1.2, -9, 6)
	if st = tgStatus(t, f.srv.URL, 2); st.State != trackGainStateEstimate || *st.AppliedDB != 1.2 {
		t.Fatalf("streamed: %+v", st)
	}
}

func TestTrackGainStatusHidden(t *testing.T) {
	tgAppliedFile(t)
	f := newTgFix(t, nil)
	f.gate.Store(true)
	// Empty deck.
	if st := tgStatus(t, f.srv.URL, 4); st.State != trackGainStateHidden || st.Reason != "none" {
		t.Fatalf("empty: %+v", st)
	}
	f.post(t, "deck=1&line=0&play=0&"+tgByID(1))
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0), -1, -8, 6)
	// Line/Phono.
	f.post(t, "deck=1&line=1")
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateHidden || st.Reason != "line" || st.AppliedDB != nil {
		t.Fatalf("line: %+v", st)
	}
	f.post(t, "deck=1&line=0")
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0), -1, -8, 6)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasuring {
		t.Fatalf("line back: %+v", st)
	}
	// The hook answers "no gain" (setting Off, unusable record).
	tgApplied(t, 0, 0, tgFeedSerial(t, 0), 0, 0, 0)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateHidden || st.Reason != "inactive" {
		t.Fatalf("inactive: %+v", st)
	}
	// The hook never answers (not installed, channel not found): after trackGainAppliedWait the badge is hidden.
	f.post(t, "deck=3&line=0&play=0&"+tgByID(2))
	if st := tgStatus(t, f.srv.URL, 3); !st.Pending {
		t.Fatalf("waiting for the hook: %+v", st)
	}
	f.clock.add(trackGainAppliedWait + time.Second)
	if st := tgStatus(t, f.srv.URL, 3); st.State != trackGainStateHidden || st.Reason != "hook" || st.Pending {
		t.Fatalf("hook silent: %+v", st)
	}
	// Eject.
	f.post(t, "deck=1&clear=1&play=0")
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateHidden || st.Reason != "none" {
		t.Fatalf("eject: %+v", st)
	}
	// Bad deck.
	resp, err := http.Get(f.srv.URL + "/v1/enginex/trackgain/status?deck=5")
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("deck=5: %v %v", err, resp)
	}
	resp.Body.Close()
}

// The hook's record is read with its sequence guard: a record being written, one for another channel and one that was
// never written give nothing; the value is the float the hook stored.
func TestTrackGainReadApplied(t *testing.T) {
	tgAppliedFile(t)
	if r := trackGainReadApplied(); r != [4]*trackGainApplied{} {
		t.Fatalf("no file: %v", r)
	}
	tgApplied(t, 2, trackGainAppliedActive|trackGainAppliedLimited, 7, -3.4, -6, 2.1)
	r := trackGainReadApplied()
	if r[0] != nil || r[1] != nil || r[3] != nil || r[2] == nil || r[2].serial != 7 || r[2].db != -3.4 || r[2].lufs != -6 || r[2].capDB != 2.1 || r[2].flags != 3 || r[2].channel != 3 {
		t.Fatalf("record: %+v", r)
	}
	// seq odd: the hook is writing.
	f, _ := os.OpenFile(trackGainAppliedPath, os.O_RDWR, 0)
	defer f.Close()
	var w [4]byte
	binary.LittleEndian.PutUint32(w[:], 5)
	f.WriteAt(w[:], 2*trackGainRecordSize)
	if r = trackGainReadApplied(); r[2] != nil {
		t.Errorf("a record being written was read: %+v", r[2])
	}
	// A record whose channel field is another channel's.
	binary.LittleEndian.PutUint32(w[:], 4)
	f.WriteAt(w[:], 2*trackGainRecordSize)
	binary.LittleEndian.PutUint32(w[:], 2)
	f.WriteAt(w[:], 2*trackGainRecordSize+8)
	if r = trackGainReadApplied(); r[2] != nil {
		t.Errorf("a record of another channel was read: %+v", r[2])
	}
}

// A measurement that does not come within trackGainMeasureWait stops the badge from pulsing: "estimate"; a late reading still
// moves it to "measured".
func TestTrackGainStatusMeasuringEndsAfterTheWait(t *testing.T) {
	tgAppliedFile(t)
	f := newTgFix(t, nil)
	f.gate.Store(true) // the job never starts
	f.post(t, "deck=1&line=0&play=0&"+tgByID(1))
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0), -1, -8, 6)
	f.clock.add(trackGainMeasureWait - time.Second)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasuring {
		t.Fatalf("29 s: %+v", st)
	}
	f.clock.add(2 * time.Second)
	// The job is still in the queue (here: held at the gate): the badge goes on measuring, long past 30 s (a 9 MB file that
	// takes 1 min 5 s on a busy deck went "estimate" at 30 s while it worked), up to the safety limit.
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasuring {
		t.Fatalf("31 s with a job in the queue: %+v", st)
	}
	f.clock.add(5 * time.Minute)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasuring {
		t.Fatalf("5 min with a job in the queue: %+v", st)
	}
	f.clock.add(5 * time.Minute)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateEstimate || st.AppliedDB == nil || *st.AppliedDB != -1 {
		t.Fatalf("past the safety limit: %+v", st)
	}
	// A job that is lost (none in the queue for the track) ends after 30 s.
	f.s.trackGainQ.mu.Lock()
	lost := f.s.trackGainQ.queued
	f.s.trackGainQ.queued = map[trackGainKey]*trackGainJob{}
	f.s.trackGainQ.mu.Unlock()
	trackGainState.Lock()
	trackGainState.loadAt[0] = trackGainNow()
	trackGainState.Unlock()
	f.clock.add(trackGainMeasureWait - time.Second)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasuring {
		t.Fatalf("lost job, 29 s: %+v", st)
	}
	f.clock.add(2 * time.Second)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateEstimate {
		t.Fatalf("lost job, 31 s: %+v", st)
	}
	f.s.trackGainQ.mu.Lock()
	f.s.trackGainQ.queued = lost
	f.s.trackGainQ.mu.Unlock()
	// Nothing known and no reading either: nothing to show after the wait.
	trackGainState.Lock()
	trackGainState.loud[1], trackGainState.measure[1], trackGainState.loadAt[1] = nil, trackGainMeasureQueued, trackGainNow()
	trackGainState.Unlock()
	if st := tgStatus(t, f.srv.URL, 2); st.State != trackGainStateMeasuring {
		t.Fatalf("nothing known, waiting: %+v", st)
	}
	f.clock.add(trackGainMeasureWait + time.Second)
	if st := tgStatus(t, f.srv.URL, 2); st.State != trackGainStateHidden {
		t.Fatalf("nothing known, after the wait: %+v", st)
	}
	// The reading arrives late, the deck stopped: measured.
	f.post(t, "deck=1&play=0")
	f.clock.add(2 * time.Second)
	f.post(t, "deck=1&play=0")
	f.clock.add(2 * time.Second)
	f.gate.Store(false)
	f.waitDone(t, 1)
	tgApplied(t, 0, trackGainAppliedActive, tgFeedSerial(t, 0), 2, -20, 6)
	if st := tgStatus(t, f.srv.URL, 1); st.State != trackGainStateMeasured {
		t.Fatalf("late reading: %+v", st)
	}
}
