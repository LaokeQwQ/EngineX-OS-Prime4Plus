package stems

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPacked4StemsPreservesNonZeroResidualAndForwardsVersions(t *testing.T) {
	// Mock official worker: verifies ENGINEX_STEMS_PACKED_STEMS=4, ENGINEX_STEMS_HV, ENGINEX_STEMS_PV,
	// echoes official greeting, and outputs 4 stems whose sum != mix (non-zero residual).
	tmp := t.TempDir()
	envLog := filepath.Join(tmp, "env.txt")
	workerPy := filepath.Join(tmp, "mock_official.py")
	script := `import os, struct, sys
with open(os.environ["TEST_ENV_LOG"], "w") as f:
    f.write("HV=" + os.environ.get("ENGINEX_STEMS_HV", "") + "\n")
    f.write("PV=" + os.environ.get("ENGINEX_STEMS_PV", "") + "\n")
    f.write("PACKED=" + os.environ.get("ENGINEX_STEMS_PACKED_STEMS", "") + "\n")

inp, out = sys.stdin.buffer, sys.stdout.buffer
def read_hdr():
    fields = {}
    while True:
        line = inp.readline()
        if not line:
            return None if not fields else fields
        if line in (b"\n", b"\r\n"):
            return fields
        k, _, v = line.strip().partition(b"=")
        fields[k] = v

out.write(b"preparing=initialising\nsession=0123456789ABCDEF\n\n")
out.flush()
init = read_hdr()
ch = int(init[b"numChannels"])
out.write(f"preparing=done\nnumReturnChannels={ch * 4}\n\n".encode())
out.flush()

while True:
    h = read_hdr()
    if h is None:
        break
    act = h.get(b"action")
    if act == b"block":
        n = int(h[b"numSamples"])
        raw = inp.read(n * ch * 4)
        vals = struct.unpack(f"<{n * ch}f", raw)
        # 4 stems with deliberate non-zero residual: v=0.2*x, b=0.1*x, d=0.05*x, m=0.15*x+0.25
        stems = []
        for mult, bias in ((0.20, 0.0), (0.10, 0.0), (0.05, 0.0), (0.15, 0.25)):
            stems.extend(v * mult + bias for v in vals)
        out.write(f"returnFrames={n}\n\n".encode() + struct.pack(f"<{len(stems)}f", *stems))
        out.flush()
    elif act == b"done":
        out.write(b"returnFrames=0\n\n")
        out.flush()
        break
`
	if err := os.WriteFile(workerPy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_ENV_LOG", envLog)

	const secret = "official-test-secret"
	b := &Backend{
		Secret: secret,
		Name:   OfficialEngine,
		Worker: []string{"python3", "-u", workerPy},
		Slot:   make(chan struct{}, 1),
	}
	respHeaderCh := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.ServeHTTP(w, r)
		respHeaderCh <- w.Header().Get(PackedStemsHeader)
	}))
	defer srv.Close()

	// Build 1 stereo block of 16 frames
	const nFrames = 16
	const ch = 2
	mix := make([]float32, ch*nFrames)
	for i := range mix {
		mix[i] = float32(0.4 * math.Sin(float64(i)*0.3))
	}
	var pcm bytes.Buffer
	_ = binary.Write(&pcm, binary.LittleEndian, mix)

	ctx, cancel := context.WithTimeout(WithVersions(context.Background(), "1.2.3", "1.6.0"), 5*time.Second)
	defer cancel()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := Proxy(ctx, srv.URL, secret, inR, outW)
		outW.CloseWithError(err)
		done <- err
	}()

	// Read official greeting first (full-duplex)
	greeting := make([]byte, len("preparing=initialising\nsession=0123456789ABCDEF\n\n"))
	if _, err := io.ReadFull(outR, greeting); err != nil {
		t.Fatalf("read greeting: %v", err)
	}
	if !strings.Contains(string(greeting), "session=0123456789ABCDEF") {
		t.Fatalf("unexpected greeting: %q", greeting)
	}

	req := append([]byte("version=1.6.0\nnumChannels=2\nsampleRate=44100\nmaxBlockSize=16\nsession=FEDCBA9876543210\n\naction=block\nnumSamples=16\n\n"), pcm.Bytes()...)
	req = append(req, []byte("action=done\n\n")...)
	if _, err := inW.Write(req); err != nil {
		t.Fatalf("write input: %v", err)
	}
	inW.Close()

	rest, err := io.ReadAll(outR)
	if err != nil {
		t.Fatalf("read rest: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Proxy failed: %v", err)
	}
	if gotRespHeader := <-respHeaderCh; gotRespHeader != "4" {
		t.Fatalf("response %s = %q, want 4", PackedStemsHeader, gotRespHeader)
	}

	envBytes, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	envText := string(envBytes)
	for _, want := range []string{"HV=1.2.3", "PV=1.6.0", "PACKED=4"} {
		if !strings.Contains(envText, want) {
			t.Fatalf("worker env missing %q:\n%s", want, envText)
		}
	}

	// Verify stem 3 (melody) equals 0.15*x+0.25, NOT residual (0.65*x)
	marker := []byte("returnFrames=16\n\n")
	idx := bytes.Index(rest, marker)
	if idx < 0 {
		t.Fatalf("missing returnFrames=16 in output: %q", rest)
	}
	rawStems := rest[idx+len(marker) : idx+len(marker)+8*nFrames*4]
	got := make([]float32, 8*nFrames)
	if err := binary.Read(bytes.NewReader(rawStems), binary.LittleEndian, got); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < ch*nFrames; i++ {
		wantMelody := mix[i]*0.15 + 0.25
		gotMelody := got[6*nFrames+i]
		if math.Abs(float64(gotMelody-wantMelody)) > 0.002 {
			t.Fatalf("melody[%d] = %.4f, want %.4f (3-stem residual would have been %.4f)",
				i, gotMelody, wantMelody, mix[i]*0.65)
		}
	}
}

func TestCleanVersionRejectsInjection(t *testing.T) {
	if got := cleanVersion(" 1.6.0 "); got != "1.6.0" {
		t.Fatalf("cleanVersion valid = %q, want 1.6.0", got)
	}
	for _, bad := range []string{"", "1.0;rm -rf /", "-flag", "1.0.0\nEvil: 1", "1..0", strings.Repeat("1", 40)} {
		if got := cleanVersion(bad); got != "" {
			t.Fatalf("cleanVersion(%q) = %q, want empty", bad, got)
		}
	}
}

func TestSessionFeedOutPacked4ByteCount(t *testing.T) {
	s := &Session{Packed: true, PackedStems: 4}
	s.FeedOut([]byte("numReturnChannels=8\n\nreturnFrames=10\n\n"))
	if err := s.Err(); err != nil {
		t.Fatalf("FeedOut error: %v", err)
	}
	// 10 frames * 8 channels * 2 bytes (int16) = 160 bytes (vs 120 bytes for 3-stem)
	if s.out.skip != 160 {
		t.Fatalf("PackedStems=4 skip = %d, want 160", s.out.skip)
	}
}

func TestPipelineAACArrivedSafeBeforeNumReturnChannels(t *testing.T) {
	p := newPipeline(io.Discard)
	// Calling aacArrived before numReturnChannels is known must NOT drop aac or panic.
	p.aacArrived()
	if p.err != nil {
		t.Fatalf("unexpected pipeline error: %v", p.err)
	}
}
