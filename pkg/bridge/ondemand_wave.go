package bridge

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// waveEntryRate is how many entries a second rekordbox's detail waveforms (PWV5, PWV7) hold.
const waveEntryRate = 150

// OnDemandWave is rekordbox's own detail waveform of one track, read from its .2EX (PWV7) or .EXT (PWV5) when a deck
// loads it. Engine's large waveform is filled with it at once, instead of growing as the audio is analysed again.
type OnDemandWave struct {
	Bands      []byte     // low, mid, high of each entry; each band's highest entry is 255
	Peaks      [3]float64 // how loud each band's highest entry is, on Engine's scale
	SampleRate int        // of the audio, as Engine decodes it
	Offset     int        // rekordbox's position minus Engine's, in samples (see RekordboxOffset)
	ReadMS     float64    // what reading took, for the log
}

// Encode is the reply the UI hook takes: "RBXW1", then little-endian the entry count (u32), the entries a second and
// the sample rate (f64), the position of entry 0 in Engine's samples (f64), each band's peak (3 f64), and the entries.
func (w *OnDemandWave) Encode() []byte {
	b := make([]byte, 0, 57+len(w.Bands))
	b = append(b, "RBXW1"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(w.Bands)/3))
	for _, v := range []float64{waveEntryRate, float64(w.SampleRate), -float64(w.Offset), w.Peaks[0], w.Peaks[1], w.Peaks[2]} {
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
	}
	return append(b, w.Bands...)
}

// scaleBands stretches each band to its own highest entry, and returns what that was.
func scaleBands(bands []byte) (top [3]byte) {
	for i, v := range bands {
		top[i%3] = max(top[i%3], v)
	}
	for i, v := range bands {
		if t := int(top[i%3]); t > 0 {
			bands[i] = byte((int(v)*255 + t/2) / t)
		}
	}
	return top
}

// Wave reads the detail waveform of one track. The track is found, and its files are opened, exactly as Build does it;
// nothing is written. ErrOnDemandDegraded: rekordbox wrote no detail waveform for the track.
func (b *OnDemandBuilder) Wave(ctx context.Context, req OnDemandRequest) (*OnDemandWave, error) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, onDemandBuildTimeout)
	defer cancel()
	mount := filepath.Clean(strings.TrimSpace(req.Mount))
	if mount == "." || !filepath.IsAbs(mount) {
		return nil, ErrOnDemandNotFound
	}
	if bridgeDisabled(mount) || isVolumeEjecting(mount) {
		return nil, ErrOnDemandUnavailable
	}
	rel, err := cleanEnginePath(req.EnginePath)
	if err != nil {
		return nil, ErrOnDemandNotFound
	}
	release, err := b.acquireWaveSlots(ctx, mount)
	if err != nil {
		return nil, err
	}
	defer release()
	if hook := loadOnDemandBuildHook(); hook != nil {
		if herr := hook(ctx, "wave", mount); herr != nil {
			return nil, herr
		}
	}
	root, pinned, err := openPinnedRoot(b.cfg.MediaRoot, mount, b.cfg.RequireMountpoint)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	req.EnginePath, req.FromExport = rel, true // whoever made the row, the file's waveform is the same
	tr, res, err := b.findTrack(ctx, pinned, root, req)
	if err != nil {
		return nil, err
	}
	choices := anlzChoices(tr, "")
	if len(choices[1])+len(choices[2]) == 0 {
		exp, found, ferr := b.findPDBTrackRooted(ctx, pinned, root, res, tr)
		if ferr != nil {
			return nil, ferr
		}
		if found {
			choices = anlzChoices(tr, exp.AnalysisPath)
		}
	}
	// PWV7 (rekordbox 6 and later) has each band's own height; PWV5 one height and a colour.
	var detail *enginedb.DisplayWave
	var from string
	for _, part := range []struct {
		choices []string
		tag     string
	}{{choices[2], "PWV7"}, {choices[1], "PWV5"}} {
		if detail, err = b.waveSection(ctx, root, res, mount, part.choices, part.tag); err != nil {
			return nil, err
		}
		if detail != nil {
			from = part.tag
			break
		}
	}
	if detail == nil {
		return nil, fmt.Errorf("%w: no detail waveform for %s", ErrOnDemandDegraded, tr.Key)
	}
	audioRel := tr.Rel
	if audioRel == "" {
		audioRel = rel
	}
	f, err := openRootRegular(ctx, root, res, audioRel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: audio missing: %v", ErrOnDemandDegraded, err)
		}
		return nil, err
	}
	audio, err := compat.AudioHeaderFile(f, audioRel)
	f.Close()
	if err != nil || audio.SampleRate <= 0 {
		return nil, fmt.Errorf("%w: audio header: %v", ErrOnDemandDegraded, err)
	}
	if err := verifyMountPinned(pinned); err != nil {
		return nil, err
	}
	rate := audio.SampleRate
	if audio.Format == "aac" && rate <= 24000 && tr.SampleRate > rate {
		rate = tr.SampleRate // implicit SBR: the header names the core's rate, the export the decoder's
	}
	peaks := enginedb.BandPeaks(from, scaleBands(detail.Bands))
	return &OnDemandWave{Bands: detail.Bands, Peaks: peaks, SampleRate: rate, Offset: offsetengine.RekordboxOffset(audio),
		ReadMS: float64(time.Since(started).Microseconds()) / 1000}, nil
}

// waveSection reads one waveform section of an analysis file, and nothing else of it. nil: the file or section is not
// there, or is damaged: the other file is tried.
func (b *OnDemandBuilder) waveSection(ctx context.Context, root *os.Root, res *compat.Resolver, mount string, choices []string, tag string) (*enginedb.DisplayWave, error) {
	f, err := openANLZ(ctx, root, res, choices)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	if st, serr := f.Stat(); serr != nil || st.Size() > onDemandMaxANLZBytes {
		return nil, serr
	}
	a, _, err := rekordbox.ReadAnalysisFilePaced(f, func(t string) bool { return t != tag }, 64<<10, func(int, time.Duration) error {
		if isVolumeEjecting(mount) {
			return ErrOnDemandUnavailable
		}
		return ctx.Err()
	})
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		if errors.Is(err, ErrOnDemandUnavailable) {
			return nil, err
		}
		return nil, nil
	}
	return enginedb.DisplayWaveFromRekordbox(a, 0), nil
}
