package analyzer

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const mockWorkerSrc = `package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func putLE32(b []byte, v uint32) {
	binary.LittleEndian.PutUint32(b, v)
}

func appendPID(role string) {
	p := os.Getenv("MOCK_AVDEC_PIDLOG")
	if p == "" {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(f, "%s:%d\n", role, os.Getpid())
	_ = f.Close()
}

func makeHeader(stereo bool) []byte {
	h := make([]byte, 40)
	if stereo {
		copy(h[:4], "EXA3")
	} else {
		copy(h[:4], "EXA2")
	}
	putLE32(h[4:8], 44100)
	if stereo {
		putLE32(h[8:12], 2)
	} else {
		putLE32(h[8:12], 1)
	}
	putLE32(h[12:16], 16)
	copy(h[16:32], "flac")
	putLE32(h[32:36], 300)
	putLE32(h[36:40], 0)
	return h
}

func makePCM(base float32, frames, ch int) []byte {
	out := make([]byte, frames*ch*4)
	for i := 0; i < frames*ch; i++ {
		v := base + float32(i)*0.001
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}

func writeFrame(w io.Writer, typ byte, payload []byte) error {
	var fh [5]byte
	fh[0] = typ
	putLE32(fh[1:5], uint32(len(payload)))
	if _, err := w.Write(fh[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func baseBias(path string) float32 {
	if strings.Contains(filepath.Base(path), "two") {
		return 0.25
	}
	return -0.5
}

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	if os.Args[1] == "--worker" {
		if os.Getenv("MOCK_AVDEC_UNSUPPORTED") == "1" {
			os.Exit(2)
		}
		_, _ = os.Stdout.Write([]byte("EXW1\x01\x00\x00\x00"))
		for {
			var req [16]byte
			_, err := io.ReadFull(os.Stdin, req[:])
			if err == io.EOF {
				return
			}
			if err != nil || string(req[:4]) != "REQ1" {
				os.Exit(1)
			}
			flags := binary.LittleEndian.Uint32(req[4:8])
			plen := binary.LittleEndian.Uint32(req[12:16])
			pbuf := make([]byte, plen)
			if _, err := io.ReadFull(os.Stdin, pbuf); err != nil {
				os.Exit(1)
			}
			path := string(pbuf)
			stereo := (flags & 1) != 0
			appendPID("worker")

			base := filepath.Base(path)
			switch {
			case strings.Contains(base, "missing"):
				_ = writeFrame(os.Stdout, 'X', []byte("open failed: missing"))
			case strings.Contains(base, "midfail"):
				ch := 1
				if stereo {
					ch = 2
				}
				_ = writeFrame(os.Stdout, 'H', makeHeader(stereo))
				_ = writeFrame(os.Stdout, 'D', makePCM(baseBias(path), 64, ch))
				_ = writeFrame(os.Stdout, 'X', []byte("corrupt mid-stream"))
			case strings.Contains(base, "hang"):
				ch := 1
				if stereo {
					ch = 2
				}
				_ = writeFrame(os.Stdout, 'H', makeHeader(stereo))
				_ = writeFrame(os.Stdout, 'D', makePCM(0.1, 16, ch))
				time.Sleep(5 * time.Second)
				_ = writeFrame(os.Stdout, 'E', nil)
			default:
				ch := 1
				if stereo {
					ch = 2
				}
				pcm := makePCM(baseBias(path), 300, ch)
				_ = writeFrame(os.Stdout, 'H', makeHeader(stereo))
				// Split across two 'D' frames to test frame-boundary assembly.
				cut := (len(pcm) / 3) &^ 3
				_ = writeFrame(os.Stdout, 'D', pcm[:cut])
				_ = writeFrame(os.Stdout, 'D', pcm[cut:])
				_ = writeFrame(os.Stdout, 'E', nil)
			}
		}
	}

	if os.Args[1] == "--framed" || os.Args[1] == "--framed-stereo" {
		if len(os.Args) < 3 {
			os.Exit(2)
		}
		stereo := os.Args[1] == "--framed-stereo"
		path := os.Args[2]
		appendPID("oneshot")
		base := filepath.Base(path)
		if strings.Contains(base, "missing") {
			fmt.Fprintln(os.Stderr, "open failed: missing")
			os.Exit(1)
		}
		ch := 1
		if stereo {
			ch = 2
		}
		_, _ = os.Stdout.Write(makeHeader(stereo))
		_, _ = os.Stdout.Write(makePCM(baseBias(path), 300, ch))
		return
	}
	os.Exit(2)
}
`

func buildMockAVDecBinary(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "mock.go")
	if err := os.WriteFile(src, []byte(mockWorkerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", bin, src)
	env := append(os.Environ(),
		"GOOS="+runtime.GOOS,
		"GOARCH="+runtime.GOARCH,
		"CGO_ENABLED=0",
	)
	if runtime.GOARCH == "arm" {
		env = append(env, "GOARM=7")
	}
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build mock helper: %v\n%s", err, out)
	}
	return bin
}

func readAllMonoStream(t *testing.T, s MonoStream) []float32 {
	t.Helper()
	var out []float32
	buf := make([]float32, 77) // intentionally prime to span worker frame boundaries
	for {
		n, err := s.ReadMono(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return out
			}
			t.Fatalf("ReadMono: %v", err)
		}
	}
}

func readAllStereoStream(t *testing.T, s *AVDecStereoStream) ([]float32, []float32) {
	t.Helper()
	var outL, outR []float32
	lbuf := make([]float32, 73)
	rbuf := make([]float32, 73)
	for {
		n, err := s.ReadChannels(lbuf, rbuf)
		outL = append(outL, lbuf[:n]...)
		outR = append(outR, rbuf[:n]...)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return outL, outR
			}
			t.Fatalf("ReadChannels: %v", err)
		}
	}
}

func readPIDLines(t *testing.T, logPath string) []string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, ln := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	return lines
}

type ctxOnlyTicker struct{ ctx context.Context }

func (c ctxOnlyTicker) Tick() error              { return c.ctx.Err() }
func (c ctxOnlyTicker) Context() context.Context { return c.ctx }

func TestAVDecWorkerPoolReuseParityAndRecovery(t *testing.T) {
	bin := buildMockAVDecBinary(t, "mock-avdec")
	pidLog := filepath.Join(t.TempDir(), "pids.log")
	t.Setenv("ENGINEX_AVDEC", bin)
	t.Setenv("MOCK_AVDEC_PIDLOG", pidLog)
	t.Setenv("ENGINEX_AVDEC_NO_WORKER", "")
	shutdownAVDecWorkerPool()
	t.Cleanup(shutdownAVDecWorkerPool)

	// 1. Sequential mono & stereo requests reuse the exact same worker PID.
	s1, err := OpenAVDecFramed("/tmp/one.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	wMono1 := readAllMonoStream(t, s1)
	_ = s1.Close()

	s2, err := OpenAVDecFramedStereo("/tmp/two.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	wL, wR := readAllStereoStream(t, s2)
	_ = s2.Close()

	// 2. 'X' error before 'H' surfaces error and keeps the same worker PID alive.
	if _, err := OpenAVDecFramed("/tmp/missing.flac", 0, nil); err == nil || !strings.Contains(err.Error(), "open failed: missing") {
		t.Fatalf("expected 'X' open error, got %v", err)
	}

	// 3. 'X' error mid-stream (after 'H'+'D') surfaces error during ReadMono AND keeps worker alive!
	sMid, err := OpenAVDecFramed("/tmp/midfail.flac", 0, nil)
	if err != nil {
		t.Fatalf("unexpected header error on midfail: %v", err)
	}
	buf := make([]float32, 128)
	var midErr error
	for {
		_, rerr := sMid.ReadMono(buf)
		if rerr != nil {
			midErr = rerr
			break
		}
	}
	_ = sMid.Close()
	if midErr == nil || !strings.Contains(midErr.Error(), "corrupt mid-stream") {
		t.Fatalf("expected mid-stream 'X' error, got %v", midErr)
	}

	s3, err := OpenAVDecFramed("/tmp/two.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	wMono2 := readAllMonoStream(t, s3)
	_ = s3.Close()

	lines := readPIDLines(t, pidLog)
	if len(lines) != 5 {
		t.Fatalf("expected 5 worker logs, got %d: %v", len(lines), lines)
	}
	firstPID := lines[0]
	if !strings.HasPrefix(firstPID, "worker:") {
		t.Fatalf("expected worker prefix, got %q", firstPID)
	}
	for i, ln := range lines {
		if ln != firstPID {
			t.Fatalf("request %d did not reuse worker PID: got %q want %q (all=%v)", i, ln, firstPID, lines)
		}
	}

	// 4. Bit-exact PCM parity vs ENGINEX_AVDEC_NO_WORKER=1.
	t.Setenv("ENGINEX_AVDEC_NO_WORKER", "1")
	o1, err := OpenAVDecFramed("/tmp/one.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	refMono1 := readAllMonoStream(t, o1)
	_ = o1.Close()

	o2, err := OpenAVDecFramedStereo("/tmp/two.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	refL, refR := readAllStereoStream(t, o2)
	_ = o2.Close()

	o3, err := OpenAVDecFramed("/tmp/two.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	refMono2 := readAllMonoStream(t, o3)
	_ = o3.Close()

	for i := range refMono1 {
		if math.Float32bits(wMono1[i]) != math.Float32bits(refMono1[i]) {
			t.Fatalf("mono1[%d] bits %#x want %#x", i, math.Float32bits(wMono1[i]), math.Float32bits(refMono1[i]))
		}
	}
	for i := range refMono2 {
		if math.Float32bits(wMono2[i]) != math.Float32bits(refMono2[i]) {
			t.Fatalf("mono2[%d] bits %#x want %#x", i, math.Float32bits(wMono2[i]), math.Float32bits(refMono2[i]))
		}
	}
	for i := range refL {
		if math.Float32bits(wL[i]) != math.Float32bits(refL[i]) || math.Float32bits(wR[i]) != math.Float32bits(refR[i]) {
			t.Fatalf("stereo[%d] mismatch", i)
		}
	}
}

func TestAVDecWorkerEarlyCloseAndContextCancelKillWorker(t *testing.T) {
	bin := buildMockAVDecBinary(t, "mock-avdec-kill")
	pidLog := filepath.Join(t.TempDir(), "pids.log")
	t.Setenv("ENGINEX_AVDEC", bin)
	t.Setenv("MOCK_AVDEC_PIDLOG", pidLog)
	t.Setenv("ENGINEX_AVDEC_NO_WORKER", "")
	shutdownAVDecWorkerPool()
	t.Cleanup(shutdownAVDecWorkerPool)

	// Early Close before EOF must kill and discard the worker (new PID afterwards).
	s, err := OpenAVDecFramed("/tmp/one.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	var head [8]float32
	if _, err := s.ReadMono(head[:]); err != nil {
		t.Fatalf("read partial: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("early Close: %v", err)
	}

	sNext, err := OpenAVDecFramed("/tmp/one.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = readAllMonoStream(t, sNext)
	_ = sNext.Close()

	// Context cancel mid-stream must unblock promptly and kill the hanging worker cleanly under -race.
	ctx, cancel := context.WithCancel(context.Background())
	sHang, err := OpenAVDecFramed("/tmp/hang.flac", 0, ctxOnlyTicker{ctx})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	go func() {
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	tmp := make([]float32, 64)
	var cancelErr error
	for {
		_, err := sHang.ReadMono(tmp)
		if err != nil {
			cancelErr = err
			break
		}
	}
	_ = sHang.Close()
	if !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", cancelErr)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("context cancel took too long: %s", time.Since(start))
	}

	// Next request after canceled hang must spawn another fresh PID and succeed.
	sAfter, err := OpenAVDecFramed("/tmp/two.flac", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = readAllMonoStream(t, sAfter)
	_ = sAfter.Close()

	lines := readPIDLines(t, pidLog)
	if len(lines) != 4 {
		t.Fatalf("expected 4 pid entries, got %d: %v", len(lines), lines)
	}
	if lines[0] == lines[1] || lines[1] != lines[2] || lines[2] == lines[3] {
		t.Fatalf("expected pool reuse on clean EOF and fresh PIDs after kill/cancel: %v", lines)
	}
}

func TestAVDecWorkerSkipsShellScriptAndUnsupportedBinary(t *testing.T) {
	dir := t.TempDir()
	shPath := filepath.Join(dir, "fake-avdec.sh")
	script := "#!/bin/sh\nif [ \"$1\" != \"--framed\" ]; then exit 2; fi\nprintf 'EXA2'\n" +
		"perl -e 'print pack(\"VVV\", 44100, 1, 16) . \"flac\" . (\"\\0\" x 12) . pack(\"VV\", 4, 0) . pack(\"f<4\", 0.1, 0.2, 0.3, 0.4)'\n"
	// Avoid perl dependency: use python3 in shell script.
	script = "#!/bin/sh\nif [ \"$1\" != \"--framed\" ]; then exit 2; fi\nexec python3 -c '\nimport sys, struct\nsys.stdout.buffer.write(b\"EXA2\" + struct.pack(\"<III\", 44100, 1, 16) + b\"flac\".ljust(16, b\"\\0\") + struct.pack(\"<Q\", 4) + struct.pack(\"<4f\", 0.1, 0.2, 0.3, 0.4))\n'\n"
	if err := os.WriteFile(shPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", shPath)
	t.Setenv("ENGINEX_AVDEC_NO_WORKER", "")
	shutdownAVDecWorkerPool()
	t.Cleanup(shutdownAVDecWorkerPool)

	s, err := OpenAVDecFramed("/tmp/dummy.flac", 0, nil)
	if err != nil {
		t.Fatalf("shell fallback OpenAVDecFramed: %v", err)
	}
	pcm := readAllMonoStream(t, s)
	_ = s.Close()
	if len(pcm) != 4 {
		t.Fatalf("shell fallback len=%d want 4", len(pcm))
	}

	// Unsupported native executable (--worker exits 2) falls back to --framed and caches capability.
	bin := buildMockAVDecBinary(t, "mock-avdec-legacy")
	t.Setenv("ENGINEX_AVDEC", bin)
	t.Setenv("MOCK_AVDEC_UNSUPPORTED", "1")
	pidLog := filepath.Join(dir, "legacy-pids.log")
	t.Setenv("MOCK_AVDEC_PIDLOG", pidLog)

	for i := 0; i < 2; i++ {
		sl, err := OpenAVDecFramed("/tmp/one.flac", 0, nil)
		if err != nil {
			t.Fatalf("legacy fallback iter=%d: %v", i, err)
		}
		got := readAllMonoStream(t, sl)
		_ = sl.Close()
		if len(got) != 300 {
			t.Fatalf("legacy fallback len=%d want 300", len(got))
		}
	}
	for _, ln := range readPIDLines(t, pidLog) {
		if !strings.HasPrefix(ln, "oneshot:") {
			t.Fatalf("expected oneshot fallback after exit 2, got %q", ln)
		}
	}
}

func TestAVDecWorkerRealBinaryIfAvailable(t *testing.T) {
	bin := FindAVDecBinary()
	if bin == "" {
		t.Skip("real enginex-avdec not installed")
	}
	if err := exec.Command(bin, "--check").Run(); err != nil {
		t.Skipf("real enginex-avdec --check unavailable on this host: %v", err)
	}
	wavPath := filepath.Join(t.TempDir(), "test.wav")
	pcm := make([]float32, 4410)
	for i := range pcm {
		pcm[i] = float32(0.4 * math.Sin(2*math.Pi*440*float64(i)/44100))
	}
	if err := writeTestWAV16(wavPath, 44100, 1, pcm); err != nil {
		t.Fatal(err)
	}

	shutdownAVDecWorkerPool()
	t.Cleanup(shutdownAVDecWorkerPool)

	s1, err := OpenAVDecFramed(wavPath, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	w1 := readAllMonoStream(t, s1)
	_ = s1.Close()

	s2, err := OpenAVDecFramed(wavPath, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	w2 := readAllMonoStream(t, s2)
	_ = s2.Close()

	t.Setenv("ENGINEX_AVDEC_NO_WORKER", "1")
	o1, err := OpenAVDecFramed(wavPath, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref := readAllMonoStream(t, o1)
	_ = o1.Close()

	if len(w1) != len(ref) || len(w2) != len(ref) {
		t.Fatalf("real binary len mismatch: w1=%d w2=%d ref=%d", len(w1), len(w2), len(ref))
	}
	for i := range ref {
		if math.Float32bits(w1[i]) != math.Float32bits(ref[i]) || math.Float32bits(w2[i]) != math.Float32bits(ref[i]) {
			t.Fatalf("real binary sample[%d] mismatch", i)
		}
	}
}

func TestOpenStreamWithTimelineMatchesOpenStream(t *testing.T) {
	wavPath := filepath.Join(t.TempDir(), "tone.wav")
	pcm := make([]float32, 2048)
	for i := range pcm {
		pcm[i] = float32(0.3 * math.Sin(2*math.Pi*220*float64(i)/44100))
	}
	if err := writeTestWAV16(wavPath, 44100, 2, pcm); err != nil {
		t.Fatal(err)
	}
	ti, err := ProbeTimeline(wavPath)
	if err != nil {
		t.Fatalf("ProbeTimeline failed on WAV: %v", err)
	}
	s1, err := OpenStream(wavPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := readAllMonoStream(t, s1)
	_ = s1.Close()

	s2, err := OpenStreamWithTimeline(wavPath, ti, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := readAllMonoStream(t, s2)
	_ = s2.Close()

	if len(got) != len(want) {
		t.Fatalf("OpenStreamWithTimeline len=%d want %d", len(got), len(want))
	}
	for i := range want {
		if math.Float32bits(got[i]) != math.Float32bits(want[i]) {
			t.Fatalf("sample[%d] mismatch", i)
		}
	}
}

func writeTestWAV16(path string, sr, ch int, mono []float32) error {
	dataBytes := len(mono) * ch * 2
	hdr := make([]byte, 44)
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(36+dataBytes))
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], uint16(ch))
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sr*ch*2))
	binary.LittleEndian.PutUint16(hdr[32:34], uint16(ch*2))
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], uint32(dataBytes))

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(hdr); err != nil {
		return err
	}
	pcmBytes := make([]byte, dataBytes)
	off := 0
	for _, s := range mono {
		v := int16(math.Round(float64(s) * 32767))
		for c := 0; c < ch; c++ {
			binary.LittleEndian.PutUint16(pcmBytes[off:off+2], uint16(v))
			off += 2
		}
	}
	_, err = f.Write(pcmBytes)
	return err
}
