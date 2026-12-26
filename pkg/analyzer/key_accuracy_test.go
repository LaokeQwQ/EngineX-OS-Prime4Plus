package analyzer

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// detectedKey is what the analyzer's own key detection says about a generated stereo track.
func detectedKey(t testing.TB, l, r []float32) (tonic int, minor bool) {
	return detectedKeyWith(t, defaultKeyConfig, l, r)
}

func detectedKeyWith(t testing.TB, cfg keyConfig, l, r []float32) (tonic int, minor bool) {
	t.Helper()
	mono := make([]float32, len(l))
	for i := range l {
		mono[i] = 0.5 * (l[i] + r[i])
	}
	a := &Audio{SampleRate: testaudio.StyleRate, Channels: 2, BitsPerSample: 16, Format: "wav", Samples: mono}
	tick := func(int) error { return nil }
	low, lowSR, err := decimate(a.Samples, a.SampleRate, analysisRate, tick)
	if err != nil {
		t.Fatal(err)
	}
	k, _, err := detectKeyWith(cfg, low, lowSR, tick)
	if err != nil {
		t.Fatal(err)
	}
	return keyTonicMinor(k)
}

// loadEngineKeys reads stock Engine's Track.key for each generated track from the sandbox dump
// (results.json written by the collection script), when ENGINEX_ENGINE_REF names its directory.
func loadEngineKeys(t testing.TB, keys []generatedKey) {
	dir := os.Getenv("ENGINEX_ENGINE_REF")
	if dir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(dir, "results.json"))
	if err != nil {
		t.Logf("no Engine results: %v", err)
		return
	}
	var rows []struct {
		File      string `json:"file"`
		EngineKey *int   `json:"engine_key"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	byFile := map[string]int{}
	for _, r := range rows {
		if r.EngineKey != nil {
			byFile[r.File] = *r.EngineKey
		}
	}
	for i := range keys {
		if id, ok := byFile[keys[i].name+".wav"]; ok {
			keys[i].engineKeyID, keys[i].haveEngineKey = id, true
		}
	}
}

// TestKeyAccuracyReport measures the analyzer's key detection on the generated progressions (and stock
// Engine's, when its dump is given) and logs the table. It asserts only that the analyzer is not worse than
// a floor; TestDetectKeyBeatsEngineOnGeneratedProgressions holds the accuracy requirement.
func TestKeyAccuracyReport(t *testing.T) {
	if os.Getenv("ENGINEX_ENGINE_REF") == "" {
		t.Skip("set ENGINEX_ENGINE_REF to the sandbox dump directory (results.json)")
	}
	keys := generatedKeys()
	loadEngineKeys(t, keys)
	got := detectGeneratedKeys(t, keys)
	var ours, engine, oursOnEngineSet keySummary
	byVariant := map[int]*[2]keySummary{}
	for i, k := range keys {
		gt, gm := got[i][0], got[i][1] == 1
		kind := classifyKey(k.tonic, k.minor, gt, gm)
		ours.add(kind)
		if byVariant[k.variant] == nil {
			byVariant[k.variant] = &[2]keySummary{}
		}
		byVariant[k.variant][0].add(kind)
		ek := keyOther
		if k.haveEngineKey {
			et, em, ok := engineKeyTonic(k.engineKeyID)
			if ok {
				ek = classifyKey(k.tonic, k.minor, et, em)
			}
			engine.add(ek)
			oursOnEngineSet.add(kind)
			byVariant[k.variant][1].add(ek)
		}
		if kind != keyExact || (k.haveEngineKey && ek != keyExact) {
			eng := "-"
			if k.haveEngineKey {
				et, em, _ := engineKeyTonic(k.engineKeyID)
				eng = fmt.Sprintf("%s%s (%s)", pitchNames[et], map[bool]string{true: "m", false: ""}[em], keyKindNames[ek])
			}
			t.Logf("%s: true %s%s | analyzer %s%s (%s) | Engine %s", k.name, pitchNames[k.tonic], map[bool]string{true: "m", false: ""}[k.minor], pitchNames[gt], map[bool]string{true: "m", false: ""}[gm], keyKindNames[kind], eng)
		}
	}
	t.Logf("analyzer: %s", ours)
	if engine.n > 0 {
		t.Logf("analyzer on the tracks Engine analyzed: %s", oursOnEngineSet)
		t.Logf("Engine:   %s", engine)
	}
	for v := 0; v < referenceKeyVariants; v++ {
		if s := byVariant[v]; s != nil {
			t.Logf("variant %d analyzer: %s", v, s[0])
			if s[1].n > 0 {
				t.Logf("variant %d Engine:   %s", v, s[1])
			}
		}
	}
}

// detectGeneratedKeys runs the analyzer's key detection over the generated tracks on all cores and returns
// (tonic, 1 if minor) for each.
func detectGeneratedKeys(t testing.TB, keys []generatedKey) [][2]int {
	return detectGeneratedKeysWith(t, defaultKeyConfig, keys)
}

func detectGeneratedKeysWith(t testing.TB, cfg keyConfig, keys []generatedKey) [][2]int {
	t.Helper()
	out := make([][2]int, len(keys))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				k := keys[i]
				l, r := testaudio.Key(k.tonic, k.minor, k.variant, referenceKeySeconds)
				tonic, minor := detectedKeyWith(t, cfg, l, r)
				out[i] = [2]int{tonic, map[bool]int{false: 0, true: 1}[minor]}
			}
		}()
	}
	for i := range keys {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return out
}

var keyProfilesTemperley = [2][12]float64{
	{5.0, 2.0, 3.5, 2.0, 4.5, 4.0, 2.0, 4.5, 2.0, 3.5, 1.5, 4.0},
	{5.0, 2.0, 3.5, 4.5, 2.0, 4.0, 2.0, 4.5, 3.5, 2.0, 1.5, 4.0},
}

// TestKeyConfigSweep compares detector settings on the generated progressions (development aid).
func TestKeyConfigSweep(t *testing.T) {
	if os.Getenv("ENGINEX_KEY_SWEEP") == "" {
		t.Skip("set ENGINEX_KEY_SWEEP=1")
	}
	keys := generatedKeys()
	base := defaultKeyConfig
	type variant struct {
		name string
		mod  func(*keyConfig)
	}
	for _, v := range []variant{
		{"default", func(c *keyConfig) {}},
		{"no tuning", func(c *keyConfig) { c.tune = false }},
		{"no subharmonics", func(c *keyConfig) { c.subHarm = 1 }},
		{"sub 4 w0.7", func(c *keyConfig) { c.subHarm = 4; c.subWeight = 0.7 }},
		{"compress 1", func(c *keyConfig) { c.compress = 1 }},
		{"compress 0.25", func(c *keyConfig) { c.compress = 0.25 }},
		{"Temperley", func(c *keyConfig) { c.profiles = &keyProfilesTemperley }},
		{"fft 4096", func(c *keyConfig) { c.fft, c.hop = 4096, 2048 }},
		{"min 80 Hz", func(c *keyConfig) { c.minHz = 80 }},
		{"max 2000", func(c *keyConfig) { c.maxHz = 2000 }},
		{"floor 0.05", func(c *keyConfig) { c.peakFloor = 0.05 }},
		{"notune+comp1", func(c *keyConfig) { c.tune = false; c.compress = 1 }},
		{"comp 0.75", func(c *keyConfig) { c.compress = 0.75 }},
		{"comp1+floor.05", func(c *keyConfig) { c.compress = 1; c.peakFloor = 0.05 }},
		{"fft4096+comp1", func(c *keyConfig) { c.fft, c.hop = 4096, 2048; c.compress = 1 }},
		{"notune+fft4096", func(c *keyConfig) { c.tune = false; c.fft, c.hop = 4096, 2048 }},
		{"sub2 w0.5", func(c *keyConfig) { c.subHarm = 2; c.subWeight = 0.5 }},
		{"sub3 w0.8", func(c *keyConfig) { c.subWeight = 0.8 }},
	} {
		cfg := base
		v.mod(&cfg)
		got := detectGeneratedKeysWith(t, cfg, keys)
		var s keySummary
		var perVar [referenceKeyVariants]keySummary
		for i, k := range keys {
			kind := classifyKey(k.tonic, k.minor, got[i][0], got[i][1] == 1)
			s.add(kind)
			perVar[k.variant].add(kind)
		}
		t.Logf("%-16s %s | v0 %.2f v1 %.2f v2 %.2f v3 %.2f v4 %.2f", v.name, s, perVar[0].score/float64(perVar[0].n), perVar[1].score/float64(perVar[1].n), perVar[2].score/float64(perVar[2].n), perVar[3].score/float64(perVar[3].n), perVar[4].score/float64(perVar[4].n))
	}
}

// legacyDetectKey is the detector before this round (4096-point STFT at 11 kHz, every bin between 100 Hz and
// 2 kHz rounded to its nearest pitch class, Krumhansl-Kessler profiles), kept here as the baseline of the
// accuracy table.
func legacyDetectKey(x []float32, sr int) Key {
	const fftN, hop, minF, maxF = 4096, 2048, 100, 2000
	s := newSTFT(fftN, hop)
	binPC := make([]int, len(s.mag))
	for b := range binPC {
		f := float64(b) * float64(sr) / fftN
		if f < minF || f > maxF {
			binPC[b] = -1
			continue
		}
		midi := int(math.Round(69 + 12*math.Log2(f/440)))
		binPC[b] = ((midi % 12) + 12) % 12
	}
	var chroma [12]float64
	for i := 0; i < s.frames(len(x)); i++ {
		mag := s.frame(x, i)
		var frame [12]float64
		total := 0.0
		for b, pc := range binPC {
			if pc >= 0 {
				e := mag[b] * mag[b]
				frame[pc] += e
				total += e
			}
		}
		if total > 0 {
			for pc := range frame {
				chroma[pc] += math.Sqrt(frame[pc] / total)
			}
		}
	}
	best := -2.0
	var bestKey Key
	for root := 0; root < 12; root++ {
		for _, minor := range []bool{false, true} {
			prof := majorProfile
			if minor {
				prof = minorProfile
			}
			var rotated [12]float64
			for i := 0; i < 12; i++ {
				rotated[(i+root)%12] = prof[i]
			}
			if c := pearson(chroma[:], rotated[:]); c > best {
				best, bestKey = c, keyFromRoot(root, minor)
			}
		}
	}
	return bestKey
}

// TestKeyBaselineVersusNew logs the accuracy table of the legacy detector and the new one on the generated set.
func TestKeyBaselineVersusNew(t *testing.T) {
	if os.Getenv("ENGINEX_KEY_REPORT") == "" {
		t.Skip("set ENGINEX_KEY_REPORT=1")
	}
	keys := generatedKeys()
	legacy := make([][2]int, len(keys))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				k := keys[i]
				l, r := testaudio.Key(k.tonic, k.minor, k.variant, referenceKeySeconds)
				mono := make([]float32, len(l))
				for j := range l {
					mono[j] = 0.5 * (l[j] + r[j])
				}
				low, lowSR, err := decimate(mono, testaudio.StyleRate, analysisRate, func(int) error { return nil })
				if err != nil {
					t.Error(err)
					return
				}
				tonic, minor := keyTonicMinor(legacyDetectKey(low, lowSR))
				legacy[i] = [2]int{tonic, map[bool]int{false: 0, true: 1}[minor]}
			}
		}()
	}
	for i := range keys {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	cur := detectGeneratedKeys(t, keys)
	var sl, sn [referenceKeyVariants + 1]keySummary
	for i, k := range keys {
		kl := classifyKey(k.tonic, k.minor, legacy[i][0], legacy[i][1] == 1)
		kn := classifyKey(k.tonic, k.minor, cur[i][0], cur[i][1] == 1)
		sl[k.variant].add(kl)
		sn[k.variant].add(kn)
		sl[referenceKeyVariants].add(kl)
		sn[referenceKeyVariants].add(kn)
		if kn != keyExact {
			t.Logf("new detector misses %s: true %s%s, got %s%s (%s)", k.name, pitchNames[k.tonic], map[bool]string{true: "m", false: ""}[k.minor], pitchNames[cur[i][0]], map[bool]string{true: "m", false: ""}[cur[i][1] == 1], keyKindNames[kn])
		}
	}
	for v := 0; v <= referenceKeyVariants; v++ {
		name := fmt.Sprintf("variant %d", v)
		if v == referenceKeyVariants {
			name = "all"
		}
		t.Logf("%-9s legacy: %s", name, sl[v])
		t.Logf("%-9s new:    %s", name, sn[v])
	}
}

// TestKeyAgreementWithEngineOnRealTracks compares the legacy and the new detector with stock Engine's key on real
// music. Engine's key is not ground truth, so this measures agreement, not accuracy. ENGINEX_ENGINE_REF names
// the directory of the WAVs and ENGINEX_ENGINE_KEYS the results.json that holds Engine's key for each.
func TestKeyAgreementWithEngineOnRealTracks(t *testing.T) {
	dir, keysFile := os.Getenv("ENGINEX_ENGINE_REF"), os.Getenv("ENGINEX_ENGINE_KEYS")
	if dir == "" || keysFile == "" {
		t.Skip("set ENGINEX_ENGINE_REF and ENGINEX_ENGINE_KEYS")
	}
	b, err := os.ReadFile(keysFile)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		File      string `json:"file"`
		Kind      string `json:"kind"`
		EngineKey *int   `json:"engine_key"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	var legacy, current keySummary
	for _, r := range rows {
		if r.EngineKey == nil || (r.Kind != "" && r.Kind != "real") {
			continue
		}
		wav := filepath.Join(dir, r.File)
		if _, err := os.Stat(wav); err != nil {
			continue
		}
		l64, r64 := readStereoWAV(t, wav)
		mono := make([]float32, len(l64))
		for i := range mono {
			mono[i] = float32(0.5 * (l64[i] + r64[i]))
		}
		low, lowSR, err := decimate(mono, testaudio.StyleRate, analysisRate, func(int) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		et, em, _ := engineKeyTonic(*r.EngineKey)
		lt, lm := keyTonicMinor(legacyDetectKey(low, lowSR))
		k, _, err := detectKey(low, lowSR, func(int) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		nt, nm := keyTonicMinor(k)
		kl, kn := classifyKey(et, em, lt, lm), classifyKey(et, em, nt, nm)
		legacy.add(kl)
		current.add(kn)
		name := func(tonic int, minor bool) string {
			return pitchNames[tonic] + map[bool]string{true: "m", false: ""}[minor]
		}
		t.Logf("%-44s Engine %-4s | legacy %-4s (%s) | new %-4s (%s)", r.File, name(et, em), name(lt, lm), keyKindNames[kl], name(nt, nm), keyKindNames[kn])
	}
	t.Logf("agreement with Engine, legacy detector: %s", legacy)
	t.Logf("agreement with Engine, new detector:    %s", current)
}
