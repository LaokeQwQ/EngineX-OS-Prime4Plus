package stems

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// #576. These tests play Engine with the hook inside its writer (tools/ui-mod/stems_encode.h) on one side of Proxy, and a computer that
// separates and encodes like worker.py on the other. Engine hands a frame on only with the packet for it. It waits for that packet, for
// hook576.wait at the most, and takes nothing meanwhile; after that it encodes what it is given, for the rest of the song.

const (
	rate576  = 44100
	block576 = 1024
)

type hook576 struct {
	ln      *net.UnixListener
	conn    *net.UnixConn
	wait    time.Duration
	quitAt  int // the frame at which it gives the packets up by itself; 0: never
	state   byte
	session bool
	winEnd  int64
	packets int
	next    int64
}

func (h *hook576) read(until func() bool) bool {
	b, end := make([]byte, 1<<17), time.Now().Add(h.wait)
	for !until() {
		if h.conn == nil {
			h.ln.SetDeadline(end)
			c, err := h.ln.AcceptUnix()
			if err != nil {
				return false
			}
			h.conn = c
		}
		h.conn.SetReadDeadline(end)
		n, err := h.conn.Read(b)
		if err != nil || n == 0 {
			return until()
		}
		switch b[0] {
		case 'S':
			h.session, h.next = true, -block576
		case 'W':
			if b[1] == 1 {
				h.winEnd = int64(binary.LittleEndian.Uint64(b[8:])) + int64(binary.LittleEndian.Uint32(b[4:]))
			}
		case 'P':
			if pts := int64(binary.LittleEndian.Uint64(b[8:])); pts != h.next {
				return false
			}
			h.next += int64(binary.LittleEndian.Uint64(b[16:]))
			h.packets++
		}
	}
	return true
}

// frame says what Engine's writer makes of frame k: 'p' the computer's packet, 's' an encode of its own with sound, '0' one of silence.
func (h *hook576) frame(k int, sound bool) byte {
	quit := func(why string) {
		h.state = 'F'
		if h.conn != nil {
			h.conn.Write([]byte("F" + why))
			h.conn.Close()
		}
	}
	if h.state == 0 {
		if h.read(func() bool { return h.session && h.winEnd > 0 && h.next >= h.winEnd-3*block576 }) {
			h.state = 'V'
			h.conn.Write([]byte("V"))
		} else {
			quit("no window")
		}
	}
	if h.state == 'V' && (h.quitAt > 0 && k >= h.quitAt || !h.read(func() bool { return h.packets >= k })) {
		quit("renderer packet late or missing")
	}
	if h.state == 'V' {
		return 'p'
	}
	time.Sleep(2 * time.Millisecond) // Engine's own encode; a deck takes three times as long
	switch {
	case sound:
		return 's'
	}
	return '0'
}

// engine576 gives Proxy a song of that many blocks and returns, for every block, what became of its Stems (hook576.frame) and whether
// the Stems themselves had sound.
func engine576(t *testing.T, ctx context.Context, url string, blocks int, h *hook576) (heard string, sound []bool, err error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hook")
	if h.ln, err = net.ListenUnix("unixpacket", &net.UnixAddr{Name: path, Net: "unixpacket"}); err != nil {
		t.Fatal(err)
	}
	defer h.ln.Close()
	old := hookAddr
	hookAddr = func() string { return path }
	t.Cleanup(func() { hookAddr = old })
	inR, inW, err := os.Pipe() // with a buffer, as Engine's own
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inW.Close()
	defer outR.Close()
	proxied := make(chan error, 1)
	go func() {
		e := ProxyAAC2(ctx, url, secret, inR, outW)
		outW.Close()
		proxied <- e
	}()
	stop := context.AfterFunc(ctx, func() { outR.SetReadDeadline(time.Now()) })
	defer stop()
	br := bufio.NewReaderSize(outR, 1<<10)
	header := func() (map[string]string, error) { return header576(br) }
	var made strings.Builder
	planes := make([]byte, 8*block576*4)
	reply := func() (int, error) {
		f, e := header()
		if e != nil {
			return 0, e
		}
		n, e := strconv.Atoi(f["returnFrames"])
		if e != nil || n == 0 {
			return 0, e
		}
		if n != block576 {
			return 0, fmt.Errorf("a reply of %d frames", n)
		}
		if _, e = io.ReadFull(br, planes); e != nil {
			return 0, e
		}
		loud := slices.ContainsFunc(planes[:block576*4], func(b byte) bool { return b != 0 })
		sound = append(sound, loud)
		made.WriteByte(h.frame(len(sound)-1, loud))
		return n, nil
	}
	run := func() error {
		if _, e := header(); e != nil {
			return e
		}
		fmt.Fprintf(inW, "numChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n\n", rate576, block576)
		for {
			f, e := header()
			if e != nil {
				return e
			}
			if f["numReturnChannels"] == "8" {
				break
			}
		}
		x := make([]float32, 2*block576)
		for i := range x {
			x[i] = 0.5 * float32(math.Sin(2*math.Pi*440*float64(i%block576)/rate576)+0.2)
		}
		msg := append([]byte(fmt.Sprintf("action=block\nnumSamples=%d\n\n", block576)), f32s(x)...)
		for range blocks {
			if _, e := inW.Write(msg); e != nil {
				return e
			}
			if _, e := reply(); e != nil {
				return e
			}
		}
		if _, e := inW.Write([]byte("action=done\n\n")); e != nil {
			return e
		}
		for {
			if n, e := reply(); e != nil || n == 0 {
				return e
			}
		}
	}
	err = run()
	if err == nil && len(sound) != blocks {
		err = fmt.Errorf("Engine has %d of %d frames", len(sound), blocks)
	}
	if h.conn != nil {
		h.conn.Close()
	}
	if err == nil {
		err = <-proxied
	}
	return made.String(), sound, err
}

func header576(r *bufio.Reader) (map[string]string, error) {
	f := map[string]string{}
	for {
		line, e := r.ReadString('\n')
		if e != nil {
			return nil, e
		}
		if line = strings.TrimSpace(line); line == "" && len(f) > 0 {
			return f, nil
		} else if line != "" {
			k, v, _ := strings.Cut(line, "=")
			f[k] = v
		}
	}
}

// computer576 separates in windows of a second and answers as worker.py does with a graphics chip: the first three seconds with their
// sound, whose packets come a little later from the thread that encodes them, and from there on packets with placeholders.
type computer576 struct {
	lag     time.Duration // of the encoder behind the separation
	breakAt int           // the first request ends after so many blocks, in the middle; 0: never
	away    atomic.Bool   // it does not answer at all
	mu      sync.Mutex
	asked   []string // the encode each request asked for
}

func (c *computer576) requests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.asked)
}

func (c *computer576) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	gone := func() {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			conn.Close()
		}
	}
	if c.away.Load() {
		gone()
		return
	}
	aac2 := r.Header.Get(EncodeHeader) == EncodeAAC2
	c.mu.Lock()
	c.asked = append(c.asked, r.Header.Get(EncodeHeader))
	first := len(c.asked) == 1
	c.mu.Unlock()
	http.NewResponseController(w).EnableFullDuplex()
	h := w.Header()
	h.Set("X-Stems-Protocol", Protocol)
	h.Set(FramingHeader, "2")
	if aac2 {
		h.Set(EncodeHeader, EncodeAAC2)
	}
	w.WriteHeader(200)
	http.NewResponseController(w).Flush()
	fw := frameWriter{&flushWriter{w: w}}
	out := newPackWriter(fw)
	out.aac, out.allowNoPCM = func(m []byte) error { return fw.frame('A', m) }, true
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { _, e := io.Copy(newUnpackWriter(pw), r.Body); pw.CloseWithError(e) }()
	in := bufio.NewReader(pr)
	io.WriteString(out, "session=FFFFFFFFFFFFFFFF\n\n")
	if _, e := header576(in); e != nil {
		return
	}
	io.WriteString(out, "preparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n")
	if aac2 {
		out.Write(record(aacSession(rate576)))
	}
	const window, withSound = 43, 130 // blocks: a second, three seconds
	at, ended := 0, false
	packet := func(i int) { out.Write(record(aacPacket(int64(i-1)*block576, block576, 64))) }
	for !ended {
		var stems [][]float32
		for len(stems) < window {
			f, e := header576(in)
			if e != nil {
				return
			}
			if ended = f["action"] == "done"; ended {
				break
			}
			raw := make([]byte, 2*block576*4)
			if _, e := io.ReadFull(in, raw); e != nil {
				return
			}
			s := make([]float32, 0, 8*block576)
			for _, share := range []float32{0.3, 0.2, 0.1, 0.4} {
				for k := range 2 * block576 {
					s = append(s, share*math.Float32frombits(binary.LittleEndian.Uint32(raw[k*4:])))
				}
			}
			stems = append(stems, s)
		}
		var later []int
		for i, s := range stems {
			k := at + i
			if aac2 && k >= withSound {
				for ; len(later) > 0; later = later[1:] {
					packet(later[0])
				}
				packet(k)
				fmt.Fprintf(out, "returnFrames=%d\npcm=0\n\n", block576)
			} else {
				out.Write(append([]byte(fmt.Sprintf("returnFrames=%d\n\n", block576)), f32s(s)...))
				later = append(later, k)
			}
			if first && c.breakAt > 0 && k+1 >= c.breakAt {
				c.away.Store(true)
				gone()
				return
			}
		}
		if at += len(stems); aac2 && len(later) > 0 {
			time.Sleep(c.lag)
			for _, k := range later {
				packet(k)
			}
		}
	}
	if aac2 {
		packet(at)
		out.Write(record(aacEnd(uint64(at * block576))))
	}
	io.WriteString(out, "returnFrames=0\n\n")
	fw.frame('E', []byte("ok"))
}

func set576(t *testing.T, inFlight float64) (fellBack *atomic.Int32) {
	fellBack = new(atomic.Int32)
	oldFlight, oldFallback, oldStall := maxInFlight, Fallback, stallTimeout
	maxInFlight, stallTimeout = inFlight, 2*time.Second
	Fallback = func() { fellBack.Add(1) }
	t.Cleanup(func() { maxInFlight, Fallback, stallTimeout = oldFlight, oldFallback, oldStall })
	return fellBack
}

// A song that Engine has sent whole before its first Stems are back (every song of up to maxInFlight, a minute) had Stems with two
// seconds of music and then silence: the goroutine that reads the computer's stream wrote what was ready to Engine, Engine waited for
// packets that were still in that stream, and the hook gave up. The placeholders behind it were encoded as they were. In the real
// Engine 5.4.0 a minute of music made a file of 0.33 MB instead of 5 MB, and the Stems Manager called it made.
func TestAShortSongHasStemsToItsEnd(t *testing.T) {
	for _, seconds := range []int{3, 5, 12} {
		t.Run(fmt.Sprintf("%ds", seconds), func(t *testing.T) {
			fellBack := set576(t, 60)
			c := &computer576{lag: 30 * time.Millisecond}
			s := httptest.NewServer(c)
			defer s.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			blocks := seconds * rate576 / block576
			heard, _, err := engine576(t, ctx, s.URL, blocks, &hook576{wait: 700 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(heard, "0"); n > 0 {
				t.Errorf("%.1f of %d seconds are silent, from %.1f s on", float64(n*block576)/rate576, seconds, float64(strings.IndexByte(heard, '0')*block576)/rate576)
			}
			if heard != strings.Repeat("p", blocks) {
				t.Errorf("Engine took %d of %d packets", strings.Count(heard, "p"), blocks)
			}
			if fellBack.Load() != 0 || len(c.requests()) != 1 {
				t.Errorf("the deck separated some of it itself (%d), requests %q", fellBack.Load(), c.requests())
			}
		})
	}
}

// Whatever makes the hook give the packets up in the middle: from there on Engine gets sound, which the computer sends again, and no
// placeholders.
func TestAHookThatGivesUpGetsSoundFromThereOn(t *testing.T) {
	for _, inFlight := range []float64{60, 4} { // the whole song is with the computer, and only a part of it
		t.Run(fmt.Sprint(inFlight), func(t *testing.T) {
			fellBack := set576(t, inFlight)
			c := &computer576{lag: 30 * time.Millisecond}
			s := httptest.NewServer(c)
			defer s.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			const blocks, quit = 520, 200
			heard, _, err := engine576(t, ctx, s.URL, blocks, &hook576{wait: 2 * time.Second, quitAt: quit})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(heard, strings.Repeat("p", quit)) {
				t.Fatalf("Engine took %d packets before that", strings.IndexFunc(heard, func(r rune) bool { return r != 'p' }))
			}
			// What Engine had in its hands when the hook gave up is a few frames, a fifth of a second.
			if n := strings.Count(heard, "0"); n > 8 {
				t.Errorf("%.1f s of silence behind it", float64(n*block576)/rate576)
			}
			if !strings.HasSuffix(heard, strings.Repeat("s", blocks-quit-8)) {
				t.Errorf("the rest has no sound: %s", heard[quit:])
			}
			if fellBack.Load() != 0 || !slices.Equal(c.requests(), []string{EncodeAAC2, ""}) {
				t.Errorf("the deck separated the rest itself (%d), requests %q", fellBack.Load(), c.requests())
			}
		})
	}
}

// A computer that is away for a moment in the middle of a song: with Return the deck waits and goes on there, with the frames that had
// not come back. Without it, or when the waiting ends, it separates the rest itself, as before.
func TestASongWaitsForItsComputer(t *testing.T) {
	const blocks, breakAt = 520, 300
	for _, c := range []struct {
		name          string
		inFlight      float64
		back, waits   time.Duration
		wantsFallback bool
	}{
		{"back after a moment", 60, 300 * time.Millisecond, 10 * time.Second, false},
		{"back after a moment, more of the song to come", 4, 300 * time.Millisecond, 10 * time.Second, false},
		{"never back", 60, time.Hour, 400 * time.Millisecond, true},
		{"nobody waits", 60, 300 * time.Millisecond, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			fellBack := set576(t, c.inFlight)
			mac := &computer576{lag: 10 * time.Millisecond, breakAt: breakAt}
			s := httptest.NewServer(mac)
			defer s.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var asked atomic.Int32
			ctx = WithReturn(ctx, &Return{Every: 20 * time.Millisecond, Wait: func(gone time.Duration) bool {
				if asked.Add(1) == 1 {
					time.AfterFunc(c.back, func() { mac.away.Store(false) })
				}
				return gone < c.waits
			}})
			heard, sound, err := engine576(t, ctx, s.URL, blocks, &hook576{wait: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			seam := strings.IndexFunc(heard, func(r rune) bool { return r != 'p' })
			if seam < 80 || seam > breakAt+1 { // a connection that is torn takes what was on its way with it
				t.Fatalf("packets up to frame %d, the computer had sent %d", seam, breakAt)
			}
			if strings.Contains(heard, "0") {
				t.Errorf("silence at the seam: %s", heard[max(0, seam-4):min(len(heard), seam+12)])
			}
			// Engine's encoder begins with the last three frames before the seam: they must have their sound.
			if slices.Contains(sound[seam-3:seam], false) {
				t.Errorf("Engine's encoder begins with silence: %v", sound[seam-6:seam+2])
			}
			if got := fellBack.Load() != 0; got != c.wantsFallback {
				t.Errorf("the deck separated the rest itself: %v, requests %q", got, mac.requests())
			}
			if !c.wantsFallback && len(mac.requests()) != 2 {
				t.Errorf("requests %q", mac.requests())
			}
		})
	}
}

// Placeholders are counted, not stored: a minute of them was 85 MB of zeros on a deck.
// slowEngine takes a block only when it is let.
type slowEngine struct {
	slow    atomic.Bool
	busy    atomic.Bool
	started chan struct{}
	let     chan struct{}
}

func (e *slowEngine) Write(b []byte) (int, error) {
	if e.slow.Load() {
		e.busy.Store(true)
		e.started <- struct{}{}
		<-e.let
		e.busy.Store(false)
	}
	return len(b), nil
}

// The end of a session waits for the block that is on its way: it would lie in the middle of what the caller hands Engine next.
// (That every session does so is for the race detector: TestFramedSessionFailures.)
func TestTheEndWaitsForTheBlockUnderWay(t *testing.T) {
	out := &slowEngine{started: make(chan struct{}, 9), let: make(chan struct{})}
	p := newPipeline(out)
	renderer := func(b []byte) {
		t.Helper()
		if _, err := p.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	engine := func(b []byte) {
		t.Helper()
		if _, err := p.fromEngine(b); err != nil {
			t.Fatal(err)
		}
	}
	renderer([]byte("session=x\n\n"))
	engine([]byte("numChannels=2\nsampleRate=44100\nmaxBlockSize=1024\n\n"))
	renderer([]byte("numReturnChannels=8\n\n"))
	p.drainApart(nil)
	engine(append([]byte("action=block\nnumSamples=1024\n\n"), make([]byte, 1024*2*4)...))
	engine([]byte("action=done\n\n"))
	out.slow.Store(true)
	renderer(append([]byte("returnFrames=1024\n\n"), make([]byte, 1024*6*2)...)) // three stereo stems of 16 bits; the goroutine beside this one hands them on
	select {
	case <-out.started:
	case <-time.After(10 * time.Second):
		t.Fatal("Engine never got the block")
	}
	time.AfterFunc(100*time.Millisecond, func() { close(out.let) })
	p.close()
	p.settle()
	if out.busy.Load() {
		t.Fatal("a block is still on its way")
	}
}

func TestPlaceholdersTakeNoMemory(t *testing.T) {
	p := newPipeline(io.Discard)
	p.Write([]byte("session=x\n\n"))
	p.fromEngine([]byte("numChannels=2\nsampleRate=44100\nmaxBlockSize=1024\n\n"))
	p.Write([]byte("numReturnChannels=8\n\n"))
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queueZero(60 * rate576)
	size := 0
	for _, x := range p.planes {
		size += cap(x)
	}
	if p.queued() != 60*rate576 || size != 0 {
		t.Fatalf("%d frames queued, %d bytes for them", p.queued(), size)
	}
}
