package stems

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testsongs"
)

func init() {
	if pace := os.Getenv("TEST_SONG_PROGRAM"); pace != "" {
		n, _ := strconv.ParseFloat(pace, 64)
		testsongs.Program(os.Stdin, os.Stdout, n)
		os.Exit(0)
	}
}

// songBench is a computer's service with the stand-in program.
type songBench struct {
	server *httptest.Server
	*Backend
	computer SongComputer
	log      *syncLog
}

func newSongBench(t *testing.T, slots int) *songBench {
	t.Helper()
	t.Setenv("TEST_SONG_PROGRAM", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b := &songBench{log: &syncLog{}}
	b.Backend = &Backend{Name: Neural, Slot: make(chan struct{}, slots), Log: b.log, Qualities: []string{QualityStandard, QualityHigh},
		Worker: []string{exe}}
	b.OfferSongs([]string{exe})
	srv := httptest.NewServer(b.Backend)
	b.server = srv
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close(); b.Close() })
	c, ok := LookAtSongComputer(context.Background(), srv.URL, 5*time.Second)
	if !ok {
		t.Fatal("the computer does not say that it makes whole songs")
	}
	b.computer = c
	return b
}

func quick(t *testing.T, v *time.Duration, d time.Duration) {
	old := *v
	*v = d
	t.Cleanup(func() { *v = old })
}

func askSong(ctx context.Context, c SongComputer, words string, size int, change ...func(*Song)) (SongMade, []byte, error) {
	b := testsongs.Song(words, size)
	s := Song{File: bytes.NewReader(b), Size: int64(len(b)), Kind: "mp3"}
	for _, f := range change {
		f(&s)
	}
	var out bytes.Buffer
	m, err := c.Make(ctx, s, &out)
	return m, out.Bytes(), err
}

func TestComputerSaysThatItMakesWholeSongs(t *testing.T) {
	b := newSongBench(t, 1)
	c := b.computer
	if c.AtOnce != 1 || c.Ahead != 1 || strings.Join(c.Qualities, ",") != "standard,high" || c.ID == "" || c.Name == "" {
		t.Fatalf("%+v", c)
	}
	// An older service, and one with the basic separator, say nothing of the kind and refuse the song.
	for _, old := range []*Backend{{Name: Neural, Slot: make(chan struct{}, 1)}, {Name: "hpss", Slot: make(chan struct{}, 1)}} {
		srv := httptest.NewServer(old)
		if _, ok := LookAtSongComputer(context.Background(), srv.URL, time.Second); ok {
			t.Errorf("%s: offered whole songs", old.Name)
		}
		if _, _, err := askSong(context.Background(), SongComputer{Endpoint: srv.URL}, "", 100); err == nil {
			t.Errorf("%s: took a song", old.Name)
		}
		srv.Close()
	}
	// The network hears it, too, and an older unit reads the same answer as before.
	b2 := Beacon{Service: beaconService, Version: 2, Port: 17890, Backend: Neural, Hostname: "Mac", Songs: 1, SongsAtOnce: 2, Qualities: []string{"standard", "high"}}
	got, ok := parseMDNS(mdnsAnswer(0, false, b2, nil))
	if !ok || got.Songs != 1 || got.SongsAtOnce != 2 || strings.Join(got.Qualities, ",") != "standard,high" || got.Backend != Neural || got.Hostname != "Mac" {
		t.Errorf("mDNS: %+v", got)
	}
}

func TestWholeSongComesBack(t *testing.T) {
	b := newSongBench(t, 1)
	var sent atomic.Bool
	var at []float64
	m, file, err := askSong(context.Background(), b.computer, "seconds=30", 3<<20, func(s *Song) {
		s.High, s.Seconds, s.Sent, s.At = true, 31, func() { sent.Store(true) }, func(x float64) { at = append(at, x) }
	})
	if err != nil || m.Model != ModelHigh || m.Seconds != 30 || m.Size != int64(len(file)) || !bytes.Equal(file, testsongs.Stems(30*44100, 44100)) {
		t.Fatalf("%+v %d %v", m, len(file), err)
	}
	if !sent.Load() || len(at) < 3 || at[len(at)-1] < 21 {
		t.Errorf("told %v, sent %v", at, sent.Load())
	}
	if _, _, err := askSong(context.Background(), b.computer, "seconds=8", 100); err != nil {
		t.Error("the second song:", err)
	}
	// The last response byte can reach Make before the handler's deferred
	// byte accounting runs. Wait for HTTP handlers, not for Backend.Close:
	// the worker must still be retained and reusable at this point.
	b.server.Close()
	if n := len(b.songs.all); n != 1 {
		t.Errorf("%d programs for two songs, one after the other", n)
	}
	if n := b.songs.held; n != 0 {
		t.Errorf("%d bytes still counted", n)
	}
	if len(b.Slot) != 0 || b.songs.making != 0 {
		t.Error("a place is still taken")
	}
}

func TestTheNextSongIsThereWhenOneIsFinished(t *testing.T) {
	b := newSongBench(t, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, second, thirdErr := make(chan error, 1), make(chan error, 1), error(nil)
	sent, making, order := make(chan int, 2), make(chan bool, 1), make(chan int, 2)
	go func() {
		_, _, err := askSong(ctx, b.computer, "seconds=40 pace=150ms", 1<<20, func(s *Song) {
			s.At = func(x float64) {
				if x >= 0 {
					select {
					case making <- true:
					default:
					}
				}
			}
		})
		order <- 1
		first <- err
	}()
	<-making
	waited := false
	go func() {
		// Use the same per-window renderer speed for both jobs. An instant
		// second renderer can finish writing to its client while the first
		// client is still draining its larger result, even with FIFO work.
		_, _, err := askSong(ctx, b.computer, "seconds=10 pace=150ms", 1<<20, func(s *Song) {
			s.Sent, s.At = func() { sent <- 2 }, func(x float64) { waited = waited || x < 0 }
		})
		order <- 2
		second <- err
	}()
	select {
	case <-sent:
	case <-first:
		t.Fatal("the second song was sent only after the first one was made")
	}
	_, _, thirdErr = askSong(ctx, b.computer, "", 1<<20)
	if !errors.Is(thirdErr, ErrSongBusy) {
		t.Errorf("a third song: %v", thirdErr)
	}
	if err := errors.Join(<-first, <-second); err != nil || <-order != 1 || !waited {
		t.Fatal(err, "or in the wrong order, or the second did not say that it waits", waited)
	}
}

func TestWhatASongCanEndLike(t *testing.T) {
	quick(t, &songSilence, 400*time.Millisecond)
	b := newSongBench(t, 1)
	for words, want := range map[string]string{
		"no=mono":             "refused",
		"fail=out-of-memory":  "could not make it: out-of-memory",
		"seconds=30 die":      "the program ended",
		"seconds=30 hang":     "nothing came for too long",
		"seconds=30 rubbish":  "without our mark",
		"seconds=30 other":    "the Stems of another song",
		"seconds=100 short":   "the Stems have 50 s, the song 100 s",
		"seconds=100 no=mono": "refused",
	} {
		_, _, err := askSong(context.Background(), b.computer, words, 100, func(s *Song) { s.Seconds = 30; fmt.Sscanf(words, "seconds=%f", &s.Seconds) })
		var no *SongRefused
		if want == "refused" && !errors.As(err, &no) || want != "refused" && (err == nil || errors.As(err, &no) || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", words, err)
		}
		if _, _, err := askSong(context.Background(), b.computer, "seconds=5", 100); err != nil {
			t.Fatalf("after %q: %v", words, err)
		}
	}
}

func TestAUnitThatIsGoneFreesTheComputer(t *testing.T) {
	b := newSongBench(t, 1)
	ctx, cancel := context.WithCancel(context.Background())
	making := make(chan bool, 100)
	go askSong(ctx, b.computer, "seconds=1000 pace=30ms", 100, func(s *Song) {
		s.At = func(x float64) {
			if x > 0 {
				making <- true
			}
		}
	})
	<-making
	cancel()
	start := time.Now()
	if _, _, err := askSong(context.Background(), b.computer, "seconds=5", 100); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("it worked on for %v", d)
	}
	if len(b.songs.all) != 1 {
		t.Error("the model was loaded again")
	}
}

// tools/stems/real_song.py stands for a unit on the real computers of the public workflow: it asks and looks as a unit does.
func TestTheUnitOfTheWorkflow(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no Python here")
	}
	b := newSongBench(t, 1)
	dir := t.TempDir()
	ask := func(name, words string) (string, error) {
		song := filepath.Join(dir, name)
		if err := os.WriteFile(song, testsongs.Song(words, 300<<10), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command(python, "../../tools/stems/real_song.py", strings.TrimPrefix(b.computer.Endpoint, "http://"), song, song+".stems", "--wait", "5").CombinedOutput()
		return string(out), err
	}
	var wg sync.WaitGroup
	for i := range 2 { // at once, as two units
		wg.Go(func() {
			name := fmt.Sprintf("%d.MP3", i)
			out, err := ask(name, "seconds=20 pace=20ms")
			if file, _ := os.ReadFile(filepath.Join(dir, name+".stems")); err != nil || !bytes.Equal(file, testsongs.Stems(20*44100, 44100)) {
				t.Errorf("%v %d bytes: %s", err, len(file), out)
			}
		})
	}
	wg.Wait()
	for words, why := range map[string]string{"seconds=20 rubbish": "without our mark", "seconds=20 other": "another song", "no=mono": "mono", "seconds=20 die": "the program ended"} {
		if out, err := ask("bad.flac", words); err == nil || !strings.Contains(out, why) {
			t.Errorf("%s: %v %s", words, err, out)
		}
	}
	if out, err := ask("a.txt", "seconds=20"); err == nil || !strings.Contains(out, "415") {
		t.Errorf("no song: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad.flac.stems")); err == nil {
		t.Error("a file that is no good was written")
	}
}

// A deck that plays asks for the part under its needle, or Engine for a song of its own: a list's song makes room at the end of its window.
func TestASongMakesRoomForASession(t *testing.T) {
	quick(t, &songQuiet, 200*time.Millisecond)
	b := newSongBench(t, 1)
	events, done := make(chan float64, 64), make(chan error, 1)
	go func() {
		_, _, err := askSong(t.Context(), b.computer, "seconds=140 pace=50ms", 100, func(s *Song) {
			s.At = func(x float64) { events <- x }
		})
		done <- err
	}()
	until := func(what string, want func(float64) bool) {
		t.Helper()
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case x := <-events:
				if want(x) {
					return
				}
			case err := <-done:
				t.Fatalf("song ended before %s: %v", what, err)
			case <-deadline.C:
				t.Fatalf("the unit was not told of %s", what)
			}
		}
	}
	// W and P(0) only mean admitted and started. Asking at that instant
	// can legitimately pause the worker before any window is complete.
	until("the first completed window", func(x float64) bool { return x > 0 })
	resp, err := http.Get(b.computer.Endpoint + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var h struct{ Busy bool }
	json.NewDecoder(resp.Body).Decode(&h)
	resp.Body.Close()
	if h.Busy {
		t.Error("a list's song makes the computer look busy: other decks would not ask it")
	}
	start := time.Now()
	release, ok := b.takeSlot(context.Background())
	if !ok || time.Since(start) > 2*time.Second {
		t.Fatalf("no place for a session: %v after %v", ok, time.Since(start))
	}
	release = sync.OnceFunc(release)
	defer release()
	until("a pause after positive progress", func(x float64) bool { return x < 0 })
	select {
	case x := <-events:
		t.Errorf("progress while the session still owns the slot: %v", x)
	case err := <-done:
		t.Fatalf("song ended while the session held the slot: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	// A second session while the first one works is refused, as ever.
	if _, ok := b.takeSlot(context.Background()); ok {
		t.Error("two sessions at once")
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the song did not go on")
	}
	if len(b.songs.all) != 1 || len(b.Slot) != 0 {
		t.Error("the model was loaded again, or a place is still taken")
	}
}

func TestOneSongCannotPromiseTwoLiveSlots(t *testing.T) {
	b := &Backend{Slot: make(chan struct{}, 1)}
	b.OfferSongs(nil)
	if err := b.songs.turn(t.Context(), b, false); err != nil {
		t.Fatal(err)
	}
	defer b.songs.leave(b)
	b.songs.wanted = 1 // the sole background slot already has a live claimant
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if release, ok := b.takeSlot(ctx); ok {
		release()
		t.Fatal("oversubscribed the only slot")
	}
	if ctx.Err() != nil || b.songs.wanted != 1 {
		t.Fatal("an extra session waited on a slot already promised to another session")
	}
}

func TestTheComputerTakesOnlySongs(t *testing.T) {
	b := newSongBench(t, 1)
	post := func(change func(*http.Request)) int {
		req, _ := http.NewRequest("POST", b.computer.Endpoint+SongPath, strings.NewReader("seconds=5\n"))
		req.Header.Set(SongHeader, "1")
		req.Header.Set(SongKindHeader, "mp3")
		change(req)
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	for name, c := range map[string]struct {
		code   int
		change func(*http.Request)
	}{
		"as it should be":  {200, func(*http.Request) {}},
		"no protocol":      {400, func(r *http.Request) { r.Header.Del(SongHeader) }},
		"another protocol": {400, func(r *http.Request) { r.Header.Set(SongHeader, "2") }},
		"a path":           {415, func(r *http.Request) { r.Header.Set(SongKindHeader, "../../x") }},
		"a playlist":       {415, func(r *http.Request) { r.Header.Set(SongKindHeader, "m3u8") }},
		"no size":          {413, func(r *http.Request) { r.ContentLength = -1 }},
		"far too large": {413, func(r *http.Request) {
			r.ContentLength = MaxSongFile + 1
			r.Header.Set("Expect", "100-continue")
		}},
	} {
		if got := post(c.change); got != c.code {
			t.Errorf("%s: %d, not %d", name, got, c.code)
		}
	}
	// With a password only who has it, and without one only the network at home.
	b.Secret = "a password of at least 24 letters"
	if got := post(func(*http.Request) {}); got != http.StatusUnauthorized {
		t.Error("without the password:", got)
	}
	b.Secret = ""
	r := httptest.NewRequest("POST", SongPath, strings.NewReader("x"))
	r.RemoteAddr = "8.8.8.8:1"
	w := httptest.NewRecorder()
	b.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Error("from the internet:", w.Code)
	}
}

func TestSongsShareTheMemory(t *testing.T) {
	b := newSongBench(t, 1)
	if !b.songs.take(MaxSongFile) || b.songs.take(maxSongsHeld-MaxSongFile+1) || !b.songs.take(1000) {
		t.Error("the limit of all songs together")
	}
	b.songs.give(MaxSongFile + 1000)
	full := newSongBench(t, 1)
	full.MinFree = 1 << 62
	if _, _, err := askSong(context.Background(), full.computer, "seconds=5", 100); !errors.Is(err, ErrSongBusy) {
		t.Error("without free memory:", err)
	}
	// What was made counts too: finished files that slow units fetch must not pile up. That is nobody's fault, the song comes again.
	var once sync.Once
	_, _, err := askSong(context.Background(), b.computer, "seconds=30", 100, func(s *Song) {
		s.At = func(x float64) {
			if x > 0 {
				once.Do(func() { b.songs.take(maxSongsHeld - 1000) })
			}
		}
	})
	if !errors.Is(err, ErrSongBusy) {
		t.Error("a result without room:", err)
	}
	b.songs.give(maxSongsHeld - 1000)
	held := func() int64 { b.songs.mu.Lock(); defer b.songs.mu.Unlock(); return b.songs.held }
	for end := time.Now().Add(3 * time.Second); (held() != 0 || len(b.songs.admitted) != 0) && time.Now().Before(end); { // the answer is there a moment earlier
		time.Sleep(5 * time.Millisecond)
	}
	if held() != 0 || len(b.songs.admitted) != 0 {
		t.Error("a refused song is still counted")
	}
}

func TestSongProgramGoesAfterAWhile(t *testing.T) {
	quick(t, &songModelIdle, 100*time.Millisecond)
	b := newSongBench(t, 1)
	if _, _, err := askSong(context.Background(), b.computer, "seconds=5", 100); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if !b.songs.ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the model stays loaded for ever")
}

// The drive is too slow or gone, the song was changed: none of that is the computer's fault.
func TestTheDrivesTroubleIsNotTheComputers(t *testing.T) {
	b := newSongBench(t, 1)
	broken := errors.New("input/output error")
	for name, change := range map[string]func(*Song){
		"cannot be read": func(s *Song) { s.File = io.MultiReader(io.LimitReader(s.File, 1<<20), errReader{broken}) },
		"became shorter": func(s *Song) { s.File = io.LimitReader(s.File, 1<<20) },
	} {
		_, _, err := askSong(context.Background(), b.computer, "seconds=5", 4<<20, change)
		var d *SongDriveError
		if !errors.As(err, &d) {
			t.Errorf("%s: %v", name, err)
		}
	}
	song := testsongs.Song("seconds=20", 100)
	_, err := b.computer.Make(context.Background(), Song{File: bytes.NewReader(song), Size: 100, Kind: "wav"}, errWriter{broken})
	var d *SongDriveError
	if !errors.As(err, &d) || !errors.Is(err, broken) {
		t.Error("cannot be written:", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

type errWriter struct{ err error }

func (e errWriter) Write([]byte) (int, error) { return 0, e.err }

func TestAComputerThatSaysNothingIsGone(t *testing.T) {
	quick(t, &songGone, 300*time.Millisecond)
	quick(t, &songNoTaking, 100*time.Millisecond)
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set(SongHeader, "1")
		frameWriter{w}.frame('W', nil)
		w.(http.Flusher).Flush()
		<-stop
	}))
	defer srv.Close()
	defer close(stop)
	start := time.Now()
	_, _, err := askSong(context.Background(), SongComputer{Endpoint: srv.URL}, "", 100)
	if err == nil || time.Since(start) > 5*time.Second {
		t.Error(err, time.Since(start))
	}
	// One that says something now and then is not, however long the song takes.
	good := testsongs.Stems(44100*10, 44100)
	works := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.New()
		io.Copy(sum, r.Body)
		w.Header().Set(SongHeader, "1")
		for range 15 {
			frameWriter{w}.frame('W', nil)
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
		frameWriter{w}.frame('D', good)
		end, _ := json.Marshal(songEnd{Size: int64(len(good)), Frames: 441000, Rate: 44100, Model: ModelStandard, SHA256: hex.EncodeToString(sum.Sum(nil))})
		frameWriter{w}.frame('E', end)
	}))
	defer works.Close()
	if _, _, err := askSong(context.Background(), SongComputer{Endpoint: works.URL}, "", 100); err != nil {
		t.Error("one that still works was given up:", err)
	}
}

// What a computer answers is not trusted: sizes, order, sense.
func TestRubbishFromAComputer(t *testing.T) {
	good := testsongs.Stems(44100*10, 44100)
	end := func(v songEnd) []byte { b, _ := json.Marshal(v); return b }
	const sent = "the song's"
	fine := songEnd{Size: int64(len(good)), Frames: 441000, Rate: 44100, Model: ModelStandard, SHA256: sent}
	but := func(change func(v *songEnd)) []byte { v := fine; change(&v); return end(v) }
	frame := func(kind byte, p []byte) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(p))), p...)
	}
	cat := func(p ...[]byte) []byte { return bytes.Join(p, nil) }
	for name, c := range map[string]struct {
		body []byte
		ok   bool
	}{
		"good":                 {cat(frame('W', nil), frame('P', []byte(`{"at":3}`)), frame('D', good[:1000]), frame('D', good[1000:]), frame('E', end(fine))), true},
		"no end":               {cat(frame('D', good)), false},
		"nothing":              {nil, false},
		"a web page":           {[]byte("<html>this is another service</html>"), false},
		"a frame too large":    {[]byte("D\xff\xff\xff\xffxxxx"), false},
		"an unknown frame":     {cat(frame('X', nil), frame('D', good), frame('E', end(fine))), false},
		"an end without sense": {cat(frame('D', good), frame('E', []byte("ok"))), false},
		"an end, no file":      {cat(frame('E', end(fine))), false},
		"another size":         {cat(frame('D', good), frame('E', but(func(v *songEnd) { v.Size = 5 }))), false},
		"another length":       {cat(frame('D', good), frame('E', but(func(v *songEnd) { v.Frames = 400000 }))), false},
		"another rate":         {cat(frame('D', good), frame('E', but(func(v *songEnd) { v.Rate = 48000 }))), false},
		"another song's":       {cat(frame('D', good), frame('E', but(func(v *songEnd) { v.SHA256 = "another's" }))), false},
		"nobody knows whose":   {cat(frame('D', good), frame('E', but(func(v *songEnd) { v.SHA256 = "" }))), false},
		"a cut file":           {cat(frame('D', good[:len(good)-1]), frame('E', end(fine))), false},
		"more than the file":   {cat(frame('D', good), frame('D', []byte("x")), frame('E', end(fine))), false},
	} {
		var out bytes.Buffer
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := readSongAnswer(bytes.NewReader(c.body), Song{Seconds: 10}, func() string { return sent }, &out)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
		if runtime.ReadMemStats(&after); after.TotalAlloc-before.TotalAlloc > 64<<20 {
			t.Errorf("%s: %d MB of memory were taken for it", name, (after.TotalAlloc-before.TotalAlloc)>>20)
		}
	}
}

func TestOnlyFinishedStemsOfOursAreGood(t *testing.T) {
	real, err := os.ReadFile(filepath.Join("testdata", "song.stems")) // drive_stems.py wrote it: 0.25 s at 48 kHz
	if err != nil {
		t.Fatal(err)
	}
	look := func(b []byte, piece int) (int64, int, error) {
		var c songFile
		for len(b) > 0 {
			n := min(piece, len(b))
			if _, err := c.Write(b[:n]); err != nil {
				return 0, 0, err
			}
			b = b[n:]
		}
		return c.finish()
	}
	for _, piece := range []int{1, 7, 16, 1000, 1 << 20} {
		if ms, rate, err := look(real, piece); err != nil || ms != 250 || rate != 48000 {
			t.Errorf("a real one, in pieces of %d: %d ms, %d, %v", piece, ms, rate, err)
		}
		if ms, rate, err := look(testsongs.Stems(44100*100+5, 44100), max(piece, 7)); err != nil || ms != 100001 || rate != 44100 {
			t.Errorf("the stand-in's, in pieces of %d: %d ms, %d, %v", piece, ms, rate, err)
		}
	}
	data := int(binary.BigEndian.Uint32(real[36:])) - 8
	change := func(at int, b ...byte) []byte { c := bytes.Clone(real); copy(c[at:], b); return c }
	moov := 44 + data
	find := func(what string) int { return moov + bytes.Index(real[moov:], []byte(what)) }
	second := 44 + int(binary.BigEndian.Uint32(real[find("stsz")+16:]))
	packets := int(binary.BigEndian.Uint32(real[find("stsz")+12:]))
	last := find("stsz") + 16 + 4*(packets-1)
	short := binary.BigEndian.AppendUint32(nil, binary.BigEndian.Uint32(real[last:])-16)
	for name, b := range map[string][]byte{
		"empty":                      nil,
		"cut in the sound":           real[:44+data/2],
		"cut in the index":           real[:len(real)-1],
		"something behind it":        append(bytes.Clone(real), "free"...),
		"the first packet unmarked":  change(44, 'X'),
		"the second packet unmarked": change(second+3, 'X'),
		"Engine's own (encrypted)":   testsongs.StemsWith(48000, 48000, "\x8f\x11\x7a\x01\x8f\x11\x7a\x01\x8f\x11\x7a\x01\x8f\x11\x7a\x01", 160),
		"a packet of 24 KB":          testsongs.StemsWith(48000, 48000, songMark, 24<<10),
		"a packet's size changed":    change(find("stsz")+18, 0xff),
		"a rest that is no packet's": change(last, short...),
		"another kind of AAC":        change(find(string(songSound(3)))+5, 0x2b),
		"more packets than it has":   change(find("stsz")+14, 0xff),
		"another box order":          change(4, 'm', 'o', 'o', 'v'),
		"another rate":               change(find("mdhd")+16, 0, 0, 0xac, 0x44),
		"another codec":              change(find("mp4a"), 'a', 'c', '-', '3'),
		"another place of the sound": change(find("stco")+12, 0, 0, 0, 0),
		"another length":             change(find("elst")+12, 0, 1, 0, 0),
		"a sound of 4 GB":            change(36, 0xff, 0xff, 0xff, 0xf8),
	} {
		if _, _, err := look(b, 1<<20); err == nil {
			t.Errorf("%s: taken for good", name)
		}
	}
	// Something far too large ends at once, not when it has filled the drive.
	for name, b := range map[string][]byte{
		"a sound of 4 GB":     change(36, 0xff, 0xff, 0xff, 0xf8)[:44],
		"17 MB behind it all": append(bytes.Clone(real), make([]byte, 17<<20)...),
	} {
		if _, err := new(songFile).Write(b); err == nil {
			t.Errorf("%s: taken to the end", name)
		}
	}
	if !bytes.Contains(real, songSound(3)) || !bytes.Contains(testsongs.Stems(44100, 44100), songSound(4)) {
		t.Error("the description of the sound")
	}
}

// A computer that says nothing of its name is named by its address: the Web Console names everyone who gets songs.
func TestAComputerWithoutANameHasItsAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ok":true,"backend":%q,"device":" ","songs":{"protocol":1,"id":"x","at_once":1,"quality":["standard"]}}`, Neural)
	}))
	defer srv.Close()
	if c, ok := LookAtSongComputer(context.Background(), srv.URL, 5*time.Second); !ok || c.Name != "127.0.0.1" {
		t.Errorf("%v %q", ok, c.Name)
	}
}

func TestFindSongComputersCountsAComputerOnce(t *testing.T) {
	one, two := newSongBench(t, 1), newSongBench(t, 1)
	oldT, oldM := discoverTargets, mdnsTargets
	discoverTargets, mdnsTargets = func() []*net.UDPAddr { return nil }, func() []*net.UDPAddr { return nil }
	t.Cleanup(func() { discoverTargets, mdnsTargets = oldT, oldM })
	other := strings.Replace(one.computer.Endpoint, "127.0.0.1", "localhost", 1)
	got := FindSongComputers(context.Background(), []string{one.computer.Endpoint, other, two.computer.Endpoint, one.computer.Endpoint + "/", "http://8.8.8.8:1", "nonsense"}, 700*time.Millisecond)
	if len(got) != 2 || got[0].ID == got[1].ID {
		t.Errorf("%+v", got)
	}
}

// A unit gives up in the moment in which the last byte of its song goes through. The program is being ended then, a little later perhaps, and it was
// kept for the next unit all the same: "write |1: file already closed" there.
func TestAProgramThatIsBeingEndedIsNotForTheNextSong(t *testing.T) {
	for name, most := range map[string]time.Duration{"the unit gives up": time.Minute, "it takes nothing for too long": time.Millisecond} {
		ctx, cancel := context.WithCancel(context.Background())
		over := make(chan struct{})
		close(over)
		p := &songProgram{quit: make(chan struct{}), done: over}
		p.in = lastWrite{func() {
			if most == time.Minute {
				cancel()
			} else {
				<-p.quit
			}
		}}
		if err := p.upload(ctx, most, songLine{Song: 1, Size: 3}, [][]byte{[]byte("abc")}); err == nil {
			t.Errorf("%s: kept for the next song", name)
		}
		<-p.quit // its end was called
		cancel()
	}
	p := &songProgram{quit: make(chan struct{}), done: make(chan struct{}), in: lastWrite{func() {}}}
	if err := p.upload(context.Background(), time.Minute, songLine{Song: 1, Size: 3}, [][]byte{[]byte("abc")}); err != nil {
		t.Error("a song that went through:", err)
	}
	select {
	case <-p.quit:
		t.Error("a good program was ended")
	default:
	}
}

// lastWrite takes everything, and does something when it comes.
type lastWrite struct{ comes func() }

func (w lastWrite) Write(b []byte) (int, error) {
	if string(b) == "abc" {
		w.comes()
	}
	return len(b), nil
}
func (w lastWrite) Close() error { return nil }

func TestSongsFromManyUnitsAtOnce(t *testing.T) {
	b := newSongBench(t, 2)
	quick(t, &songQuiet, 10*time.Millisecond)
	var wg sync.WaitGroup
	var made, busy atomic.Int32
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if i%5 == 4 {
				time.AfterFunc(time.Duration(i)*20*time.Millisecond, cancel)
			}
			for ctx.Err() == nil {
				_, _, err := askSong(ctx, b.computer, "seconds=30 pace=5ms", 50000)
				if errors.Is(err, ErrSongBusy) {
					busy.Add(1)
					time.Sleep(20 * time.Millisecond)
					continue
				}
				if err == nil {
					made.Add(1)
				} else if ctx.Err() == nil {
					t.Error(err)
				}
				return
			}
		}()
		if i%3 == 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if release, ok := b.takeSlot(context.Background()); ok {
					time.Sleep(10 * time.Millisecond)
					release()
				}
			}()
		}
	}
	wg.Wait()
	b.server.Close() // finish handlers before inspecting their deferred accounting
	if made.Load() < 10 {
		t.Errorf("%d of 12 made", made.Load())
	}
	// A song's memory is given back behind its last frame: the unit has that frame a moment earlier.
	over := func() bool {
		b.songs.mu.Lock()
		defer b.songs.mu.Unlock()
		return len(b.Slot) == 0 && b.songs.making == 0 && b.songs.wanted == 0 && b.songs.held == 0 && len(b.songs.line) == 0 && len(b.songs.all) <= 2
	}
	for end := time.Now().Add(5 * time.Second); !over(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			b.songs.mu.Lock()
			defer b.songs.mu.Unlock()
			t.Fatalf("left over: %d %d %d %d %d %d", len(b.Slot), b.songs.making, b.songs.wanted, b.songs.held, len(b.songs.line), len(b.songs.all))
		}
	}
}
