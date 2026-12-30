package analyzer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const driveTestUUID = "5d1c0b2a-5040-4d3e-9f88-0123456789ef"

type stampInfo struct {
	os.FileInfo
	size  int64
	mtime time.Time
}

func (s stampInfo) Size() int64        { return s.size }
func (s stampInfo) ModTime() time.Time { return s.mtime }

func fileVersion(size, mtime int64) os.FileInfo {
	return stampInfo{size: size, mtime: time.Unix(mtime, 0)}
}

func driveEntries() map[int64]LoudnessEntry {
	return map[int64]LoudnessEntry{
		1:  {TrackLoudness: TrackLoudness{LUFS: -9.31, PeakDB: -0.42, PeakKnown: true, Source: LoudnessBS1770}, Stamp: FileStamp{Size: 8123456, MTime: 1765000000}, When: 1766300000},
		2:  {TrackLoudness: TrackLoudness{LUFS: -14, PeakDB: -200, PeakKnown: true, Source: LoudnessBS1770}}, // a library analysis line, written before When existed
		77: {TrackLoudness: TrackLoudness{LUFS: -7.5, PeakDB: -1, PeakKnown: true, Source: LoudnessBS1770}, Stamp: FileStamp{Size: 1, MTime: 2}, When: 5},
	}
}

// The drive copy round-trips every reading with its stamp and time, in track order, and leaves Own readings out.
func TestDriveLoudnessRoundTrip(t *testing.T) {
	es := driveEntries()
	es[9] = LoudnessEntry{TrackLoudness: TrackLoudness{LUFS: -6, PeakDB: -1}, When: 9, Own: true} // a streamed row's
	b, err := EncodeDriveLoudness(driveTestUUID, es)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[0], `{"enginex":"loudness","v":1,"uuid":"`+driveTestUUID+`"}`) ||
		!strings.HasPrefix(lines[1], `{"t":1,`) || !strings.HasPrefix(lines[3], `{"t":77,`) || !strings.HasPrefix(lines[4], `{"end":3,"crc32":"`) {
		t.Fatalf("drive copy:\n%s", b)
	}
	got, st := ParseDriveLoudness(b, driveTestUUID)
	if st != DriveOK || len(got) != 3 {
		t.Fatalf("parse: %v %d entries", st, len(got))
	}
	for id, want := range driveEntries() {
		if got[id] != want {
			t.Errorf("track %d: %+v, want %+v", id, got[id], want)
		}
	}
	// The sidecar's own reader takes the track lines as they are (the same line format).
	dir := withLoudnessDir(t)
	if err := os.WriteFile(filepath.Join(dir, driveTestUUID+".jsonl"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if e, ok := LookupLoudnessEntry(driveTestUUID, 1); !ok || e != driveEntries()[1] {
		t.Fatalf("sidecar reader on a drive copy: %+v %v", e, ok)
	}
	// Of another library, of a newer format, or not ours: not read.
	if _, st := ParseDriveLoudness(b, "6e2d1c3b-5040-4e4f-a099-0123456789ff"); st != DriveDamaged {
		t.Errorf("another library's copy: %v", st)
	}
	newer := bytes.Replace(b, []byte(`"v":1`), []byte(`"v":2`), 1)
	if _, st := ParseDriveLoudness(newer, driveTestUUID); st != DriveNewer {
		t.Errorf("newer format: %v", st)
	}
	for _, junk := range []string{"", "\n", "{}\n", "not json\n", `{"enginex":"loudness","v":1,"uuid":"` + driveTestUUID + "\"}\n"} {
		if _, st := ParseDriveLoudness([]byte(junk), driveTestUUID); st == DriveOK {
			t.Errorf("%q read as a drive copy", junk)
		}
	}
	// An empty copy is a copy.
	empty, err := EncodeDriveLoudness(driveTestUUID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m, st := ParseDriveLoudness(empty, driveTestUUID); st != DriveOK || len(m) != 0 {
		t.Errorf("empty copy: %v %v", st, m)
	}
}

// A drive pulled while the file was being written (in place, by anything) leaves a prefix of it, and a damaged
// card flips bytes: neither is ever read, not even in part.
func TestDriveLoudnessCutOrDamagedIsNotRead(t *testing.T) {
	b, err := EncodeDriveLoudness(driveTestUUID, driveEntries())
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < len(b); n++ {
		if m, st := ParseDriveLoudness(b[:n], driveTestUUID); st == DriveOK || m != nil {
			t.Fatalf("a copy cut at byte %d of %d read as %v (%d readings)", n, len(b), st, len(m))
		}
	}
	for i := range b {
		bad := bytes.Clone(b)
		bad[i] ^= 0x01
		if m, st := ParseDriveLoudness(bad, driveTestUUID); st == DriveOK {
			// Only a flip the checksum cannot see may pass, and it must change nothing (none exists in practice).
			t.Fatalf("byte %d flipped: read as ok (%d readings)", i, len(m))
		}
	}
	// A line added after the trailer, or a trailer that miscounts, is damage too.
	if _, st := ParseDriveLoudness(append(bytes.Clone(b), []byte(`{"t":5,"l":-1,"p":-1}`+"\n")...), driveTestUUID); st == DriveOK {
		t.Error("a line after the trailer was accepted")
	}
}

// The file is bounded: a copy past DriveLoudnessMaxBytes is neither read nor written.
func TestDriveLoudnessIsBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, driveTestUUID+".jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(DriveLoudnessMaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if m, st, err := ReadDriveLoudness(path, driveTestUUID); st != DriveTooBig || m != nil || err != nil {
		t.Fatalf("an oversized copy: %v %v %v", st, len(m), err)
	}
	many := map[int64]LoudnessEntry{}
	for i := int64(1); i <= 200_000; i++ {
		many[i] = LoudnessEntry{TrackLoudness: TrackLoudness{LUFS: -10.25, PeakDB: -0.75}, Stamp: FileStamp{Size: 12345678, MTime: 1765000000}, When: 1766300000}
	}
	if _, err := EncodeDriveLoudness(driveTestUUID, many); !errors.Is(err, ErrDriveLoudnessTooBig) {
		t.Fatalf("200,000 readings: %v", err)
	}
	// About 6,500 tracks (the library of #504) are far inside it.
	some := map[int64]LoudnessEntry{}
	for i := int64(1); i <= 6500; i++ {
		some[i] = many[i]
	}
	b, err := EncodeDriveLoudness(driveTestUUID, some)
	if err != nil || len(b) > DriveLoudnessMaxBytes/8 {
		t.Fatalf("6,500 readings: %d bytes, %v", len(b), err)
	}
	if m, st, err := ReadDriveLoudness(filepath.Join(dir, "none.jsonl"), driveTestUUID); st != DriveMissing || m != nil || err != nil {
		t.Fatalf("no copy: %v %v %v", st, m, err)
	}
	if err := os.Mkdir(filepath.Join(dir, "d.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, st, _ := ReadDriveLoudness(filepath.Join(dir, "d.jsonl"), driveTestUUID); st == DriveOK {
		t.Fatal("a folder read as a copy")
	}
}

// Which of two readings of a track wins: the one that stands for the file as it is now, then the newer one; a tie
// is settled the same way on every deck, so two copies settle on one reading.
func TestPreferLoudness(t *testing.T) {
	now := fileVersion(500, 2000)
	cur := LoudnessEntry{TrackLoudness: TrackLoudness{LUFS: -9}, Stamp: FileStamp{Size: 500, MTime: 2000}, When: 100}
	stale := LoudnessEntry{TrackLoudness: TrackLoudness{LUFS: -12}, Stamp: FileStamp{Size: 400, MTime: 1000}, When: 900} // newer, of the old file
	legacy := LoudnessEntry{TrackLoudness: TrackLoudness{LUFS: -10}}                                                     // a library analysis line: trusted, oldest
	for _, c := range []struct {
		name string
		a, b LoudnessEntry
		fi   os.FileInfo
		want bool
	}{
		{"the reading of the file as it is beats a newer one of the old file", cur, stale, now, true},
		{"the stale one never beats it", stale, cur, now, false},
		{"file unknown: the newer wins", stale, cur, nil, true},
		{"a stamped reading of the file beats an unstamped older one", cur, legacy, now, true},
		{"an unstamped reading (trusted) beats a stale stamped one", legacy, stale, now, true},
		{"same reading: no change", cur, cur, now, false},
	} {
		if got := PreferLoudness(c.a, c.b, c.fi, false); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// Ties: exactly one direction wins for different readings, neither for the same one.
	tied := []LoudnessEntry{
		{TrackLoudness: TrackLoudness{LUFS: -10, PeakDB: -1}},
		{TrackLoudness: TrackLoudness{LUFS: -10.5, PeakDB: -1}},
		{TrackLoudness: TrackLoudness{LUFS: -10, PeakDB: -2}},
		{TrackLoudness: TrackLoudness{LUFS: -10, PeakDB: -1}, Stamp: FileStamp{Size: 500, MTime: 2000}},
		{TrackLoudness: TrackLoudness{LUFS: -11, PeakDB: -1}, Stamp: FileStamp{Size: 500, MTime: 2000}},
	}
	for i, a := range tied {
		for j, b := range tied {
			ab, ba := PreferLoudness(a, b, now, false), PreferLoudness(b, a, now, false)
			if i == j && (ab || ba) {
				t.Errorf("%d against itself wins", i)
			}
			if i != j && ab == ba {
				t.Errorf("tie %d/%d: %v both ways", i, j, ab)
			}
		}
	}
}

// Readings carry the time they were made; a streamed row's reading is marked Own; old lines read as before.
func TestRecordLoudnessTimeAndOwn(t *testing.T) {
	dir := withLoudnessDir(t)
	old := loudnessNow
	loudnessNow = func() time.Time { return time.Unix(1766300000, 0) }
	defer func() { loudnessNow = old }()
	path := filepath.Join(dir, driveTestUUID+".jsonl")
	// A line an older EngineX wrote: no time, no mark.
	if err := os.WriteFile(path, []byte(`{"t":3,"l":-11,"p":-1,"s":10,"m":20}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	RecordLoudness(driveTestUUID, 1, &Result{LoudnessOK: true, LUFS: -9, SamplePeak: 0.5})
	if err := RecordFileLoudness(driveTestUUID, 2, FileLoudness{LUFS: -8, PeakDB: -1}, FileStamp{Size: 1, MTime: 2}); err != nil {
		t.Fatal(err)
	}
	if err := RecordOwnFileLoudness(driveTestUUID, 4, FileLoudness{LUFS: -7, PeakDB: -1}, FileStamp{Size: 3, MTime: 4}); err != nil {
		t.Fatal(err)
	}
	idx, err := LoadLoudnessIndex(driveTestUUID)
	if err != nil {
		t.Fatal(err)
	}
	if idx[1].When != 1766300000 || idx[2].When != 1766300000 || idx[1].Own || idx[2].Own {
		t.Errorf("new readings: %+v %+v", idx[1], idx[2])
	}
	if idx[3].When != 0 || idx[3].Own || idx[3].Stamp != (FileStamp{Size: 10, MTime: 20}) || idx[3].LUFS != -11 {
		t.Errorf("an old line: %+v", idx[3])
	}
	if !idx[4].Own || idx[4].When != 1766300000 {
		t.Errorf("a streamed row's reading: %+v", idx[4])
	}
	b, _ := os.ReadFile(path)
	if !bytes.Contains(b, []byte(`{"t":4,"l":-7,"p":-1,"s":3,"m":4,"w":1766300000,"o":true}`)) {
		t.Errorf("sidecar:\n%s", b)
	}
	// Compaction keeps both fields.
	compactSidecar(path)
	if e, _ := LookupLoudnessEntry(driveTestUUID, 4); !e.Own || e.When != 1766300000 {
		t.Errorf("after compaction: %+v", e)
	}
}

// ImportLoudness appends the readings the caller still wants, under the sidecar's lock: it asks with the track's
// line as it is now, so a reading measured since the caller looked is not buried under the imported one.
func TestImportLoudness(t *testing.T) {
	withLoudnessDir(t)
	if err := RecordFileLoudness(driveTestUUID, 1, FileLoudness{LUFS: -9, PeakDB: -1}, FileStamp{Size: 1, MTime: 1}); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := LoadLoudnessIndex(driveTestUUID)
	// Measured meanwhile: track 1 again.
	if err := RecordFileLoudness(driveTestUUID, 1, FileLoudness{LUFS: -5, PeakDB: -1}, FileStamp{Size: 2, MTime: 2}); err != nil {
		t.Fatal(err)
	}
	in := map[int64]LoudnessEntry{
		1: {TrackLoudness: TrackLoudness{LUFS: -20, PeakDB: -3}, Stamp: FileStamp{Size: 1, MTime: 1}, When: 1},
		2: {TrackLoudness: TrackLoudness{LUFS: -12, PeakDB: -2}, Stamp: FileStamp{Size: 7, MTime: 8}, When: 42, Own: true},
		3: {TrackLoudness: TrackLoudness{LUFS: -13, PeakDB: -2}},
	}
	asked := map[int64]bool{}
	n, err := ImportLoudness(driveTestUUID, in, func(id int64, cur LoudnessEntry, has bool, imp LoudnessEntry) bool {
		asked[id] = true
		was, had := snapshot[id]
		return has == had && (!has || SameLoudness(cur, was))
	})
	if err != nil || n != 2 || len(asked) != 3 {
		t.Fatalf("import: %d %v asked %v", n, err, asked)
	}
	if e, _ := LookupLoudnessEntry(driveTestUUID, 1); e.LUFS != -5 {
		t.Errorf("track 1: %+v, the reading measured meanwhile must stay", e)
	}
	if e, _ := LookupLoudnessEntry(driveTestUUID, 2); e.LUFS != -12 || e.Own || e.When != 42 || e.Stamp != (FileStamp{Size: 7, MTime: 8}) {
		t.Errorf("track 2: %+v", e)
	}
	if e, ok := LookupLoudnessEntry(driveTestUUID, 3); !ok || e.When != 0 {
		t.Errorf("track 3: %+v %v", e, ok)
	}
	if _, err := ImportLoudness("../evil", in, func(int64, LoudnessEntry, bool, LoudnessEntry) bool { return true }); err == nil {
		t.Error("a bad uuid was accepted")
	}
	if n, err := ImportLoudness(driveTestUUID, nil, func(int64, LoudnessEntry, bool, LoudnessEntry) bool { return true }); n != 0 || err != nil {
		t.Errorf("nothing to import: %d %v", n, err)
	}
	if p := DriveLoudnessPath("/media/CARD", driveTestUUID); p != "/media/CARD/Engine Library/.enginex/loudness/"+driveTestUUID+".jsonl" {
		t.Errorf("drive path %q", p)
	}
	if p := DriveLoudnessPath("/media/CARD", "../x"); p != "" {
		t.Errorf("drive path of a bad uuid: %q", p)
	}
}
