//go:build linux

package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// noiseWAV is a song in which no two places are alike.
func noiseWAV(seconds float64, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 7))
	n := int(seconds*44100) * 4
	le := binary.LittleEndian
	b := append(le.AppendUint32([]byte("RIFF"), uint32(36+n)), "WAVEfmt "...)
	b = le.AppendUint16(le.AppendUint16(le.AppendUint32(b, 16), 1), 2)
	b = le.AppendUint32(le.AppendUint32(b, 44100), 176400)
	b = le.AppendUint32(append(le.AppendUint16(le.AppendUint16(b, 4), 16), "data"...), uint32(n))
	for range n/8 + 1 {
		b = le.AppendUint64(b, r.Uint64())
	}
	return b[:44+n]
}

// wavDecoder stands for enginex-avdec: it turns a WAV of noiseWAV's kind into floating point while it comes in.
type wavDecoder struct{ r io.Reader }

func openWAVDecoder(_ context.Context, r io.Reader, _ func(int)) (alongDecoder, error) {
	if _, err := io.ReadFull(r, make([]byte, 44)); err != nil {
		return nil, err
	}
	return wavDecoder{r}, nil
}

func (wavDecoder) Meta() analyzer.StreamMeta {
	return analyzer.StreamMeta{SampleRate: 44100, Channels: 2}
}
func (wavDecoder) Close() error { return nil }
func (d wavDecoder) ReadInterleaved(b []byte) (int, error) {
	in := make([]byte, len(b)/2)
	n, err := io.ReadFull(d.r, in)
	if err != nil { // the pipe is closed: the decoder sees the end of a file, whatever the reason
		err = io.EOF
	}
	for i := range n / 2 {
		v := float32(int16(binary.LittleEndian.Uint16(in[2*i:]))) / (1 << 15)
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return n / 2 * 4, err
}

// alongLine is a server behind a line of some bytes a second.
type alongLine struct {
	*httptest.Server
	mu    sync.Mutex
	songs map[string][]byte
	rate  float64
	cut   int          // the next answer breaks off after so many bytes
	held  atomic.Int32 // so many bytes at a song's end are not sent
	asked atomic.Int32
}

func newAlongLine(t *testing.T, rate float64, songs map[string][]byte) *alongLine {
	l := &alongLine{songs: songs, rate: rate}
	l.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		b, cut, rate := l.songs[path.Base(r.URL.Path)], l.cut, l.rate
		if r.Method == http.MethodGet {
			l.cut = 0
		}
		l.mu.Unlock()
		if r.Method != http.MethodGet || b == nil {
			http.NotFound(w, r)
			return
		}
		l.asked.Add(1)
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		start := time.Now()
		for at := 0; at < len(b); {
			n := min(8<<10, len(b)-at)
			for l.held.Load() > 0 {
				if n = min(n, len(b)-int(l.held.Load())-at); n > 0 {
					break
				}
				_ = http.NewResponseController(w).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(10 * time.Millisecond):
				}
				n = len(b) - at
			}
			if cut > 0 && at+n > cut {
				panic(http.ErrAbortHandler)
			}
			if _, err := w.Write(b[at : at+n]); err != nil {
				return
			}
			at += n
			time.Sleep(time.Until(start.Add(time.Duration(float64(at) / rate * float64(time.Second)))))
		}
	}))
	l.Server.Config.ErrorLog = log.New(io.Discard, "", 0)
	l.Server.Start()
	t.Cleanup(func() { endsWithin(t, 30*time.Second, "the music server", l.Server.Close) })
	return l
}

func (l *alongLine) set(f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f()
}

// alongUnit is a unit with an Engine that has the hook, and a server of the DJ's behind a slow line.
type alongUnit struct {
	*testing.T
	s    *Server
	gw   *httptest.Server
	line *alongLine
	dir  string // Engine's downloads
	mu   sync.Mutex
	off  []string
	pid  int
	page *alongPage
}

func newAlongUnit(t *testing.T, line *alongLine) *alongUnit {
	t.Helper()
	return newAlongUnitIn(t, line, t.TempDir(), 0)
}

// newAlongUnitIn has everything of the unit in base. engine is the process number of an Engine that runs already, with its page; 0: a new one.
func newAlongUnitIn(t *testing.T, line *alongLine, base string, engine int) *alongUnit {
	t.Helper()
	u := &alongUnit{T: t, line: line}
	dir := func(name string) string {
		d := filepath.Join(base, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	root, run := dir("data"), dir("run")
	u.dir = filepath.Join(root, "downloads", "TIDAL")
	oldRoot, oldPage, oldState, oldDecode, oldFind, oldTry, oldPatience, oldFree := shadowDataRoot, alongPagePath, alongHookState, alongDecode, alongFind, alongTry, alongPatience, freeBytes
	shadowDataRoot, alongPagePath, alongDecode = root, filepath.Join(run, "play-along"), openWAVDecoder
	alongHookState = func() hookRunState {
		u.mu.Lock()
		defer u.mu.Unlock()
		return hookRunState{ok: u.pid != 0, pid: u.pid, off: u.off}
	}
	t.Cleanup(func() {
		shadowDataRoot, alongPagePath, alongHookState, alongDecode, alongFind, alongTry, alongPatience, freeBytes = oldRoot, oldPage, oldState, oldDecode, oldFind, oldTry, oldPatience, oldFree
	})
	alongTry = 20 * time.Millisecond
	if engine == 0 {
		u.engine(os.Getpid())
	} else if u.pid, u.page = engine, openAlongPage(alongPagePath, engine); u.page == nil {
		t.Fatal("that Engine has no page")
	}
	jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: dir("Stream"), AllowLossy: true}})
	u.s = New(Config{StateDir: dir("state"), UIDir: dir("ui"), StreamDir: jobs.p.Deemix.DownloadDir}, jobs)
	t.Cleanup(func() {
		endsWithin(t, 30*time.Second, "the service", u.s.Close)
		endsWithin(t, 30*time.Second, "the downloads", jobs.Close)
	})
	server := providers.NewSelfHostedProvider(providers.NASConfig{Protocol: "webdav", URL: line.URL + "/music", Enabled: true}, line.Client())
	jobs.mu.Lock()
	jobs.selfHosted = func() *providers.SelfHostedProvider { return server }
	jobs.nasUnknown = false // a unit that has read its list of servers
	jobs.mu.Unlock()
	u.gw = httptest.NewUnstartedServer(u.s.tidal.mux)
	u.gw.Config.ErrorLog = log.New(io.Discard, "", 0)
	u.gw.Start()
	t.Cleanup(func() { endsWithin(t, 30*time.Second, "the gateway", u.gw.Close) })
	return u
}

// engine starts an Engine: its hook makes a new page.
func (u *alongUnit) engine(pid int) {
	u.Helper()
	b := make([]byte, unsafe.Sizeof(alongHead{}))
	binary.LittleEndian.PutUint32(b, alongMagic)
	binary.LittleEndian.PutUint32(b[4:], uint32(pid))
	binary.LittleEndian.PutUint32(b[16:], 4) // two decks
	_ = os.Remove(alongPagePath)
	if err := os.WriteFile(alongPagePath, b, 0o600); err != nil {
		u.Fatal(err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.pid, u.page = pid, openAlongPage(alongPagePath, pid)
	if u.page == nil {
		u.Fatal("no page")
	}
}

func (u *alongUnit) row(name string) int64 {
	return u.s.tidal.addTrack(trackRef{track: providers.Track{ID: "/music/" + name, Title: strings.TrimSuffix(name, ".wav"), Artist: "Mara", Provider: "webdav", DurationMS: 6000}})
}

// load does what Engine does at LOAD: it asks what the song is, then for the song, and writes the answer to a file of its own, whose name is
// always the same for one song. An answer that breaks off is asked for again, three times in all.
func (u *alongUnit) load(id int64) (file string, took time.Duration, err error) {
	start := time.Now()
	resp, err := asksAs("EngineOS/5.4.0", fmt.Sprintf("%s/v1/tracks/%d/playbackinfopostpaywall/v4", u.gw.URL, id))
	if err != nil {
		return "", 0, err
	}
	var info struct{ Manifest string }
	err = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		return "", 0, fmt.Errorf("the song's data: %d %v", resp.StatusCode, err)
	}
	var m struct{ URLs []string }
	b, _ := base64.StdEncoding.DecodeString(info.Manifest)
	if err := json.Unmarshal(b, &m); err != nil || len(m.URLs) != 1 {
		return "", 0, fmt.Errorf("the manifest: %v %s", err, b)
	}
	if err := os.MkdirAll(u.dir, 0o755); err != nil {
		return "", 0, err
	}
	file = filepath.Join(u.dir, fmt.Sprintf("%040x", id)+path.Ext(m.URLs[0]))
	at := strings.Replace(m.URLs[0], "http://127.0.0.1:8080", u.gw.URL, 1)
	for range 3 {
		if err = u.download(at, file); err == nil {
			return file, time.Since(start), nil
		}
	}
	return "", time.Since(start), err
}

func asksAs(who, url string) (*http.Response, error) {
	r, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", who)
	return http.DefaultClient.Do(r)
}

// engineFile is how Engine writes a download: 16 KB at a time, less the answer's head. What is over waits for more, or for the end.
type engineFile struct {
	f    *os.File
	over []byte
}

func (w *engineFile) Write(b []byte) (int, error) {
	const piece = 16<<10 - 216
	w.over = append(w.over, b...)
	whole := len(w.over) / piece * piece
	_, err := w.f.Write(w.over[:whole])
	w.over = append([]byte(nil), w.over[whole:]...)
	return len(b), err
}

func (u *alongUnit) download(url, file string) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	resp, err := asksAs("EngineOS/5.4.0", url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("the song: %d", resp.StatusCode)
	}
	w := &engineFile{f: f}
	n, err := io.Copy(w, resp.Body)
	if err == nil {
		_, err = f.Write(w.over)
	}
	if err == nil && resp.ContentLength >= 0 && n != resp.ContentLength {
		err = io.ErrUnexpectedEOF
	}
	return err
}

var errHookEIO = errors.New("the hook refuses the read")

// read does what a read in Engine does with the hook (pal_ready): it waits for what is not here, and fails when that will not come.
func (u *alongUnit) read(f *os.File, b []byte) (int, error) {
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	dev, ino, _ := fileNumber(st)
	at, _ := f.Seek(0, io.SeekCurrent)
	u.mu.Lock()
	page := u.page
	u.mu.Unlock()
	for i := range page.head.slots {
		s := &page.head.slots[i]
		if state := atomic.LoadUint32(&s.state); (state != alongComes && state != alongBroken) || s.ino != ino || s.dev != dev {
			continue
		}
		turn, want := atomic.LoadUint32(&s.turn), min(uint64(at)+uint64(len(b)), s.size)
		for atomic.LoadUint64(&s.here) < want && atomic.LoadUint32(&s.turn) == turn {
			state := atomic.LoadUint32(&s.state)
			if state == alongBroken || state == alongComes && int32(uint32(monotonicMillis())-atomic.LoadUint32(&page.head.beat)) > 15000 {
				return 0, errHookEIO
			}
			if state != alongComes {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	return f.Read(b)
}

// plays reads the whole file as a deck does, and gives the sound: what is behind the WAV's head.
func (u *alongUnit) plays(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return u.playsOpen(f)
}

func (u *alongUnit) playsOpen(f *os.File) ([]byte, error) {
	var all []byte
	var err error
	for b := make([]byte, 32<<10); err == nil; {
		var n int
		n, err = u.read(f, b)
		all = append(all, b[:n]...)
	}
	if err == io.EOF {
		err = nil
	}
	if i := bytes.Index(all[:min(len(all), 400)], []byte("data")); i > 0 {
		n := int(binary.LittleEndian.Uint32(all[i+4:]))
		all = all[i+8:]
		all = all[:min(n, len(all))]
	}
	return all, err
}

// ours says whether Engine has the WAV of play_along.go under file, and not the song's own file.
func ours(file string) bool {
	b, _ := os.ReadFile(file)
	return bytes.Contains(b[:min(200, len(b))], []byte(alongWAVMark))
}

func (u *alongUnit) states() (n map[uint32]int, busy uint32) {
	n = map[uint32]int{}
	for i := range u.page.head.slots {
		n[atomic.LoadUint32(&u.page.head.slots[i].state)]++
	}
	return n, atomic.LoadUint32(&u.page.head.busy)
}

func (u *alongUnit) kept(name string, song []byte) {
	u.Helper()
	tr := providers.Track{ID: "/music/" + name, Provider: "webdav"}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if p := u.s.jobs.File(tr); p != "" {
			if b, err := os.ReadFile(p); err != nil || !bytes.Contains(b, song[44:]) {
				u.Fatalf("the song that is kept is not the source's: %v, %d bytes", err, len(b))
			}
			return
		}
		if time.Now().After(end) {
			u.Fatal("the song was not kept")
		}
	}
}

// The song takes four seconds to come in. The deck has it after a second or so and plays, to the last sample, what the finished file has;
// the same goes for the file that is kept. With the feature off the deck waits for the last byte as before.
func TestAlongADeckHasASongBeforeItIsWhole(t *testing.T) {
	song := noiseWAV(12, 1)
	for _, off := range []bool{false, true} {
		t.Run(fmt.Sprint("off=", off), func(t *testing.T) {
			u := newAlongUnit(t, newAlongLine(t, float64(len(song))/4, map[string][]byte{"one.wav": song}))
			if off {
				u.off = []string{"play-along"}
			}
			file, took, err := u.load(u.row("one.wav"))
			if err != nil {
				t.Fatal(err)
			}
			t.Log("the deck has it after", took)
			if off == ours(file) || off != (took > 3900*time.Millisecond) || !off && took > 2500*time.Millisecond {
				t.Fatalf("the deck has it after %v of 4 s, our WAV: %v", took, ours(file))
			}
			st, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			sound, err := u.plays(file)
			if err != nil || !bytes.HasPrefix(sound, song[44:]) || !off && len(sound) != len(song)-44 {
				t.Fatalf("the deck plays something else: %d of %d bytes, %v", len(sound), len(song)-44, err)
			}
			if after, err := os.Stat(file); err != nil || after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) {
				t.Fatalf("Engine's file: %d bytes of %v, then %d of %v", st.Size(), st.ModTime(), after.Size(), after.ModTime())
			}
			u.kept("one.wav", song)
			var left []string
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if left, _ = filepath.Glob(filepath.Join(u.dir, ".enginex-*")); len(left) == 0 {
					break
				}
			}
			if _, busy := u.states(); len(left) > 0 || busy != 0 {
				t.Fatalf("left behind: %v, busy %d", left, busy)
			}
			if n := u.line.asked.Load(); n != 1 {
				t.Fatal(n, "downloads")
			}
		})
	}
}

// Whatever a deck cannot have early it gets as before: the source's own file, whole.
func TestAlongIsNotForEverySong(t *testing.T) {
	song := noiseWAV(6, 2)
	endless := slices.Clone(song) // a head that does not say how long it is
	binary.LittleEndian.PutUint32(endless[40:], 0xffffffff)
	binary.LittleEndian.PutUint32(endless[4:], 0xffffffff)
	for name, change := range map[string]func(u *alongUnit){
		"a fast line":      func(u *alongUnit) { u.line.set(func() { u.line.rate = 1e9 }) },
		"no length":        func(u *alongUnit) { u.line.set(func() { u.line.songs["one.wav"] = endless }) },
		"no room":          func(*alongUnit) { freeBytes = func(string) (int64, bool) { return 1 << 20, true } },
		"no page":          func(*alongUnit) { _ = os.Remove(alongPagePath) },
		"another Engine's": func(u *alongUnit) { u.pid++ },
		"no Engine":        func(u *alongUnit) { u.pid = 0 },
		"no decoder": func(*alongUnit) {
			alongDecode = func(context.Context, io.Reader, func(int)) (alongDecoder, error) { return nil, errors.New("not there") }
		},
		"Engine's file is not found": func(u *alongUnit) { alongFind, u.dir = 20*time.Millisecond, u.TempDir() },
	} {
		t.Run(name, func(t *testing.T) {
			u := newAlongUnit(t, newAlongLine(t, float64(len(song))/2, map[string][]byte{"one.wav": song}))
			change(u)
			file, took, err := u.load(u.row("one.wav"))
			if err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(file)
			if !bytes.Contains(got, song[44:]) || ours(file) {
				t.Fatalf("after %v the deck has %d bytes, our WAV: %v", took, len(got), ours(file))
			}
			if name == "a fast line" && took > time.Second || took > 4*time.Second {
				t.Fatalf("%v", took)
			}
			if n, busy := u.states(); busy != 0 || n[alongComes] != 0 {
				t.Fatalf("the page has it: %v", n)
			}
		})
	}
}

// The line is cut when the deck plays already, and the download begins anew. The deck hears nothing of it.
func TestAlongALineThatIsCutGoesOnUnderADeck(t *testing.T) {
	song := noiseWAV(12, 3)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song}))
	u.line.set(func() { u.line.cut = len(song) * 2 / 3 })
	file, _, err := u.load(u.row("one.wav"))
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	sound, err := u.plays(file)
	if err != nil || !bytes.Equal(sound, song[44:]) || u.line.asked.Load() < 2 {
		t.Fatalf("%d of %d bytes after %d downloads, %v", len(sound), len(song)-44, u.line.asked.Load(), err)
	}
	u.kept("one.wav", song)
}

// After the cut the server has another file under that name. Its sound is not put behind the first one's: the song breaks off, a read of the
// rest fails instead of waiting or giving silence, and the next load gets the new file.
func TestAlongAnotherFileAfterTheCutIsNotMixedIn(t *testing.T) {
	song, other := noiseWAV(12, 4), noiseWAV(12, 5)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song}))
	u.line.set(func() { u.line.cut = len(song) * 2 / 3 })
	id := u.row("one.wav")
	file, _, err := u.load(id)
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	f, err := os.Open(file) // the deck has it open
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	u.line.set(func() { u.line.songs["one.wav"] = other })
	var sound []byte
	endsWithin(t, 20*time.Second, "the deck", func() { sound, err = u.playsOpen(f) })
	if err != errHookEIO || len(sound) < len(song)/4 || !bytes.HasPrefix(song[44:], sound) {
		t.Fatalf("%d bytes, %v", len(sound), err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("the half song keeps Engine's name:", err)
	}
	u.kept("one.wav", other)
	again, _, err := u.load(id)
	if err != nil {
		t.Fatal(err)
	}
	if sound, err = u.plays(again); err != nil || !bytes.HasPrefix(sound, other[44:]) {
		t.Fatalf("the next load: %d bytes, %v", len(sound), err)
	}
}

// The line is gone for good while a deck plays: it is asked for again for a while, then the song breaks off.
func TestAlongALineThatIsGoneBreaksTheSongOff(t *testing.T) {
	song := noiseWAV(12, 6)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song}))
	u.line.set(func() { u.line.cut = len(song) * 2 / 3 })
	id := u.row("one.wav")
	file, _, err := u.load(id)
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	u.line.set(func() { delete(u.line.songs, "one.wav") }) // "not found" from now on
	x := u.s.along.playing(file)
	if x == nil {
		t.Fatal("nothing plays")
	}
	time.Sleep(3 * time.Second)
	if closed(x.laid) || len(u.s.along.troubles()) != 0 || u.s.along.troubles() == nil { // a song comes in, and has no trouble
		t.Fatal("given up at once", u.s.along.troubles())
	}
	row := strconv.FormatInt(id, 10)
	for _, ahead := range []uint32{0, 500} { // the hook: the deck is there. Its time can be a moment ahead of the one read here
		atomic.StoreUint32(&u.page.head.slots[x.place].waited, uint32(monotonicMillis())+ahead)
		if got := u.s.along.troubles(); got[row] != "waits" || len(got) != 1 {
			t.Fatal("the deck's screen:", ahead, got)
		}
	}
	x.stop() // alongPatience is over
	<-x.laid
	x.mu.Lock()
	lost := x.lost
	x.mu.Unlock()
	if !lost {
		t.Fatal("it is not called lost")
	}
	u.line.set(func() { u.line.songs["one.wav"] = song }) // the server is back, and the DJ loads the song again at once
	if again, took, err := u.load(id); err != nil || !ours(again) || took > 2500*time.Millisecond {
		t.Fatal("the same song again:", err, ours(again), took)
	}
	endsWithin(t, 10*time.Second, "the deck", func() { _, err = u.playsOpen(f) })
	if err != errHookEIO {
		t.Fatal(err)
	}
}

// The patience with a line counts from the last byte, whatever has waited for it: a download that ends after it has waited that long itself is the last.
func TestAlongPatienceIsCountedOnce(t *testing.T) {
	song := noiseWAV(12, 31)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song}))
	alongPatience = 1500 * time.Millisecond
	u.line.held.Store(int32(len(song) / 3)) // the last third does not come
	file, _, err := u.load(u.row("one.wav"))
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	x := u.s.along.playing(file)
	if x == nil {
		t.Fatal("nothing plays")
	}
	for end := time.Now().Add(10 * time.Second); time.Since(x.src.look()) < alongPatience+200*time.Millisecond; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("bytes still come")
		}
	}
	if closed(x.laid) {
		t.Fatal("it was given up while the download still waited")
	}
	u.line.set(func() { delete(u.line.songs, "one.wav") })
	start := time.Now()
	u.line.CloseClientConnections()
	select {
	case <-x.laid:
	case <-time.After(10 * time.Second):
		t.Fatal("it does not end")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("it has waited for the line once more: %v", took)
	}
}

func TestAlongSilentDownloadEndsAtTheLastNewByte(t *testing.T) {
	song := noiseWAV(12, 32)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song}))
	u.line.held.Store(int32(len(song) / 3))
	file, _, err := u.load(u.row("one.wav"))
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	x := u.s.along.playing(file)
	if x == nil {
		t.Fatal("nothing plays")
	}
	// The connection is still open. No try has brought more of the file in 91 seconds.
	x.src.mu.Lock()
	x.src.most, x.src.grew = int64(len(song)-int(u.line.held.Load())), time.Now().Add(-91*time.Second)
	x.src.mu.Unlock()
	select {
	case <-x.laid:
		if x.err == nil {
			t.Fatal("silent download finished without an error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the open connection outlived the last new byte by over 90 seconds")
	}
}

// Two decks of the unit load the same song while it comes in: it comes in once, and both have the same file.
func TestAlongTwoDecksTakeTheSong(t *testing.T) {
	song := noiseWAV(12, 7)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/4, map[string][]byte{"one.wav": song}))
	id := u.row("one.wav")
	one, _, err := u.load(id)
	if err != nil || !ours(one) {
		t.Fatal(err, ours(one))
	}
	f, err := os.Open(one)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_ = os.Remove(one) // the hook does this before Engine empties the file (pal_opening)
	two, took, err := u.load(id)
	if err != nil || !ours(two) || took > time.Second {
		t.Fatal(err, ours(two), took)
	}
	a, _ := f.Stat()
	if b, err := os.Stat(two); err != nil || !os.SameFile(a, b) {
		t.Fatal("two files", err)
	}
	for _, play := range []func() ([]byte, error){func() ([]byte, error) { return u.playsOpen(f) }, func() ([]byte, error) { return u.plays(two) }} {
		if sound, err := play(); err != nil || !bytes.Equal(sound, song[44:]) {
			t.Fatalf("%d bytes, %v", len(sound), err)
		}
	}
	if n := u.line.asked.Load(); n != 1 {
		t.Fatal(n, "downloads")
	}
}

// Ten songs at once: two come along, the others come whole, and every deck plays its own.
func TestAlongTenSongsAtOnce(t *testing.T) {
	songs := map[string][]byte{}
	for i := range 10 {
		songs[fmt.Sprintf("%d.wav", i)] = noiseWAV(6, uint64(100+i))
	}
	u := newAlongUnit(t, newAlongLine(t, float64(len(songs["0.wav"]))/2.5, songs))
	var wg sync.WaitGroup
	var along atomic.Int32
	for name, song := range songs {
		id := u.row(name)
		wg.Add(1)
		go func() {
			defer wg.Done()
			file, _, err := u.load(id)
			if err != nil {
				t.Error(name, err)
				return
			}
			if ours(file) {
				along.Add(1)
			}
			if sound, err := u.plays(file); err != nil || !bytes.HasPrefix(sound, song[44:]) {
				t.Errorf("%s: %d bytes, %v", name, len(sound), err)
			}
		}()
	}
	wg.Wait()
	if n := along.Load(); n < 1 || n > alongMost {
		t.Fatalf("%d songs came along", n)
	}
	for name, song := range songs {
		u.kept(name, song)
	}
}

// Engine ends (a restart, a crash) while a song comes in, and another one starts. The song goes on coming in for the unit; nothing of it
// stands in the new Engine's page, and its next load is as every load.
func TestAlongAnotherEngineStarts(t *testing.T) {
	song := noiseWAV(12, 8)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song, "two.wav": noiseWAV(12, 9)}))
	id := u.row("one.wav")
	if file, _, err := u.load(id); err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	u.engine(os.Getppid())
	if file, _, err := u.load(u.row("two.wav")); err != nil || !ours(file) {
		t.Fatal("the new Engine:", err, ours(file))
	}
	if n, _ := u.states(); n[alongComes] != 1 {
		t.Fatal("the new Engine's page:", n)
	}
	u.kept("one.wav", song)
	file, _, err := u.load(id)
	if err != nil {
		t.Fatal(err)
	}
	if sound, err := u.plays(file); err != nil || !bytes.HasPrefix(sound, song[44:]) {
		t.Fatalf("%d bytes, %v", len(sound), err)
	}
}

// This service ended while a deck played a song that came in. The next run says that the rest will not come, takes Engine's name off the
// half song, and takes away what else is left.
func TestAlongAnotherRunOfTheService(t *testing.T) {
	u := newAlongUnit(t, newAlongLine(t, 1e6, nil))
	if err := os.MkdirAll(u.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	letters := strings.Repeat("ab", 20)
	name := filepath.Join(u.dir, letters+".mp3")
	for _, f := range []string{name, filepath.Join(u.dir, ".enginex-0011.coming"), filepath.Join(u.dir, strings.Repeat("cd", 20)+".mp3")} {
		if err := os.WriteFile(f, make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := os.Stat(name)
	if u.page.take(st, letters, 100, st.Size(), 4) != 0 {
		t.Fatal("no place")
	}
	next := &alongSongs{s: u.s}
	next.sweep()
	next.mu.Lock()
	page := next.livePage()
	next.mu.Unlock()
	if n, _ := u.states(); page == nil || n[alongBroken] != 1 || n[alongComes] != 0 {
		t.Fatal("the page:", page, n)
	}
	left, _ := os.ReadDir(u.dir)
	if len(left) != 1 || !strings.HasPrefix(left[0].Name(), "cdcd") {
		t.Fatal("left:", left)
	}
}

// A page or a program that is not this unit's Engine gets the song's own file, whole, also while a deck has it already.
func TestAlongIsForEngineAlone(t *testing.T) {
	song := noiseWAV(6, 13)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/2.5, map[string][]byte{"one.wav": song}))
	id := u.row("one.wav")
	if file, _, err := u.load(id); err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	resp, err := asksAs("Mozilla/5.0", fmt.Sprintf("%s/v1/stream/%d.mp3", u.gw.URL, id))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != 200 || !bytes.Equal(b, song) {
		t.Fatalf("%d, %d bytes, %v", resp.StatusCode, len(b), err)
	}
}

// The hook says how many of the decks' readers it knows. Before it knows two, or once it has met one that it does not know, a song comes whole: such a
// reader would wait for a missing part, and its deck be silent. A song that is on a deck then comes in to its end.
func TestAlongOnlyForReadersThatTheHookKnows(t *testing.T) {
	song := noiseWAV(6, 13)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/1.5, map[string][]byte{"one.wav": song, "two.wav": song, "three.wav": song}))
	one, two, three := u.row("one.wav"), u.row("two.wav"), u.row("three.wav")
	readers := func(n uint32) {
		if unsafe.Offsetof(u.page.head.streamers) != 16 {
			t.Fatal("play_along.h has it at 16")
		}
		atomic.StoreUint32(&u.page.head.streamers, n)
	}
	for n := range uint32(2) {
		readers(n)
		if file, _, err := u.load(one); err != nil || ours(file) {
			t.Fatal(n, err, ours(file))
		}
	}
	readers(2)
	file, _, err := u.load(two)
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	readers(1<<31 + 1) // and another one has been counted since
	if file, _, err := u.load(three); err != nil || ours(file) {
		t.Fatal(err, ours(file))
	}
	u.kept("two.wav", song)
	if n, _ := u.states(); n[alongBroken] != 0 {
		t.Fatal("the song on the deck was broken off")
	}
}

// Nobody comes for a song that is ready, because another one was loaded: it is not laid down to its end, and is kept all the same.
func TestAlongASongThatNobodyComesFor(t *testing.T) {
	song := noiseWAV(12, 10)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song}))
	ref := trackRef{track: providers.Track{ID: "/music/one.wav", Title: "one", Provider: "webdav"}}
	_, x, err := u.s.along.fetch(t.Context(), ref)
	if err != nil || x == nil {
		t.Fatal(err)
	}
	x.mu.Lock()
	x.asked = time.Now().Add(-time.Minute)
	x.mu.Unlock()
	endsWithin(t, 2*time.Second, "the WAV", func() { <-x.laid })
	if u.s.along.coming(ref) != nil {
		t.Fatal("it is still offered")
	}
	u.kept("one.wav", song)
}

// A line that is too slow for the deck to stay behind it: before Engine would get an error, after fifty seconds, it gets what is there.
func TestAlongBeforeEngineGivesUp(t *testing.T) {
	song := noiseWAV(12, 12)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/14, map[string][]byte{"one.wav": song}))
	ref := trackRef{track: providers.Track{ID: "/music/one.wav", Title: "one", Provider: "webdav"}}
	ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
	defer stop()
	start := time.Now()
	path, x, err := u.s.along.fetch(ctx, ref)
	if took := time.Since(start); err != nil || x == nil || path != "" || took < 3900*time.Millisecond || took > 5500*time.Millisecond {
		t.Fatalf("after %v: %q, %v, %v", took, path, x != nil, err)
	}
	short, stop := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer stop()
	if _, x, err := u.s.along.fetch(short, trackRef{track: providers.Track{ID: "/music/none.wav", Title: "none", Provider: "webdav"}}); x != nil || err == nil {
		t.Fatal("a song of which nothing is there:", err)
	}
}

func TestAlongOtherFileErrorPrecedesEOF(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.mp3")
	newPath := filepath.Join(dir, "new.mp3")
	old := bytes.Repeat([]byte("a"), 100_000)
	if err := os.WriteFile(oldPath, old, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, bytes.Repeat([]byte("b"), 100_000), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newAlongSource()
	a.comes(oldPath, 300_000)
	r := a.reader(t.Context())
	buf := make([]byte, 100_000)
	if n, err := r.Read(buf); n != len(buf) || err != nil {
		t.Fatalf("first read %d %v", n, err)
	}
	a.comes(newPath, 100_000)
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, errAlongOther) {
		t.Fatalf("retry result=%v, want errAlongOther", err)
	}
}

// A DJ changes their mind twice: the song was let go of, and is loaded again while its download still runs. The deck does not wait for the
// last byte, and nothing is downloaded a second time.
func TestAlongASongThatIsWantedAgain(t *testing.T) {
	song := noiseWAV(12, 10)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/12, map[string][]byte{"one.wav": song}))
	id := u.row("one.wav")
	for i := range 3 {
		file, took, err := u.load(id)
		if err != nil || !ours(file) || took > 6*time.Second {
			t.Fatal(i, err, ours(file), took)
		}
		x := u.s.along.playing(file)
		if x == nil {
			t.Fatal(i, "it is whole already")
		}
		if i == 2 {
			sound, err := u.plays(file)
			if err != nil || !bytes.Equal(sound, song[44:]) {
				t.Fatalf("%d of %d bytes, %v", len(sound), len(song)-44, err)
			}
			break
		}
		x.unload(map[int64]bool{}, time.Now())
		x.unload(map[int64]bool{}, time.Now().Add(time.Minute)) // no deck has had it for so long
		endsWithin(t, 2*time.Second, "the WAV", func() { <-x.laid })
	}
	if n := u.line.asked.Load(); n != 1 {
		t.Fatal(n, "downloads")
	}
	u.kept("one.wav", song)
}

// A song that was let go of and one that comes in anew have the same name in Engine's folder: whoever asks for the file means the one that comes in.
func TestAlongTheSongThatComesInIsTheOneMeant(t *testing.T) {
	old, now := &alongSong{names: []string{"/d/a.mp3"}, lost: true}, &alongSong{names: []string{"/d/a.mp3"}}
	for range 40 { // a map has no order
		a := &alongSongs{songs: map[string]*alongSong{"old": old, "now": now}}
		if a.playing("/d/a.mp3") != now {
			t.Fatal("the one that is over")
		}
	}
	if a := (&alongSongs{songs: map[string]*alongSong{"old": old}}); a.playing("/d/a.mp3") != old {
		t.Fatal("it is known no more that its rest did not come")
	}
}

// The DJ loads other songs one after the other while they come in. The ones that no deck has any more make room.
func TestAlongSongsThatNoDeckHasMakeRoom(t *testing.T) {
	u := newAlongUnit(t, newAlongLine(t, 1e6, nil))
	ctx, stop := context.WithCancel(t.Context())
	x := &alongSong{names: []string{"x"}, ids: []int64{7}, laid: make(chan struct{}), laying: ctx, noMore: stop}
	now := time.Now()
	x.unload(map[int64]bool{7: true}, now)
	x.unload(nil, now.Add(20*time.Second)) // nobody knows what the decks have
	x.unload(map[int64]bool{8: true}, now.Add(24*time.Second))
	if ctx.Err() != nil {
		t.Fatal("it was let go of too early")
	}
	x.unload(map[int64]bool{8: true}, now.Add(26*time.Second))
	if ctx.Err() == nil {
		t.Fatal("it goes on for nobody")
	}
	a, sh := u.s.along, u.s.shadow
	if a.onDecks() != nil {
		t.Fatal("nothing was said yet")
	}
	for _, c := range []struct {
		decks []deckState
		ago   time.Duration
		want  map[int64]bool
	}{
		{[]deckState{{Net: "streaming://TIDAL/Track/2000000007"}, {streamURI: "streaming://TIDAL/Track/2000000008", Net: "/x"}}, 0, map[int64]bool{2000000007: true, 2000000008: true}},
		{[]deckState{{Path: "/media/STICK/a.mp3"}}, 0, map[int64]bool{}},
		{[]deckState{{Path: filepath.Join(sh.dataRoot, "downloads/TIDAL", strings.Repeat("ab", 20)+".mp3")}}, 0, nil},
		{[]deckState{{}}, 0, nil},
		{[]deckState{{Path: "/media/STICK/a.mp3"}}, 3 * time.Second, nil},
	} {
		sh.mu.Lock()
		sh.own, sh.ownAt = c.decks, time.Now().Add(-c.ago)
		sh.mu.Unlock()
		if got := a.onDecks(); !maps.Equal(got, c.want) || (got == nil) != (c.want == nil) {
			t.Errorf("%+v, %v ago: %v, want %v", c.decks, c.ago, got, c.want)
		}
	}
}

func TestAlongWhenADeckCanHaveTheSong(t *testing.T) {
	for _, c := range []struct {
		have, total, perSecond float64
		missing                int64
		want                   bool
		why                    string
	}{
		{2.4, 180, 1e9, 1000, false, "a fast line, too little sound"},
		{2.5, 180, 100e3, 7e6, true, "7 MB at 100 KB/s are there after 88 s of a song of 180"},
		{2.5, 180, 40e3, 7e6, false, "at 40 KB/s after 219 s"},
		{60, 180, 40e3, 4.6e6, true, "a minute later after 144 s"},
		{60, 180, 40e3, 5.3e6, false, "but not after 165: it may play a tenth faster than it is"},
		{170, 180, 0, 1e6, false, "nobody knows how fast the line is"},
		{170, 180, 0, 0, true, "all is here but not laid down yet"},
		{180, 180, 0, 0, true, "all is here"},
		{1.5, 3, 1e6, 1000, true, "a jingle"},
	} {
		if got := alongAhead(c.have, c.total, c.perSecond, c.missing); got != c.want {
			t.Errorf("%s: %v", c.why, got)
		}
	}
}

// What a deck of ours plays while it comes in, everybody else of this service leaves alone or waits for.
func TestAlongOthersWaitForTheWholeSong(t *testing.T) {
	song := noiseWAV(12, 11)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/2.5, map[string][]byte{"one.wav": song}))
	file, _, err := u.load(u.row("one.wav"))
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if err := u.s.along.hold(ctx, file); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("it did not wait:", err)
	}
	if err := u.s.along.hold(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(file); err != nil || !bytes.HasPrefix(b[alongWAVHead:], song[44:]) {
		t.Fatal("not whole", err)
	}
	if err := u.s.along.hold(ctx, file); err != nil {
		t.Fatal("a whole song is waited for:", err)
	}
}

func TestAlongTheSamplesAreTheDecodersOwn(t *testing.T) {
	le := binary.LittleEndian
	in := []float32{0, 1, -1, 1.5, -1.5, float32(math.NaN()), 12345.0 / (1 << 15), -1, 5.0 / (1 << 23)}
	var raw []byte
	for _, v := range in {
		raw = le.AppendUint32(raw, math.Float32bits(v))
	}
	x := &alongSong{head: analyzer.ComingHead{Channels: 1}, frame: 2}
	out := x.samples(make([]byte, 2*len(in)), raw)
	var got []int16
	for i := range in {
		got = append(got, int16(le.Uint16(out[2*i:])))
	}
	if !slices.Equal(got, []int16{0, 32767, -32768, 32767, -32768, 0, 12345, -32768, 0}) {
		t.Error("16 bit:", got)
	}
	x.frame = 3
	out = x.samples(make([]byte, 3*len(in)), raw)
	var wide []int32
	for i := range in {
		wide = append(wide, int32(uint32(out[3*i])<<8|uint32(out[3*i+1])<<16|uint32(out[3*i+2])<<24)>>8)
	}
	if !slices.Equal(wide, []int32{0, 1<<23 - 1, -1 << 23, 1<<23 - 1, -1 << 23, 0, 12345 << 8, -1 << 23, 5}) {
		t.Error("24 bit:", wide)
	}
	x.frame = 4
	if !bytes.Equal(x.samples(nil, raw), raw) {
		t.Error("floating point is changed")
	}
}

// Engine's reader of tags goes by the file's name. It looks for the first MPEG frame that another one follows, or for the first block of a
// FLAC, through the whole file if need be, and then at the last bytes. What it looks for is in the first KB, and says what the song is.
func TestAlongEnginesTagReaderDoesNotReadTheSong(t *testing.T) {
	be := binary.BigEndian
	for _, rate := range []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000} {
		for channels := 1; channels <= 2; channels++ {
			const ms, size = 200_000, 8_000_000
			b := alongTags(analyzer.ComingHead{Format: "mp3", Rate: rate, Channels: channels, Frames: int64(rate) * ms / 1000}, size)
			if len(b) < 24 || len(b) > alongTagRoom {
				t.Fatal(rate, len(b))
			}
			// TagLib 2.0.1, MPEG::Header and MPEG::Properties
			version, layer := b[1]>>3&3, b[1]>>1&3
			rates := map[byte][]int{3: {44100, 48000, 32000}, 2: {22050, 24000, 16000}, 0: {11025, 12000, 8000}}[version]
			samples, bitrate := 576, 8
			if version == 3 {
				samples, bitrate = 1152, 32
			}
			if b[0] != 0xff || b[1]>>5 != 7 || layer != 1 || b[2]>>4 != 1 || rates[b[2]>>2&3] != rate || (b[3]>>6 == 3) != (channels == 1) {
				t.Fatalf("%d: % x", rate, b[:4])
			}
			next := samples * bitrate * 125 / rate
			if len(b) != next+4 || be.Uint32(b)&0xfffe0c00 != be.Uint32(b[next:])&0xfffe0c00 {
				t.Fatalf("%d: no frame after %d bytes: % x", rate, next, b)
			}
			at := bytes.Index(b[:next], []byte("Xing"))
			if at < 0 || at+16 > next || b[at+7]&3 != 3 {
				t.Fatal(rate, "no length in the frame")
			}
			got := float64(be.Uint32(b[at+8:])) * float64(samples) * 1000 / float64(rate)
			if math.Abs(got-ms) > 80 || be.Uint32(b[at+12:]) != size {
				t.Fatal(rate, got, "ms", be.Uint32(b[at+12:]), "bytes")
			}
		}
	}
	b := alongTags(analyzer.ComingHead{Format: "flac", Rate: 96000, Channels: 2, Bits: 24, Frames: 96000 * 7000}, 1)
	if len(b) != 4+4+34 || len(b) > alongTagRoom || string(b[:4]) != "fLaC" || b[4] != 0x80 || b[7] != 34 {
		t.Fatalf("% x", b)
	}
	if v := be.Uint64(b[18:]); v>>44 != 96000 || v>>41&7 != 1 || v>>36&31 != 23 || v&(1<<36-1) != 96000*7000 {
		t.Fatalf("the FLAC's first block: %x", v)
	}
	if alongTags(analyzer.ComingHead{Format: "wav", Rate: 44100, Channels: 2, Bits: 16}, 1) != nil {
		t.Fatal("a WAV needs none")
	}

	song := noiseWAV(20, 3)
	u := newAlongUnit(t, newAlongLine(t, float64(len(song))/8, map[string][]byte{"one.wav": song}))
	file, _, err := u.load(u.row("one.wav"))
	if err != nil || !ours(file) {
		t.Fatal(err, ours(file))
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	x := u.s.along.playing(file)
	if x == nil {
		t.Fatal("it is whole already")
	}
	if tail := u.page.head.slots[x.place].tail; int64(tail) != st.Size()-alongWAVEnd {
		t.Fatal("the hook lets a look at the end wait:", tail, st.Size())
	}
	if s := &u.page.head.slots[x.place]; s.frame != 4 || int64(s.sound) != alongWAVHead {
		t.Fatal("a sample's bytes, and where the sound begins:", s.frame, s.sound)
	}
	end := make([]byte, alongWAVEnd)
	if _, err := f.ReadAt(end, st.Size()-alongWAVEnd); err != nil || string(end[:4]) != "enxs" || int64(binary.LittleEndian.Uint32(end[4:])) != alongWAVEnd-8 {
		t.Fatalf("%v % x", err, end[:8])
	}
	head := make([]byte, alongWAVHead)
	if _, err := f.ReadAt(head, 0); err != nil {
		t.Fatal(err)
	}
	// every chunk leads to the next one, and the last to the file's end
	le, at, names := binary.LittleEndian, int64(12), ""
	for at < st.Size() {
		var h [8]byte
		if _, err := f.ReadAt(h[:], at); err != nil {
			t.Fatal(err)
		}
		names += string(h[:4]) + " "
		n := int64(le.Uint32(h[4:]))
		at += 8 + n + n&1
	}
	if names != "fmt  enxs data enxs " || at != st.Size() || int64(le.Uint32(head[4:])) != st.Size()-8 {
		t.Fatal(names, at, st.Size())
	}
}

func TestAlongTwoSongsTakeDifferentPlaces(t *testing.T) {
	p := &alongPage{head: &alongHead{streamers: 4}}
	var songs [2]os.FileInfo
	for i := range songs {
		file := filepath.Join(t.TempDir(), "song")
		if err := os.WriteFile(file, make([]byte, 4096), 0600); err != nil {
			t.Fatal(err)
		}
		songs[i], _ = os.Stat(file)
	}
	for range 10000 {
		start := make(chan struct{})
		var places [2]int
		var both sync.WaitGroup
		for i, song := range songs {
			both.Go(func() {
				<-start
				places[i] = p.take(song, "song", 1024, 4096, 4)
			})
		}
		close(start)
		both.Wait()
		if places[0] == places[1] || p.head.busy != 2 {
			t.Fatalf("two songs have places %v, busy %d", places, p.head.busy)
		}
		for _, i := range places {
			p.free(i)
		}
	}
}

func TestAlongBrokenSongStillOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song")
	if err := os.WriteFile(path, make([]byte, 4096), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	p := &alongPage{head: &alongHead{engine: uint32(os.Getpid()), streamers: 2}}
	i := p.take(st, "song", 1024, 4096, 4)
	p.end(i, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	close(done)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	x := &alongSong{page: p, place: i, lost: true, ctx: ctx, stop: stop, done: done, laid: done, ended: time.Now()}
	x.over(x.ended.Add(2 * alongStays))
	u := &alongUnit{page: p}
	if _, err := f.Seek(2048, 0); err != nil {
		t.Fatal(err)
	}
	if n, err := u.read(f, make([]byte, 256)); err != errHookEIO {
		t.Fatalf("open deck got %d bytes, %v after expiry", n, err)
	}
}

func TestAlongNewSongOwnsNameAndID(t *testing.T) {
	name := filepath.Join(t.TempDir(), "same.mp3")
	if err := os.WriteFile(name, []byte("new song"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := &alongSong{names: []string{name}, ids: []int64{7}, lost: true}
	newSong := &alongSong{names: []string{name}, ids: []int64{7}, asked: time.Now()}
	a := &alongSongs{songs: map[string]*alongSong{"old": old, "new": newSong}}
	old.a, newSong.a = a, a
	a.mu.Lock()
	newSong.mu.Lock()
	newSong.claim(name, 7)
	newSong.mu.Unlock()
	a.mu.Unlock()
	if len(old.names) != 0 || len(old.ids) != 0 {
		t.Fatalf("old song still owns name or ID: names=%v ids=%v", old.names, old.ids)
	}
	if got := a.playing(name); got != newSong {
		t.Fatalf("playing song = %p, want replacement %p", got, newSong)
	}
	if _, err := os.Stat(name); err != nil {
		t.Fatalf("replacement file was removed by old ownership: %v", err)
	}
}

func TestAlongHasDeckOnlyWhileSongIsWanted(t *testing.T) {
	for _, c := range []struct {
		name string
		left bool
		lost bool
		want bool
	}{
		{"on a deck", false, false, true},
		{"left every deck", true, false, false},
		{"lost from every deck", false, true, false},
		{"no deck name", false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := &alongSong{names: []string{"/downloads/song.mp3"}, left: c.left, lost: c.lost}
			if c.name == "no deck name" {
				x.names = nil
			}
			if got := x.hasDeck(); got != c.want {
				t.Fatalf("hasDeck() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestAlongWholeReplacementIsNotPlayedAsComing(t *testing.T) {
	name := filepath.Join(t.TempDir(), "same.mp3")
	old := &alongSong{lost: true}
	whole := &alongSong{names: []string{name}, whole: true}
	a := &alongSongs{songs: map[string]*alongSong{"old": old, "whole": whole}}
	if got := a.playing(name); got != nil {
		t.Fatalf("whole replacement selected as coming song: %p", got)
	}
	if err := a.hold(t.Context(), name); err != nil {
		t.Fatalf("whole replacement hold = %v", err)
	}
	whole.whole = false
	if got := a.playing(name); got != whole {
		t.Fatalf("coming replacement = %p, want %p", got, whole)
	}
}

func TestAlongBrokenPartialDrainsBeforeError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "partial.mp3")
	data := bytes.Repeat([]byte("a"), 200000)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a := newAlongSource()
	a.comes(path, 300000)
	r := a.reader(t.Context())
	buf := make([]byte, 100000)
	if n, err := r.Read(buf); n != len(buf) || err != nil {
		t.Fatalf("first read %d %v", n, err)
	}
	a.end(errors.New("line stopped"))
	if n, err := r.Read(buf); n != len(buf) || err != nil || !bytes.Equal(buf, data[100000:]) {
		t.Fatalf("partial read %d %v", n, err)
	}
	if _, err := r.Read(buf); err == nil || err.Error() != "line stopped" {
		t.Fatalf("terminal result %v", err)
	}
}
