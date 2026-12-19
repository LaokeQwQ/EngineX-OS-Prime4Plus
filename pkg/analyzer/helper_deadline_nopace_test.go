package analyzer

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type pacingTicker struct{ calls int }

func (t *pacingTicker) Tick() error {
	t.calls++
	time.Sleep(10 * time.Millisecond)
	return nil
}

type pacingWithDeadline struct {
	pacingTicker
	expired bool
}

func (t *pacingWithDeadline) DeadlineError() error {
	if t.expired {
		return context.DeadlineExceeded
	}
	return nil
}

// Count actual sleeps instead of asserting on wall time. Keep the periodic
// poll outside this single full read; it has its own progress test.
func TestPostReadDeadlineCheckDoesNotPace(t *testing.T) {
	for _, name := range []string{"Tick only", "deadline probe", "expired probe"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			fakeHelper(t, dir, "aac", 44100, make([]float32, 16384))
			pacer := &pacingWithDeadline{expired: name == "expired probe"}
			var ticker Ticker = pacer
			if name == "Tick only" {
				ticker = &pacer.pacingTicker
			}
			s, err := OpenAVDecFramed(filepath.Join(dir, "song.m4a"), 0, ticker)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			*s.proc.control.next = time.Now().Add(time.Minute)
			pacer.calls = 0
			n, err := s.ReadMono(make([]float32, 16384))
			if pacer.expired {
				if n != 0 || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("late read: frames=%d err=%v", n, err)
				}
			} else if n != 16384 || err != nil {
				t.Fatalf("complete read: frames=%d err=%v", n, err)
			}
			if pacer.calls != 1 {
				t.Fatalf("one full read charged %d pacing sleeps, want one", pacer.calls)
			}
		})
	}
}
