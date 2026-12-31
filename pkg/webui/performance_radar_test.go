package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/internal/testsongs"
)

// The packet payloads are synthetic fill bytes, not recordings.
func radarFixture(levels []byte) []byte {
	be := binary.BigEndian
	b := testsongs.Stems(int64(len(levels))*1000, 8000)
	moov := 36 + int(be.Uint32(b[36:]))
	b = be.AppendUint32(b, uint32(28+len(levels)))
	b = append(b, "free"...)
	at := len(b)
	b = append(b, levels...)
	b = append(b, "EXVR0001"...)
	b = be.AppendUint32(b, uint32(len(levels)*125))
	b = be.AppendUint32(b, uint32(len(levels)))
	crc := crc32.NewIEEE()
	crc.Write(b[44:76])
	crc.Write(b[moov-32 : moov])
	crc.Write(be.AppendUint32(nil, uint32(moov-44)))
	crc.Write(b[at:])
	b = be.AppendUint32(b, crc.Sum32())
	be.PutUint32(b[moov:], uint32(len(b)-moov))
	return b
}

func TestPerformanceRadarRead(t *testing.T) {
	read := func(b []byte) *vocalEnvelope { return readVocalEnvelope(bytes.NewReader(b), int64(len(b))) }
	levels := []byte{0, 100, 23, 50}
	b := radarFixture(levels)
	if v := read(b); v == nil || v.ms != 500 || !bytes.Equal(v.levels, levels) {
		t.Fatalf("valid envelope: %v", v)
	}
	for _, bad := range [][]byte{testsongs.Stems(4000, 8000), b[:len(b)-1], radarFixture([]byte{101})} {
		if read(bad) != nil {
			t.Fatal("accepted old, truncated or invalid envelope")
		}
	}
	moov := 36 + int(binary.BigEndian.Uint32(b[36:]))
	for _, at := range []int{36, 44, 64, moov - 1, moov + 7, moov + 35, len(b) - 25, len(b) - 23, len(b) - 20, len(b) - 5, len(b) - 1} {
		altered := bytes.Clone(b)
		altered[at] ^= 1
		if read(altered) != nil {
			t.Errorf("accepted corruption at %d", at)
		}
	}
}

func TestPerformanceRadarOrigin(t *testing.T) {
	media := t.TempDir()
	lib := filepath.Dir(smDrive(t, media, "USB", smUSBUUID,
		"INSERT INTO Track(id,path,filename,originTrackId,originDatabaseUuid) VALUES (7,'../file.wav','file.wav',88,'"+smDesktop+"')"))
	match := func(file string, k radarTrack) string { return radarFilename(context.Background(), lib, file, k) }
	if match("", radarTrack{id: 7, uuid: smUSBUUID}) != smDeskStem || match(filepath.Join(media, "USB", "file.wav"), radarTrack{}) != smDeskStem {
		t.Fatal("did not resolve the original desktop identity")
	}
	if match("", radarTrack{id: 7, uuid: smSDUUID}) != "" || match("", radarTrack{id: 9, uuid: smUSBUUID}) != "" {
		t.Fatal("resolved a missing or mismatched identity")
	}
}

func TestPerformanceRadarFilenameCase(t *testing.T) {
	uuid := strings.Replace(smDesktop, "aaaa", "AAAA", 1)
	native := smDrive(t, t.TempDir(), "USB", smUSBUUID,
		"INSERT INTO Track(id,path,filename,originTrackId,originDatabaseUuid) VALUES (7,'../file.wav','file.wav',88,'"+uuid+"')")
	lib := filepath.Dir(native)
	name := radarFilename(context.Background(), lib, "", radarTrack{id: 7, uuid: smUSBUUID})
	if name != "88 "+uuid+".stems" {
		t.Fatalf("lost original UUID spelling: %q", name)
	}
	dir := stems.Dir(lib, true)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, radarFixture([]byte{0, 70}), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	upper := "88 " + strings.ToUpper(smDesktop) + ".stems"
	for _, spelling := range []string{name, upper, smDeskStem} {
		p := filepath.Join(dir, spelling)
		write(p)
		if got := readRadarFile(lib, name); got == nil || !bytes.Equal(got.levels, []byte{0, 70}) {
			t.Fatalf("missing envelope for %q", spelling)
		}
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, smDeskStem))
	shadow := filepath.Join(native, upper)
	write(shadow)
	if readRadarFile(lib, name) != nil {
		t.Fatal("ignored a native file with a different UUID spelling")
	}
	if err := os.Remove(shadow); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, upper)
	if _, err := os.Lstat(other); os.IsNotExist(err) { // case-sensitive filesystem
		write(other)
		if readRadarFile(lib, name) != nil {
			t.Fatal("picked one of two distinct case variants")
		}
	}
}

func TestPerformanceRadarClock(t *testing.T) {
	d := deckState{Deck: 1, At: 1000, Playing: true, DurationMS: 64000, PositionMS: 1000, BPM: 100, CurrentBPM: 120}
	if c, reason := radarDeckClock(d, 1200); reason != "" || c.position != 1240 || c.rate != 1.2 {
		t.Fatalf("pitched clock: %v %q", c, reason)
	}
	if _, reason := radarDeckClock(d, 5000); reason != "stale" {
		t.Fatal("accepted stale transport")
	}
	d.Loop = true
	if _, reason := radarDeckClock(d, 1100); reason != "transport" {
		t.Fatal("projected across a loop")
	}
	d.Loop = false
	d.BPM = math.NaN()
	if _, reason := radarDeckClock(d, 1100); reason != "tempo" {
		t.Fatal("accepted invalid clock")
	}
}

func TestPerformanceRadarOverlapAndDelay(t *testing.T) {
	// At 120 BPM, 4/4, each bar contains sixteen bins. Two voices
	// alternating within one bar must not be reported as a clash.
	a := &vocalEnvelope{ms: 80000, levels: make([]byte, 640)}
	b := &vocalEnvelope{ms: 80000, levels: make([]byte, 640)}
	ca := radarClock{bpm: 120, rate: 1, playing: true, duration: 80000}
	cb := radarClock{bpm: 120, rate: 1, duration: 80000}
	run := func(bars int) radarResult {
		res := radarResult{Bars: bars}
		res.predict([2]radarClock{ca, cb}, [2]*vocalEnvelope{a, b})
		return res
	}
	for i := 0; i < 8; i++ {
		a.levels[i] = 100
		b.levels[i+8] = 100
	}
	for _, bars := range []int{8, 16, 32} {
		r := run(bars)
		if !r.Ready || len(r.Clash) != bars || r.VoiceA[0] != 50 || r.VoiceB[0] != 50 || r.Clash[0] != 0 || r.DelayBars != 0 {
			t.Fatalf("alternating voices: %+v", r)
		}
	}
	for i := 0; i < 64; i++ {
		a.levels[i] = 100
	}
	if r := run(16); !r.Ready || r.Clash[0] != 50 || r.DelayBars != 4 {
		t.Fatalf("expected four-bar gap: %+v", r)
	}
	for i := 0; i < 8; i++ {
		b.levels[i] = 100
	}
	if r := run(16); r.DelayBars != 5 {
		t.Fatalf("advised an unguarded edge: %+v", r)
	}
	cb.playing = true
	if r := run(16); r.DelayBars != 0 {
		t.Fatal("suggested a delay to a playing deck")
	}
	cb.playing = false
	ca.position = 64000
	for i := 512; i < 640; i++ {
		a.levels[i] = 100
	}
	if r := run(8); !r.Ready || r.DelayBars != 0 || r.Clash[0] != 100 {
		t.Fatal("expected a complete forecast without a delay")
	}
	if r := run(16); r.Ready || r.Reason != "transport" {
		t.Fatal("filled unknown tail with silence")
	}
	ca.position = 0
	cb.duration -= 1000
	if r := run(16); r.Ready || r.Reason != "missing" {
		t.Fatal("used an envelope with the wrong duration")
	}
}

func TestPerformanceRadarAsyncSwitch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache performanceRadar
		decks := [2]int{1, 2}
		pair := [2]radarTrack{{id: 1}, {id: 2}}
		gate := make(chan struct{})
		calls := 0
		load := func(k radarTrack) *vocalEnvelope {
			calls++
			<-gate
			return &vocalEnvelope{ms: int(k.id)}
		}
		for range 4 {
			if _, reason := cache.lookup(decks, pair, load); reason != "pending" {
				t.Fatalf("initial reason=%s", reason)
			}
		}
		synctest.Wait()
		if calls != 1 {
			t.Fatalf("parallel reads: %d", calls)
		}
		pair[0].id = 3
		cache.lookup(decks, pair, load)
		close(gate)
		synctest.Wait()
		if _, reason := cache.lookup(decks, pair, load); reason != "pending" {
			t.Fatal("old result visible on new deck")
		}
		synctest.Wait()
		if out, reason := cache.lookup(decks, pair, load); reason != "" || calls != 3 || out[0].ms != 3 || out[1].ms != 2 {
			t.Fatalf("cache: reason=%s calls=%d", reason, calls)
		}
		time.Sleep(61 * time.Second)
		if _, reason := cache.lookup(decks, pair, load); reason != "pending" {
			t.Fatal("cache never expires")
		}
		synctest.Wait()
	})
}

func TestPerformanceRadarParams(t *testing.T) {
	s := &Server{}
	for _, q := range []string{"a=0&b=2&bars=16", "a=1&b=1&bars=8", "a=1&b=4&bars=33"} {
		w := httptest.NewRecorder()
		s.handlePerformanceRadar(w, httptest.NewRequest(http.MethodGet, "/api/performance/radar?"+q, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d", q, w.Code)
		}
	}
}

func TestPerformanceRadarTransportAndVocalMaskShareFrame(t *testing.T) {
	s := &Server{}
	mask := 14
	a, b := mixFixture(1, "A", 10000), mixFixture(2, "B", 20000)
	b.TrackID, b.UUID, b.Stems, b.Parts = 821, "db-b", true, &mask
	for i, want := range []string{"transport", "muted"} {
		b.Slip = i == 0
		now := time.Now()
		s.performanceMix.set.observe(mixFeed{At: now.UnixMilli(), Decks: []mixInput{a, b}}, now)
		frames := s.performanceRadarSnapshot([2]int{1, 2})
		if frames[0].muted || !frames[1].muted || frames[1].trackID != 821 || frames[1].uuid != "db-b" || frames[0].state.At != frames[1].state.At || (frames[1].state.Slip != 0) != b.Slip {
			t.Fatal("mixed deck identity, transport or mask")
		}
		w := httptest.NewRecorder()
		s.handlePerformanceRadar(w, httptest.NewRequest(http.MethodGet, "/api/performance/radar?a=1&b=2&bars=8", nil))
		var result radarResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Ready || result.Reason != want {
			t.Fatalf("want %s, got %s", want, w.Body)
		}
	}
}

func TestPerformanceRadarOriginCoordinates(t *testing.T) {
	s := &Server{}
	now := time.Now()
	a, b := mixFixture(1, "A", 10250), mixFixture(2, "B", 20500)
	b.Playing, b.TrackID = false, 740
	decks := []mixInput{a, b}
	s.performanceMix.set.observe(mixFeed{At: now.UnixMilli(), Decks: decks}, now)
	for _, d := range decks {
		key := radarTrack{id: d.TrackID, uuid: d.UUID, net: d.Net}
		v := &vocalEnvelope{ms: 180000, levels: make([]byte, 180000/radarStepMS)}
		s.radar.slots[d.Deck] = &radarSlot{key: key, data: v, until: now.Add(time.Minute)}
	}
	w := httptest.NewRecorder()
	s.handlePerformanceRadar(w, httptest.NewRequest(http.MethodGet, "/api/performance/radar?a=1&b=2&bars=8", nil))
	var res radarResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || !res.Ready || res.At < now.UnixMilli() || res.PositionB != 20.5 {
		t.Fatalf("wrong forecast origin: %s", w.Body)
	}
	want := 10.25 + float64(res.At-now.UnixMilli())*120/119/1000
	if math.Abs(res.PositionA-want) > 1e-6 {
		t.Fatalf("playing deck: %f, want %f", res.PositionA, want)
	}
}
