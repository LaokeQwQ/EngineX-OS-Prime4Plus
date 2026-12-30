package webui

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// #578: Auto Mix is off by default and writes no line; its three settings only where they differ.
func TestAutoMixSettings_578(t *testing.T) {
	dir := t.TempDir()
	ui := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	conf := func() string { b, _ := os.ReadFile(filepath.Join(dir, "settings.conf")); return string(b) }
	if v := ui.loadUI(); v.AutoMix || !v.AutoMixSync || v.AutoMixBars != "4" || !v.AutoMixReturn || v.AutoMixReturnBars != "16" || v.AutoMixStyle != "fade" {
		t.Fatalf("defaults: %+v", v)
	}
	if code, _ := uiPost(t, srv.URL, "autoGain=1"); code != 200 || strings.Contains(conf(), "auto_mix") {
		t.Fatalf("another setting wrote it: %d %q", code, conf())
	}
	if code, v := uiPost(t, srv.URL, "autoMix=1"); code != 200 || !v.AutoMix || !strings.Contains(conf(), "\nauto_mix=1\n") || strings.Contains(conf(), "auto_mix_") {
		t.Fatalf("on: %d %q", code, conf())
	}
	if code, v := uiPost(t, srv.URL, "autoMixSync=0&autoMixBars=8&autoMixReturn=0"); code != 200 || !v.AutoMix || v.AutoMixSync || v.AutoMixBars != "8" || v.AutoMixReturn {
		t.Fatalf("its settings: %d %+v", code, v)
	}
	if v := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); !v.AutoMix || v.AutoMixSync || v.AutoMixBars != "8" || v.AutoMixReturn {
		t.Fatalf("lost over a restart: %+v", v)
	}
	for _, bars := range []string{"auto", "2", "4", "8"} { // over fewer bars, or by how far it is; an older version does not know the line and goes on with its 16
		code, v := uiPost(t, srv.URL, "autoMixReturn=1&autoMixReturnBars="+bars)
		if code != 200 || !v.AutoMixReturn || v.AutoMixReturnBars != bars || !strings.Contains(conf(), "\nauto_mix_return_bars="+bars+"\n") || strings.Contains(conf(), "auto_mix_return=") {
			t.Fatalf("back over %s bars: %d %+v %q", bars, code, v, conf())
		}
	}
	if code, v := uiPost(t, srv.URL, "autoMixReturn=0"); code != 200 || v.AutoMixReturn || v.AutoMixReturnBars != "8" {
		t.Fatalf("off: %d %+v", code, v)
	}
	if v := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); v.AutoMixReturn || v.AutoMixReturnBars != "8" {
		t.Fatalf("lost over a restart: %+v", v)
	}
	if code, v := uiPost(t, srv.URL, "autoMixStyle=eq"); code != 200 || v.AutoMixStyle != "eq" || !strings.Contains(conf(), "\nauto_mix_style=eq\n") {
		t.Fatalf("EQ style: %d %+v %q", code, v, conf())
	}
	if v := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil).loadUI(); v.AutoMixStyle != "eq" {
		t.Fatalf("lost over a restart: %+v", v)
	}
	before := conf()
	for _, bad := range []string{"autoMixStyle=", "autoMixStyle=EQ", "autoMixStyle=cut", "autoMix=", "autoMix=true", "autoMixBars=3", "autoMixBars=", "autoMixSync=2", "autoMixReturn=x", "autoMixBars=2&autoMix=x", "autoMixReturnBars=3", "autoMixReturnBars=Auto", "autoMixBars=32", "autoMixReturnBars=", "autoMixReturn=1&autoMixReturnBars=x"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 || conf() != before {
			t.Errorf("%s: %d, file changed %v", bad, code, conf() != before)
		}
	}
	if code, v := uiPost(t, srv.URL, "autoMixRange=50"); code != 200 || v.AutoMixRange != "50" || !strings.Contains(conf(), "\nauto_mix_range=50\n") {
		t.Errorf("the range: %d %+v", code, v)
	}
	for _, bad := range []string{"autoMixRange=", "autoMixRange=8", "autoMixRange=100", "autoMixRange=Deck"} {
		if code, _ := uiPost(t, srv.URL, bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _ := uiPost(t, srv.URL, "autoMix=0&autoMixSync=1&autoMixBars=4&autoMixReturn=1&autoMixReturnBars=16&autoMixStyle=fade&autoMixRange=deck"); code != 200 || strings.Contains(conf(), "auto_mix") {
		t.Fatalf("taken back: %q", conf())
	}
	var v uiSettings
	v.AutoMixBars, v.AutoMixSync, v.AutoMixReturnBars = "4", true, "16"
	for _, line := range [][2]string{{"auto_mix", "yes"}, {"auto_mix_bars", "32"}, {"auto_mix_sync", ""}, {"auto_mix_return_bars", "3"}} {
		if v.loadAutoMix(line[0], line[1]); v.AutoMix || !v.AutoMixSync || v.AutoMixBars != "4" || v.AutoMixReturnBars != "16" {
			t.Errorf("%v changed something", line)
		}
	}
}

// Back to Own BPM got Auto and 2 Bars, Auto Mix Length 16 Bars. What an older version reads of them is its usual 16 bars and 4 bars: the way back is
// never switched off by a word it does not know.
func TestAutoMixNewChoicesForAnOlderVersion_578(t *testing.T) {
	bars, back, styles := uiAutoMixBars, uiAutoMixReturnBars, uiAutoMixStyles
	defer func() { uiAutoMixBars, uiAutoMixReturnBars, uiAutoMixStyles = bars, back, styles }()
	// Each version is closed before the lists change: a service that still runs reads the settings beside the test.
	post := func(dir, query string) (int, uiSettings) {
		s := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
		srv := httptest.NewServer(s)
		defer func() { srv.Close(); s.Close() }()
		return uiPost(t, srv.URL, query)
	}
	load := func(dir string) uiSettings {
		s := New(Config{AccessToken: "c", UIDir: dir, StateDir: t.TempDir()}, nil)
		defer s.Close()
		return s.loadUI()
	}
	{ // EQ Light, for a version that knows Fade and EQ only: Fade
		dir := t.TempDir()
		code, v := post(dir, "autoMix=1&autoMixStyle=light")
		if code != 200 || v.AutoMixStyle != "light" {
			t.Fatalf("light: %d %+v", code, v)
		}
		uiAutoMixStyles = []string{"fade", "eq"}
		if v := load(dir); !v.AutoMix || v.AutoMixStyle != "fade" {
			t.Errorf("light read by an older version: %+v", v)
		}
		uiAutoMixStyles = styles
	}
	for _, c := range [][2]string{{"16", "auto"}, {"16", "2"}} {
		uiAutoMixBars, uiAutoMixReturnBars = bars, back
		dir := t.TempDir()
		code, v := post(dir, "autoMix=1&autoMixBars="+c[0]+"&autoMixReturnBars="+c[1])
		if code != 200 || v.AutoMixBars != c[0] || v.AutoMixReturnBars != c[1] {
			t.Fatalf("%v: %d %+v", c, code, v)
		}
		uiAutoMixBars, uiAutoMixReturnBars = []string{"2", "4", "8"}, []string{"4", "8", "16"} // as 5.4.0.5 has them
		if v := load(dir); !v.AutoMix || !v.AutoMixReturn || v.AutoMixReturnBars != "16" || v.AutoMixBars != "4" {
			t.Errorf("%v read by an older version: %+v", c, v)
		}
	}
}

// A copy of settings carries what differs, and a copy that says nothing means the usual: an older version refuses a whole copy over a key it does not know.
func TestAutoMixCopy_578(t *testing.T) {
	v := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil).loadUI()
	for key := range copyUIForOthers(v) {
		if strings.HasPrefix(key, "autoMix") {
			t.Errorf("%s is sent although it is as usual", key)
		}
	}
	on := v
	on.AutoMix, on.AutoMixBars, on.AutoMixReturn, on.AutoMixReturnBars = true, "2", false, "4"
	sent := copyUIForOthers(on)
	if string(sent["autoMix"]) != "true" || string(sent["autoMixBars"]) != `"2"` || string(sent["autoMixReturn"]) != "false" || string(sent["autoMixReturnBars"]) != `"4"` || sent["autoMixSync"] != nil {
		t.Fatalf("sent: %v", sent)
	}
	got, _, err := copyUIMerge(v, sent, "SC6000")
	if err != nil || !got.AutoMix || got.AutoMixBars != "2" || got.AutoMixReturn || got.AutoMixReturnBars != "4" || !got.AutoMixSync {
		t.Fatalf("%v %+v", err, got)
	}
	if got, _, err = copyUIMerge(got, copyUIForOthers(v), "SC6000"); err != nil || got.AutoMix || got.AutoMixBars != "4" || !got.AutoMixReturn || got.AutoMixReturnBars != "16" {
		t.Fatalf("a copy without it: %v %+v", err, got)
	}
	on.AutoMixBars, on.AutoMixReturn, on.AutoMixReturnBars, on.AutoMixStyle = "16", true, "auto", "eq"
	if got, _, err = copyUIMerge(v, copyUIForOthers(on), "SC6000"); err != nil || got.AutoMixBars != "16" || !got.AutoMixReturn || got.AutoMixReturnBars != "auto" || got.AutoMixStyle != "eq" {
		t.Fatalf("the new choices: %v %+v", err, got)
	}
	on.AutoMixRange = "50"
	if got, _, err = copyUIMerge(v, copyUIForOthers(on), "SC6000"); err != nil || got.AutoMixRange != "50" {
		t.Fatalf("the range: %v %+v", err, got)
	}
	if got, _, err = copyUIMerge(got, copyUIForOthers(v), "SC6000"); err != nil || got.AutoMixRange != "deck" {
		t.Fatalf("a copy without the range: %v %+v", err, got)
	}
	if _, _, err := copyUIMerge(v, map[string]json.RawMessage{"autoMixBars": json.RawMessage(`"32"`)}, "SC6000"); err == nil {
		t.Error("a length that is not offered is accepted")
	}
}

// autoMixGrid is a straight grid; the first beat at first, negative numbers before the first bar as Engine counts them.
func autoMixGrid(bpm, first, length float64, number int64) (beats []enginedb.DisplayBeat) {
	for ms := first; ms <= length; ms += 60000 / bpm {
		beats = append(beats, enginedb.DisplayBeat{MS: ms, Number: number})
		number++
	}
	return beats
}

func TestAutoMixPlan_578(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	straight := autoMixSong{lengthMS: 80000, firstMS: 0, lastMS: 78000, beats: autoMixGrid(120, 250, 80000, 0), bpm: 120, cueMS: -1}
	for _, bars := range []int{2, 4, 8} {
		p := straight.plan(bars)
		// the last bar line with sound is at 76250
		if !p.Known || !p.Beat || !near(p.ToMS, 76250) || !near(p.FromMS, 76250-float64(bars)*2000) || !near(p.BPM, 120) || !p.InBeat || !near(p.InMS, 250) || !near(p.InBPM, 120) || p.Cue {
			t.Errorf("%d bars: %+v", bars, p)
		}
	}
	pickup := straight
	pickup.beats = autoMixGrid(120, 250, 80000, 3) // three beats of the bar before are missing: the first bar begins with the second beat
	if p := pickup.plan(4); !near(p.InMS, 750) || !near(p.ToMS, 76750) {
		t.Errorf("a pick-up: %+v", p)
	}

	cue := straight
	cue.cueMS = 32260 // a hair behind a bar line
	if p := cue.plan(4); !p.Cue || !p.InBeat || !near(p.InMS, 32250) {
		t.Errorf("the DJ's Cue: %+v", p)
	}
	cue.cueMS = 33400 // in the middle of a bar: the bar it is in
	if p := cue.plan(4); !p.Cue || !near(p.InMS, 32250) {
		t.Errorf("a Cue in a bar: %+v", p)
	}
	cue.cueMS = 70000 // nothing would be left of the song
	if p := cue.plan(4); p.Cue || !near(p.InMS, 250) {
		t.Errorf("a Cue at the end: %+v", p)
	}

	wild := straight
	wild.beats = autoMixGrid(120, 250, 80000, 0)
	for i := range wild.beats {
		wild.beats[i].MS += 40 * math.Sin(float64(i))
	}
	if p := wild.plan(4); p.Beat || p.InBeat || !near(p.ToMS, 78000) || p.ToMS-p.FromMS < 7000 || p.ToMS-p.FromMS > 9000 {
		t.Errorf("a wild grid: %+v", p)
	}
	none := straight
	none.beats, none.bpm = nil, 0
	if p := none.plan(4); p.Beat || !near(p.FromMS, 70000) || !near(p.ToMS, 78000) || !near(p.InMS, 0) {
		t.Errorf("no grid: %+v", p)
	}
	ends := straight
	ends.beats = autoMixGrid(120, 250, 50000, 0) // the grid is over long before the sound
	if p := ends.plan(4); p.Beat || !near(p.ToMS, 78000) {
		t.Errorf("a grid that ends early: %+v", p)
	}
	short := autoMixSong{lengthMS: 20000, lastMS: 20000, beats: autoMixGrid(120, 0, 20000, 0), bpm: 120, cueMS: -1}
	if p := short.plan(8); p.Beat || p.ToMS > 19600.01 || p.ToMS-p.FromMS > 19600.0/3+0.01 {
		t.Errorf("a very short song: %+v", p)
	}
	// EQ style: the beat in the middle of the transition in the song that goes, and how long a beat is in each.
	if p := straight.plan(4); !near(p.MidMS, p.FromMS+4000) || !near(p.BeatMS, 500) || !near(p.InBeatMS, 500) || p.BassLate != 0 {
		t.Errorf("the middle: %+v", p)
	}
	if p := wild.plan(4); p.MidMS != 0 || p.InBeatMS != 0 {
		t.Errorf("no steady grid, no middle: %+v", p)
	}
	full := straight
	full.lastMS = 80000 // sound to the last sample: the old deck still has to be stopped before Continue takes over there
	if p := full.plan(2); p.ToMS > 79600 {
		t.Errorf("sound to the end: %+v", p)
	}
	for _, s := range []autoMixSong{{}, {lengthMS: 100, lastMS: 100}, {lengthMS: 500000, firstMS: 499999, lastMS: 500000, cueMS: -1}} {
		p := s.plan(8)
		if p.FromMS > p.ToMS || p.FromMS < 0 || p.InMS < 0 || math.IsNaN(p.FromMS) {
			t.Errorf("%+v: %+v", s, p)
		}
	}
}

// The basses change hands on the bar line in the middle, or later where the new song has none yet: at the latest after three quarters of the length.
func TestAutoMixBassLate_578(t *testing.T) {
	// 120 BPM from 250 ms, one value of the low band every 100 ms; kicks (and so bass) from fromMS on.
	song := func(fromMS float64) autoMixSong {
		s := autoMixSong{lengthMS: 80000, lastMS: 78000, beats: autoMixGrid(120, 250, 80000, 0), bpm: 120, cueMS: -1, low: make([]byte, 800), binMS: 100}
		for i := range s.low {
			if at := float64(i)*100 - 250; float64(i)*100 >= fromMS-100 && math.Mod(at+500, 500) < 200 {
				s.low[i] = 180
			} else {
				s.low[i] = 3
			}
		}
		return s
	}
	bar := func(n float64) float64 { return 250 + n*2000 }
	for _, c := range []struct {
		from       float64
		bars, late int
	}{
		{0, 4, 0},           // bass from the first beat
		{bar(2), 4, 0},      // there in the bar after the middle
		{bar(3), 4, 4},      // a bar of hi-hats more: the old bass stays that long
		{bar(5), 4, 4},      // none before three quarters: then all the same
		{bar(6), 8, 8},      // 8 bars: two later
		{bar(30), 8, 8},     // none in sight, though the song has it later
		{bar(2), 2, 2},      // 2 bars: the middle is a bar line, three quarters half a bar later
		{bar(1), 2, 0},      //
		{bar(8), 16, 0},     //
		{bar(11.5), 16, 12}, // from the middle of a bar: the next bar line has two beats of it
	} {
		if p := song(c.from).plan(c.bars); p.BassLate != c.late {
			t.Errorf("bass from %.0f ms, %d bars: %d beats late, not %d", c.from, c.bars, p.BassLate, c.late)
		}
	}
	silent := song(0)
	for i := range silent.low {
		silent.low[i] = 2
	}
	if p := silent.plan(4); p.BassLate != 0 {
		t.Errorf("a song without bass is not waited for: %d", p.BassLate)
	}
}

func TestAutoMixSound_578(t *testing.T) {
	bands := make([]byte, 3*1000)
	for i := 100; i < 900; i++ {
		bands[3*i+i%3] = 200
	}
	for i := 900; i < 950; i++ {
		bands[3*i] = 9 // hiss at -27 dB is not the song any more
	}
	first, last, ok := autoMixSound(enginedb.DisplayWave{Bands: bands, SamplesPerBin: 4410}, 44100, 100000)
	if !ok || first != 10000 || last != 90000 {
		t.Errorf("sound from %v to %v (%v)", first, last, ok)
	}
	for _, w := range []enginedb.DisplayWave{{}, {Bands: make([]byte, 3000), SamplesPerBin: 4410}, {Bands: bands[:30], SamplesPerBin: 4410}} {
		if _, _, ok := autoMixSound(w, 44100, 100000); ok {
			t.Error("a waveform that says nothing is believed")
		}
	}
}

// The feed is what struct sc_am_feed says (tools/ui-mod/auto_mix.h), and "taken" is the hook's own word.
func TestAutoMixFeed_578(t *testing.T) {
	old := autoMixFeedPath
	autoMixFeedPath = filepath.Join(t.TempDir(), "enginex", "auto-mix")
	defer func() { autoMixFeedPath = old }()
	s := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	post := func(q string) (int, bool) {
		w := httptest.NewRecorder()
		s.autoMixFadePost(w, httptest.NewRequest("POST", "/v1/enginex/automix/fade?"+q, nil))
		var v struct{ Taken bool }
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v.Taken
	}
	for _, bad := range []string{"", "d1=loud", "d1=in:x", "d1=in:200000", "d5=in:100", "d1=in:1:2:3", "d1=in:-5", "d1=in:5&apart=2",
		"d1=in:1:0:5:100", "d1=in:1:0:x:44100", "d1=free:1:0:5:44100", "d1=silent:1:0:5:44100", "d1=in:1:0:5:44100:2", "d1=in:1:0:5:44100:1:1", "d1=free:1:0:5:44100:1"} {
		if code, _ := post(bad); code != 400 {
			t.Errorf("%q: %d", bad, code)
		}
	}
	if code, taken := post("d2=silent:1:15000"); code != 200 || taken {
		t.Fatalf("nobody answers: %d %v", code, taken)
	}
	read := func() []byte { b, _ := os.ReadFile(autoMixFeedPath); return b }
	u32 := func(b []byte, at int) uint32 { return binary.LittleEndian.Uint32(b[at:]) }
	b := read()
	if len(b) != 256 || u32(b, 32) != 2 || u32(b, 36) != 1 || u32(b, 40) != 1 || u32(b, 44) != 1 || u32(b, 48) != 15000 || binary.LittleEndian.Uint64(b[56:]) == 0 || u32(b, 0) != 0 {
		t.Fatalf("the record: % x", b)
	}
	// A hook that answers.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
			b := read()
			f, err := os.OpenFile(autoMixFeedPath, os.O_WRONLY, 0)
			if err != nil {
				return
			}
			for d := 0; d < 4 && len(b) == 256; d++ {
				if u32(b, 32*d)&1 == 0 {
					_, _ = f.WriteAt(b[32*d+4:32*d+8], int64(128+16*d))
				}
			}
			f.Close()
		}
	}()
	if code, taken := post("d1=out:7500:8000&d2=in:7500"); code != 200 || !taken {
		t.Errorf("answered: %d %v", code, taken)
	}
	close(stop)
	<-done
	b = read()
	if u32(b, 4) != 1 || u32(b, 8) != 3 || u32(b, 12) != 7500 || u32(b, 16) != 8000 || u32(b, 36) != 2 || u32(b, 40) != 2 || u32(b, 32) != 4 || u32(b, 20)|u32(b, 52) != 0 {
		t.Errorf("two decks: % x", b)
	}
	// A new stream-sync beside the same Engine: the numbers go on, or the hook would take the next one for the last.
	autoMixFeed.f.Close()
	autoMixFeed.f = nil
	post("d1=out:7500:8000&d2=in:7500&apart=1") // not on the same beat: the other curve
	if b = read(); u32(b, 20) != 1 || u32(b, 52) != 1 {
		t.Errorf("the curve: % x", b)
	}
	// The EQ style's record stands behind the answers and names the want it belongs to.
	post("d1=out:7500:8000:3175200:44100&d2=in:7500:0:352800:48000")
	b = read()
	if u32(b, 192) != u32(b, 4) || u32(b, 196) != 44100 || u32(b, 200) != 3175200 || u32(b, 208) != u32(b, 36) || u32(b, 212) != 48000 || u32(b, 216) != 352800 || u32(b, 12) != 7500 || u32(b, 16) != 8000 {
		t.Errorf("the EQ record: % x", b[:64])
	}
	post("d1=out:7500:8000:3175200:44100:1&d2=in:7500:0:352800:48000:1") // EQ Light
	if b = read(); u32(b, 196) != 44100 || u32(b, 204) != 1 || u32(b, 220) != 1 || u32(b, 216) != 352800 {
		t.Errorf("the EQ Light record: % x", b[192:])
	}
	post("d1=out:7500:8000:3175200:44100&d2=in:7500:0:352800:48000")
	if b = read(); u32(b, 204)|u32(b, 220) != 0 {
		t.Errorf("EQ after it: % x", b[192:])
	}
	post("d1=out:7500:8000&d2=in:7500")
	if b = read(); u32(b, 196) != 0 || u32(b, 212) != 0 || u32(b, 192) != u32(b, 4) {
		t.Errorf("a plain fade after it: % x", b[192:])
	}
	post("d2=free")
	if b = read(); u32(b, 52) != 0 {
		t.Error("the curve of the last one stays")
	}
	if u32(b, 36) != 8 || u32(b, 40) != 0 {
		t.Errorf("after a restart: % x", b[32:64])
	}
	if h, err := os.ReadFile("../../tools/ui-mod/auto_mix.h"); err != nil || !strings.Contains(string(h), "enum { SC_AM_FREE, SC_AM_SILENT, SC_AM_IN, SC_AM_OUT, SC_AM_KINDS };") ||
		!strings.Contains(string(h), `#define SC_AM_DIR "/run/enginex"`) || !strings.Contains(string(h), "SC_AM_LONGEST_MS = 180000") || old != "/run/enginex/auto-mix" {
		t.Error("the hook's header does not agree")
	}
}

// A song that the DJ has left at a place of their own comes in from there: the first beat of its grid at it or behind it, whatever beat of the bar.
func TestAutoMixFromTheDJsPlace_578(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.01 }
	s := autoMixSong{lengthMS: 80000, lastMS: 78000, beats: autoMixGrid(120, 250, 80000, 0), bpm: 120, cueMS: 10250, low: make([]byte, 800), binMS: 100}
	for _, c := range []struct{ place, in float64 }{
		{30130, 30250}, {30250, 30250}, {30280, 30250}, {30291, 30750}, {0, 250},
		{74000, 74250}, // behind the song's own place to go out: still on the beat
	} {
		if p := s.planFrom(4, c.place); !p.InBeat || p.Cue || !near(p.InMS, c.in) || !near(p.InBeatMS, 500) {
			t.Errorf("from %v: %+v", c.place, p)
		}
	}
	if p := s.planFrom(4, -1); !p.Cue || !near(p.InMS, 10250) {
		t.Errorf("no place of their own: %+v", p)
	}
	// Too near the end for a tempo, and a song without a grid: from the place itself, not on a beat.
	if p := s.planFrom(4, 79000); p.InBeat || !near(p.InMS, 79000) {
		t.Errorf("at the very end: %+v", p)
	}
	none := s
	none.beats = nil
	if p := none.planFrom(4, 30130); p.InBeat || !near(p.InMS, 30130) {
		t.Errorf("no grid: %+v", p)
	}
}

func TestAutoMixSongRequests_578(t *testing.T) {
	s := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	s.shadow.dataRoot, s.shadow.mediaRoot = t.TempDir(), t.TempDir()
	get := func(q string) (int, autoMixPlan) {
		w := httptest.NewRecorder()
		s.autoMixSongGet(w, httptest.NewRequest("GET", "/v1/enginex/automix/song?"+q, nil))
		var p autoMixPlan
		_ = json.Unmarshal(w.Body.Bytes(), &p)
		return w.Code, p
	}
	for _, q := range []string{"databaseUuid=u&trackId=1", "bars=5&trackId=1", "bars=4&net=" + strings.Repeat("a", trackGainRawMax+1), "bars=4&at=-1", "bars=4&at=NaN", "bars=4&at=x", "bars=4&at="} {
		if code, _ := get(q); code != http.StatusBadRequest {
			t.Errorf("%.40s: %d", q, code)
		}
	}
	for _, q := range []string{"bars=4&at=30130&databaseUuid=nobody&trackId=1", "bars=4&databaseUuid=nobody&trackId=1", "bars=2&net=&uri=&tid=", "bars=8&uri=" + url.QueryEscape("streaming://TIDAL/Track/5")} {
		if code, p := get(q); code != 200 || p.Known {
			t.Errorf("%s: %d %+v", q, code, p)
		}
	}
}

// The Web Console: Off, Continue is the unit's own switch, so only Auto Mix and what belongs to it stands here.
func TestConsoleAutoMix_578(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`id="autoMix"`, `id="autoMixSync"`, `id="autoMixBars"`, `id="autoMixReturn"`, `id="autoMixStyle"`, `id="autoMixRange"`} {
		if strings.Count(string(page), want) != 1 {
			t.Errorf("%s: %d times in the page", want, strings.Count(string(page), want))
		}
	}
	for _, key := range []string{"autoMix", "autoMixHint", "autoMixSync", "autoMixBars", "autoMixReturn", "autoMixBackAuto", "autoMixBack2", "autoMixStyle", "autoMixStyleHint", "autoMixFade", "autoMixRange", "autoMixRangeHint", "autoMixRangeDeck", "autoMixBack4", "autoMixBack8", "autoMixBack16", "autoMixMod"} {
		if !regexp.MustCompile(`(?m)^` + key + `:\['(?:[^'\\]|\\.)+','(?:[^'\\]|\\.)+','(?:[^'\\]|\\.)+','(?:[^'\\]|\\.)+'\],$`).Match(page) {
			t.Errorf("%s is not there in four languages", key)
		}
	}
	// A hidden row that is nobody's kid is named under "This unit does not have": the three below the first one are not missing, they only stand under it.
	if !strings.Contains(string(page), `['sync','bars','style','range','back'].includes(r.dataset.automix))r.classList.add('kid')`) || strings.Count(string(page), "data-automix=\"") != 6 {
		t.Error("a row of Auto Mix would be named as missing")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	block := regexp.MustCompile(`(?m)^\{const mixOn=.*$`).Find(page)
	if block == nil {
		t.Fatal("no block for it in the page")
	}
	script := `const v=JSON.parse(process.argv[1]),off=JSON.parse(process.argv[2]),set={},rows=['main','sync','bars','style','range','back'].map(k=>({dataset:{automix:k},hidden:false}));
const sub={dataset:{}},box={},t=k=>k,$=()=>box,document={querySelectorAll:s=>s==='[data-automix]'?rows:[],querySelector:s=>s==='[data-automix=main] .sub'?sub:null},setVal=(k,x)=>set[k]=x;
` + string(block) + `
process.stdout.write(rows.filter(r=>!r.hidden).map(r=>r.dataset.automix).join(' ')+' | '+JSON.stringify(set)+(sub.textContent==='autoMixMod'&&box.disabled?' the Mod is on':''))`
	for _, c := range []struct{ v, off, want string }{
		{`{"autoMix":false,"autoMixSync":true,"autoMixBars":"4","autoMixStyle":"fade","autoMixReturn":true}`, `[]`, `main | {"autoMix":"0","autoMixSync":"1","autoMixBars":"4","autoMixStyle":"fade","autoMixRange":"deck","autoMixReturn":"16"}`},
		{`{"autoMix":true,"autoMixSync":true,"autoMixBars":"4","autoMixStyle":"fade","autoMixReturn":true,"autoMixReturnBars":"8"}`, `[]`, `main sync bars style range back | {"autoMix":"1","autoMixSync":"1","autoMixBars":"4","autoMixStyle":"fade","autoMixRange":"deck","autoMixReturn":"8"}`},
		{`{"autoMix":true,"autoMixSync":true,"autoMixBars":"8","autoMixReturn":false,"autoMixReturnBars":"8"}`, `[]`, `main sync bars style range back | {"autoMix":"1","autoMixSync":"1","autoMixBars":"8","autoMixStyle":"fade","autoMixRange":"deck","autoMixReturn":"0"}`},
		{`{"autoMix":true,"autoMixSync":true,"autoMixBars":"16","autoMixReturn":true,"autoMixReturnBars":"auto"}`, `[]`, `main sync bars style range back | {"autoMix":"1","autoMixSync":"1","autoMixBars":"16","autoMixStyle":"fade","autoMixRange":"deck","autoMixReturn":"auto"}`},
		{`{"autoMix":true,"autoMixSync":true,"autoMixBars":"4","autoMixReturn":true,"autoMixStyle":"eq"}`, `[]`, `main sync bars style range back | {"autoMix":"1","autoMixSync":"1","autoMixBars":"4","autoMixStyle":"eq","autoMixRange":"deck","autoMixReturn":"16"}`},
		{`{"autoMix":true,"autoMixSync":true,"autoMixBars":"4","autoMixStyle":"light","autoMixRange":"50","autoMixReturn":true}`, `[]`, `main sync bars style range back | {"autoMix":"1","autoMixSync":"1","autoMixBars":"4","autoMixStyle":"light","autoMixRange":"50","autoMixReturn":"16"}`},
		{`{"autoMix":true,"autoMixSync":false,"autoMixBars":"2","autoMixReturn":true}`, `[]`, `main sync bars | {"autoMix":"1","autoMixSync":"0","autoMixBars":"2","autoMixStyle":"fade","autoMixRange":"deck","autoMixReturn":"16"}`},
		{`{"autoMix":true,"autoMixSync":true,"autoMixBars":"4","autoMixStyle":"fade","autoMixReturn":true,"autoMixMod":true}`, `[]`, `main | {"autoMix":"0","autoMixSync":"1","autoMixBars":"4","autoMixStyle":"fade","autoMixRange":"deck","autoMixReturn":"16"} the Mod is on`},
		{`{"autoMix":true,"autoMixSync":true,"autoMixBars":"4","autoMixStyle":"fade","autoMixReturn":true}`, `["stems"]`, ` | {"autoMix":"1","autoMixSync":"1","autoMixBars":"4","autoMixStyle":"fade","autoMixRange":"deck","autoMixReturn":"16"}`},
	} {
		if out, err := exec.Command(node, "-e", script, c.v, c.off).CombinedOutput(); err != nil || string(out) != c.want {
			t.Errorf("%s %s:\n got %s (%v)\nwant %s", c.v, c.off, out, err, c.want)
		}
	}
}

// #590: a tester's log said nothing about why songs were faded beside the beat. One line for every transition, and only the words we know get into it.
func TestAutoMixLine_590(t *testing.T) {
	old := autoMixFeedPath
	autoMixFeedPath = filepath.Join(t.TempDir(), "enginex", "auto-mix")
	defer func() { autoMixFeedPath = old }()
	var said bytes.Buffer
	log.SetOutput(&said)
	defer log.SetOutput(os.Stderr)
	s := New(Config{AccessToken: "c", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	for q, want := range map[string]string{
		"d1=out:7500:8000&d2=in:7500&bpm=120.0:124.0":                          "Auto Mix: deck 1 to deck 2 in 7.5 s, 120.0 to 124.0 BPM, on the beat; the sound output does not answer",
		"d2=out:7500:8000&d1=in:7500&apart=1&why=range&bpm=96.0:128.0":         "Auto Mix: deck 2 to deck 1 in 7.5 s, 96.0 to 128.0 BPM, not on the beat: the tempos are further apart than the pitch range; the sound output does not answer",
		"d1=out:7500:8000&d2=in:7500&apart=1&why=%0Aroot%20login&bpm=nan:%0A1": "Auto Mix: deck 1 to deck 2 in 7.5 s, not on the beat: no reason given; the sound output does not answer",
		"d1=out:7500:8000&d2=in:7500&apart=1":                                  "Auto Mix: deck 1 to deck 2 in 7.5 s, not on the beat: no reason given; the sound output does not answer",
		"d1=out:7500:8000:1:44100&d2=in:7500:0:2:44100&bpm=120.0:124.0":        "Auto Mix: deck 1 to deck 2 in 7.5 s, 120.0 to 124.0 BPM, on the beat, EQ; the sound output does not answer",
		"d1=free&d2=free":   "",
		"d2=silent:1:15000": "",
	} {
		said.Reset()
		s.autoMixFadePost(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/enginex/automix/fade?"+q, nil))
		got := said.String()
		if want == "" && got != "" || !strings.HasSuffix(got, want+"\n") && want != "" || strings.Count(got, "\n") > 1 {
			t.Errorf("%s: %q", q, got)
		}
	}
	q, _ := url.ParseQuery("d1=out:7500:8000&d2=in:7500&bpm=120.0:124.0")
	wants, err := parseAutoMixWants(q)
	if line := autoMixLine(q, wants, true); err != nil || line != "Auto Mix: deck 1 to deck 2 in 7.5 s, 120.0 to 124.0 BPM, on the beat" {
		t.Errorf("%v %q", err, line)
	}
}
