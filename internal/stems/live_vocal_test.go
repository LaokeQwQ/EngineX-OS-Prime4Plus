//go:build unix

package stems

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"testing"
	"time"
)

// Synthetic cores with silence, clear voice, a faint tail, accompaniment
// bleed, a mixed bucket, and one short vocal tail. The input context is
// deliberately loud, so forgetting PadLeft suppresses the actual vocal.
func liveVocalFixture(rate, channels, parts int, from, to, total int64) []liveVocalBin {
	const loud = 32000
	ch := int64(channels)
	q := LiveSegmentRequest{
		StartFrame: from, TotalFrames: total, SampleRate: uint32(rate), Channels: uint16(channels),
		PadLeft: uint32(min(from, int64(rate))), PadRight: uint32(min(total-to, int64(rate))), CoreFrames: uint32(to - from),
	}
	q.PCM = make([]int16, (int64(q.PadLeft+q.PadRight)+to-from)*ch)
	for i := range q.PCM {
		q.PCM[i] = loud
	}
	n := int(to-from) * channels
	r := LiveSegmentResponse{PackedStems: uint8(parts), PCM: make([]int16, n*parts)}
	pattern := [6][4]int16{{}, {2048}, {64}, {2048, 0, 0, 24576}, {4096, 8192, 8192, 8192}, {8192}}
	for f := from; f < to; f++ {
		p := pattern[(((f+1)*8-1)/int64(rate))%6]
		for c := 0; c < channels; c++ {
			i := int(f-from)*channels + c
			for plane := 0; plane < parts; plane++ {
				r.PCM[plane*n+i] = p[plane]
			}
			if parts == 3 {
				q.PCM[int(q.PadLeft)*channels+i] = p[0] + p[1] + p[2] + p[3]
			}
		}
	}
	return measureLiveVocals(q, r)
}

func TestLiveVocalActivityClockMixAndEdges(t *testing.T) {
	for _, rate := range []int{8000, 44100, 48000, 192000} {
		total := 5*int64(rate)/8 + 1
		split := int64(rate) / 6 // in the middle of the loud vocal bin
		for _, ch := range []int{1, 2} {
			for _, parts := range []int{3, 4} {
				left := liveVocalFixture(rate, ch, parts, 0, split, total)
				right := liveVocalFixture(rate, ch, parts, split, total, total)
				for _, order := range [][2][]liveVocalBin{{left, right}, {right, left}} {
					tr := liveTrack{rate: rate, channels: ch, total: total, vocal: newLiveVocalCache(total, int64(rate))}
					tr.recordVocals(order[0])
					tr.recordVocals(order[0])
					if tr.vocal.levels[1] != VocalUnknown {
						t.Fatal("a repeated partial response filled an unrendered window")
					}
					tr.recordVocals(order[1])
					if tr.vocal.ms != 626 || !bytes.Equal(tr.vocal.levels, []byte{0, 100, 0, 0, 45, 100}) || len(tr.vocal.pending) != 0 {
						t.Fatalf("%d Hz / %d ch / %d parts: %d ms, %v", rate, ch, parts, tr.vocal.ms, tr.vocal.levels)
					}
				}
			}
		}
	}
}

func TestLiveVocalActivityBoundsAndResidual(t *testing.T) {
	const frames = 192000 * 7200
	if v := newLiveVocalCache(frames, 192000); v == nil || len(v.levels) != 57600 || v.ms != 7200000 || newLiveVocalCache(frames+1, 192000) != nil {
		t.Fatal("expected two hours of bounded 125ms measurements")
	}
	q := LiveSegmentRequest{SampleRate: 48000, Channels: 1, TotalFrames: 1, CoreFrames: 1, PCM: []int16{32767}}
	r := LiveSegmentResponse{PackedStems: 3, PCM: []int16{-32768, -32768, -32768}}
	b := measureLiveVocals(q, r)[0]
	if b.total != 3*32768*32768+131071*131071 || b.vocal != 32768*32768 {
		t.Fatalf("wide residual wrapped %+v", b)
	}
}

func TestLiveSchedulerVocalActivityDoesNotWaitForPublication(t *testing.T) {
	s := new(LiveScheduler)
	s.mu.Lock()
	defer s.mu.Unlock()
	done := make(chan bool, 1)
	go func() {
		ms, levels := s.VocalActivity(1)
		done <- ms == 0 && levels == nil
	}()
	select {
	case empty := <-done:
		if !empty {
			t.Fatal("busy scheduler returned a partial reading")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a UI poll waited on the live worker")
	}
}

func waitVocalActivity(t *testing.T, s *LiveScheduler) (int, []byte) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if ms, levels := s.VocalActivity(1); levels != nil {
			return ms, levels
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("missing live measurements")
	return 0, nil
}

func TestLiveSchedulerVocalActivityTracksCoverage(t *testing.T) {
	const total = 64000
	calls := make(chan LiveSegmentRequest, 4)
	o := schedulerOpts(t, total, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		calls <- q
		if q.StartFrame != 0 {
			<-ctx.Done()
		}
		return schedulerResponse(q)
	})
	o.VocalRadar = true
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
		t.Fatal(err)
	}
	schedulerTake(t, calls)
	schedulerTake(t, calls) // first piece published; next response still in flight
	ms, first := waitVocalActivity(t, s)
	if ms != 8000 || len(first) != 64 || slices.Contains(first[:32], VocalUnknown) || first[32] != VocalUnknown {
		t.Fatalf("expected exactly four seconds available, got %dms %v", ms, first)
	}
	first[0] = VocalUnknown
	if _, again := waitVocalActivity(t, s); again[0] == VocalUnknown {
		t.Fatal("snapshot aliases scheduler memory")
	}
	if err := s.OnTrackLoad(1, TrackLoadSpec{StartFrame: 33000}); err != nil {
		t.Fatal(err)
	}
	schedulerTake(t, calls)
	if _, newSong := waitVocalActivity(t, s); !bytes.Equal(newSong, bytes.Repeat([]byte{VocalUnknown}, 64)) {
		t.Fatal("old source or stale response supplied readings for new song")
	}
	s.OnTrackUnload(1)
	for _, deck := range []int{0, 1, 2, 5} {
		if ms, levels := s.VocalActivity(deck); ms != 0 || levels != nil {
			t.Fatalf("unexpected data for deck %d", deck)
		}
	}
}

func TestLiveSchedulerVocalActivityOffByDefault(t *testing.T) {
	o := schedulerOpts(t, 8000, func(_ context.Context, q LiveSegmentRequest) (*http.Response, error) { return schedulerResponse(q) })
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
		t.Fatal(err)
	}
	schedulerWait(t, s, func(c DeckLiveCoverage) bool { return c.Active })
	if ms, levels := s.VocalActivity(1); ms != 0 || levels != nil {
		t.Fatal("opted-out renderer still retained vocal measurements")
	}
}

func BenchmarkLiveVocalActivity(b *testing.B) {
	const core = 44100 * 4
	q := LiveSegmentRequest{SampleRate: 44100, Channels: 2, TotalFrames: core, CoreFrames: core, PCM: make([]int16, 2*core)}
	r := LiveSegmentResponse{PackedStems: 3, PCM: make([]int16, 6*core)}
	for i := range r.PCM {
		r.PCM[i] = int16(i)
	}
	b.SetBytes(int64(2 * (len(q.PCM) + len(r.PCM))))
	b.ReportAllocs()
	for b.Loop() {
		if len(measureLiveVocals(q, r)) != 32 {
			b.Fatal("wrong window count")
		}
	}
}
