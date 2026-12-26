package resourceguard

import (
	"context"
	"errors"
	"testing"
	"time"
)

// SetHold makes Tick wait while the hold blocks, returns the hold's error (cancellation), and does not count the
// pause as work, so the throttle does not add its own sleep right after a pause.
func TestThrottleHoldPausesTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	th := NewThrottle(ctx, 50*time.Millisecond, 200*time.Millisecond)
	release := make(chan struct{})
	th.SetHold(func(ctx context.Context) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	time.AfterFunc(150*time.Millisecond, func() { close(release) })
	start := time.Now()
	if err := th.Tick(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 120*time.Millisecond || d > 300*time.Millisecond {
		t.Fatalf("Tick returned after %v, want after the hold (150 ms) and without a throttle sleep", d)
	}
	if th.Slept != 0 {
		t.Fatalf("the pause was counted as work: the throttle slept %v", th.Slept)
	}

	blocked := NewThrottle(ctx, 0, 0)
	blocked.SetHold(func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	time.AfterFunc(20*time.Millisecond, cancel)
	if err := blocked.Tick(); !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled hold: Tick returned %v", err)
	}
	var none *Throttle
	none.SetHold(func(context.Context) error { return nil }) // a nil throttle has nothing to hold
}
