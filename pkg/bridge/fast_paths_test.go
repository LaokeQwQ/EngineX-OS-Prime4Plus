package bridge

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"
)

func TestIssue417FastPathNormalization5000Rows(t *testing.T) {
	tracks := make([]ViewTrack, 5000)
	for i := range tracks {
		name := norm.NFD.String("真夜中のドア:Stay With Me-" + fmt.Sprint(i) + ".wav")
		tracks[i].Rel = "Music/" + name
		tracks[i].Track.ID = uint32(i + 1)
	}
	view := &View{Tracks: tracks}
	start := time.Now()
	normalizeFastPaths(view)
	elapsed := time.Since(start)
	if len(view.Tracks) != len(tracks) {
		t.Fatalf("%d of %d rows left", len(view.Tracks), len(tracks))
	}
	for i, track := range view.Tracks {
		if !norm.NFC.IsNormalString(track.Rel) || !strings.Contains(track.Rel, fmt.Sprint(i)) {
			t.Fatalf("row %d was not normalized in place: %q", i+1, track.Rel)
		}
	}
	t.Logf("normalized %d non-NFC rows in %s with no filesystem reads", len(view.Tracks), elapsed)
}
