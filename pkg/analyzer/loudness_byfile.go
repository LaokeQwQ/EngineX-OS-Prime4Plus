package analyzer

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
)

// Readings by the file they were made from (discussion 554).
//
// A reading belongs to a track number of one library and stands while the file keeps its size and time. When Engine DJ
// writes a card anew, the songs can get other numbers, their files other times and the library another uuid, although not
// a byte of the songs has changed, and the deck measured every one of them again, for hours. LoudnessFiles looks for a
// reading by the file alone: its size in bytes, and its time as long as that is still the same. Who uses a find whose time
// differs has to make sure first that the library was only written anew (webui, track_gain_refind.go).

// loudnessGone keeps the readings of tracks that left their library (PruneLoudness, KeepGoneLoudness): the same song may
// come back under another number. Its name is too short to be a library uuid.
const (
	loudnessGone        = "gone.jsonl"
	loudnessGoneMax     = 4 << 20  // some 45,000 readings; past it the older half goes
	loudnessFilesMax    = 32 << 20 // of sidecars and drive copies read for one LoudnessFiles
	loudnessTimeZoneMax = 26 * 3600
)

// loudnessImports counts the readings that came in from somewhere else than a measurement.
var loudnessImports atomic.Int64

// LoudnessImports changes whenever readings were taken from a drive or put aside: a LoudnessFiles from before is stale.
func LoudnessImports() int64 { return loudnessImports.Load() }

// sameFileTime says whether two modification times of one file mean the same moment. A FAT32 drive keeps the local time in
// steps of two seconds and no time zone: the same file is whole quarters of an hour older or newer once the deck learns
// where it is (the first time it is online), and again after its next start.
func sameFileTime(a, b int64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	r := d % 900
	return d <= loudnessTimeZoneMax+2 && (r <= 2 || r >= 898)
}

// SameFile compares size and modification time. Allow timezone shifts only when the caller knows the file is on FAT.
func (a FileStamp) SameFile(b FileStamp, fatTime bool) bool {
	return a.Size == b.Size && (a.MTime == b.MTime || fatTime && sameFileTime(a.MTime, b.MTime))
}

// SameSound says whether two readings are of the same sound. The same file gives the same numbers each time.
func SameSound(a, b TrackLoudness) bool {
	return math.Abs(a.LUFS-b.LUFS) <= 0.05 && math.Abs(a.PeakDB-b.PeakDB) <= 0.05
}

// LoudnessFiles is every reading at hand, by the size of the file it was made from.
type LoudnessFiles struct{ bySize map[int64][]LoudnessEntry }

// LoadLoudnessFiles reads the deck's readings of every library it ever saw, those put aside, and the copies on the drives
// whose roots are given.
func LoadLoudnessFiles(drives ...string) *LoudnessFiles {
	f := &LoudnessFiles{bySize: map[int64][]LoudnessEntry{}}
	left := int64(loudnessFilesMax)
	list := func(dir string) []os.DirEntry {
		des, _ := os.ReadDir(dir)
		return slices.DeleteFunc(des, func(d os.DirEntry) bool {
			fi, err := d.Info()
			if err != nil || !fi.Mode().IsRegular() || !strings.HasSuffix(d.Name(), ".jsonl") || fi.Size() > left {
				return true
			}
			left -= fi.Size()
			return false
		})
	}
	sidecarMu.Lock()
	for _, d := range list(LoudnessDir) {
		_ = scanSidecar(filepath.Join(LoudnessDir, d.Name()), func(l sidecarLine) { f.Add(entryOf(l)) })
	}
	sidecarMu.Unlock()
	for _, root := range drives {
		dir := filepath.Join(root, filepath.FromSlash(DriveLoudnessDir))
		for _, d := range list(dir) {
			if m, st, err := ReadDriveLoudness(filepath.Join(dir, d.Name()), strings.TrimSuffix(d.Name(), ".jsonl")); err == nil && st == DriveOK {
				for _, e := range m {
					f.Add(e)
				}
			}
		}
	}
	return f
}

// Add takes a reading in, unless it says nothing about a file of the DJ's, was only found by its file or is there already.
func (f *LoudnessFiles) Add(e LoudnessEntry) {
	if e.Stamp.Size <= 0 || e.Own || e.Guess || !loudnessFinite(e) {
		return
	}
	for i, o := range f.bySize[e.Stamp.Size] {
		if o.Stamp == e.Stamp && SameSound(o.TrackLoudness, e.TrackLoudness) {
			if e.When > o.When {
				f.bySize[e.Stamp.Size][i] = e
			}
			return
		}
	}
	f.bySize[e.Stamp.Size] = append(f.bySize[e.Stamp.Size], e)
}

// Find gives the newest reading that was made from a file of st's size. sure: from one of st's time as well. ok is false when
// there is none, or when the readings that fit are of different sounds (loops of one length have one size): then nobody
// knows which it is.
func (f *LoudnessFiles) Find(st FileStamp, fatTime bool) (e LoudnessEntry, sure, ok bool) {
	fits := f.bySize[st.Size]
	var timed []LoudnessEntry
	for _, c := range fits {
		if c.Stamp.SameFile(st, fatTime) {
			timed = append(timed, c)
		}
	}
	if sure = len(timed) > 0; sure {
		fits = timed
	}
	for i, c := range fits {
		if !SameSound(c.TrackLoudness, fits[0].TrackLoudness) {
			return LoudnessEntry{}, false, false
		}
		if i == 0 || c.When > e.When {
			e = c
		}
	}
	return e, sure, len(fits) > 0
}

// KeepGoneLoudness puts readings aside whose tracks left their library.
func KeepGoneLoudness(es map[int64]LoudnessEntry) error {
	sidecarMu.Lock()
	defer sidecarMu.Unlock()
	lines := make([]sidecarLine, 0, len(es))
	for id, e := range es {
		lines = append(lines, lineOf(id, e))
	}
	return keepGone(lines)
}

// keepGone appends the lines that can be found again and are not there yet. Caller holds sidecarMu.
func keepGone(lines []sidecarLine) error {
	type key struct {
		size, mtime int64
		lufs        float64
	}
	keyOf := func(l sidecarLine) key { return key{l.Size, l.MTime, l.LUFS} }
	path, there := filepath.Join(LoudnessDir, loudnessGone), map[key]bool{}
	if err := scanSidecar(path, func(l sidecarLine) { there[keyOf(l)] = true }); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	slices.SortFunc(lines, func(a, b sidecarLine) int { return cmp.Compare(a.When, b.When) })
	var buf bytes.Buffer
	for _, l := range lines {
		if l.Track <= 0 || l.Size <= 0 || l.Own || l.Guess || !loudnessFinite(entryOf(l)) || there[keyOf(l)] {
			continue
		}
		b, err := json.Marshal(l)
		if err != nil {
			continue
		}
		there[keyOf(l)] = true
		buf.Write(append(b, '\n'))
	}
	if buf.Len() == 0 {
		return nil
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(LoudnessDir, 0o755); err != nil {
		return err
	}
	if n := len(old) + buf.Len(); n > loudnessGoneMax { // the newer ones stay: whole lines from the last half on
		all := append(old, buf.Bytes()...)
		all = all[n-loudnessGoneMax/2:]
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, all[bytes.IndexByte(all, '\n')+1:], 0o644); err != nil {
			os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return err
		}
		loudnessImports.Add(1)
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(buf.Bytes())
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	loudnessImports.Add(1)
	return nil
}
