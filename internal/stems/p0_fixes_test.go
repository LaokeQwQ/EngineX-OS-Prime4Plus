package stems

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPipelineRejectsDuplicateNumReturnChannels(t *testing.T) {
	var out bytes.Buffer
	p := newPipeline(&out)
	if _, err := p.fromEngine([]byte("numChannels=2\nsampleRate=44100\nmaxBlockSize=1024\n\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write([]byte("session=FFFFFFFFFFFFFFFF\n\npreparing=ready\nnumReturnChannels=8\n\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write([]byte("preparing=ready\nnumReturnChannels=8\n\n")); err == nil || !strings.Contains(err.Error(), "duplicate numReturnChannels") {
		t.Fatalf("expected duplicate numReturnChannels error, got %v", err)
	}
}

func TestAAC2MidstreamFallbackRewindsUncoveredZeros(t *testing.T) {
	link, hook := hookPair(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, 1<<17)
		replied := false
		for {
			n, err := hook.Read(b)
			if err != nil || n == 0 {
				return
			}
			if !replied && b[0] == 'W' && b[1] == 1 {
				replied = true
				_, _ = hook.Write([]byte("V"))
			}
		}
	}()
	r := newAACRun(t, link, true)
	r.p.aac2 = true
	r.render.allowNoPCM = true

	const pcmBlocks = 3 * 44100 / 1024
	const totalBlocks = pcmBlocks + 10
	for i := 0; i < totalBlocks; i++ {
		r.block(0.5)
		if i >= 1 {
			if i-1 < pcmBlocks {
				r.answer(i - 1)
			} else if i-1 < pcmBlocks+4 {
				// Covered by AAC packets.
				r.render.Write(record(aacPacket(r.pts, 1024, 64)))
				r.pts += 1024
				if _, err := r.render.Write([]byte("returnFrames=1024\npcm=0\n\n")); err != nil {
					t.Fatal(err)
				}
			} else {
				// Renderer queued pcm=0 ticks ahead of AAC packets (lookahead) and then crashed!
				if _, err := r.render.Write([]byte("returnFrames=1024\npcm=0\n\n")); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	link.drainForFallback()
	<-done

	at, ok := r.p.goLocal()
	if !ok {
		t.Fatal("expected goLocal to rewind uncovered aac2 lookahead zeros and succeed")
	}
	if at > int64((pcmBlocks+4)*1024) {
		t.Fatalf("goLocal started at %d beyond covered AAC packets %d", at, (pcmBlocks+4)*1024)
	}
	r.feed([]byte("action=done\n\n"))
	if err := r.p.EngineComplete(); err != nil {
		t.Fatalf("EngineComplete after aac2 fallback: %v", err)
	}
	if got := r.framesWithEngine(); got != totalBlocks*1024 {
		t.Fatalf("Engine got %d frames, want %d", got, totalBlocks*1024)
	}
}

func TestAAC2WaitRoomDoesNotDeadlockWithWaitVerified(t *testing.T) {
	oldMax := maxInFlight
	maxInFlight = 1.0 // 44100 frames (~43 blocks)
	t.Cleanup(func() { maxInFlight = oldMax })

	link, hook := hookPair(t)
	t.Cleanup(func() { link.giveUp(); hook.Close() })
	gotWindow := make(chan struct{})
	sendVerdict := make(chan struct{})
	go func() {
		b := make([]byte, 1<<17)
		for {
			n, err := hook.Read(b)
			if err != nil || n == 0 {
				return
			}
			if b[0] == 'W' && b[1] == 1 {
				close(gotWindow)
				<-sendVerdict
				_, _ = hook.Write([]byte("V"))
			}
		}
	}()

	r := newAACRun(t, link, true)
	r.p.aac2 = true
	r.render.allowNoPCM = true

	// Send 140 input blocks so even after 87 check-window replies, inFlight (53*1024 > 44100) still exceeds maxInFlight.
	const totalBlocks = 140
	const winBlocks = (2*44100 + 1023) / 1024 // 87 blocks (~2.02s)
	for i := 0; i < totalBlocks; i++ {
		r.block(0.5)
	}
	// Answer the first 85 blocks (still < 2.0s so hold remains true and inFlight > maxInFlight).
	for i := 0; i < winBlocks-2; i++ {
		r.answer(i)
	}

	unblocked := make(chan struct{})
	go func() {
		r.p.waitRoom()
		close(unblocked)
	}()

	// While hold is still active and inFlight >= maxInFlight, waitRoom must stay blocked.
	select {
	case <-unblocked:
		t.Fatal("waitRoom unblocked prematurely while hold was still active")
	case <-time.After(30 * time.Millisecond):
	}

	// Finish the check window replies so hold releases while inFlight is still > maxInFlight (53*1024 > 44100).
	for i := winBlocks - 2; i < winBlocks; i++ {
		r.answer(i)
	}
	<-gotWindow

	// waitRoom MUST unblock so uploader.pump can feed Engine and trigger the hook's "V" verdict.
	select {
	case <-unblocked:
	case <-time.After(3 * time.Second):
		t.Fatal("waitRoom deadlocked while waiting for hook verdict")
	}

	// Now allow the hook to emit "V" and send a post-window pcm=0 tick (with 53 blocks still in-flight).
	close(sendVerdict)
	r.render.Write(record(aacPacket(r.pts, 1024, 64)))
	r.pts += 1024
	if _, err := r.render.Write([]byte("returnFrames=1024\npcm=0\n\n")); err != nil {
		t.Fatalf("pcm=0 tick failed: %v", err)
	}
}
