package analyzer

import (
	"bufio"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// The loudness sidecar: what EngineX measured per track, kept next to (not inside) Engine's m.db, which
// Engine owns. One JSON line per measurement in <LoudnessDir>/<library uuid>.jsonl, the last line of a track
// wins. Written when EngineX commits an analysis (library.go), read by the Track Gain endpoint.

// LoudnessDir is where the sidecar files live. A variable for tests.
var LoudnessDir = "/data/enginex/loudness"

const sidecarCompactBytes = 2 << 20

var (
	sidecarMu   sync.Mutex
	sidecarUUID = regexp.MustCompile(`^[0-9A-Za-z-]{8,64}$`)
)

type sidecarLine struct {
	Track  int64   `json:"t"`
	LUFS   float64 `json:"l"`
	PeakDB float64 `json:"p"`
	// Size and MTime (Unix seconds) identify the file a loudness-only measurement was made on (MeasureFileLoudness).
	// Lines from a library analysis have none. A binary that does not know the two fields ignores them.
	Size  int64 `json:"s,omitempty"`
	MTime int64 `json:"m,omitempty"`
}

// FileStamp identifies the version of a file a reading was made from: its size and modification time.
type FileStamp struct{ Size, MTime int64 }

// StampOf returns the stamp of a file's FileInfo.
func StampOf(fi os.FileInfo) FileStamp { return FileStamp{Size: fi.Size(), MTime: fi.ModTime().Unix()} }

// LoudnessEntry is one track's line of the sidecar.
type LoudnessEntry struct {
	TrackLoudness
	Stamp FileStamp // zero for a line from a library analysis
}

// ValidFor says whether the reading still stands for the file fi. A line without a stamp (a library analysis
// writes none) is trusted, as it always was; one with a stamp holds only while the file has the same size and
// modification time.
func (e LoudnessEntry) ValidFor(fi os.FileInfo) bool {
	return e.Stamp == FileStamp{} || e.Stamp == StampOf(fi)
}

func sidecarPath(dir, uuid string) string {
	if !sidecarUUID.MatchString(uuid) {
		return ""
	}
	return filepath.Join(dir, uuid+".jsonl")
}

// RecordLoudness stores the BS.1770 reading of r for track trackID of the library uuid. Best effort: a failure
// is logged and never fails the analysis. A result without a reading writes nothing.
func RecordLoudness(uuid string, trackID int64, r *Result) {
	if r == nil || !r.LoudnessOK || trackID <= 0 || math.IsNaN(r.LUFS) || math.IsInf(r.LUFS, 0) {
		return
	}
	peak := -200.0
	if r.SamplePeak > 0 {
		peak = 20 * math.Log10(r.SamplePeak)
	}
	if err := recordLoudness(LoudnessDir, uuid, sidecarLine{Track: trackID, LUFS: math.Round(r.LUFS*100) / 100, PeakDB: math.Round(peak*100) / 100}); err != nil {
		log.Printf("track-gain: loudness sidecar: %v", err)
	}
}

// RecordFileLoudness stores the reading of a loudness-only measurement of the file with stamp st: the same line
// as RecordLoudness, with the stamp, under the same lock, in the same append-only file. Unlike RecordLoudness it
// returns the error.
func RecordFileLoudness(uuid string, trackID int64, fl FileLoudness, st FileStamp) error {
	if trackID <= 0 || math.IsNaN(fl.LUFS) || math.IsInf(fl.LUFS, 0) || math.IsNaN(fl.PeakDB) {
		return os.ErrInvalid
	}
	peak := math.Max(fl.PeakDB, -200) // -Inf (silence) cannot be written as JSON
	return recordLoudness(LoudnessDir, uuid, sidecarLine{Track: trackID, LUFS: math.Round(fl.LUFS*100) / 100, PeakDB: math.Round(peak*100) / 100, Size: st.Size, MTime: st.MTime})
}

// LookupLoudnessEntry returns the stored line of a track with its file stamp (read only).
func LookupLoudnessEntry(uuid string, trackID int64) (LoudnessEntry, bool) {
	path := sidecarPath(LoudnessDir, uuid)
	if path == "" || trackID <= 0 {
		return LoudnessEntry{}, false
	}
	var found *sidecarLine
	sidecarMu.Lock()
	err := scanSidecar(path, func(l sidecarLine) {
		if l.Track == trackID {
			c := l
			found = &c
		}
	})
	sidecarMu.Unlock()
	if err != nil || found == nil {
		return LoudnessEntry{}, false
	}
	return entryOf(*found), true
}

// LoadLoudnessIndex reads the whole sidecar of a library once: the last line of each track. A library without a
// sidecar gives an empty map.
func LoadLoudnessIndex(uuid string) (map[int64]LoudnessEntry, error) {
	idx := map[int64]LoudnessEntry{}
	path := sidecarPath(LoudnessDir, uuid)
	if path == "" {
		return idx, os.ErrInvalid
	}
	sidecarMu.Lock()
	err := scanSidecar(path, func(l sidecarLine) { idx[l.Track] = entryOf(l) })
	sidecarMu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return idx, err
}

func entryOf(l sidecarLine) LoudnessEntry {
	return LoudnessEntry{
		TrackLoudness: TrackLoudness{LUFS: l.LUFS, PeakDB: l.PeakDB, PeakKnown: true, Source: LoudnessBS1770},
		Stamp:         FileStamp{Size: l.Size, MTime: l.MTime},
	}
}

func recordLoudness(dir, uuid string, l sidecarLine) error {
	path := sidecarPath(dir, uuid)
	if path == "" {
		return os.ErrInvalid
	}
	b, _ := json.Marshal(l)
	b = append(b, '\n')
	sidecarMu.Lock()
	defer sidecarMu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > sidecarCompactBytes {
		compactSidecar(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// scanSidecar calls fn for every valid line of path.
func scanSidecar(path string, fn func(sidecarLine)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l sidecarLine
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Track > 0 {
			fn(l)
		}
	}
	return sc.Err()
}

// compactSidecar rewrites path with the last line of each track. Caller holds sidecarMu.
func compactSidecar(path string) {
	last := map[int64]sidecarLine{}
	if scanSidecar(path, func(l sidecarLine) { last[l.Track] = l }) != nil {
		return
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, l := range last {
		b, _ := json.Marshal(l)
		w.Write(append(b, '\n'))
	}
	if w.Flush() != nil || f.Close() != nil || os.Rename(tmp, path) != nil {
		os.Remove(tmp)
	}
}

// LookupLoudness returns the stored reading of a track (read only).
func LookupLoudness(uuid string, trackID int64) (*TrackLoudness, bool) {
	return lookupLoudness(LoudnessDir, uuid, trackID)
}

func lookupLoudness(dir, uuid string, trackID int64) (*TrackLoudness, bool) {
	path := sidecarPath(dir, uuid)
	if path == "" || trackID <= 0 {
		return nil, false
	}
	var found *sidecarLine
	sidecarMu.Lock()
	err := scanSidecar(path, func(l sidecarLine) {
		if l.Track == trackID {
			c := l
			found = &c
		}
	})
	sidecarMu.Unlock()
	if err != nil || found == nil {
		return nil, false
	}
	return &TrackLoudness{LUFS: found.LUFS, PeakDB: found.PeakDB, PeakKnown: true, Source: LoudnessBS1770}, true
}
