package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// slowServer is a server with songs behind a line of some bytes a second. A song whose name begins with "stall" stops after 300 KB, "never" does
// not begin at all, "gone" is not there.
type slowServer struct {
	*httptest.Server
	songs map[string][]byte
	rate  int
	asked atomic.Int32
	now   atomic.Int32 // songs that the unit is getting
	most  atomic.Int32 // at the same time
	end   chan struct{}
}

func newSlowServer(t *testing.T, rate int, songs map[string][]byte) *slowServer {
	l := &slowServer{songs: songs, rate: rate, end: make(chan struct{})}
	l.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/music/")
		b := l.songs[name]
		if r.Method != http.MethodGet || b == nil {
			http.NotFound(w, r)
			return
		}
		l.asked.Add(1)
		if strings.HasPrefix(name, "never") {
			<-l.end
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		w.WriteHeader(200)
		start := time.Now()
		for at := 0; at < len(b); {
			n := min(16<<10, len(b)-at)
			if strings.HasPrefix(name, "stall") && at > 300<<10 {
				w.(http.Flusher).Flush()
				select {
				case <-l.end:
				case <-r.Context().Done():
				}
				return
			}
			if _, err := w.Write(b[at : at+n]); err != nil {
				return
			}
			at += n
			if l.rate > 0 {
				time.Sleep(time.Until(start.Add(time.Duration(float64(at) / float64(l.rate) * float64(time.Second)))))
			}
		}
	}))
	t.Cleanup(func() { close(l.end); endsWithin(t, 30*time.Second, "the music server", l.Server.Close) })
	return l
}

// line is the unit's end of it, which counts the songs that are coming in.
func (l *slowServer) line() *http.Client { return &http.Client{Transport: l} }

func (l *slowServer) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := l.Server.Client().Transport.RoundTrip(r)
	if err != nil || r.Method != http.MethodGet || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	for n := l.now.Add(1); ; {
		if most := l.most.Load(); n <= most || l.most.CompareAndSwap(most, n) {
			break
		}
	}
	resp.Body = &countedBody{ReadCloser: resp.Body, l: l}
	return resp, nil
}

type countedBody struct {
	io.ReadCloser
	l    *slowServer
	once sync.Once
}

func (b *countedBody) Close() error {
	b.once.Do(func() { b.l.now.Add(-1) })
	return b.ReadCloser.Close()
}

type cdjOnLink struct {
	*testing.T
	s    *Server
	st   prolink.ExportStatus
	nfs  *prolink.NFSClient
	ip   net.IP
	stop chan struct{}
	wg   sync.WaitGroup
}

// newCDJOnLink is a unit with songs behind a line, and a CDJ on its network. net3 is the third number of their addresses.
func newCDJOnLink(t *testing.T, net3 byte, line *slowServer, names ...string) *cdjOnLink {
	t.Helper()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 63, net3, 2), Port: 50002})
	if err != nil {
		t.Skip("no loopback network:", err)
	}
	t.Cleanup(func() { udp.Close() })
	jobs := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir(), AllowLossy: true, Media: line.line()}})
	t.Cleanup(func() { endsWithin(t, 30*time.Second, "the downloads", jobs.Close) })
	ip := net.IPv4(127, 63, net3, 1)
	at := ip.String() + ":0"
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), StreamDir: jobs.p.Deemix.DownloadDir, ProlinkExport: prolink.ExportConfig{AllowLinkOnly: true, IP: ip, MAC: net.HardwareAddr{2, 0, 0, 0, net3, 1}, Name: "EngineX SC6000",
		DBAddr: at, PortmapAddr: at, DiscoveryAddr: at, StatusAddr: at, BeatAddr: at, AnnounceAddr: ip.String() + ":9", ProbeDuration: 20 * time.Millisecond}}, jobs)
	t.Cleanup(func() { endsWithin(t, 30*time.Second, "the service", s.Close) })
	server := providers.NewSelfHostedProvider(providers.NASConfig{Protocol: "webdav", URL: line.URL + "/music", Enabled: true}, line.line())
	jobs.mu.Lock()
	jobs.selfHosted = func() *providers.SelfHostedProvider { return server }
	jobs.mu.Unlock()
	var songs []providers.Track
	for _, n := range names {
		songs = append(songs, providers.Track{ID: "/music/" + n, Title: strings.TrimSuffix(n, filepath.Ext(n)), Artist: "Mara", Provider: "webdav", DurationMS: 24000, BPM: 120, Key: "8A"})
	}
	songs = append(songs, providers.Track{ID: "77", Title: "Protected", Provider: "spotify"}, providers.Track{ID: "78", Title: "Preview", Provider: "soundcloud", PreviewOnly: true})
	s.cdjStreams.sources = func() []*cdjSource {
		return []*cdjSource{{id: "server-a", name: "My Server",
			lists: func(context.Context) ([]providers.Playlist, error) {
				return []providers.Playlist{{ID: "sets", Title: "Sets"}, {ID: "none", Title: "Nothing"}}, nil
			},
			tracks: func(_ context.Context, id string) ([]providers.Track, error) {
				if id != "sets" {
					return nil, nil
				}
				return songs, nil
			}}}
	}
	s.prolinkShareOn.Store(true)
	if err := s.prolinkExport.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	c := &cdjOnLink{T: t, s: s, ip: ip, stop: make(chan struct{})}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if c.st = s.prolinkExport.Status(); c.st.Number != 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no player number")
		}
	}
	hello := make([]byte, 0x36)
	copy(hello, "Qspt1WmJOL\x06\x00CDJ-3000")
	hello[0x20], hello[0x21], hello[0x23], hello[0x24], hello[0x25], hello[0x34], hello[0x35] = 1, 3, 0x36, 1, 1, 1, 0x64
	copy(hello[0x26:], []byte{2, 0, 0, 0, net3, 2, 127, 63, net3, 2})
	to, _ := net.ResolveUDPAddr("udp4", c.st.DiscoveryAddress)
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		for {
			_, _ = udp.WriteToUDP(hello, to)
			select {
			case <-c.stop:
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { close(c.stop); c.wg.Wait() })
	for end := time.Now().Add(10 * time.Second); c.st.DBAddress == ""; time.Sleep(10 * time.Millisecond) {
		if c.st = s.prolinkExport.Status(); time.Now().After(end) {
			t.Fatalf("the lists are not offered: %+v", c.st)
		}
	}
	c.nfs = &prolink.NFSClient{IP: ip, Portmap: c.st.PortmapPort, Timeout: 5 * time.Second}
	return c
}

func (c *cdjOnLink) browse() *cdjCaller {
	c.Helper()
	conn, err := net.Dial("tcp4", c.st.DBAddress)
	if err != nil {
		c.Fatal(err)
	}
	c.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(100 * time.Second))
	_, _ = conn.Write([]byte{0x11, 0, 0, 0, 1})
	if _, err := io.ReadFull(conn, make([]byte, 5)); err != nil {
		c.Fatal(err)
	}
	call := &cdjCaller{T: c.T, c: conn}
	if k, a := call.ask(0, 1, 0x14); k != 0 || len(a) != 2 {
		c.Fatalf("greeted with %04x %v", k, a)
	}
	return call
}

const cdjMenu, cdjLoad = 1<<24 | 1<<16 | 2<<8 | 1, 1<<24 | 8<<16 | 2<<8 | 1

// open goes to the list "Sets" and returns its songs by title.
func (c *cdjOnLink) open(call *cdjCaller) map[string]uint32 {
	c.Helper()
	find := func(rows [][]any, name string) uint32 {
		for _, r := range rows {
			if r[3] == name {
				return r[1].(uint32)
			}
		}
		c.Fatalf("no %q among %v", name, rows)
		return 0
	}
	shelf := find(call.rows(0x1105, cdjMenu, 0, 0, 1), "My Server")
	list := find(call.rows(0x1105, cdjMenu, 0, shelf, 1), "Sets")
	out := map[string]uint32{}
	for _, r := range call.rows(0x1105, cdjMenu, 0, list, 0) {
		out[r[3].(string)] = r[1].(uint32)
	}
	return out
}

// load is a CDJ that takes a song: where its file is and how long it is, "" when it cannot be loaded.
func (c *cdjOnLink) load(call *cdjCaller, id uint32) (path string, size uint32) {
	c.Helper()
	k, a := call.ask(0x2102, cdjLoad, id)
	if k == 0x4003 { // "unavailable", which a player shows as a song it cannot load
		return "", 0
	}
	if k != 0x4000 || a[1].(uint32) == 0 {
		c.Fatalf("a load is answered with %04x %v", k, a)
	}
	call.ask(0x3000, cdjLoad, 0, a[1].(uint32), 0, a[1].(uint32), 0xc, 1, 0)
	var rows [][]any
	for {
		k, a := call.hear()
		if k == 0x4201 {
			break
		}
		if rows = append(rows, a); len(rows) > 64 {
			c.Fatal("the rows about a song do not end")
		}
	}
	for _, r := range rows {
		if s, _ := r[3].(string); strings.HasPrefix(s, "/Contents/") {
			path, size = s, r[0].(uint32)
		}
	}
	return path, size
}

// A song that is not on the unit: it is in its list, the CDJ takes it, reads it from the start while it still comes in, and gets its
// waveform and its grid a little after the last byte. Another time it is on the unit.
func TestACDJTakesASongThatIsNotOnTheUnit(t *testing.T) {
	song := clickWAV(120, 24) // 2.1 MB
	line := newSlowServer(t, 1_000_000, map[string][]byte{"Low Tide.wav": song, "Second.wav": clickWAV(100, 4)})
	c := newCDJOnLink(t, 21, line, "Low Tide.wav", "Second.wav")
	call := c.browse()
	songs := c.open(call)
	if len(songs) != 2 || songs["Low Tide"] == 0 {
		t.Fatalf("a CDJ sees %v: the two open songs, and neither the protected one nor the preview", songs)
	}
	id := songs["Low Tide"]
	start := time.Now()
	path, size := c.load(call, id)
	answered := time.Since(start)
	if filepath.Base(path) != "Mara - Low Tide.wav" || int(size) != len(song) || answered > 2400*time.Millisecond {
		t.Fatalf("loaded %q, %d bytes, after %v", path, size, answered)
	}
	var first atomic.Int64
	got := &firstByte{at: &first}
	if _, err := c.nfs.FetchTo(context.Background(), "/B/", path, got, 1<<30); err != nil || !bytes.Equal(got.Bytes(), song) {
		t.Fatalf("the song: %d bytes of %d, %v", got.Len(), len(song), err)
	}
	sound, whole := time.Unix(0, first.Load()).Sub(start), time.Since(start)
	if sound > 1500*time.Millisecond || whole < 1500*time.Millisecond {
		t.Fatalf("the first sound after %v, all of it after %v: it was not read while it came in", sound, whole)
	}
	var wave time.Duration
	for wave == 0 && time.Since(start) < 40*time.Second {
		if k, a := call.ask(0x2c04, cdjLoad, id, binary.LittleEndian.Uint32([]byte("PWV7")), binary.LittleEndian.Uint32([]byte("2EX\x00"))); k == 0x4f02 && len(a) > 3 {
			if w, _ := a[3].([]byte); len(w) > 3*150*23 {
				wave = time.Since(start)
			}
		}
	}
	if wave == 0 {
		t.Fatal("no waveform")
	}
	t.Logf("after the tap: file known %v, first sound %v, whole song %v, waveform %v", answered.Round(time.Millisecond), sound.Round(time.Millisecond), whole.Round(time.Millisecond), wave.Round(time.Millisecond))
	asked := line.asked.Load()
	again := c.browse()
	if p, _ := c.load(again, id); p == "" {
		t.Fatal("the second time it cannot be loaded")
	}
	if n := line.asked.Load(); n != asked {
		t.Fatal("a song that is on the unit is fetched again")
	}
	// The other song of the opened list came ahead.
	for end := time.Now().Add(10 * time.Second); c.s.cdjStreams.song(songs["Second"]).path == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the songs of an opened list are not fetched ahead")
		}
	}
}

type firstByte struct {
	bytes.Buffer
	at *atomic.Int64
}

func (f *firstByte) Write(b []byte) (int, error) {
	if len(b) > 0 {
		f.at.CompareAndSwap(0, time.Now().UnixNano())
	}
	return f.Buffer.Write(b)
}

// Whatever goes wrong ends as a song that cannot be loaded, soon, and the song that another player reads does not wait for it.
func TestASongThatDoesNotComeCannotBeLoaded(t *testing.T) {
	good := clickWAV(120, 24)
	line := newSlowServer(t, 0, map[string][]byte{"never.wav": good, "stall.wav": good, "words.wav": []byte(strings.Repeat("this is no sound at all, ", 40)), "good.wav": good})
	c := newCDJOnLink(t, 22, line, "good.wav", "never.wav", "stall.wav", "words.wav", "gone.wav")
	c.s.cdjStreams.noAhead = true // so that nothing is on its way before it is taken
	call := c.browse()
	songs := c.open(call)
	if len(songs) != 5 {
		t.Fatal(songs)
	}
	for name, most := range map[string]time.Duration{"never": 3500 * time.Millisecond, "words": 2 * time.Second, "gone": 2 * time.Second} {
		start := time.Now()
		if path, _ := c.load(call, songs[name]); path != "" || time.Since(start) > most {
			t.Fatalf("%s: loaded %q after %v", name, path, time.Since(start))
		}
	}
	asked := line.asked.Load()
	if path, _ := c.load(call, songs["words"]); path != "" || line.asked.Load() != asked {
		t.Fatal("what was no song a moment ago is asked for again at once")
	}
	path, size := c.load(call, songs["stall"])
	if path == "" || int(size) != len(good) {
		t.Fatalf("a song that begins well: %q %d", path, size)
	}
	other, _ := c.load(c.browse(), songs["good"])
	done := make(chan error, 1)
	go func() {
		_, err := c.nfs.FetchTo(context.Background(), "/B/", path, io.Discard, 1<<30)
		done <- err
	}()
	time.Sleep(200 * time.Millisecond) // it waits for a byte that does not come
	start := time.Now()
	var got bytes.Buffer
	if _, err := c.nfs.FetchTo(context.Background(), "/B/", other, &got, 1<<30); err != nil || !bytes.Equal(got.Bytes(), good) {
		t.Fatalf("the other player's song: %d bytes, %v", got.Len(), err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the other player's song took %v beside one that stalls", took)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a song that stalls was read to its end")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the player waits for ever for a song that stalls")
	}
}

func (l *slowServer) sends(t *testing.T, n int32, why string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); l.now.Load() != n; time.Sleep(5 * time.Millisecond) { // half of the time that a song takes
		if time.Now().After(end) {
			t.Fatalf("%s: %d songs are coming in, not %d", why, l.now.Load(), n)
		}
	}
}

// A song on its way ends when nobody wants it any more: the CDJ went back out of the list, took another song, or left the link. One that a
// CDJ reads, or says that it has loaded, comes in to its end.
func TestASongThatNobodyWantsStopsComing(t *testing.T) {
	song := clickWAV(120, 24) // 2.1 MB
	files := map[string][]byte{}
	names := []string{"one.wav", "two.wav", "three.wav", "four.wav"}
	for _, n := range names {
		files[n] = song
	}
	line := newSlowServer(t, 200_000, files) // ten seconds for each
	c := newCDJOnLink(t, 24, line, names...)
	st := c.s.cdjStreams
	call := c.browse()

	songs := c.open(call)
	line.sends(t, 1, "the first song of an opened list")
	call.rows(0x1105, cdjMenu, 0, 0, 1)
	line.sends(t, 0, "the CDJ went back out of the list")

	c.open(call)
	line.sends(t, 1, "the list is open again")
	was := line.asked.Load()
	path, _ := c.load(call, songs["four"])
	if path == "" {
		t.Fatal("the song that the CDJ takes waits for one that is fetched ahead")
	}
	line.sends(t, 1, "the song that the CDJ takes comes in alone")
	if line.asked.Load() != was+1 {
		t.Fatalf("%d songs were asked for", line.asked.Load()-was)
	}
	st.mu.Lock()
	st.letGo = 700 * time.Millisecond
	st.mu.Unlock()
	line.sends(t, 1, "nobody reads the song, and the first of the list comes in its place") // four ended, one began
	for end := time.Now().Add(10 * time.Second); line.asked.Load() != was+2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a song that nobody reads is not let go of, or the list is not fetched ahead any more")
		}
	}

	if path, _ = c.load(call, songs["four"]); path == "" { // it is taken anew
		t.Fatal("a song that was let go of cannot be loaded any more")
	}
	var got bytes.Buffer
	if _, err := c.nfs.FetchTo(context.Background(), "/B/", path, &got, 1<<30); err != nil || !bytes.Equal(got.Bytes(), song) {
		t.Fatalf("a song that a CDJ reads was ended: %d bytes of %d, %v", got.Len(), len(song), err)
	}

	line.sends(t, 1, "the first of the list")
	st.mu.Lock()
	st.players = func() bool { return false }
	st.mu.Unlock()
	line.sends(t, 0, "the CDJ left the link")
	if n := line.most.Load(); n > 2 {
		t.Fatalf("%d songs came in at once", n)
	}

	// A CDJ that plays from its memory reads nothing for a while: it says what it has loaded, and the song comes on.
	f := &cdjFetch{ctx: context.Background()}
	(&cdjComing{f: f}).Held()
	if f.quiet() > time.Second {
		t.Fatal("a CDJ that has the song loaded does not count")
	}
}

// At most two songs come in at once, for all CDJs together. A third one waits for its place, and gets that of a song that nobody reads.
func TestAtMostTwoSongsComeInAtOnce(t *testing.T) {
	song := clickWAV(120, 24)
	files := map[string][]byte{}
	names := []string{"one.wav", "two.wav", "three.wav", "four.wav", "five.wav"}
	for _, n := range names {
		files[n] = song
	}
	line := newSlowServer(t, 700_000, files) // three seconds for each
	c := newCDJOnLink(t, 25, line, names...)
	songs := c.open(c.browse())
	read := make(chan string, 8)
	load := func(name string) bool {
		path, _ := c.load(c.browse(), songs[name])
		if path == "" {
			return false
		}
		go func() {
			var got bytes.Buffer
			_, err := c.nfs.FetchTo(context.Background(), "/B/", path, &got, 1<<30)
			if err != nil || !bytes.Equal(got.Bytes(), song) {
				read <- fmt.Sprintf("%s: %d bytes, %v", name, got.Len(), err)
				return
			}
			read <- ""
		}()
		return true
	}
	if !load("two") || !load("three") {
		t.Fatal("two CDJs cannot load two songs")
	}
	if load("four") { // both places are taken by songs that are read
		t.Log("the third one got a place in time")
	}
	for range 2 {
		endsWithin(t, 30*time.Second, "a song that a CDJ reads", func() {
			if bad := <-read; bad != "" {
				t.Error(bad)
			}
		})
	}
	if !load("four") {
		t.Fatal("the third song does not get the place of one that is whole")
	}
	st := c.s.cdjStreams
	st.mu.Lock()
	st.putBack = 100 * time.Millisecond
	st.mu.Unlock()
	if path, _ := c.load(c.browse(), songs["five"]); path == "" { // and nobody reads it
		t.Fatal("two places for two songs")
	}
	time.Sleep(200 * time.Millisecond)
	if !load("one") {
		t.Fatal("a song that nobody reads keeps the place of one that a CDJ takes")
	}
	for range 2 {
		endsWithin(t, 30*time.Second, "a song that a CDJ reads", func() {
			if bad := <-read; bad != "" {
				t.Error(bad)
			}
		})
	}
	if n := line.most.Load(); n != 2 {
		t.Fatalf("%d songs came in at once", n)
	}
}

// An AAC song whose table is spread over it cannot be read along: the CDJ gets it when it is whole, as a plain file. SoundCloud's are like that.
func TestACDJTakesAACThatComesInPieces(t *testing.T) {
	pieces, err := os.ReadFile("../deemixclient/testdata/pieces.mp4")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := deemixclient.NewPlainMP4(bytes.NewReader(pieces), int64(len(pieces)))
	if err != nil {
		t.Fatal(err)
	}
	want, err := io.ReadAll(io.NewSectionReader(plain, 0, plain.Size()))
	if err != nil {
		t.Fatal(err)
	}
	line := newSlowServer(t, 60_000, map[string][]byte{"one.m4a": pieces}) // 0.6 s
	c := newCDJOnLink(t, 26, line, "one.m4a")
	c.s.cdjStreams.noAhead = true
	call := c.browse()
	songs := c.open(call)
	path, size := c.load(call, songs["one"])
	if filepath.Base(path) != "Mara - one.m4a" || int64(size) != plain.Size() {
		t.Fatalf("loaded %q, %d bytes of %d", path, size, plain.Size())
	}
	var got bytes.Buffer
	if _, err := c.nfs.FetchTo(context.Background(), "/B/", path, &got, 1<<30); err != nil || !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("%d bytes of %d, %v", got.Len(), len(want), err)
	}
}

// Who gives way: a song that can be read along after letGo, one that cannot after four times that, because its CDJ was told to take it again;
// and for a third one only one of two, not the second as well while the first is still ending.
func TestWhichSongsGiveWay(t *testing.T) {
	b := newCDJBench(t, t.TempDir(), t.TempDir())
	c := b.c
	c.mu.Lock()
	defer c.mu.Unlock()
	add := func(id uint32, ext string, quiet time.Duration, turned bool) *cdjFetch {
		f := &cdjFetch{turn: make(chan struct{}), ext: ext, turned: turned}
		f.ctx, f.stop = context.WithCancel(context.Background())
		f.wanted.Store(time.Now().Add(-quiet).UnixNano())
		if turned {
			c.lists.turns++
		}
		c.lists.fetches[id] = f
		return f
	}
	stopped := func(f *cdjFetch) bool { return f.ctx.Err() != nil }

	c.lists.fetches = map[uint32]*cdjFetch{}
	along, whole := add(1, ".wav", cdjLetGo+time.Second, true), add(2, "", cdjLetGo+time.Second, true)
	c.dealLocked()
	if !stopped(along) || stopped(whole) {
		t.Fatalf("nobody wants it for %v: read along ended %v, not read along ended %v", cdjLetGo, stopped(along), stopped(whole))
	}
	whole.wanted.Store(time.Now().Add(-4*cdjLetGo - time.Second).UnixNano())
	if c.dealLocked(); !stopped(whole) {
		t.Fatal("a song that cannot be read along comes for ever")
	}

	c.lists.fetches, c.lists.turns = map[uint32]*cdjFetch{}, 0
	first, second, third := add(1, ".wav", 9*time.Second, true), add(2, ".wav", 5*time.Second, true), add(3, "", 0, false)
	for range 3 { // it is asked again and again until the first is over
		c.dealLocked()
	}
	if !stopped(first) || stopped(second) || third.turned {
		t.Fatalf("the first ended %v, the second %v, the third began %v", stopped(first), stopped(second), third.turned)
	}
	delete(c.lists.fetches, 1)
	c.lists.turns--
	if c.dealLocked(); !third.turned || stopped(second) {
		t.Fatal("the third one does not get the place")
	}
	c.lists.fetches = map[uint32]*cdjFetch{}
}

// A song that a CDJ let go of still comes in when one of our decks waits for it, and a deck that asks a moment later gets it too.
func TestALetGoSongStillComesForOurDeck(t *testing.T) {
	song := clickWAV(120, 5) // 441 KB
	line := newSlowServer(t, 600_000, map[string][]byte{"one.wav": song, "two.wav": song})
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir(), AllowLossy: true, Media: line.line()}})
	defer endsWithin(t, 30*time.Second, "the downloads", j.Close)
	server := providers.NewSelfHostedProvider(providers.NASConfig{Protocol: "webdav", URL: line.URL + "/music", Enabled: true}, line.line())
	j.selfHosted = func() *providers.SelfHostedProvider { return server }
	type got struct {
		path string
		err  error
	}
	for _, together := range []bool{true, false} {
		name := map[bool]string{true: "one.wav", false: "two.wav"}[together]
		tr := providers.Track{ID: "/music/" + name, Title: name, Artist: "Mara", Provider: "webdav"}
		ctx, stop := context.WithCancel(context.Background())
		cdj, deck := make(chan got, 1), make(chan got, 1)
		go func() {
			p, err := j.FetchOpen(ctx, "", tr, j.NASGen(), func(string, int64) {})
			cdj <- got{p, err}
		}()
		line.sends(t, 1, name)
		ask := func() {
			p, err := j.FetchNoImport(context.Background(), tr)
			deck <- got{p, err}
		}
		if together {
			go ask()
			time.Sleep(50 * time.Millisecond)
		}
		stop()
		endsWithin(t, 10*time.Second, "the CDJ's fetch", func() {
			if g := <-cdj; g.err == nil {
				t.Errorf("%s came for a CDJ that let go of it", name)
			}
		})
		if !together {
			go ask()
		}
		endsWithin(t, 20*time.Second, "the deck's song", func() {
			g := <-deck
			if b, err := os.ReadFile(g.path); g.err != nil || err != nil || len(b) < len(song) {
				t.Errorf("%s: %v %v, %d bytes", name, g.err, err, len(b))
			}
		})
	}
	if n := line.asked.Load(); n != 3 {
		t.Fatalf("%d requests: the shared song goes on, the other begins anew", n)
	}
}

// One of our decks and a CDJ load the same song, whoever is first: it comes in once, and the CDJ reads it along.
func TestOurDeckAndACDJLoadTheSameSong(t *testing.T) {
	song := clickWAV(120, 24) // 2.1 MB
	line := newSlowServer(t, 500_000, map[string][]byte{"deck.wav": song, "cdj.wav": song})
	c := newCDJOnLink(t, 27, line, "deck.wav", "cdj.wav")
	c.s.cdjStreams.noAhead = true
	call := c.browse()
	songs := c.open(call)
	for i, first := range []string{"deck", "cdj"} {
		deck := make(chan error, 1)
		load := func() {
			path, err := c.s.jobs.FetchNoImport(context.Background(), providers.Track{ID: "/music/" + first + ".wav", Title: first, Artist: "Mara", Provider: "webdav"})
			if b, rerr := os.ReadFile(path); err == nil && (rerr != nil || len(b) < len(song)) {
				err = fmt.Errorf("%d bytes, %v", len(b), rerr)
			}
			deck <- err
		}
		if first == "deck" {
			go load()
			line.sends(t, 1, "our deck's song")
			time.Sleep(300 * time.Millisecond)
		}
		start := time.Now()
		path, size := c.load(call, songs[first])
		if path == "" || int(size) != len(song) || time.Since(start) > 2*time.Second {
			t.Fatalf("%s first: the CDJ gets %q, %d bytes, after %v", first, path, size, time.Since(start))
		}
		if first == "cdj" {
			go load()
		}
		var at atomic.Int64
		got := &firstByte{at: &at}
		if _, err := c.nfs.FetchTo(context.Background(), "/B/", path, got, 1<<30); err != nil || !bytes.Equal(got.Bytes(), song) {
			t.Fatalf("%s first: %d bytes, %v", first, got.Len(), err)
		}
		if sound, whole := time.Unix(0, at.Load()).Sub(start), time.Since(start); sound > whole/2 {
			t.Fatalf("%s first: first sound after %v, all of it after %v: it was not read along", first, sound, whole)
		}
		endsWithin(t, 20*time.Second, "our deck's song", func() {
			if err := <-deck; err != nil {
				t.Errorf("%s first: our deck: %v", first, err)
			}
		})
		if n := line.asked.Load(); int(n) != i+1 {
			t.Fatalf("%s first: the song was asked for %d times", first, int(n)-i)
		}
	}
}

// A deck of ours that asks in the moment when the CDJ's download is being ended waits for that and begins its own.
func TestOurDeckAsksWhileTheCDJLetsGo(t *testing.T) {
	line := newSlowServer(t, 0, map[string][]byte{"one.wav": clickWAV(120, 1)})
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir(), AllowLossy: true, Media: line.line()}})
	defer endsWithin(t, 30*time.Second, "the downloads", j.Close)
	server := providers.NewSelfHostedProvider(providers.NASConfig{Protocol: "webdav", URL: line.URL + "/music", Enabled: true}, line.line())
	j.selfHosted = func() *providers.SelfHostedProvider { return server }
	tr := providers.Track{ID: "/music/one.wav", Title: "one", Artist: "Mara", Provider: "webdav"}
	ending := &downloadFlight{done: make(chan struct{}), dropped: true, err: context.Canceled}
	j.fetches[trackKey(tr)] = ending
	j.pause = func(at string) {
		if at == "wait" {
			j.mu.Lock()
			delete(j.fetches, trackKey(tr))
			j.mu.Unlock()
			close(ending.done)
		}
	}
	endsWithin(t, 20*time.Second, "the deck's song", func() {
		if path, err := j.FetchNoImport(context.Background(), tr); err != nil || path == "" {
			t.Errorf("%q %v", path, err)
		}
	})
}

// Only sources that hand out plain files are fetched from, whatever a list says.
func TestProtectedSongsAreNotFetchedForACDJ(t *testing.T) {
	for _, p := range []string{"spotify", "tidal", "applemusic", "deezer", "beatport", officialProvider, "googledrive", ""} {
		if openSource(p) {
			t.Errorf("%q", p)
		}
	}
	j := NewJobs(Pipeline{Catalog: noCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}})
	defer endsWithin(t, 30*time.Second, "the downloads", j.Close)
	for _, tr := range []providers.Track{{ID: "1", Provider: "deezer"}, {ID: "1", Provider: "spotify"}, {ID: "1", Provider: "soundcloud", PreviewOnly: true}} {
		if _, err := j.FetchOpen(context.Background(), "", tr, j.NASGen(), nil); !errors.Is(err, errNotOpen) {
			t.Errorf("%+v: %v", tr, err)
		}
	}
	if _, err := os.Stat(j.p.Deemix.DownloadDir); err != nil {
		t.Fatal(err)
	}
}

// A song's file is taken once, however short the song is, and closed when nobody reads it.
func TestAShortSongIsTakenOnce(t *testing.T) {
	b := newCDJBench(t, t.TempDir(), t.TempDir())
	path := filepath.Join(t.TempDir(), "song.wav")
	song := clickWAV(120, 1)
	if err := os.WriteFile(path, song[:4], 0o644); err != nil {
		t.Fatal(err)
	}
	f := &cdjFetch{begun: make(chan struct{}), done: make(chan struct{})}
	b.c.comes(f, path, int64(len(song))) // the download begins, four bytes are here
	if err := os.WriteFile(path, song, 0o644); err != nil {
		t.Fatal(err)
	}
	b.c.comes(f, path, int64(len(song))) // whoever tells it once more
	endsWithin(t, 10*time.Second, "the look at the first bytes", func() { <-f.begun })
	a, err := f.open()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	users := f.users
	f.over = true
	f.releaseLocked(0)
	f.mu.Unlock()
	if users != 2 { // the download and the one player
		t.Fatalf("%d hold the file of a song that one player reads", users)
	}
	got := make([]byte, len(song))
	if n, err := a.ReadAt(got, 0, 0); n != len(song) || err != nil || !bytes.Equal(got, song) {
		t.Fatal("not the song:", n, err)
	}
	_ = a.(io.Closer).Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.file != nil {
		t.Fatal("the file stays open for ever")
	}
	close(f.done)
}

// The first try of a download broke off, and another one brought the song in another file: who reads the first one is told, and takes the song
// anew.
func TestASongThatComesAtTheSecondTry(t *testing.T) {
	b := newCDJBench(t, t.TempDir(), t.TempDir())
	song := clickWAV(120, 1)
	for _, second := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "song.wav")
		if err := os.WriteFile(path, song[:len(song)/2], 0o644); err != nil {
			t.Fatal(err)
		}
		f := &cdjFetch{begun: make(chan struct{}), done: make(chan struct{})}
		b.c.comes(f, path, int64(len(song)))
		a, err := f.open()
		if err != nil || a.(*cdjComing).Err() != nil {
			t.Fatal(err, a.(*cdjComing).Err())
		}
		if second { // the other file says how long it is too
			b.c.comes(f, path+"-2", int64(len(song)))
		}
		f.end(nil)
		if a.(*cdjComing).Err() == nil {
			t.Fatalf("second file known: %v: the reader waits for the rest of a file that does not grow", second)
		}
		_ = a.(io.Closer).Close()
		if f.file != nil {
			t.Fatal("the file stays open")
		}
		close(f.done)
	}
}

// A download whose line was cut begins again in the same file, which is empty then. A CDJ that reads in that moment gets its piece whole and
// a little later, or is told that it is not here yet, and never a short one that looks like the end of the song.
func TestALineThatIsCutGivesNoShortPiece(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "song.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	song := clickWAV(120, 1)
	f := &cdjFetch{file: file, total: int64(len(song)), users: 1}
	stop, over := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(over)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, _ = file.WriteAt(song, 0)
			_ = file.Truncate(0)
		}
	}()
	a, piece := &cdjComing{f: f, file: file, total: f.total}, make([]byte, 32<<10)
	whole := 0
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		n, err := a.ReadAt(piece, 1000, 20*time.Millisecond)
		if errors.Is(err, prolink.ErrNotYet) {
			continue
		}
		if err != nil || !bytes.Equal(piece[:n], song[1000:1000+len(piece)]) {
			t.Errorf("%d of %d bytes, %v", n, len(piece), err)
			break
		}
		whole++
	}
	close(stop)
	<-over
	if whole == 0 && !t.Failed() {
		t.Error("nothing was read")
	}
}

// The lists of a service can have thousands of songs. The card is made anew with each song that is fetched, and every packet to a CDJ, each
// beat too, asks for it meanwhile: it gets the one before, at once.
func TestTheBeatsDoNotWaitForALongList(t *testing.T) {
	b := newCDJBench(t, t.TempDir(), t.TempDir())
	src := &cdjSource{id: "soundcloud", name: "SoundCloud"}
	b.c.mu.Lock()
	l := &cdjList{from: src, id: "1", name: "Everything", key: "soundcloud:1", loaded: time.Now(), opened: time.Now()}
	for n := range 20000 {
		tr := providers.Track{ID: fmt.Sprint(n + 1), Provider: "soundcloud", Title: fmt.Sprint("Song ", n), Artist: "Mara", DurationMS: 240000}
		l.tracks, l.ids = append(l.tracks, tr), append(l.ids, b.c.idOf(offlineTrackKey(tr.Provider, tr.ID)))
	}
	b.c.lists.all = []*cdjList{l}
	b.c.looked = time.Now().Add(time.Hour)
	b.c.mu.Unlock()
	b.c.rebuild()
	done := make(chan time.Duration, 1)
	go func() {
		from := time.Now()
		for range 5 {
			b.c.rebuild()
		}
		done <- time.Since(from) / 5
	}()
	longest := time.Duration(0)
	for end := time.Now().Add(2 * time.Minute); ; {
		if time.Now().After(end) {
			t.Fatal("the making of the card does not end")
		}
		select {
		case took := <-done:
			if longest > took/3 {
				t.Fatalf("the card is made in %v, and a beat waited %v for it", took, longest)
			}
			if lib := b.c.Library(); lib == nil || len(lib.Tracks) != 20000 {
				t.Fatal("not all songs are on the card")
			}
			return
		default:
		}
		from := time.Now()
		if b.c.Library() == nil {
			t.Fatal("the card is gone while it is made anew")
		}
		longest = max(longest, time.Since(from))
		time.Sleep(200 * time.Microsecond)
	}
}

// While a song comes in and in the moment it is whole, whoever asks for it gets it, and it is fetched once.
func TestASongThatBecomesWholeIsNeverMissing(t *testing.T) {
	line := newSlowServer(t, 4_000_000, map[string][]byte{"Low Tide.wav": clickWAV(120, 12)})
	c := newCDJOnLink(t, 27, line, "Low Tide.wav")
	c.s.cdjStreams.noAhead = true
	id := c.open(c.browse())["Low Tide"]
	st := c.s.cdjStreams
	if !st.Loading(id, 3*time.Second) {
		t.Fatal("the song does not come")
	}
	var wg sync.WaitGroup
	end := time.Now().Add(1500 * time.Millisecond)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(end) {
				a, err := st.Open(id)
				if err != nil || a.Size() != int64(len(line.songs["Low Tide.wav"])) {
					t.Errorf("a player takes the song that is there: %v", err)
					return
				}
				_ = a.(io.Closer).Close()
			}
		}()
	}
	endsWithin(t, 30*time.Second, "the players", wg.Wait)
	st.mu.Lock()
	whole := st.songs[id].path != "" && len(st.lists.fetches) == 0
	st.mu.Unlock()
	if !whole {
		t.Fatal("the song is not whole by now: this test tests nothing")
	}
	if n := line.asked.Load(); n != 1 {
		t.Fatalf("the song was fetched %d times", n)
	}
}

// Lists that nobody has opened for a while are let go when there are too many songs, and only then.
func TestOnlyListsThatNobodyOpensAreLetGo(t *testing.T) {
	now := time.Now()
	list := func(n int, ago time.Duration) *cdjList {
		return &cdjList{tracks: make([]providers.Track, n), ids: make([]uint32, n), loaded: now.Add(-ago), opened: now.Add(-ago)}
	}
	old, older, open, last := list(2000, 20*time.Minute), list(2000, 30*time.Minute), list(3000, time.Minute), list(2500, 0)
	l := &cdjLists{all: []*cdjList{old, older, open, last}}
	l.dropLocked(last, now)
	if len(older.tracks) != 0 || !older.loaded.IsZero() || len(old.tracks) != 0 || len(open.tracks) != 3000 || len(last.tracks) != 2500 {
		t.Fatalf("%d %d %d %d songs are left", len(old.tracks), len(older.tracks), len(open.tracks), len(last.tracks))
	}
	few := &cdjLists{all: []*cdjList{list(2000, time.Hour), list(2500, 0)}}
	if few.dropLocked(few.all[1], now); len(few.all[0].tracks) != 2000 {
		t.Fatal("a list is let go without need")
	}
}

// The DJ signs in to a service or adds a server while the CDJ is on the link already: its lists are there within half a minute.
func TestASourceThatComesLaterIsAskedSoon(t *testing.T) {
	b := newCDJBench(t, t.TempDir(), t.TempDir())
	var have []*cdjSource
	b.c.sources = func() []*cdjSource { return have }
	read := func() time.Duration {
		b.c.wg.Add(1)
		b.c.readLists()
		b.c.mu.Lock()
		defer b.c.mu.Unlock()
		return time.Until(b.c.lists.next)
	}
	if again := read(); again > 30*time.Second || again < 5*time.Second {
		t.Fatalf("without a source the next look is in %v", again)
	}
	have = []*cdjSource{{id: "server-a", name: "My Server", lists: func(context.Context) ([]providers.Playlist, error) {
		return []providers.Playlist{{ID: "sets", Title: "Sets"}}, nil
	}}}
	if again := read(); again < time.Minute || again > 5*time.Minute {
		t.Fatalf("with a source the next look is in %v", again)
	}
	b.c.mu.Lock()
	defer b.c.mu.Unlock()
	if b.c.lib == nil || !slices.ContainsFunc(b.c.lib.Playlists, func(p rekordbox.Playlist) bool { return p.Name == "Sets" }) {
		t.Fatal("the lists of the new server are not on the card")
	}
}

// ENGINEX_CDJ_LINE=<folder with songs>: how long a CDJ waits for songs that are not on the unit, at 1 and 5 MB a second. Not a test of its
// own: it prints a table for the record.
func TestCDJLineTimes(t *testing.T) {
	dir := os.Getenv("ENGINEX_CDJ_LINE")
	if dir == "" {
		t.Skip("ENGINEX_CDJ_LINE is not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for n, rate := range []int{1_000_000, 5_000_000} {
			t.Run(fmt.Sprintf("%s at %d MB/s", filepath.Base(f), rate/1_000_000), func(t *testing.T) {
				t.Parallel()
				name := filepath.Base(f)
				c := newCDJOnLink(t, byte(30+2*i+n), newSlowServer(t, rate, map[string][]byte{name: b}), name)
				c.s.cdjStreams.noAhead = true
				call := c.browse()
				id := c.open(call)[strings.TrimSuffix(name, filepath.Ext(name))]
				start := time.Now()
				path, size := c.load(call, id)
				known := time.Since(start)
				var first atomic.Int64
				got := &firstByte{at: &first}
				if _, err := c.nfs.FetchTo(context.Background(), "/B/", path, got, 1<<30); err != nil || !bytes.Equal(got.Bytes(), b) {
					t.Fatalf("%d of %d bytes: %v", got.Len(), size, err)
				}
				whole := time.Since(start)
				var wave, grid time.Duration
				for grid == 0 && time.Since(start) < 95*time.Second {
					if k, a := call.ask(0x2c04, cdjLoad, id, binary.LittleEndian.Uint32([]byte("PWV7")), binary.LittleEndian.Uint32([]byte("2EX\x00"))); wave == 0 && k == 0x4f02 && len(a) > 3 {
						if w, _ := a[3].([]byte); len(w) > 1000 {
							wave = time.Since(start)
						}
					}
					if k, a := call.ask(0x2204, cdjLoad, id); k == 0x4602 && len(a) > 3 {
						if g, _ := a[3].([]byte); len(g) > 640 {
							grid = time.Since(start)
						}
					}
				}
				t.Logf("%.1f MB: file known %d ms, first sound %d ms, whole song %.1f s, waveform %.1f s, grid %.1f s after the tap", float64(size)/1e6,
					known.Milliseconds(), time.Unix(0, first.Load()).Sub(start).Milliseconds(), whole.Seconds(), wave.Seconds(), grid.Seconds())
			})
		}
	}
}
