package webui

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// End-to-end conformance between the Engine hook's REAL analyzer client (cut out of
// tools/ui-mod/engine_ui_hook.c into tools/ui-mod/test_analyzer_client.c) and this package's REAL
// analyzer service on a Unix socket. It is skipped unless ENGINEX_HOOK_HARNESS names the compiled
// harness; run it with tools/ui-mod/test_analyzer_conformance.sh, as root, which gives the test a
// private mount namespace: the hook derives the library from a /media/<drive>/ path, so the test
// bind-mounts its library root at /media/UNTITLED. The test track is generated (a synthetic
// 3-minute, 124 BPM click pattern): no copyrighted audio.

type hookClient struct {
	t       *testing.T
	bin     string
	sock    string
	outDir  string
	lastOut string
}

// run executes the hook client for one audio path; ok is true when its validator accepted a 200.
func (c *hookClient) run(path string) (ok bool, bpm float64, parts [3][]byte) {
	c.t.Helper()
	cmd := exec.Command(c.bin, c.sock, path, c.outDir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr // the hook client's own debug lines
	out, err := cmd.Output()
	if stderr.Len() > 0 {
		c.t.Logf("hook client: %s", strings.TrimSpace(stderr.String()))
	}
	if err != nil {
		c.t.Fatalf("hook client: %v\n%s%s", err, out, stderr.String())
	}
	c.lastOut = strings.TrimSpace(string(out))
	if c.lastOut == "FAILOPEN" {
		return false, 0, parts
	}
	if i := strings.Index(c.lastOut, "\nFREE="); i >= 0 {
		if c.lastOut[i+1:] != "FREE=ok" {
			c.t.Logf("CONTRACT MISMATCH (hook lane): free(p.buf) after a successful oa_bgx_request crashes; p.buf points inside the response buffer, not at its malloc base")
		}
		c.lastOut = c.lastOut[:i]
	}
	m := regexp.MustCompile(`^OK bpm=(\S+) len=(\d+),(\d+),(\d+)$`).FindStringSubmatch(c.lastOut)
	if m == nil {
		c.t.Fatalf("unexpected hook client output %q", out)
	}
	bpm, _ = strconv.ParseFloat(m[1], 64)
	for i := range parts {
		b, err := os.ReadFile(filepath.Join(c.outDir, fmt.Sprintf("part%d.bin", i)))
		if err != nil {
			c.t.Fatal(err)
		}
		if n, _ := strconv.Atoi(m[2+i]); n != len(b) {
			c.t.Fatalf("part %d: %d bytes, client says %d", i, len(b), n)
		}
		parts[i] = b
	}
	return true, bpm, parts
}

// rawRequest sends raw bytes on a fresh socket connection and reads until the server closes it.
func rawRequest(t *testing.T, sock string, payload []byte) []byte {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	if _, err := conn.Write(payload); err != nil {
		// The server may close early on an oversized body; the response is still readable.
		t.Logf("write: %v", err)
	}
	b, err := io.ReadAll(conn)
	if err != nil && len(b) == 0 {
		t.Fatalf("read: %v", err)
	}
	return b
}

func httpPost(body string) []byte {
	return []byte(fmt.Sprintf("POST %s HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		AnalyzerTrackRoute, len(body), body))
}

func statusOf(t *testing.T, raw []byte) int {
	t.Helper()
	var code int
	if _, err := fmt.Sscanf(string(raw[:min(len(raw), 16)]), "HTTP/1.1 %d", &code); err != nil {
		t.Fatalf("not an HTTP response: %q", raw[:min(len(raw), 64)])
	}
	return code
}

func TestHookClientConformance(t *testing.T) {
	bin := os.Getenv("ENGINEX_HOOK_HARNESS")
	if bin == "" {
		t.Skip("set ENGINEX_HOOK_HARNESS (see tools/ui-mod/test_analyzer_conformance.sh)")
	}
	h := newAnalyzerSocketHarness(t)

	const media = "/media/UNTITLED"
	if err := os.MkdirAll(media, 0o755); err != nil {
		t.Skipf("cannot create %s: %v", media, err)
	}
	if err := syscall.Mount(h.root, media, "", syscall.MS_BIND, ""); err != nil {
		os.Remove(media)
		t.Skipf("cannot bind-mount the library root (need root and unshare -m): %v", err)
	}
	t.Cleanup(func() { syscall.Unmount(media, 0); os.Remove(media) })

	music := filepath.Join(media, "Music")
	track := filepath.Join(music, "gen124.wav")
	writeBarredWAVBPM(t, track, 124, 180)
	hc := &hookClient{t: t, bin: bin, sock: h.sock, outDir: t.TempDir()}

	// The socket is mode 0600 and the contract's one route is the only one.
	if st, err := os.Stat(h.sock); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode: %v %v", st, err)
	}

	// 1. 200 with a valid EXPF v1 the hook's own validator accepts; BPM and grid sane.
	start := time.Now()
	ok, bpm, parts := hc.run(track)
	t.Logf("3-minute track through the hook client: ok=%v bpm=%.4f in %.1fs", ok, bpm, time.Since(start).Seconds())
	if !ok {
		t.Fatal("hook client rejected the service's reply or the service refused (fail-open)")
	}
	if math.Abs(bpm-124) > 0.5 {
		t.Fatalf("BPM %.4f, want 124 +/- 0.5", bpm)
	}
	if len(parts[0]) != 68 {
		t.Fatalf("trackData is %d bytes, want 68", len(parts[0]))
	}
	if sr := math.Float64frombits(binary.BigEndian.Uint64(parts[0][:8])); sr != 44100 {
		t.Fatalf("trackData sample rate %v", sr)
	}
	if n := binary.BigEndian.Uint64(parts[0][8:16]); n != 180*44100 {
		t.Fatalf("trackData total samples %d, want %d", n, 180*44100)
	}
	// beatData: >ddB header, then two identical grids of (>Q count, count x 24-byte LE markers).
	bd := parts[1]
	if len(bd) < 17+8 {
		t.Fatalf("beatData is %d bytes", len(bd))
	}
	count := int(binary.BigEndian.Uint64(bd[17:25]))
	if count < 2 || 17+(8+24*count)*2 > len(bd) {
		t.Fatalf("beatData: %d markers in %d bytes", count, len(bd))
	}
	grid := bd[25 : 25+24*count]
	if !bytes.Equal(bd[17:17+8+24*count], bd[17+8+24*count:17+2*(8+24*count)]) {
		t.Fatal("the two beatData grids differ")
	}
	off := func(i int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(grid[24*i:])) }
	num := func(i int) int64 { return int64(binary.LittleEndian.Uint64(grid[24*i+8:])) }
	beats := num(count-1) - num(0)
	if beats <= 0 {
		t.Fatalf("beat numbers %d..%d", num(0), num(count-1))
	}
	period := (off(count-1) - off(0)) / float64(beats) / 44100
	if math.Abs(60/period-124) > 0.5 {
		t.Fatalf("grid period %.5f s is %.3f BPM, want 124 +/- 0.5", period, 60/period)
	}
	t.Logf("grid: %d markers, first beat %.3f s, %.3f BPM", count, off(0)/44100, 60/period)
	if len(parts[2]) < 27 {
		t.Fatalf("overview is %d bytes", len(parts[2]))
	}
	// The reply is exactly the native analysis the service itself produces.
	want, err := h.jobs.analyzeTrackNative(track, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(parts[0], want.TrackData) || !bytes.Equal(parts[1], want.BeatData) || !bytes.Equal(parts[2], want.Overview) || bpm != want.BPM {
		t.Fatal("the hook received blobs that differ from the service's native analysis")
	}
	// The service wrote nothing to the library.
	var n int
	h.db.QueryRow(`SELECT COUNT(*) FROM PerformanceData`).Scan(&n)
	if n != 0 {
		t.Fatalf("PerformanceData has %d rows after a load analysis", n)
	}

	// 2. Paths the service must refuse: the hook falls open, and the status is the contract's.
	short := filepath.Join(music, "short.wav")
	writeBarredWAV(t, short, 12)
	inLink := filepath.Join(music, "inlink.wav")
	outside := filepath.Join(t.TempDir(), "outside.wav")
	writeBarredWAV(t, outside, 12)
	outLink := filepath.Join(music, "outlink.wav")
	dirLink := filepath.Join(music, "dirlink")
	for link, target := range map[string]string{inLink: short, outLink: outside, dirLink: filepath.Dir(outside)} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	notes := filepath.Join(music, "notes.txt")
	os.WriteFile(notes, []byte("x"), 0o600)
	body := func(path string) []byte {
		return httpPost(fmt.Sprintf(`{"library":%q,"track_id":0,"path":%q,"sample_rate":0,"format":"","source":"engine-load","timeout_ms":0}`,
			filepath.Join(media, "Engine Library"), path))
	}
	if ok, _, _ := hc.run(inLink); !ok {
		t.Fatalf("control: a symlink that stays inside the roots must be served (%s)", hc.lastOut)
	}
	for _, c := range []struct {
		name, path string
		want       int
	}{
		{"symlink outside the roots", outLink, 422},
		{"symlinked directory outside the roots", filepath.Join(dirLink, "outside.wav"), 422},
		{"dot-dot escape", music + "/../../../etc/passwd", 422},
		{"missing file", filepath.Join(music, "missing.wav"), 404},
		{"directory", music, 422},
		{"not audio", notes, 422},
	} {
		if ok, _, _ := hc.run(c.path); ok {
			t.Errorf("%s: the hook received a 200", c.name)
		}
		if got := statusOf(t, rawRequest(t, h.sock, body(c.path))); got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}

	// A stock-libav HE-AAC-like M4A is unavailable on the deck helper. The service must
	// reject it promptly so the hook falls back to Engine without waiting for the analysis deadline.
	heaac := filepath.Join(music, "unsupported-heaac.m4a")
	if err := os.WriteFile(heaac, []byte{
		0, 0, 0, 24, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0,
		'M', '4', 'A', ' ', 'm', 'p', '4', '2',
	}, 0o600); err != nil {
		t.Fatal(err)
	}
	startUnsupported := time.Now()
	if ok, _, _ := hc.run(heaac); ok {
		t.Fatal("unsupported HE-AAC-like M4A was accepted by the hook client")
	}
	if got := statusOf(t, rawRequest(t, h.sock, body(heaac))); got != http.StatusUnprocessableEntity {
		t.Fatalf("unsupported HE-AAC-like M4A status %d, want 422", got)
	}
	if elapsed := time.Since(startUnsupported); elapsed > 10*time.Second {
		t.Fatalf("unsupported HE-AAC-like M4A took %s, want prompt rejection", elapsed)
	}

	// 3. 408 on deadline (floor forced to 1 ms, timeout_ms=0 as the hook sends): fail-open, no state.
	h.waitSlotFree()
	oldMin, oldMax := analyzerMinTimeout, analyzerMaxTimeout
	analyzerMinTimeout, analyzerMaxTimeout = time.Millisecond, time.Millisecond
	if ok, _, _ := hc.run(track); ok {
		t.Error("deadline: the hook received a 200")
	}
	if got := statusOf(t, rawRequest(t, h.sock, body(track))); got != 408 {
		t.Errorf("deadline: status %d, want 408", got)
	}
	analyzerMinTimeout, analyzerMaxTimeout = oldMin, oldMax
	h.db.QueryRow(`SELECT COUNT(*) FROM PerformanceData`).Scan(&n)
	if n != 0 {
		t.Errorf("a 408 left %d PerformanceData rows", n)
	}
	if ok, _, _ := hc.run(short); !ok {
		t.Errorf("the service must recover after a 408 (%s)", hc.lastOut)
	}

	// 4. One response per connection: two pipelined requests get one response, then EOF.
	two := append(body(short+".nope"), body(short+".nope")...)
	raw := rawRequest(t, h.sock, two)
	if c := bytes.Count(raw, []byte("HTTP/1.1 ")); c != 1 {
		t.Errorf("%d responses on one connection, want 1:\n%q", c, raw)
	}
	// A 200 is not chunked (the hook reads to EOF and does not de-chunk) and ends the connection.
	raw = rawRequest(t, h.sock, body(short))
	head, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	if statusOf(t, raw) != 200 || bytes.Contains(bytes.ToLower(head), []byte("chunked")) || !bytes.Contains(bytes.ToLower(head), []byte("connection: close")) {
		t.Errorf("200 head: %q", head)
	}

	// 5. The request bound is 8 KiB: a JSON body of exactly 8192 bytes is read, one byte more is not.
	pad := func(total int) string {
		base := fmt.Sprintf(`{"path":%q,"source":"engine-load","pad":""}`, short)
		return strings.Replace(base, `"pad":""`, `"pad":"`+strings.Repeat("a", total-len(base))+`"`, 1)
	}
	at, over := pad(8192), pad(8193)
	if len(at) != 8192 || len(over) != 8193 {
		t.Fatalf("test bodies are %d and %d bytes", len(at), len(over))
	}
	if got := statusOf(t, rawRequest(t, h.sock, httpPost(at))); got != 200 {
		t.Errorf("8192-byte request: status %d, want 200", got)
	}
	if got := statusOf(t, rawRequest(t, h.sock, httpPost(over))); got != 422 {
		t.Errorf("8193-byte request: status %d, want 422", got)
	}
}

// The hook reads the reply to EOF and does not de-chunk it, so a 200 must carry Content-Length
// (Go would otherwise send a body over 2 KiB with Transfer-Encoding: chunked).
func TestAnalyzerSocket200HasContentLengthNotChunked(t *testing.T) {
	h := newAnalyzerSocketHarness(t)
	file := filepath.Join(h.root, "Music", "cl.wav")
	writeBarredWAV(t, file, 12)
	raw := rawRequest(t, h.sock, httpPost(fmt.Sprintf(`{"path":%q,"source":"engine-load"}`, file)))
	head, body, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	if statusOf(t, raw) != 200 {
		t.Fatalf("status: %q", head)
	}
	low := bytes.ToLower(head)
	if bytes.Contains(low, []byte("chunked")) || !bytes.Contains(low, []byte(fmt.Sprintf("content-length: %d\r\n", len(body)))) && !bytes.HasSuffix(low, []byte(fmt.Sprintf("content-length: %d", len(body)))) {
		t.Fatalf("200 head must have Content-Length %d and no chunking: %q", len(body), head)
	}
	if len(body) < 2048 || !bytes.HasPrefix(body, []byte("EXPF")) {
		t.Fatalf("body %d bytes, starts %q", len(body), body[:min(4, len(body))])
	}
}
