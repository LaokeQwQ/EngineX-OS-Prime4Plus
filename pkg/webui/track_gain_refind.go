package webui

import (
	"context"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// Readings of a library that was written anew (discussion 554).
//
// A DJ added songs in Engine DJ and exported the card again: the songs came with other numbers or their files with other
// times, and the deck took all of them for songs it had never heard. The songs themselves tell what happened: each load
// still measures its song, and when an older reading, made from a file of the same size to the byte, says just the same,
// the file is that one. After trackGainRefindPoints of them (one is enough when the file's time is the old one, too) the
// readings of the other songs are looked up by their files (analyzer.LoudnessFiles) in one pass that only stats them,
// while the decks leave the drives alone. "Analyze loudness" gets there the same way, by the first songs it measures.
//
// A size is no proof. A master that was bounced again is as long as the old one, and so are the loops of a pack. So a reading
// that came this way counts at once, for it is nearly always right and better than the estimate from the picture, but it is
// marked (LoudnessEntry.Guess), and the first load of its song measures it like any other: a wrong one lasts for one load.

const (
	trackGainRefindPoints = 3
	trackGainRefindFresh  = 10 * time.Minute // the readings at hand are read again after this long at the latest
)

type trackGainRefindState struct {
	mu      sync.Mutex
	files   *analyzer.LoudnessFiles // the readings at hand, as of...
	roots   string                  // ...these drives,
	imports int64                   // ...this analyzer.LoudnessImports
	at      time.Time
	points  map[string]int  // library uuid -> songs that were old acquaintances
	running map[string]bool // library uuid -> its pass is on
	nothing map[string]bool // library uuid -> no matches in the current file index
}

// trackGainRefind looks for older readings of job's file, which is about to be measured. What it gives is told the new one.
func (s *Server) trackGainRefind(job *trackGainJob, st analyzer.FileStamp) func(analyzer.FileLoudness) {
	r, uuid := &s.refind, job.key.uuid
	fatTime := trackGainFATTime(job.file)
	r.mu.Lock()
	files := s.loudnessFilesLocked()
	old, sure, ok := files.Find(st, fatTime)
	r.mu.Unlock()
	return func(fl analyzer.FileLoudness) {
		is := analyzer.TrackLoudness{LUFS: math.Round(fl.LUFS*100) / 100, PeakDB: math.Round(max(fl.PeakDB, -200)*100) / 100, PeakKnown: true, Source: analyzer.LoudnessBS1770} // as it is stored
		r.mu.Lock()
		files.Add(analyzer.LoudnessEntry{TrackLoudness: is, Stamp: st, When: time.Now().Unix()})
		if !ok || job.check { // or a song that got its reading in the pass: it says nothing new about the library
			r.mu.Unlock()
			return
		}
		n := -trackGainRefindPoints // the same size by chance: loops of one length, a master bounced again
		if analyzer.SameSound(old.TrackLoudness, is) {
			if n = 1; sure {
				n = trackGainRefindPoints
			}
		}
		if r.points == nil {
			r.points, r.running, r.nothing = map[string]int{}, map[string]bool{}, map[string]bool{}
		}
		r.points[uuid] = max(r.points[uuid]+n, -trackGainRefindPoints)
		start := r.points[uuid] >= trackGainRefindPoints && !r.running[uuid] && !r.nothing[uuid]
		if start {
			r.points[uuid], r.running[uuid] = 0, true
		}
		r.mu.Unlock()
		if start {
			s.startTrackGainRefind(uuid)
		}
	}
}

// loudnessFilesLocked is every reading at hand. Caller holds s.refind.mu.
func (s *Server) loudnessFilesLocked() *analyzer.LoudnessFiles {
	r := &s.refind
	var roots []string
	if s.loudnessDriveOn() {
		for _, mdb := range s.loudnessDriveLibraries() {
			roots = append(roots, loudnessDriveRoot(mdb))
		}
	}
	key, imports := strings.Join(roots, "\x00"), analyzer.LoudnessImports()
	if r.files == nil || r.roots != key || r.imports != imports || time.Since(r.at) > trackGainRefindFresh {
		r.files, r.roots, r.imports, r.at = analyzer.LoadLoudnessFiles(roots...), key, imports, time.Now()
		clear(r.nothing)
	}
	return r.files
}

// startTrackGainRefind runs the pass over library uuid beside the queue, on a background thread as the backfill's scan.
func (s *Server) startTrackGainRefind(uuid string) {
	q, r := s.trackGainQueue(), &s.refind
	over := func() {
		r.mu.Lock()
		delete(r.running, uuid)
		r.mu.Unlock()
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		over()
		return
	}
	q.wg.Add(1)
	q.mu.Unlock()
	go func() {
		defer q.wg.Done()
		defer over()
		pass := func(t *resourceguard.Throttle) error {
			s.trackGainRefindPass(q.ctx, q.scanPause(q.ctx, t), uuid)
			return nil
		}
		if q.guard != nil {
			_ = q.guard().Run(q.ctx, pass)
		} else {
			_ = pass(nil)
		}
	}()
}

// trackGainRefindPass gives the songs of library uuid that have no reading the one that was made from their file.
func (s *Server) trackGainRefindPass(ctx context.Context, pause func() bool, uuid string) {
	r, total := &s.refind, 0
	var old *analyzer.LoudnessFiles
	for _, mdb := range streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot) {
		if !pause() {
			return
		}
		lib, rows, err := readTrackGainLib(ctx, mdb)
		if err != nil || lib.uuid != uuid {
			continue
		}
		s.loudnessDriveSync(ctx, mdb, loudnessDriveImport)
		idx, err := analyzer.LoadLoudnessIndex(uuid)
		if err != nil {
			log.Printf("track-gain: loudness sidecar %s: %v", uuid, err)
			continue
		}
		type missingFile struct {
			stamp   analyzer.FileStamp
			fatTime bool
		}
		missing := map[int64]missingFile{}
		seen, bySize := map[string]bool{}, map[int64][]analyzer.FileStamp{}
		byStamp := map[analyzer.FileStamp]int{}
		for _, row := range rows {
			if !pause() {
				return
			}
			file := s.trackGainTrackFile(filepath.Dir(filepath.Dir(mdb)), row.path)
			if file == "" {
				continue
			}
			fi, err := os.Stat(file)
			if err != nil {
				continue
			}
			st := analyzer.StampOf(fi)
			if !seen[file] {
				seen[file] = true
				bySize[st.Size] = append(bySize[st.Size], st)
				byStamp[st]++
			}
			if e, ok := idx[row.id]; !ok || !trackGainValidFor(e, fi, file) {
				missing[row.id] = missingFile{st, trackGainFATTime(file)}
			}
		}
		found, moved := map[int64]analyzer.LoudnessEntry{}, map[int64]analyzer.LoudnessEntry{}
		r.mu.Lock() // to the end of the search: the queue adds what it measures
		old = s.loudnessFilesLocked()
		for id, m := range missing {
			st := m.stamp
			e, sure, ok := old.Find(st, m.fatTime)
			if !ok {
				continue
			}
			n := len(bySize[st.Size])
			if sure {
				n = byStamp[st]
				if m.fatTime && n < 2 {
					// Only FAT can match different timestamps; stop as soon as there is a second file.
					n = 0
					for _, o := range bySize[st.Size] {
						if o.SameFile(st, true) {
							n++
							if n == 2 {
								break
							}
						}
					}
				}
			}
			if n > 1 { // with a second song of this size (and time) in the library nobody knows whose reading it is
				continue
			}
			e.Stamp, e.Guess = st, true
			if sure {
				found[id] = e
			} else {
				moved[id] = e
			}
		}
		r.mu.Unlock()
		if len(moved) > len(found) { // where the files kept their times, one of another time is another file
			maps.Copy(found, moved)
		}
		n, err := analyzer.ImportLoudness(uuid, found, func(_ int64, cur analyzer.LoudnessEntry, has bool, e analyzer.LoudnessEntry) bool {
			return !has || cur.Stamp != e.Stamp // measured meanwhile
		})
		if err != nil {
			log.Printf("track-gain: loudness sidecar %s: %v", uuid, err)
			continue
		}
		total += n
		log.Printf("track-gain: library %s (%s) was written anew: %d of its %d songs without a reading got it back by their files", uuid, filepath.Base(loudnessDriveRoot(mdb)), n, len(missing))
	}
	if total == 0 && old != nil {
		r.mu.Lock()
		if old == r.files {
			r.nothing[uuid] = true
		}
		r.mu.Unlock()
	}
}
