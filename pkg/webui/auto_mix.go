package webui

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// Auto Mix (#578): a second choice beside the official Continue. Continue plays the next song of the list when the last one has ended; Auto Mix lets
// the next one come in on a free deck while the last one ends.
//
// The unit's screen decides when and on which decks (scAm* in tools/ui-mod/auto_mix.qml), Engine picks the next song itself, and the hook fades
// (tools/ui-mod/auto_mix.h). Here is what only the library knows, where a song's sound begins and ends and where its bars are, and the way to the hook.
//
// The idea of taking the place from beat grid and waveform is that of Automix DJ by LoxlC (GPL-3.0-or-later), the community Mod for the PRIME GO.

var (
	uiAutoMixBars = []string{"2", "4", "8", "16"}
	// "auto": 4 bars for each BPM that the song has to go back, 8 to 64 (scAmBackBars in auto_mix.qml). An older version does not know the word and
	// goes on with its 16.
	uiAutoMixReturnBars = []string{"auto", "2", "4", "8", "16"}
	uiAutoMixStyles     = []string{"fade", "light", "eq"} // "eq", "light": for two songs on the same beat, the hook's shelves (tools/ui-mod/auto_mix_eq.h)
	// Auto Mix Range (#590): "deck", as wide as the pitch range of the deck that comes in; "20", "50": that deck gets so wide a range for the mix.
	uiAutoMixRanges = []string{"deck", "20", "50"}
)

// autoMixText is its part of settings.conf: only what differs from the defaults (off; in time, 4 bars, back to the song's own BPM over 16, fade).
func (v uiSettings) autoMixText() string {
	text := ""
	if v.AutoMix {
		text += "auto_mix=1\n"
	}
	if !v.AutoMixSync {
		text += "auto_mix_sync=0\n"
	}
	if v.AutoMixBars != "4" && slices.Contains(uiAutoMixBars, v.AutoMixBars) {
		text += "auto_mix_bars=" + v.AutoMixBars + "\n"
	}
	if !v.AutoMixReturn {
		text += "auto_mix_return=0\n"
	}
	if v.AutoMixReturnBars != "16" && slices.Contains(uiAutoMixReturnBars, v.AutoMixReturnBars) {
		text += "auto_mix_return_bars=" + v.AutoMixReturnBars + "\n"
	}
	if v.AutoMixStyle != "fade" && slices.Contains(uiAutoMixStyles, v.AutoMixStyle) {
		text += "auto_mix_style=" + v.AutoMixStyle + "\n"
	}
	if v.AutoMixRange != "deck" && slices.Contains(uiAutoMixRanges, v.AutoMixRange) {
		text += "auto_mix_range=" + v.AutoMixRange + "\n"
	}
	return text
}

// loadAutoMix takes one line of settings.conf; anything that is not written like that changes nothing.
func (v *uiSettings) loadAutoMix(key, val string) {
	switch {
	case key == "auto_mix_bars":
		if slices.Contains(uiAutoMixBars, val) {
			v.AutoMixBars = val
		}
	case key == "auto_mix_return_bars":
		if slices.Contains(uiAutoMixReturnBars, val) {
			v.AutoMixReturnBars = val
		}
	case key == "auto_mix_style":
		if slices.Contains(uiAutoMixStyles, val) {
			v.AutoMixStyle = val
		}
	case key == "auto_mix_range":
		if slices.Contains(uiAutoMixRanges, val) {
			v.AutoMixRange = val
		}
	case val != "0" && val != "1":
	case key == "auto_mix":
		v.AutoMix = val == "1"
	case key == "auto_mix_sync":
		v.AutoMixSync = val == "1"
	case key == "auto_mix_return":
		v.AutoMixReturn = val == "1"
	}
}

// updateAutoMix takes its keys of a settings request; nothing is changed when one of them is not valid.
func (v *uiSettings) updateAutoMix(q url.Values) error {
	next := *v
	for key, on := range map[string]*bool{"autoMix": &next.AutoMix, "autoMixSync": &next.AutoMixSync, "autoMixReturn": &next.AutoMixReturn} {
		if q.Has(key) {
			if val := q.Get(key); val != "0" && val != "1" {
				return errors.New("invalid setting")
			}
			*on = q.Get(key) == "1"
		}
	}
	if q.Has("autoMixBars") {
		if next.AutoMixBars = q.Get("autoMixBars"); !slices.Contains(uiAutoMixBars, next.AutoMixBars) {
			return errors.New("invalid setting")
		}
	}
	if q.Has("autoMixReturnBars") {
		if next.AutoMixReturnBars = q.Get("autoMixReturnBars"); !slices.Contains(uiAutoMixReturnBars, next.AutoMixReturnBars) {
			return errors.New("invalid setting")
		}
	}
	if q.Has("autoMixRange") {
		if next.AutoMixRange = q.Get("autoMixRange"); !slices.Contains(uiAutoMixRanges, next.AutoMixRange) {
			return errors.New("invalid setting")
		}
	}
	if q.Has("autoMixStyle") {
		if next.AutoMixStyle = q.Get("autoMixStyle"); !slices.Contains(uiAutoMixStyles, next.AutoMixStyle) {
			return errors.New("invalid setting")
		}
	}
	*v = next
	return nil
}

// ---- where a song goes out and comes in ----

const (
	autoMixTailMS   = 400.0 // before the end of the file the old deck has to be stopped, or Engine's Continue starts the next song there
	autoMixQuiet    = 0.05  // of the song's loud parts, -26 dB: below this the song is over
	autoMixSteady   = 0.015 // beats of one transition may differ by this from their mean, else the grid is not one to mix by
	autoMixUsualBPM = 120.0 // for the length of a fade when nobody knows the tempo
	autoMixBassFrom = 0.35  // EQ style: a beat has bass when its low band reaches this much of the song's strong ones
	autoMixOnBeat   = 40.0  // ms: a place the DJ has left this little behind a beat is on it
)

type autoMixSong struct {
	lengthMS float64
	firstMS  float64 // where the sound begins
	lastMS   float64 // and where it ends
	beats    []enginedb.DisplayBeat
	bpm      float64 // the library's, for a song without a usable grid; 0: unknown
	cueMS    float64 // the Cue the DJ has set; below 0: none
	low      []byte  // the low band of the overview,
	binMS    float64 // so long each of its values
}

type autoMixPlan struct {
	Known    bool    `json:"known"` // the song is in the library and has a waveform
	LengthMS float64 `json:"lengthMs"`
	FromMS   float64 `json:"fromMs"` // going out: the transition begins here,
	ToMS     float64 `json:"toMs"`   // and ends here
	Beat     bool    `json:"beat"`   // both lie on bars of a steady grid
	BPM      float64 `json:"bpm"`
	InMS     float64 `json:"inMs"` // coming in
	InBeat   bool    `json:"inBeat"`
	InBPM    float64 `json:"inBpm"`
	Cue      bool    `json:"cue"` // InMS is the DJ's own Cue
	// EQ style, on steady grids only: the beat in the middle of the transition in the song that goes, how long a beat of it is and of the one that
	// comes, and how many beats after the middle the new song has its bass (the old one's stays until then).
	MidMS    float64 `json:"midMs,omitempty"`
	BeatMS   float64 `json:"beatMs,omitempty"`
	InBeatMS float64 `json:"inBeatMs,omitempty"`
	BassLate int     `json:"bassLate,omitempty"`
}

// autoMixSound finds where the sound of an overview begins and ends, in milliseconds.
func autoMixSound(w enginedb.DisplayWave, rate, lengthMS float64) (first, last float64, ok bool) {
	n := len(w.Bands) / 3
	if n < 16 || rate <= 0 || w.SamplesPerBin <= 0 {
		return 0, 0, false
	}
	level := make([]byte, n)
	for i := range level {
		level[i] = max(w.Bands[3*i], w.Bands[3*i+1], w.Bands[3*i+2])
	}
	sorted := slices.Clone(level)
	slices.Sort(sorted)
	loud := float64(sorted[n*9/10])
	if loud < 8 {
		return 0, 0, false
	}
	heard := func(b byte) bool { return float64(b) >= max(2, loud*autoMixQuiet) }
	from, to := slices.IndexFunc(level, heard), n-1
	for to > from && !heard(level[to]) {
		to--
	}
	bin := w.SamplesPerBin * 1000 / rate
	return min(float64(from)*bin, lengthMS), min(float64(to+1)*bin, lengthMS), true
}

// hasBass: has the bar that begins with this beat bass in two of its four beats or more?
func (s autoMixSong) hasBass(beat int, strong float64) bool {
	with := 0
	for k := beat; k < beat+4 && k+1 < len(s.beats); k++ {
		from, to := max(0, int(s.beats[k].MS/s.binMS)), min(len(s.low)-1, int(s.beats[k+1].MS/s.binMS))
		for i := from; i <= to; i++ {
			if float64(s.low[i]) >= strong*autoMixBassFrom {
				with++
				break
			}
		}
	}
	return with >= 2
}

// bassLate is for a new song that comes in at beat at, over so many bars: the basses change hands on the bar line in the middle, or, when the new one
// has none yet in the bar after it (an intro of hi-hats), on the first bar line from which it has, at the latest after three quarters of the length.
// In beats after the middle: 0 to bars.
func (s autoMixSong) bassLate(at, bars int) int {
	if len(s.low) == 0 || s.binMS <= 0 {
		return 0
	}
	sorted := slices.Clone(s.low)
	slices.Sort(sorted)
	strong := float64(sorted[len(sorted)*19/20]) // its strong bass: the level that a twentieth of the song reaches
	if strong < 8 {
		return 0 // no bass anywhere: nothing to wait for
	}
	for late := 0; late < bars; late += 4 {
		if s.hasBass(at+2*bars+late, strong) {
			return late
		}
	}
	return bars
}

// autoMixTempo is the mean tempo of the beats from a to b, and whether they are steady.
func autoMixTempo(beats []enginedb.DisplayBeat, a, b int) (bpm float64, steady bool) {
	if a < 0 || b >= len(beats) || b-a < 4 {
		return 0, false
	}
	mean := (beats[b].MS - beats[a].MS) / float64(b-a)
	if mean < 60000/400.0 || mean > 60000/30.0 {
		return 0, false
	}
	for i := a; i < b; i++ {
		if beats[i+1].Number != beats[i].Number+1 || math.Abs(beats[i+1].MS-beats[i].MS-mean) > mean*autoMixSteady {
			return 60000 / mean, false
		}
	}
	return 60000 / mean, true
}

func autoMixDownbeat(b enginedb.DisplayBeat) bool { return b.Number%4 == 0 }

// plan works out both places for a transition of so many bars.
func (s autoMixSong) plan(bars int) autoMixPlan { return s.planFrom(bars, -1) }

// planFrom is plan for a song that the DJ has left at a place of their own, in ms (below 0: none): it comes in from there, with the first beat of
// its grid at that place or behind it.
func (s autoMixSong) planFrom(bars int, place float64) autoMixPlan {
	p := autoMixPlan{Known: true, LengthMS: s.lengthMS}
	end := max(0, min(s.lastMS, s.lengthMS-autoMixTailMS))
	first := min(s.firstMS, end)
	bpm := s.bpm
	if bpm < 30 || bpm > 400 {
		bpm = autoMixUsualBPM
	}
	third := (end - first) / 3 // a song has to be heard alone, too

	// Going out: from the last bar that is still sound, so many bars back.
	last := -1
	for i, b := range s.beats {
		if autoMixDownbeat(b) && b.MS <= end+60 && b.MS <= s.lengthMS-autoMixTailMS {
			last = i
		}
	}
	if last >= bars*4 {
		from := last - bars*4
		got, steady := autoMixTempo(s.beats, from, last)
		length := s.beats[last].MS - s.beats[from].MS
		if got > 0 {
			bpm = got
		}
		if steady && end-s.beats[last].MS < 4.5*60000/got && length <= third && autoMixDownbeat(s.beats[from]) {
			p.Beat, p.FromMS, p.ToMS = true, s.beats[from].MS, s.beats[last].MS
			p.MidMS, p.BeatMS = s.beats[from+2*bars].MS, length/float64(bars*4)
		}
	}
	p.BPM = bpm
	if !p.Beat {
		p.ToMS = end
		p.FromMS = end - min(float64(bars*4)*60000/bpm, third)
	}

	// Coming in: at the DJ's place, else at their Cue, else at the first bar with sound.
	p.InMS = first
	if place >= 0 {
		p.InMS = min(place, s.lengthMS)
	} else if s.cueMS >= 0 && s.cueMS < p.FromMS-2*(p.ToMS-p.FromMS) {
		p.InMS, p.Cue = s.cueMS, true
	}
	at, near := -1, math.Inf(1)
	if place >= 0 { // any beat of the bar: it is the one the DJ has chosen
		at = slices.IndexFunc(s.beats, func(b enginedb.DisplayBeat) bool { return b.MS >= place-autoMixOnBeat })
	}
	for i, b := range s.beats {
		if place >= 0 || !autoMixDownbeat(b) {
			continue
		}
		if off := b.MS - p.InMS; p.Cue && math.Abs(off) < near && off < 60000/bpm/2 || !p.Cue && off >= -1 && math.IsInf(near, 1) {
			at, near = i, math.Abs(off)
		}
	}
	if at < 0 && p.Cue { // a Cue before the first bar
		at = slices.IndexFunc(s.beats, autoMixDownbeat)
	}
	if at >= 0 {
		var steady bool
		if p.InBPM, steady = autoMixTempo(s.beats, at, min(at+bars*4, len(s.beats)-1)); steady && (place >= 0 || s.beats[at].MS < p.FromMS) {
			p.InBeat = true
			p.InMS = s.beats[at].MS
			p.InBeatMS, p.BassLate = 60000/p.InBPM, s.bassLate(at, bars)
		}
	}
	return p
}

// autoMixRow reads what the plan needs of one row of a library.
func autoMixRow(ctx context.Context, db *sql.DB, id int64) (s autoMixSong, ok bool) {
	var track, overview, beats, cues []byte
	if db.QueryRowContext(ctx, `SELECT COALESCE(t.bpmAnalyzed,t.bpm,0), substr(p.trackData,1,4097), substr(p.overviewWaveFormData,1,8388609), substr(p.beatData,1,8388609), substr(p.quickCues,1,65537)
		FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, id).Scan(&s.bpm, &track, &overview, &beats, &cues) != nil {
		return s, false
	}
	perf, err := enginedb.ParseDisplayPerformance(track, overview, beats, nil, nil)
	if err != nil { // a grid nobody can read: the waveform is still good for a plain fade
		if perf, err = enginedb.ParseDisplayPerformance(track, overview, nil, nil, nil); err != nil {
			return s, false
		}
	}
	s.lengthMS, s.beats, s.cueMS = perf.DurationMS, perf.Beats, -1
	if s.firstMS, s.lastMS, ok = autoMixSound(perf.Overview, perf.SampleRate, perf.DurationMS); !ok {
		return s, false
	}
	s.low, s.binMS = make([]byte, len(perf.Overview.Bands)/3), perf.Overview.SamplesPerBin*1000/perf.SampleRate
	for i := range s.low {
		s.low[i] = perf.Overview.Bands[3*i]
	}
	if c, err := enginedb.ParseDeckCuesAndLoops(track, cues, nil, 0); err == nil && c.MainCueAdjusted && c.MainCue >= 0 && c.SampleRate > 0 {
		s.cueMS = c.MainCue * 1000 / c.SampleRate
	}
	return s, true
}

// autoMixFind is the song a deck holds, by the names the screen has for it (as Track Gain gets them).
func (s *Server) autoMixFind(ctx context.Context, q url.Values) (autoMixSong, bool) {
	libs := streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot)
	key := trackGainKey{uuid: q.Get("databaseUuid")}
	key.id, _ = strconv.ParseInt(q.Get("trackId"), 10, 64)
	uri := q.Get("uri")
	if key.uuid == "" || key.id <= 0 {
		if strings.HasPrefix(uri, "streaming://") {
			// Engine keeps a streamed song in stm.db, or in the library of the drive that is selected.
			for _, lib := range append([]string{filepath.Join(filepath.Dir(libs[0]), "stm.db")}, libs...) {
				if song, ok := autoMixStreamed(ctx, lib, uri); ok {
					return song, true
				}
			}
			return autoMixSong{}, false
		}
		found, _ := s.trackGainByPath(ctx, q.Get("net"), uri, q.Get("tid"))
		key = found.key
	}
	if key.uuid == "" || key.id <= 0 {
		return autoMixSong{}, false
	}
	db, _ := trackGainLibraryFor(ctx, libs, key.uuid)
	if db == nil {
		return autoMixSong{}, false
	}
	defer db.Close()
	return autoMixRow(ctx, db, key.id)
}

func autoMixStreamed(ctx context.Context, lib, uri string) (autoMixSong, bool) {
	if st, err := os.Stat(lib); err != nil || !st.Mode().IsRegular() {
		return autoMixSong{}, false
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: lib}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(200)")
	if err != nil {
		return autoMixSong{}, false
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var id int64
	if db.QueryRowContext(ctx, "SELECT id FROM Track WHERE uri=? LIMIT 1", uri).Scan(&id) != nil {
		return autoMixSong{}, false
	}
	return autoMixRow(ctx, db, id)
}

// autoMixSongGet: GET /v1/enginex/automix/song?bars=4&databaseUuid=U&trackId=T, or net=, uri= and tid=; &at= the place in ms from which the DJ's own
// song comes in. A song that is not known is no error.
func (s *Server) autoMixSongGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !slices.Contains(uiAutoMixBars, q.Get("bars")) || len(q.Get("net")) > trackGainRawMax || len(q.Get("uri")) > trackGainRawMax || len(q.Get("tid")) > 64 {
		fail(w, http.StatusBadRequest, errors.New("invalid request"))
		return
	}
	bars, _ := strconv.Atoi(q.Get("bars"))
	place := -1.0
	if q.Has("at") {
		v, err := strconv.ParseFloat(q.Get("at"), 64)
		if err != nil || !(v >= 0 && v < 1e9) {
			fail(w, http.StatusBadRequest, errors.New("invalid request"))
			return
		}
		place = v
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	song, ok := s.autoMixFind(ctx, q)
	if !ok {
		respond(w, autoMixPlan{})
		return
	}
	respond(w, song.planFrom(bars, place))
}

// ---- the way to the hook ----

// autoMixFeedPath holds four wants of 32 bytes (u32 seq, serial, kind, ms, keep_ms, apart; u64 posted_ns), behind them four answers of the hook of
// 16 bytes (u32 serial, kind; f32 gain; u32 blocks) and behind those what the EQ style adds to a want, 16 bytes each (u32 serial, rate, swap, 0),
// little-endian: struct sc_am_feed in tools/ui-mod/auto_mix.h.
var autoMixFeedPath = "/run/enginex/auto-mix"

const (
	autoMixWantSize = 32
	autoMixToldSize = 16
	autoMixEqSize   = 16
	autoMixEqAt     = 4 * (autoMixWantSize + autoMixToldSize)
	autoMixFeedSize = autoMixEqAt + 4*autoMixEqSize
	autoMixLongest  = 180000 // SC_AM_LONGEST_MS
)

var autoMixKinds = []string{"free", "silent", "in", "out"} // SC_AM_FREE ...

var autoMixFeed struct {
	sync.Mutex
	f    *os.File
	path string
}

// autoMixAnswerWait: the hook answers with the next output block, some 10 ms at the most.
const autoMixAnswerWait = 150 * time.Millisecond

type autoMixWant struct {
	deck     int
	kind     uint32
	ms, keep uint32
	apart    uint32 // 1: the two songs are not on the same beat (equal power then)
	swap     uint32 // EQ style: the frame of this deck's song at which the basses have changed hands,
	rate     uint32 // and the frames a second of that song; 0: the plain fade
	light    uint32 // 1: "EQ Light", the plain fade with the low shelf alone
}

// parseAutoMixWants reads d1=in:7500:0&d2=out:7500:4000, in the order of the decks, and apart=1 for two songs that are not on the same beat. An "in"
// or an "out" of the EQ style has two more numbers, the frame at which the basses change hands and the song's frames a second: d1=in:7500:0:352800:44100,
// and of "EQ Light" a 1 behind them.
func parseAutoMixWants(q url.Values) ([]autoMixWant, error) {
	var wants []autoMixWant
	var apart uint32
	switch q.Get("apart") {
	case "", "0":
	case "1":
		apart = 1
	default:
		return nil, errors.New("invalid curve")
	}
	for deck := 1; deck <= 4; deck++ {
		v := q.Get("d" + strconv.Itoa(deck))
		if v == "" {
			continue
		}
		part := strings.Split(v, ":")
		w := autoMixWant{deck: deck, apart: apart}
		kind := slices.Index(autoMixKinds, part[0])
		if kind < 0 || len(part) > 6 || len(part) == 4 || len(part) == 6 && part[5] != "1" {
			return nil, errors.New("invalid deck")
		}
		w.kind = uint32(kind)
		for i, to := range []*uint32{&w.ms, &w.keep} {
			if len(part) > i+1 {
				n, err := strconv.ParseUint(part[i+1], 10, 32)
				if err != nil || n > autoMixLongest {
					return nil, errors.New("invalid time")
				}
				*to = uint32(n)
			}
		}
		if len(part) >= 5 {
			swap, err1 := strconv.ParseUint(part[3], 10, 32)
			rate, err2 := strconv.ParseUint(part[4], 10, 32)
			if err1 != nil || err2 != nil || rate < 8000 || rate > 192000 || (autoMixKinds[kind] != "in" && autoMixKinds[kind] != "out") {
				return nil, errors.New("invalid place")
			}
			w.swap, w.rate = uint32(swap), uint32(rate)
			if len(part) == 6 {
				w.light = 1
			}
		}
		wants = append(wants, w)
	}
	if len(wants) == 0 {
		return nil, errors.New("no deck")
	}
	return wants, nil
}

func autoMixFeedOpenLocked() (*os.File, error) {
	st := &autoMixFeed
	if st.f != nil && st.path == autoMixFeedPath {
		return st.f, nil
	}
	if st.f != nil {
		st.f.Close()
		st.f = nil
	}
	if err := os.MkdirAll(filepath.Dir(autoMixFeedPath), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(autoMixFeedPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	// A running Engine has the file mapped: it is never made smaller, and never made anew.
	if fi, err := f.Stat(); err != nil || fi.Size() < autoMixFeedSize {
		if err := f.Truncate(autoMixFeedSize); err != nil {
			f.Close()
			return nil, err
		}
	}
	st.f, st.path = f, autoMixFeedPath
	return f, nil
}

// autoMixPostLocked writes the wants and returns the serial of each. The numbers go on from what the file says, also after a restart of this service.
func autoMixPostLocked(f *os.File, wants []autoMixWant) (map[int]uint32, error) {
	serials := map[int]uint32{}
	for _, w := range wants {
		off := int64(w.deck-1) * autoMixWantSize
		var b [autoMixWantSize]byte
		if _, err := f.ReadAt(b[:], off); err != nil {
			return nil, err
		}
		seq, serial := binary.LittleEndian.Uint32(b[:]), binary.LittleEndian.Uint32(b[4:])+1
		if serial == 0 {
			serial = 1
		}
		binary.LittleEndian.PutUint32(b[:], seq|1)
		if _, err := f.WriteAt(b[:4], off); err != nil {
			return nil, err
		}
		binary.LittleEndian.PutUint32(b[4:], serial)
		binary.LittleEndian.PutUint32(b[8:], w.kind)
		binary.LittleEndian.PutUint32(b[12:], w.ms)
		binary.LittleEndian.PutUint32(b[16:], w.keep)
		binary.LittleEndian.PutUint32(b[20:], w.apart)
		binary.LittleEndian.PutUint64(b[24:], trackGainMonoNS())
		if _, err := f.WriteAt(b[4:], off+4); err != nil {
			return nil, err
		}
		var eq [autoMixEqSize]byte // under the same odd seq: the hook takes both or neither
		binary.LittleEndian.PutUint32(eq[0:], serial)
		binary.LittleEndian.PutUint32(eq[4:], w.rate)
		binary.LittleEndian.PutUint32(eq[8:], w.swap)
		binary.LittleEndian.PutUint32(eq[12:], w.light)
		if _, err := f.WriteAt(eq[:], autoMixEqAt+int64(w.deck-1)*autoMixEqSize); err != nil {
			return nil, err
		}
		next := (seq | 1) + 1
		if next == 0 {
			next = 2
		}
		binary.LittleEndian.PutUint32(b[:], next)
		if _, err := f.WriteAt(b[:4], off); err != nil {
			return nil, err
		}
		serials[w.deck] = serial
	}
	return serials, nil
}

// autoMixTaken waits until the hook has taken every one of them.
func autoMixTaken(ctx context.Context, f *os.File, serials map[int]uint32) bool {
	for end := time.Now().Add(autoMixAnswerWait); ; {
		all := true
		for deck, serial := range serials {
			var b [4]byte
			if _, err := f.ReadAt(b[:], 4*autoMixWantSize+int64(deck-1)*autoMixToldSize); err != nil || binary.LittleEndian.Uint32(b[:]) != serial {
				all = false
			}
		}
		if all || !time.Now().Before(end) || ctx.Err() != nil {
			return all
		}
		time.Sleep(3 * time.Millisecond)
	}
}

// autoMixFadePost: POST /v1/enginex/automix/fade?d1=out:7500:4000&d2=in:7500. taken: the hook has answered. The screen starts no deck without it.
func (s *Server) autoMixFadePost(w http.ResponseWriter, r *http.Request) {
	wants, err := parseAutoMixWants(r.URL.Query())
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	autoMixFeed.Lock()
	defer autoMixFeed.Unlock()
	f, err := autoMixFeedOpenLocked()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	serials, err := autoMixPostLocked(f, wants)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	taken := autoMixTaken(r.Context(), f, serials)
	if line := autoMixLine(r.URL.Query(), wants, taken); line != "" {
		log.Print("stream-sync: " + line)
	}
	respond(w, map[string]bool{"taken": taken})
}

// autoMixApart is what can stand against a transition on the beat, by the word of the screen (scAmUnfit in tools/ui-mod/auto_mix.qml).
var autoMixApart = map[string]string{
	"off":         "Auto Mix in Time is off",
	"late":        "too near the end of the song",
	"old-unknown": "the song that ends is not analysed",
	"old-grid":    "no steady beat grid at the end of the song that ends",
	"new-unknown": "the song that comes in is not analysed",
	"new-grid":    "no steady beat grid at the start of the song that comes in",
	"range":       "the tempos are further apart than the pitch range",
	"led":         "another player leads",
	"not-taken":   "the deck did not take SYNC",
}

// autoMixLine is one line for the log for every transition: on the beat, or why not (#590). "" for anything that is no transition.
func autoMixLine(q url.Values, wants []autoMixWant, taken bool) string {
	var out, in autoMixWant
	for _, w := range wants {
		switch autoMixKinds[w.kind] {
		case "out":
			out = w
		case "in":
			in = w
		}
	}
	if out.deck == 0 || in.deck == 0 {
		return ""
	}
	how := "on the beat"
	if in.rate != 0 && out.rate != 0 {
		how += ", EQ"
		if in.light != 0 {
			how += " Light"
		}
	}
	if in.apart != 0 {
		if how = autoMixApart[q.Get("why")]; how == "" {
			how = "no reason given"
		}
		how = "not on the beat: " + how
	}
	if a, b, ok := strings.Cut(q.Get("bpm"), ":"); ok {
		was, err1 := strconv.ParseFloat(a, 64)
		next, err2 := strconv.ParseFloat(b, 64)
		if err1 == nil && err2 == nil && was >= 0 && was < 1000 && next >= 0 && next < 1000 {
			how = fmt.Sprintf("%.1f to %.1f BPM, %s", was, next, how)
		}
	}
	if !taken {
		how += "; the sound output does not answer"
	}
	return fmt.Sprintf("Auto Mix: deck %d to deck %d in %.1f s, %s", out.deck, in.deck, float64(in.ms)/1000, how)
}
