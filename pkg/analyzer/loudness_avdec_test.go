package analyzer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// exaHeader is the 40-byte EXA2/EXA3 header (or 32-byte legacy EXAD) enginex-avdec writes: magic, rate, source channels, bits, codec name (+ u64 total_frames for EXA2/EXA3).
func exaHeader(magic string, sr, srcChannels int, codec string) []byte {
	hdrLen := 32
	if magic == "EXA2" || magic == "EXA3" {
		hdrLen = 40
	}
	hdr := make([]byte, hdrLen)
	copy(hdr[0:4], magic)
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(sr))
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(srcChannels))
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], codec)
	return hdr
}

func f32le(vals ...float32) []byte {
	b := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	return b
}

func interleave(l, r []float32) []float32 {
	out := make([]float32, 2*len(l))
	for i := range l {
		out[2*i], out[2*i+1] = l[i], r[i]
	}
	return out
}

// stereoHelper installs a script as enginex-avdec. --framed-stereo answers with payload; every other mode runs
// other (shell). Each run appends its mode to calls.
func stereoHelper(t *testing.T, dir string, payload []byte, other string) (calls string) {
	t.Helper()
	pf := writeFile(t, dir, "stereo-payload.bin", payload)
	calls = filepath.Join(dir, "stereo-calls")
	script := "#!/bin/sh\necho \"$1\" >> '" + calls + "'\ncase \"$1\" in\n--framed-stereo) cat '" + pf + "' ;;\n*) " + other + " ;;\nesac\n"
	sp := writeFile(t, dir, "avdec-stereo.sh", []byte(script))
	if err := os.Chmod(sp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", sp)
	return calls
}

func callsOf(calls string) []string {
	b, _ := os.ReadFile(calls)
	return strings.Fields(string(b))
}

func TestMeasureFileLoudnessAVDecStereo(t *testing.T) {
	dir := t.TempDir()
	const sr = 44100
	l, r := loudProgramme(sr)
	want := stereoLUFS(t, l, r, sr)
	pcm := append(exaHeader("EXA3", sr, 2, "aac"), f32le(interleave(l, r)...)...)
	calls := stereoHelper(t, dir, pcm, "exit 1")
	m4a := writeFile(t, dir, "song.m4a", ftypM4Atest())
	got, err := MeasureFileLoudness(m4a, nil)
	if err != nil || !got.Stereo || math.Abs(got.LUFS-want.LUFS) > 1e-6 || math.Abs(got.PeakDB-want.PeakDBFS()) > 1e-6 {
		t.Fatalf("m4a on the helper's stereo output: %+v err=%v, want %.4f LUFS peak %.4f stereo", got, err, want.LUFS, want.PeakDBFS())
	}
	if c := callsOf(calls); len(c) != 1 || c[0] != "--framed-stereo" {
		t.Errorf("the helper ran as %v, want once in --framed-stereo", c)
	}
	// Mono source via EXA3: 1-channel payload at full level, measured as dual mono with Stereo=true.
	dirMono := t.TempDir()
	wantMono, _ := MeasureLoudness(l, sr)
	monoPCM := append(exaHeader("EXA3", sr, 1, "aac"), f32le(l...)...)
	stereoHelper(t, dirMono, monoPCM, "exit 1")
	gotMono, err := MeasureFileLoudness(writeFile(t, dirMono, "mono.m4a", ftypM4Atest()), nil)
	if err != nil || !gotMono.Stereo || math.Abs(gotMono.LUFS-wantMono.LUFS) > 1e-6 || math.Abs(gotMono.PeakDB-wantMono.PeakDBFS()) > 1e-6 {
		t.Errorf("mono EXA3: %+v err=%v, want %.4f LUFS peak %.4f stereo", gotMono, err, wantMono.LUFS, wantMono.PeakDBFS())
	}
	// The mono mix would have read lower: the test is about the pair.
	mono := make([]float32, len(l))
	for i := range l {
		mono[i] = (l[i] + r[i]) / 2
	}
	if m, _ := MeasureLoudness(mono, sr); math.Abs(m.LUFS-want.LUFS) < 0.2 {
		t.Fatalf("test programme: mono mix %.3f too close to the pair %.3f", m.LUFS, want.LUFS)
	}

	// More than two channels: the helper's mixdown is measured, and Stereo says it is not the real channels.
	dir2 := t.TempDir()
	stereoHelper(t, dir2, append(exaHeader("EXA3", sr, 6, "pcm_s16le"), f32le(interleave(l, r)...)...), "exit 1")
	got, err = MeasureFileLoudness(writeFile(t, dir2, "six.wav", sixChannelWAV(t)), nil)
	if err != nil || got.Stereo || math.Abs(got.LUFS-want.LUFS) > 1e-6 {
		t.Errorf("6 channels: %+v err=%v, want the mixdown %.4f with Stereo=false", got, err, want.LUFS)
	}
}

func sixChannelWAV(t *testing.T) []byte {
	t.Helper()
	const sr, n = 48000, 4800
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+12*n))
	b.WriteString("WAVEfmt ")
	putLE(&b, uint32(16), uint16(1), uint16(6), uint32(sr), uint32(sr*12), uint16(12), uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(12*n))
	b.Write(make([]byte, 12*n))
	return b.Bytes()
}

// A helper that cannot do the stereo mode (an install from before it: it does not know the flag), or that fails on
// the file, leaves the measurement to the readers that need no stereo mode.
func TestMeasureFileLoudnessAVDecStereoFallback(t *testing.T) {
	const sr = 32000
	mp3, err := base64.StdEncoding.DecodeString(loudnessMP3Fixture)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		payload []byte // what --framed-stereo prints
		other   string
	}{
		"old helper":      {nil, "exit 2"},                                                           // fails on the unknown mode
		"wrong magic":     {append(exaHeader("EXAD", sr, 2, "mp3"), f32le(0, 0, 0, 0)...), "exit 2"}, // mono header on the stereo mode
		"no output":       {nil, "exit 0"},
		"header only":     {exaHeader("EXA3", sr, 2, "mp3"), "exit 2"},
		"legacy magic":    {append(exaHeader("EXA2", sr, 2, "mp3"), f32le(0, 0, 0, 0)...), "exit 2"},
		"garbage payload": {[]byte("not a header at all, not a header at all"), "exit 2"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			// A script that exits 1 after the payload, like a decoder that dies half way.
			calls := stereoHelper(t, dir, tc.payload, tc.other)
			path := writeFile(t, dir, "fixture.mp3", mp3)
			got, err := MeasureFileLoudness(path, nil)
			if err != nil || !got.Stereo || math.Abs(got.LUFS-(-23.0)) > 0.6 {
				t.Fatalf("mp3 with a failing helper: %+v err=%v, want the native stereo reading (about -23.0)", got, err)
			}
			if c := callsOf(calls); len(c) == 0 || c[0] != "--framed-stereo" {
				t.Errorf("the helper was not tried first: %v", c)
			}
		})
	}
	// An M4A has no native reader: the helper's mono mix (as before) when the stereo mode fails.
	dir := t.TempDir()
	x := cosine(1000, -23, 10, 48000)
	fakeHelper(t, dir, "aac", 48000, x)
	got, err := MeasureFileLoudness(writeFile(t, dir, "song.m4a", ftypM4Atest()), nil)
	want, _ := MeasureLoudness(x, 48000)
	if err != nil || got.Stereo || math.Abs(got.LUFS-want.LUFS) > 0.02 {
		t.Errorf("m4a, helper without the stereo mode: %+v err=%v, want mono mix %.3f", got, err, want.LUFS)
	}
}

// The helper dies after a good part of the stream: the file is read again by the other readers, not accepted short.
func TestMeasureFileLoudnessAVDecStereoDiesHalfWay(t *testing.T) {
	dir := t.TempDir()
	const sr = 32000
	mp3, _ := base64.StdEncoding.DecodeString(loudnessMP3Fixture)
	half := append(exaHeader("EXA3", sr, 2, "mp3"), f32le(interleave(cosine(1000, -3, 1, sr), cosine(1000, -3, 1, sr))...)...)
	pf := writeFile(t, dir, "half.bin", half)
	script := writeFile(t, dir, "avdec.sh", []byte("#!/bin/sh\ncat '"+pf+"'\nexit 1\n"))
	os.Chmod(script, 0o755)
	t.Setenv("ENGINEX_AVDEC", script)
	got, err := MeasureFileLoudness(writeFile(t, dir, "fixture.mp3", mp3), nil)
	if err != nil || !got.Stereo || math.Abs(got.LUFS-(-23.0)) > 0.6 {
		t.Fatalf("%+v err=%v: a truncated helper stream must not be measured, want the native -23.0", got, err)
	}
}

// infiniteStereoHelper prints a good header and then silence for ever, after writing its pid. It is the helper a
// deck that starts would interrupt.
func infiniteStereoHelper(t *testing.T, dir string, sr int) (pidFile, calls string) {
	t.Helper()
	hf := writeFile(t, dir, "hdr.bin", exaHeader("EXA3", sr, 2, "mp3"))
	pidFile = filepath.Join(dir, "helper.pid")
	calls = filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$1\" >> '" + calls + "'\necho $$ > '" + pidFile + "'\ncat '" + hf + "'\nexec cat /dev/zero\n"
	sp := writeFile(t, dir, "avdec-inf.sh", []byte(script))
	os.Chmod(sp, 0o755)
	t.Setenv("ENGINEX_AVDEC", sp)
	return
}

func pidOf(t *testing.T, pidFile string) int {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the helper did not start: %v", err)
	}
	var pid int
	for _, c := range strings.TrimSpace(string(b)) {
		pid = pid*10 + int(c-'0')
	}
	return pid
}

// gone: kill(pid, 0) succeeds on a zombie too, so ESRCH means the child was killed and reaped.
func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// The queue ends a read by returning an error from the ticker (a deck loads): the helper child must be killed and
// reaped, the error must come back as it is, and the measurement must not start over on the other readers.
func TestMeasureFileLoudnessAVDecStereoInterrupt(t *testing.T) {
	yield := errors.New("yield to the deck")
	run := func(t *testing.T, mkTicker func() Ticker) {
		dir := t.TempDir()
		pidFile, calls := infiniteStereoHelper(t, dir, 44100)
		mp3, _ := base64.StdEncoding.DecodeString(loudnessMP3Fixture)
		done := make(chan error, 1)
		go func() {
			_, err := MeasureFileLoudness(writeFile(t, dir, "song.mp3", mp3), mkTicker())
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, yield) {
				t.Fatalf("error %v, want the ticker's", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the measurement did not stop")
		}
		pid := pidOf(t, pidFile)
		if !gone(pid) {
			t.Errorf("helper %d still there after the interruption (running or zombie)", pid)
		}
		if c := callsOf(calls); len(c) != 1 {
			t.Errorf("the helper ran %d times, want once (no restart after an interruption)", len(c))
		}
	}
	t.Run("tick-only ticker", func(t *testing.T) {
		run(t, func() Ticker {
			n := 0
			return tickFunc(func() error {
				if n++; n > 3 {
					return yield
				}
				return nil
			})
		})
	})
	t.Run("resourceguard throttle with a hold, as the queue", func(t *testing.T) {
		run(t, func() Ticker {
			th := resourceguard.NewThrottle(t.Context(), 0, 0)
			n := 0
			th.SetHold(func(ctx context.Context) error {
				if n++; n > 3 {
					return yield
				}
				return nil
			})
			return th
		})
	})
	t.Run("context cancelled", func(t *testing.T) {
		dir := t.TempDir()
		pidFile, _ := infiniteStereoHelper(t, dir, 44100)
		mp3, _ := base64.StdEncoding.DecodeString(loudnessMP3Fixture)
		ctx, cancel := context.WithCancel(t.Context())
		th := resourceguard.NewThrottle(ctx, 0, 0)
		time.AfterFunc(300*time.Millisecond, cancel)
		_, err := MeasureFileLoudness(writeFile(t, dir, "song.mp3", mp3), th)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error %v, want context.Canceled", err)
		}
		if pid := pidOf(t, pidFile); !gone(pid) {
			t.Errorf("helper %d still there after the cancellation", pid)
		}
	})
}

// With the real enginex-avdec (stock libav of an Engine OS image) the stereo reading of a file must agree with the
// Go decoder's within 0.1 LU. Skipped without the helper:
//
//	ENGINEX_AVDEC=<enginex-avdec, or a script that runs it> ENGINEX_REAL_AVDEC_DIR=<scratch dir the helper sees> \
//	go test -run TestMeasureFileLoudnessRealHelperMatchesGo ./pkg/analyzer/
//
// The AAC file needs ffmpeg to make; it is compared with the source it came from (a lossy codec: 0.5 LU).
func TestMeasureFileLoudnessRealHelperMatchesGo(t *testing.T) {
	dir := os.Getenv("ENGINEX_REAL_AVDEC_DIR")
	if dir == "" || os.Getenv("ENGINEX_AVDEC") == "" || FindAVDecBinary() == "" {
		t.Skip("set ENGINEX_AVDEC and ENGINEX_REAL_AVDEC_DIR to run the real-helper check")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mp3, _ := base64.StdEncoding.DecodeString(loudnessMP3Fixture)
	const sr = 44100
	l, r := loudProgramme(sr)
	want := stereoLUFS(t, l, r, sr)
	for name, data := range map[string][]byte{
		"fixture.mp3":  mp3,
		"fixture.ogg":  oggStereo(t),
		"fixture.flac": flacStereo(t, l, r, sr),
		"fixture.aiff": aiffStereo(l, r, sr, 16, false),
	} {
		t.Run(name, func(t *testing.T) {
			path := writeFile(t, dir, name, data)
			native, nerr := measureNativeStereo(path, nil)
			avdec, aerr := measureAVDecStereo(path, nil)
			if nerr != nil || aerr != nil {
				t.Fatalf("native: %v, avdec: %v", nerr, aerr)
			}
			if !avdec.Stereo || math.Abs(avdec.LUFS-native.LUFS) > 0.1 {
				t.Errorf("avdec %+v, native %+v: LUFS differ by more than 0.1 LU", avdec, native)
			}
			t.Logf("%s: avdec %.3f LUFS peak %.2f, native %.3f LUFS peak %.2f", name, avdec.LUFS, avdec.PeakDB, native.LUFS, native.PeakDB)
			if name == "fixture.flac" || name == "fixture.aiff" {
				if math.Abs(avdec.LUFS-want.LUFS) > 0.05 {
					t.Errorf("avdec %.3f, the source %.3f", avdec.LUFS, want.LUFS)
				}
			}
		})
	}
}

func TestMeasureFileLoudnessRealHelperAAC(t *testing.T) {
	dir := os.Getenv("ENGINEX_REAL_AVDEC_DIR")
	ffmpeg, ferr := exec.LookPath("ffmpeg")
	if dir == "" || os.Getenv("ENGINEX_AVDEC") == "" || FindAVDecBinary() == "" || ferr != nil {
		t.Skip("set ENGINEX_AVDEC and ENGINEX_REAL_AVDEC_DIR, and have ffmpeg, to run the real-helper AAC check")
	}
	const sr = 44100
	l, r := loudProgramme(sr)
	want := stereoLUFS(t, l, r, sr)
	src := writeFile(t, dir, "aac-source.wav", wavStereo(l, r, sr, 16, false))
	out := filepath.Join(dir, "fixture.m4a")
	if b, err := exec.Command(ffmpeg, "-v", "error", "-y", "-i", src, "-c:a", "aac", "-b:a", "192k", out).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot make the AAC file: %v %s", err, b)
	}
	got, err := MeasureFileLoudness(out, nil)
	if err != nil || !got.Stereo || math.Abs(got.LUFS-want.LUFS) > 0.5 {
		t.Errorf("AAC: %+v err=%v, want about %.3f LUFS stereo", got, err, want.LUFS)
	}
	t.Logf("AAC: %.3f LUFS (source %.3f)", got.LUFS, want.LUFS)
}
