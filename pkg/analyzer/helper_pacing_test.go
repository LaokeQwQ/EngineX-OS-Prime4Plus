package analyzer

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// One PCM read owes exactly one sleep, even when it overlaps a 250 ms watchdog
// interval. Read the diagnostic only after Close has joined the subprocess.
func TestHelperWorkerOwnsThrottle(t *testing.T) {
	dir := t.TempDir()
	fakeHelper(t, dir, "mp3", 44100, []float32{0.25, -0.5})
	const work, sleep = 2 * time.Millisecond, 320 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	th := resourceguard.NewThrottle(ctx, work, sleep)
	s, err := OpenAVDecFramed(filepath.Join(dir, "track.mp3"), 0, th)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	time.Sleep(work)
	var pcm [2]float32
	if n, err := s.ReadMono(pcm[:]); err != nil || n != 2 || pcm != [2]float32{0.25, -0.5} {
		t.Fatalf("PCM: %v (%d, %v)", pcm, n, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if th.Slept != sleep {
		t.Fatalf("one read charged %v, want %v", th.Slept, sleep)
	}
}
