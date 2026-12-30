package analyzer

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// The drive copy of a library's loudness readings (#504): Track Gain readings travel with the library on a USB
// drive or SD card, so a second deck does not measure the same tracks again, a deck that is reset or reflashed
// finds them, and a clone of the drive carries them along.
//
// Where: <drive>/Engine Library/.enginex/loudness/<library uuid>.jsonl, beside (not inside) Database2. Engine's own
// fix for a damaged or failed drive library is to delete Database2, and its 2.0 migration left the 1.x files in the
// Engine Library folder untouched; a backup of a drive library is a copy of the whole Engine Library folder. The
// leading dot keeps the folder out of file lists (macOS Finder, Engine's own Files view) while a copy of Engine
// Library still takes it along. Readings are keyed by Information.uuid and Track.id, which travel with the library:
// any copy of it, on any drive, finds them.
//
// Format: one header line, one line per track in track order (the sidecar's own line), and a trailer with the
// number of track lines and the CRC-32 (IEEE) of every byte before the trailer:
//
//	{"enginex":"loudness","v":1,"uuid":"<library uuid>"}
//	{"t":12,"l":-9.31,"p":-0.42,"s":8123456,"m":1765000000,"w":1766300000}
//	{"end":1,"crc32":"89abcdef"}
//
// The file is always rewritten whole (temp file, then rename: pkg/webui writes it with rbstate.ReplaceFile) and
// never appended to; a file that does not end in a matching trailer was cut or damaged and is not read at all. It is
// bounded (DriveLoudnessMaxBytes, about 100,000 tracks): bigger files are neither read nor written.

// DriveLoudnessDir is the folder of the readings, relative to the drive's root.
const DriveLoudnessDir = "Engine Library/.enginex/loudness"

// DriveLoudnessMaxBytes bounds the drive file, read and written.
const DriveLoudnessMaxBytes = 8 << 20

const driveLoudnessVersion = 1

// DriveState is what a drive copy turned out to be.
type DriveState int

const (
	DriveMissing    DriveState = iota // no file: nothing to read, a write makes it
	DriveOK                           // complete and of this library
	DriveDamaged                      // cut, damaged, of another library or not ours: not read; a write replaces it
	DriveNewer                        // a newer format: neither read nor written
	DriveTooBig                       // past DriveLoudnessMaxBytes: neither read nor written
	DriveUnreadable                   // an I/O error: neither read nor written this time
)

func (d DriveState) String() string {
	switch d {
	case DriveMissing:
		return "missing"
	case DriveOK:
		return "ok"
	case DriveDamaged:
		return "damaged"
	case DriveNewer:
		return "newer format"
	case DriveTooBig:
		return "too big"
	default:
		return "unreadable"
	}
}

// ErrDriveLoudnessTooBig: the readings do not fit in DriveLoudnessMaxBytes.
var ErrDriveLoudnessTooBig = errors.New("analyzer: too many loudness readings for the drive copy")

type driveHeader struct {
	Format  string `json:"enginex"`
	Version int    `json:"v"`
	UUID    string `json:"uuid"`
}

type driveTrailer struct {
	End   *int   `json:"end"`
	CRC32 string `json:"crc32"`
}

// DriveLoudnessPath is the drive copy of library uuid on the drive whose root is root ("" for a name that is not a
// library uuid).
func DriveLoudnessPath(root, uuid string) string {
	if root == "" || !sidecarUUID.MatchString(uuid) {
		return ""
	}
	return filepath.Join(root, filepath.FromSlash(DriveLoudnessDir), uuid+".jsonl")
}

// ReadDriveLoudness reads the drive copy of library uuid at path. Only a DriveOK copy gives readings.
func ReadDriveLoudness(path, uuid string) (map[int64]LoudnessEntry, DriveState, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, DriveMissing, nil
	}
	if err != nil {
		return nil, DriveUnreadable, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, DriveUnreadable, err
	}
	if !fi.Mode().IsRegular() {
		return nil, DriveDamaged, nil
	}
	if fi.Size() > DriveLoudnessMaxBytes {
		return nil, DriveTooBig, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, DriveLoudnessMaxBytes+1))
	if err != nil {
		return nil, DriveUnreadable, err
	}
	if len(b) > DriveLoudnessMaxBytes {
		return nil, DriveTooBig, nil
	}
	m, st := ParseDriveLoudness(b, uuid)
	return m, st, nil
}

// ParseDriveLoudness checks and decodes a drive copy of library uuid.
func ParseDriveLoudness(b []byte, uuid string) (map[int64]LoudnessEntry, DriveState) {
	nl := bytes.IndexByte(b, '\n')
	if nl < 0 {
		return nil, DriveDamaged
	}
	var h driveHeader
	if json.Unmarshal(b[:nl], &h) != nil || h.Format != "loudness" {
		return nil, DriveDamaged
	}
	if h.Version > driveLoudnessVersion {
		return nil, DriveNewer
	}
	if h.Version != driveLoudnessVersion || h.UUID != uuid {
		return nil, DriveDamaged
	}
	if b[len(b)-1] != '\n' {
		return nil, DriveDamaged // cut before the trailer's end
	}
	last := bytes.LastIndexByte(b[:len(b)-1], '\n')
	if last < nl {
		return nil, DriveDamaged
	}
	var t driveTrailer
	if json.Unmarshal(b[last+1:len(b)-1], &t) != nil || t.End == nil || len(t.CRC32) != 8 {
		return nil, DriveDamaged
	}
	want, err := strconv.ParseUint(t.CRC32, 16, 32)
	if err != nil || uint32(want) != crc32.ChecksumIEEE(b[:last+1]) {
		return nil, DriveDamaged
	}
	out := map[int64]LoudnessEntry{}
	n := 0
	var body []byte
	if last > nl {
		body = b[nl+1 : last]
	}
	for _, line := range bytes.Split(body, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var l sidecarLine
		if json.Unmarshal(line, &l) != nil || l.Track <= 0 {
			return nil, DriveDamaged
		}
		n++
		e := entryOf(l)
		e.Own = false
		if !loudnessFinite(e) {
			continue
		}
		out[l.Track] = e
	}
	if n != *t.End {
		return nil, DriveDamaged
	}
	return out, DriveOK
}

// EncodeDriveLoudness builds the drive copy of library uuid from es. Deck-only and guessed readings are left out.
func EncodeDriveLoudness(uuid string, es map[int64]LoudnessEntry) ([]byte, error) {
	if !sidecarUUID.MatchString(uuid) {
		return nil, os.ErrInvalid
	}
	ids := make([]int64, 0, len(es))
	for id, e := range es {
		if id > 0 && !e.Own && !e.Guess && loudnessFinite(e) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	var buf bytes.Buffer
	hb, _ := json.Marshal(driveHeader{Format: "loudness", Version: driveLoudnessVersion, UUID: uuid})
	buf.Write(hb)
	buf.WriteByte('\n')
	for _, id := range ids {
		l := lineOf(id, es[id])
		l.Own = false
		b, _ := json.Marshal(l)
		buf.Write(b)
		buf.WriteByte('\n')
		if buf.Len() > DriveLoudnessMaxBytes {
			return nil, ErrDriveLoudnessTooBig
		}
	}
	fmt.Fprintf(&buf, "{\"end\":%d,\"crc32\":\"%08x\"}\n", len(ids), crc32.ChecksumIEEE(buf.Bytes()))
	if buf.Len() > DriveLoudnessMaxBytes {
		return nil, ErrDriveLoudnessTooBig
	}
	return buf.Bytes(), nil
}

func loudnessFinite(e LoudnessEntry) bool {
	return !math.IsNaN(e.LUFS) && !math.IsInf(e.LUFS, 0) && !math.IsNaN(e.PeakDB) && !math.IsInf(e.PeakDB, 0)
}

// SameLoudness says whether two entries are the same reading (level, peak and file stamp; not when or where). One that
// was only found by the file is not the same as one that was measured, for the other decks would measure it once more.
func SameLoudness(a, b LoudnessEntry) bool {
	return a.LUFS == b.LUFS && a.PeakDB == b.PeakDB && a.Stamp == b.Stamp && a.Guess == b.Guess
}

// PreferLoudness says whether reading a of a track should replace reading b of the same track, from another copy.
// fi is the track's audio file as it is now (nil when it cannot be looked at): a reading that stands for it (ValidFor)
// beats one that does not, since a reading of a file that changed is not trusted. Then one that was measured under this
// number beats one that was only found by the file (Guess), and then the newer reading wins. Equal
// times are settled by the readings themselves (a stamped reading first, then the stamp and the values), so every deck
// that merges the same two copies keeps the same one and the copies settle instead of trading places.
func PreferLoudness(a, b LoudnessEntry, fi os.FileInfo, fatTime bool) bool {
	if fi != nil {
		if va, vb := a.ValidFor(fi, fatTime), b.ValidFor(fi, fatTime); va != vb {
			return va
		}
	}
	if a.Guess != b.Guess {
		return b.Guess
	}
	if a.When != b.When {
		return a.When > b.When
	}
	return loudnessRank(a, b) > 0
}

// loudnessRank orders two readings with the same time: > 0 when a goes first.
func loudnessRank(a, b LoudnessEntry) int {
	stamped := func(e LoudnessEntry) int {
		if e.Stamp != (FileStamp{}) {
			return 1
		}
		return 0
	}
	for _, c := range []int{stamped(a) - stamped(b), cmp.Compare(a.Stamp.MTime, b.Stamp.MTime), cmp.Compare(a.Stamp.Size, b.Stamp.Size), cmp.Compare(a.LUFS, b.LUFS), cmp.Compare(a.PeakDB, b.PeakDB)} {
		if c != 0 {
			return c
		}
	}
	return 0
}
