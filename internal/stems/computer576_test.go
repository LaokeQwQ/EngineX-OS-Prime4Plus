package stems

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Stems that a computer made for a drive (#576): the Stems Manager and the deck's list say what made them, whatever the unit's own history says.
func TestComputerMadeStemsSayWhatMadeThem(t *testing.T) {
	lib := filepath.Join(t.TempDir(), "STICK", "Engine Library")
	const uuid = "11111111-aaaa-bbbb-cccc-222222222222"
	now := time.Now().Unix()
	name := func(id int) string { return fmt.Sprintf("%d %s.stems", id, uuid) }
	put := func(ours bool, id, size int, age int64) {
		t.Helper()
		p := filepath.Join(Dir(lib, ours), name(id))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, time.Unix(now-age, 0), time.Unix(now-age, 0)); err != nil {
			t.Fatal(err)
		}
	}
	line := func(id, size int, at int64, model string) string {
		return fmt.Sprintf("%d\t%d\thtdemucs\t%s\t%s\n", at, size, model, name(id))
	}
	put(true, 1, 1000, 7*3600)  // the drive's clock is the computer's: hours beside ours
	put(true, 2, 1000, 0)       // in the time of the unit's own last render, which has no name
	put(true, 3, 1000, 0)       // made again by the unit since: another size
	put(true, 4, 1000, 9*3600)  // of the second computer
	put(true, 5, 1000, 9*3600)  // its line was cut off
	put(true, 6, 1000, 9*3600)  // made twice, in High the second time
	put(false, 7, 1000, 9*3600) // the library's own file, a receipt of ours beside it
	made := line(1, 1000, now-50, ModelHigh) + line(2, 1000, now-40, ModelStandard) + line(3, 999, now-30, ModelHigh) + "nonsense\n" +
		line(6, 1000, now-90, ModelStandard) + line(6, 1000, now-10, ModelHigh) + line(7, 1000, now-9, ModelHigh) + fmt.Sprintf("%d\t1000\thtdemucs\thtdemucs\t%s", now, name(5))
	for f, b := range map[string]string{"made.tsv": made, "made-2of2.tsv": line(4, 1000, now-20, ModelStandard), "other.tsv": line(5, 1000, now, ModelHigh)} {
		if err := os.WriteFile(filepath.Join(Dir(lib, true), f), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := ScanLibrary(context.Background(), ScanOptions{LibraryRoot: lib, DriveName: "STICK",
		Receipts: []RenderReceipt{{Engine: EngineHPSS, Backend: EngineHPSS, StartedAt: now - 60, CompletedAt: now}}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{1: "htdemucs:htdemucs_ft", 2: "htdemucs", 3: "hpss", 4: "htdemucs", 5: "stock", 6: "htdemucs:htdemucs_ft", 7: "stock"}
	if len(files) != len(want) {
		t.Fatalf("%d files listed, want %d", len(files), len(want))
	}
	for _, f := range files {
		if tag := SourceTag(f); tag != want[f.OriginTrackID] {
			t.Errorf("song %d: made by %q, want %q", f.OriginTrackID, tag, want[f.OriginTrackID])
		}
	}
}
