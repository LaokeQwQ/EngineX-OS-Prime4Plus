package bridge

// Rows that 5.4.0.4 and 5.4.0.5 filled from an older rekordbox stick hold its beat grid in whole milliseconds: 128.00 reads
// 127.93 and jumps to 128.21. A load lays such a grid on its line now, and what the DJ does with the older rows has to go
// into rekordbox's files as before.

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func tempoGrid(n int, firstMS, bpm, label float64) []rekordbox.Beat {
	beats := make([]rekordbox.Beat, n)
	for i := range beats {
		beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: label, TimeMS: uint32(firstMS + float64(i)*60000/bpm)}
	}
	return beats
}

type tempoTrack struct {
	name   string
	beats  []rekordbox.Beat
	bpm    float64 // 0: the grid has to stay as it is
	rel    string
	id     int64
	filled perfRow // as the older build filled it
}

func tempoTracks() []*tempoTrack {
	change := tempoGrid(160, 90, 128, 128)
	for i := 80; i < len(change); i++ {
		change[i].BPM, change[i].TimeMS = 130, uint32(float64(change[79].TimeMS)+float64(i-79)*60000/130)
	}
	byHand := tempoGrid(160, 90, 128, 128)
	byHand[100].TimeMS += 3
	return []*tempoTrack{
		{name: "128", beats: tempoGrid(160, 0, 128, 128), bpm: 128},
		{name: "129, first beat at 317 ms", beats: tempoGrid(160, 317.6, 129, 129), bpm: 129},
		{name: "174", beats: tempoGrid(200, 41.2, 174, 174), bpm: 174},
		{name: "93.7", beats: tempoGrid(120, 5.5, 93.7, 93.7), bpm: 93.7},
		{name: "half tempo", beats: tempoGrid(80, 12, 63.5, 63.5), bpm: 63.5},
		{name: "double tempo", beats: tempoGrid(300, 12, 255, 255), bpm: 255},
		{name: "two hours, 128.004", beats: tempoGrid(15360, 512.3, 128.004, 128), bpm: 128.004},
		{name: "120", beats: tempoGrid(160, 90, 120, 120)},
		{name: "a change of tempo", beats: change},
		{name: "one beat moved in rekordbox", beats: byHand},
	}
}

// tempoStick is a stick with these tracks, every one with a grid of its own, that 5.4.0.4 or 5.4.0.5 has filled: rules,
// journal and row are the same in both.
func tempoStick(t *testing.T, tracks []*tempoTrack) string {
	t.Helper()
	at := time.Unix(1700000000, 0)
	mount, _ := issue381Stick(t, len(tracks), false, at)
	for i, tr := range tracks {
		rel := filepath.Join(mount, issue381ANLZRel(i+1, "DAT"))
		dat, _, err := rekordbox.RewriteANLZGrid(mustReadFile(t, rel), tr.beats, false)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(rel, dat, 0o644); err != nil {
			t.Fatal(err)
		}
		if err = os.Chtimes(rel, at, at); err != nil {
			t.Fatal(err)
		}
		// An export of an older rekordbox has the hot cues in the .DAT alone. Whoever compares the row with the files writes
		// them into the .EXT, so a row that write-back does not know any more shows here.
		rel = filepath.Join(mount, issue381ANLZRel(i+1, "EXT"))
		ext, _, err := rekordbox.RewriteANLZCues(mustReadFile(t, rel), nil, true, false)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(rel, ext, 0o644); err != nil {
			t.Fatal(err)
		}
		if err = os.Chtimes(rel, at, at); err != nil {
			t.Fatal(err)
		}
	}
	mountNow(t, mount, MountOptions{OnDemand: true})
	s := snapshot(t, mount)
	for i, tr := range tracks {
		tr.rel = issue381TrackRel(i + 1)
		tr.id = trackOf(t, s, tr.rel).EngineID
		olderFill(t, mount, tr)
	}
	leaveOlderBuild(t, mount)
	return mount
}

// olderFill is a load of the track on a deck with 5.4.0.4 or 5.4.0.5: every beat at its millisecond.
func olderFill(t *testing.T, mount string, tr *tempoTrack) {
	t.Helper()
	s := snapshot(t, mount)
	rec := trackOf(t, s, tr.rel)
	p := onDemandPerf(t, mount, s.LibraryUUID, rec)
	sr, samples, _, _, err := parseEngineBeatDataMarkers(p.Beats)
	if err != nil {
		t.Fatal(err)
	}
	old, err := enginedb.EncodePerformanceOnDemand(rekordbox.Track{SampleRate: int(sr), SampleCount: uint64(samples), Duration: samples / sr},
		&rekordbox.Analysis{Beats: tr.beats, BeatSubUS: make([]uint16, len(tr.beats))})
	if err != nil {
		t.Fatal(err)
	}
	p.Beats = old.Beats
	if !hookFill(t, mount, s.LibraryUUID, rec, p, rbstate.Rules) {
		t.Fatalf("%s: the hook did not fill the row", tr.name)
	}
	tr.filled = readPerfRow(t, mount, tr.id)
}

var gridsField = regexp.MustCompile(`,"grids":"[0-9a-z]+"`)

// setGridsMark puts field in the place of the snapshot's mark of the rows whose grids have been looked at.
func setGridsMark(t *testing.T, mount, field string) {
	t.Helper()
	path := filepath.Join(dbDir(mount), rbstate.SnapshotName)
	body := mustReadFile(t, path)
	end := bytes.LastIndex(body, []byte("\nE ")) + 1
	head, rest, _ := bytes.Cut(body[:end], []byte("\n"))
	head = append(bytes.TrimSuffix(gridsField.ReplaceAll(head, nil), []byte("}")), field+"}\n"...)
	body = append(head, rest...)
	s := snapshot(t, mount)
	body = fmt.Appendf(body, "E %d %08x\n", len(s.Lists)+len(s.Tracks), crc32.ChecksumIEEE(body))
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot(t, mount)
}

// leaveOlderBuild is the snapshot as such a build saves it: without the mark it does not know.
func leaveOlderBuild(t *testing.T, mount string) { setGridsMark(t, mount, "") }

// anotherDeck: the journal of the fills is the deck's own, the stick goes on without it.
func anotherDeck(t *testing.T) { t.Setenv(rbstate.StageEnv, t.TempDir()) }

func tempoWriteBack(t *testing.T, mount string) WriteBackResult {
	t.Helper()
	res, err := WriteBackCues(context.Background(), mount, WriteBackOptions{DateDir: "2026-12-23", SkipPreparingCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func markerCount(t *testing.T, blob []byte) uint64 {
	t.Helper()
	raw, err := enginedb.QUncompress(blob, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	return binary.BigEndian.Uint64(raw[17:])
}

// The fixtures are what 5.4.0.4 and 5.4.0.5 wrote: a marker for every beat, every one at its millisecond.
func TestOlderFillIsWholeMilliseconds(t *testing.T) {
	tracks := tempoTracks()[:2]
	tempoStick(t, tracks)
	for _, tr := range tracks {
		sr, _, def, _, err := parseEngineBeatDataMarkers(tr.filled.beats)
		if err != nil || markerCount(t, tr.filled.beats) != uint64(len(tr.beats)) {
			t.Fatal(err)
		}
		tempi := map[string]int{}
		for i := 1; i < len(def); i++ {
			tempi[fmt.Sprintf("%.2f", 60*sr/(def[i].pos-def[i-1].pos))]++
			if ms := def[i].pos * 1000 / sr; math.Abs(ms-float64(tr.beats[i].TimeMS)) > 1e-6 {
				t.Fatalf("beat %d is not at its millisecond", i)
			}
		}
		if len(tempi) != 2 {
			t.Fatalf("%s reads %v", tr.name, tempi)
		}
		t.Logf("%s read %v", tr.name, tempi)
	}
}

// A stick of 5.4.0.3 (rules 7), which filled steady grids straight. The DJ has set a hot cue there and it was written back;
// the stick goes into this build and he sets one more. 5.4.0.4 and 5.4.0.5 worked out another grid than the row has, took
// the row for one they cannot place, and wrote nothing of it into rekordbox's files any more.
func TestDJsWorkOnAStickOf5403IsStillWritten(t *testing.T) {
	tracks := tempoTracks()[:4]
	mount := tempoStick(t, tracks)
	db := openStickDB(t, mount)
	root, err := rbstate.StageRoot()
	if err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, mount)
	journal := filepath.Join(root, s.LibraryUUID, "filled.jsonl")
	if err = os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	for _, tr := range tracks {
		raw, err := enginedb.QUncompress(tr.filled.beats, 8<<20)
		if err != nil {
			t.Fatal(err)
		}
		n := int(binary.BigEndian.Uint64(raw[17:]))
		for i := 0; i < n; i++ {
			pos := math.Float64bits((float64(tr.beats[0].TimeMS) + float64(i)*(60000/tr.beats[0].BPM)) * 48000 / 1000)
			binary.LittleEndian.PutUint64(raw[25+24*i:], pos)
			binary.LittleEndian.PutUint64(raw[25+24*n+8+24*i:], pos)
		}
		blob, err := enginedb.QCompress(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`UPDATE PerformanceData SET trackData=NULL, overviewWaveFormData=NULL, beatData=NULL, quickCues=NULL, loops=NULL, thirdPartySourceId=NULL WHERE trackId=?`, tr.id); err != nil {
			t.Fatal(err)
		}
		p := onDemandPerf(t, mount, s.LibraryUUID, trackOf(t, s, tr.rel))
		p.Beats = blob
		if !hookFill(t, mount, s.LibraryUUID, trackOf(t, s, tr.rel), p, rbstate.Rules) {
			t.Fatal("no fill")
		}
	}
	db.Close()
	tempoWriteBack(t, mount)
	for i, tr := range tracks {
		rules8Edit(t, mount, tr.id, 2, 1300, 1800000000+int64(i))
	}
	if res := tempoWriteBack(t, mount); res.TracksChanged != len(tracks) {
		t.Fatalf("5.4.0.3: %+v", res)
	}
	// The stick and the journal as 5.4.0.3 left them.
	path := filepath.Join(dbDir(mount), rbstate.SnapshotName)
	s = snapshot(t, mount)
	body := mustReadFile(t, path)
	body = body[:bytes.LastIndex(body, []byte("\nE "))+1]
	body = bytes.Replace(body, []byte(fmt.Sprintf(`"rules":%d`, rbstate.Rules)), []byte(`"rules":7`), 1)
	body = bytes.Replace(body, []byte(fmt.Sprintf(`"stamp":"v%d `, rbstate.Rules)), []byte(`"stamp":"v7 `), 1)
	body = fmt.Appendf(body, "E %d %08x\n", len(s.Lists)+len(s.Tracks), crc32.ChecksumIEEE(body))
	if err = os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	old := bytes.ReplaceAll(mustReadFile(t, journal), []byte(fmt.Sprintf(`"v":%d`, rbstate.Rules)), []byte(`"v":7`))
	if err = os.WriteFile(journal, old, 0o600); err != nil {
		t.Fatal(err)
	}
	mountNow(t, mount, MountOptions{OnDemand: true})
	for i, tr := range tracks {
		if rec := trackOf(t, snapshot(t, mount), tr.rel); deferredCoordinates(rec) {
			t.Errorf("%s: its write-back is held", tr.name)
		}
		rules8Edit(t, mount, tr.id, 3, 1500, 1800001000+int64(i))
	}
	if res := tempoWriteBack(t, mount); res.TracksChanged != len(tracks) {
		t.Fatalf("the DJ's next cue reached rekordbox's files on %d of %d tracks", res.TracksChanged, len(tracks))
	}
}

// notedRows is a row with a hot cue of the DJ's that write-back has taken: the stick says what the row is.
func notedRows(t *testing.T, mount string, tracks []*tempoTrack) {
	t.Helper()
	for i, tr := range tracks {
		rules8Edit(t, mount, tr.id, 1, 1000, 1799000000+int64(i))
	}
	if res := tempoWriteBack(t, mount); res.TracksChanged != len(tracks) {
		t.Fatalf("%+v", res)
	}
	for _, tr := range tracks {
		if len(trackOf(t, snapshot(t, mount), tr.rel).Written) == 0 {
			t.Fatal("no note of the row")
		}
		tr.filled = readPerfRow(t, mount, tr.id)
	}
}

// A cue of the DJ's is still on its way when the stick goes into a deck that did not fill the row, and the insert there is
// a full window (pulled during a save before, work left pending, by hand): his cue, and the next one, have to reach
// rekordbox's files. That window works out what the row was filled with; 5.4.0.4 and 5.4.0.5 filled whole milliseconds.
func TestWaitingCueThroughAFullWindowOnAnotherDeck(t *testing.T) {
	for _, why := range []string{"by hand", "short insert first, then by hand", "pulled during a save before", "work left pending", "no time for the short one", "new export of another track"} {
		first := why == "short insert first, then by hand"
		t.Run(why, func(t *testing.T) {
			tracks := tempoTracks()[:4]
			mount := tempoStick(t, tracks)
			notedRows(t, mount, tracks)
			for i, tr := range tracks {
				rules8Edit(t, mount, tr.id, 2, 1300, 1800000000+int64(i))
			}
			leaveOlderBuild(t, mount)
			anotherDeck(t)
			if first {
				mountNow(t, mount, MountOptions{OnDemand: true})
			}
			o := MountOptions{OnDemand: true}
			switch why {
			case "pulled during a save before":
				s := snapshot(t, mount)
				s.Commit = 987654321
				if err := s.SaveNextCtx(t.Context(), dbDir(mount)); err != nil {
					t.Fatal(err)
				}
			case "work left pending":
				s := snapshot(t, mount)
				s.Pending.Rows = 1
				if err := s.Save(dbDir(mount)); err != nil {
					t.Fatal(err)
				}
				leaveOlderBuild(t, mount)
			case "no time for the short one":
				if err := os.Remove(filepath.Join(dbDir(mount), rbstate.BrowseIndexName)); err != nil {
					t.Fatal(err)
				}
				s := snapshot(t, mount)
				s.BrowseStamp = ""
				if err := s.Save(dbDir(mount)); err != nil {
					t.Fatal(err)
				}
				leaveOlderBuild(t, mount)
			case "new export of another track":
				at := time.Unix(1700009000, 0)
				if err := os.Chtimes(filepath.Join(mount, "PIONEER/rekordbox/export.pdb"), at, at); err != nil {
					t.Fatal(err)
				}
			default:
				o.Full = true
			}
			mountNow(t, mount, o)
			for _, tr := range tracks {
				if rec := trackOf(t, snapshot(t, mount), tr.rel); deferredCoordinates(rec) {
					t.Errorf("%s: write-back is stopped for this track", tr.name)
				}
			}
			if res := tempoWriteBack(t, mount); res.TracksChanged != len(tracks) {
				t.Errorf("his waiting cue: %d of %d tracks written", res.TracksChanged, len(tracks))
			}
			for i, tr := range tracks {
				rules8Edit(t, mount, tr.id, 3, 1500, 1800001000+int64(i))
			}
			if res := tempoWriteBack(t, mount); res.TracksChanged != len(tracks) {
				t.Errorf("his next cue: %d of %d tracks written", res.TracksChanged, len(tracks))
			}
		})
	}
}

// The same deck and the same window, but his cue is in rekordbox's files already: nothing waits, and the row has to stay
// one that write-back knows. His next cue shows it.
func TestWrittenCueThroughAFullWindowOnAnotherDeck(t *testing.T) {
	for _, saved := range []string{"", "and Engine has saved the row again since"} {
		t.Run("written"+saved, func(t *testing.T) {
			tracks := tempoTracks()
			mount := tempoStick(t, tracks)
			notedRows(t, mount, tracks)
			if saved != "" { // the same bytes packed by another program
				db := openStickDB(t, mount)
				for _, tr := range tracks {
					raw, err := enginedb.QUncompress(tr.filled.beats, 8<<20)
					if err != nil {
						t.Fatal(err)
					}
					var packed bytes.Buffer
					packed.Write(binary.BigEndian.AppendUint32(nil, uint32(len(raw))))
					z, err := zlib.NewWriterLevel(&packed, zlib.BestSpeed)
					if err != nil {
						t.Fatal(err)
					}
					z.Write(raw)
					z.Close()
					if bytes.Equal(packed.Bytes(), tr.filled.beats) {
						t.Fatal("packed the same way")
					}
					if _, err = db.Exec(`UPDATE PerformanceData SET beatData=? WHERE trackId=?`, packed.Bytes(), tr.id); err != nil {
						t.Fatal(err)
					}
					tr.filled = readPerfRow(t, mount, tr.id)
				}
				db.Close()
			}
			leaveOlderBuild(t, mount)
			anotherDeck(t)
			mountNow(t, mount, MountOptions{OnDemand: true, Full: true})
			for i, tr := range tracks {
				if rec := trackOf(t, snapshot(t, mount), tr.rel); deferredCoordinates(rec) {
					t.Errorf("%s: write-back is stopped for this track", tr.name)
				}
				now := readPerfRow(t, mount, tr.id)
				for what, blobs := range map[string][2][]byte{"grid": {now.beats, tr.filled.beats}, "cues": {now.cues, tr.filled.cues}} {
					is, err := enginedb.QUncompress(blobs[0], 8<<20)
					was, err2 := enginedb.QUncompress(blobs[1], 8<<20)
					if err != nil || err2 != nil || !bytes.Equal(is, was) {
						t.Errorf("%s: the window changed its %s (%v, %v)", tr.name, what, err, err2)
					}
				}
				rules8Edit(t, mount, tr.id, 3, 1500, 1800001000+int64(i))
			}
			if res := tempoWriteBack(t, mount); res.TracksChanged != len(tracks) {
				t.Errorf("his next cue: %d of %d tracks written", res.TracksChanged, len(tracks))
			}
		})
	}
}
