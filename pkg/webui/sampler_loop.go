package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
	sampler "github.com/Cd1s/EngineX-OS/docs/mods/src/sampler-pad-studio"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const (
	samplerMaxDeck        = 4
	samplerMaxPad         = 16
	samplerMinSampleRate  = 8000
	samplerMaxSampleRate  = 192000
	samplerMaxDurationSec = 60
	samplerFreeReserve    = 32 << 20
)

var (
	samplerFreeSpace = freeSpace
	samplerReserve   = int64(samplerFreeReserve)
	samplerChmod     = os.Chmod
)

func chmodSamplerFile(path string, mode os.FileMode) error {
	err := samplerChmod(path, mode)
	if err == nil || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
		return nil
	}
	return err
}

// SamplerRunner executes external audio tools (such as ffmpeg) or test mocks.
type SamplerRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

var defaultSamplerRunner SamplerRunner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}

var (
	samplerRunnerMu sync.RWMutex
	samplerRunner   = defaultSamplerRunner
)

// SetSamplerRunner allows tests or callers to mock command execution.
func SetSamplerRunner(r SamplerRunner) {
	samplerRunnerMu.Lock()
	defer samplerRunnerMu.Unlock()
	if r == nil {
		samplerRunner = defaultSamplerRunner
	} else {
		samplerRunner = r
	}
}

func getSamplerRunner() SamplerRunner {
	samplerRunnerMu.RLock()
	defer samplerRunnerMu.RUnlock()
	return samplerRunner
}

type LoopToPadRequest struct {
	Deck       int    `json:"deck"`
	Pad        int    `json:"pad"`
	TrackPath  string `json:"trackPath"`
	InSample   int64  `json:"inSample"`
	OutSample  int64  `json:"outSample"`
	SampleRate int    `json:"sampleRate"`
}

type LoopToPadResponse struct {
	OK          bool    `json:"ok"`
	Deck        int     `json:"deck"`
	Pad         int     `json:"pad"`
	Path        string  `json:"path"`
	Samples     int64   `json:"samples"`
	SampleRate  int     `json:"sampleRate"`
	DurationSec float64 `json:"durationSec"`
}

// samplerDataDir is where a loop cut from a track on the internal drive is saved. A variable so that
// the tests keep off the machine they run on (TestMain).
var samplerDataDir = "/data/enginex/samples"

func (s *Server) samplesDir() string {
	if s.cfg.StateDir != "" {
		return filepath.Join(s.cfg.StateDir, "samples")
	}
	return filepath.Join(s.uiDir(), "samples")
}

func pathWithinRoot(realPath, root string) bool {
	if root == "" {
		return false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolvedRoot = filepath.Clean(root)
	}
	absRoot, err := filepath.Abs(resolvedRoot)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, realPath)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (s *Server) resolveSamplerTrackPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("trackPath cannot be empty")
	}
	cleanRaw := filepath.Clean(raw)
	mediaBase := filepath.Clean(s.mediaRoot())
	streamBase := filepath.Clean(s.offlineStreamDir())
	if !strings.HasPrefix(cleanRaw, mediaBase+string(filepath.Separator)) && !strings.HasPrefix(cleanRaw, streamBase+string(filepath.Separator)) {
		// Still allow symlinked roots (e.g. /var -> /private/var) after resolving roots below.
		if rm, err := filepath.EvalSymlinks(mediaBase); err == nil {
			mediaBase = filepath.Clean(rm)
		}
		if rs, err := filepath.EvalSymlinks(streamBase); err == nil {
			streamBase = filepath.Clean(rs)
		}
		if !strings.HasPrefix(cleanRaw, mediaBase+string(filepath.Separator)) && !strings.HasPrefix(cleanRaw, streamBase+string(filepath.Separator)) {
			return "", errors.New("track file must be inside media or stream directory")
		}
	}
	realPath, err := filepath.EvalSymlinks(cleanRaw)
	if err != nil {
		return "", errors.New("track file not found")
	}
	realPath, err = filepath.Abs(realPath)
	if err != nil {
		return "", errors.New("track file not found")
	}
	realPath = filepath.Clean(realPath)
	if rm, err := filepath.EvalSymlinks(mediaBase); err == nil {
		mediaBase = filepath.Clean(rm)
	}
	if rs, err := filepath.EvalSymlinks(streamBase); err == nil {
		streamBase = filepath.Clean(rs)
	}
	allowed := strings.HasPrefix(realPath, mediaBase+string(filepath.Separator)) || strings.HasPrefix(realPath, streamBase+string(filepath.Separator))
	if !allowed {
		return "", errors.New("track file must be inside media or stream directory")
	}
	if !regularAudioFile(realPath) {
		return "", errors.New("track file must be a regular audio file")
	}
	return realPath, nil
}

func dirWritableProbe(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".writable-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_, werr := f.WriteString("ok")
	cerr := f.Close()
	_ = os.Remove(name)
	return werr == nil && cerr == nil
}

// determineSampleOutputPath determines where the looped sample WAV should be written.
// 1. If on an external volume under MediaRoot, tries "<Volume>/Samples from loops/Loop_Deck<D>_Pad<P>.wav".
// 2. Otherwise tries "/data/enginex/samples/Loop_Deck<D>_Pad<P>.wav".
// 3. Fallback to state/samples or ui/samples if /data is not writable (e.g. tests/sandbox).
func (s *Server) determineSampleOutputPath(trackPath string, deck, pad int) string {
	filename := fmt.Sprintf("Loop_Deck%d_Pad%d.wav", deck, pad)
	cleanTrack := filepath.Clean(trackPath)

	mediaRoot := filepath.Clean(s.mediaRoot())
	if resolvedMedia, err := filepath.EvalSymlinks(mediaRoot); err == nil {
		mediaRoot = resolvedMedia
	}
	if rel, err := filepath.Rel(mediaRoot, cleanTrack); err == nil && !strings.HasPrefix(rel, "..") && rel != "." {
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) > 0 && parts[0] != "" {
			volRoot := filepath.Join(mediaRoot, parts[0])
			candDir := filepath.Join(volRoot, "Samples from loops")
			if dirWritableProbe(candDir) {
				return filepath.Join(candDir, filename)
			}
		}
	}

	// Candidate 2: standard EngineX samples directory
	enginexDir := samplerDataDir
	if dirWritableProbe(enginexDir) {
		return filepath.Join(enginexDir, filename)
	}

	// Candidate 3: state samples directory
	fallbackDir := s.samplesDir()
	_ = os.MkdirAll(fallbackDir, 0o755)
	return filepath.Join(fallbackDir, filename)
}

// sliceLoop extracts [inSample, outSample) from trackPath and writes PCM WAV to outPath.
// errEmptyLoop means the requested range holds no audio frames.
var (
	errEmptyLoop         = errors.New("loop range contains no audio frames")
	errSamplerLowStorage = errors.New("insufficient free space to save loop sample")
)

func (s *Server) checkSamplerFreeSpace(outDir string, samples int64) error {
	if samplerFreeSpace == nil {
		return nil
	}
	dir := outDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	free, _, readOnly, err := samplerFreeSpace(dir)
	if err != nil {
		return nil
	}
	need := int64(44) + samples*4
	if readOnly || free < samplerReserve+need {
		return errSamplerLowStorage
	}
	return nil
}

func (s *Server) sliceLoop(ctx context.Context, trackPath, outPath string, inSample, outSample int64, sampleRate int) error {
	run := func(runCtx context.Context) error {
		return s.sliceLoopAtomic(runCtx, trackPath, outPath, inSample, outSample, sampleRate)
	}
	if s.jobs != nil && s.jobs.p.Guard != nil {
		return s.jobs.p.Guard.Run(ctx, func(_ *resourceguard.Throttle) error {
			return run(ctx)
		})
	}
	return run(ctx)
}

func (s *Server) sliceLoopAtomic(ctx context.Context, trackPath, outPath string, inSample, outSample int64, sampleRate int) error {
	outDir := filepath.Dir(outPath)
	if err := s.checkSamplerFreeSpace(outDir, outSample-inSample); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(outDir, ".loop-*.wav")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	defer os.Remove(tmpPath)

	commit := func() error {
		if f, err := os.Open(tmpPath); err == nil {
			_ = f.Sync()
			_ = f.Close()
		}
		if err := chmodSamplerFile(tmpPath, 0o644); err != nil {
			return err
		}
		return os.Rename(tmpPath, outPath)
	}

	wav, err := sampler.ReadWAVRange(ctx, trackPath, inSample, outSample, sampleRate)
	if err == nil {
		if err := wav.Write(tmpPath); err != nil {
			return err
		}
		return commit()
	}
	if !errors.Is(err, sampler.ErrNotPCM) {
		return err
	}

	// Fallback to ffmpeg for MP3, FLAC, AIFF, or complex audio
	runner := getSamplerRunner()

	args := []string{
		"-y",
		"-i", trackPath,
		"-af", fmt.Sprintf("aresample=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS", sampleRate, inSample, outSample),
		"-ar", strconv.Itoa(sampleRate),
		"-ac", "2",
		"-c:a", "pcm_s16le",
		tmpPath,
	}

	out, err := runner(ctx, "ffmpeg", args...)
	if err != nil {
		if !errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("sampler ffmpeg fallback failed: %w (output: %s)", err, string(out))
		}
		wav, err := sampler.ReadAudio(ctx, trackPath, inSample, outSample, sampleRate)
		if err != nil {
			return err
		}
		if err := wav.Write(tmpPath); err != nil {
			return err
		}
		return commit()
	}

	wav, err = sampler.ReadWAVRange(ctx, tmpPath, 0, -1, sampleRate)
	if err != nil {
		return err
	}
	if wav.Frames() != outSample-inSample {
		return errEmptyLoop
	}
	return commit()
}

func (s *Server) handleSamplerLoopToPad(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}

	var in LoopToPadRequest
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
		return
	}

	if in.Deck < 1 || in.Deck > samplerMaxDeck {
		fail(w, http.StatusBadRequest, fmt.Errorf("deck must be between 1 and %d", samplerMaxDeck))
		return
	}
	if in.Pad < 1 || in.Pad > samplerMaxPad {
		fail(w, http.StatusBadRequest, fmt.Errorf("pad must be between 1 and %d", samplerMaxPad))
		return
	}
	trackPath, err := s.resolveSamplerTrackPath(in.TrackPath)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if in.InSample < 0 {
		fail(w, http.StatusBadRequest, errors.New("inSample must be >= 0"))
		return
	}
	if in.OutSample <= in.InSample {
		fail(w, http.StatusBadRequest, errors.New("outSample must be greater than inSample"))
		return
	}
	if in.SampleRate <= 0 {
		in.SampleRate = 44100
	}
	if in.SampleRate < samplerMinSampleRate || in.SampleRate > samplerMaxSampleRate {
		fail(w, http.StatusBadRequest, fmt.Errorf("sampleRate must be between %d and %d", samplerMinSampleRate, samplerMaxSampleRate))
		return
	}
	samples := in.OutSample - in.InSample
	maxSamples := int64(in.SampleRate) * samplerMaxDurationSec
	if samples > maxSamples {
		fail(w, http.StatusBadRequest, fmt.Errorf("loop duration must be <= %d seconds", samplerMaxDurationSec))
		return
	}

	outPath := s.determineSampleOutputPath(trackPath, in.Deck, in.Pad)

	if err := s.sliceLoop(r.Context(), trackPath, outPath, in.InSample, in.OutSample, in.SampleRate); err != nil {
		if errors.Is(err, errSamplerLowStorage) {
			fail(w, http.StatusInsufficientStorage, err)
			return
		}
		if errors.Is(err, errEmptyLoop) || modkit.IsBad(err) {
			fail(w, http.StatusBadRequest, err)
			return
		}
		fail(w, http.StatusInternalServerError, err)
		return
	}

	durSec := float64(samples) / float64(in.SampleRate)

	respond(w, LoopToPadResponse{
		OK:          true,
		Deck:        in.Deck,
		Pad:         in.Pad,
		Path:        outPath,
		Samples:     samples,
		SampleRate:  in.SampleRate,
		DurationSec: durSec,
	})
}
