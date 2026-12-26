package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
)

// Serialize this service's CPU-heavy Link cover decodes across all decks.
// Native Qt's reader and offline library maintenance are separate processes.
type coverTurn chan struct{}

var rekordboxCovers = make(coverTurn, 1)
var networkCovers = make(coverTurn, 4)

// One large picture is decoded at a time, whoever asks: it takes a thread and up to 10 MB. Not rekordboxCovers, which is held
// while a computer answers; who has that one may wait for this one, never the other way round.
var coverDecodes = make(coverTurn, 1)
var coverCPU = runCoverCPU

func (t coverTurn) take(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case t <- struct{}{}:
		if ctx.Err() != nil {
			t.release()
			return false
		}
		return true
	}
}

func (t coverTurn) release() { <-t }

func coverPixelBudget(w, h int) bool {
	// Division is deliberate: int can be 32-bit on deck. Also refuse
	// extreme row widths/heights, independently of the total pixel budget.
	return w > 0 && h > 0 && w <= 4096 && h <= 4096 && w <= rbxArtPixels/h
}

type coverReader struct {
	ctx context.Context
	r   *bytes.Reader
}

func (r coverReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	// Check cancellation between compressed chunks.
	return r.r.Read(p[:min(len(p), 16<<10)])
}

type coverWriter struct {
	ctx context.Context
	b   bytes.Buffer
}

func (w *coverWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) > maxArtBytes-w.b.Len() {
		return 0, errors.New("cover exceeds staging byte budget")
	}
	return w.b.Write(p)
}

func decodeLinkCover(ctx context.Context, data []byte) []byte {
	if ctx.Err() != nil || len(data) == 0 || len(data) > maxArtBytes {
		return nil
	}
	newReader := func() io.Reader { return coverReader{ctx, bytes.NewReader(data)} }
	cfg, format, err := image.DecodeConfig(newReader())
	if err != nil || !coverPixelBudget(cfg.Width, cfg.Height) || (format != "jpeg" && format != "png") {
		return nil
	}
	var out []byte
	decode := func() {
		if ctx.Err() != nil {
			return
		}
		img, _, err := image.Decode(newReader())
		if err != nil || ctx.Err() != nil {
			return
		}
		if format == "jpeg" {
			out = data
			return
		}
		w := coverWriter{ctx: ctx}
		if jpeg.Encode(&w, img, &jpeg.Options{Quality: 90}) == nil {
			out = w.b.Bytes()
		}
	}
	// Keep ordinary small list thumbnails on the caller: starting a new OS
	// thread for a 120x120 cover costs more than the isolation is worth.
	if cfg.Width <= 128 && cfg.Height <= 128 && len(data) <= 24<<10 {
		decode()
	} else {
		if !coverDecodes.take(ctx) {
			return nil
		}
		defer coverDecodes.release()
		coverCPU(decode)
	}
	if ctx.Err() != nil {
		return nil
	}
	return out
}

// Provider/NAS thumbnails are opaque passthrough, not decoded by Go. Never
// allocate a pixel surface here. Bound recognized common raster headers (even
// if the rest of a PNG is truncated); retain other native Qt formats rather
// than inventing support for them in a second image parser.
func networkCoverOversized(b []byte) bool {
	const maxNetworkCoverPixels = 4096 * 4096
	check := func(w, h uint64) bool { return w == 0 || h == 0 || w > 8192 || h > 8192 || w > maxNetworkCoverPixels/h }
	if len(b) >= 24 && string(b[:8]) == "\x89PNG\r\n\x1a\n" && string(b[12:16]) == "IHDR" {
		return check(uint64(binary.BigEndian.Uint32(b[16:20])), uint64(binary.BigEndian.Uint32(b[20:24])))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	return err == nil && check(uint64(cfg.Width), uint64(cfg.Height))
}
