package webui

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/beatgrid"
)

// #290 "Analyze from folder browsing" accepts every format Engine plays that the analyzer decodes
// (WAV, FLAC, MP3, OGG, AAC/M4A, ALAC, AIFF), in both analyzer modes, whatever the extension's
// letter case, and refuses the rest with a clear message. Fixtures are generated: a few KB each.

var ftypM4A = append([]byte{0, 0, 0, 0x14, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0, 'M', '4', 'A', ' '}, make([]byte, 64)...)

// hideDecoderHelpers makes sure no enginex-avdec or ffmpeg is found, or skips the test on a host that
// has the helper in a fixed place.
func hideDecoderHelpers(t *testing.T) {
	t.Helper()
	t.Setenv("ENGINEX_AVDEC", "")
	t.Setenv("BGX_AVDEC", "")
	t.Setenv("PATH", t.TempDir())
	if analyzer.FindAVDecBinary() != "" {
		t.Skip("this host has enginex-avdec in a fixed location")
	}
}

// installFakeHelper installs a script as enginex-avdec that answers with codec's EXAD header and the
// 120 BPM test song (6 s) as mono PCM: the stream the real helper writes for an AAC/M4A/ALAC/Opus file.
// It returns a file the script appends to on every run.
func installFakeHelper(t *testing.T, codec string) (calls string) {
	t.Helper()
	song := testaudio.Song(6)
	pcm := make([]float32, len(song))
	for i, v := range song {
		pcm[i] = float32(v) / 32768
	}
	return installFakeHelperPCM(t, codec, testaudio.Rate, pcm)
}

// installFakeHelperPCM is installFakeHelper for any mono PCM.
func installFakeHelperPCM(t *testing.T, codec string, rate int, pcm []float32) (calls string) {
	t.Helper()
	var buf bytes.Buffer
	var hdr [32]byte
	copy(hdr[0:4], "EXAD")
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(rate))
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], codec)
	buf.Write(hdr[:])
	for _, v := range pcm {
		binary.Write(&buf, binary.LittleEndian, math.Float32bits(v))
	}
	dir := t.TempDir()
	payload := writeTestFile(t, filepath.Join(dir, "payload.bin"), buf.Bytes())
	calls = filepath.Join(dir, "calls")
	script := writeTestFile(t, filepath.Join(dir, "avdec.sh"), []byte("#!/bin/sh\necho run >> '"+calls+"'\ncat '"+payload+"'\n"))
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", script)
	return calls
}

func flacSong(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := testaudio.FLAC(&b, testaudio.Song(6)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// nativeFormats are decoded by Go alone; helperFormats need the libav helper.
func nativeFormats(t *testing.T) map[string][]byte {
	song := testaudio.Song(6)
	return map[string][]byte{
		"song.wav":   testaudio.WAV(song),
		"UPPER.WAV":  testaudio.WAV(song),
		"song.flac":  flacSong(t),
		"Mixed.FlAc": flacSong(t),
		"song.aif":   testaudio.AIFF(song, testaudio.Rate, false),
		"UPPER.AIFF": testaudio.AIFF(song, testaudio.Rate, false),
		"song.aiff":  testaudio.AIFF(song, testaudio.Rate, false),
		"mac.aifc":   testaudio.AIFF(song, testaudio.Rate, true),
	}
}

func helperFormats() map[string][]byte {
	adts := append([]byte{0xff, 0xf1, 0x50, 0x80, 0x02, 0x1f, 0xfc}, make([]byte, 64)...)
	opus := append(append([]byte("OggS"), make([]byte, 24)...), append([]byte("OpusHead"), make([]byte, 40)...)...)
	return map[string][]byte{
		"song.m4a":      ftypM4A,
		"UPPER.M4A":     ftypM4A,
		"video.mp4":     ftypM4A,
		"lossless.alac": ftypM4A,
		"raw.aac":       adts,
		"voice.opus":    opus,
	}
}

func (h *analyzerHarness) trackRow(enginePath string) (fileType string, analyzed int, bpm float64, ok bool) {
	h.t.Helper()
	err := h.db.QueryRow(`SELECT COALESCE(fileType,''),COALESCE(isAnalyzed,0),COALESCE(bpmAnalyzed,0) FROM Track WHERE path=?`, enginePath).Scan(&fileType, &analyzed, &bpm)
	return fileType, analyzed, bpm, err == nil
}

// A folder of every accepted format is analyzed whole, in Engine mode (the default) and in BeatGridX
// mode: one new row per file, analyzed, with its own extension as the file type.
func TestFolderAnalyzeEveryFormatInBothModes(t *testing.T) {
	for _, mode := range []string{"engine", "beatgridx"} {
		for _, group := range []string{"native", "helper"} {
			t.Run(mode+"/"+group, func(t *testing.T) {
				files := nativeFormats(t)
				if group == "helper" {
					files = helperFormats()
					installFakeHelper(t, "aac")
				} else {
					hideDecoderHelpers(t)
				}
				h := newAnalyzerHarness(t)
				h.setAnalysisEngine(mode)
				for name, b := range files {
					writeTestFile(t, filepath.Join(h.root, "Crate", "Sub Folder", name), b)
				}
				// Things a folder holds that are not audio are left alone.
				for _, name := range []string{"cover.jpg", "set.cue", "notes.TXT", "old.wma"} {
					writeTestFile(t, filepath.Join(h.root, "Crate", name), []byte("not audio"))
				}
				st := h.run(map[string]any{"path": filepath.Join(h.root, "Crate")})
				if st.State != "done" || st.Total != len(files) || st.Analyzed != len(files) || len(st.Errors) != 0 || st.Analyzer != mode {
					t.Fatalf("%s %s job: %+v", mode, group, st)
				}
				for name := range files {
					fileType, analyzed, bpm, ok := h.trackRow("../Crate/Sub Folder/" + name)
					if !ok || analyzed != 1 || fileType != strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")) {
						t.Errorf("%s: row ok=%v analyzed=%d fileType=%q", name, ok, analyzed, fileType)
					}
					if math.Abs(bpm-120) > 6 {
						t.Errorf("%s: bpm %.2f, want about 120", name, bpm)
					}
				}
			})
		}
	}
}

// The extension filter of the folder walk and of a single file: every accepted format in any letter
// case, nothing else, and Engine Library is never walked.
func TestAnalysisPathsAcceptsEveryEngineFormat(t *testing.T) {
	h := newAnalyzerHarness(t)
	var want []string
	for _, rel := range []string{
		"a.wav", "b.WAV", "c.flac", "d.FLAC", "e.mp3", "f.MP3", "g.ogg", "h.OGG", "i.oga", "j.opus",
		"k.aif", "l.AIF", "m.aiff", "n.AIFF", "o.aifc", "p.m4a", "q.M4A", "r.mp4", "s.aac", "t.AAC", "u.alac", "V.ALAC",
		"deep/er/w.Flac",
	} {
		writeTestFile(t, filepath.Join(h.root, "Walk", rel), []byte("x"))
		want = append(want, filepath.Join(h.root, "Walk", filepath.FromSlash(rel)))
	}
	for _, rel := range []string{"a.txt", "b.jpg", "c.cue", "d.wma", "e.m3u", "f.wav.bak", "g", "h.pdf"} {
		writeTestFile(t, filepath.Join(h.root, "Walk", rel), []byte("x"))
	}
	writeTestFile(t, filepath.Join(h.root, "Walk", "Engine Library", "inside.wav"), []byte("x"))
	got, err := analysisPaths(filepath.Join(h.root, "Walk"), h.root)
	if err != nil {
		t.Fatal(err)
	}
	// The temp directory may sit behind a symlink: compare by the part below the walk folder.
	rel := func(ps []string) []string {
		var out []string
		for _, p := range ps {
			i := strings.Index(p, string(filepath.Separator)+"Walk"+string(filepath.Separator))
			out = append(out, p[i+1:])
		}
		sort.Strings(out)
		return out
	}
	if g, w := rel(got), rel(want); strings.Join(g, "\n") != strings.Join(w, "\n") {
		t.Fatalf("walk found:\n%s\nwant:\n%s", strings.Join(g, "\n"), strings.Join(w, "\n"))
	}
	// A single file is accepted by the same rule, and refused with a message that names the formats.
	if p, err := analysisPaths(filepath.Join(h.root, "Walk", "q.M4A"), h.root); err != nil || len(p) != 1 {
		t.Fatalf("single .M4A: %v %v", p, err)
	}
	for _, name := range []string{"a.txt", "d.wma", "g", "h.pdf"} {
		_, err := analysisPaths(filepath.Join(h.root, "Walk", name), h.root)
		if err == nil || !strings.Contains(err.Error(), "is not an audio file EngineX can analyze") || !strings.Contains(err.Error(), "AAC/M4A") {
			t.Errorf("single %s: %v", name, err)
		}
	}
}

// The Web Console names the formats it analyzes, in four languages, and sends a playlist's title and
// its id as separate fields: a title is never turned into an id there either.
func TestConsoleAnalyzeNamesTheFormatsAndKeepsTitleAndIDApart(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for _, want := range []string{`id="analyzePlaylistId"`, `body={path,playlist_id:id}`, `body={path,playlist:title}`, `body={path,force:false}`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	entry := regexp.MustCompile(`(?m)^(\w+):\[((?:'(?:\\'|[^'])*'(?:,)?){4})\],?$`)
	found := map[string][]string{}
	for _, m := range entry.FindAllStringSubmatch(html, -1) {
		found[m[1]] = regexp.MustCompile(`'((?:\\'|[^'])*)'`).FindAllString(m[2], -1)
	}
	for _, k := range []string{"analyzeHint", "analyzePlaylistIdPh"} {
		if len(found[k]) != 4 {
			t.Fatalf("%s has %d languages", k, len(found[k]))
		}
	}
	for i, v := range found["analyzeHint"] {
		for _, f := range []string{"WAV", "FLAC", "MP3", "OGG", "AAC/M4A", "ALAC", "AIFF"} {
			if !strings.Contains(v, f) {
				t.Errorf("analyzeHint language %d does not name %s: %s", i, f, v)
			}
		}
	}
}

// What cannot be decoded is refused with a message a person can act on: a non-audio file named on
// its own, a format that needs the helper when none is installed, a damaged file.
func TestFolderAnalyzeRefusesWhatItCannotDecodeWithAClearMessage(t *testing.T) {
	hideDecoderHelpers(t)
	h := newAnalyzerHarness(t)
	writeTestFile(t, filepath.Join(h.root, "Mix", "notes.txt"), []byte("hello"))
	st := h.run(map[string]any{"path": filepath.Join(h.root, "Mix", "notes.txt")})
	if st.State != "error" || !strings.Contains(st.Error, "notes.txt is not an audio file EngineX can analyze") || !strings.Contains(st.Error, "AAC/M4A") {
		t.Fatalf("a text file named on its own: %+v", st)
	}
	// In a folder: the good file is analyzed, the M4A without a helper and the damaged FLAC are each
	// reported by name, and the job ends done-with-errors instead of passing silently.
	writeTestFile(t, filepath.Join(h.root, "Folder", "good.wav"), testaudio.WAV(testaudio.Song(6)))
	writeTestFile(t, filepath.Join(h.root, "Folder", "song.m4a"), ftypM4A)
	writeTestFile(t, filepath.Join(h.root, "Folder", "broken.flac"), []byte("fLaC garbage that is not a stream"))
	writeTestFile(t, filepath.Join(h.root, "Folder", "cut.aif"), testaudio.AIFF(testaudio.Song(6), testaudio.Rate, false)[:30000])
	st = h.run(map[string]any{"path": filepath.Join(h.root, "Folder")})
	if st.State != "done-with-errors" || st.Total != 4 || st.Analyzed != 1 || len(st.Errors) != 3 {
		t.Fatalf("mixed folder: %+v", st)
	}
	all := strings.Join(st.Errors, "\n")
	for _, want := range []string{"song.m4a", "enginex-avdec is not installed", "broken.flac", "cut.aif", "truncated AIFF"} {
		if !strings.Contains(all, want) {
			t.Errorf("errors lack %q:\n%s", want, all)
		}
	}
	if _, analyzed, _, ok := h.trackRow("../Folder/good.wav"); !ok || analyzed != 1 {
		t.Fatal("the good file was not analyzed")
	}
	for _, bad := range []string{"song.m4a", "broken.flac", "cut.aif"} {
		if _, analyzed, _, ok := h.trackRow("../Folder/" + bad); ok && analyzed != 0 {
			t.Errorf("%s was written as analyzed", bad)
		}
	}
}

// When BeatGridX finds no grid or cannot run (here: its model is unusable), the job falls back to the
// DSP analyzer, and that fallback decodes the same formats: an M4A is analyzed from the helper's PCM
// at its own tempo, not given the neutral 120 BPM grid a failed decode ends in.
func TestBeatGridXFallbackToDSPDecodesHelperFormats(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "beatgrid-model.ebgw")
	if err := os.WriteFile(bad, []byte("bad-ebgw"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer beatgrid.SetOverrideModelPath(bad)()
	track := synthBarredTestTrack(44100, 100, 0.45, 12)
	installFakeHelperPCM(t, "aac", 44100, track.Samples)

	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	writeTestFile(t, filepath.Join(h.root, "Crate", "slow.m4a"), ftypM4A)
	st := h.run(map[string]any{"path": filepath.Join(h.root, "Crate")})
	if st.State != "done" || st.Analyzed != 1 || len(st.Errors) != 0 || st.Analyzer != "beatgridx" {
		t.Fatalf("job: %+v", st)
	}
	if _, analyzed, bpm, ok := h.trackRow("../Crate/slow.m4a"); !ok || analyzed != 1 || math.Abs(bpm-100) > 3 {
		t.Fatalf("row: analyzed=%d bpm=%.2f ok=%v; want the DSP fallback's 100 BPM, not the neutral 120", analyzed, bpm, ok)
	}

	// The single-track service answers the same way.
	sh := newAnalyzerSocketHarness(t)
	sh.jobs.aiBeatgrid = func() bool { return true }
	file := writeTestFile(t, filepath.Join(sh.root, "Music", "slow.m4a"), ftypM4A)
	code, body := sh.post(map[string]any{"library": filepath.Join(sh.root, "Engine Library"), "path": file, "source": "engine-load"})
	if code != 200 {
		t.Fatalf("socket: %d %s", code, body)
	}
	if bpm, _ := parseEXPF(t, body); math.Abs(bpm-100) > 3 {
		t.Fatalf("socket bpm %.2f, want about 100", bpm)
	}
}

// The analyzer socket takes the same formats (in Engine mode for a user-started analysis, and in
// BeatGridX mode for a first load) and answers 422 for the rest.
func TestAnalyzerSocketAcceptsEveryFormat(t *testing.T) {
	for _, mode := range []string{"engine", "beatgridx"} {
		for _, group := range []string{"native", "helper"} {
			t.Run(mode+"/"+group, func(t *testing.T) {
				files := map[string][]byte{}
				if group == "helper" {
					all := helperFormats()
					for _, name := range []string{"UPPER.M4A", "lossless.alac", "raw.aac", "voice.opus"} {
						files[name] = all[name]
					}
					installFakeHelper(t, "aac")
				} else {
					all := nativeFormats(t)
					for _, name := range []string{"UPPER.WAV", "Mixed.FlAc", "UPPER.AIFF", "mac.aifc"} {
						files[name] = all[name]
					}
					hideDecoderHelpers(t)
				}
				h := newAnalyzerSocketHarness(t)
				on := mode == "beatgridx"
				h.jobs.aiBeatgrid = func() bool { return on }
				lib := filepath.Join(h.root, "Engine Library")
				source := "explicit-analyze"
				if on {
					source = "engine-load"
				}
				names := make([]string, 0, len(files))
				for name := range files {
					names = append(names, name)
				}
				sort.Strings(names)
				for _, name := range names {
					file := writeTestFile(t, filepath.Join(h.root, "Music", name), files[name])
					code, body := h.post(map[string]any{"library": lib, "path": file, "source": source})
					if code != 200 {
						t.Errorf("%s: %d %s", name, code, body)
						continue
					}
					if bpm, _ := parseEXPF(t, body); math.Abs(bpm-120) > 6 {
						t.Errorf("%s: bpm %.2f", name, bpm)
					}
				}
				for _, name := range []string{"notes.txt", "old.wma", "cover.jpg"} {
					file := writeTestFile(t, filepath.Join(h.root, "Music", name), []byte("x"))
					if code, body := h.post(map[string]any{"library": lib, "path": file, "source": source}); code != 422 {
						t.Errorf("%s: %d %s, want 422", name, code, body)
					}
				}
			})
		}
	}
}

// A helper format with no helper installed is a 422 ("let stock Engine analyze it"), not a 500.
func TestAnalyzerSocketRefusesHelperFormatsWithoutAHelper(t *testing.T) {
	hideDecoderHelpers(t)
	h := newAnalyzerSocketHarness(t)
	file := writeTestFile(t, filepath.Join(h.root, "Music", "song.M4A"), ftypM4A)
	lib := filepath.Join(h.root, "Engine Library")
	if code, body := h.post(map[string]any{"library": lib, "path": file, "source": "explicit-analyze"}); code != 422 || !strings.Contains(string(body), "unsupported audio") {
		t.Fatalf("%d %s", code, body)
	}
}
