package bridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

type rules8File struct {
	name     string
	old, now int // independent, expected trim in samples at 44.1 kHz
}

var rules8Files = []rules8File{
	{"lavc", 1105, 2257},
	{"restart", 2257, 1105},
	{"lame", 2257, 2257},
	{"aac", 1024, 2048},
}

// Seed actual Engine rows, export files and sync digests in the old coordinate
// system without shipping a second binary. A same-size header with the old trim
// lets the current builder play the part of Rules 7. Restore the specific header
// under test before the rules upgrade; preserve file size and mtime throughout.
func (f rules8File) write(t *testing.T, mount, rel string, old bool) {
	t.Helper()
	var b []byte
	if f.name == "aac" {
		edit := int64(1024)
		if old {
			edit = 512
		}
		b = m4aWithEdits(44100, [2]int64{44100 * 60, edit})
	} else {
		const frame = 417
		b = testfixture.MP3WithLAMETag()
		if f.name == "lavc" {
			copy(b[52:], "Lavc58.13")
		}
		// A joint-stereo first frame after a stereo Xing causes a restart.
		if (old && f.name == "lavc") || (!old && f.name == "restart") {
			b[frame+3] = 0x40
		}
		b = append(b[:frame], bytes.Repeat(b[frame:2*frame], 120)...)
		binary.BigEndian.PutUint32(b[44:], 120)
		binary.BigEndian.PutUint32(b[48:], uint32(len(b)))
	}
	testfixture.Write(t, mount, rel, b)
	ts := time.Unix(1700000000, 0)
	if err := os.Chtimes(filepath.Join(mount, rel), ts, ts); err != nil {
		t.Fatal(err)
	}
}

var rules8A = rekordbox.Cue{HotCue: 1, TimeMS: 500, Name: "OrigA", Color: [4]byte{255, 0x30, 0x5a, 0xff}}

type rules8Track struct {
	file      rules8File
	seed      string
	addB      bool
	rel       string
	id        int64
	priorDeck bool
}

// Batch independent histories on a stick, not 112 separate schema creations.
// Every row needs its own DAT and EXT; LargePDB normally shares one analysis.
func rules8Stick(t *testing.T, tracks []rules8Track, cues []rekordbox.Cue, od bool) string {
	t.Helper()
	t.Setenv(rbstate.StageEnv, t.TempDir())
	mount := t.TempDir()
	pdb := testfixture.LargePDB(len(tracks))
	for i := range tracks {
		tr := &tracks[i]
		rel := testfixture.LargeTrackPath(i + 1)
		if tr.file.name == "aac" {
			aac := rel[:len(rel)-4] + ".m4a"
			pdb = bytes.Replace(pdb, issue381Str("/"+rel), issue381Str("/"+aac), 1)
			rel = aac
		}
		tr.rel = rel
		tr.file.write(t, mount, rel, tr.file.old != tr.file.now)
		pdb = bytes.Replace(pdb, issue381Str("/PIONEER/USBANLZ/P001/ANLZ0000.DAT"), issue381Str("/"+issue381ANLZRel(i+1, "DAT")), 1)
		issue381WriteTrackANLZ(t, mount, i+1, cues, time.Unix(1700000000, 0))
	}
	testfixture.Write(t, mount, "PIONEER/rekordbox/export.pdb", pdb)
	s := rules8Mount(t, mount, od)
	for i := range tracks {
		tr := &tracks[i]
		tr.id = trackOf(t, s, tr.rel).EngineID
		rules8CheckDeckA(t, mount, tr.id, tr.file.old)
	}
	return mount
}

func rules8Mount(t *testing.T, mount string, od bool) *rbstate.Snapshot {
	t.Helper()
	res := mountNow(t, mount, MountOptions{OnDemand: od})
	if !od && !res.Bypassed {
		if _, err := FillInBackground(context.Background(), mount, FillOptions{}); err != nil {
			t.Fatal(err)
		}
		mountNow(t, mount, MountOptions{Publish: true})
	}
	s := snapshot(t, mount)
	if od {
		for _, tr := range s.Tracks {
			if readPerfRow(t, mount, tr.EngineID).untouched() && !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), rbstate.Rules) {
				t.Fatalf("failed to fill %s", tr.Rel)
			}
		}
	}
	return s
}

func rules8Upgrade(t *testing.T, mount string, tracks []rules8Track) {
	t.Helper()
	s := snapshot(t, mount)
	for _, tr := range tracks {
		tr.file.write(t, mount, tr.rel, false)
		r := trackOf(t, s, tr.rel)
		if tr.priorDeck {
			r.Perf, r.Built.Rules = rbstate.PerfDeck, 7
		} else if r.Built.Rules != 0 {
			r.Built.Rules = 7
		}
	}
	retagSnapshot(t, mount, s, 7)
	// As in #178, Save forces Header.Rules=current, even on a v7 stamp.
	// Correct the header and CRC so open() really takes the old-rule path.
	path := filepath.Join(dbDir(mount), rbstate.SnapshotName)
	body := mustReadFile(t, path)
	body = body[:bytes.LastIndex(body, []byte("\nE "))+1]
	body = bytes.Replace(body, []byte(fmt.Sprintf(`"rules":%d`, rbstate.Rules)), []byte(`"rules":7`), 1)
	body = fmt.Appendf(body, "E %d %08x\n", len(s.Lists)+len(s.Tracks), crc32.ChecksumIEEE(body))
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if snapshot(t, mount).Rules != 7 {
		t.Fatal("missing R7 snapshot")
	}

	// Retag only after the original write-back: its journal and verifier must
	// agree with the build in use at each step.
	if s.Mode == rbstate.ModeOnDemand {
		root, err := rbstate.StageRoot()
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, s.LibraryUUID, "filled.jsonl")
		old := bytes.ReplaceAll(mustReadFile(t, p), []byte(fmt.Sprintf(`"v":%d`, rbstate.Rules)), []byte(`"v":7`))
		if err := os.WriteFile(p, old, 0600); err != nil {
			t.Fatal(err)
		}
	} else {
		stage, err := rbstate.OpenStage(s.LibraryUUID)
		if err != nil {
			t.Fatal(err)
		}
		defer stage.Close()
		if err := stage.Reset(s.Stamp); err != nil {
			t.Fatal(err)
		}
	}
}

func rules8CheckDeckA(t *testing.T, mount string, id int64, trim int) perfRow {
	t.Helper()
	r := readPerfRow(t, mount, id)
	dc, err := enginedb.ParseDeckCuesAndLoops(r.trackData, r.cues, r.loops, r.active.Int64)
	if err != nil {
		t.Fatal(err)
	}
	if a := dc.HotCues[0]; a == nil || math.Abs(a.Samples-float64(22050-trim)) > 0.01 {
		t.Errorf("track %d: deck A=%+v, want %d samples", id, a, 22050-trim)
	}
	return r
}

func rules8Edit(t *testing.T, mount string, id int64, slot int, ms float64, stamp int64) {
	t.Helper()
	db := openStickDB(t, mount)
	defer db.Close()
	if err := enginedb.SetQuickCue(context.Background(), db, id, slot, fmt.Sprintf("Deck%c", 'A'+slot), "#00ff00", &ms); err != nil {
		t.Fatal(err)
	}
	// The deck trigger has second resolution. Keep these distinct without sleeps.
	if _, err := db.Exec("UPDATE Track SET lastEditTime=? WHERE id=?", stamp, id); err != nil {
		t.Fatal(err)
	}
}

func rules8WriteBack(t *testing.T, mount string, want int) {
	t.Helper()
	wb, err := WriteBackCues(context.Background(), mount, WriteBackOptions{DateDir: "2026-12-13", SkipPreparingCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if wb.TracksChanged != want || wb.FilesUpdated != 2*want {
		t.Errorf("write-back: %d tracks, %d files, want %d tracks + both DAT/EXT (%s)", wb.TracksChanged, wb.FilesUpdated, want, wb.SkippedReason)
	}
}

// Four sticks, each with the same 4 files × 7 histories. The control
// keeps the old trim and never goes through the rules-bump path.
func TestRules8WriteBackMatrix(t *testing.T) {
	for _, od := range []bool{true, false} {
		for _, upgrade := range []bool{false, true} {
			t.Run(fmt.Sprintf("onDemand=%t/upgrade=%t", od, upgrade), func(t *testing.T) {
				rules8Cycle(t, od, upgrade)
			})
		}
	}
}

func rules8Cycle(t *testing.T, od, upgrade bool) {
	var tracks []rules8Track
	for _, f := range rules8Files {
		for _, h := range []struct {
			seed string
			addB bool
		}{
			{"untouched", false}, {"untouched", true}, {"B", false},
			{"C", false}, {"C", true}, {"synced", false}, {"synced", true},
		} {
			tracks = append(tracks, rules8Track{file: f, seed: h.seed, addB: h.addB})
		}
	}
	mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, od)
	// First export C on the "synced" rows ONLY. B/C on the other rows
	// are still pending when the stick is unplugged.
	for _, tr := range tracks {
		if tr.seed == "synced" {
			rules8Edit(t, mount, tr.id, 2, 1300, 1700000100)
		}
	}
	rules8WriteBack(t, mount, 2*len(rules8Files))
	for _, tr := range tracks {
		switch tr.seed {
		case "B":
			rules8Edit(t, mount, tr.id, 1, 1000, 1700000200)
		case "C":
			rules8Edit(t, mount, tr.id, 2, 1300, 1700000200)
		}
	}
	if upgrade {
		rules8Upgrade(t, mount, tracks)
	}
	rules8Mount(t, mount, od)
	for _, tr := range tracks {
		if tr.addB {
			rules8Edit(t, mount, tr.id, 1, 1000, 1700000300)
		}
	}
	rules8WriteBack(t, mount, 5*len(rules8Files))
	s := snapshot(t, mount)
	exported := make(map[string][]byte)
	for i, tr := range tracks {
		t.Run(fmt.Sprintf("%s/%s/addB=%t", tr.file.name, tr.seed, tr.addB), func(t *testing.T) {
			trim := tr.file.old
			if upgrade {
				trim = tr.file.now
			}
			r := rules8CheckDeckA(t, mount, tr.id, trim)
			if tr.addB || tr.seed == "B" || tr.seed == "C" {
				got := trackOf(t, s, tr.rel)
				digest := enginedb.SyncedDigest(nil, r.cues, r.loops, r.active.Int64, "", "", "")
				if !bytes.Equal(got.Synced, digest) || got.WriteBackPending != 0 {
					t.Error("exported edits not settled")
				}
			}
			ms := func(samples int) uint32 { return uint32((samples*1000 + 22050) / 44100) }
			want := [3]uint32{500}
			if tr.seed == "B" || tr.addB {
				want[1] = 1000 + ms(trim)
			}
			if tr.seed == "C" {
				want[2] = 1300 + ms(trim)
			}
			// C was already exported and rounded under Rules 7.
			if tr.seed == "synced" {
				want[2] = 1300 + ms(tr.file.old)
			}
			for _, ext := range []string{"DAT", "EXT"} {
				rel := issue381ANLZRel(i+1, ext)
				exported[rel] = mustReadFile(t, filepath.Join(mount, rel))
				var got [3]uint32
				for _, cue := range readSingleANLZCues(t, mount, rel) {
					if cue.HotCue < 1 || cue.HotCue > 3 || cue.TimeMS == 0 || cue.Loop || got[cue.HotCue-1] != 0 {
						t.Fatalf("%s unexpected cue %+v", ext, cue)
					}
					got[cue.HotCue-1] = cue.TimeMS
					if ext == "EXT" && cue.HotCue == 1 && (cue.Color != rules8A.Color || cue.Name != rules8A.Name) {
						t.Errorf("lost A metadata: %+v", cue)
					}
				}
				if got != want {
					t.Errorf("%s A/B/C = %v ms, want %v", ext, got, want)
				}
			}
		})
	}
	rules8Mount(t, mount, od)
	rules8WriteBack(t, mount, 0)
	for rel, want := range exported {
		if !bytes.Equal(want, mustReadFile(t, filepath.Join(mount, rel))) {
			t.Errorf("second insert changed %s", rel)
		}
	}
}

func rules8FilesOnDisk(t *testing.T, mount string) [2][]byte {
	t.Helper()
	var files [2][]byte
	for i, ext := range []string{"DAT", "EXT"} {
		files[i] = mustReadFile(t, filepath.Join(mount, issue381ANLZRel(1, ext)))
	}
	return files
}

// A color/label edit does not change a cue's coordinate. A moved B must
// stay at its deck sample. Unedited hot and standalone loops have two ends.
func TestRules8WriteBackGridAndSlots(t *testing.T) {
	for _, locked := range []bool{false, true} {
		t.Run(fmt.Sprintf("locked=%t", locked), func(t *testing.T) {
			tracks := []rules8Track{{file: rules8Files[0]}}
			cues := []rekordbox.Cue{rules8A,
				{HotCue: 2, TimeMS: 1850, Name: "Old B"},
				{HotCue: 3, TimeMS: 1500, EndMS: 1750, Loop: true, Name: "Loop C"},
				{TimeMS: 250, Name: "Memory"},
				{TimeMS: 700, EndMS: 950, Loop: true, Name: "Memory loop"},
			}
			mount := rules8Stick(t, tracks, cues, true)
			id := tracks[0].id
			before := rules8FilesOnDisk(t, mount)
			db := openStickDB(t, mount)
			if _, err := db.Exec("UPDATE Track SET isBeatGridLocked=? WHERE id=?", locked, id); err != nil {
				t.Fatal(err)
			}
			if err := enginedb.SetQuickCue(context.Background(), db, id, 0, "My A", "#00ff00", nil); err != nil {
				t.Fatal(err)
			}
			db.Close()
			rules8Edit(t, mount, id, 1, 1000, 1700000200)
			beats := readPerfRow(t, mount, id).beats
			// Exercise a previously retained deck row too: never reset it to a stub.
			tracks[0].priorDeck = locked
			rules8Upgrade(t, mount, tracks)
			rules8Mount(t, mount, true)
			r := readPerfRow(t, mount, id)
			if locked {
				if !bytes.Equal(beats, r.beats) {
					t.Error("locked grid changed")
				}
			} else if d := firstMarker(t, beats) - firstMarker(t, r.beats); math.Abs(d-1152) > 0.01 {
				t.Errorf("unlocked grid moved %v samples, want 1152", d)
			}
			dc, err := enginedb.ParseDeckCuesAndLoops(r.trackData, r.cues, r.loops, r.active.Int64)
			if err != nil {
				t.Fatal(err)
			}
			if b := dc.HotCues[1]; b == nil || b.Samples != 44100 || dc.MainCue != 11025-2257 {
				t.Errorf("B=%+v main=%v", b, dc.MainCue)
			}
			for slot, c := range map[int]rekordbox.Cue{0: cues[4], 2: cues[2]} {
				loop := dc.Loops[slot]
				if loop == nil || loop.StartSamples != float64(c.TimeMS*44100)/1000-2257 || loop.EndSamples != float64(c.EndMS*44100)/1000-2257 {
					t.Errorf("loop %d: %+v", slot, loop)
				}
			}
			rules8WriteBack(t, mount, 1)
			after := rules8FilesOnDisk(t, mount)
			cues[1].TimeMS = 1051
			for i, file := range after {
				orig, err := rekordbox.ParseAnalysis(before[i])
				if err != nil {
					t.Fatal(err)
				}
				got, err := rekordbox.ParseAnalysis(file)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got.Beats, orig.Beats) || !slices.Equal(got.BeatSubUS, orig.BeatSubUS) {
					t.Errorf("file %d: export grid changed", i)
				}
				// Non-loops can carry either 0 or 0xffffffff in the unused end field.
				for j := range got.Cues {
					if !got.Cues[j].Loop && got.Cues[j].EndMS == math.MaxUint32 {
						got.Cues[j].EndMS = 0
					}
				}
				if !slices.Equal(cueSignatureList(cues), cueSignatureList(got.Cues)) {
					t.Errorf("file %d: got %v, want %v", i, cueSignatureList(got.Cues), cueSignatureList(cues))
				}
				for _, c := range got.Cues {
					if i == 1 && c.HotCue == 1 && (c.Color != [4]byte{255, 0, 255, 0} || c.Name != "My A") {
						t.Errorf("lost A metadata edit: %+v", c)
					}
				}
			}
			rules8Mount(t, mount, true)
			rules8WriteBack(t, mount, 0)
			if !readPerfRow(t, mount, id).same(r) {
				t.Error("second insert changed the migrated row")
			}
		})
	}
}

// The journal, a matching import and an unmodified grid are independent
// evidence. Losing any of them must not make a guessed export look synced.
func TestRules8WriteBackAmbiguous(t *testing.T) {
	for _, kind := range []string{"missing-journal", "stale-journal", "short-proof", "default-grid", "adjusted-grid", "conflicting-variants"} {
		t.Run(kind, func(t *testing.T) {
			tracks := []rules8Track{{file: rules8Files[0]}}
			mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
			id := tracks[0].id
			if kind == "stale-journal" {
				s := snapshot(t, mount)
				trackOf(t, s, tracks[0].rel).WriteBackPending = 1 << rbstate.DeviceLibrary
				if err := s.Save(dbDir(mount)); err != nil {
					t.Fatal(err)
				}
			}
			rules8Upgrade(t, mount, tracks)
			s := snapshot(t, mount)
			old := trackOf(t, s, tracks[0].rel)
			switch kind {
			case "conflicting-variants":
				// EXT still agrees with the import, but DAT carries a different A.
				dat := issue381ANLZRel(1, "DAT")
				raw, changed, err := rekordbox.RewriteANLZCues(mustReadFile(t, filepath.Join(mount, dat)), []rekordbox.Cue{{HotCue: 1, TimeMS: 580}}, false, false)
				if err != nil || !changed {
					t.Fatalf("setting up conflicting DAT: %v", err)
				}
				testfixture.Write(t, mount, dat, raw)
			case "missing-journal", "stale-journal", "short-proof":
				root, err := rbstate.StageRoot()
				if err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(root, s.LibraryUUID, "filled.jsonl")
				var data []byte
				if kind == "short-proof" {
					// The line parses and identifies the right row, but each digest is one byte.
					data = []byte(fmt.Sprintf(`{"id":%d,"k":%q,"v":7,"w":%q,"wr":"AQ==","wrnm":"Ag=="}`, id, old.Key, old.Row))
				} else if kind == "stale-journal" {
					data = bytes.Replace(mustReadFile(t, p), []byte(`"w":"`), []byte(`"w":"stale`), 1)
				}
				if err := os.WriteFile(p, data, 0600); err != nil {
					t.Fatal(err)
				}
			default:
				raw, err := enginedb.QUncompress(readPerfRow(t, mount, id).beats, 8<<20)
				if err != nil {
					t.Fatal(err)
				}
				// Each grid starts with a big-endian count then 24-byte markers.
				at := 25
				if kind == "adjusted-grid" {
					at += 8 + 24*int(binary.BigEndian.Uint64(raw[17:]))
				}
				pos := math.Float64frombits(binary.LittleEndian.Uint64(raw[at:]))
				binary.LittleEndian.PutUint64(raw[at:], math.Float64bits(pos+200))
				blob, err := enginedb.QCompress(raw)
				if err != nil {
					t.Fatal(err)
				}
				db := openStickDB(t, mount)
				if _, err := db.Exec("UPDATE PerformanceData SET beatData=? WHERE trackId=?", blob, id); err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			rules8Edit(t, mount, id, 1, 1000, 1700000200)
			before := readPerfRow(t, mount, id)
			files := rules8FilesOnDisk(t, mount)
			for pass := 1; pass <= 2; pass++ {
				rules8Mount(t, mount, true)
				rules8WriteBack(t, mount, 0)
				now := trackOf(t, snapshot(t, mount), old.Rel)
				if !readPerfRow(t, mount, id).same(before) {
					t.Errorf("pass %d: ambiguous SQLite row changed", pass)
				}
				if now.Edit != old.Edit || !bytes.Equal(now.Synced, old.Synced) || now.WriteBackPending != old.WriteBackPending {
					t.Errorf("pass %d: Edit %d -> %d, Synced %x -> %x, pending %d -> %d", pass, old.Edit, now.Edit, old.Synced, now.Synced, old.WriteBackPending, now.WriteBackPending)
				}
				for i, b := range rules8FilesOnDisk(t, mount) {
					if !bytes.Equal(files[i], b) {
						t.Errorf("pass %d: changed file %d", pass, i)
					}
				}
			}
		})
	}
}

// No populated new pad to identify these edits: a cleared last pad can
// match the initial empty stub; the active loop bit isn't in WrittenDigest.
func TestRules8WriteBackSingleEdits(t *testing.T) {
	for _, kind := range []string{"delete-last", "active-only", "settled-PerfDeck"} {
		t.Run(kind, func(t *testing.T) {
			tracks := []rules8Track{{file: rules8Files[0]}}
			cues := []rekordbox.Cue{rules8A}
			if kind == "active-only" {
				cues = append(cues, rekordbox.Cue{HotCue: 3, TimeMS: 1500, EndMS: 1750, Loop: true, Name: "Loop C"})
			}
			mount := rules8Stick(t, tracks, cues, true)
			id := tracks[0].id
			switch kind {
			case "delete-last":
				empty, err := enginedb.EncodePerformance(rekordbox.Track{SampleRate: 44100, SampleCount: 44100 * 3}, &rekordbox.Analysis{})
				if err != nil {
					t.Fatal(err)
				}
				db := openStickDB(t, mount)
				if _, err := db.Exec("UPDATE PerformanceData SET quickCues=? WHERE trackId=?", empty.QuickCues, id); err != nil {
					t.Fatal(err)
				}
				db.Close()
			case "active-only":
				engineWrites(t, mount, fmt.Sprintf("UPDATE PerformanceData SET activeOnLoadLoops=4 WHERE trackId=%d", id))
			case "settled-PerfDeck":
				rules8Edit(t, mount, id, 2, 1300, 1700000100)
				rules8WriteBack(t, mount, 1)
				tracks[0].priorDeck = true
			}
			rules8Upgrade(t, mount, tracks)
			rules8Mount(t, mount, true)
			if kind == "settled-PerfDeck" {
				rules8WriteBack(t, mount, 0)
				rules8Edit(t, mount, id, 1, 1000, 1700000300)
			}
			rules8WriteBack(t, mount, 1)
			for _, ext := range []string{"DAT", "EXT"} {
				got := sortedCues(readSingleANLZCues(t, mount, issue381ANLZRel(1, ext)))
				switch kind {
				case "delete-last":
					if len(got) != 0 {
						t.Errorf("%s: deleted pad resurrected: %+v", ext, got)
					}
				case "active-only":
					if len(got) != 2 || got[0].TimeMS != 500 || got[1].HotCue != 3 || !got[1].Loop || !got[1].Active || got[1].TimeMS != 1500 || got[1].EndMS != 1750 {
						t.Errorf("%s lost active loop: %+v", ext, got)
					}
				case "settled-PerfDeck":
					if len(got) != 3 || got[0].TimeMS != 500 || got[1].TimeMS != 1051 || got[2].TimeMS != 1325 {
						t.Errorf("%s expected A=500 B=1051 C=1325: %+v", ext, got)
					}
				}
			}
			rules8Mount(t, mount, true)
			rules8WriteBack(t, mount, 0)
		})
	}
}

// A fresh hook fill records the current rules in the journal, not Built.
// A forced insert after the first export must not strand the next edit.
func TestRules8WriteBackCurrentFill(t *testing.T) {
	tracks := []rules8Track{{file: rules8File{"lavc", 2257, 2257}}}
	mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
	tr := tracks[0]
	check := func(stamp int64, times ...uint32) {
		t.Helper()
		rules8WriteBack(t, mount, 1)
		r := rules8CheckDeckA(t, mount, tr.id, tr.file.now)
		got := trackOf(t, snapshot(t, mount), tr.rel)
		digest := enginedb.SyncedDigest(nil, r.cues, r.loops, r.active.Int64, "", "", "")
		if got.Edit != stamp || !bytes.Equal(got.Synced, digest) || got.WriteBackPending != 0 {
			t.Errorf("edit %d not settled: Edit=%d Synced=%x pending=%d", stamp, got.Edit, got.Synced, got.WriteBackPending)
		}
		for _, ext := range []string{"DAT", "EXT"} {
			cues := sortedCues(readSingleANLZCues(t, mount, issue381ANLZRel(1, ext)))
			if len(cues) != len(times) {
				t.Errorf("%s: got %v, want %v ms", ext, cueSignatureList(cues), times)
				continue
			}
			for i, c := range cues {
				if int(c.HotCue) != i+1 || c.Loop || c.TimeMS != times[i] {
					t.Errorf("%s: got %v, want %v ms", ext, cueSignatureList(cues), times)
				}
			}
		}
	}
	rules8Edit(t, mount, tr.id, 1, 1000, 1700000100)
	check(1700000100, 500, 1051)
	s := snapshot(t, mount)
	b := trackOf(t, s, tr.rel)
	fill := readFilledRules(s.LibraryUUID)[b.Key]
	if b.Built.Rules != 0 || len(b.Written) == 0 || fill.ID != tr.id || fill.V != rbstate.Rules {
		t.Fatal("expected current hook fill with Written but no Built rule")
	}
	mountNow(t, mount, MountOptions{OnDemand: true, Full: true})
	rules8Edit(t, mount, tr.id, 2, 1300, 1700000200)
	check(1700000200, 500, 1051, 1351)
	rules8WriteBack(t, mount, 0)
}

// A transient unreadable library on mount (w.partial) must leave Built.Rules == 0
// on a settled PerfDeck row so the next clean mount retries migration and keeps write-back active.
func TestRules8PartialMountRetriesMigrationWithoutFreezingWriteBack(t *testing.T) {
	tracks := []rules8Track{{file: rules8Files[0]}}
	mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
	tr := tracks[0]

	// Establish a prior PerfDeck row under Rules 7 before upgrading to Rules 8.
	rules8Edit(t, mount, tr.id, 2, 1300, 1700000100)
	rules8WriteBack(t, mount, 1)
	tracks[0].priorDeck = true
	rules8Upgrade(t, mount, tracks)

	// Corrupt exportLibrary.db so mount hits w.partial == true; migration must stay retryable (Built.Rules == 0).
	testfixture.Write(t, mount, "PIONEER/rekordbox/exportLibrary.db", []byte("incomplete"))
	rules8Mount(t, mount, true)
	gotPartial := trackOf(t, snapshot(t, mount), tr.rel)
	if gotPartial.Built.Rules != 0 || gotPartial.Perf != rbstate.PerfDeck {
		t.Fatalf("partial mount froze Built=%+v Perf=%v, want Rules=0 Perf=PerfDeck for retry", gotPartial.Built, gotPartial.Perf)
	}

	// Remove the transient unreadable library, remount cleanly, and confirm migration + later write-back succeed.
	if err := os.Remove(filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db")); err != nil {
		t.Fatal(err)
	}
	rules8Mount(t, mount, true)
	gotClean := trackOf(t, snapshot(t, mount), tr.rel)
	if gotClean.Built.Rules != rbstate.Rules {
		t.Fatalf("clean remount Built.Rules = %d, want %d", gotClean.Built.Rules, rbstate.Rules)
	}
	rules8WriteBack(t, mount, 0)
	rules8Edit(t, mount, tr.id, 1, 1000, 1700000300)
	rules8WriteBack(t, mount, 1)
	for _, ext := range []string{"DAT", "EXT"} {
		cues := sortedCues(readSingleANLZCues(t, mount, issue381ANLZRel(1, ext)))
		if len(cues) != 3 || cues[0].TimeMS != 500 || cues[1].TimeMS != 1051 || cues[2].TimeMS != 1325 {
			t.Fatalf("%s expected A=500 B=1051 C=1325, got %+v", ext, cues)
		}
	}
}

// Without the note of what was filled nobody knows from where the positions of such a song count, and it is passed over. The unit's library was
// let go all the same, as if its cues had been written, and with it the cue set there.
func TestHandOverWaitsForASongThatIsPassedOver(t *testing.T) {
	tracks := []rules8Track{{file: rules8File{"lavc", 2257, 2257}}}
	mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A}, true)
	rules8Edit(t, mount, tracks[0].id, 1, 1000, 1700001001)
	root, err := rbstate.StageRoot()
	if err != nil {
		t.Fatal(err)
	}
	fill := filepath.Join(root, snapshot(t, mount).LibraryUUID, "filled.jsonl")
	note := mustReadFile(t, fill)
	if err := os.Remove(fill); err != nil {
		t.Fatal(err)
	}
	written := func() bool {
		for _, c := range readSingleANLZCues(t, mount, issue381ANLZRel(1, "EXT")) {
			if c.HotCue == 2 {
				return true
			}
		}
		return false
	}
	opts := MountOptions{OnDemand: true}
	if done, err := HandOver(context.Background(), mount, opts); err != nil || done || written() {
		t.Fatalf("handed over without the note: done %v, cue written %v, %v", done, written(), err)
	}
	if err := os.MkdirAll(filepath.Dir(fill), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fill, note, 0o600); err != nil {
		t.Fatal(err)
	}
	if done, err := HandOver(context.Background(), mount, opts); err != nil || !done || !written() {
		t.Fatalf("with the note: done %v, cue written %v, %v", done, written(), err)
	}
}
