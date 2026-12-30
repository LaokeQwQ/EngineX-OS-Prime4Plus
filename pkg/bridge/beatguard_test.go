package bridge

import (
	"encoding/binary"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb/enginedbtest"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A cue or loop field a converter or a bad card left with a wrong count is not the DJ deleting cues: rekordbox keeps them.
func TestDamagedCueFieldIsNotADeletion(t *testing.T) {
	second := rules8A
	second.HotCue, second.TimeMS, second.Name = 4, 900, "OrigD"
	loop := rekordbox.Cue{HotCue: 2, TimeMS: 1500, EndMS: 2500, Loop: true, Name: "OrigB"}
	count := func(column string, n uint64) func(t *testing.T, q, l []byte) ([]byte, []byte) {
		return func(t *testing.T, q, l []byte) ([]byte, []byte) {
			if column == "loops" {
				out := binary.LittleEndian.AppendUint64(nil, n)
				return q, append(out, l[8:]...)
			}
			raw, err := enginedb.QUncompress(q, 64<<10)
			if err != nil {
				t.Fatal(err)
			}
			return enginedbtest.Pack(append(binary.BigEndian.AppendUint64(nil, n), raw[8:]...)), l
		}
	}
	for name, damage := range map[string]func(t *testing.T, q, l []byte) ([]byte, []byte){
		"hot cue count 0": count("quickCues", 0),
		"hot cue count 1": count("quickCues", 1),
		"loop count 0":    count("loops", 0),
		"loop count 1":    count("loops", 1),
	} {
		t.Run(name, func(t *testing.T) {
			tracks := []rules8Track{{file: rules8File{"lame", 2257, 2257}}}
			mount := rules8Stick(t, tracks, []rekordbox.Cue{rules8A, second, loop}, true)
			row := readPerfRow(t, mount, tracks[0].id)
			q, l := damage(t, row.cues, row.loops)
			db := openStickDB(t, mount)
			_, err := db.Exec("UPDATE PerformanceData SET quickCues=?, loops=? WHERE trackId=?", q, l, tracks[0].id)
			if err == nil {
				_, err = db.Exec("UPDATE Track SET lastEditTime=1700001000 WHERE id=?", tracks[0].id)
			}
			db.Close()
			if err != nil {
				t.Fatal(err)
			}
			passNow(t, mount)
			for _, pad := range []uint32{1, 2, 4} {
				if !extHasPad(t, mount, 1, pad) {
					t.Errorf("rekordbox's cue on pad %d is gone", pad)
				}
			}
		})
	}
}

// The write-back's own reader of the beat grid: no damaged field may panic it or make it lay out millions of beats.
func TestDamagedBeatFieldsAreBounded(t *testing.T) {
	good, err := enginedb.EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 4}, &rekordbox.Analysis{
		Beats:     []rekordbox.Beat{{TimeMS: 0, BPM: 120, Number: 1}, {TimeMS: 500, BPM: 120, Number: 2}, {TimeMS: 1000, BPM: 120, Number: 3}},
		Waveforms: []rekordbox.Waveform{{Tag: "PWV7", EntryBytes: 3, Data: []byte{20, 40, 60, 80, 100, 120}}},
		Cues:      []rekordbox.Cue{{HotCue: 1, TimeMS: 500, Name: "drop"}, {TimeMS: 1000}, {HotCue: 2, TimeMS: 1500, EndMS: 2500, Loop: true, Name: "loop"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range enginedbtest.All(good) {
		t.Run(f.Column+"/"+f.Name, func(t *testing.T) {
			r := f.Row
			if beats, _, err := decodeEngineBeatGrid(r.Beats, 1105); err == nil && len(beats) > 65536 {
				t.Errorf("%d beats", len(beats))
			}
			_, _ = decodeEngineBeatGridDefault(r.Beats, 0)
			beatDataHasAdjustedEdit(r.Beats)
			beatDataBlobsEqual(r.Beats, good.Beats)
			writtenDigestIgnoringMainCueTail(r.Beats, r.QuickCues, r.Loops)
			hasDeckCues(dbCandidate{trackData: r.TrackData, quickCues: r.QuickCues, loops: r.Loops})
		})
	}
}
