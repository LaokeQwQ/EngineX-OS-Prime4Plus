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
		if got, why := readRadarFile(lib, name); why != "" || got == nil || !bytes.Equal(got.levels, []byte{0, 70}) {
			t.Fatalf("missing envelope for %q", spelling)
		}
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, smDeskStem))
	shadow := filepath.Join(native, upper)
	write(shadow)
	if got, why := readRadarFile(lib, name); got != nil || why != "native" {
		t.Fatal("ignored a native file with a different UUID spelling")
	}
	if err := os.Remove(shadow); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, upper)
	if _, err := os.Lstat(other); os.IsNotExist(err) { // case-sensitive filesystem
		write(other)
		if got, why := readRadarFile(lib, name); got != nil || why != "missing" {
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
		load := func(k radarTrack) (*vocalEnvelope, string) {
			calls++
			<-gate
			return &vocalEnvelope{ms: int(k.id)}, ""
		}
		for range 4 {
			if _, reason := cache.lookup(decks, pair, load); reason != [2]string{"pending", "pending"} {
				t.Fatalf("initial reason=%v", reason)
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
		if _, reason := cache.lookup(decks, pair, load); reason != [2]string{"pending", ""} {
			t.Fatal("old result visible on new deck")
		}
		synctest.Wait()
		if out, reason := cache.lookup(decks, pair, load); reason != [2]string{} || calls != 3 || out[0].ms != 3 || out[1].ms != 2 {
			t.Fatalf("cache: reason=%v calls=%d", reason, calls)
		}
		time.Sleep(61 * time.Second)
		if _, reason := cache.lookup(decks, pair, load); reason != [2]string{"pending", "pending"} {
			t.Fatal("cache never expires")
		}
		synctest.Wait()
	})
}

func TestPerformanceRadarRefreshBeforeExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache performanceRadar
		decks := [2]int{1, 2}
		pair := [2]radarTrack{{id: 1}, {id: 2}}
		old, fresh := &vocalEnvelope{ms: 1}, &vocalEnvelope{ms: 2}
		until := time.Now().Add(4 * time.Second)
		cache.slots[1] = &radarSlot{key: pair[0], until: until, data: old}
		cache.slots[2] = &radarSlot{key: pair[1], until: until, reason: "missing"}
		calls := 0
		load := func(k radarTrack) (*vocalEnvelope, string) {
			calls++
			if k.id == 2 {
				return nil, "missing"
			}
			return fresh, ""
		}
		cache.lookup(decks, pair, load)
		synctest.Wait()
		if calls != 0 {
			t.Fatal("refreshed too early")
		}
		time.Sleep(2 * time.Second)
		if out, reasons := cache.lookup(decks, pair, load); out[0] != old || out[1] != nil || reasons != [2]string{"", "missing"} {
			t.Fatalf("dropped the cached or live row during refresh: %v %v", out, reasons)
		}
		synctest.Wait()
		time.Sleep(3 * time.Second)
		if out, reasons := cache.lookup(decks, pair, load); out[0] != fresh || reasons != [2]string{"", "missing"} || calls != 2 {
			t.Fatalf("refresh failed: %v %v calls=%d", out, reasons, calls)
		}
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
	// A remains independently readable; don't let a real drive lookup
	// escape this test when only B is ineligible.
	s.radar.slots[1] = &radarSlot{key: radarTrack{id: a.TrackID, uuid: a.UUID, net: a.Net}, data: &vocalEnvelope{ms: 180000, levels: make([]byte, 180000/radarStepMS)}, until: time.Now().Add(time.Minute)}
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
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Ready || result.Reason != want || result.ReasonB != want || len(result.VoiceA) != 8 || len(result.VoiceB) != 0 || len(result.Clash) != 0 {
			t.Fatalf("want %s, got %s", want, w.Body)
		}
	}
}

func TestPerformanceRadarSingleDeckWhileOtherAnalyzes(t *testing.T) {
	for _, why := range []string{"tempo", "muted"} {
		s := &Server{}
		now := time.Now()
		a, b := mixFixture(1, "A", 0), mixFixture(2, "B", 10000)
		a.BPM, a.CurrentBPM, a.TrackID = 60, 60, 91
		a.Unanalyzed, a.VocalMuted = why == "tempo", why == "muted"
		b.BPM, b.Playing, b.Audible = 120, false, false
		s.performanceMix.set.observe(mixFeed{At: now.UnixMilli(), Decks: []mixInput{a, b}}, now)
		for _, d := range []mixInput{a, b} {
			key := radarTrack{id: d.TrackID, uuid: d.UUID, net: d.Net}
			v := &vocalEnvelope{ms: 180000, levels: make([]byte, 180000/radarStepMS)}
			// The first two seconds after the cue are vocal. At B's tempo
			// they fill one bar; using A's tag tempo would halve that level.
			for i := 10000 / radarStepMS; i < 12000/radarStepMS; i++ {
				v.levels[i] = 80
			}
			s.radar.slots[d.Deck] = &radarSlot{key: key, data: v, until: now.Add(time.Minute)}
		}
		w := httptest.NewRecorder()
		s.handlePerformanceRadar(w, httptest.NewRequest(http.MethodGet, "/api/performance/radar?a=1&b=2&bars=8", nil))
		var r radarResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Ready || r.ReasonA != why || r.ReasonB != "" || len(r.VoiceA) != 0 ||
			len(r.VoiceB) != 8 || r.VoiceB[0] != 80 || r.VoiceB[1] != 0 || len(r.Clash) != 0 || r.DelayBars != 0 {
			t.Fatalf("A %s must not interfere with B: %s", why, w.Body)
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
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || !res.Ready || res.At < now.UnixMilli() || res.FeedAt != now.UnixMilli() || res.PositionB != 20.5 {
		t.Fatalf("wrong forecast origin: %s", w.Body)
	}
	want := 10.25 + float64(res.At-now.UnixMilli())*120/119/1000
	if math.Abs(res.PositionA-want) > 1e-6 {
		t.Fatalf("playing deck: %f, want %f", res.PositionA, want)
	}
}

func TestPerformanceRadarCompanion(t *testing.T) {
	levels := []byte{0, 70, 100, 0}
	full := radarFixture(levels)
	split := len(full) - len(levels) - 28
	old, side := bytes.Clone(full[:split]), full[split:]
	moov := 36 + int(binary.BigEndian.Uint32(old[36:]))
	binary.BigEndian.PutUint32(old[moov:], uint32(split-moov))
	read := func(b, hint []byte) *vocalEnvelope {
		return readVocalHint(bytes.NewReader(b), int64(len(b)), bytes.NewReader(hint), int64(len(hint)))
	}
	if v := read(old, side); v == nil || v.ms != 500 || !bytes.Equal(v.levels, levels) {
		t.Fatalf("missing companion: %v", v)
	}
	altered := bytes.Clone(old)
	altered[64] ^= 1
	if read(altered, side) != nil || read(full, side) != nil || read(old, side[1:]) != nil || read(old, append([]byte{0}, side...)) != nil {
		t.Fatal("accepted a mismatched, shadowing or malformed companion")
	}
	for _, i := range []int{0, 4, 8, len(side) - 12, len(side) - 1} {
		corrupt := bytes.Clone(side)
		corrupt[i] ^= 1
		if read(old, corrupt) != nil {
			t.Errorf("accepted corrupt companion at %d", i)
		}
	}
	lib := filepath.Dir(smDrive(t, t.TempDir(), "USB", smUSBUUID, "INSERT INTO Track(id,path,filename) VALUES (1,'../x.wav','x.wav')"))
	dir := stems.Dir(lib, true)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, smDeckStem)
	if err := os.WriteFile(p, old, 0644); err != nil {
		t.Fatal(err)
	}
	if v, reason := readRadarFile(lib, smDeckStem); v != nil || reason != "analysis" {
		t.Fatal("lost old-file reason", reason)
	}
	if err := os.WriteFile(p+".exvr", side, 0644); err != nil {
		t.Fatal(err)
	}
	if v, reason := readRadarFile(lib, smDeckStem); v == nil || reason != "" || !bytes.Equal(v.levels, levels) {
		t.Fatal("companion not loaded", reason)
	}
	if err := os.Rename(p+".exvr", p+".copy"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p+".copy", p+".exvr"); err != nil {
		t.Fatal(err)
	}
	if v, reason := readRadarFile(lib, smDeckStem); v != nil || reason != "analysis" {
		t.Fatal("accepted link", reason)
	}
}

func TestPerformanceRadarVolumeIdentity(t *testing.T) {
	media := t.TempDir()
	lib := filepath.Dir(smDrive(t, media, "USB", smUSBUUID,
		"INSERT INTO Track(id,path,filename,originTrackId,originDatabaseUuid) VALUES (7,'../a b.wav','a b.wav',88,'"+smDesktop+"')"))
	s := &Server{cfg: Config{DataRoot: t.TempDir(), MediaRoot: media, LinkUUID: smDesktop}}
	ctx := context.Background()
	// Folder lists can supply a transient ID unrelated to the disk's row.
	k := radarTrack{id: 99, net: "net://" + smDesktop + "/USB (SD)/a%20b.wav"}
	got, file := s.radarLibrary(ctx, k)
	if got != lib || file != filepath.Join(media, "USB", "a b.wav") || radarFilename(ctx, lib, file, k) != smDeskStem {
		t.Fatalf("missing exact file: lib=%q file=%q", got, file)
	}
	if radarFilename(ctx, lib, file, radarTrack{id: 99, uuid: smUSBUUID}) != "" {
		t.Fatal("ignored conflicting qualified ID")
	}
	for _, np := range []string{
		"net://" + smUSBUUID + "/USB/a b.wav",   // another player's track
		"net://" + smDesktop + "/Wrong/a b.wav", // unrelated volume
		"net://" + smDesktop + "/USB/%2e%2e/USB/a b.wav",
	} {
		if got, _ := s.radarLibrary(ctx, radarTrack{net: np}); got != "" {
			t.Errorf("resolved %q", np)
		}
	}
	smDrive(t, media, "USB 2", smSDUUID, "INSERT INTO Track(id,path,filename) VALUES (7,'../a b.wav','a b.wav')")
	if got, _ := s.radarLibrary(ctx, k); got != "" {
		t.Fatal("ambiguous equal path on two drives")
	}
}

func TestPerformanceRadarPartialBars(t *testing.T) {
	a := &vocalEnvelope{ms: 80000, levels: bytes.Repeat([]byte{80}, 640)}
	b := &vocalEnvelope{ms: 80000, levels: bytes.Repeat([]byte{60}, 640)}
	c := radarClock{rate: 1, bpm: 120, duration: 80000}
	ca := c
	ca.playing = true
	run := func() radarResult {
		r := radarResult{Bars: 8}
		r.predict([2]radarClock{ca, c}, [2]*vocalEnvelope{a, b})
		return r
	}
	b.levels[32] = stems.VocalUnknown
	if r := run(); r.Ready || r.ReasonB != "rendering" || len(r.VoiceA) != 8 || len(r.VoiceB) != 2 || len(r.Clash) != 2 || r.Clash[1] != 60 || r.DelayBars != 0 {
		t.Fatalf("expected 2 shared measured bars: %+v", r)
	}
	c.position = .25
	if r := run(); len(r.VoiceB) != 1 {
		t.Fatalf("ignored unknown fractional edge: %+v", r)
	}
	c.position = 0
	b.levels[0] = stems.VocalUnknown
	if r := run(); len(r.VoiceB) != 0 || len(r.Clash) != 0 || len(r.VoiceA) != 8 || r.VoiceA[0] != 80 {
		t.Fatalf("fabricated a quiet bar: %+v", r)
	}
	a.levels[0], b.levels[0] = stems.VocalUnknown, 0
	c.bpm = 60
	if r := run(); len(r.VoiceA) != 0 || len(r.VoiceB) != 1 || len(r.Clash) != 0 {
		t.Fatalf("B alone must use its own clock: %+v", r)
	}
	clear(b.levels)
	if r := run(); len(r.VoiceB) != 8 || r.VoiceB[0] != 0 || r.ReasonB != "" {
		t.Fatalf("real silence is not missing data: %+v", r)
	}
}

func TestPerformanceRadarSinglePausedDeck(t *testing.T) {
	s := &Server{}
	now := time.Now()
	b := mixFixture(2, "Second", 10000)
	b.Playing, b.Audible = false, false
	s.performanceMix.set.observe(mixFeed{At: now.UnixMilli(), Decks: []mixInput{b}}, now)
	s.radar.slots[2] = &radarSlot{
		key: radarTrack{id: b.TrackID, uuid: b.UUID, net: b.Net}, until: now.Add(time.Minute),
		data: &vocalEnvelope{ms: 180000, levels: bytes.Repeat([]byte{78}, 180000/radarStepMS)},
	}
	w := httptest.NewRecorder()
	s.handlePerformanceRadar(w, httptest.NewRequest(http.MethodGet, "/api/performance/radar?a=1&b=2&bars=8", nil))
	var r radarResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Ready || r.ReasonA != "stale" || r.ReasonB != "" || len(r.VoiceA) != 0 || len(r.VoiceB) != 8 || r.VoiceB[0] != 78 || len(r.Clash) != 0 || r.PlayingB || r.FeedAt != now.UnixMilli() {
		t.Fatalf("paused preview: %s", w.Body)
	}
}

func TestPerformanceRadarLiveWitness(t *testing.T) {
	svc := &liveStemsService{ctrl: &LiveStemsController{}, sched: &stems.LiveScheduler{}}
	s := &Server{liveStems: svc}
	c := svc.ctrl
	c.activeFlag.Store(true)
	owner := &liveFeedOwner{claimed: true}
	const np = "net://ab12/USB/song.wav"
	f := &svc.feeds[0]
	*f = liveDeckFeed{owner: owner, path: "cached", net: np}
	sample := radarDeckSample{state: deckState{Deck: 1, Net: np}}
	c.active[0], c.automatic[0] = f.path, owner
	check := func(want string) {
		t.Helper()
		if v, why := s.liveVocalEnvelope(sample); v != nil || why != want {
			t.Fatalf("got %q, want %q", why, want)
		}
	}
	check("rendering")
	c.active[0] = ""
	check("missing")
	c.pending[0] = &liveStemsPending{}
	check("rendering")
	c.active[0], c.pending[0] = f.path, nil
	sample.state.Net += ".other"
	check("missing")
	sample.state.Net = np
	sample.fileStems = true
	check("missing")
	sample.fileStems = false
	f.stream = &streamStemsLoad{id: 99}
	check("missing")
	sample.streamID = 98
	check("missing")
	sample.streamID = 99
	check("rendering")
	f.stream.stopped = true
	check("missing")
	f.stream.stopped = false
	c.active[0] = "other"
	check("missing")
	c.active[0] = f.path
	c.automatic[0] = nil // a manual load of the very same path
	check("missing")
	c.automatic[0] = &liveFeedOwner{claimed: true}
	check("missing")
	c.automatic[0] = owner
	owner.epoch++
	check("missing")
}

func TestPerformanceRadarStreamIdentityStaysLocal(t *testing.T) {
	now := time.Now()
	const id = 8765432
	d := mixFixture(1, "One", 0)
	d.StreamID, d.TrackID = id, id
	frame := mixFeed{At: now.UnixMilli(), Decks: []mixInput{d}}
	if !frame.valid(frame.At) || frame.Decks[0].Net != "" || frame.Decks[0].UUID != "" {
		t.Fatal("stream was allowed to select a file")
	}
	s := &Server{}
	s.performanceMix.set.observe(frame, now)
	for _, mode := range []string{"deck", "web", "remote", "forwarded"} {
		local := mode == "deck"
		w := httptest.NewRecorder()
		path := "/v1/enginex/performance/radar"
		if mode == "web" {
			path = "/api/performance/radar"
		}
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+path+"?a=1&b=2&bars=8", nil)
		if mode != "remote" {
			req.RemoteAddr = "127.0.0.1:1212"
		}
		if mode == "forwarded" {
			req.Header.Set("X-Forwarded-For", "192.0.2.1")
		}
		s.handlePerformanceRadar(w, req)
		var r radarResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.ReasonA != "missing" || (local && r.LiveIDA != id) || (!local && (r.LiveIDA != 0 || r.TrackA != 0)) || s.radar.slots[1] != nil {
			t.Fatalf("local=%v: %s", local, w.Body)
		}
	}
	if raw, err := json.Marshal(s.performanceMix.set.snapshot()); err != nil || bytes.Contains(raw, []byte("streamId")) {
		t.Fatal("transient stream ID in journal", err)
	}
	for _, bad := range []int64{-1, mixMaxID + 1} {
		frame.Decks[0].StreamID = bad
		if frame.valid(frame.At) {
			t.Fatal("accepted invalid stream ID", bad)
		}
	}
}
