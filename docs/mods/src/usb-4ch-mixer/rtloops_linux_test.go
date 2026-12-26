//go:build linux

package usb4ch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
	"golang.org/x/sys/unix"
)

// fakeTap makes a real tap4 file and reader; feed advances Engine's write position.
func fakeTap(t *testing.T) (*Tap4Reader, func(frames uint32)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tap4.shm")
	buf := make([]byte, tap4TotalBytes)
	put := func(off int, v uint32) {
		buf[off], buf[off+1], buf[off+2], buf[off+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
	}
	put(0, 0x34504154) // "TAP4"
	put(4, 1)
	put(8, tap4RingFrames)
	put(12, tap4Chans)
	put(16, SampleRate)
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := OpenTap4(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r, func(frames uint32) { atomic.AddUint32(&r.hdr.WritePos, frames) }
}

type fakeOut struct{ frames int }

func (o *fakeOut) WriteFrames(buf []byte, frames int, stop *atomic.Bool) (int, error) {
	o.frames += frames
	return frames, nil
}
func (o *fakeOut) Xruns() uint64 { return 0 }

type fakeIn struct{ frames int }

func (i *fakeIn) ReadFrames(buf []byte, frames int, stop *atomic.Bool) (int, error) {
	return i.frames, nil
}

type fakeSource struct {
	pkt  []byte
	seq  uint32
	sent bool
}

func (s *fakeSource) Wait() bool { s.sent = false; return true }
func (s *fakeSource) Recv(p []byte) (int, uint32, bool) {
	if s.sent {
		return 0, 0, false
	}
	s.sent = true
	s.seq += 2 // every packet after a lost one: the crossfade path runs too
	n := copy(p, s.pkt)
	p[12], p[13], p[14], p[15] = byte(s.seq), byte(s.seq>>8), byte(s.seq>>16), byte(s.seq>>24)
	return n, 0x0a4d0002, true
}

type fakeSink struct{ sent int }

func (s *fakeSink) Send(t *senderTarget, p []byte) bool { s.sent++; return true }

func testMod(t *testing.T) *mixerMod {
	t.Helper()
	dir := t.TempDir()
	f, err := newMixerMod(modkit.Env{State: dir, ModDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	f.mixerActive.Store(true)
	return f
}

func udpSocket(t *testing.T) int {
	t.Helper()
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(fd) })
	return fd
}

func requireNoAllocs(t *testing.T, name string, fn func()) {
	t.Helper()
	for i := 0; i < 50; i++ { // warm up: first-touch growth of anything lazily sized
		fn()
	}
	if n := testing.AllocsPerRun(500, fn); n != 0 {
		t.Fatalf("%s allocates %.1f times per iteration on the real-time thread; want 0", name, n)
	}
}

// One period of each real-time loop allocates nothing (review finding: the FIFO loops allocated
// buffers and took mutexes on the audio thread).
func TestRealtimeLoopStepsDoNotAllocate(t *testing.T) {
	for _, tone := range []string{"off", "cycle"} {
		t.Run("host/"+tone, func(t *testing.T) {
			f := testMod(t)
			f.testToneState.Store(tone)
			r, feed := fakeTap(t)
			link := &tapLink{}
			link.pending.Store(r)
			var stop atomic.Bool
			h := newHostStream(f, &fakeOut{}, &stop, link, "left", false, 256)
			peer := make([]float32, 256*4)
			requireNoAllocs(t, "hostStream.step", func() {
				feed(256)
				f.rightQueue.Push(peer)
				if err := h.step(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
	for _, chans := range []int{2, 4} {
		t.Run("capture", func(t *testing.T) {
			f := testMod(t)
			var stop atomic.Bool
			c := newCaptureStream(f, &fakeIn{frames: 128}, &stop, sndPcmFormatS24_3LE, chans, 128)
			requireNoAllocs(t, "captureStream.step", func() {
				if err := c.step(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
	t.Run("lan-receiver", func(t *testing.T) {
		f := testMod(t)
		pkt := make([]byte, lanHeaderBytes+lanMaxPayload)
		n, err := EncodeLANPacketWithFlags(1, lanFlagSenderWired, make([]float32, 113*4), pkt)
		if err != nil {
			t.Fatal(err)
		}
		var stop atomic.Bool
		x := newLANRx(f, &fakeSource{pkt: pkt[:n]}, &stop)
		out := make([]float32, 256*4)
		requireNoAllocs(t, "lanRx.step", func() {
			x.step()
			f.rightQueue.Pop(out, 113)
		})
	})
	for _, mode := range []struct {
		name  string
		wired bool
		tone  string
	}{{"wired", true, "off"}, {"wifi", false, "off"}, {"tone", true, "all"}} {
		t.Run("lan-sender/"+mode.name, func(t *testing.T) {
			f := testMod(t)
			f.testToneState.Store(mode.tone)
			r, feed := fakeTap(t)
			link := &tapLink{}
			link.pending.Store(r)
			var stop atomic.Bool
			sink := &fakeSink{}
			x := newLANTx(f, sink, &stop, link, "right")
			x.target.Store(&senderTarget{fd: -1, dst: newUDPDest([]byte{10, 77, 0, 1}, LANAudioPort), flags: lanFlagSenderWired, wired: mode.wired})
			now := time.Now()
			requireNoAllocs(t, "lanTx.step", func() {
				feed(72)
				now = now.Add(1500 * time.Microsecond)
				x.step(now)
			})
			if sink.sent == 0 {
				t.Fatal("the sender loop sent nothing")
			}
		})
	}
	t.Run("sockets", func(t *testing.T) { // the real sendto/poll/recvfrom path of sockSink and sockSource
		rx := udpSocket(t)
		if err := unix.Bind(rx, &unix.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
			t.Fatal(err)
		}
		sa, err := unix.Getsockname(rx)
		if err != nil {
			t.Fatal(err)
		}
		target := &senderTarget{fd: udpSocket(t), dst: newUDPDest(net.IPv4(127, 0, 0, 1), sa.(*unix.SockaddrInet4).Port)}
		src := &sockSource{fd: rx}
		pkt := make([]byte, lanHeaderBytes+113*4*3)
		buf := make([]byte, lanHeaderBytes+lanMaxPayload)
		requireNoAllocs(t, "sockSink.Send+sockSource.Wait+Recv", func() {
			if !(sockSink{}).Send(target, pkt) || !src.Wait() {
				t.Fatal("the loopback datagram was not sent or never became readable")
			}
			if n, from, ok := src.Recv(buf); !ok || n != len(pkt) || from != 0x7f000001 {
				t.Fatal("the loopback datagram was not received intact from 127.0.0.1")
			}
		})
	})
	t.Run("drift-queue", func(t *testing.T) {
		q := NewDriftQueue(driftTargetFill)
		in := make([]float32, 225*4)
		out := make([]float32, 256*4)
		requireNoAllocs(t, "DriftQueue.Push+Pop", func() {
			q.Push(in)
			q.Pop(out, 256)
		})
	})
}

// hotPath lists every function the real-time loops run per period (file, receiver, name).
var hotPath = []struct{ file, recv, name string }{
	{"rtloops.go", "hostStream", "step"}, {"rtloops.go", "captureStream", "step"},
	{"rtloops.go", "lanRx", "step"}, {"rtloops.go", "lanRx", "handle"},
	{"rtloops.go", "lanTx", "step"}, {"rtloops.go", "lanTx", "send"},
	{"rtloops.go", "tapLink", "take"}, {"rtloops.go", "mixerMod", "publishHostTelemetry"},
	{"rtloops.go", "", "toneIndex"},
	{"drift.go", "DriftQueue", "Push"}, {"drift.go", "DriftQueue", "Pop"}, {"drift.go", "DriftQueue", "silence"},
	{"shm_linux.go", "Tap4Reader", "ReadAvailable"},
	{"alsa_linux.go", "PCMStream", "WriteFrames"}, {"alsa_linux.go", "PCMStream", "ReadFrames"},
	{"alsa_linux.go", "PCMStream", "prefillSilence"}, {"alsa_linux.go", "", "pcmIoctl"},
	{"rt_linux.go", "sockSource", "Wait"}, {"rt_linux.go", "sockSource", "Recv"}, {"rt_linux.go", "sockSink", "Send"},
	{"rt_linux.go", "", "sleepThread"},
	{"feature.go", "mixerMod", "updateMeters8"}, {"feature.go", "mixerMod", "updateMetersSender4"},
	{"feature.go", "", "mixHost8"}, {"feature.go", "loopPacer", "Wait"},
	{"lan.go", "", "EncodeLANPacketWithFlags"}, {"lan.go", "", "DecodeLANPacketWithFlags"},
	{"tones.go", "", "Float32ToS24_3LE"}, {"tones.go", "", "S24_3LEToFloat32"}, {"tones.go", "", "S32LEToFloat32"},
	{"tones.go", "", "S16LEToFloat32"}, {"tones.go", "", "Interleave8"},
	{"tones.go", "ToneGen", "Reset"}, {"tones.go", "ToneGen", "Fill8"}, {"tones.go", "ToneGen", "FillLeft4"},
	{"tones.go", "ToneGen", "FillRight4"},
}

// Calls a hot-path function may make besides other hot-path functions: atomics, arithmetic and
// conversions, the kernel calls (poll, ioctl, recvfrom, sendto, nanosleep) and the clock.
var hotPathCalls = map[string]bool{
	"len": true, "cap": true, "copy": true, "clear": true, "min": true, "max": true,
	"float32": true, "float64": true, "int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true, "uintptr": true, "byte": true,
	"unsafe.Pointer": true, "Load": true, "Store": true, "Add": true, "Swap": true, "CompareAndSwap": true,
	"atomic.LoadUint32": true, "atomic.StoreUint32": true,
	"math.Float64bits": true, "math.Float64frombits": true, "math.Float32bits": true, "math.Float32frombits": true,
	"math.Abs": true, "math.Max": true, "math.Sin": true, "math.IsNaN": true, "math.IsInf": true, "math.Floor": true,
	"math.Round": true, "math.Pi": true,
	"binary.LittleEndian.PutUint16": true, "binary.LittleEndian.PutUint32": true,
	"binary.LittleEndian.Uint16": true, "binary.LittleEndian.Uint32": true,
	"unix.Poll": true, "unix.Syscall": true, "unix.Syscall6": true, "unix.Sendto": true, "unix.Nanosleep": true,
	"unix.NsecToTimespec": true, "unix.PollFd": true, "runtime.KeepAlive": true, "errors.Is": true,
	"time.Now": true, "time.Until": true, "Sub": true, "Before": true, "UnixNano": true,
	"WriteFrames": true, "ReadFrames": true, "Xruns": true, "Recv": true, "Send": true, "ToneGen.Reset": true,
	"syscall.Errno": true, "pcmLost": true,
}

func callName(fun ast.Expr) string {
	switch e := fun.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok && (x.Name == "math" || x.Name == "unix" || x.Name == "atomic" || x.Name == "time" ||
			x.Name == "runtime" || x.Name == "errors" || x.Name == "unsafe" || x.Name == "syscall" || x.Name == "fmt" ||
			x.Name == "log" || x.Name == "strings" || x.Name == "strconv" || x.Name == "net") {
			return x.Name + "." + e.Sel.Name
		}
		if sel, ok := e.X.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "binary" {
				return "binary." + sel.Sel.Name + "." + e.Sel.Name
			}
		}
		return e.Sel.Name
	case *ast.ParenExpr:
		return callName(e.X)
	case *ast.ArrayType, *ast.IndexExpr:
		return "conversion"
	}
	return "?"
}

// No function on the real-time hot path takes a lock, touches a channel, selects, starts a
// goroutine, defers, allocates with make/new/append or a slice/map literal, builds a closure, or
// calls anything but other hot-path functions and the calls in hotPathCalls.
func TestRealtimeHotPathHasNoLockChannelOrAllocation(t *testing.T) {
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, hp := range hotPath {
		if files[hp.file] == nil {
			f, err := parser.ParseFile(fset, hp.file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files[hp.file] = f
		}
	}
	hotNames := map[string]bool{}
	for _, hp := range hotPath {
		hotNames[hp.name] = true
	}
	var problems []string
	for _, hp := range hotPath {
		var fn *ast.FuncDecl
		for _, d := range files[hp.file].Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != hp.name {
				continue
			}
			recv := ""
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				switch rt := fd.Recv.List[0].Type.(type) {
				case *ast.StarExpr:
					recv = rt.X.(*ast.Ident).Name
				case *ast.Ident:
					recv = rt.Name
				}
			}
			if recv == hp.recv {
				fn = fd
			}
		}
		if fn == nil {
			t.Fatalf("hot-path function %s.%s not found in %s", hp.recv, hp.name, hp.file)
		}
		where := hp.recv + "." + hp.name
		problems = append(problems, hotPathProblems(fset, fn.Body, where, hotNames)...)
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		t.Fatalf("real-time hot path violations:\n%s", strings.Join(problems, "\n"))
	}
}

// Each audio loop is real-time only around its period loop (review finding: the loops entered
// SCHED_FIFO before their setup, so buffers, device discovery, goroutine starts and GC settings
// ran at real-time priority): in a loop's run method everything before
// `defer realtimeAudioLoop()()` is setup at normal priority, the one statement after it is
// `for !<stop>.Load() { ... }` whose body follows the hot-path rules, then at most `return nil`.
// No other function enters real time.
func TestRealtimeLoopsEnterFIFOOnlyAroundTheirPeriodLoop(t *testing.T) {
	fset := token.NewFileSet()
	hotNames := map[string]bool{}
	for _, hp := range hotPath {
		hotNames[hp.name] = true
	}
	loops := map[string]bool{"hostStream": false, "captureStream": false, "lanRx": false, "lanTx": false}
	var problems []string
	paths, _ := filepath.Glob("*.go")
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			recv := ""
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				if st, ok := fd.Recv.List[0].Type.(*ast.StarExpr); ok {
					if id, ok := st.X.(*ast.Ident); ok {
						recv = id.Name
					}
				}
			}
			where := path + ": " + recv + "." + fd.Name.Name
			if _, isLoop := loops[recv]; isLoop && fd.Name.Name == "run" {
				loops[recv] = true
				problems = append(problems, checkLoopRun(fset, fd, where, hotNames)...)
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok && callName(c.Fun) == "realtimeAudioLoop" {
					problems = append(problems, fset.Position(n.Pos()).String()+": "+where+" enters real time outside a loop's run method")
				}
				return true
			})
		}
	}
	for recv, seen := range loops {
		if !seen {
			problems = append(problems, recv+".run not found")
		}
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		t.Fatalf("real-time entry violations:\n%s", strings.Join(problems, "\n"))
	}
}

func checkLoopRun(fset *token.FileSet, fd *ast.FuncDecl, where string, hotNames map[string]bool) []string {
	list := fd.Body.List
	at := -1
	for i, st := range list {
		if ds, ok := st.(*ast.DeferStmt); ok {
			if inner, ok := ds.Call.Fun.(*ast.CallExpr); ok && callName(inner.Fun) == "realtimeAudioLoop" && len(ds.Call.Args) == 0 {
				at = i
				break
			}
		}
	}
	if at < 0 {
		return []string{where + ": no defer realtimeAudioLoop()()"}
	}
	rest := list[at+1:]
	if len(rest) == 0 {
		return []string{where + ": nothing after entering real time"}
	}
	var problems []string
	loop, ok := rest[0].(*ast.ForStmt)
	if !ok || loop.Init != nil || loop.Post != nil {
		return []string{fset.Position(rest[0].Pos()).String() + ": " + where + ": the statement after entering real time is not the period loop"}
	}
	if u, ok := loop.Cond.(*ast.UnaryExpr); !ok || u.Op != token.NOT {
		problems = append(problems, fset.Position(loop.Pos()).String()+": "+where+": the period loop does not run while !<stop>.Load()")
	} else if c, ok := u.X.(*ast.CallExpr); !ok || callName(c.Fun) != "Load" {
		problems = append(problems, fset.Position(loop.Pos()).String()+": "+where+": the period loop does not run while !<stop>.Load()")
	}
	problems = append(problems, hotPathProblems(fset, loop.Body, where, hotNames)...)
	for _, st := range rest[1:] {
		r, ok := st.(*ast.ReturnStmt)
		if !ok || len(r.Results) != 1 || callName(r.Results[0]) != "nil" {
			problems = append(problems, fset.Position(st.Pos()).String()+": "+where+": only `return nil` may follow the period loop")
		}
	}
	return problems
}

// hotPathProblems lists what node does that the real-time hot path must not do.
func hotPathProblems(fset *token.FileSet, node ast.Node, where string, hotNames map[string]bool) []string {
	var problems []string
	ast.Inspect(node, func(n ast.Node) bool {
		bad := ""
		switch e := n.(type) {
		case *ast.SelectStmt:
			bad = "select"
		case *ast.SendStmt:
			bad = "channel send"
		case *ast.UnaryExpr:
			if e.Op == token.ARROW {
				bad = "channel receive"
			}
		case *ast.GoStmt:
			bad = "go statement"
		case *ast.DeferStmt:
			bad = "defer"
		case *ast.FuncLit:
			bad = "closure"
		case *ast.CompositeLit:
			switch ct := e.Type.(type) {
			case *ast.MapType:
				bad = "map literal"
			case *ast.ArrayType:
				if ct.Len == nil {
					bad = "slice literal"
				}
			}
		case *ast.CallExpr:
			name := callName(e.Fun)
			switch {
			case name == "make" || name == "new" || name == "append" || name == "panic":
				bad = "call to " + name
			case name == "Lock" || name == "Unlock" || name == "RLock" || name == "RUnlock" || name == "TryLock":
				bad = "mutex " + name
			case hotNames[name] || hotPathCalls[name] || name == "conversion":
			default:
				bad = "call to " + name + " (not a hot-path function)"
			}
		case *ast.SelectorExpr:
			if e.Sel.Name == "mu" {
				bad = "access to the mutex-guarded f.mu"
			}
		}
		if bad != "" {
			problems = append(problems, fset.Position(n.Pos()).String()+": "+where+": "+bad)
		}
		return true
	})
	return problems
}
