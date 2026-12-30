package analyzer

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

// The loudness sidecar: what EngineX measured per track, kept next to (not inside) Engine's m.db, which
// Engine owns. One JSON line per measurement in <LoudnessDir>/<library uuid>.jsonl, the last line of a track
// wins. Written when EngineX commits an analysis (library.go), read by the Track Gain endpoint. This internal
// file is the deck's cache; a library on a USB drive or SD card also keeps a copy of its readings on the drive
// (loudness_drive.go, #504), merged into this file by ImportLoudness.

// LoudnessDir is where the sidecar files live. A variable for tests.
var LoudnessDir = "/data/enginex/loudness"

// A file is compacted once it is past sidecarCompactBytes and has doubled since its last compaction: a library
// with more distinct tracks than fit in sidecarCompactBytes stays above it after a compaction, and rewrote the
// whole file on every new reading (#504).
const sidecarCompactBytes = 2 << 20

var (
	sidecarMu   sync.Mutex
	sidecarUUID = lazyre.New(`^[0-9A-Za-z-]{8,64}$`)
	// sidecarCompacted is each file's size right after this process last rewrote it (compaction or prune).
	sidecarCompacted = map[string]int64{}
	// sidecarRewrites counts the rewrites (compactions and prunes), for tests.
	sidecarRewrites int
)

type sidecarLine struct {
	Track  int64   `json:"t"`
	LUFS   float64 `json:"l"`
	PeakDB float64 `json:"p"`
	// Size and MTime (Unix seconds) identify the file a loudness-only measurement was made on (MeasureFileLoudness).
	// Lines from a library analysis have none. A binary that does not know the two fields ignores them.
	Size  int64 `json:"s,omitempty"`
	MTime int64 `json:"m,omitempty"`
	// When is the time (Unix seconds) the reading was made, which decides between two readings of a track from two
	// copies (PreferLoudness). Lines written before it existed have none: they are the oldest.
	When int64 `json:"w,omitempty"`
	// Own marks a reading that stays on this deck: it is never copied to a drive (a streamed track's download).
	Own bool `json:"o,omitempty"`
	// Guess marks a reading that was found by the song's file (webui, track_gain_refind.go): it counts at once, and the
	// first load of the song measures it all the same. A version that does not know the mark takes it for measured.
	Guess bool `json:"g,omitempty"`
}

// loudnessNow stamps the readings (When). A variable for tests.
var loudnessNow = time.Now

// FileStamp identifies the version of a file a reading was made from: its size and modification time.
type FileStamp struct{ Size, MTime int64 }

// StampOf returns the stamp of a file's FileInfo.
func StampOf(fi os.FileInfo) FileStamp { return FileStamp{Size: fi.Size(), MTime: fi.ModTime().Unix()} }

// LoudnessEntry is one track's line of the sidecar.
type LoudnessEntry struct {
	TrackLoudness
	Stamp FileStamp // zero for a line from a library analysis
	When  int64     // Unix seconds the reading was made; 0 when not known (written before 5.4.0.4)
	Own   bool      // stays on this deck: never copied to a drive
	Guess bool      // found by the file, not measured yet
}

// ValidFor says whether the reading still stands for the file fi. A line without a stamp (a library analysis
// writes none) is trusted, as it always was. On FAT, a local timestamp may move with the time zone.
func (e LoudnessEntry) ValidFor(fi os.FileInfo, fatTime bool) bool {
	return e.Stamp == FileStamp{} || e.Stamp.SameFile(StampOf(fi), fatTime)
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
	if err := recordLoudness(LoudnessDir, uuid, sidecarLine{Track: trackID, LUFS: math.Round(r.LUFS*100) / 100, PeakDB: math.Round(peak*100) / 100, When: loudnessNow().Unix()}); err != nil {
		log.Printf("track-gain: loudness sidecar: %v", err)
	}
}

// RecordFileLoudness stores the reading of a loudness-only measurement of the file with stamp st: the same line
// as RecordLoudness, with the stamp, under the same lock, in the same append-only file. Unlike RecordLoudness it
// returns the error.
func RecordFileLoudness(uuid string, trackID int64, fl FileLoudness, st FileStamp) error {
	return recordFileLoudness(uuid, trackID, fl, st, false)
}

// RecordOwnFileLoudness is RecordFileLoudness for a reading that stays on this deck and is never copied to a drive:
// the stream-overview pass's reading of a streamed track's download, whose stamp is that of a file in /data.
func RecordOwnFileLoudness(uuid string, trackID int64, fl FileLoudness, st FileStamp) error {
	return recordFileLoudness(uuid, trackID, fl, st, true)
}

func recordFileLoudness(uuid string, trackID int64, fl FileLoudness, st FileStamp, own bool) error {
	if trackID <= 0 || math.IsNaN(fl.LUFS) || math.IsInf(fl.LUFS, 0) || math.IsNaN(fl.PeakDB) {
		return os.ErrInvalid
	}
	peak := math.Max(fl.PeakDB, -200) // -Inf (silence) cannot be written as JSON
	return recordLoudness(LoudnessDir, uuid, sidecarLine{Track: trackID, LUFS: math.Round(fl.LUFS*100) / 100, PeakDB: math.Round(peak*100) / 100, Size: st.Size, MTime: st.MTime,
		When: loudnessNow().Unix(), Own: own})
}

// LookupLoudnessEntry returns the stored line of a track with its file stamp (read only).
func LookupLoudnessEntry(uuid string, trackID int64) (LoudnessEntry, bool) {
	path := sidecarPath(LoudnessDir, uuid)
	if path == "" || trackID <= 0 {
		return LoudnessEntry{}, false
	}
	sidecarMu.Lock()
	found, err := scanSidecarTrack(path, trackID)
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
		When:          l.When,
		Own:           l.Own,
		Guess:         l.Guess,
	}
}

// lineOf is the sidecar line of track id's entry e.
func lineOf(id int64, e LoudnessEntry) sidecarLine {
	return sidecarLine{Track: id, LUFS: e.LUFS, PeakDB: e.PeakDB, Size: e.Stamp.Size, MTime: e.Stamp.MTime, When: e.When, Own: e.Own, Guess: e.Guess}
}

// ImportLoudness appends to library uuid's sidecar the readings of in (from a drive's copy, loudness_drive.go) that
// still win: keep is asked, under the sidecar's lock, with the track's current line (has false when there is none),
// so a reading measured since the caller looked is never buried under an older one. The lines keep their stamp and
// time; Own is never imported. One append for the lot. It returns the number of readings written.
func ImportLoudness(uuid string, in map[int64]LoudnessEntry, keep func(id int64, cur LoudnessEntry, has bool, imp LoudnessEntry) bool) (int, error) {
	path := sidecarPath(LoudnessDir, uuid)
	if path == "" || keep == nil {
		return 0, os.ErrInvalid
	}
	if len(in) == 0 {
		return 0, nil
	}
	sidecarMu.Lock()
	defer sidecarMu.Unlock()
	cur := map[int64]sidecarLine{}
	if err := scanSidecar(path, func(l sidecarLine) {
		if _, ok := in[l.Track]; ok {
			cur[l.Track] = l
		}
	}); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	ids := make([]int64, 0, len(in))
	for id := range in {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var buf bytes.Buffer
	n := 0
	for _, id := range ids {
		e := in[id]
		if id <= 0 || !loudnessFinite(e) {
			continue
		}
		e.Own = false
		c, has := cur[id]
		if !keep(id, entryOf(c), has, e) {
			continue
		}
		b, _ := json.Marshal(lineOf(id, e))
		buf.Write(b)
		buf.WriteByte('\n')
		n++
	}
	if n == 0 {
		return 0, nil
	}
	if err := os.MkdirAll(LoudnessDir, 0o755); err != nil {
		return 0, err
	}
	if st, err := os.Stat(path); err == nil && st.Size() > sidecarCompactBytes && st.Size() > 2*sidecarCompacted[path] {
		compactSidecar(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	_, err = f.Write(buf.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	loudnessImports.Add(1)
	return n, nil
}

// LoudnessFilePath is the internal sidecar of library uuid ("" for a name that is not a library uuid).
func LoudnessFilePath(uuid string) string { return sidecarPath(LoudnessDir, uuid) }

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
	if st, err := os.Stat(path); err == nil && st.Size() > sidecarCompactBytes && st.Size() > 2*sidecarCompacted[path] {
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

// scanSidecarTrack returns the last valid line of track id in path, or nil. A lookup runs on every load with Track
// Gain on and used to decode every line of the library's file; json.Marshal writes the track first, so a line that
// starts with another track's number is skipped without decoding it. A line in any other form is decoded.
func scanSidecarTrack(path string, id int64) (*sidecarLine, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	want := []byte(`{"t":` + strconv.FormatInt(id, 10) + `,`)
	var found *sidecarLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		b := sc.Bytes()
		if bytes.HasPrefix(b, sidecarTrackKey) && !bytes.HasPrefix(b, want) {
			if rest := b[len(sidecarTrackKey):]; len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
				continue // another track's line
			}
		}
		var l sidecarLine
		if json.Unmarshal(b, &l) == nil && l.Track == id {
			c := l
			found = &c
		}
	}
	return found, sc.Err()
}

var sidecarTrackKey = []byte(`{"t":`)

// compactSidecar rewrites path with the last line of each track. Caller holds sidecarMu.
func compactSidecar(path string) {
	last := map[int64]sidecarLine{}
	if scanSidecar(path, func(l sidecarLine) { last[l.Track] = l }) != nil {
		return
	}
	rewriteSidecar(path, last)
}

// rewriteSidecar replaces path with one line per track, in track order, and remembers its new size. On a failed
// write the old file stays and its current size is remembered, so a full disk is not retried on every reading.
// Caller holds sidecarMu.
func rewriteSidecar(path string, last map[int64]sidecarLine) error {
	sidecarRewrites++
	ids := make([]int64, 0, len(last))
	for id := range last {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	tmp := path + ".tmp"
	err := func() error {
		f, err := os.Create(tmp)
		if err != nil {
			return err
		}
		w := bufio.NewWriter(f)
		for _, id := range ids {
			b, _ := json.Marshal(last[id])
			w.Write(append(b, '\n'))
		}
		err = w.Flush()
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(tmp, path)
		}
		return err
	}()
	if err != nil {
		os.Remove(tmp)
	}
	if st, serr := os.Stat(path); serr == nil {
		sidecarCompacted[path] = st.Size()
	}
	return err
}

// PruneLoudness drops the readings of library uuid's tracks that are no longer in it (#504): live says whether a
// track id is still a row of the library. The caller has read every Track row of every mounted copy of the library;
// the files of other libraries (drives that are not plugged in) are never touched. Engine never gives a deleted
// track's id to another track, so a reading whose row is gone serves nobody under that id; it is put aside for the song that
// comes back under another one (loudness_byfile.go). The file is rewritten only when a
// track is dropped. It returns the number of tracks dropped.
func PruneLoudness(uuid string, live func(int64) bool) (int, error) {
	path := sidecarPath(LoudnessDir, uuid)
	if path == "" || live == nil {
		return 0, os.ErrInvalid
	}
	sidecarMu.Lock()
	defer sidecarMu.Unlock()
	last := map[int64]sidecarLine{}
	if err := scanSidecar(path, func(l sidecarLine) { last[l.Track] = l }); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	var dropped []sidecarLine
	for id, l := range last {
		if !live(id) {
			delete(last, id)
			dropped = append(dropped, l)
		}
	}
	if len(dropped) == 0 {
		return 0, nil
	}
	if err := keepGone(dropped); err != nil {
		return 0, err
	}
	if err := rewriteSidecar(path, last); err != nil {
		return 0, err
	}
	return len(dropped), nil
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
	sidecarMu.Lock()
	found, err := scanSidecarTrack(path, trackID)
	sidecarMu.Unlock()
	if err != nil || found == nil {
		return nil, false
	}
	return &TrackLoudness{LUFS: found.LUFS, PeakDB: found.PeakDB, PeakKnown: true, Source: LoudnessBS1770}, true
}
