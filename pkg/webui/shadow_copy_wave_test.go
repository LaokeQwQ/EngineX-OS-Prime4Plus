package webui

import (
	"bytes"
	"encoding/binary"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// The copy of a song on another player and its large waveform. The source's Engine needs seconds for it on a real player, and a
// copy that was not given that picture showed another one: its Engine calculated it, with peaks nobody had measured.

func fastCopyWaveWaits(t *testing.T) {
	t.Helper()
	oldWait, oldNone, oldLoad, oldAgain := copyWaveWait, copyWaveNone, copyWaveLoad, copyWaveAgain
	copyWaveWait, copyWaveNone, copyWaveLoad, copyWaveAgain = 6*time.Second, 600*time.Millisecond, 900*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { copyWaveWait, copyWaveNone, copyWaveLoad, copyWaveAgain = oldWait, oldNone, oldLoad, oldAgain })
}

// sourceAnswers is a player that answers each request for its waveform with the next of answers, the last one from then on.
type sourceAnswers struct {
	mu      sync.Mutex
	answers []func(http.ResponseWriter)
	asked   []string
}

func (a *sourceAnswers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.asked = append(a.asked, r.URL.Query().Get("key"))
	answer := a.answers[0]
	if len(a.answers) > 1 {
		a.answers = a.answers[1:]
	}
	a.mu.Unlock()
	answer(w)
}

func (a *sourceAnswers) times() int { a.mu.Lock(); defer a.mu.Unlock(); return len(a.asked) }

func status(code int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { w.WriteHeader(code); w.Write([]byte(body)) }
}

// waveFile is a .wave of blocks entries, step blocks to each.
func waveFile(blocks, step int) []byte {
	entries := (blocks + step - 1) / step
	var b bytes.Buffer
	b.WriteString("EXWAVE1\x00")
	binary.Write(&b, binary.LittleEndian, []int32{waveFrame, int32(blocks), int32(step), int32(entries), 0, 0})
	binary.Write(&b, binary.LittleEndian, []int64{0, 0})
	binary.Write(&b, binary.LittleEndian, [3]float32{0.5, 0.4, 0.2})
	b.Write(bytes.Repeat([]byte{9, 8, 7, 6, 5, 4}, entries))
	return b.Bytes()
}

func give(b []byte) func(http.ResponseWriter) { return func(w http.ResponseWriter) { w.Write(b) } }

func copyAsker(t *testing.T, answers ...func(http.ResponseWriter)) (*Server, *sourceAnswers, peerDeck, int) {
	t.Helper()
	source := &sourceAnswers{answers: answers}
	srv := httptest.NewServer(source)
	t.Cleanup(srv.Close)
	b := receiverOf(t, srv)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	return b, source, peerDeck{deckState: deckState{Deck: 1, Key: "0123456789abcdef-aabbccddeeff", DurationMS: 240000}, ip: "127.0.0.1", at: time.Now()}, port
}

// Every reason why the first question fails: the source's Engine is at it (202), the song is still loading there (409), its job has
// not begun (404), or nothing answers. Releases up to 5.4.0.5-r10 asked once.
func TestCopyAsksUntilTheSourceHasItsPicture(t *testing.T) {
	fastCopyWaveWaits(t)
	want := waveFile(25200, 1)
	at := status(http.StatusAccepted, "")
	for what, first := range map[string][]func(http.ResponseWriter){
		"the source's Engine is at it": {at, at, at, at},
		"the song is loading there":    {status(http.StatusConflict, "not loaded\n"), status(http.StatusConflict, "not loaded\n")},
		"its job has not begun":        {status(http.StatusNotFound, "no waveform\n"), status(http.StatusNotFound, "no waveform\n"), at},
		"no answer":                    {func(w http.ResponseWriter) { panic(http.ErrAbortHandler) }, status(http.StatusInternalServerError, "")},
		"a long time at it":            {at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at, at},
	} {
		b, source, p, port := copyAsker(t, append(first, give(want))...)
		if got := b.fetchEngineWaveFile(t.Context(), p, port, nil); !bytes.Equal(got, want) {
			t.Errorf("%s: %d bytes of the source's picture, want %d (asked %d times)", what, len(got), len(want), source.times())
		}
	}
}

// And the waiting ends: the source has none or shares none, has let the song go, is gone, or its file is one the hook cannot take.
func TestCopyStopsAskingForAPicture(t *testing.T) {
	fastCopyWaveWaits(t)
	for what, c := range map[string]struct {
		answer     func(http.ResponseWriter)
		most       time.Duration
		mostAsked  int
		durationMS float64
	}{
		"an Engine that shares none":         {status(http.StatusNotFound, engineWaveShared+"\n"), 300 * time.Millisecond, 1, 0},
		"a release without the address":      {status(http.StatusNotFound, "404 page not found\n"), 300 * time.Millisecond, 1, 0},
		"none of this song":                  {status(http.StatusNotFound, "no waveform\n"), 3 * time.Second, 60, 0},
		"the song is not loaded any more":    {status(http.StatusConflict, "not loaded\n"), 3 * time.Second, 60, 0},
		"at it for longer than a copy waits": {status(http.StatusAccepted, ""), 8 * time.Second, 400, 0},
		"several blocks to an entry":         {give(waveFile(25200, 3)), 300 * time.Millisecond, 1, 0},
		"a song too long for any file":       {give(waveFile(25200, 1)), 300 * time.Millisecond, 0, 4 * 3600 * 1000},
	} {
		b, source, p, port := copyAsker(t, c.answer)
		if c.durationMS > 0 {
			p.DurationMS = c.durationMS
		}
		began := time.Now()
		if got := b.fetchEngineWaveFile(t.Context(), p, port, nil); got != nil {
			t.Errorf("%s: %d bytes", what, len(got))
		}
		if took, n := time.Since(began), source.times(); took > c.most || n > c.mostAsked {
			t.Errorf("%s: asked %d times for %s", what, n, took)
		}
	}
	// No player there at all.
	b, _, p, _ := copyAsker(t, status(http.StatusAccepted, ""))
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	began := time.Now()
	if got := b.fetchEngineWaveFile(t.Context(), p, port, nil); got != nil || time.Since(began) > 5*time.Second {
		t.Errorf("a source that is gone: %d bytes after %s", len(got), time.Since(began))
	}
}

// Two blocks to an entry, a song of a quarter of an hour in the RGB style: taken, the hook draws each entry twice.
func TestCopyTakesTwoBlocksToAnEntry(t *testing.T) {
	want := waveFile(300000, 2)
	b, _, p, port := copyAsker(t, give(want))
	p.DurationMS = 950000
	if got := b.fetchEngineWaveFile(t.Context(), p, port, nil); !bytes.Equal(got, want) {
		t.Fatalf("%d bytes, want %d", len(got), len(want))
	}
}

// Engine here is not given the copy while the source's picture is on the way: loaded at once it calculates another one.
func TestCopyWaitsForItsPicture(t *testing.T) {
	fastCopyWaveWaits(t)
	newHookDir(t) // this player's Engine takes another's blocks
	want := waveFile(25200, 1)
	drawn := make(chan struct{})
	b, source, p, port := copyAsker(t, func(w http.ResponseWriter) {
		select {
		case <-drawn:
			w.Write(want)
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	})
	local := t.TempDir() + "/Song.wav"
	if err := os.WriteFile(local, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.shadow.mu.Lock()
	b.shadow.peerDecks[1] = p
	b.shadow.files["peer:"+stableTrackKey(p.Key)] = local
	wave, more := b.startCopyWave(b.shadow.noteCopyWave(local, p, port), true)
	b.shadow.mu.Unlock()
	saveShadowWave(local, wave, more)
	deck := func() deckState {
		for _, d := range b.shadowComposeLegacy("24", time.Now()) {
			if d.Deck == 1 {
				return d
			}
		}
		t.Fatal("no deck 1")
		return deckState{}
	}
	// The deck is as while the copy runs, but it says that it is the source it waits for, not a download.
	if d := deck(); d.Path != "" || !d.Loading || d.Error != shadowAnalysing {
		t.Fatalf("while the picture is on its way: path %q, loading %t, error %q", d.Path, d.Loading, d.Error)
	}
	waits := func() bool {
		b.shadow.mu.Lock()
		defer b.shadow.mu.Unlock()
		return b.copyAwaitsWave(local, p)
	}
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if !waits() {
			t.Fatal("Engine is given the copy before its picture is here")
		}
	}
	if _, err := os.Stat(local + shadowWavePart); err != nil {
		t.Fatal("nothing says beside the copy that the picture is on its way")
	}
	close(drawn)
	for end := time.Now().Add(3 * time.Second); waits(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the copy still waits; asked %d times", source.times())
		}
	}
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if got, _ := os.ReadFile(local + shadowWaveExt); bytes.Equal(got, want) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the picture is not beside the copy")
		}
	}
	if d := deck(); d.Path != local || d.Error != "" {
		t.Fatalf("with the picture beside the copy: path %q, error %q", d.Path, d.Error)
	}
}

// A copy that is there without its picture asks for it again: when the source loads the song again, before Engine here loads the
// copy, and when Engine here is about to calculate it (the hook's question).
func TestCopyWithoutItsPictureAsksAgain(t *testing.T) {
	fastCopyWaveWaits(t)
	newHookDir(t)
	want := waveFile(25200, 1)
	var mu sync.Mutex
	have := false
	b, source, p, port := copyAsker(t, func(w http.ResponseWriter) {
		mu.Lock()
		defer mu.Unlock()
		if have {
			w.Write(want)
			return
		}
		http.Error(w, engineWaveShared, http.StatusNotFound)
	})
	local := t.TempDir() + "/Song.wav"
	if err := os.WriteFile(local, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.shadow.mu.Lock()
	b.shadow.peerDecks[1] = p
	wave, more := b.startCopyWave(b.shadow.noteCopyWave(local, p, port), true)
	b.shadow.mu.Unlock()
	saveShadowWave(local, wave, more)
	none := func() {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			b.shadow.mu.Lock()
			busy := b.shadow.copyWaves[local].busy
			b.shadow.mu.Unlock()
			_, part := os.Stat(local + shadowWavePart)
			if !busy && part != nil {
				break
			}
			if time.Now().After(end) {
				t.Fatal("the first fetch does not end")
			}
		}
		if _, err := os.Stat(local + shadowWaveExt); err == nil {
			t.Fatal("a picture from nowhere")
		}
	}
	none()
	asked := source.times()
	b.shadow.mu.Lock()
	b.copyAwaitsWave(local, p) // the same load: nothing new to ask about
	b.shadow.mu.Unlock()
	if time.Sleep(100 * time.Millisecond); source.times() != asked {
		t.Fatal("asked again for the same load, at every look")
	}
	// Two decks of the source hold the same file (an instant double): each load is asked about once, not in turns at every look.
	other := p
	other.Key = "0123456789abcdef-111111111111"
	look := func(d peerDeck) {
		b.shadow.mu.Lock()
		b.shadow.peerDecks[1] = d
		b.copyAwaitsWave(local, d)
		b.shadow.mu.Unlock()
	}
	look(other)
	none()
	asked = source.times()
	for range 6 {
		look(p)
		look(other)
		time.Sleep(20 * time.Millisecond)
	}
	if n := source.times(); n != asked {
		t.Fatalf("asked %d more times for two decks that hold the same file", n-asked)
	}
	there := func(how string) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if got, _ := os.ReadFile(local + shadowWaveExt); bytes.Equal(got, want) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s: the picture is not asked for again (asked %d times)", how, source.times())
			}
		}
	}
	mu.Lock()
	have = true
	mu.Unlock()
	again := p
	again.Key = "0123456789abcdef-ffeeddccbbaa" // the source loaded the song again
	b.shadow.mu.Lock()
	b.shadow.peerDecks[1] = again
	b.copyAwaitsWave(local, again)
	b.shadow.mu.Unlock()
	there("loaded again on the source")
	if source.mu.Lock(); source.asked[len(source.asked)-1] != again.Key {
		t.Errorf("asked with the key %q of the earlier load", source.asked[len(source.asked)-1])
	}
	source.mu.Unlock()

	if err := os.Remove(local + shadowWaveExt); err != nil {
		t.Fatal(err)
	}
	ask := func(file string) int {
		r := httptest.NewRecorder()
		b.serveShadowCopyWave(r, httptest.NewRequest("POST", ShadowCopyWaveRoute, strings.NewReader(`{"file":`+strconv.Quote(file)+`}`)))
		return r.Code
	}
	if code := ask(local); code != http.StatusAccepted {
		t.Fatalf("the hook's question: %d", code)
	}
	if _, err := os.Stat(local + shadowWavePart); err != nil {
		if _, err := os.Stat(local + shadowWaveExt); err != nil {
			t.Fatal("the hook finds neither the picture nor the sign that it comes")
		}
	}
	there("Engine is about to calculate it")
	if code := ask("/data/music/own.mp3"); code != http.StatusNotFound {
		t.Fatalf("a file that is no copy: %d", code)
	}
}

// A source of any version sends the peaks its row has, or ones its service guessed for a row without. A copy gets neither guess: its
// Engine learns the real peaks from the same audio, or takes them with the source's blocks.
func TestCopyNeverCalculatesWithGuessedPeaks(t *testing.T) {
	track, beats, overview := validTestPerformanceBlobs(128)
	measured := [3]float64{float64(float32(0.154)), float64(float32(0.221)), float64(float32(0.102))}
	row := func(peaks [3]float64) []byte {
		out := make([]byte, 68)
		copy(out, track)
		for c, v := range peaks {
			binary.BigEndian.PutUint64(out[20+8*c:], math.Float64bits(v))
		}
		return out
	}
	compressed := func(b []byte) []byte {
		c, err := enginedb.QCompress(b)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for what, c := range map[string]struct {
		track []byte
		want  [3]float64
	}{
		"a row of 44 bytes, from 5.0.4":    {track[:44:44], [3]float64{}},
		"three zeros":                      {row([3]float64{}), [3]float64{}},
		"our rekordbox 7 import's guesses": {row(enginedb.BandPeaks("PWV7", [3]byte{38, 110, 100})), [3]float64{}},
		"an older import's defaults":       {row(enginedb.BandPeaks("PWV5", [3]byte{31, 31, 31})), [3]float64{}},
		"measured by the source's Engine":  {row(measured), measured},
	} {
		// What releases up to 5.4.0.5-r10 send, and this one: both formats.
		p := enginedb.Performance{TrackData: compressed(c.track), Overview: compressed(overview), Beats: compressed(beats), Complete: true}
		native, expf, _, err := encodePerfPair(128, p)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		peaks := func(raw []byte) (out [3]float64) {
			for i := range out {
				out[i] = math.Float64frombits(binary.BigEndian.Uint64(raw[20+8*i:]))
			}
			return out
		}
		a := &sourceAnswers{answers: []func(http.ResponseWriter){func(w http.ResponseWriter) {}}}
		a.answers[0] = func(w http.ResponseWriter) {}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("format") == "native" {
				w.Write(native)
				return
			}
			w.Write(expf)
		}))
		was := shadowIsPlayerBoard
		shadowIsPlayerBoard = func() bool { return true }
		pair, err := fetchShadowAnalysisPair(t.Context(), srv.URL+"/peer/decks/1/perf?key=k")
		shadowIsPlayerBoard = was
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		bpm, parts, ok := parsePerfParts(pair.expf)
		if !ok || bpm != 128 || !validPerf(pair.expf) {
			t.Fatalf("%s: EXPF not usable", what)
		}
		if got := peaks(parts[0]); got != c.want {
			t.Errorf("%s: the hook's analysis of the copy has the peaks %v, want %v", what, got, c.want)
		}
		if !validShadowAnalysis(pair.native) {
			t.Fatalf("%s: native analysis not usable", what)
		}
		n := int(binary.LittleEndian.Uint32(pair.native[len(shadowAnalysisMagic):]))
		raw, err := enginedb.QUncompress(pair.native[len(shadowAnalysisMagic)+4:][:n], 4096)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got := peaks(raw); got != c.want {
			t.Errorf("%s: the row of the copy gets the peaks %v, want %v", what, got, c.want)
		}
	}
}
