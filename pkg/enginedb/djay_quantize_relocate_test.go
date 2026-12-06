package enginedb

import (
	"bytes"
	"context"
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"golang.org/x/text/unicode/norm"
)

func decodeBeatGridMarkersForTest(t *testing.T, blob []byte) (sr, samples float64, pos []float64, beats []int64, nexts []uint32) {
	t.Helper()
	raw, err := QUncompress(blob, 4<<20)
	if err != nil {
		t.Fatalf("QUncompress beatData: %v", err)
	}
	if len(raw) < 26 {
		t.Fatalf("short beatData: %d bytes", len(raw))
	}
	sr = math.Float64frombits(big.Uint64(raw[0:8]))
	samples = math.Float64frombits(big.Uint64(raw[8:16]))
	n := int(big.Uint64(raw[17:25]))
	off := 25
	for i := 0; i < n; i++ {
		p := math.Float64frombits(little.Uint64(raw[off : off+8]))
		b := int64(little.Uint64(raw[off+8 : off+16]))
		nx := little.Uint32(raw[off+16 : off+20])
		pos = append(pos, p)
		beats = append(beats, b)
		nexts = append(nexts, nx)
		off += 24
	}
	return sr, samples, pos, beats, nexts
}

func TestEncodePerformanceDjayQuantizeBeatGridEdgeCases(t *testing.T) {
	pwv7 := []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: bytes.Repeat([]byte{80, 60, 40}, 64)}}

	t.Run("beat_number_zero_clamped_non_negative", func(t *testing.T) {
		tr := rekordbox.Track{SampleRate: 44100, Duration: 10, BPM: 120}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Beats: []rekordbox.Beat{
				{Number: 0, BPM: 120, TimeMS: 100},
				{Number: 0, BPM: 120, TimeMS: 600},
				{Number: 0, BPM: 120, TimeMS: 1100},
			},
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 600, Name: "Drop"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance: %v", err)
		}
		_, _, pos, beats, _ := decodeBeatGridMarkersForTest(t, p.Beats)
		if len(beats) != 3 || beats[0] != 0 || beats[1] != 1 || beats[2] != 2 {
			t.Fatalf("beats=%v, want [0 1 2]", beats)
		}
		if !(pos[0] < pos[1] && pos[1] < pos[2]) {
			t.Fatalf("positions not strictly increasing: %v", pos)
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
	})

	t.Run("fluid_beatgrid_duplicate_and_segment_boundary_deduplicated", func(t *testing.T) {
		tr := rekordbox.Track{SampleRate: 44100, Duration: 20, BPM: 120}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Beats: []rekordbox.Beat{
				{Number: 1, BPM: 120.0, TimeMS: 100},
				{Number: 2, BPM: 120.0, TimeMS: 600},
				{Number: 2, BPM: 120.0, TimeMS: 600}, // duplicate timestamp
				{Number: 3, BPM: 120.0, TimeMS: 599}, // backtracking timestamp
				{Number: 3, BPM: 122.5, TimeMS: 1090},
				{Number: 4, BPM: 122.5, TimeMS: 1580},
			},
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 1090, Name: "FluidCue"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance failed on duplicate fluid beatgrid: %v", err)
		}
		_, _, pos, _, _ := decodeBeatGridMarkersForTest(t, p.Beats)
		if len(pos) != 4 {
			t.Fatalf("len(pos)=%d, want 4: %v", len(pos), pos)
		}
		for i := 1; i < len(pos); i++ {
			if pos[i] <= pos[i-1] {
				t.Fatalf("non-increasing pos[%d]=%v <= pos[%d]=%v", i, pos[i], i-1, pos[i-1])
			}
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
	})

	t.Run("single_anchor_extended_to_multi_anchor_non_stock_oa", func(t *testing.T) {
		tr := rekordbox.Track{SampleRate: 44100, Duration: 10, BPM: 128}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Beats:     []rekordbox.Beat{{Number: 1, BPM: 128, TimeMS: 250}},
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 250, Name: "Start"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance: %v", err)
		}
		_, samples, pos, _, nexts := decodeBeatGridMarkersForTest(t, p.Beats)
		if len(pos) < 3 {
			t.Fatalf("single anchor was not extended: len=%d", len(pos))
		}
		if pos[len(pos)-1] < samples {
			t.Fatalf("extended single anchor ends at %v < samples %v", pos[len(pos)-1], samples)
		}
		if nexts[0] != 1 {
			t.Fatalf("nexts[0]=%d, want 1", nexts[0])
		}
		if IsStockOverwrittenPerformance(StockOverwrittenRow{
			TrackData: p.TrackData, Overview: p.Overview, Beats: p.Beats, QuickCues: p.QuickCues, Loops: p.Loops,
		}) {
			t.Fatal("extended single anchor mistaken for stock OfflineAnalyzer grid")
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
	})

	t.Run("prematurely_truncated_grid_extended_past_eof", func(t *testing.T) {
		tr := rekordbox.Track{SampleRate: 44100, Duration: 60, BPM: 120}
		beats := make([]rekordbox.Beat, 20)
		for i := range beats {
			beats[i] = rekordbox.Beat{Number: uint16(i%4 + 1), BPM: 120, TimeMS: uint32(100 + i*500)}
		}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Beats:     beats,
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 45100, Name: "LateDrop"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance: %v", err)
		}
		_, samples, pos, _, _ := decodeBeatGridMarkersForTest(t, p.Beats)
		if pos[len(pos)-1] < samples {
			t.Fatalf("truncated grid ended at %v < samples %v", pos[len(pos)-1], samples)
		}
		for i := 1; i < len(pos); i++ {
			if pos[i] <= pos[i-1] {
				t.Fatalf("non-increasing extended grid at %d", i)
			}
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
	})

	t.Run("no_pqtz_with_cues_and_bpm_synthesizes_cue_aligned_grid", func(t *testing.T) {
		tr := rekordbox.Track{SampleRate: 44100, Duration: 30, BPM: 128}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 2000, Name: "Intro"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance: %v", err)
		}
		if len(p.Beats) == 0 || !p.Complete {
			t.Fatalf("expected synthesized beatgrid and Complete=true, got len(Beats)=%d Complete=%v", len(p.Beats), p.Complete)
		}
		_, samples, pos, beats, _ := decodeBeatGridMarkersForTest(t, p.Beats)
		if len(pos) < 3 || beats[0] != 0 || pos[len(pos)-1] < samples {
			t.Fatalf("unexpected synthesized grid: len=%d firstBeat=%d lastPos=%v samples=%v", len(pos), beats[0], pos[len(pos)-1], samples)
		}
		// Verify cue at 2000ms aligns to a beat anchor within 1 sample.
		cueSample := 2000.0 * 44100.0 / 1000.0
		minDist := math.Inf(1)
		for _, bp := range pos {
			if d := math.Abs(bp - cueSample); d < minDist {
				minDist = d
			}
		}
		if minDist > 1.0 {
			t.Fatalf("Hot Cue at %v samples is %v samples away from synthesized beatgrid", cueSample, minDist)
		}
		if IsStockOverwrittenPerformance(StockOverwrittenRow{
			TrackData: p.TrackData, Overview: p.Overview, Beats: p.Beats, QuickCues: p.QuickCues, Loops: p.Loops,
		}) {
			t.Fatal("synthesized grid mistaken for stock OfflineAnalyzer grid")
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance: %v", err)
		}
	})

	t.Run("cue_past_eof_clamped_within_samples", func(t *testing.T) {
		tr := rekordbox.Track{SampleRate: 44100, Duration: 10, SampleCount: 441000, BPM: 120}
		p, err := EncodePerformance(tr, &rekordbox.Analysis{
			Beats:     []rekordbox.Beat{{Number: 1, BPM: 120, TimeMS: 0}, {Number: 2, BPM: 120, TimeMS: 500}},
			Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 10200, Name: "PastEOF"}, {HotCue: 0, TimeMS: 10500, Name: "MainPastEOF"}},
			Waveforms: pwv7,
		})
		if err != nil {
			t.Fatalf("EncodePerformance: %v", err)
		}
		if _, err := ParseDisplayPerformance(p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops); err != nil {
			t.Fatalf("ParseDisplayPerformance rejected clamped EOF cue: %v", err)
		}
		deck, err := ParseDeckCuesAndLoops(p.TrackData, p.QuickCues, p.Loops, int64(p.ActiveLoops))
		if err != nil {
			t.Fatalf("ParseDeckCuesAndLoops: %v", err)
		}
		if deck.HotCues[0] == nil || deck.HotCues[0].Samples >= 441000 {
			t.Fatalf("unexpected clamped cue: %+v", deck.HotCues[0])
		}
	})
}

func TestRelocateAndApplyPendingRestoreIsAvailableForCJKAndNFD(t *testing.T) {
	ctx := context.Background()
	dbPath, root, db := testlibrary.Create(t)

	writeAudio(t, root, "中文/周杰伦 - Re:Zero #1?.flac", 42)
	writeAudio(t, root, "日本語/がく.mp3", 33)
	writeAudio(t, root, "한국어/한글.mp3", 27)
	writeAudio(t, root, "Latin/Café.mp3", 19)

	// Tracks marked RED (isAvailable=0) with NFD/case-mismatched paths.
	rows := []struct {
		id   int64
		path string
		size int
	}{
		{1, "../Old/周杰伦 - Re:Zero #1?.flac", 42},
		{2, "../日本語/" + norm.NFD.String("がく.mp3"), 33},
		{3, "../한국어/" + norm.NFD.String("한글.mp3"), 27},
		{4, "../Latin/" + norm.NFD.String("Café.mp3"), 19},
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable) VALUES(?,?,?,?,0)`, r.id, r.path, filepath.Base(r.path), r.size); err != nil {
			t.Fatal(err)
		}
	}

	res, err := Relocate(ctx, RelocateOptions{Root: root})
	if err != nil || !res.Applied || len(res.Moves) != len(rows) {
		t.Fatalf("Relocate = (%+v, %v), want %d applied moves", res, err, len(rows))
	}
	for _, r := range rows {
		var avail int
		var gotPath string
		if err := db.QueryRow(`SELECT path, COALESCE(isAvailable, 0) FROM Track WHERE id=?`, r.id).Scan(&gotPath, &avail); err != nil {
			t.Fatal(err)
		}
		if avail != 1 {
			t.Errorf("track %d (%q) stayed isAvailable=%d after Relocate, want 1", r.id, gotPath, avail)
		}
	}

	// Verify queued ApplyPending relocation also restores isAvailable=1.
	writeAudio(t, root, "Moved/晴天.mp3", 55)
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAvailable) VALUES(5,'../Old/晴天.mp3','晴天.mp3',55,0)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	pendingPath := filepath.Join(filepath.Dir(dbPath), PendingFile)
	if err := writePending(pendingPath, Pending{
		Relocate: []Move{{ID: 5, OldPath: "../Old/晴天.mp3", NewPath: "../Moved/晴天.mp3"}},
	}); err != nil {
		t.Fatal(err)
	}
	n, err := ApplyPending(ctx, root)
	if err != nil || n != 1 {
		t.Fatalf("ApplyPending = (%d, %v), want (1, nil)", n, err)
	}
	checkDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer checkDB.Close()
	var avail int
	var p string
	if err := checkDB.QueryRow(`SELECT path, COALESCE(isAvailable, 0) FROM Track WHERE id=5`).Scan(&p, &avail); err != nil {
		t.Fatal(err)
	}
	if p != "../Moved/晴天.mp3" || avail != 1 {
		t.Fatalf("ApplyPending track 5: path=%q isAvailable=%d, want ../Moved/晴天.mp3 and 1", p, avail)
	}
	if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
		t.Fatalf("pending file remained: %v", err)
	}
}
