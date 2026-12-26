package webui

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

// writeStreamGainWAV writes a 20 s 16-bit stereo club loop: kick, bass, hats and chords at drive dB, through a
// clipper at -0.2 dBFS (the "loud" master) or untouched (moderate and quiet), scaled by gain. Deterministic.
func writeStreamGainWAV(t *testing.T, path string, drive, gain float64) {
	t.Helper()
	const sr, seconds = 44100, 20
	n := sr * seconds
	b := make([]byte, 44+n*4)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+n*4))
	copy(b[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 2)
	binary.LittleEndian.PutUint32(b[24:], sr)
	binary.LittleEndian.PutUint32(b[28:], sr*4)
	binary.LittleEndian.PutUint16(b[32:], 4)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:40], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(n*4))
	drv := math.Pow(10, drive/20)
	beat := 60.0 / 135
	for i := 0; i < n; i++ {
		ts := float64(i) / sr
		inBeat, inSixteenth := math.Mod(ts, beat), math.Mod(ts, beat/4)
		breakdown := ts >= 8 && ts < 12
		x := 0.0
		if !breakdown {
			x += math.Sin(2*math.Pi*(45*inBeat+4.2*(1-math.Exp(-inBeat/0.04)))) * math.Exp(-inBeat/0.18)
			x += 0.6 * math.Sin(2*math.Pi*55*ts) * (1 - math.Exp(-inBeat/0.12))
		}
		x += 0.25 * math.Exp(-inSixteenth/0.02) * (math.Sin(2*math.Pi*7300*ts) + math.Sin(2*math.Pi*9100*ts+1))
		for k, r := range []float64{1, 1.189, 1.498} {
			x += 0.15 * math.Sin(2*math.Pi*880*r*ts+float64(k))
		}
		y := x * drv
		if drive > 0 {
			y = math.Max(-0.977, math.Min(0.977, math.Tanh(1.5*y)/math.Tanh(1.5)))
		}
		v := int16(math.Round(math.Max(-1, math.Min(1, y*gain)) * 32767))
		binary.LittleEndian.PutUint16(b[44+i*4:], uint16(v))
		binary.LittleEndian.PutUint16(b[46+i*4:], uint16(v))
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// streamGainRig is a Server with a data root (Engine's stream downloads) and a media root (drives whose libraries
// hold streamed rows), its own stream-overview directory and Track Gain sidecar directory.
type streamGainRig struct {
	s                  *Server
	dataRoot, media    string
	ovDir, loudnessDir string
	helperDir          string // useStreamHelper's payloads
}

func newStreamGainRig(t *testing.T, with ...func(*Config)) *streamGainRig {
	tmp := t.TempDir()
	r := &streamGainRig{dataRoot: filepath.Join(tmp, "data"), media: filepath.Join(tmp, "media"), ovDir: filepath.Join(tmp, "ov"), loudnessDir: filepath.Join(tmp, "loudness")}
	oldOv, oldLoud := streamOverviewDir, analyzer.LoudnessDir
	streamOverviewDir, analyzer.LoudnessDir = r.ovDir, r.loudnessDir
	t.Cleanup(func() { streamOverviewDir, analyzer.LoudnessDir = oldOv, oldLoud })
	cfg := Config{StateDir: filepath.Join(tmp, "state")}
	for _, f := range with {
		f(&cfg)
	}
	r.s = New(cfg, nil)
	t.Cleanup(r.s.Close)
	r.s.shadow.dataRoot, r.s.shadow.mediaRoot = r.dataRoot, r.media
	return r
}

// streamTrack puts a streamed track where a deck has it: Engine's download /data/downloads/TIDAL/<sha>.wav and
// the row of the selected drive's library (its own uuid), whose overview column holds overview (nil: the
// stream-sync overview of the audio, as the OfflineAnalyzer swap or the stored-row fill leave it).
func (r *streamGainRig) streamTrack(t *testing.T, drive, uuid, sha string, id int64, drv, gain float64) (audio, lib string) {
	t.Helper()
	dl := filepath.Join(r.dataRoot, "downloads", "TIDAL")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		t.Fatal(err)
	}
	audio = filepath.Join(dl, sha+".wav")
	writeStreamGainWAV(t, audio, drv, gain)
	lib = filepath.Join(r.media, drive, "Engine Library", "Database2", "m.db")
	writeStreamLib(t, lib, sha, fmt.Sprintf("streaming://TIDAL/Track/%d", id), 250, 2000)
	execLib(t, lib, `UPDATE Information SET uuid = ?`, uuid)
	return audio, lib
}

// runPass runs the stream-overview pass as stream-sync does for a load, waits for it to end and checks that it
// wrote the sidecar.
func (r *streamGainRig) runPass(t *testing.T, id int64, audio string) *analyzer.OverviewPeaks {
	t.Helper()
	fp, err := analyzer.OverviewFileFingerprint(audio)
	if err != nil {
		t.Fatal(err)
	}
	ov := r.waitPass(t, id, audio)
	if _, err := os.Stat(filepath.Join(r.ovDir, fp+".ov")); err != nil {
		t.Fatalf("no sidecar after the pass: %v", err)
	}
	return ov
}

// waitPass runs the stream-overview pass for a load and waits for it to end; it returns the overview the pass
// computes for audio.
func (r *streamGainRig) waitPass(t *testing.T, id int64, audio string) *analyzer.OverviewPeaks {
	t.Helper()
	r.s.enqueueStreamOverviewStep(id, "netease", audio, fmt.Sprintf("streaming://TIDAL/Track/%d", id), "stream")
	r.s.streamOvMu.Lock()
	q := r.s.streamOv
	r.s.streamOvMu.Unlock()
	deadline := time.Now().Add(60 * time.Second)
	for {
		q.mu.Lock()
		busy := q.running || len(q.pending) > 0
		q.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream-overview pass did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}
	ov, err := analyzer.ComputeOverviewPeaks(context.Background(), audio, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ov
}

// useStreamHelper installs a stand-in enginex-avdec: --framed-stereo answers with the payload kept for the file's
// name by streamHelperTrack, every other mode fails (no worker mode), as an old helper does.
func (r *streamGainRig) useStreamHelper(t *testing.T) {
	t.Helper()
	r.helperDir = t.TempDir()
	script := filepath.Join(r.helperDir, "enginex-avdec")
	body := "#!/bin/sh\ncase \"$1\" in\n--framed-stereo) exec cat '" + r.helperDir + "'/\"$(basename \"$2\")\".exa3 ;;\n*) exit 2 ;;\nesac\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", script)
}

// streamHelperTrack is streamTrack for a download the libav helper decodes (Engine's <sha>.mp3, here an MP3 frame
// header): the helper's stand-in answers with the loud club loop of writeStreamGainWAV as float L/R, the way the
// helper writes a 16-bit source, under an EXA3 header that names source channels (more than two: a downmix).
func (r *streamGainRig) streamHelperTrack(t *testing.T, drive, uuid, sha string, id int64, source int) (audio, lib string) {
	t.Helper()
	wav := filepath.Join(t.TempDir(), "loop.wav")
	writeStreamGainWAV(t, wav, 14, 1)
	b, err := os.ReadFile(wav)
	if err != nil {
		t.Fatal(err)
	}
	pcm := b[44:]
	payload := make([]byte, 40+2*len(pcm))
	copy(payload[0:4], "EXA3")
	binary.LittleEndian.PutUint32(payload[4:], 44100)
	binary.LittleEndian.PutUint32(payload[8:], uint32(source))
	binary.LittleEndian.PutUint32(payload[12:], 16)
	copy(payload[16:32], "mp3")
	for i := 0; i+1 < len(pcm); i += 2 {
		v := int16(binary.LittleEndian.Uint16(pcm[i:]))
		binary.LittleEndian.PutUint32(payload[40+2*i:], math.Float32bits(float32(v)/32768))
	}
	dl := filepath.Join(r.dataRoot, "downloads", "TIDAL")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		t.Fatal(err)
	}
	audio = filepath.Join(dl, sha+".mp3")
	head := append([]byte{0xff, 0xfb, 0x90, 0x00}, make([]byte, 512)...)
	if err := os.WriteFile(audio, append(head, sha...), 0o644); err != nil { // the name makes each fingerprint its own
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.helperDir, sha+".mp3.exa3"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	lib = filepath.Join(r.media, drive, "Engine Library", "Database2", "m.db")
	writeStreamLib(t, lib, sha, fmt.Sprintf("streaming://TIDAL/Track/%d", id), 250, 2000)
	execLib(t, lib, `UPDATE Information SET uuid = ?`, uuid)
	return audio, lib
}

// resolve is Track Gain's lookup of the row as a deck load does it.
func (r *streamGainRig) resolve(t *testing.T, lib, uuid string, id int64) trackGainFound {
	t.Helper()
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: lib}).String()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return r.s.trackGainResolve(context.Background(), db, lib, trackGainKey{uuid, id}, r.s.trackGainRowFile(context.Background(), db, lib, id))
}

func wantMeasured(t *testing.T, name string, f trackGainFound, audio string) {
	t.Helper()
	want, err := analyzer.MeasureFileLoudness(audio, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.loud == nil || f.loud.Source != analyzer.LoudnessBS1770 || !f.loud.PeakKnown {
		t.Fatalf("%s: Track Gain has %+v, want the measured reading", name, f.loud)
	}
	// The sidecar stores 0.01 steps; the meter is Track Gain's own on the same samples.
	if math.Abs(f.loud.LUFS-want.LUFS) > 0.011 || math.Abs(f.loud.PeakDB-want.PeakDB) > 0.011 {
		t.Fatalf("%s: Track Gain reads %.3f LUFS / %.3f dBTP, its own measurement of the file is %.3f / %.3f", name, f.loud.LUFS, f.loud.PeakDB, want.LUFS, want.PeakDB)
	}
	if f.need {
		t.Fatalf("%s: Track Gain still queues a measurement", name)
	}
}

// Track Gain on Load takes a streamed track's level from Engine's row: from Track Gain's sidecar when it has a
// reading, else as an estimate from the row's overview, which holds the stream-sync overview. The overview's
// drawing fix scales a loud band to its own maximum, so those bytes are no level: reviews of 7c5087cc2 (every
// estimate moved, up to 31 dB) and e4479a8de (a side store keyed by the drawn bytes). The pass now measures the
// loudness of the audio it decodes with Track Gain's own meter and writes it for the row in Track Gain's sidecar:
// every streamed track it handled reads as measured (base values were the estimates -18.72 / -39.38 / -2.30), and
// the drawn bytes of the moderate and quiet tracks stay byte for byte those of 45920f89a (v5.4.0.4).
func TestStreamOverviewKeepsTheTrackGainEstimate(t *testing.T) {
	r := newStreamGainRig(t)
	for i, tc := range []struct {
		name    string
		drive   float64
		wantRaw string
	}{
		{"moderate", -9, streamGainRawModerate},
		{"quiet", -30, streamGainRawQuiet},
		{"loud", 14, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := int64(101 + i)
			uuid := "library-" + tc.name
			sha := fmt.Sprintf("%040x", 0xabc0+i)
			audio, lib := r.streamTrack(t, "USB-"+tc.name, uuid, sha, id, tc.drive, 1)
			ov := r.runPass(t, id, audio)
			execLib(t, lib, `UPDATE PerformanceData SET overviewWaveFormData = ? WHERE trackId = 1`, ov.Compressed)
			sum := sha256.Sum256(ov.Raw[:])
			// The sums are of the ARM build (its compiler fuses multiply and add); x86 rounds a few samples otherwise.
			if tc.wantRaw != "" && runtime.GOARCH != "amd64" && hex.EncodeToString(sum[:]) != tc.wantRaw {
				t.Errorf("drawn overview %x, 45920f89a wrote %s (a track within the grid keeps its bytes)", sum, tc.wantRaw)
			}
			wantMeasured(t, tc.name, r.resolve(t, lib, uuid, 1), audio)
		})
	}
}

// Two different loud tracks whose drawn (scaled) overviews are the same bytes each keep their own level: the
// reading is keyed by the library row, not by the drawing (re-check 2 of e4479a8de, finding 1).
func TestStreamOverviewLoudnessOfTwoTracksWithTheSameDrawing(t *testing.T) {
	r := newStreamGainRig(t)
	audioA, libA := r.streamTrack(t, "USB-A", "library-aaaa", fmt.Sprintf("%040x", 0xa1), 201, 14, 1)
	audioB, libB := r.streamTrack(t, "USB-B", "library-bbbb", fmt.Sprintf("%040x", 0xb2), 202, 14, 0.7)
	ovA := r.runPass(t, 201, audioA)
	r.runPass(t, 202, audioB)
	// Both rows hold the same drawn bytes (the collision), whatever B's own drawing is.
	execLib(t, libA, `UPDATE PerformanceData SET overviewWaveFormData = ? WHERE trackId = 1`, ovA.Compressed)
	execLib(t, libB, `UPDATE PerformanceData SET overviewWaveFormData = ? WHERE trackId = 1`, ovA.Compressed)
	fa, fb := r.resolve(t, libA, "library-aaaa", 1), r.resolve(t, libB, "library-bbbb", 1)
	wantMeasured(t, "A", fa, audioA)
	wantMeasured(t, "B", fb, audioB)
	if math.Abs(fa.loud.LUFS-fb.loud.LUFS) < 1 {
		t.Fatalf("A %.2f and B %.2f LUFS: B is 3 dB quieter", fa.loud.LUFS, fb.loud.LUFS)
	}
}

// A persisted row with a scaled overview keeps its level after any amount of churn: thousands of other tracks'
// readings, and the stream-overview directory emptied (a reboot, pruning, a stream-sync update) so the pass's
// cached reading is gone. Nothing is evicted from Track Gain's sidecar (re-check 2 of e4479a8de, finding 2).
func TestStreamOverviewLoudnessOutlivesChurn(t *testing.T) {
	r := newStreamGainRig(t)
	audio, lib := r.streamTrack(t, "USB-C", "library-cccc", fmt.Sprintf("%040x", 0xc3), 301, 14, 1)
	ov := r.runPass(t, 301, audio)
	execLib(t, lib, `UPDATE PerformanceData SET overviewWaveFormData = ? WHERE trackId = 1`, ov.Compressed)
	for i := int64(2); i < 6000; i++ {
		if err := analyzer.RecordFileLoudness("library-cccc", i, analyzer.FileLoudness{LUFS: -5 - float64(i%40), PeakDB: -1}, analyzer.FileStamp{Size: i, MTime: i}); err != nil {
			t.Fatal(err)
		}
	}
	for i := int64(1); i < 2000; i++ {
		if err := analyzer.RecordFileLoudness("library-other", i, analyzer.FileLoudness{LUFS: -9, PeakDB: -1}, analyzer.FileStamp{Size: i, MTime: i}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(r.ovDir); err != nil {
		t.Fatal(err)
	}
	wantMeasured(t, "after churn", r.resolve(t, lib, "library-cccc", 1), audio)
}

// A loud stream whose source has more than two channels, decoded by the libav helper as its L/R downmix, gets no
// reading from the pass: Track Gain's own measurement of that file is the downmix with Stereo=false, not the
// reading the pass would record. Its overview is scaled, so the pass writes nothing (reason=no-loudness): no
// sidecar, no kept reading, and Track Gain resolves the row exactly as before the pass (Engine's own overview, the
// base estimate). The same audio from a stereo source through the same helper is measured (re-check 3 of c43ebdec9).
func TestStreamOverviewGivesNoReadingForAHelperDownmix(t *testing.T) {
	r := newStreamGainRig(t)
	r.useStreamHelper(t)
	for _, source := range []int{3, 6, 8} {
		t.Run(fmt.Sprintf("%d channels", source), func(t *testing.T) {
			id := int64(400 + source)
			uuid := fmt.Sprintf("library-multi%d", source)
			audio, lib := r.streamHelperTrack(t, fmt.Sprintf("USB-M%d", source), uuid, fmt.Sprintf("%040x", 0x6b0+source), id, source)
			before := r.resolve(t, lib, uuid, 1)
			ov := r.waitPass(t, id, audio)
			if !ov.Scaled {
				t.Fatal("test track: its overview is not scaled, so the no-reading rule is not exercised")
			}
			if ov.HasLoudness {
				t.Errorf("the pass offers %+v as Track Gain's reading of a %d-channel downmix", ov.Loudness, source)
			}
			fp, err := analyzer.OverviewFileFingerprint(audio)
			if err != nil {
				t.Fatal(err)
			}
			for _, ext := range []string{".ov", ".lufs"} {
				if _, err := os.Stat(filepath.Join(r.ovDir, fp+ext)); err == nil {
					t.Errorf("the pass wrote %s%s for a %d-channel downmix", fp, ext, source)
				}
			}
			after := r.resolve(t, lib, uuid, 1)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("Track Gain resolves the row as %+v (loud %+v) after the pass, %+v (loud %+v) before", after, after.loud, before, before.loud)
			}
		})
	}
	audio, lib := r.streamHelperTrack(t, "USB-S", "library-stereo", fmt.Sprintf("%040x", 0x5a2), 402, 2)
	ov := r.runPass(t, 402, audio)
	if !ov.Scaled || !ov.HasLoudness {
		t.Fatalf("stereo source through the helper: scaled=%t reading=%t, want both", ov.Scaled, ov.HasLoudness)
	}
	execLib(t, lib, `UPDATE PerformanceData SET overviewWaveFormData = ? WHERE trackId = 1`, ov.Compressed)
	wantMeasured(t, "stereo source", r.resolve(t, lib, "library-stereo", 1), audio)
}

// Without enginex-avdec, a format the native readers refuse goes to the ffmpeg fallback, which always decodes a
// mono mix (-ac 1) and reports Channels 1, its output count. Track Gain's own reading of such a file is that mono
// mix with Stereo=false, so the pass gives no reading: its scaled overview of a loud stream is not written
// (reason=no-loudness) and Track Gain resolves the row as before the pass (re-check 4 of 5277e90cf). The stand-in
// ffmpeg answers with the mono mix of a loud stereo source, an IMA ADPCM WAV.
func TestStreamOverviewGivesNoReadingForAnFFmpegMonoMix(t *testing.T) {
	r := newStreamGainRig(t)
	bin := t.TempDir()
	t.Setenv("ENGINEX_AVDEC", "")
	t.Setenv("BGX_AVDEC", "")
	t.Setenv("PATH", bin)
	if analyzer.FindAVDecBinary() != "" {
		t.Skip("this host has enginex-avdec in a fixed location")
	}
	wav := filepath.Join(t.TempDir(), "loop.wav")
	writeStreamGainWAV(t, wav, 14, 1)
	b, err := os.ReadFile(wav)
	if err != nil {
		t.Fatal(err)
	}
	pcm := b[44:]
	frames := len(pcm) / 4
	mix := make([]byte, 4*frames)
	for i := 0; i < frames; i++ {
		l := float32(int16(binary.LittleEndian.Uint16(pcm[4*i:]))) / 32768
		rr := float32(int16(binary.LittleEndian.Uint16(pcm[4*i+2:]))) / 32768
		binary.LittleEndian.PutUint32(mix[4*i:], math.Float32bits((l+rr)/2))
	}
	if err := os.WriteFile(filepath.Join(bin, "mix.f32"), mix, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/sh\nexec /bin/cat '"+filepath.Join(bin, "mix.f32")+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	const id, uuid = int64(501), "library-ffmpeg"
	sha := fmt.Sprintf("%040x", 0xff501)
	dl := filepath.Join(r.dataRoot, "downloads", "TIDAL")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		t.Fatal(err)
	}
	// A stereo IMA ADPCM WAV header: the native readers refuse it, so it reaches ffmpeg.
	data := append(make([]byte, 4096), sha...)
	h := make([]byte, 48)
	copy(h[0:4], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(40+len(data)))
	copy(h[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 20)
	binary.LittleEndian.PutUint16(h[20:], 0x11)
	binary.LittleEndian.PutUint16(h[22:], 2)
	binary.LittleEndian.PutUint32(h[24:], 44100)
	binary.LittleEndian.PutUint32(h[28:], 44359)
	binary.LittleEndian.PutUint16(h[32:], 2048)
	binary.LittleEndian.PutUint16(h[34:], 4)
	binary.LittleEndian.PutUint16(h[36:], 2)
	binary.LittleEndian.PutUint16(h[38:], 2041)
	copy(h[40:44], "data")
	binary.LittleEndian.PutUint32(h[44:], uint32(len(data)))
	audio := filepath.Join(dl, sha+".wav")
	if err := os.WriteFile(audio, append(h, data...), 0o644); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(r.media, "USB-F", "Engine Library", "Database2", "m.db")
	writeStreamLib(t, lib, sha, fmt.Sprintf("streaming://TIDAL/Track/%d", id), 250, 2000)
	execLib(t, lib, `UPDATE Information SET uuid = ?`, uuid)

	before := r.resolve(t, lib, uuid, 1)
	ov := r.waitPass(t, id, audio)
	if ov.Samples != int64(frames) {
		t.Fatalf("the pass read %d frames, the stand-in ffmpeg wrote %d: it did not take the ffmpeg fallback", ov.Samples, frames)
	}
	if !ov.Scaled {
		t.Fatal("test track: its overview is not scaled, so the no-reading rule is not exercised")
	}
	if tg, err := analyzer.MeasureFileLoudness(audio, nil); err != nil || tg.Stereo {
		t.Fatalf("Track Gain's own reading: %+v err=%v, want the mono mix with Stereo=false", tg, err)
	}
	if ov.HasLoudness {
		t.Errorf("the pass offers %+v as Track Gain's reading of ffmpeg's mono mix of a stereo source", ov.Loudness)
	}
	fp, err := analyzer.OverviewFileFingerprint(audio)
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".ov", ".lufs"} {
		if _, err := os.Stat(filepath.Join(r.ovDir, fp+ext)); err == nil {
			t.Errorf("the pass wrote %s%s for ffmpeg's mono mix", fp, ext)
		}
	}
	after := r.resolve(t, lib, uuid, 1)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Track Gain resolves the row as %+v (loud %+v) after the pass, %+v (loud %+v) before", after, after.loud, before, before.loud)
	}
}
