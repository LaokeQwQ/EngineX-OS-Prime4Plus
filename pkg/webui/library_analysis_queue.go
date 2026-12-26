package webui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// Batch jobs and replay take the same semaphore. Only those writers touch
// the index; first-load readers open one atomic snapshot without waiting.
const (
	batchMaxRecords = 2048
	batchMaxBytes   = 32 << 10
)

type batchQueue struct {
	mu     sync.Mutex
	keys   []string
	cursor int
	roots  map[string]string
}
type batchRecord struct {
	Root    string
	BGX     bool
	Changed int64
	Audio   *analyzer.BatchResult
}

// Catch in-place edits even if the length, timestamps visible to the DJ
// and both ends of a long file were preserved.
func (r *batchRecord) restore(ctx context.Context, lib *analyzer.Library, path string) (*analyzer.PreparedAnalysis, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if r.Changed != stemsFileCTime(st) {
		return nil, analyzer.ErrBatchChanged
	}
	return lib.RestoreBatch(ctx, r.Audio, path)
}

var errBatchCorrupt = errors.New("invalid pending analysis")

func batchKey(path string) string  { return fmt.Sprintf("%x.batch", sha256.Sum256([]byte(path))) }
func (s *Server) batchDir() string { return filepath.Join(s.cfg.StateDir, "batch-analysis-v2") }

// batchDirOld holds what earlier versions left to be saved, grids of our own analyzer among them (the player's
// Analyze Playlist made them even with Engine selected). None of it is taken up again.
const batchDirOld = "batch-analysis-v1"

func (s *Server) indexBatchLocked() error {
	q := &s.libraryAnalysis.queue
	if q.roots != nil {
		return nil
	}
	if s.cfg.StateDir == "" {
		return errors.New("no state directory for pending analysis")
	}
	entries, err := os.ReadDir(s.batchDir())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	q.roots = make(map[string]string)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".preparing-") {
			_ = os.Remove(filepath.Join(s.batchDir(), name))
			continue
		}
		if len(name) == 64+len(".batch") && strings.HasSuffix(name, ".batch") && e.Type().IsRegular() {
			q.keys = append(q.keys, name)
			q.roots[name] = ""
		}
	}
	return nil
}

func (s *Server) readBatch(key string) (*batchRecord, error) {
	f, err := os.Open(filepath.Join(s.batchDir(), key))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, batchMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) <= sha256.Size || len(b) > batchMaxBytes {
		return nil, errBatchCorrupt
	}
	data := b[sha256.Size:]
	sum := sha256.Sum256(data)
	var rec batchRecord
	if !bytes.Equal(sum[:], b[:sha256.Size]) || json.Unmarshal(data, &rec) != nil || rec.Audio == nil ||
		batchKey(rec.Audio.Path) != key || !filepath.IsAbs(rec.Root) || !pathWithin(rec.Root, rec.Audio.Path) {
		return nil, errBatchCorrupt
	}
	return &rec, nil
}

func (s *Server) saveBatch(key string, rec batchRecord) error {
	q := &s.libraryAnalysis.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := s.indexBatchLocked(); err != nil {
		return err
	}
	if _, exists := q.roots[key]; exists {
		return errors.New("track already has a pending analysis")
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if len(q.keys) >= batchMaxRecords || len(b)+sha256.Size > batchMaxBytes || lowSpace(s.cfg.StateDir) {
		return errors.New("pending analysis storage full")
	}
	dir := s.batchDir()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	sum := sha256.Sum256(b)
	if err = writeAtomicTemp(dir, ".preparing-", filepath.Join(dir, key), append(sum[:], b...), 0600); err != nil {
		return err
	}
	q.keys = append(q.keys, key)
	q.roots[key] = rec.Root
	return d.Sync()
}

func (s *Server) markPending(j *libraryAnalyzeJob, key string) {
	s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) {
		st.Completed++
		if j.pending == nil {
			j.pending = make(map[string]bool)
		}
		if j.pending[key] {
			st.Skipped++
			return
		}
		j.pending[key] = true
		st.Pending++
	})
}

func (s *Server) stageBatch(j *libraryAnalyzeJob, lib *analyzer.Library, p *analyzer.PreparedAnalysis, path string, bgx bool) {
	b, err := lib.BatchResult(p)
	if err == nil {
		key := batchKey(path)
		var st os.FileInfo
		st, err = os.Stat(path)
		if err == nil {
			err = s.saveBatch(key, batchRecord{Root: lib.Root(), BGX: bgx, Changed: stemsFileCTime(st), Audio: b})
		}
		if err == nil {
			s.markPending(j, key)
			return
		}
	}
	if errors.Is(err, analyzer.ErrBatchProtected) {
		s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.Skipped++ })
		return
	}
	s.recordLibraryAnalysisError(j, path, err)
	s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.Completed++ })
}

func (s *Server) dropBatchKeyLocked(key string) {
	q := &s.libraryAnalysis.queue
	_ = os.Remove(filepath.Join(s.batchDir(), key))
	delete(q.roots, key)
	for i, k := range q.keys {
		if k != key {
			continue
		}
		q.keys = append(q.keys[:i], q.keys[i+1:]...)
		if q.cursor > i {
			q.cursor--
		}
		if len(q.keys) == 0 {
			q.cursor = 0
		} else {
			q.cursor %= len(q.keys)
		}
		break
	}
}

func (s *Server) dropBatchKey(key string) {
	q := &s.libraryAnalysis.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.indexBatchLocked() != nil {
		_ = os.Remove(filepath.Join(s.batchDir(), key))
		return
	}
	s.dropBatchKeyLocked(key)
}

// Repeated Analyze presses share one pending commit, even after a restart.
// Changing the analyzer setting must not silently replace a previous job.
func (s *Server) reuseBatch(j *libraryAnalyzeJob, lib *analyzer.Library, path string, bgx bool, id int64) bool {
	q := &s.libraryAnalysis.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.indexBatchLocked() != nil {
		return false
	}
	key := batchKey(path)
	if _, ok := q.roots[key]; !ok {
		return false
	}
	rec, err := s.readBatch(key)
	if os.IsNotExist(err) || errors.Is(err, errBatchCorrupt) {
		s.dropBatchKeyLocked(key)
		return false
	}
	if err == nil {
		if rec.BGX != bgx || (id != 0 && rec.Audio.RowID != 0 && id != rec.Audio.RowID) {
			err = errors.New("different analysis already pending for this track")
		} else {
			_, err = rec.restore(s.libraryAnalysis.ctx, lib, path)
			if errors.Is(err, analyzer.ErrBatchProtected) {
				s.dropBatchKeyLocked(key)
				s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.Completed++; st.Skipped++ })
				return true
			}
			if errors.Is(err, analyzer.ErrBatchChanged) {
				s.dropBatchKeyLocked(key)
				return false
			}
		}
	}
	if err != nil {
		s.recordLibraryAnalysisError(j, path, err)
		s.libraryAnalysis.update(j, func(st *libraryAnalyzeStatus) { st.Completed++ })
	} else {
		s.markPending(j, key)
	}
	return true
}

func (s *Server) startBatchReplay() {
	m := s.libraryAnalysis
	if m == nil || s.cfg.StateDir == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.replayStarted {
		return
	}
	m.replayStarted = true
	if err := os.RemoveAll(filepath.Join(s.cfg.StateDir, batchDirOld)); err != nil {
		log.Printf("stream-sync: old pending analyses: %v", err)
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		for waitLibraryAnalysis(m.ctx, 2*time.Second) == nil {
			select {
			case m.sem <- struct{}{}:
				s.replayBatch()
				<-m.sem
			default:
			}
		}
	}()
}

// Bound work per tick. A held or absent volume costs one probe, not one
// probe per track; rotate so it cannot starve other mounted volumes.
func (s *Server) replayBatch() {
	m := s.libraryAnalysis
	q := &m.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.indexBatchLocked() != nil || len(q.keys) == 0 || s.batchLoading() {
		return
	}
	blocked := make(map[string]bool)
	for n := min(16, len(q.keys)); n > 0 && m.ctx.Err() == nil && !s.batchLoading(); n-- {
		q.cursor %= len(q.keys)
		key := q.keys[q.cursor]
		root := q.roots[key]
		if blocked[root] {
			q.cursor++
			continue
		}
		rec, err := s.readBatch(key)
		if err != nil && !errors.Is(err, errBatchCorrupt) && !os.IsNotExist(err) {
			q.cursor++
			continue
		}
		path := ""
		saved := false
		// Engine was selected since: the player analyzes the track itself.
		drop := err == nil && libraryJobNeedsBeatGridX && !(s.jobs != nil && s.jobs.beatGridXSelected())
		if err == nil && !drop {
			path, root = rec.Audio.Path, rec.Root
			q.roots[key] = root
			if blocked[root] || s.batchPlaying(path) {
				q.cursor++
				continue
			}
			if _, statErr := os.Stat(filepath.Join(root, "Engine Library", "Database2", "m.db")); statErr != nil || enginedb.LibraryInUse(root) {
				blocked[root] = true
				q.cursor++
				continue
			}
			saved, err = s.applyBatch(rec)
			if errors.Is(err, analyzer.ErrBatchProtected) {
				err = nil
			}
			if err != nil && !errors.Is(err, analyzer.ErrBatchChanged) {
				blocked[root] = errors.Is(err, enginedb.ErrLibraryInUse) || errors.Is(err, enginedb.ErrLibraryBusy)
				q.cursor++
				continue
			}
		}
		if e := os.Remove(filepath.Join(s.batchDir(), key)); e != nil && !os.IsNotExist(e) {
			q.cursor++
			continue
		}
		delete(q.roots, key)
		q.keys = append(q.keys[:q.cursor], q.keys[q.cursor+1:]...)
		m.mu.Lock()
		for _, j := range m.jobs {
			m.update(j, func(st *libraryAnalyzeStatus) {
				if !j.pending[key] {
					return
				}
				delete(j.pending, key)
				st.Pending--
				if err != nil {
					st.State = "done-with-errors"
					if len(st.Errors) < 32 {
						st.Errors = append(st.Errors, err.Error())
						st.ErrorItems = append(st.ErrorItems, libraryAnalyzeError{Path: path, Message: err.Error()})
					}
				} else if saved {
					st.Analyzed++
				} else {
					st.Skipped++
				}
			})
		}
		m.mu.Unlock()
	}
}

func (s *Server) applyBatch(rec *batchRecord) (bool, error) {
	ctx := s.libraryAnalysis.ctx
	a, closeLib, err := s.jobsLibraryAnalyzer(rec.Audio.Path)
	if os.IsNotExist(err) {
		return false, analyzer.ErrBatchChanged
	}
	if err != nil {
		return false, err
	}
	defer closeLib()
	lib, ok := a.(*analyzer.Library)
	if !ok || lib.Root() != rec.Root {
		return false, analyzer.ErrBatchChanged
	}
	p, err := rec.restore(ctx, lib, rec.Audio.Path)
	if err != nil {
		return false, err
	}
	if s.batchLoading() || s.batchPlaying(rec.Audio.Path) {
		return false, enginedb.ErrLibraryBusy
	}
	_, res, skip, err := lib.CommitExisting(ctx, p, analyzer.Options{})
	return !skip && res != nil, err
}

// Called after the normal engine-load row guard. The player may use the
// prepared blobs immediately. Its own save wins over the later replay.
func (s *Server) pendingBatchAnalysis(ctx context.Context, path string, useBGX bool) *NativeTrackAnalysis {
	if s.cfg.StateDir == "" || ctx.Err() != nil {
		return nil
	}
	rec, err := s.readBatch(batchKey(path))
	if err != nil || rec.BGX != useBGX {
		return nil
	}
	a, closeLib, err := s.jobsLibraryAnalyzer(path)
	if err != nil {
		return nil
	}
	defer closeLib()
	lib, ok := a.(*analyzer.Library)
	if !ok || lib.Root() != rec.Root {
		return nil
	}
	b := rec.Audio
	if _, err = rec.restore(ctx, lib, path); err != nil {
		return nil
	}
	r := b.Result
	out := &NativeTrackAnalysis{Analyzer: analyzerName(useBGX), BPM: r.BPM, FirstBeat: r.FirstBeat, KeyID: int(r.Key.EngineID),
		Duration: r.Duration, SampleRate: r.SampleRate, TotalSamples: r.TotalSamples}
	for target, blob := range map[*[]byte][]byte{&out.TrackData: b.Track, &out.BeatData: b.Beats, &out.Overview: b.Overview} {
		*target, err = enginedb.QUncompress(blob, expfMaxBytes)
		if err != nil || ctx.Err() != nil {
			return nil
		}
	}
	return out
}
