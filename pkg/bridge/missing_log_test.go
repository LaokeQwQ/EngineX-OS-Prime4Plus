package bridge

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

func TestMissingAudioLoggingIsCappedAndSummarized(t *testing.T) {
	const n = 25
	root := t.TempDir()
	testfixture.Write(t, root, "PIONEER/rekordbox/export.pdb", testfixture.LargePDBLists(n, 1))
	testfixture.Write(t, root, "PIONEER/USBANLZ/P001/ANLZ0000.DAT", testfixture.DAT())
	testfixture.Write(t, root, "PIONEER/USBANLZ/P001/ANLZ0000.EXT", testfixture.EXT())
	testfixture.Write(t, root, testfixture.LargeTrackPath(1), testfixture.MP3WithLAMETag())
	if _, err := ConvertAtMount(context.Background(), root, MountOptions{StartBackground: func() error { return nil }}); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	res, err := FillInBackground(context.Background(), root, FillOptions{})
	if err != nil {
		t.Fatalf("fill: %+v %v", res, err)
	}
	wantMissing := n - 1
	if res.Missing != wantMissing {
		t.Fatalf("fill missing=%d, want %d", res.Missing, wantMissing)
	}
	text := output.String()
	if got := strings.Count(text, "skipped: audio file missing"); got != maxMissingPathLogs {
		t.Fatalf("missing path log count=%d, want %d\n%s", got, maxMissingPathLogs, text)
	}
	if !strings.Contains(text, fmt.Sprintf("(%q)", testfixture.LargeTrackPath(2))) {
		t.Fatalf("missing path is not quoted in log:\n%s", text)
	}
	wantSummary := fmt.Sprintf("; %d more not listed)", wantMissing-maxMissingPathLogs)
	if !strings.Contains(text, wantSummary) {
		t.Fatalf("summary omitted suppressed count:\n%s", text)
	}
}
