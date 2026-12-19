//go:build unix

package stems

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode"
)

const exs1Magic = "EXS1"

// multiFormatSliceReader decodes bounded PCM16 slices from compressed or
// non-PCM16 audio tracks via enginex-avdec --slice, falling back to ffmpeg
// when enginex-avdec is not present on the host.
type multiFormatSliceReader struct {
	path      string
	stat      os.FileInfo
	avdecBin  string
	ffprobe   string
	ffmpegBin string
	total     int64
	rate      int
	channels  int
}

func resolveAVDecBinary(avdecBin string) string {
	candidates := make([]string, 0, 3)
	if trimmed := strings.TrimSpace(avdecBin); trimmed != "" {
		candidates = append(candidates, trimmed)
	} else {
		if env := strings.TrimSpace(os.Getenv("ENGINEX_AVDEC")); env != "" {
			candidates = append(candidates, env)
		}
		candidates = append(candidates, "/usr/local/lib/enginex/enginex-avdec")
	}
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

// NewMultiFormatSliceOpener opens PCM16 WAV files directly via openLiveWAV
// with zero subprocess overhead, and decodes all other audio formats via
// avdecBin (--probe/--slice) or ffprobe/ffmpeg fallback.
func NewMultiFormatSliceOpener(avdecBin string) func(context.Context, string) (AudioSliceReader, int64, int, int, error) {
	return newMultiFormatSliceOpener(resolveAVDecBinary(avdecBin))
}

func newMultiFormatSliceOpener(resolvedAVDec string) func(context.Context, string) (AudioSliceReader, int64, int, int, error) {
	return func(ctx context.Context, path string) (AudioSliceReader, int64, int, int, error) {
		if err := ctx.Err(); err != nil {
			return nil, 0, 0, 0, err
		}
		if r, total, rate, ch, err := openLiveWAV(ctx, path); err == nil {
			return r, total, rate, ch, nil
		}
		st, err := os.Stat(path)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		if !st.Mode().IsRegular() {
			return nil, 0, 0, 0, errors.New("live audio source must be a regular file")
		}
		if resolvedAVDec != "" {
			total, rate, ch, err := probeWithAVDec(ctx, resolvedAVDec, path)
			if err != nil {
				return nil, 0, 0, 0, err
			}
			outCh := min(ch, 2)
			r := &multiFormatSliceReader{
				path:     path,
				stat:     st,
				avdecBin: resolvedAVDec,
				total:    total,
				rate:     rate,
				channels: outCh,
			}
			return r, total, rate, outCh, nil
		}
		ffprobeBin, err := exec.LookPath("ffprobe")
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("live slice opener requires enginex-avdec or ffprobe: %w", err)
		}
		ffmpegBin, err := exec.LookPath("ffmpeg")
		if err != nil {
			return nil, 0, 0, 0, fmt.Errorf("live slice opener requires enginex-avdec or ffmpeg: %w", err)
		}
		total, rate, ch, err := probeWithFFprobe(ctx, ffprobeBin, path)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		outCh := min(ch, 2)
		r := &multiFormatSliceReader{
			path:      path,
			stat:      st,
			ffprobe:   ffprobeBin,
			ffmpegBin: ffmpegBin,
			total:     total,
			rate:      rate,
			channels:  outCh,
		}
		return r, total, rate, outCh, nil
	}
}

func probeWithAVDec(ctx context.Context, avdecBin, path string) (total int64, rate, ch int, err error) {
	cmd := exec.CommandContext(ctx, avdecBin, "--probe", path)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return 0, 0, 0, fmt.Errorf("avdec --probe failed: %w: %s", err, msg)
		}
		return 0, 0, 0, fmt.Errorf("avdec --probe failed: %w", err)
	}
	for _, line := range strings.Split(out.String(), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "sample_rate":
			rate, _ = strconv.Atoi(v)
		case "channels":
			ch, _ = strconv.Atoi(v)
		case "total_frames":
			total, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if rate < 8000 || rate > 192000 || ch < 1 || total <= 0 {
		return 0, 0, 0, fmt.Errorf("avdec --probe returned invalid geometry rate=%d ch=%d total=%d", rate, ch, total)
	}
	return total, rate, ch, nil
}

func probeWithFFprobe(ctx context.Context, ffprobeBin, path string) (total int64, rate, ch int, err error) {
	cmd := exec.CommandContext(ctx, ffprobeBin,
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=sample_rate,channels,duration:format=duration",
		"-of", "default=noprint_wrappers=1",
		path,
	)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return 0, 0, 0, fmt.Errorf("ffprobe failed: %w: %s", err, msg)
		}
		return 0, 0, 0, fmt.Errorf("ffprobe failed: %w", err)
	}
	var dur float64
	for _, line := range strings.Split(out.String(), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "sample_rate":
			if parsed, perr := strconv.Atoi(v); perr == nil {
				rate = parsed
			}
		case "channels":
			if parsed, perr := strconv.Atoi(v); perr == nil {
				ch = parsed
			}
		case "duration":
			if dur <= 0 {
				if parsed, perr := strconv.ParseFloat(v, 64); perr == nil && !math.IsNaN(parsed) && parsed > 0 {
					dur = parsed
				}
			}
		}
	}
	if rate < 8000 || rate > 192000 || ch < 1 || dur <= 0 {
		return 0, 0, 0, fmt.Errorf("ffprobe returned invalid geometry rate=%d ch=%d dur=%g", rate, ch, dur)
	}
	total = int64(math.Round(dur * float64(rate)))
	if total <= 0 {
		return 0, 0, 0, errors.New("ffprobe computed non-positive frame count")
	}
	return total, rate, ch, nil
}

func (r *multiFormatSliceReader) Close() error { return nil }

func (r *multiFormatSliceReader) ReadSlice(ctx context.Context, start, count int64) ([]int16, int, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, 0, err
	}
	width := int64(2 * r.channels)
	if r.channels < 1 || r.channels > 2 || r.rate < 8000 || r.rate > 192000 ||
		start < 0 || count <= 0 || count > r.total-start || count > liveMaxPayload/width {
		return nil, 0, 0, errors.New("invalid audio slice")
	}
	curStat, err := os.Stat(r.path)
	if err != nil {
		return nil, 0, 0, err
	}
	if !os.SameFile(r.stat, curStat) {
		return nil, 0, 0, errors.New("live audio source changed")
	}
	if r.avdecBin != "" {
		return r.readWithAVDec(ctx, start, count)
	}
	return r.readWithFFmpeg(ctx, start, count)
}

func (r *multiFormatSliceReader) readWithAVDec(ctx context.Context, start, count int64) ([]int16, int, int, error) {
	cmd := exec.CommandContext(ctx, r.avdecBin, "--slice", r.path, strconv.FormatInt(start, 10), strconv.FormatInt(count, 10))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, 0, err
	}
	var errBuf boundedTail
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return nil, 0, 0, err
	}

	var hdr [16]byte
	if _, herr := io.ReadFull(stdout, hdr[:]); herr != nil {
		_ = cmd.Wait()
		return nil, 0, 0, formatSliceError("avdec --slice header", herr, errBuf.String())
	}
	le := binary.LittleEndian
	sr := int(le.Uint32(hdr[4:8]))
	ch := int(le.Uint32(hdr[8:12]))
	written := int64(le.Uint32(hdr[12:16]))
	if string(hdr[:4]) != exs1Magic || sr != r.rate || ch != r.channels || written < 0 || written > count {
		_, _ = io.Copy(io.Discard, stdout)
		_ = cmd.Wait()
		return nil, 0, 0, fmt.Errorf("invalid EXS1 header magic=%q sr=%d ch=%d written=%d", hdr[:4], sr, ch, written)
	}

	width := int64(2 * r.channels)
	raw := make([]byte, written*width)
	if _, rerr := io.ReadFull(stdout, raw); rerr != nil {
		_, _ = io.Copy(io.Discard, stdout)
		_ = cmd.Wait()
		return nil, 0, 0, formatSliceError("avdec --slice payload", rerr, errBuf.String())
	}
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		return nil, 0, 0, formatSliceError("avdec --slice", err, errBuf.String())
	}
	return finalizeSlicePCM(raw, written, start, count, r.total, r.rate, r.channels)
}

func (r *multiFormatSliceReader) readWithFFmpeg(ctx context.Context, start, count int64) ([]int16, int, int, error) {
	args := []string{"-v", "error"}
	var trimFrames int64
	if start <= 2*int64(r.rate) {
		trimFrames = start
		args = append(args, "-i", r.path, "-f", "s16le", "-ac", strconv.Itoa(r.channels),
			"-ar", strconv.Itoa(r.rate), "-frames:a", strconv.FormatInt(start+count, 10), "pipe:1")
	} else {
		startSec := strconv.FormatFloat(float64(start)/float64(r.rate), 'f', 9, 64)
		args = append(args, "-i", r.path, "-ss", startSec, "-f", "s16le", "-ac", strconv.Itoa(r.channels),
			"-ar", strconv.Itoa(r.rate), "-frames:a", strconv.FormatInt(count, 10), "pipe:1")
	}
	cmd := exec.CommandContext(ctx, r.ffmpegBin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, 0, err
	}
	var errBuf boundedTail
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		return nil, 0, 0, err
	}
	width := int64(2 * r.channels)
	if trimFrames > 0 {
		if _, terr := io.CopyN(io.Discard, stdout, trimFrames*width); terr != nil && terr != io.EOF {
			_, _ = io.Copy(io.Discard, stdout)
			_ = cmd.Wait()
			return nil, 0, 0, formatSliceError("ffmpeg preroll trim", terr, errBuf.String())
		}
	}
	raw := make([]byte, count*width)
	n, rerr := io.ReadFull(stdout, raw)
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		return nil, 0, 0, formatSliceError("ffmpeg slice", err, errBuf.String())
	}
	if rerr != nil && rerr != io.EOF && rerr != io.ErrUnexpectedEOF {
		return nil, 0, 0, rerr
	}
	written := int64(n) / width
	return finalizeSlicePCM(raw[:written*width], written, start, count, r.total, r.rate, r.channels)
}

func finalizeSlicePCM(raw []byte, written, start, count, total int64, rate, ch int) ([]int16, int, int, error) {
	if written <= 0 {
		return nil, 0, 0, errors.New("empty decoded audio slice")
	}
	if written < count && start+count < total-int64(rate) {
		return nil, 0, 0, fmt.Errorf("truncated mid-track slice: got %d of %d frames", written, count)
	}
	pcm := make([]int16, count*int64(ch))
	limit := int(min(written, count)) * ch
	for i := 0; i < limit; i++ {
		pcm[i] = int16(binary.LittleEndian.Uint16(raw[i*2:]))
	}
	return pcm, rate, ch, nil
}

func formatSliceError(op string, err error, stderr string) error {
	msg := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != ' ' {
			return ' '
		}
		return r
	}, stderr))
	if msg != "" {
		return fmt.Errorf("%s failed: %w: %s", op, err, msg)
	}
	return fmt.Errorf("%s failed: %w", op, err)
}

type boundedTail struct {
	buf bytes.Buffer
}

func (b *boundedTail) Write(p []byte) (int, error) {
	const limit = 2048
	orig := len(p)
	if len(p) > limit {
		p = p[len(p)-limit:]
	}
	if b.buf.Len()+len(p) > limit {
		cur := b.buf.Bytes()
		drop := b.buf.Len() + len(p) - limit
		if drop >= len(cur) {
			b.buf.Reset()
		} else {
			kept := append([]byte(nil), cur[drop:]...)
			b.buf.Reset()
			b.buf.Write(kept)
		}
	}
	b.buf.Write(p)
	return orig, nil
}

func (b *boundedTail) String() string { return b.buf.String() }
