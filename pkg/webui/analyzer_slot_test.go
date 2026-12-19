package webui

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// takeAnalyzerSlot answers an expired deadline with a 408 every time the slot is free, however many
// times it is asked: the select it replaces answered 503 or 408 at random.
func TestTakeAnalyzerSlotExpiredDeadlineIsAlways408(t *testing.T) {
	sem := make(chan struct{}, 1)
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	for i := 0; i < 5000; i++ {
		release, code, msg := takeAnalyzerSlot(expired, sem, 0)
		if code != http.StatusRequestTimeout || release != nil || msg != "analysis deadline exceeded" {
			t.Fatalf("run %d: expired deadline with a free slot answered %d %q", i, code, msg)
		}
		if len(sem) != 0 {
			t.Fatalf("run %d: the refused request kept the slot", i)
		}
	}
}

func TestTakeAnalyzerSlotBusyCanceledAndFree(t *testing.T) {
	sem := make(chan struct{}, 1)
	live, cancelLive := context.WithTimeout(context.Background(), time.Minute)
	defer cancelLive()
	release, code, _ := takeAnalyzerSlot(live, sem, 0)
	if code != 0 || release == nil || len(sem) != 1 {
		t.Fatalf("free slot: %d, slot held %d", code, len(sem))
	}
	// The slot is busy: a request waits for it and answers 503 when its deadline ends first.
	short, cancelShort := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancelShort()
	start := time.Now()
	if r, code, msg := takeAnalyzerSlot(short, sem, 0); r != nil || code != http.StatusServiceUnavailable || msg != "analyzer busy" || time.Since(start) < 30*time.Millisecond {
		t.Fatalf("busy slot: %d %q after %v", code, msg, time.Since(start))
	}
	// A request that waits is served as soon as the slot frees.
	go func() {
		time.Sleep(30 * time.Millisecond)
		release()
	}()
	r2, code, _ := takeAnalyzerSlot(live, sem, 0)
	if code != 0 || r2 == nil {
		t.Fatalf("waiting request: %d", code)
	}
	r2()
	// A canceled context (the caller went away) is not a deadline: 503 "analysis canceled".
	gone, cancelGone := context.WithCancel(context.Background())
	cancelGone()
	if r, code, msg := takeAnalyzerSlot(gone, sem, 0); r != nil || code != http.StatusServiceUnavailable || msg != "analysis canceled" || len(sem) != 0 {
		t.Fatalf("canceled: %d %q, slot held %d", code, msg, len(sem))
	}
}
