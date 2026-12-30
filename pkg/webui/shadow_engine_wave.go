package webui

// Engine's own large waveform for the players that show this one's decks. The hook leaves the finished blocks of each load in
// engineWaveDir (tools/ui-mod/wave_share.h): two or three seconds after a load, where our own reading of the file
// (shadow_source.go) takes many times that and draws another picture. That one stays for an Engine that shares none.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

var engineWaveDir = "/run/enginex/waves" // SC_WS_DIR

const (
	engineWaveMagic   = "EXWAVE1\x00"
	engineWaveHead    = 60
	engineWaveEntries = 160000 // SC_WS_ENTRIES
	copyWaveStep      = 2      // the most blocks to an entry the hook takes for a copy (sc_ws_entries)
	engineWaveShared  = "no waveforms shared"
	engineWavePath    = 4096
	engineWaveGrace   = 3 * time.Second         // Engine begins with the waveform as soon as it opens the song
	engineWaveHold    = 1500 * time.Millisecond // a receiver's request waits this long for a waveform Engine is at
	engineWaveLook    = 40 * time.Millisecond
	engineWaveFine    = 200 // more blocks a second than this: the RGB style's
)

// engineWave is that waveform as a receiver gets it. Bands and Colors: low, mid, high of each entry, the heights and how strong each colour
// is. RGB: made for that style, whose heights say how loud a band is; else they say how loud it is beside the band's Peaks.
type engineWave struct {
	Bands         []byte     `json:"bands"`
	Colors        []byte     `json:"colors"`
	SamplesPerBin float64    `json:"samplesPerBin"`
	RGB           bool       `json:"rgb,omitempty"`
	Peaks         [3]float64 `json:"peaks"`
	Start         float64    `json:"start,omitempty"` // the sample of the song at which the first entry begins

	id string // of this picture at a receiver, setID
}

// setID names the picture by what is on it. A song's display data comes under another key once its analysis is done, or for the copy that is
// being made; its pictures keep their addresses, and the screen does not load them again.
func (w *engineWave) setID() {
	h := fnv.New64a()
	h.Write(w.Bands)
	h.Write(w.Colors)
	w.id = strconv.FormatUint(h.Sum64(), 16)
}

func (w *engineWave) size() int {
	if w == nil {
		return 0
	}
	return cap(w.Bands) + cap(w.Colors)
}

// valid: what a file or another player says can be drawn for a track of durationMS at rate.
func (w *engineWave) valid(rate, durationMS float64) bool {
	n := len(w.Bands) / 3
	if math.IsNaN(w.Start) || math.Abs(w.Start) > 16384 {
		return false
	}
	if n < 2 || n > shadowWaveBins || len(w.Bands) != 3*n || len(w.Colors) != 3*n || !(w.SamplesPerBin >= 16) || !(w.SamplesPerBin < 1e9) {
		return false
	}
	for _, p := range w.Peaks {
		if !(p >= 0 && p <= 1e3) {
			return false
		}
	}
	// The last entry may be a part of one. Engine counts the samples it decodes, the library those of the file's header.
	span := float64(n) * w.SamplesPerBin / rate * 1000
	return math.Abs(span-durationMS) <= 100+w.SamplesPerBin/rate*1000
}

// engineWaveFile is a .wave of the hook: the song it is of, and its waveform (read only when the song is right).
type engineWaveFile struct {
	path        string
	size, mtime int64
	head        [6]int32
	peaks       [3]float32
}

func readEngineWaveHead(r io.Reader) (*engineWaveFile, bool) {
	var b [engineWaveHead]byte
	if _, err := io.ReadFull(r, b[:]); err != nil || string(b[:8]) != engineWaveMagic {
		return nil, false
	}
	f := &engineWaveFile{size: int64(binary.LittleEndian.Uint64(b[32:])), mtime: int64(binary.LittleEndian.Uint64(b[40:]))}
	for i := range f.head {
		f.head[i] = int32(binary.LittleEndian.Uint32(b[8+4*i:]))
	}
	for i := range f.peaks {
		f.peaks[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[48+4*i:]))
	}
	frames, blocks, step, entries, name := f.head[0], f.head[1], f.head[2], f.head[3], f.head[4]
	if frames < 16 || frames > 8192 || blocks < 1 || step < 1 || entries < 1 || entries > engineWaveEntries || (int64(blocks)+int64(step)-1)/int64(step) != int64(entries) || name < 0 || name > engineWavePath {
		return nil, false
	}
	p := make([]byte, name)
	if _, err := io.ReadFull(r, p); err != nil {
		return nil, false
	}
	f.path = string(p)
	return f, true
}

// wave reads the entries behind the head, for a song of rate samples a second.
func (f *engineWaveFile) wave(r io.Reader, rate float64) *engineWave {
	entries := int(f.head[3])
	b, err := io.ReadAll(io.LimitReader(r, int64(6*entries)+1))
	if err != nil || len(b) != 6*entries || rate < 8000 {
		return nil
	}
	w := &engineWave{Bands: make([]byte, 0, 3*entries), Colors: make([]byte, 0, 3*entries), SamplesPerBin: float64(f.head[0]) * float64(f.head[2]),
		RGB: rate/float64(f.head[0]) > engineWaveFine}
	for i := range f.peaks {
		w.Peaks[i] = float64(f.peaks[i])
	}
	for ; len(b) > 0; b = b[6:] {
		w.Bands, w.Colors = append(w.Bands, b[:3]...), append(w.Colors, b[3:6]...)
	}
	// As many as a receiver draws; the RGB style's 315 a second are three to a dot of the screen.
	every := (entries + shadowWaveBins - 1) / shadowWaveBins
	if rate/w.SamplesPerBin > engineWaveFine {
		every = max(2, every)
	}
	w.merge(every)
	return w
}

// merge makes one entry of every n: their mean, as Engine's view shows blocks that share a dot.
func (w *engineWave) merge(every int) {
	if every < 2 {
		return
	}
	for _, b := range []*[]byte{&w.Bands, &w.Colors} {
		in := *b
		n := len(in) / 3
		out := make([]byte, 0, 3*((n+every-1)/every))
		for i := 0; i < n; i += every {
			end := min(n, i+every)
			for c := range 3 {
				sum := 0
				for k := i; k < end; k++ {
					sum += int(in[3*k+c])
				}
				out = append(out, byte((sum+(end-i)/2)/(end-i)))
			}
		}
		*b = out
	}
	w.SamplesPerBin *= float64(every)
}

// engineWaveStart is where Engine's timeline of the file begins. In an AAC file that is before the music, by the priming its edit list names
// (analyzer.ProbeTimeline): Engine counts its blocks, its grid and its line from there. 0 for every other file, and without one here.
func engineWaveStart(file string) float64 {
	if file == "" {
		return 0
	}
	if info, err := analyzer.ProbeTimeline(file); err == nil && info.Codec == "aac" && info.Exact {
		return float64(info.FFmpegToEngineSamples)
	}
	return 0
}

type engineWaveState int

const (
	engineWaveNone   engineWaveState = iota // Engine shares none of this song: read the file ourselves
	engineWaveSoon                          // Engine shares its waveforms and has said nothing of this song yet
	engineWaveAtWork                        // its job is at it
	engineWaveThere
)

// lookEngineWave says what Engine has of deck d's song. rate: the song's.
func lookEngineWave(d deckState, rate float64) (w *engineWave, state engineWaveState) {
	_, state = findEngineWave(d, func(f *engineWaveFile, r io.Reader) bool {
		if w = f.wave(r, rate); w != nil {
			w.Start = engineWaveStart(d.Path)
		}
		return w != nil
	})
	return w, state
}

// findEngineWave looks for the song's file and gives it to take, which says whether it is good.
func findEngineWave(d deckState, take func(*engineWaveFile, io.Reader) bool) (file string, state engineWaveState) {
	list, err := os.ReadDir(engineWaveDir)
	if err != nil {
		return "", engineWaveNone
	}
	state = engineWaveNone
	song := engineSongOf(d)
	for _, e := range list {
		name := filepath.Join(engineWaveDir, e.Name())
		switch filepath.Ext(name) {
		case "":
			if b, err := os.ReadFile(name); e.Name() == "engine" && err == nil && state == engineWaveNone {
				if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); pid > 0 && engineAlive(pid) {
					state = engineWaveSoon
				}
			}
		case ".job":
			b, err := os.ReadFile(name)
			if err != nil {
				continue // it has just ended: its file is beside it, or it has none
			}
			who, path, _ := strings.Cut(string(b), "\n")
			if pid, _ := strconv.Atoi(who); pid > 0 && song.is(path) && engineAlive(pid) {
				state = engineWaveAtWork
			}
		}
	}
	if state == engineWaveAtWork && song.info == nil {
		return "", state // no file here to tell this load's picture from that of an older song of the same name
	}
	// The files last: a job ends with its file first and its marker after it.
	list, _ = os.ReadDir(engineWaveDir)
	for _, e := range list {
		if filepath.Ext(e.Name()) != ".wave" {
			continue
		}
		name := filepath.Join(engineWaveDir, e.Name())
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		r := bufio.NewReader(f)
		h, ok := readEngineWaveHead(r)
		ok = ok && song.is(h.path) && song.same(h.size, h.mtime) && take(h, r)
		f.Close()
		if ok {
			return name, engineWaveThere
		}
	}
	return "", state
}

// engineSharesWaves: this player's Engine leaves its finished waveforms in engineWaveDir, and its hook takes another's for a copy.
func engineSharesWaves() bool {
	b, err := os.ReadFile(filepath.Join(engineWaveDir, "engine"))
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return err == nil && pid > 0 && engineAlive(pid)
}

// engineSong is a deck's song by the names Engine may open it with: its file here, or its place on another player's drive.
type engineSong struct {
	names []string
	info  os.FileInfo // of the file here
}

func engineSongOf(d deckState) (s engineSong) {
	for _, n := range []string{d.Path, d.rawNet, d.Net} {
		if n != "" {
			s.names = append(s.names, n)
		}
	}
	if d.Path != "" {
		s.info, _ = os.Stat(d.Path)
	}
	return s
}

func (s engineSong) is(path string) bool {
	for _, n := range s.names {
		if n == path {
			return true
		}
	}
	if s.info == nil || !strings.HasPrefix(path, "/") {
		return false
	}
	st, err := os.Stat(path) // the same file by another name (a link, a mount in two places)
	return err == nil && os.SameFile(st, s.info)
}

// same: the audio is still the one Engine drew. Without a file here there is only the name to go by.
func (s engineSong) same(size, mtime int64) bool {
	return s.info == nil || size == 0 && mtime == 0 || s.info.Size() == size && s.info.ModTime().UnixNano() == mtime
}

// sourceDisplayEngine is this player's display data for a receiver that draws Engine's own waveform: with it once Engine has it, "still coming"
// while Engine is at it (hold: the answer waits a moment for it), and our own reading of the file when nothing comes.
func (s *Server) sourceDisplayEngine(ctx context.Context, d deckState, key, gridGen string, hold bool) (*shadowDisplayAsset, error) {
	read, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	a, err := s.sourceDisplayAssetDecode(read, d, key, gridGen, true, false)
	if err != nil {
		return nil, err
	}
	for until := time.Now().Add(engineWaveHold); ; {
		w, state := lookEngineWave(d, a.SampleRate)
		if w != nil && !w.valid(a.SampleRate, a.DurationMS) {
			w, state = nil, engineWaveNone // not this audio's: another length
		}
		w, state = s.shadow.sourceDisplay.engineSaid(stableTrackKey(key), a, w, state, d.loadedAt)
		if state == engineWaveNone {
			now, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
			defer cancel()
			return s.sourceDisplayAssetDecode(now, d, key, gridGen, true, true)
		}
		out := *a
		out.Waveform, out.Part, out.Detail, out.DetailProgress = nil, nil, false, 0
		out.Engine, out.DetailSource, out.DetailPending = w, "engine", w == nil
		if w != nil || !hold || time.Now().After(until) || !s.shadowSourceLoaded(key) {
			return &out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.closed:
			return nil, context.Canceled
		case <-time.After(engineWaveLook):
		}
	}
}

// engineSaid takes what lookEngineWave found for the song key into its entry, and says what a receiver is to be told: the waveform (also when
// its file has made room for newer songs), that it is coming, or that none comes. a: the song as it is known now, whose analysis may have
// another length than the deck said before. loadedAt: the song's load, if known.
func (c *shadowSourceCache) engineSaid(key string, a *shadowDisplayAsset, w *engineWave, state engineWaveState, loadedAt time.Time) (*engineWave, engineWaveState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil { // no room for it
		if state == engineWaveSoon {
			state = engineWaveNone
		}
		return w, state
	}
	switch {
	case w != nil:
		e.engine = w
	case e.engine != nil && e.engine.valid(a.SampleRate, a.DurationMS):
		w, state = e.engine, engineWaveThere
	case state == engineWaveAtWork:
		e.engineAt = time.Now()
	case state == engineWaveSoon:
		since := e.engineAt // a job was broken off: the next one has as long
		if since.IsZero() {
			since = loadedAt
		}
		if since.IsZero() {
			since = e.since
		}
		if time.Since(since) > engineWaveGrace {
			state = engineWaveNone
		}
	}
	if state >= engineWaveAtWork && !e.plain { // our own reading, begun when nothing seemed to come, is not wanted any more
		if e.queued {
			e.queued, e.idle = false, true
		}
		e.stop.Store(e.working)
	}
	return w, state
}

// playerWave asks the player that has the song on a deck for Engine's waveform, where the song's display data comes from somewhere else: the
// drive it is on is in this unit or in a third one, whose Engine never opened it. pending: that Engine is at it.
func (s *Server) playerWave(p peerDeck, port int, hold bool) (w *engineWave, pending bool) {
	wait := 700 * time.Millisecond // a player that does not answer must not keep the lane from the drive's owner
	if hold {                      // it has said before that its Engine is at it
		wait += engineWaveHold
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait+2*time.Second)
	defer cancel()
	u := fmt.Sprintf("http://%s/peer/decks/%d/wave?net=%s", net.JoinHostPort(p.ip, strconv.Itoa(port)), p.Deck, url.QueryEscape(p.Net))
	if hold {
		u += "&wait=1"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, false
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: 700 * time.Millisecond}).DialContext, ResponseHeaderTimeout: wait}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted {
		return nil, true
	}
	if resp.StatusCode != http.StatusOK { // an older player has no such address
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, shadowDisplayLimit+1))
	if err != nil || len(b) > shadowDisplayLimit || json.Unmarshal(b, &w) != nil {
		return nil, false
	}
	return w, false
}

// peerWaveGet answers playerWave: 200 with the waveform, 202 while Engine is at it, 404 when it shares none. With &file=1 it is the hook's own
// file, block by block, for the hook of a player that makes a copy of the song (fetchEngineWaveFile).
func (s *Server) peerWaveGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	loaded := func() (deckState, bool) {
		if q.Get("key") != "" {
			return s.ownDeck(r)
		}
		n, _ := strconv.Atoi(r.PathValue("n"))
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		s.shadow.shareLive(time.Now())
		for _, d := range s.shadow.own {
			if song := q.Get("net"); d.Deck == n && song != "" && (d.Net == song || d.rawNet == song) {
				return d, true
			}
		}
		return deckState{}, false
	}
	for until := time.Now().Add(engineWaveHold); ; {
		d, ok := loaded()
		if !ok || d.SampleRate < 8000 {
			http.Error(w, "not loaded", http.StatusConflict)
			return
		}
		var wave *engineWave
		var whole []byte
		_, state := findEngineWave(d, func(f *engineWaveFile, body io.Reader) bool {
			if q.Get("file") == "1" {
				whole = f.file(body)
				return whole != nil
			}
			if wave = f.wave(body, float64(d.SampleRate)); wave != nil {
				wave.Start = engineWaveStart(d.Path)
			}
			return wave != nil
		})
		if state == engineWaveSoon && time.Since(d.loadedAt) > engineWaveGrace {
			state = engineWaveNone
		}
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case whole != nil:
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(whole)
			return
		case wave != nil:
			respond(w, wave)
			return
		case state == engineWaveNone:
			why := "no waveform"
			if !engineSharesWaves() {
				why = engineWaveShared // whoever asks need not ask again
			}
			http.Error(w, why, http.StatusNotFound)
			return
		case q.Get("wait") != "1" || time.Now().After(until):
			w.WriteHeader(http.StatusAccepted)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-s.closed:
			http.Error(w, "closing", http.StatusServiceUnavailable)
			return
		case <-time.After(engineWaveLook):
		}
	}
}

// file is the .wave as the hook wrote it, but for the path of the song.
func (f *engineWaveFile) file(r io.Reader) []byte {
	n := 6 * int(f.head[3])
	out := make([]byte, engineWaveHead, engineWaveHead+n)
	copy(out, engineWaveMagic)
	for i, v := range f.head {
		if i == 4 {
			v = 0
		}
		binary.LittleEndian.PutUint32(out[8+4*i:], uint32(v))
	}
	for i, v := range f.peaks {
		binary.LittleEndian.PutUint32(out[48+4*i:], math.Float32bits(v))
	}
	body, err := io.ReadAll(io.LimitReader(r, int64(n)+1))
	if err != nil || len(body) != n {
		return nil
	}
	return append(out, body...)
}

// fetchEngineWaveFile gets that file for the copy of peer p's song: Engine here draws the copy with the source's own blocks, instead of
// calculating another picture from the copy. The source's Engine may be at it for many seconds (it answers 202 until it has it), so it is
// asked for as long as the source holds the song. nil: the source has none, has let the song go or is gone, it takes too long, or the file
// is one the hook cannot take (more than two blocks to an entry: a very long song). now (optional): the source's deck as it holds the song by
// now, and false when none of its decks does.
func (s *Server) fetchEngineWaveFile(ctx context.Context, p peerDeck, port int, now func() (peerDeck, bool)) []byte {
	if p.DurationMS*105/1000 > copyWaveStep*engineWaveEntries { // no style's file of it can be taken: not waited for
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), copyWaveWait)
	defer cancel()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: 700 * time.Millisecond}).DialContext}}
	held := true // by a deck of the source, as far as this player has heard
	// ask: the status (0: no answer) and the body. An older player has no such address at all.
	ask := func() (int, []byte) {
		if now != nil {
			p, held = now()
		}
		ctx, cancel := context.WithTimeout(ctx, engineWaveHold+5*time.Second)
		defer cancel()
		u := fmt.Sprintf("http://%s/peer/decks/%d/wave?file=1&wait=1&key=%s", net.JoinHostPort(p.ip, strconv.Itoa(port)), p.Deck, url.QueryEscape(p.Key))
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return 0, nil
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil
		}
		defer resp.Body.Close()
		most := engineWaveHead + 6*engineWaveEntries
		b, err := io.ReadAll(io.LimitReader(resp.Body, int64(most)+1))
		if err != nil || len(b) > most {
			return 0, nil
		}
		return resp.StatusCode, b
	}
	var none, unloaded time.Time // since when the source has said so, with no other answer between
	for silent := 0; ; {
		asked := time.Now()
		status, b := ask()
		if status != http.StatusNotFound {
			none = time.Time{}
		}
		if status != http.StatusConflict {
			unloaded = time.Time{}
		}
		if status != 0 {
			silent = 0
		}
		switch status {
		case http.StatusOK:
			r := bytes.NewReader(b)
			if f, ok := readEngineWaveHead(r); !ok || f.head[2] > copyWaveStep || r.Len() != 6*int(f.head[3]) {
				return nil
			}
			return b
		case http.StatusAccepted: // its Engine is at it
		case http.StatusNotFound:
			// an older player without this address, or one whose Engine shares none: nothing will come
			if bytes.HasPrefix(b, []byte("404 page not found")) || bytes.HasPrefix(b, []byte(engineWaveShared)) {
				return nil
			}
			if none.IsZero() {
				none = asked
			}
			if time.Since(none) >= copyWaveNone {
				return nil
			}
		case http.StatusConflict: // not that song: it is still loading there, or gone
			if unloaded.IsZero() {
				unloaded = asked
			}
			if !held || time.Since(unloaded) >= copyWaveLoad {
				return nil
			}
		default:
			if silent++; silent > 6 {
				return nil
			}
		}
		wait := time.Duration(0)
		if time.Since(asked) < copyWaveAgain {
			wait = copyWaveAgain
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.closed:
			return nil
		case <-time.After(wait):
		}
	}
}

// engineWaveOf is Engine's waveform of the song key, if this player already has it for another state of the same load. The caller holds c.mu.
func (c *shadowDisplayCache) engineWaveOf(key string) *engineWave {
	for _, e := range c.entries {
		if e.asset != nil && e.asset.Engine != nil && stableTrackKey(e.asset.Key) == stableTrackKey(key) {
			return e.asset.Engine
		}
	}
	return nil
}

// entryWithWave is an entry that shows the picture id.
func (c *shadowDisplayCache) entryWithWave(id string) *shadowDisplayEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.asset != nil && e.asset.Engine != nil && e.asset.Engine.id == id {
			return e
		}
	}
	return nil
}

// display is the waveform as the rest of the display path measures a track by it (length, number of pictures).
func (w *engineWave) display() *enginedb.DisplayWave {
	return &enginedb.DisplayWave{Bands: w.Bands, SamplesPerBin: w.SamplesPerBin}
}
