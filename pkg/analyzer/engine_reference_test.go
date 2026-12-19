package analyzer

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// referenceStyleSeconds and referenceKeySeconds are the lengths of the generated reference tracks; there are
// referenceKeyVariants variants of each of the 24 keys (see testaudio.Key).
const (
	referenceStyleSeconds = 40
	referenceKeySeconds   = 24
	referenceKeyVariants  = 5
)

// referenceKeyName names the generated key track the way the manifest and the file names do.
func referenceKeyName(tonic int, minor bool, variant int) string {
	mode := "maj"
	if minor {
		mode = "min"
	}
	return fmt.Sprintf("key-%02d-%s-v%d", tonic, mode, variant)
}

// TestWriteReferenceTracks writes the generated reference tracks (ten style tracks for the overview, 120
// key tracks) as WAV files, plus manifest.json with each key track's true key, so stock Engine can
// analyze the same audio in the real-Engine sandbox. It does nothing unless ENGINEX_REFERENCE_DIR is
// set: ENGINEX_REFERENCE_DIR=/some/dir go test -run TestWriteReferenceTracks ./pkg/analyzer/
func TestWriteReferenceTracks(t *testing.T) {
	dir := os.Getenv("ENGINEX_REFERENCE_DIR")
	if dir == "" {
		t.Skip("set ENGINEX_REFERENCE_DIR to write the reference tracks")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	type entry struct {
		File  string `json:"file"`
		Kind  string `json:"kind"`
		Tonic int    `json:"tonic,omitempty"`
		Minor bool   `json:"minor,omitempty"`
		Key   string `json:"key,omitempty"` // the true key as an Engine key id's Camelot name
	}
	var manifest []entry
	write := func(name string, l, r []float32, e entry) {
		e.File = name + ".wav"
		if err := os.WriteFile(filepath.Join(dir, e.File), testaudio.WAVStereo(l, r), 0o644); err != nil {
			t.Fatal(err)
		}
		manifest = append(manifest, e)
	}
	for _, name := range testaudio.Styles {
		l, r := testaudio.Style(name, referenceStyleSeconds)
		write("style-"+name, l, r, entry{Kind: "style"})
	}
	for tonic := 0; tonic < 12; tonic++ {
		for _, minor := range []bool{false, true} {
			for variant := 0; variant < referenceKeyVariants; variant++ {
				l, r := testaudio.Key(tonic, minor, variant, referenceKeySeconds)
				k := keyFromRoot(tonic, minor)
				write(referenceKeyName(tonic, minor, variant), l, r, entry{Kind: "key", Tonic: tonic, Minor: minor, Key: k.Camelot})
			}
		}
	}
	b, _ := json.MarshalIndent(manifest, "", " ")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// ---- comparing with what stock Engine stored for the same audio --------------------------------------

type ovBins struct {
	bins    [][3]byte
	trailer [3]byte
	spb     float64
}

func parseOverviewRaw(raw []byte) (ovBins, bool) {
	if len(raw) != OverviewRawSize {
		return ovBins{}, false
	}
	var o ovBins
	o.spb = math.Float64frombits(binary.BigEndian.Uint64(raw[16:24]))
	for i := 0; i < OverviewEntries; i++ {
		o.bins = append(o.bins, [3]byte{raw[24+3*i], raw[25+3*i], raw[26+3*i]})
	}
	copy(o.trailer[:], raw[OverviewRawSize-3:])
	return o, true
}

// bandSeries returns band b of the overview as floats.
func (o ovBins) bandSeries(b int) []float64 {
	out := make([]float64, len(o.bins))
	for i, v := range o.bins {
		out[i] = float64(v[b])
	}
	return out
}

type seriesStats struct{ mae, rmse, corr, scale, meanA, meanB, maxA, maxB float64 }

// compareSeries compares b (ours) with a (Engine's): errors in byte units, the Pearson correlation and the
// least-squares scale of ours that best matches Engine's.
func compareSeries(a, b []float64) seriesStats {
	var s seriesStats
	n := float64(len(a))
	var sa, sb, saa, sbb, sab, sd, sd2 float64
	for i := range a {
		sa += a[i]
		sb += b[i]
		saa += a[i] * a[i]
		sbb += b[i] * b[i]
		sab += a[i] * b[i]
		d := b[i] - a[i]
		sd += math.Abs(d)
		sd2 += d * d
		s.maxA = math.Max(s.maxA, a[i])
		s.maxB = math.Max(s.maxB, b[i])
	}
	s.meanA, s.meanB = sa/n, sb/n
	s.mae, s.rmse = sd/n, math.Sqrt(sd2/n)
	if den := math.Sqrt((saa - sa*sa/n) * (sbb - sb*sb/n)); den > 0 {
		s.corr = (sab - sa*sb/n) / den
	}
	if sbb > 0 {
		s.scale = sab / sbb
	}
	return s
}

// TestCompareWithEngineReference prints, for every track stock Engine analyzed (a style track, or a real track of
// the demo library), how the analyzer's overview (Analyze) and the stream-sync peak model (ComputeOverviewPeaks)
// compare with Engine's own overviewWaveFormData. ENGINEX_ENGINE_REF names the directory with the WAVs and Engine's
// dumps (<name>.wav, <name>.overview.bin, <name>.track.bin).
func TestCompareWithEngineReference(t *testing.T) {
	dir := os.Getenv("ENGINEX_ENGINE_REF")
	if dir == "" {
		t.Skip("set ENGINEX_ENGINE_REF to the stock-Engine dump directory")
	}
	type pool struct{ sse, ref [3]float64 }
	var analyze, sidecar pool
	worst := map[string][3]float64{}
	for _, rf := range loadFitRefs(t, dir) {
		name, eng := rf.name, rf.eng
		wav := filepath.Join(dir, name+".wav")
		_, res, err := AnalyzeFile(wav, Options{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, ovOurs, _ := PerformanceBlobsRaw(res)
		cur, _ := parseOverviewRaw(ovOurs)
		peaks, err := ComputeOverviewPeaks(context.Background(), wav, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		mod, _ := parseOverviewRaw(peaks.Raw[:])
		if out := os.Getenv("ENGINEX_DUMP_OURS"); out != "" {
			os.WriteFile(filepath.Join(out, name+".ours.overview.bin"), ovOurs, 0o644)
		}
		t.Logf("%s: Engine trailer %v | Analyze trailer %v | sidecar trailer %v", name, eng.trailer, cur.trailer, mod.trailer)
		var rel [3]float64
		for b, band := range []string{"low", "mid", "high"} {
			a := eng.bandSeries(b)
			for _, c := range []struct {
				who string
				o   ovBins
				p   *pool
			}{{"Analyze", cur, &analyze}, {"sidecar", mod, &sidecar}} {
				bs := c.o.bandSeries(b)
				s := compareSeries(a, bs)
				var sse, ref float64
				for k := range a {
					d := a[k] - bs[k]
					sse += d * d
					ref += a[k] * a[k]
				}
				c.p.sse[b] += sse
				c.p.ref[b] += ref
				if c.who == "Analyze" {
					rel[b] = math.Sqrt(sse / math.Max(ref, 1e-9))
				}
				t.Logf("  %-4s %-8s Engine mean %5.1f max %3.0f | ours mean %5.1f max %3.0f | MAE %5.1f RMSE %5.1f rel %.3f corr %.3f", band, c.who, s.meanA, s.maxA, s.meanB, s.maxB, s.mae, s.rmse, math.Sqrt(sse/math.Max(ref, 1e-9)), s.corr)
			}
		}
		worst[name] = rel
	}
	type nr struct {
		name string
		rel  [3]float64
	}
	var all []nr
	for n, r := range worst {
		all = append(all, nr{n, r})
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].rel[0]+all[i].rel[1]+all[i].rel[2] > all[j].rel[0]+all[j].rel[1]+all[j].rel[2]
	})
	for i, a := range all {
		if i >= 12 {
			break
		}
		t.Logf("WORSTLIST %-28s low %.3f mid %.3f high %.3f", a.name, a.rel[0], a.rel[1], a.rel[2])
	}
	for _, c := range []struct {
		who string
		p   pool
	}{{"Analyze", analyze}, {"sidecar", sidecar}} {
		t.Logf("POOLED %-8s relative RMSE per band: low %.3f mid %.3f high %.3f", c.who,
			math.Sqrt(c.p.sse[0]/math.Max(c.p.ref[0], 1e-9)), math.Sqrt(c.p.sse[1]/math.Max(c.p.ref[1], 1e-9)), math.Sqrt(c.p.sse[2]/math.Max(c.p.ref[2], 1e-9)))
	}
	var maxRel [3]float64
	for _, r := range worst {
		for b := range r {
			maxRel[b] = math.Max(maxRel[b], r[b])
		}
	}
	t.Logf("WORST track, Analyze relative RMSE per band: low %.3f mid %.3f high %.3f", maxRel[0], maxRel[1], maxRel[2])
}

// --- reference loading shared by the env-gated comparison tools ---

func readStereoWAV(t testing.TB, path string) (l, r []float64) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 44 || string(b[0:4]) != "RIFF" {
		t.Fatalf("%s: not a WAV", path)
	}
	// ffmpeg writes a LIST chunk before the data, so the data chunk is found by walking the chunks.
	data := b[44:]
	for off := 12; off+8 <= len(b); {
		size := int(binary.LittleEndian.Uint32(b[off+4:]))
		if string(b[off:off+4]) == "data" {
			end := min(len(b), off+8+size)
			data = b[off+8 : end]
			break
		}
		off += 8 + size + size%2
	}
	n := len(data) / 4
	l, r = make([]float64, n), make([]float64, n)
	for i := 0; i < n; i++ {
		l[i] = float64(int16(binary.LittleEndian.Uint16(data[4*i:]))) / 32768
		r[i] = float64(int16(binary.LittleEndian.Uint16(data[4*i+2:]))) / 32768
	}
	return
}

type fitRef struct {
	name string
	l, r []float64
	eng  ovBins
}

func loadFitRefs(t testing.TB, dir string) []fitRef {
	var refs []fitRef
	files, _ := filepath.Glob(filepath.Join(dir, "*.overview.bin"))
	sort.Strings(files)
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".overview.bin")
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		eng, ok := parseOverviewRaw(raw)
		if !ok {
			continue
		}
		if only := os.Getenv("ENGINEX_ONLY"); only != "" {
			match := false
			for _, o := range strings.Split(only, ",") {
				match = match || strings.Contains(name, o)
			}
			if !match {
				continue
			}
		}
		l, r := readStereoWAV(t, filepath.Join(dir, name+".wav"))
		if secs := os.Getenv("ENGINEX_CLIP_SECONDS"); secs != "" {
			n, _ := strconv.Atoi(secs)
			if n > 0 && len(l) > n*testaudio.StyleRate {
				// an Engine overview describes the whole file: only compare when the file is the clip
				continue
			}
		}
		refs = append(refs, fitRef{name, l, r, eng})
	}
	return refs
}
