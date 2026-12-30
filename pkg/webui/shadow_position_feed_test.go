package webui

import (
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestShadowPositionFeedWritesSeqlockRecord(t *testing.T) {
	old := shadowPositionFeedPath
	shadowPositionFeedPath = filepath.Join(t.TempDir(), "feed")
	defer func() { shadowPositionFeedPath = old }()
	if err := shadowPositionFeedWrite(shadowPositionFeedRequest{Deck: 2, Key: "track-a", Active: true, PositionSamples: 44100, RateSamplesPerSec: 48000}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(shadowPositionFeedPath)
	if err != nil {
		t.Fatal(err)
	}
	off := shadowPositionFeedRecordSize
	if got := binary.LittleEndian.Uint32(b[off : off+4]); got == 0 || got&1 != 0 {
		t.Fatalf("sequence is not a stable even value: %d", got)
	}
	if got := binary.LittleEndian.Uint32(b[off+4 : off+8]); got != 1 {
		t.Fatalf("active=%d", got)
	}
	if got := binary.LittleEndian.Uint32(b[off+8 : off+12]); got != 2 {
		t.Fatalf("deck=%d", got)
	}
	if got := binary.LittleEndian.Uint64(b[off+40 : off+48]); got == 0 {
		t.Fatal("missing monotonic timestamp")
	}
}

// The record is dated when stream-sync extrapolated the position, not when the follower's
// request arrived: the hook carries it on from there. A time that cannot be right is now.
func TestShadowPositionFeedDatesTheRecordByItsPosition(t *testing.T) {
	old := shadowPositionFeedPath
	shadowPositionFeedPath = filepath.Join(t.TempDir(), "feed")
	defer func() { shadowPositionFeedPath = old }()
	raw := func() int64 {
		var ts unix.Timespec
		if err := unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &ts); err != nil {
			t.Fatal(err)
		}
		return ts.Nano()
	}
	for _, c := range []struct {
		name string
		at   int64
		age  time.Duration
	}{
		{"300 ms old", time.Now().Add(-300 * time.Millisecond).UnixMilli(), 300 * time.Millisecond},
		{"no time", 0, 0},
		{"ahead", time.Now().Add(time.Minute).UnixMilli(), 0},
		{"a minute old", time.Now().Add(-time.Minute).UnixMilli(), 0},
		// The hook's side of the contract (2026-11-19): a record is never dated more than
		// 2 s before its write, so a record 5 s old is one this process no longer writes.
		{"1.9 s old", time.Now().Add(-1900 * time.Millisecond).UnixMilli(), 1900 * time.Millisecond},
		{"2.1 s old", time.Now().Add(-2100 * time.Millisecond).UnixMilli(), 0},
	} {
		before := raw()
		if err := shadowPositionFeedWrite(shadowPositionFeedRequest{Deck: 1, Key: "k", Active: true, PositionSamples: 1, RateSamplesPerSec: 44100, At: c.at}); err != nil {
			t.Fatal(err)
		}
		after := raw()
		b, _ := os.ReadFile(shadowPositionFeedPath)
		got := int64(binary.LittleEndian.Uint64(b[40:48]))
		// The two clocks are read a moment apart and At is in whole milliseconds.
		if lo, hi := before-int64(c.age)-int64(5*time.Millisecond), after-int64(c.age)+int64(5*time.Millisecond); got < lo || got > hi {
			t.Errorf("%s: dated %d ns, want %d..%d", c.name, got, lo, hi)
		}
	}
	// A position that is no number switches the deck's feed off instead of sending the hook there.
	if err := shadowPositionFeedWrite(shadowPositionFeedRequest{Deck: 1, Key: "k", Active: true, PositionSamples: math.NaN()}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(shadowPositionFeedPath)
	if seq, active := binary.LittleEndian.Uint32(b[:4]), binary.LittleEndian.Uint32(b[4:8]); active != 0 || seq&1 != 0 {
		t.Fatalf("NaN position: active=%d seq=%d", active, seq)
	}
}

// A cue before sample 0 and a scratch backwards are positions like any other; a loop is
// sent only when it is one.
func TestShadowPositionFeedTakesNegativeValuesAndALoop(t *testing.T) {
	old := shadowPositionFeedPath
	shadowPositionFeedPath = filepath.Join(t.TempDir(), "feed")
	defer func() { shadowPositionFeedPath = old }()
	f64 := func(b []byte) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(b)) }
	write := func(r shadowPositionFeedRequest) []byte {
		t.Helper()
		if err := shadowPositionFeedWrite(r); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(shadowPositionFeedPath)
		if err != nil || len(b) != 4*64+4*24 {
			t.Fatalf("feed file: %d bytes, %v", len(b), err)
		}
		return b[2*64 : 3*64]
	}
	b := write(shadowPositionFeedRequest{Deck: 3, Key: "k", Active: true, PositionSamples: -2000, RateSamplesPerSec: -88200, LoopInSamples: 1000, LoopOutSamples: 5000})
	if active, pos, rate, in, out := binary.LittleEndian.Uint32(b[4:]), f64(b[24:]), f64(b[32:]), f64(b[48:]), f64(b[56:]); active != 1 || pos != -2000 || rate != -88200 || in != 1000 || out != 5000 {
		t.Fatalf("active %d position %v rate %v loop %v..%v", active, pos, rate, in, out)
	}
	for _, loop := range [][2]float64{{5000, 1000}, {-1, 5000}, {1000, 1000}, {math.NaN(), 5000}, {1000, math.Inf(1)}} {
		b = write(shadowPositionFeedRequest{Deck: 3, Key: "k", Active: true, PositionSamples: 1, LoopInSamples: loop[0], LoopOutSamples: loop[1]})
		if in, out := f64(b[48:]), f64(b[56:]); in != 0 || out != 0 || binary.LittleEndian.Uint32(b[4:]) != 1 {
			t.Errorf("loop %v: sent %v..%v", loop, in, out)
		}
	}
}

// The hook asks the source player's hook for the deck's own line (tools/ui-mod/shadow_line.h): the record of a slot names
// that player and the deck's number there, also when the deck sits in another slot here. A slot that shows no EngineX
// player names none, and one that is given up is not followed.
func TestShadowPositionFeedNamesTheSourceDeck(t *testing.T) {
	old := shadowPositionFeedPath
	shadowPositionFeedPath = filepath.Join(t.TempDir(), "feed")
	defer func() { shadowPositionFeedPath = old }()
	s := &Server{shadow: newShadowState()}
	defer s.shadow.stopCopyWorkers()
	post := func(body string) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		s.shadowPositionFeedPost(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/shadow/position-feed", strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		b, err := os.ReadFile(shadowPositionFeedPath)
		if err != nil {
			t.Fatal(err)
		}
		return b[2*64 : 3*64]
	}
	const feed = `{"deck":3,"key":"k","active":true,"positionSamples":1000,"rateSamplesPerSec":44100}`
	if b := post(feed); binary.LittleEndian.Uint32(b[4:]) != 1 || binary.LittleEndian.Uint32(b[12:]) != 0 {
		t.Fatalf("no peer: active %#x, player % x", b[4:8], b[12:16])
	}
	now := time.Now()
	s.shadow.mu.Lock()
	s.shadow.takePeer("192.0.2.7", []deckState{{Deck: 3, Key: "k", Net: "net://x/y", Link: "L", Seq: 1}}, now)
	// Exercise slot ownership, not a real HTTP download from the documentation
	// address. Seed both cache entries used by compose, including the cover.
	p := s.shadow.peerDecks[3]
	s.shadow.files["peer:"+stableTrackKey(p.Key)] = filepath.Join(filepath.Dir(shadowPositionFeedPath), "track.wav")
	s.shadow.display.entries = map[string]*shadowDisplayEntry{
		displayPeerID(p) + ":head": {asset: &shadowDisplayAsset{Key: displayTrackKey(p)}},
	}
	s.shadow.mu.Unlock()
	s.shadowCompose("24", now)
	if b := post(feed); binary.LittleEndian.Uint32(b[4:]) != 1|3<<8 || [4]byte(b[12:16]) != [4]byte{192, 0, 2, 7} {
		t.Fatalf("deck 3 of 192.0.2.7: active %#x, player % x", b[4:8], b[12:16])
	}
	if b := post(`{"deck":3,"active":false}`); binary.LittleEndian.Uint32(b[4:]) != 0 || binary.LittleEndian.Uint32(b[12:]) != 0 {
		t.Fatalf("given up: active %#x, player % x", b[4:8], b[12:16])
	}
	// The answer says whether the hook draws the slot by that line: only then may the follower leave a scratch to it.
	told := func() bool {
		w := httptest.NewRecorder()
		s.shadowPositionFeedPost(w, httptest.NewRequest(http.MethodPost, "/v1/enginex/shadow/position-feed", strings.NewReader(feed)))
		return strings.Contains(w.Body.String(), `"line":true`)
	}
	drew := func(ago time.Duration) {
		var ts unix.Timespec
		if err := unix.ClockGettime(unix.CLOCK_MONOTONIC_RAW, &ts); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(shadowPositionFeedPath, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteAt(binary.LittleEndian.AppendUint64(nil, uint64(ts.Nano()-int64(ago))), 4*64+2*24+16); err != nil {
			t.Fatal(err)
		}
	}
	if told() {
		t.Fatal("no line drawn yet")
	}
	if drew(50 * time.Millisecond); !told() {
		t.Fatal("drawn by the line 50 ms ago")
	}
	if drew(time.Second); told() {
		t.Fatal("not drawn by the line for a second")
	}
	// The peer is gone: the next compose names nobody.
	s.shadowCompose("24", now.Add(7*time.Second))
	if b := post(feed); binary.LittleEndian.Uint32(b[4:]) != 1 || binary.LittleEndian.Uint32(b[12:]) != 0 {
		t.Fatalf("peer gone: active %#x, player % x", b[4:8], b[12:16])
	}
	if n := s.shadow.fetchCalls.Load(); n != 0 {
		t.Fatalf("position fixture started %d peer downloads", n)
	}
}
