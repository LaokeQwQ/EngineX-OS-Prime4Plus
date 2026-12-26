package analyzer

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
)

var ErrBatchChanged = errors.New("library: track changed during analysis")
var ErrBatchProtected = errors.New("library: track now has an analysis or protected grid")

// BatchResult is a restartable short commit, not an audio cache. Only the
// compressed performance blobs and scalar metadata need to survive a restart.
type BatchResult struct {
	UUID, Path, Fingerprint string
	RowID, Size, Modified   int64
	Result                  Result
	Track, Overview, Beats  []byte
}

func (p *PreparedAnalysis) sameSource() bool {
	st, err := os.Stat(p.path)
	return err == nil && p.source != nil && os.SameFile(st, p.source) &&
		st.Size() == p.fileBytes && st.ModTime().Equal(p.source.ModTime())
}

func (l *Library) BatchResult(p *PreparedAnalysis) (*BatchResult, error) {
	if p == nil || p.result == nil {
		return nil, ErrBatchProtected
	}
	if p.root != l.root || !p.sameSource() {
		return nil, ErrBatchChanged
	}
	fp, err := OverviewFileFingerprint(p.path)
	if err != nil {
		return nil, err
	}
	r := *p.result
	r.Waveform, r.Beatgrid, r.Overview = nil, nil, nil
	return &BatchResult{UUID: l.uuid, Path: p.path, Fingerprint: fp, RowID: p.rowID, Size: p.fileBytes,
		Modified: p.source.ModTime().UnixNano(), Result: r, Track: p.track, Overview: p.overview, Beats: p.beats}, nil
}

// RestoreBatch repeats eligibility even for a cache hit on load. An untracked
// folder file (b.RowID == 0) keeps its staged analysis if Engine has since added
// a fresh unanalyzed Track row on deck load, while a replaced row fails.
func (l *Library) RestoreBatch(ctx context.Context, b *BatchResult, path string) (*PreparedAnalysis, error) {
	if b.UUID != l.uuid || b.Path != path || b.Result.Duration <= 0 {
		return nil, ErrBatchChanged
	}
	p, root, enginePath, st, err := l.resolveExistingPath(path)
	if err != nil {
		return nil, err
	}
	if p != path || st.Size() != b.Size || st.ModTime().UnixNano() != b.Modified {
		return nil, ErrBatchChanged
	}
	row, err := l.lookupExistingTrack(ctx, root, enginePath)
	if err != nil {
		return nil, err
	}
	if row.protected {
		return nil, ErrBatchProtected
	}
	if b.RowID != 0 && row.id != b.RowID {
		return nil, ErrBatchChanged
	}
	fp, err := OverviewFileFingerprint(path)
	if err != nil {
		return nil, err
	}
	if fp != b.Fingerprint {
		return nil, ErrBatchChanged
	}
	return &PreparedAnalysis{source: st, rowID: row.id, path: p, root: root, enginePath: enginePath, fileName: filepath.Base(p),
		fileBytes: st.Size(), bitrate: int(math.Round(float64(st.Size()) * 8 / b.Result.Duration / 1000)),
		fileType: strings.TrimPrefix(strings.ToLower(filepath.Ext(p)), "."), result: &b.Result,
		track: b.Track, overview: b.Overview, beats: b.Beats}, nil
}
