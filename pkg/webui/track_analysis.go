package webui

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// NativeTrackAnalysis is one track analyzed with the selected analyzer (BeatGridX or Engine mode,
// see Jobs.beatGridXSelected), as the blobs Engine itself stores for a track. The blobs are the
// raw (not qCompress'ed) trackData (68 bytes), beatData and overviewWaveFormData of Engine's
// PerformanceData row, plus the scalar columns of the Track row. The key, the RGB/overview
// waveform and the band peaks always come from pkg/analyzer; only the grid and BPM depend on the
// analyzer, so the deck's display keeps Engine's official look.
type NativeTrackAnalysis struct {
	Analyzer     string // "beatgridx" or "engine": the analyzer that was asked for
	BPM          float64
	FirstBeat    float64 // seconds
	KeyID        int     // Engine's key id (Track.key)
	Duration     float64 // seconds
	SampleRate   int
	TotalSamples int64
	TrackData    []byte
	BeatData     []byte
	Overview     []byte // overviewWaveFormData
}

// AnalyzeTrackNative analyzes the one file at path in a single decode pass. It never touches an
// Engine database: the caller decides whether the row may be written, so a track that already
// has an analysis is never analyzed here. t is the resourceguard throttle (nil for none).
func (j *Jobs) AnalyzeTrackNative(path string, t *resourceguard.Throttle) (*NativeTrackAnalysis, error) {
	return j.analyzeTrackNative(path, t, j.beatGridXSelected())
}

// AnalyzeTrackNativeProgress is the streaming form used by EXPF v1.1 clients.
// onOverview is called from the decoder goroutine with contiguous native
// overview blocks; it must return promptly and should treat the bytes as
// immutable after returning.
func (j *Jobs) AnalyzeTrackNativeProgress(path string, t *resourceguard.Throttle, onOverview func([]byte) error) (*NativeTrackAnalysis, error) {
	meta, res, err := j.analyzeLocalFileProgress(path, t, onOverview)
	if err != nil {
		return nil, err
	}
	if err := checkNativeResult(res); err != nil {
		return nil, err
	}
	track, overview, beats := analyzer.PerformanceBlobsRaw(res)
	rate := res.SampleRate
	if rate == 0 {
		rate = meta.SampleRate
	}
	return &NativeTrackAnalysis{
		Analyzer: analyzerName(true), BPM: res.BPM, FirstBeat: res.FirstBeat, KeyID: int(res.Key.EngineID),
		Duration: res.Duration, SampleRate: rate, TotalSamples: res.TotalSamples,
		TrackData: track, BeatData: beats, Overview: overview,
	}, nil
}

func (j *Jobs) analyzeTrackNative(path string, t *resourceguard.Throttle, useBGX bool) (*NativeTrackAnalysis, error) {
	meta, res, err := j.analyzeTrackFile(path, t, useBGX)
	if err != nil {
		return nil, err
	}
	if err := checkNativeResult(res); err != nil {
		return nil, err
	}
	track, overview, beats := analyzer.PerformanceBlobsRaw(res)
	rate := res.SampleRate
	if rate == 0 {
		rate = meta.SampleRate
	}
	return &NativeTrackAnalysis{
		Analyzer: analyzerName(useBGX), BPM: res.BPM, FirstBeat: res.FirstBeat, KeyID: int(res.Key.EngineID),
		Duration: res.Duration, SampleRate: rate, TotalSamples: res.TotalSamples,
		TrackData: track, BeatData: beats, Overview: overview,
	}, nil
}

const (
	expfVersion  = 1
	expfMaxBytes = 16 << 20
)

// EncodeEXPF is the single-track reply body of the analyzer socket (see
// docs/design/analyzer-choice/INTERFACE.md of the hook lane): "EXPF", uint32 version 1, float64 BPM, then
// trackData, beatData and overviewWaveFormData, each as a uint32 length and the raw bytes. All
// integers and the BPM are little-endian.
func (a *NativeTrackAnalysis) EncodeEXPF() ([]byte, error) {
	if a == nil || math.IsNaN(a.BPM) || math.IsInf(a.BPM, 0) || a.BPM <= 0 || a.BPM >= 1000 {
		return nil, errors.New("expf: BPM is not finite or out of range")
	}
	parts := [][]byte{a.TrackData, a.BeatData, a.Overview}
	size := 16
	for _, p := range parts {
		if len(p) == 0 {
			return nil, errors.New("expf: empty blob")
		}
		size += 4 + len(p)
	}
	if size > expfMaxBytes {
		return nil, errors.New("expf: reply too large")
	}
	out := make([]byte, 0, size)
	out = append(out, 'E', 'X', 'P', 'F')
	out = binary.LittleEndian.AppendUint32(out, expfVersion)
	out = binary.LittleEndian.AppendUint64(out, math.Float64bits(a.BPM))
	for _, p := range parts {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(p)))
		out = append(out, p...)
	}
	return out, nil
}

// checkNativeResult applies the same bounds Library.Import enforces before it writes a row.
func checkNativeResult(r *analyzer.Result) error {
	if r == nil {
		return errors.New("analysis returned no result")
	}
	if r.SampleRate < 8000 || r.SampleRate > 384000 || r.TotalSamples <= 0 ||
		r.Duration <= 0 || math.IsNaN(r.Duration) || math.IsInf(r.Duration, 0) ||
		r.BPM <= 0 || math.IsNaN(r.BPM) || math.IsInf(r.BPM, 0) ||
		r.OverviewSamplesPerEntry <= 0 || math.IsNaN(r.OverviewSamplesPerEntry) || math.IsInf(r.OverviewSamplesPerEntry, 0) ||
		len(r.Overview) != analyzer.OverviewEntries || len(r.Beatgrid) < 2 {
		return fmt.Errorf("incomplete analysis")
	}
	return nil
}
