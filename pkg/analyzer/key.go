package analyzer

import (
	"fmt"
	"math"
)

// Key 是检测出的调性。EngineID 对应 Engine DJ 数据库中 Track.key 的取值
// （按五度圈排列，大调为偶数、其关系小调为下一个奇数）。
type Key struct {
	EngineID int    `json:"engineId"`
	Name     string `json:"name"`
	Camelot  string `json:"camelot"`
}

var pitchNames = [12]string{"C", "C#", "D", "Eb", "E", "F", "F#", "G", "Ab", "A", "Bb", "B"}

// Krumhansl-Kessler 调性模板。
var (
	majorProfile = [12]float64{6.35, 2.23, 3.48, 2.33, 4.38, 4.09, 2.52, 5.19, 2.39, 3.66, 2.29, 2.88}
	minorProfile = [12]float64{6.33, 2.68, 3.52, 5.38, 2.60, 3.53, 2.54, 4.75, 3.98, 2.69, 3.34, 3.17}
)

// KeyFromEngineID 由 Engine key id（0–23）构造 Key。
func KeyFromEngineID(id int) Key {
	if id < 0 || id > 23 {
		return Key{EngineID: -1}
	}
	step := id / 2 // 五度圈上距 C 大调的步数
	minor := id%2 == 1
	root := (7 * step) % 12
	name := pitchNames[root]
	letter := "B"
	if minor {
		root = (root + 9) % 12
		name = pitchNames[root] + "m"
		letter = "A"
	}
	return Key{EngineID: id, Name: name, Camelot: fmt.Sprintf("%d%s", (7+step)%12+1, letter)}
}

// keyFromRoot 把（主音音级, 是否小调）转换为 Key。
func keyFromRoot(root int, minor bool) Key {
	major := root
	if minor {
		major = (root + 3) % 12 // 关系大调
	}
	step := (major * 7) % 12 // 五度圈步数（7 是 7 关于模 12 的逆元）
	id := step * 2
	if minor {
		id++
	}
	return KeyFromEngineID(id)
}

// keyConfig is the chroma-and-profile key detector's parameters.
type keyConfig struct {
	fft, hop     int     // STFT size and hop at the analysis rate
	minHz, maxHz float64 // spectral peaks outside this band are ignored
	peakFloor    float64 // a peak below this fraction of the frame's strongest is ignored
	tune         bool    // estimate the recording's tuning from the peaks and correct the pitch classes
	subHarm      int     // a peak also counts, weighted subWeight^(h-1), for the pitch class of its h-th subharmonic
	subWeight    float64
	compress     float64 // a peak's weight is its magnitude to this power
	profiles     *[2][12]float64
}

// defaultKeyConfig is what Analyze uses.
var defaultKeyConfig = keyConfig{fft: 8192, hop: 4096, minHz: 55, maxHz: 3000, peakFloor: 0.02, tune: true, subHarm: 3, subWeight: 0.6, compress: 0.75, profiles: &keyProfilesKK}

var keyProfilesKK = [2][12]float64{majorProfile, minorProfile}

// detectKey 计算全曲 chroma，与 24 个调性模板求 Pearson 相关，取最大者。
// 置信度为最佳与次佳相关系数之差。
func detectKey(x []float32, sr int, tick func(int) error) (Key, float64, error) {
	return detectKeyWith(defaultKeyConfig, x, sr, tick)
}

type keyPeak struct{ semis, w float64 } // pitch in semitones from A4 (fractional), weight

// keyAccumulator collects the spectral peaks of every frame and turns them into a key at the end. It is
// the one key detector: Analyze feeds it whole-buffer frames and the streaming analyzer feeds it frames as
// they arrive, so both give the same answer for the same audio.
type keyAccumulator struct {
	cfg                 keyConfig
	binHz               float64
	lo, hi              int
	frames              [][]keyPeak
	tuneX, tuneY, tuneW float64
}

func newKeyAccumulator(cfg keyConfig, sr int) *keyAccumulator {
	binHz := float64(sr) / float64(cfg.fft)
	return &keyAccumulator{cfg: cfg, binHz: binHz, lo: max(2, int(cfg.minHz/binHz)), hi: min(cfg.fft/2-2, int(cfg.maxHz/binHz))}
}

// addMag takes one frame's magnitude spectrum (cfg.fft/2+1 bins).
func (a *keyAccumulator) addMag(mag []float64) {
	cfg := a.cfg
	top := 0.0
	for b := a.lo; b <= a.hi; b++ {
		top = max(top, mag[b])
	}
	if top <= 1e-9 {
		return
	}
	var peaks []keyPeak
	for b := a.lo; b <= a.hi; b++ {
		m := mag[b]
		if m < cfg.peakFloor*top || m <= mag[b-1] || m < mag[b+1] {
			continue
		}
		// parabolic interpolation of the peak position on log magnitudes
		la, lb, lc := math.Log(mag[b-1]+1e-12), math.Log(m+1e-12), math.Log(mag[b+1]+1e-12)
		d := 0.0
		if den := la - 2*lb + lc; den < 0 {
			d = 0.5 * (la - lc) / den
		}
		d = math.Max(-1, math.Min(1, d))
		semis := 12 * math.Log2((float64(b)+d)*a.binHz/440)
		var w float64
		if cfg.compress == 0.75 {
			s := math.Sqrt(m / top)
			w = s * math.Sqrt(s)
		} else {
			w = math.Pow(m/top, cfg.compress)
		}
		peaks = append(peaks, keyPeak{semis, w})
		dev := semis - math.Round(semis)
		a.tuneX += w * math.Cos(2*math.Pi*dev)
		a.tuneY += w * math.Sin(2*math.Pi*dev)
		a.tuneW += w
	}
	a.frames = append(a.frames, peaks)
}

func (a *keyAccumulator) result() (Key, float64) {
	cfg := a.cfg
	if len(a.frames) == 0 {
		return Key{}, 0
	}
	tuning := 0.0 // semitones the recording sits above A440
	if cfg.tune && a.tuneW > 0 {
		tuning = math.Atan2(a.tuneY, a.tuneX) / (2 * math.Pi)
	}
	subN := max(1, cfg.subHarm)
	var subSemisArr [16]float64
	var subWeightsArr [16]float64
	subSemis := subSemisArr[:0]
	subWeights := subWeightsArr[:0]
	if subN <= len(subSemisArr) {
		subSemis = subSemisArr[:subN]
		subWeights = subWeightsArr[:subN]
	} else {
		subSemis = make([]float64, subN)
		subWeights = make([]float64, subN)
	}
	for h := 1; h <= subN; h++ {
		subSemis[h-1] = 12 * math.Log2(float64(h))
		subWeights[h-1] = math.Pow(cfg.subWeight, float64(h-1))
	}
	var chroma [12]float64
	for _, peaks := range a.frames {
		var frame [12]float64
		total := 0.0
		for _, p := range peaks {
			for h := 0; h < subN; h++ {
				// the (h+1)-th subharmonic is 12*log2(h+1) semitones below
				pc := p.semis - tuning - subSemis[h]
				c := int(math.Round(pc+9)) % 12
				if c < 0 {
					c += 12
				}
				wt := p.w * subWeights[h]
				frame[c] += wt
				total += wt
			}
		}
		if total > 0 {
			for pc := range frame {
				chroma[pc] += frame[pc] / total
			}
		}
	}
	best, second := -2.0, -2.0
	var bestKey Key
	for root := 0; root < 12; root++ {
		for _, minor := range []bool{false, true} {
			prof := cfg.profiles[0]
			if minor {
				prof = cfg.profiles[1]
			}
			var rotated [12]float64
			for i := 0; i < 12; i++ {
				rotated[(i+root)%12] = prof[i]
			}
			c := pearson(chroma[:], rotated[:])
			if c > best {
				second = best
				best, bestKey = c, keyFromRoot(root, minor)
			} else if c > second {
				second = c
			}
		}
	}
	return bestKey, best - second
}

func detectKeyWith(cfg keyConfig, x []float32, sr int, tick func(int) error) (Key, float64, error) {
	s := newSTFT(cfg.fft, cfg.hop)
	acc := newKeyAccumulator(cfg, sr)
	nf := s.frames(len(x))
	for i := 0; i < nf; i++ {
		acc.addMag(s.frameRange(x, i, acc.lo-1, acc.hi+1))
		if err := tick(i * cfg.hop); err != nil {
			return Key{}, 0, err
		}
	}
	k, conf := acc.result()
	return k, conf, nil
}

func pearson(a, b []float64) float64 {
	var ma, mb float64
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	ma /= float64(len(a))
	mb /= float64(len(b))
	var num, da, db float64
	for i := range a {
		x, y := a[i]-ma, b[i]-mb
		num += x * y
		da += x * x
		db += y * y
	}
	if da == 0 || db == 0 {
		return 0
	}
	return num / math.Sqrt(da*db)
}
