package rekordbox

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// A short copy must be rejected even if the destination's filename is correct.
// Whole-file validation must not attempt to repair the user's source in place.
func TestOneLibraryIncompleteCopyIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.db")
	db, err := sql.Open("sqlite", src)
	if err != nil {
		t.Fatal(err)
	}
	_, createErr := db.Exec(`CREATE TABLE content(content_id INTEGER PRIMARY KEY, title TEXT, path TEXT);
INSERT INTO content VALUES (1, 'Control', '/Music/Control.wav')`)
	closeErr := db.Close()
	if createErr != nil || closeErr != nil {
		t.Fatalf("creating fixture: %v, closing: %v", createErr, closeErr)
	}
	control, err := ReadSQLiteWhole(t.Context(), src)
	if err != nil || control == nil || len(control.Tracks) != 1 || control.Tracks[0].Title != "Control" {
		t.Fatalf("complete fixture did not return its track: %v", err)
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	short := raw[:len(raw)-1]
	dest := filepath.Join(dir, "exportLibrary.db")
	if err := os.WriteFile(dest, short, 0600); err != nil {
		t.Fatal(err)
	}
	if lib, err := ReadSQLiteWhole(t.Context(), dest); err == nil || lib != nil {
		t.Fatalf("incomplete copy: lib=%v err=%v", lib != nil, err)
	}
	after, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(after, short) {
		t.Fatalf("source bytes changed or could not be read: %v", err)
	}
}

func TestSQLCipherIncompletePageNoIO(t *testing.T) {
	// A size check is cheaper than reading or attempting to decrypt a page.
	buf := bytes.NewReader([]byte("unused input"))
	var out bytes.Buffer
	left := buf.Len()
	if err := DecryptSQLCipher4(t.Context(), buf, sqlcipherPageSize-1, &out, []byte("fixture")); err == nil {
		t.Fatal("accepted an incomplete database page")
	}
	if buf.Len() != left || out.Len() != 0 {
		t.Fatal("consumed input or emitted plaintext before size validation")
	}
}

func TestAnalysisWaveformSkipPreservesOtherSections(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"ANLZ0000.DAT", testfixture.DAT()},
		{"ANLZ0000.EXT", testfixture.EXT()},
		{"ANLZ0000.2EX", testfixture.EX2()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			whole, err := ParseAnalysis(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			// The selective import intentionally retains the three-band PWV7.
			wanted := slices.DeleteFunc(slices.Clone(whole.Waveforms), func(w Waveform) bool { return w.Tag != "PWV7" })
			got, err := ReadAnalysisSkipping(path, func(string) bool { return true })
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(got.Waveforms, wanted, func(a, b Waveform) bool {
				return a.Tag == b.Tag && a.EntryBytes == b.EntryBytes && bytes.Equal(a.Data, b.Data)
			}) {
				t.Fatal("selective reader did not keep exactly the PWV7 waveform")
			}
			if !slices.Equal(got.Beats, whole.Beats) || !slices.Equal(got.BeatSubUS, whole.BeatSubUS) {
				t.Fatal("skipping waveform changed the beat grid")
			}
			if !slices.Equal(got.Cues, whole.Cues) || !reflect.DeepEqual(got.Structure, whole.Structure) {
				t.Fatal("skipping waveform changed the cues or phrases")
			}
			// Full and selective readers must both reject an unfinished copy.
			if err := os.Truncate(path, int64(len(tc.data)-1)); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadAnalysis(path); err == nil {
				t.Fatal("accepted incomplete analysis")
			}
			if _, err := ReadAnalysisSkipping(path, func(string) bool { return true }); err == nil {
				t.Fatal("selective reader accepted incomplete analysis")
			}
		})
	}
}

// Generate bounded, well-formed files and assert the meaning of the result,
// rather than accepting any parse result from a mutated byte stream.
func FuzzANLZGridCueRoundTrip(f *testing.F) {
	f.Add(uint16(1200), uint16(100), uint8(3))
	f.Add(uint16(0), uint16(0), uint8(0))
	f.Fuzz(func(t *testing.T, tempo, offset uint16, slot uint8) {
		bpm := float64(60 + tempo%121)
		beats := make([]Beat, 4)
		for i := range beats {
			beats[i] = Beat{Number: uint16(i + 1), BPM: bpm, TimeMS: uint32(offset) + uint32(float64(i)*60000/bpm)}
		}
		cue := Cue{HotCue: uint32(slot%8 + 1), TimeMS: beats[0].TimeMS, EndMS: beats[3].TimeMS, Loop: true, Name: "Loop 一"}
		sections := append([][]byte{BuildPQTZ(beats)}, BuildCueSections([]Cue{cue}, true)...)
		a, err := ParseAnalysis(testfixture.PMAI(sections...))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(a.Beats, beats) || len(a.Cues) != 1 {
			t.Fatalf("grid/marker count changed: grid=%v cues=%d", a.Beats, len(a.Cues))
		}
		got := a.Cues[0]
		if got.HotCue != cue.HotCue || got.TimeMS != cue.TimeMS || got.EndMS != cue.EndMS || !got.Loop || got.Name != cue.Name {
			t.Fatalf("loop marker changed: %+v", got)
		}
	})
}

func FuzzPDBNamedTrackLookup(f *testing.F) {
	f.Add(uint16(0), uint8(0))
	f.Add(uint16(42), uint8(4))
	f.Fuzz(func(t *testing.T, batch uint16, pick uint8) {
		names := [5]string{"Intro.wav", "踊り.flac", "Être.wav", "Музыка.wav", "Final.wav"}
		i := int(pick) % len(names)
		names[i] = fmt.Sprintf("%05d-%s", batch, names[i])
		raw := testfixture.PDBNamed(names, "Test Set")
		lib, err := ParsePDB(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		if len(lib.Tracks) != len(names) {
			t.Fatalf("track count=%d", len(lib.Tracks))
		}
		id := uint32(i + 1)
		found, ok, err := FindPDBTrack(bytes.NewReader(raw), int64(len(raw)), func(n uint32, _ string) bool { return n == id })
		if err != nil || !ok {
			t.Fatalf("lookup id %d: found=%t err=%v", id, ok, err)
		}
		for _, tr := range lib.Tracks {
			if tr.ID == id {
				if found.ID != id || tr.Title != names[i] || found.Path != tr.Path || found.AnalysisPath != tr.AnalysisPath || found.BPM != tr.BPM {
					t.Fatalf("lookup and library disagree for track %d", id)
				}
				return
			}
		}
		t.Fatalf("full library missing track %d", id)
	})
}
