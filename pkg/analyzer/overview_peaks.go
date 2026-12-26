package analyzer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/hajimehoshi/go-mp3"
	"github.com/jfreymuth/oggvorbis"
	"github.com/mewkiz/flac"
)

const (
	// OverviewSidecarMagic identifies atomic overview peak sidecar files written
	// by stream-sync for OfflineAnalyzer and Engine.
	OverviewSidecarMagic = "EXOV1"
	// OverviewRawSize is the exact uncompressed size of Engine's 1024-bin overviewWaveFormData:
	// >Q(1024) >Q(1024) >d(samplesPerBin) + 1024*3 band bytes + 3 trailer bytes.
	OverviewRawSize          = 24 + OverviewEntries*3 + 3 // 3099
	overviewSidecarHeaderLen = 17
	overviewMaxZLen          = 16384
	overviewFingerprintEdge  = 64 << 10
	overviewFineBuckets      = 8192
	overviewInitialBucketLen = 16

	overviewLowCutHz  = 250.0
	overviewHighCutHz = 2500.0
)

// ErrUnsupportedOverviewFormat reports a valid audio file whose container or
// codec is intentionally left on stock Engine analysis (such as .mp4/AAC).
var ErrUnsupportedOverviewFormat = errors.New("analyzer: overview peaks: unsupported format")

// OverviewPeaks holds the uncompressed 3099-byte and qCompressed overviewWaveFormData
// computed from a track's audio using per-bin peak detection across 3 Butterworth bands.
type OverviewPeaks struct {
	Raw        [OverviewRawSize]byte
	Compressed []byte
	// Scaled reports that a band passed the fixed grid (127 for a peak of 1.0) and was scaled so its loudest bin
	// is 127 for drawing; such bytes are not levels, so Track Gain must not estimate from them (see Loudness).
	Scaled bool
	// Loudness is the BS.1770-4 reading of the same decode, made with Track Gain's own stereo meter (what
	// MeasureFileLoudness gives for the file); HasLoudness is false where it would not be that reading (a decoder
	// that only gives a mono mix of a stereo source) or the track has no loudness (below the gates).
	Loudness    FileLoudness
	HasLoudness bool
	SampleRate  int
	Channels    int
	Samples     int64
	Format      string
	Trailer     [3]byte
}

// OverviewFileFingerprint hashes the exact file size plus the first and last
// 64 KiB of path so stream-sync and OfflineAnalyzer match the same downloaded
// audio content independently of Engine's internal 40-hex download filename hash.
func OverviewFileFingerprint(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("analyzer: overview fingerprint requires a regular file")
	}
	size := uint64(st.Size())
	h := sha256.New()
	var lenBuf [8]byte
	binary.LittleEndian.PutUint64(lenBuf[:], size)
	h.Write(lenBuf[:])

	var buf [overviewFingerprintEdge]byte
	first := int64(size)
	if first > overviewFingerprintEdge {
		first = overviewFingerprintEdge
	}
	if first > 0 {
		if _, err := io.ReadFull(f, buf[:first]); err != nil {
			return "", err
		}
		h.Write(buf[:first])
	}
	if size > overviewFingerprintEdge {
		if _, err := f.Seek(int64(size)-overviewFingerprintEdge, io.SeekStart); err != nil {
			return "", err
		}
		if _, err := io.ReadFull(f, buf[:]); err != nil {
			return "", err
		}
		h.Write(buf[:])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// EncodeOverviewSidecar packs raw (3099 bytes) and compressed (Qt qCompress)
// into a checksummed EXOV1 sidecar payload.
func EncodeOverviewSidecar(raw, compressed []byte) ([]byte, error) {
	if err := validateOverviewRaw(raw); err != nil {
		return nil, err
	}
	if len(compressed) <= 4 || len(compressed) > overviewMaxZLen {
		return nil, errors.New("analyzer: invalid compressed overview length")
	}
	out := make([]byte, overviewSidecarHeaderLen+len(raw)+len(compressed))
	copy(out[0:5], OverviewSidecarMagic)
	binary.LittleEndian.PutUint32(out[5:9], uint32(len(raw)))
	binary.LittleEndian.PutUint32(out[9:13], uint32(len(compressed)))
	copy(out[17:], raw)
	copy(out[17+len(raw):], compressed)
	crc := crc32.ChecksumIEEE(out[17:])
	binary.LittleEndian.PutUint32(out[13:17], crc)
	return out, nil
}

// ParseOverviewSidecar validates EXOV1 framing, CRC-32, raw header, band bounds,
// and trailer maxima, returning slices pointing into data.
func ParseOverviewSidecar(data []byte) (raw, compressed []byte, err error) {
	if len(data) < overviewSidecarHeaderLen+OverviewRawSize+5 || string(data[0:5]) != OverviewSidecarMagic {
		return nil, nil, errors.New("analyzer: invalid overview sidecar header")
	}
	rawLen := binary.LittleEndian.Uint32(data[5:9])
	zLen := binary.LittleEndian.Uint32(data[9:13])
	wantCRC := binary.LittleEndian.Uint32(data[13:17])
	if rawLen != OverviewRawSize || zLen <= 4 || zLen > overviewMaxZLen {
		return nil, nil, errors.New("analyzer: invalid overview sidecar lengths")
	}
	if uint64(overviewSidecarHeaderLen)+uint64(rawLen)+uint64(zLen) != uint64(len(data)) {
		return nil, nil, errors.New("analyzer: truncated overview sidecar")
	}
	payload := data[overviewSidecarHeaderLen:]
	if crc32.ChecksumIEEE(payload) != wantCRC {
		return nil, nil, errors.New("analyzer: overview sidecar checksum mismatch")
	}
	raw = payload[:rawLen]
	compressed = payload[rawLen:]
	if err := validateOverviewRaw(raw); err != nil {
		return nil, nil, err
	}
	got, err := enginedb.QUncompress(compressed, OverviewRawSize)
	if err != nil {
		return nil, nil, fmt.Errorf("analyzer: invalid compressed overview: %w", err)
	}
	if !bytes.Equal(got, raw) {
		return nil, nil, errors.New("analyzer: compressed overview does not match raw overview")
	}
	return raw, compressed, nil
}

func validateOverviewRaw(raw []byte) error {
	if len(raw) != OverviewRawSize {
		return errors.New("analyzer: raw overview must be 3099 bytes")
	}
	length := binary.BigEndian.Uint64(raw[0:8])
	bins := binary.BigEndian.Uint64(raw[8:16])
	step := math.Float64frombits(binary.BigEndian.Uint64(raw[16:24]))
	if length != OverviewEntries || bins != OverviewEntries || math.IsNaN(step) || math.IsInf(step, 0) || step <= 0 {
		return errors.New("analyzer: invalid raw overview envelope")
	}
	var maxL, maxM, maxH byte
	for i := 0; i < OverviewEntries; i++ {
		off := 24 + i*3
		l, m, h := raw[off], raw[off+1], raw[off+2]
		if l > 127 || m > 127 || h > 127 {
			return errors.New("analyzer: raw overview peak exceeds 127")
		}
		if l > maxL {
			maxL = l
		}
		if m > maxM {
			maxM = m
		}
		if h > maxH {
			maxH = h
		}
	}
	trl := raw[OverviewRawSize-3:]
	if trl[0] != maxL || trl[1] != maxM || trl[2] != maxH {
		return errors.New("analyzer: raw overview trailer does not match band maxima")
	}
	return nil
}

// WriteOverviewSidecar atomically writes <dir>/<fp>.ov, updates <dir>/.ready,
// and bounds <dir> to at most maxEntries .ov files (oldest ModTime evicted first).
func WriteOverviewSidecar(dir, fp string, p *OverviewPeaks, maxEntries int) (string, error) {
	if p == nil || len(fp) != 64 || !isHexLower(fp) {
		return "", errors.New("analyzer: invalid overview sidecar arguments")
	}
	data, err := EncodeOverviewSidecar(p.Raw[:], p.Compressed)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, fp+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil {
		os.Remove(tmpPath)
		return "", werr
	}
	if cerr != nil {
		os.Remove(tmpPath)
		return "", cerr
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	dest := filepath.Join(dir, fp+".ov")
	if err := os.Rename(tmpPath, dest); err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	mark := filepath.Join(dir, ".ready")
	now := time.Now()
	if os.Chtimes(mark, now, now) != nil {
		_ = os.WriteFile(mark, nil, 0o644)
	}
	if maxEntries > 0 {
		pruneOverviewSidecars(dir, dest, maxEntries)
	}
	return dest, nil
}

func isHexLower(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func pruneOverviewSidecars(dir, keepPath string, maxEntries int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		mt   time.Time
	}
	var files []item
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".ov") {
			continue
		}
		full := filepath.Join(dir, name)
		if full == keepPath {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, item{path: full, mt: info.ModTime()})
	}
	limit := maxEntries - 1
	if limit < 0 {
		limit = 0
	}
	if len(files) <= limit {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mt.Before(files[j].mt) })
	for i := 0; i < len(files)-limit; i++ {
		base := strings.TrimSuffix(files[i].path, ".ov")
		_ = os.Remove(files[i].path)
		_ = os.Remove(base + ".replay")
		_ = os.Remove(base + ".replay.arm")
		_ = os.Remove(base + ".replay.run")
		_ = os.Remove(base + ".lufs")
	}
}

type biquad32 struct {
	b0, b1, b2, a1, a2 float32
	z1, z2             float32
}

func makeButterworthLP2(fc, fs float64) biquad32 {
	k := math.Tan(math.Pi * fc / fs)
	k2 := k * k
	n := 1.0 / (1.0 + math.Sqrt2*k + k2)
	return biquad32{
		b0: float32(k2 * n),
		b1: float32(2.0 * k2 * n),
		b2: float32(k2 * n),
		a1: float32(2.0 * (k2 - 1.0) * n),
		a2: float32((1.0 - math.Sqrt2*k + k2) * n),
	}
}

func makeButterworthHP2(fc, fs float64) biquad32 {
	k := math.Tan(math.Pi * fc / fs)
	k2 := k * k
	n := 1.0 / (1.0 + math.Sqrt2*k + k2)
	return biquad32{
		b0: float32(n),
		b1: float32(-2.0 * n),
		b2: float32(n),
		a1: float32(2.0 * (k2 - 1.0) * n),
		a2: float32((1.0 - math.Sqrt2*k + k2) * n),
	}
}

func makeButterworthBP2(f1, f2, fs float64) (biquad32, biquad32) {
	w1 := 2.0 * math.Tan(math.Pi*f1/fs)
	w2 := 2.0 * math.Tan(math.Pi*f2/fs)
	bw := w2 - w1
	w02 := w1 * w2
	p1 := complex(-math.Sqrt2/2, math.Sqrt2/2)
	bp := complex(bw, 0) * p1
	disc := bp*bp - complex(4*w02, 0)
	r := math.Hypot(real(disc), imag(disc))
	th := math.Atan2(imag(disc), real(disc)) / 2
	sq := complex(math.Sqrt(r)*math.Cos(th), math.Sqrt(r)*math.Sin(th))
	sRoots := [2]complex128{(bp + sq) / 2, (bp - sq) / 2}
	var secs [2]biquad32
	for i := 0; i < 2; i++ {
		den := complex(2, 0) - sRoots[i]
		zk := (complex(2, 0) + sRoots[i]) / den
		g := (2.0 * bw) / (real(den)*real(den) + imag(den)*imag(den))
		secs[i] = biquad32{
			b0: float32(g),
			b2: float32(-g),
			a1: float32(-2.0 * real(zk)),
			a2: float32(real(zk)*real(zk) + imag(zk)*imag(zk)),
		}
	}
	return secs[0], secs[1]
}

type peakFilterBank struct {
	sr, ch, bps int
	total       int64
	scale       float32

	lpL, lpR   biquad32
	bp1L, bp2L biquad32
	bp1R, bp2R biquad32
	hpL, hpR   biquad32

	// Direct 1024-bin path when total > 0.
	pkL, pkM, pkH [OverviewEntries]float32
	sampleIdx     int64
	bin           int
	nextBinStart  int64

	// Streaming O(1)-memory adaptive bucket path when total <= 0 (MP3 / Ogg / streamed WAV).
	fineL, fineM, fineH [overviewFineBuckets]float32
	bucketWidth         int64
	bucketIdx           int
	nextBucketStart     int64

	// Track Gain's stereo meter on the same samples (a mono source feeds both sides, as MeasureFileLoudness
	// does). loudExact is false for a mono mix of a stereo source, which is not the reading Track Gain makes.
	meter     *LoudnessMeter
	meterL    [1024]float32
	meterR    [1024]float32
	meterN    int
	loudExact bool
}

func newPeakFilterBank(sr, ch, bps int, total int64) (*peakFilterBank, error) {
	if sr < 8000 || sr > 384000 || ch < 1 || ch > 8 || bps < 8 || bps > 64 {
		return nil, fmt.Errorf("analyzer: overview peaks: invalid format sr=%d ch=%d bps=%d", sr, ch, bps)
	}
	highCut := overviewHighCutHz
	if maxHz := 0.45 * float64(sr); highCut > maxHz {
		highCut = maxHz
	}
	bp1, bp2 := makeButterworthBP2(overviewLowCutHz, highCut, float64(sr))
	scale := float32(1.0 / float64(uint64(1)<<uint(bps-1)))
	b := &peakFilterBank{
		sr:    sr,
		ch:    ch,
		bps:   bps,
		total: total,
		scale: scale,
		lpL:   makeButterworthLP2(overviewLowCutHz, float64(sr)),
		lpR:   makeButterworthLP2(overviewLowCutHz, float64(sr)),
		bp1L:  bp1,
		bp2L:  bp2,
		bp1R:  bp1,
		bp2R:  bp2,
		hpL:   makeButterworthHP2(highCut, float64(sr)),
		hpR:   makeButterworthHP2(highCut, float64(sr)),
	}
	b.meter, b.loudExact = NewStereoLoudnessMeter(sr), ch <= 2
	if total > 0 {
		b.nextBinStart = (total + OverviewEntries - 1) / OverviewEntries
		if b.nextBinStart < 1 {
			b.nextBinStart = 1
		}
	} else {
		b.bucketWidth = overviewInitialBucketLen
		b.nextBucketStart = b.bucketWidth
	}
	return b, nil
}

// feedInt32 runs the 3-band biquad filter bank and updates either fixed 1024 bins
// (when total > 0) or adaptive fine buckets (when total <= 0).
func (b *peakFilterBank) feedInt32(s0, s1 []int32) {
	bs := len(s0)
	if bs == 0 {
		return
	}
	if useMonoPeakSIMD(b.sr) {
		var left, right [4096]float32
		for len(s0) > 0 {
			n := min(len(s0), len(left))
			for i, v := range s0[:n] {
				left[i] = float32(v) * b.scale
			}
			if s1 == nil {
				b.feedFloat32Mono(left[:n])
			} else {
				for i, v := range s1[:n] {
					right[i] = float32(v) * b.scale
				}
				b.feedFloat32Stereo(left[:n], right[:n])
				s1 = s1[n:]
			}
			s0 = s0[n:]
		}
		return
	}
	if b.total <= 0 {
		sc := b.scale
		for i := 0; i < bs; i++ {
			xL := float32(s0[i]) * sc
			var xR float32
			if s1 != nil {
				xR = float32(s1[i]) * sc
			}
			b.pushFloatSample(xL, xR, s1 != nil)
		}
		return
	}

	for i := 0; i < bs; i++ { // the kernel below filters the samples itself: give the meter the same frames
		var xR float32
		if s1 != nil {
			xR = float32(s1[i]) * b.scale
		}
		b.meterPush(float32(s0[i])*b.scale, xR, s1 != nil)
	}
	lb0, lb1, lb2, la1, la2 := b.lpL.b0, b.lpL.b1, b.lpL.b2, b.lpL.a1, b.lpL.a2
	lz1L, lz2L, lz1R, lz2R := b.lpL.z1, b.lpL.z2, b.lpR.z1, b.lpR.z2
	m1b0, m1b2, m1a1, m1a2 := b.bp1L.b0, b.bp1L.b2, b.bp1L.a1, b.bp1L.a2
	m1z1L, m1z2L, m1z1R, m1z2R := b.bp1L.z1, b.bp1L.z2, b.bp1R.z1, b.bp1R.z2
	m2b0, m2b2, m2a1, m2a2 := b.bp2L.b0, b.bp2L.b2, b.bp2L.a1, b.bp2L.a2
	m2z1L, m2z2L, m2z1R, m2z2R := b.bp2L.z1, b.bp2L.z2, b.bp2R.z1, b.bp2R.z2
	hb0, hb1, hb2, ha1, ha2 := b.hpL.b0, b.hpL.b1, b.hpL.b2, b.hpL.a1, b.hpL.a2
	hz1L, hz2L, hz1R, hz2R := b.hpL.z1, b.hpL.z2, b.hpR.z1, b.hpR.z2
	scale := b.scale
	stereo := s1 != nil

	i := 0
	for i < bs {
		rem64 := b.nextBinStart - b.sampleIdx
		if rem64 <= 0 {
			if b.bin < OverviewEntries-1 {
				b.bin++
			}
			if b.bin == OverviewEntries-1 {
				b.nextBinStart = 1 << 62
			} else {
				b.nextBinStart = (int64(b.bin+1)*b.total + OverviewEntries - 1) / OverviewEntries
			}
			continue
		}
		startI := i
		endI := bs
		if rem64 < int64(bs-i) {
			endI = i + int(rem64)
		}
		bin := b.bin
		pL, pM, pH := b.pkL[bin], b.pkM[bin], b.pkH[bin]
		if stereo {
			for ; i < endI; i++ {
				xL := float32(s0[i]) * scale
				xR := float32(s1[i]) * scale

				y := lb0*xL + lz1L
				lz1L = lb1*xL - la1*y + lz2L
				lz2L = lb2*xL - la2*y
				if y < 0 {
					y = -y
				}
				if y > pL {
					pL = y
				}
				y = lb0*xR + lz1R
				lz1R = lb1*xR - la1*y + lz2R
				lz2R = lb2*xR - la2*y
				if y < 0 {
					y = -y
				}
				if y > pL {
					pL = y
				}

				y1 := m1b0*xL + m1z1L
				m1z1L = -m1a1*y1 + m1z2L
				m1z2L = m1b2*xL - m1a2*y1
				y2 := m2b0*y1 + m2z1L
				m2z1L = -m2a1*y2 + m2z2L
				m2z2L = m2b2*y1 - m2a2*y2
				if y2 < 0 {
					y2 = -y2
				}
				if y2 > pM {
					pM = y2
				}
				y1 = m1b0*xR + m1z1R
				m1z1R = -m1a1*y1 + m1z2R
				m1z2R = m1b2*xR - m1a2*y1
				y2 = m2b0*y1 + m2z1R
				m2z1R = -m2a1*y2 + m2z2R
				m2z2R = m2b2*y1 - m2a2*y2
				if y2 < 0 {
					y2 = -y2
				}
				if y2 > pM {
					pM = y2
				}

				yh := hb0*xL + hz1L
				hz1L = hb1*xL - ha1*yh + hz2L
				hz2L = hb2*xL - ha2*yh
				if yh < 0 {
					yh = -yh
				}
				if yh > pH {
					pH = yh
				}
				yh = hb0*xR + hz1R
				hz1R = hb1*xR - ha1*yh + hz2R
				hz2R = hb2*xR - ha2*yh
				if yh < 0 {
					yh = -yh
				}
				if yh > pH {
					pH = yh
				}
			}
		} else {
			for ; i < endI; i++ {
				xL := float32(s0[i]) * scale
				y := lb0*xL + lz1L
				lz1L = lb1*xL - la1*y + lz2L
				lz2L = lb2*xL - la2*y
				if y < 0 {
					y = -y
				}
				if y > pL {
					pL = y
				}

				y1 := m1b0*xL + m1z1L
				m1z1L = -m1a1*y1 + m1z2L
				m1z2L = m1b2*xL - m1a2*y1
				y2 := m2b0*y1 + m2z1L
				m2z1L = -m2a1*y2 + m2z2L
				m2z2L = m2b2*y1 - m2a2*y2
				if y2 < 0 {
					y2 = -y2
				}
				if y2 > pM {
					pM = y2
				}

				yh := hb0*xL + hz1L
				hz1L = hb1*xL - ha1*yh + hz2L
				hz2L = hb2*xL - ha2*yh
				if yh < 0 {
					yh = -yh
				}
				if yh > pH {
					pH = yh
				}
			}
		}
		b.pkL[bin], b.pkM[bin], b.pkH[bin] = pL, pM, pH
		b.sampleIdx += int64(endI - startI)
	}

	b.lpL.z1, b.lpL.z2, b.lpR.z1, b.lpR.z2 = lz1L, lz2L, lz1R, lz2R
	b.bp1L.z1, b.bp1L.z2, b.bp1R.z1, b.bp1R.z2 = m1z1L, m1z2L, m1z1R, m1z2R
	b.bp2L.z1, b.bp2L.z2, b.bp2R.z1, b.bp2R.z2 = m2z1L, m2z2L, m2z1R, m2z2R
	b.hpL.z1, b.hpL.z2, b.hpR.z1, b.hpR.z2 = hz1L, hz2L, hz1R, hz2R
}

// meterPush feeds one frame to the loudness meter (buffered); a mono frame feeds both sides.
func (b *peakFilterBank) meterPush(xL, xR float32, stereo bool) {
	if !stereo {
		xR = xL
	}
	b.meterL[b.meterN], b.meterR[b.meterN] = xL, xR
	if b.meterN++; b.meterN == len(b.meterL) {
		b.meterFlush()
	}
}

func (b *peakFilterBank) meterFlush() {
	if b.meterN > 0 {
		b.meter.WriteStereo(b.meterL[:b.meterN], b.meterR[:b.meterN])
		b.meterN = 0
	}
}

// meterBlock feeds a block of frames (right nil: mono, both sides) after any buffered frames.
func (b *peakFilterBank) meterBlock(left, right []float32) {
	b.meterFlush()
	if right == nil {
		right = left
	}
	b.meter.WriteStereo(left, right)
}

func (b *peakFilterBank) pushFloatSample(xL, xR float32, stereo bool) {
	b.meterPush(xL, xR, stereo)
	y := b.lpL.b0*xL + b.lpL.z1
	b.lpL.z1 = b.lpL.b1*xL - b.lpL.a1*y + b.lpL.z2
	b.lpL.z2 = b.lpL.b2*xL - b.lpL.a2*y
	aL := y
	if aL < 0 {
		aL = -aL
	}

	y1 := b.bp1L.b0*xL + b.bp1L.z1
	b.bp1L.z1 = -b.bp1L.a1*y1 + b.bp1L.z2
	b.bp1L.z2 = b.bp1L.b2*xL - b.bp1L.a2*y1
	y2 := b.bp2L.b0*y1 + b.bp2L.z1
	b.bp2L.z1 = -b.bp2L.a1*y2 + b.bp2L.z2
	b.bp2L.z2 = b.bp2L.b2*y1 - b.bp2L.a2*y2
	aM := y2
	if aM < 0 {
		aM = -aM
	}

	yh := b.hpL.b0*xL + b.hpL.z1
	b.hpL.z1 = b.hpL.b1*xL - b.hpL.a1*yh + b.hpL.z2
	b.hpL.z2 = b.hpL.b2*xL - b.hpL.a2*yh
	aH := yh
	if aH < 0 {
		aH = -aH
	}

	if stereo {
		y = b.lpR.b0*xR + b.lpR.z1
		b.lpR.z1 = b.lpR.b1*xR - b.lpR.a1*y + b.lpR.z2
		b.lpR.z2 = b.lpR.b2*xR - b.lpR.a2*y
		if y < 0 {
			y = -y
		}
		if y > aL {
			aL = y
		}

		y1 = b.bp1R.b0*xR + b.bp1R.z1
		b.bp1R.z1 = -b.bp1R.a1*y1 + b.bp1R.z2
		b.bp1R.z2 = b.bp1R.b2*xR - b.bp1R.a2*y1
		y2 = b.bp2R.b0*y1 + b.bp2R.z1
		b.bp2R.z1 = -b.bp2R.a1*y2 + b.bp2R.z2
		b.bp2R.z2 = b.bp2R.b2*y1 - b.bp2R.a2*y2
		if y2 < 0 {
			y2 = -y2
		}
		if y2 > aM {
			aM = y2
		}

		yh = b.hpR.b0*xR + b.hpR.z1
		b.hpR.z1 = b.hpR.b1*xR - b.hpR.a1*yh + b.hpR.z2
		b.hpR.z2 = b.hpR.b2*xR - b.hpR.a2*yh
		if yh < 0 {
			yh = -yh
		}
		if yh > aH {
			aH = yh
		}
	}

	if b.total > 0 {
		for b.sampleIdx >= b.nextBinStart {
			if b.bin < OverviewEntries-1 {
				b.bin++
			}
			if b.bin == OverviewEntries-1 {
				b.nextBinStart = 1 << 62
			} else {
				b.nextBinStart = (int64(b.bin+1)*b.total + OverviewEntries - 1) / OverviewEntries
			}
		}
		if aL > b.pkL[b.bin] {
			b.pkL[b.bin] = aL
		}
		if aM > b.pkM[b.bin] {
			b.pkM[b.bin] = aM
		}
		if aH > b.pkH[b.bin] {
			b.pkH[b.bin] = aH
		}
		b.sampleIdx++
		return
	}

	for b.sampleIdx >= b.nextBucketStart {
		b.bucketIdx++
		if b.bucketIdx >= overviewFineBuckets {
			half := overviewFineBuckets / 2
			for i := 0; i < half; i++ {
				j := i * 2
				b.fineL[i] = max(b.fineL[j], b.fineL[j+1])
				b.fineM[i] = max(b.fineM[j], b.fineM[j+1])
				b.fineH[i] = max(b.fineH[j], b.fineH[j+1])
			}
			for i := half; i < overviewFineBuckets; i++ {
				b.fineL[i], b.fineM[i], b.fineH[i] = 0, 0, 0
			}
			b.bucketWidth *= 2
			b.bucketIdx = half
		}
		b.nextBucketStart += b.bucketWidth
	}
	if aL > b.fineL[b.bucketIdx] {
		b.fineL[b.bucketIdx] = aL
	}
	if aM > b.fineM[b.bucketIdx] {
		b.fineM[b.bucketIdx] = aM
	}
	if aH > b.fineH[b.bucketIdx] {
		b.fineH[b.bucketIdx] = aH
	}
	b.sampleIdx++
}

func (b *peakFilterBank) finish(format string) (*OverviewPeaks, error) {
	if b.sampleIdx <= 0 {
		return nil, errors.New("analyzer: overview peaks: no audio samples")
	}
	if b.total <= 0 {
		// Resample fine buckets onto 1024 overview bins using exact sample midpoints.
		total := b.sampleIdx
		nBuckets := int((total + b.bucketWidth - 1) / b.bucketWidth)
		if nBuckets > overviewFineBuckets {
			nBuckets = overviewFineBuckets
		}
		for k := 0; k < nBuckets; k++ {
			midSample := int64(k)*b.bucketWidth + b.bucketWidth/2
			if midSample >= total {
				midSample = total - 1
			}
			bin := int((midSample * OverviewEntries) / total)
			if bin >= OverviewEntries {
				bin = OverviewEntries - 1
			}
			if b.fineL[k] > b.pkL[bin] {
				b.pkL[bin] = b.fineL[k]
			}
			if b.fineM[k] > b.pkM[bin] {
				b.pkM[bin] = b.fineM[k]
			}
			if b.fineH[k] > b.pkH[bin] {
				b.pkH[bin] = b.fineH[k]
			}
		}
	}

	out := &OverviewPeaks{
		SampleRate: b.sr,
		Channels:   b.ch,
		Samples:    b.sampleIdx,
		Format:     format,
	}
	binary.BigEndian.PutUint64(out.Raw[0:8], OverviewEntries)
	binary.BigEndian.PutUint64(out.Raw[8:16], OverviewEntries)
	step := float64(b.sampleIdx) / float64(OverviewEntries)
	binary.BigEndian.PutUint64(out.Raw[16:24], math.Float64bits(step))

	// The deck's Half and Tri-Band strips draw each bin divided by its band's trailer byte, so only a bin's
	// ratio to the band's loudest bin is ever seen. The bytes are the peaks on a fixed grid (127 for a peak of
	// 1.0), and they used to be clamped at 127: the filtered peaks of a loud master pass 1.0 in nearly every bin,
	// so every bin equalled the trailer and the strip was one flat full-height band (maintainer's photo,
	// 2026-12-20). A band that stays within the grid keeps its bytes exactly; only a band that passes 127 is
	// scaled so its loudest bin is 127 (Scaled), and Track Gain then gets the measured Loudness instead.
	var l, m, h [OverviewEntries]byte
	sl, sm, sh := peakBandBytes(&b.pkL, &l), peakBandBytes(&b.pkM, &m), peakBandBytes(&b.pkH, &h)
	out.Scaled = sl || sm || sh
	var maxL, maxM, maxH byte
	for i := 0; i < OverviewEntries; i++ {
		off := 24 + i*3
		out.Raw[off], out.Raw[off+1], out.Raw[off+2] = l[i], m[i], h[i]
		maxL, maxM, maxH = max(maxL, l[i]), max(maxM, m[i]), max(maxH, h[i])
	}
	out.Trailer = [3]byte{maxL, maxM, maxH}
	copy(out.Raw[OverviewRawSize-3:], out.Trailer[:])
	b.meterFlush()
	if lr, ok := b.meter.Result(); ok && b.loudExact {
		out.Loudness = FileLoudness{LUFS: lr.LUFS, PeakDB: lr.PeakDBFS(), Stereo: true}
		out.HasLoudness = true
	}
	z, err := enginedb.QCompress(out.Raw[:])
	if err != nil {
		return nil, err
	}
	out.Compressed = z
	return out, nil
}

// peakQuantumCap bounds a bin on the peak grid: 64 times full scale, which no decoded peak reaches.
const peakQuantumCap = 127 * 64

// peakQuantum is a bin's peak on the old fixed grid (127 for a peak of 1.0) without the old clamp at 127;
// 0 for a negative, NaN or infinite value. Rounding on this grid first keeps the NEON and scalar filter paths,
// which differ in the last float bits, on the same integers (TestBiquadSIMD*OverviewMatchesLegacyBins).
func peakQuantum(v float32) int32 {
	if !(v > 0) || math.IsInf(float64(v), 1) {
		return 0
	}
	return int32(min(math.Round(float64(v)*127), peakQuantumCap))
}

// peakBandBytes writes one band's bytes: every bin's peakQuantum, unchanged while the band's loudest bin is within
// 127, so such a band is byte for byte what it always was; past 127 every bin is scaled so the loudest is 127
// (integer rounding) and the band keeps its shape instead of clamping flat. It reports whether it scaled. A band
// with no peak on the grid stays at zero.
func peakBandBytes(pk *[OverviewEntries]float32, out *[OverviewEntries]byte) bool {
	var q [OverviewEntries]int32
	var top int32
	for i, v := range pk {
		q[i] = peakQuantum(v)
		top = max(top, q[i])
	}
	for i := range out {
		if top > 127 {
			out[i] = byte((q[i]*127 + top/2) / top)
		} else {
			out[i] = byte(q[i])
		}
	}
	return top > 127
}

type ctxTicker struct{ ctx context.Context }

func (c ctxTicker) Context() context.Context { return c.ctx }
func (c ctxTicker) Tick() error              { return c.ctx.Err() }

// ComputeOverviewPeaks decodes path in a single pass and builds
// Engine's 1024-bin 3-band peak overview (3099-byte raw + qCompressed blobs).
// Native PCM fast paths are retained; other containers use the streaming decoder.
func ComputeOverviewPeaks(ctx context.Context, path string, ticker Ticker) (*OverviewPeaks, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ticker == nil {
			ticker = ctxTicker{ctx: ctx}
		}
	}
	helperTicker := ticker
	if helperTicker == nil && ctx != nil {
		helperTicker = ctxTicker{ctx: ctx}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	br, kind, err := openSniffedAudio(f, path, helperTicker)
	if err != nil {
		return nil, err
	}
	head, _ := br.Peek(12)
	switch {
	case len(head) >= 4 && string(head[0:4]) == "fLaC":
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		ov, err := computeFLACPeaksFast(tickReader{f, ticker}, ticker)
		if !errors.Is(err, errFastFLACFallback) {
			return ov, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		return computeFLACPeaksSlow(f, ticker)
	case sniffWAV:
		ov, err := computeWAVPeaks(br, ticker)
		if !errors.Is(err, ErrUnsupportedOverviewFormat) {
			return ov, err
		}
	case sniffOgg:
		// Vorbis preserves the original per-channel peaks. Other Ogg
		// codecs use the general decoder.
		if bytes.HasPrefix(peekOverviewHeader(br), []byte("\x01vorbis")) {
			return computeOggPeaks(br, ticker)
		}
	case sniffMP3Sync:
		canceled := func(err error) bool {
			return helperWasCanceled(err) || (ctx != nil && ctx.Err() != nil)
		}
		if FindAVDecBinary() != "" {
			if avs, err := OpenAVDecFramedStereo(path, 0, helperTicker); err == nil {
				ov, err := consumeStereoPeakStream(ctx, avs)
				if err == nil || canceled(err) {
					return ov, err
				}
			} else if canceled(err) {
				return nil, err
			}
			// Fallback to mono-only EXAD/EXA2 helper when available (e.g. older binary).
			if peakMP3IsMono(f) {
				av, err := OpenAVDecFramed(path, 0, helperTicker)
				if err == nil {
					if av.Meta().Channels == 1 {
						ov, err := consumePeakStream(ctx, av)
						if err == nil || canceled(err) {
							return ov, err
						}
					} else {
						_ = av.Close()
					}
				} else if canceled(err) {
					return nil, err
				}
			}
		}
		// OpenAVDecFramed* opens its own descriptor. Our reader is still
		// at the post-ID3 position and needs no rewind on fallback.
		ov, err := computeMP3Peaks(br, helperTicker)
		if err == nil || canceled(err) {
			return ov, err
		}
	case sniffAIFF:
		// Native decoder is bounded by MaxDecodedSamples. If it cannot
		// open this AIFF variant, try the general streaming decoder.
		if pcm, err := DecodeAIFF(br); err == nil {
			return consumePeakStream(ctx, newMemStream(pcm))
		} else if helperWasCanceled(err) {
			return nil, err
		}
	}
	return computeStreamPeaks(ctx, path, helperTicker)
}

func peakMP3IsMono(f *os.File) bool {
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	info, err := audioheader.ReadMP3(io.NewSectionReader(f, 0, st.Size()), st.Size())
	return err == nil && info.Channels == 1
}

func peekOverviewHeader(br *bufio.Reader) []byte {
	// The first Ogg packet starts after the 27-byte header and segment table.
	head, _ := br.Peek(27 + 255 + 8)
	if len(head) < 27 {
		return nil
	}
	offset := 27 + int(head[26])
	return head[min(offset, len(head)):min(offset+8, len(head))]
}

func computeStreamPeaks(ctx context.Context, path string, ticker Ticker) (*OverviewPeaks, error) {
	s, err := OpenStream(path, ticker)
	if err != nil {
		if errors.Is(err, ErrUnsupportedAudio) {
			return nil, fmt.Errorf("%w: %w", ErrUnsupportedOverviewFormat, err)
		}
		return nil, err
	}
	return consumePeakStream(ctx, s)
}

func consumePeakStream(ctx context.Context, s MonoStream) (*OverviewPeaks, error) {
	defer s.Close()
	meta := s.Meta()
	total := meta.TotalFramesHint
	if meta.Decoder == "avdec" || meta.Decoder == "ffmpeg" {
		// A compressed container duration is advisory (edits, codec
		// padding, VBR). Plot final peaks against decoded length instead.
		total = 0
	}
	bank, err := newPeakFilterBank(meta.SampleRate, 1, 32, total)
	if err != nil {
		return nil, err
	}
	// A mono mix of more channels is not Track Gain's stereo reading. The ffmpeg fallback forces -ac 1 and reports
	// that output count, not the source's, so it never gives a reading.
	bank.loudExact = meta.Channels == 1 && meta.Decoder != "ffmpeg"
	buf := make([]float32, 4096)
	return runPeakConsumeLoop(ctx, bank, meta.Format, func() (int, error) {
		n, err := s.ReadMono(buf)
		if n > 0 {
			bank.feedFloat32Mono(buf[:n])
		}
		return n, err
	})
}

func consumeStereoPeakStream(ctx context.Context, s *AVDecStereoStream) (*OverviewPeaks, error) {
	defer s.Close()
	meta := s.Meta()
	outCh := s.OutChannels()
	bank, err := newPeakFilterBank(meta.SampleRate, outCh, 32, 0)
	if err != nil {
		return nil, err
	}
	// The helper downmixes a source of more than two channels to L/R (meta.Channels is the source's count). Track
	// Gain's own measurement of such a file is no stereo reading (measureAVDecStereo: Stereo=false), so the pass
	// gives none; mono and stereo sources reach the meter as Track Gain's measurement reads them.
	bank.loudExact = meta.Channels >= 1 && meta.Channels <= 2
	left := make([]float32, 4096)
	var right []float32
	if outCh == 2 {
		right = make([]float32, 4096)
	}
	return runPeakConsumeLoop(ctx, bank, meta.Format, func() (int, error) {
		n, err := s.ReadChannels(left, right)
		if n > 0 {
			if right != nil {
				bank.feedFloat32Stereo(left[:n], right[:n])
			} else {
				bank.feedFloat32Mono(left[:n])
			}
		}
		return n, err
	})
}

func runPeakConsumeLoop(ctx context.Context, bank *peakFilterBank, format string, step func() (int, error)) (*OverviewPeaks, error) {
	for {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		n, err := step()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if bank.sampleIdx == 0 && !helperWasCanceled(err) {
				return nil, fmt.Errorf("%w: %w", ErrUnsupportedOverviewFormat, err)
			}
			return nil, err
		}
		if n == 0 {
			return nil, io.ErrNoProgress
		}
	}
	return bank.finish(format)
}

// peakMonoState is a structure of arrays for four NEON lanes. Stage 1
// runs low, mid-first, high, spare. Stage 2 runs only mid-second, since
// low and high finish after stage 1. The assembler uses these row offsets.
type peakMonoState [13][4]float32

func monoPeakScalar(p *[4]float32, s *peakMonoState, samples []float32) {
	lb0, lb1, lb2, la1, la2, lz1, lz2 := s[0][0], s[1][0], s[2][0], s[3][0], s[4][0], s[5][0], s[6][0]
	mb0, mb2, ma1, ma2, mz1, mz2 := s[0][1], s[2][1], s[3][1], s[4][1], s[5][1], s[6][1]
	nb0, nb2, na1, na2, nz1, nz2 := s[7][1], s[8][1], s[9][1], s[10][1], s[11][1], s[12][1]
	hb0, hb1, hb2, ha1, ha2, hz1, hz2 := s[0][2], s[1][2], s[2][2], s[3][2], s[4][2], s[5][2], s[6][2]
	pl, pm, ph := p[0], p[1], p[2]
	for _, x := range samples {
		l := lb0*x + lz1
		lz1 = lb1*x - la1*l + lz2
		lz2 = lb2*x - la2*l
		m := mb0*x + mz1
		mz1 = -ma1*m + mz2
		mz2 = mb2*x - ma2*m
		n := nb0*m + nz1
		nz1 = -na1*n + nz2
		nz2 = nb2*m - na2*n
		h := hb0*x + hz1
		hz1 = hb1*x - ha1*h + hz2
		hz2 = hb2*x - ha2*h
		if l < 0 {
			l = -l
		}
		if n < 0 {
			n = -n
		}
		if h < 0 {
			h = -h
		}
		if l > pl {
			pl = l
		}
		if n > pm {
			pm = n
		}
		if h > ph {
			ph = h
		}
	}
	p[0], p[1], p[2] = pl, pm, ph
	s[5][0], s[6][0], s[5][1], s[6][1] = lz1, lz2, mz1, mz2
	s[11][1], s[12][1], s[5][2], s[6][2] = nz1, nz2, hz1, hz2
}

func useMonoPeakSIMD(rate int) bool {
	return rate <= 48000 && hasMonoPeakSIMD
}

func (b *peakFilterBank) peakSpan() (lo, mid, hi *float32, boundary int64) {
	if b.total > 0 {
		for b.sampleIdx >= b.nextBinStart {
			b.bin++
			if b.bin == OverviewEntries-1 {
				b.nextBinStart = 1 << 62
			} else {
				b.nextBinStart = (int64(b.bin+1)*b.total + OverviewEntries - 1) / OverviewEntries
			}
		}
		return &b.pkL[b.bin], &b.pkM[b.bin], &b.pkH[b.bin], b.nextBinStart
	} else {
		if b.sampleIdx >= b.nextBucketStart {
			b.bucketIdx++
			if b.bucketIdx == overviewFineBuckets {
				half := overviewFineBuckets / 2
				for i := range half {
					b.fineL[i] = max(b.fineL[2*i], b.fineL[2*i+1])
					b.fineM[i] = max(b.fineM[2*i], b.fineM[2*i+1])
					b.fineH[i] = max(b.fineH[2*i], b.fineH[2*i+1])
				}
				clear(b.fineL[half:])
				clear(b.fineM[half:])
				clear(b.fineH[half:])
				b.bucketWidth *= 2
				b.bucketIdx = half
			}
			b.nextBucketStart += b.bucketWidth
		}
		return &b.fineL[b.bucketIdx], &b.fineM[b.bucketIdx], &b.fineH[b.bucketIdx], b.nextBucketStart
	}
}

func makePeakChannel(lp, mid1, mid2, hp *biquad32) (s peakMonoState) {
	for lane, f := range [3]*biquad32{lp, mid1, hp} {
		s[0][lane], s[1][lane], s[2][lane] = f.b0, f.b1, f.b2
		s[3][lane], s[4][lane], s[5][lane], s[6][lane] = f.a1, f.a2, f.z1, f.z2
	}
	s[7][1], s[8][1], s[9][1], s[10][1], s[11][1], s[12][1] = mid2.b0, mid2.b2, mid2.a1, mid2.a2, mid2.z1, mid2.z2
	return s
}

func savePeakChannel(s *peakMonoState, lp, mid1, mid2, hp *biquad32) {
	for lane, f := range [3]*biquad32{lp, mid1, hp} {
		f.z1, f.z2 = s[5][lane], s[6][lane]
	}
	mid2.z1, mid2.z2 = s[11][1], s[12][1]
}

func (b *peakFilterBank) feedFloat32Mono(samples []float32) {
	b.feedPeakChannels(samples, nil)
}

func (b *peakFilterBank) feedFloat32Stereo(left, right []float32) {
	b.feedPeakChannels(left, right)
}

func (b *peakFilterBank) feedPeakChannels(left, right []float32) {
	if len(left) == 0 {
		return
	}
	b.meterBlock(left, right)
	// Each channel keeps independent state. Both kernels accumulate into
	// the same three maxima only after filtering, never by downmixing.
	lstate := makePeakChannel(&b.lpL, &b.bp1L, &b.bp2L, &b.hpL)
	var rstate peakMonoState
	stereo := right != nil
	if stereo {
		rstate = makePeakChannel(&b.lpR, &b.bp1R, &b.bp2R, &b.hpR)
	}
	vector := useMonoPeakSIMD(b.sr)
	for len(left) > 0 {
		lo, mid, hi, boundary := b.peakSpan()
		n := min(int64(len(left)), boundary-b.sampleIdx)
		p := [4]float32{*lo, *mid, *hi}
		if vector {
			monoPeakNEON(&p, &lstate, left[:n])
			if stereo {
				monoPeakNEON(&p, &rstate, right[:n])
			}
		} else {
			monoPeakScalar(&p, &lstate, left[:n])
			if stereo {
				monoPeakScalar(&p, &rstate, right[:n])
			}
		}
		*lo, *mid, *hi = p[0], p[1], p[2]
		b.sampleIdx += n
		left = left[n:]
		if stereo {
			right = right[n:]
		}
	}
	savePeakChannel(&lstate, &b.lpL, &b.bp1L, &b.bp2L, &b.hpL)
	if stereo {
		savePeakChannel(&rstate, &b.lpR, &b.bp1R, &b.bp2R, &b.hpR)
	}
}

func computeFLACPeaksSlow(f *os.File, ticker Ticker) (ov *OverviewPeaks, err error) {
	defer func() {
		if p := recover(); p != nil {
			ov, err = nil, fmt.Errorf("analyzer: flac: malformed stream: %v", p)
		}
	}()
	br := bufio.NewReaderSize(tickReader{f, ticker}, 1<<16)
	if err := audioheader.SkipID3(br); err != nil {
		return nil, err
	}
	st, err := flac.New(br)
	if err != nil {
		return nil, err
	}
	info := st.Info
	if info.BitsPerSample < 8 || info.BitsPerSample > 32 {
		return nil, errors.New("analyzer: flac: invalid sample format")
	}
	bank, err := newPeakFilterBank(int(info.SampleRate), int(info.NChannels), int(info.BitsPerSample), int64(info.NSamples))
	if err != nil {
		return nil, err
	}
	for {
		if ticker != nil {
			if err := ticker.Tick(); err != nil {
				return nil, err
			}
		}
		fr, err := st.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if fr.BitsPerSample == 0 {
			fr.BitsPerSample = info.BitsPerSample
		}
		if fr.SampleRate == 0 {
			fr.SampleRate = info.SampleRate
		}
		if fr.BitsPerSample != info.BitsPerSample || fr.SampleRate != info.SampleRate || fr.Channels.Count() != int(info.NChannels) {
			return nil, errors.New("analyzer: flac: frame format differs from STREAMINFO")
		}
		if err := fr.Parse(); err != nil {
			return nil, err
		}
		n := fr.Subframes[0].NSamples
		if info.NChannels == 1 {
			bank.feedInt32(fr.Subframes[0].Samples[:n], nil)
		} else {
			bank.feedInt32(fr.Subframes[0].Samples[:n], fr.Subframes[1].Samples[:n])
		}
	}
	if info.NSamples != 0 && uint64(bank.sampleIdx) != info.NSamples {
		return nil, fmt.Errorf("analyzer: FLAC decoded %d samples; STREAMINFO declares %d", bank.sampleIdx, info.NSamples)
	}
	return bank.finish("flac")
}

func computeWAVPeaks(r io.Reader, ticker Ticker) (ov *OverviewPeaks, err error) {
	defer func() {
		if p := recover(); p != nil {
			ov, err = nil, fmt.Errorf("analyzer: wav: malformed stream: %v", p)
		}
	}()
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil {
		return nil, err
	}
	var format, channels, bits, sampleRate int
	var haveFmt bool
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return nil, fmt.Errorf("analyzer: wav: missing data chunk: %w", err)
		}
		id := string(hdr[0:4])
		size := int64(binary.LittleEndian.Uint32(hdr[4:8]))
		switch id {
		case "fmt ":
			if size < 16 || size > 65536 {
				return nil, errors.New("analyzer: wav: fmt chunk too short")
			}
			buf := make([]byte, size)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, err
			}
			format = int(binary.LittleEndian.Uint16(buf[0:2]))
			channels = int(binary.LittleEndian.Uint16(buf[2:4]))
			sampleRate = int(binary.LittleEndian.Uint32(buf[4:8]))
			bits = int(binary.LittleEndian.Uint16(buf[14:16]))
			if format == wavFormatExtensible {
				if size < 40 {
					return nil, errors.New("analyzer: wav: extensible fmt too short")
				}
				format = int(binary.LittleEndian.Uint16(buf[24:26]))
			}
			haveFmt = true
			if size%2 == 1 {
				if _, err := io.CopyN(io.Discard, r, 1); err != nil {
					return nil, err
				}
			}
		case "data":
			if !haveFmt {
				return nil, errors.New("analyzer: wav: data before fmt")
			}
			if channels < 1 || channels > 8 || sampleRate < 8000 || sampleRate > 384000 {
				return nil, errors.New("analyzer: wav: invalid fmt")
			}
			if format != wavFormatPCM && format != wavFormatFloat {
				return nil, fmt.Errorf("%w: wav format %#x", ErrUnsupportedOverviewFormat, format)
			}
			bps := bits / 8
			if bps == 0 || bits%8 != 0 {
				return nil, errors.New("analyzer: wav: invalid bit depth")
			}
			frame := bps * channels
			var total int64
			var src io.Reader = r
			if size > 0 && size != 0xFFFFFFFF {
				src = io.LimitReader(r, size)
				total = size / int64(frame)
			}
			bank, err := newPeakFilterBank(sampleRate, channels, bits, total)
			if err != nil {
				return nil, err
			}
			conv := wavSampleReader(format, bits)
			if conv == nil {
				return nil, fmt.Errorf("%w: wav format %#x / %d bit", ErrUnsupportedOverviewFormat, format, bits)
			}
			buf := make([]byte, frame*4096)
			stereo := channels >= 2
			vector := useMonoPeakSIMD(sampleRate)
			var left, right [4096]float32
			for {
				if ticker != nil {
					if err := ticker.Tick(); err != nil {
						return nil, err
					}
				}
				n, rerr := io.ReadFull(src, buf)
				if n%frame != 0 {
					return nil, errors.New("analyzer: truncated WAV frame")
				}
				for off := 0; off < n; off += frame {
					xL := conv(buf[off:])
					var xR float32
					if stereo {
						xR = conv(buf[off+bps:])
					}
					if math.IsNaN(float64(xL)) || math.IsInf(float64(xL), 0) || math.IsNaN(float64(xR)) || math.IsInf(float64(xR), 0) {
						return nil, errors.New("analyzer: wav: non-finite sample")
					}
					if vector {
						left[off/frame], right[off/frame] = xL, xR
					} else {
						bank.pushFloatSample(xL, xR, stereo)
					}
				}
				if vector {
					if stereo {
						bank.feedFloat32Stereo(left[:n/frame], right[:n/frame])
					} else {
						bank.feedFloat32Mono(left[:n/frame])
					}
				}
				if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
					if total > 0 && bank.sampleIdx != total {
						return nil, fmt.Errorf("analyzer: WAV decoded %d samples; data chunk declares %d", bank.sampleIdx, total)
					}
					return bank.finish("wav")
				}
				if rerr != nil {
					return nil, rerr
				}
			}
		default:
			if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
				return nil, err
			}
		}
	}
}

func wavSampleReader(format, bits int) func([]byte) float32 {
	switch {
	case format == wavFormatPCM && bits == 8:
		return func(b []byte) float32 { return (float32(b[0]) - 128) / 128 }
	case format == wavFormatPCM && bits == 16:
		return func(b []byte) float32 { return float32(int16(binary.LittleEndian.Uint16(b))) / 32768 }
	case format == wavFormatPCM && bits == 24:
		return func(b []byte) float32 {
			v := int32(uint32(b[0])<<8|uint32(b[1])<<16|uint32(b[2])<<24) >> 8
			return float32(float64(v) / 8388608)
		}
	case format == wavFormatPCM && bits == 32:
		return func(b []byte) float32 { return float32(float64(int32(binary.LittleEndian.Uint32(b))) / 2147483648) }
	case format == wavFormatFloat && bits == 32:
		return func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }
	case format == wavFormatFloat && bits == 64:
		return func(b []byte) float32 { return float32(math.Float64frombits(binary.LittleEndian.Uint64(b))) }
	default:
		return nil
	}
}

func computeMP3Peaks(br *bufio.Reader, ticker Ticker) (ov *OverviewPeaks, err error) {
	defer func() {
		if p := recover(); p != nil {
			ov, err = nil, fmt.Errorf("analyzer: mp3: malformed stream: %v", p)
		}
	}()
	startTrim := audioheader.PeekMP3StartOffset(br)
	dec, err := mp3.NewDecoder(br)
	if err != nil {
		return nil, fmt.Errorf("analyzer: mp3: %w", err)
	}
	bank, err := newPeakFilterBank(dec.SampleRate(), 2, 16, 0)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 4*4096)
	vector := useMonoPeakSIMD(dec.SampleRate())
	var left, right [4096]float32
	trimmed := 0
	for {
		if ticker != nil {
			if err := ticker.Tick(); err != nil {
				return nil, err
			}
		}
		n, rerr := io.ReadFull(dec, buf)
		n -= n % 4
		count := 0
		for off := 0; off < n; off += 4 {
			if trimmed < startTrim {
				trimmed++
				continue
			}
			l := float32(int16(binary.LittleEndian.Uint16(buf[off:]))) / 32768
			r := float32(int16(binary.LittleEndian.Uint16(buf[off+2:]))) / 32768
			if vector {
				left[count], right[count] = l, r
				count++
			} else {
				bank.pushFloatSample(l, r, true)
			}
		}
		if vector {
			bank.feedFloat32Stereo(left[:count], right[:count])
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			return bank.finish("mp3")
		}
		if rerr != nil {
			return nil, fmt.Errorf("analyzer: mp3: %w", rerr)
		}
	}
}

func computeOggPeaks(r io.Reader, ticker Ticker) (ov *OverviewPeaks, err error) {
	defer func() {
		if recover() != nil {
			ov, err = nil, errors.New("analyzer: ogg: malformed Vorbis stream")
		}
	}()
	dec, err := oggvorbis.NewReader(tickReader{r, ticker})
	if err != nil {
		return nil, fmt.Errorf("analyzer: ogg: %w", err)
	}
	sr, ch := dec.SampleRate(), dec.Channels()
	bank, err := newPeakFilterBank(sr, ch, 16, 0)
	if err != nil {
		return nil, err
	}
	buf := make([]float32, 4096*ch)
	stereo := ch >= 2
	vector := useMonoPeakSIMD(sr)
	var left, right [4096]float32
	for {
		if ticker != nil {
			if err := ticker.Tick(); err != nil {
				return nil, err
			}
		}
		n, rerr := dec.Read(buf)
		if n%ch != 0 {
			return nil, errors.New("analyzer: ogg: truncated frame")
		}
		for i := 0; i+ch <= n; i += ch {
			xL := buf[i]
			var xR float32
			if stereo {
				xR = buf[i+1]
			}
			if math.IsNaN(float64(xL)) || math.IsInf(float64(xL), 0) || math.IsNaN(float64(xR)) || math.IsInf(float64(xR), 0) {
				return nil, errors.New("analyzer: ogg: non-finite sample")
			}
			if !vector {
				bank.pushFloatSample(xL, xR, stereo)
			} else if stereo {
				left[i/ch], right[i/ch] = xL, xR
			}
		}
		if vector {
			if stereo {
				bank.feedFloat32Stereo(left[:n/ch], right[:n/ch])
			} else {
				bank.feedFloat32Mono(buf[:n])
			}
		}
		if rerr == io.EOF {
			if dec.Length() <= 0 {
				return nil, errors.New("analyzer: ogg: missing end of stream")
			}
			return bank.finish("ogg")
		}
		if rerr != nil {
			return nil, fmt.Errorf("analyzer: ogg: %w", rerr)
		}
	}
}
