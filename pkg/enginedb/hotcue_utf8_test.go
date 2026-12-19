package enginedb

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func TestQuickCueLabelDoesNotSplitUTF8(t *testing.T) {
	_, _, db := testlibrary.Create(t)
	defer db.Close()
	perf := displayFixture(t)
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,isAnalyzed) VALUES(1,'../Music/ok.mp3','ok.mp3',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?,quickCues=? WHERE trackId=1`, perf.TrackData, perf.QuickCues); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"", "A", "DJ"} {
		// 255 bytes allows 85 complete CJK characters, but fewer after an ASCII prefix.
		name := prefix + strings.Repeat("音", 86)
		if err := SetQuickCue(context.Background(), db, 1, 0, name, "#112233", nil); err != nil {
			t.Fatal(err)
		}
		var blob []byte
		if err := db.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=1`).Scan(&blob); err != nil {
			t.Fatal(err)
		}
		raw, err := QUncompress(blob, 64<<10)
		if err != nil {
			t.Fatal(err)
		}
		got := string(raw[9 : 9+int(raw[8])])
		want := prefix + strings.Repeat("音", (255-len(prefix))/3)
		if got != want || !utf8.ValidString(got) {
			t.Errorf("prefix %q: got %d bytes valid=%v, want %d complete bytes", prefix, len(got), utf8.ValidString(got), len(want))
		}
		if _, err := ParseDeckCuesAndLoops(perf.TrackData, blob, nil, 0); err != nil {
			t.Errorf("decode edited cue: %v", err)
		}
	}
}
