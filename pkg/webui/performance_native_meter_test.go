package webui

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

func nativeSample(b []byte, at uint64, position, value, loads uint32) {
	le := binary.LittleEndian
	le.PutUint32(b, 12)
	copy(b[4:], "EXV1")
	le.PutUint64(b[8:], at)
	le.PutUint32(b[16:], position)
	le.PutUint32(b[20:], value)
	le.PutUint32(b[24:], loads)
	le.PutUint32(b[28:], 12)
}

func TestNativeMeterFrame(t *testing.T) {
	const now, ms = uint64(3 * time.Second), uint64(time.Millisecond)
	key := radarTrack{id: 1, uuid: "vol-a"}
	c := radarClock{position: 10000, rate: 1.5, duration: 10100, playing: true}
	// 400 ms ago = 600 source ms behind the pitched playhead.
	var good [32]byte
	nativeSample(good[:], now-400*ms, 9400, 77, 0)
	check := func(b [32]byte, want int) {
		t.Helper()
		var w nativeWitness
		got := w.level(b[:], now, key, c, 1000)
		if want < 0 {
			if got != nil || w.stamp != 0 {
				t.Fatalf("accepted invalid meter %x", b)
			}
		} else if got == nil || *got != want {
			t.Fatalf("meter %x: want %d", b, want)
		}
	}
	check(good, 77)
	for _, tc := range []struct {
		at         uint64
		pos, level uint32
		want       int
	}{
		{now - 650*ms, 9025, 0, 0}, {now - 650*ms - 1, 9025, 40, -1},
		{now + 1, 10000, 40, -1}, {0, 10000, 40, -1},
		{now - 400*ms, 9150, 10, 10}, {now - 400*ms, 9149, 10, -1},
		{now - 400*ms, 9600, 100, 100}, {now - 400*ms, 9601, 100, -1},
		{now, 10000, 101, -1}, {now, 10100, 10, -1}, {now, ^uint32(0), 0, -1},
	} {
		var b [32]byte
		nativeSample(b[:], tc.at, tc.pos, tc.level, 0)
		check(b, tc.want)
	}
	for _, seq := range []uint32{0, 3} {
		b := good
		binary.LittleEndian.PutUint32(b[:], seq)
		binary.LittleEndian.PutUint32(b[28:], seq)
		check(b, -1)
	}
	for _, index := range []int{4, 7, 28} {
		b := good
		b[index] ^= 2
		check(b, -1)
	}
}

func TestNativeMeterReaderAndSeek(t *testing.T) {
	var w nativeWitness
	a, b := radarTrack{uuid: "A", id: 21}, radarTrack{uuid: "B", id: 21}
	check := func(key radarTrack, at uint64, feed int64, pos, loads uint32, want bool) {
		t.Helper()
		var slot [32]byte
		nativeSample(slot[:], at, pos, 28, loads)
		c := radarClock{position: float64(pos), rate: 1, duration: 90000, playing: true}
		if (w.level(slot[:], at, key, c, feed) != nil) != want {
			t.Fatalf("key=%+v at=%d feed=%d position=%d loads=%d want current=%v", key, at, feed, pos, loads, want)
		}
	}
	check(a, 1, 100, 7000, 0, true)
	check(b, 2, 110, 7000, 0, false) // same row and position, different drive
	check(b, 3, 120, 7000, 1, true)
	check(a, 1, 100, 7000, 0, false) // an older concurrent request
	check(b, 4, 120, 7020, 2, false) // C observed a load before the mix feed did
	check(b, 5, 120, 7030, 2, false)
	check(a, 6, 130, 7040, 2, true)
	check(a, 7, 140, 5500, 2, false) // backwards: don't reuse a level at the jump
	check(a, 7, 150, 5500, 2, false)
	check(a, 8, 150, 5600, 2, true)
	check(a, 9, 150, 5601, 3, false)
	check(a, 10, 150, 5, 3, false) // new reader jumped while UI still reported A
	check(b, 11, 170, 90, 3, true)
}

func TestNativeMeterFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meter")
	m := nativeMeter{path: path, clock: func() uint64 { return 123 }}
	reject := func(path string) {
		t.Helper()
		m.path = path
		if _, at := m.read(); at != 0 {
			t.Fatalf("accepted %q", path)
		}
	}
	reject(dir)
	reject(path)
	var b [129]byte
	b[127] = 23
	for _, n := range []int{127, 129, 128} {
		if err := os.WriteFile(path, b[:n], 0600); err != nil {
			t.Fatal(err)
		}
		if n != 128 {
			reject(path)
			continue
		}
		if data, at := m.read(); at != 123 || len(data) != 128 || data[127] != 23 {
			t.Fatal("wrong meter snapshot")
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	reject(link)
	fifo := filepath.Join(dir, "fifo")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	reject(fifo)
}

func TestPerformanceRadarNativeMeter(t *testing.T) {
	s := &Server{}
	const stamp = uint64(time.Second)
	reads := 0
	path := filepath.Join(t.TempDir(), "meter")
	s.radar.meter = nativeMeter{path: path, clock: func() uint64 { reads++; return stamp }}
	var data [128]byte
	nativeSample(data[:], stamp, 20000, 89, 3)
	nativeSample(data[96:], stamp, 10000, 0, 0)
	if err := os.WriteFile(path, data[:], 0600); err != nil {
		t.Fatal(err)
	}
	a, b := mixFixture(4, "A", 10000), mixFixture(1, "B", 20000)
	a.FileStems, b.FileStems, a.Stems, b.Stems = true, true, true, true
	b.UUID = "db-b"
	for _, d := range []mixInput{a, b} {
		s.radar.slots[d.Deck] = &radarSlot{key: radarTrack{id: d.TrackID, uuid: d.UUID, net: d.Net}, reason: "native", until: time.Now().Add(time.Hour)}
	}
	var lag time.Duration
	get := func(pair string, decks ...mixInput) radarResult {
		t.Helper()
		now := time.Now()
		s.performanceMix.set.observe(mixFeed{At: now.Add(-lag).UnixMilli(), Decks: decks}, now)
		w := httptest.NewRecorder()
		s.handlePerformanceRadar(w, httptest.NewRequest(http.MethodGet, "/api/performance/radar?"+pair+"&bars=8", nil))
		var r radarResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Ready || r.DelayBars != 0 || len(r.Clash) > 0 {
			t.Fatalf("meter became a prediction: %s", w.Body)
		}
		return r
	}
	const pair = "a=4&b=1"
	r := get(pair, a, b)
	if reads != 1 || r.ReasonA != "native" || r.ReasonB != "native" || r.NowA == nil || *r.NowA != 0 || r.NowB == nil || *r.NowB != 89 || len(r.VoiceA)+len(r.VoiceB) != 0 {
		t.Fatalf("both decks from one read (zero is a measurement): %+v reads=%d", r, reads)
	}
	if r = get("a=1&b=4", a, b); reads != 2 || r.NowA == nil || *r.NowA != 89 || r.NowB == nil || *r.NowB != 0 {
		t.Fatal("display order changed source")
	}
	muted := 14
	for _, disable := range []func(*mixInput){
		func(d *mixInput) { d.Parts = &muted },
		func(d *mixInput) { d.VocalMuted = true },
		func(d *mixInput) { d.Playing = false },
		func(d *mixInput) { d.SongLoading = true },
		func(d *mixInput) { d.Unanalyzed = true },
		func(d *mixInput) { d.Scratch = true },
		func(d *mixInput) { d.Slip = true },
		func(d *mixInput) { d.FileStems = false },
		func(d *mixInput) { d.StreamID = 12 },
		func(d *mixInput) { d.UUID = ""; d.Net = "" },
	} {
		d := a
		disable(&d)
		if r = get(pair, d); reads != 2 || r.NowA != nil || r.NowB != nil {
			t.Fatalf("ineligible source read the meter: %+v", d)
		}
	}
	// An analyzed peer still gets its forecast. Silence must not turn the
	// unmatched current-only row into a reassuring zero-overlap strip.
	s.radar.slots[1].reason = ""
	s.radar.slots[1].data = &vocalEnvelope{ms: 180000, levels: make([]byte, 180000/radarStepMS)}
	if r = get(pair, a, b); reads != 3 || r.NowA == nil || *r.NowA != 0 || r.NowB != nil || len(r.VoiceA) != 0 || len(r.VoiceB) != 8 {
		t.Fatalf("mixed radar: %+v", r)
	}
	lag = 1400 * time.Millisecond
	a.PositionMS -= 1400 // the meter position would otherwise still match
	if r = get(pair, a, b); reads != 3 || r.NowA != nil || len(r.VoiceB) != 8 {
		t.Fatalf("stale transport witness should disable only the meter: %+v", r)
	}
}

func TestPerformanceRadarNativeRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r performanceRadar
		keys := [2]radarTrack{{id: 1, uuid: "a"}, {}}
		r.slots[2] = &radarSlot{key: keys[0], reason: "native", until: time.Now().Add(2 * time.Second)}
		calls := 0
		load := func(k radarTrack) (*vocalEnvelope, string) { calls++; return nil, "native" }
		for range 2 {
			if _, why := r.lookup([2]int{2, 1}, keys, load); why[0] != "native" {
				t.Fatalf("lost meter on refresh: %v", why)
			}
			synctest.Wait()
			if calls != 1 {
				t.Fatalf("wanted one early check, got %d", calls)
			}
			time.Sleep(3 * time.Second)
		}
	})
}
