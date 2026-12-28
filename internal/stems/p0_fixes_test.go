package stems

import (
	"testing"
	"time"
)

func TestAAC2WaitRoomDoesNotDeadlockWithWaitVerified(t *testing.T) {
	oldMax := maxInFlight
	maxInFlight = 1.0 // 44100 frames (~43 blocks)
	t.Cleanup(func() { maxInFlight = oldMax })

	link, hook := hookPair(t)

	gotWindow := make(chan struct{})
	sendVerdict := make(chan struct{})
	t.Cleanup(func() {
		link.giveUp()
		hook.Close()
		link.close()
	})
	go func() {
		b := make([]byte, 1<<17)
		for {
			n, err := hook.Read(b)
			if err != nil || n == 0 {
				return
			}
			if b[0] == 'W' && b[1] == 1 {
				close(gotWindow)
				select {
				case <-sendVerdict:
				case <-t.Context().Done():
					return
				}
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
	t.Cleanup(func() {
		r.p.close()
		<-unblocked
	})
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
	select {
	case <-gotWindow:
	case <-time.After(3 * time.Second):
		t.Fatal("hook never received the completed AAC2 check window")
	}

	// waitRoom MUST unblock so uploader.pump can feed Engine and trigger the hook's "V" verdict.
	select {
	case <-unblocked:
	case <-time.After(3 * time.Second):
		t.Fatal("waitRoom deadlocked while waiting for hook verdict")
	}

	// Now allow the hook to emit "V" and send a post-window pcm=0 tick (with 53 blocks still in-flight).
	close(sendVerdict)
	if _, err := r.render.Write(record(aacPacket(r.pts, 1024, 64))); err != nil {
		t.Fatalf("AAC packet failed: %v", err)
	}
	r.pts += 1024
	if _, err := r.render.Write([]byte("returnFrames=1024\npcm=0\n\n")); err != nil {
		t.Fatalf("pcm=0 tick failed: %v", err)
	}
}
