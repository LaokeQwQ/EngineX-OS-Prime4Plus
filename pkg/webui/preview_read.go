package webui

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// Engine opens the track of a preview on its screen thread, and an MP3 it reads there from the first byte to the last before
// anything is heard. A 10 MB file on a stick that is busy or slow (0.5 s at 20 MB/s, 6 s at 1.5 MB/s) froze the deck for that
// time, and a second tap made meanwhile stopped the preview before its first sound. The preview button (build_packs.py,
// PreviewButton.qml) therefore asks here first: the bytes Engine is about to read are brought into memory by a thread of ours,
// and Engine's own start then finds them there.

const (
	previewHead  = 256 << 10 // what Engine opens every other format with (read calls of 5.4.0: WAV, AIFF, FLAC, M4A, OGG)
	previewPage  = 65307     // an OGG's length is in its last page, which is this long at most
	previewIndex = 4 << 20   // the most of an M4A's index: that of a four-minute track is 42 KB
	previewChunk = 1 << 20
)

// previewParts are the parts of a file Engine reads before a preview is heard: an MP3 whole, of the others the beginning, and of an
// OGG the last page and of an M4A that has it behind the sound its index (the moov box).
func previewParts(f io.ReaderAt, size int64, ext string) [][2]int64 {
	if ext == ".mp3" || size <= previewHead {
		return [][2]int64{{0, size}}
	}
	parts := [][2]int64{{0, previewHead}}
	if ext == ".ogg" {
		return append(parts, [2]int64{max(previewHead, size-previewPage), size})
	}
	if ext != ".m4a" && ext != ".mp4" {
		return parts
	}
	var h [16]byte
	for at, n := int64(0), 0; at+16 <= size && n < 32; n++ {
		if _, err := f.ReadAt(h[:], at); err != nil {
			return parts
		}
		box := int64(binary.BigEndian.Uint32(h[:4]))
		if box == 1 {
			box = int64(binary.BigEndian.Uint64(h[8:]))
		} else if box == 0 {
			box = size - at
		}
		if box < 8 || box > size-at {
			return parts
		}
		if string(h[4:8]) == "moov" {
			if at+box > previewHead {
				parts = append(parts, [2]int64{max(at, previewHead), min(at+box, at+previewIndex)})
			}
			return parts
		}
		at += box
	}
	return parts
}

func previewEjecting(mount string) bool {
	_, err := os.Lstat(prolink.EjectingMark(mount))
	return mount != "" && err == nil
}

var errPreviewEject = errors.New("the drive is being ejected")

// readForPreview reads them into memory. It ends early when ctx does (a newer preview was asked for) and when the DJ ejects the drive:
// an open file keeps it from being unmounted. The mark of an Eject that failed stays; the previews after it are read as ever.
func readForPreview(ctx context.Context, path, mount string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("not a file")
	}
	marked := previewEjecting(mount)
	buf := make([]byte, previewChunk)
	for _, p := range previewParts(f, st.Size(), strings.ToLower(filepath.Ext(path))) {
		for at := p[0]; at < p[1]; {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !marked && previewEjecting(mount) {
				return errPreviewEject
			}
			n, err := f.ReadAt(buf[:min(int64(len(buf)), p[1]-at)], at)
			at += int64(n)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// newestPreview is a request's context until a newer preview is asked for. A button that lets go of its track cuts its request off, but Engine
// 5.4.0's Qt keeps the connection until the answer comes (measured with cut-off polls), so the request never learns of it here. And there
// are six connections for all requests of our screens: a few previews tapped in a row on a slow stick would hold up every other one.
type newestPreview struct {
	context.Context
	newest *atomic.Uint64
	mine   uint64
}

func (p newestPreview) Err() error {
	if p.newest.Load() != p.mine {
		return context.Canceled
	}
	return p.Context.Err()
}

// handlePreviewRead answers when the track's bytes are in memory. Every answer lets the button go on: Engine says itself what is
// wrong with a file that cannot be read.
func (s *Server) handlePreviewRead(w http.ResponseWriter, r *http.Request) {
	if !writeBackFromDeck(r) {
		fail(w, http.StatusForbidden, errors.New("loopback only"))
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	path := filepath.Clean(req.Path)
	if !filepath.IsAbs(path) || !regularAudioFile(path) {
		respond(w, map[string]any{"ok": false})
		return
	}
	wanted := newestPreview{r.Context(), &s.previewNewest, s.previewNewest.Add(1)}
	// The DJ waits for it: not at the idle priority of the background work, which a deck that loads would hold up.
	mount, _, _ := fileOnStick(path, s.onDemandMediaRoot())
	err := resourceguard.New(resourceguard.InteractiveAnalysisConfig()).Run(r.Context(), func(*resourceguard.Throttle) error {
		return readForPreview(wanted, path, mount)
	})
	respond(w, map[string]any{"ok": err == nil, "ejecting": errors.Is(err, errPreviewEject)})
}
